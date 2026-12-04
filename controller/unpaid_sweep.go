package controller

// Pembatalan pesanan belum dibayar yang lewat batas bayar (PaymentWindow). Lihat docs/ALUR_DANA.md.
//
// Backend berjalan di Vercel serverless (tanpa proses latar belakang), jadi penyapu dipicu
// secara "lazy" oleh GET /api/products dan GET /api/transactions, paling sering sekali per
// AutoSweepMinInterval per instance. Sapuan berjalan SINKRON dengan timeout pendek (fungsi
// serverless bisa dibekukan setelah respons terkirim, jadi goroutine tidak dijamin selesai).
// Kegagalan penyapu tidak pernah menggagalkan permintaan pengguna.
//
// Aturan (sama dengan pembatalan lewat GET /api/payment/:id/status): status menjadi
// "cancelled", escrow tetap "unpaid", stok & kuota voucher dikembalikan, tanpa baris ledger.
// Idempoten dan aman dijalankan bersamaan: hanya pemenang update bersyarat
// {status: "pending_payment"} yang mengembalikan stok.

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"vendora/config"
	"vendora/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// expiredUnpaidFilter: pesanan belum dibayar yang batas bayarnya lewat lebih dari `grace`.
// Pesanan lama tanpa payment_expires_at tidak disentuh.
func expiredUnpaidFilter(now time.Time, grace time.Duration) bson.M {
	return bson.M{
		"status":        "pending_payment",
		"escrow_status": "unpaid",
		"payment_expires_at": bson.M{
			"$exists": true,
			"$ne":     nil,
			"$lte":    primitive.NewDateTimeFromTime(now.Add(-grace)),
		},
	}
}

const unpaidExpiredNotifTitle = "Batas Pembayaran Habis"

// expireUnpaidOrder membatalkan satu pesanan belum dibayar secara atomik. Mengembalikan true
// hanya untuk pemanggil yang benar-benar membatalkan (pemanggil lain mendapat false dan
// tidak mengembalikan stok/voucher). Dipakai bersama GetPaymentStatus dan penyapu.
func expireUnpaidOrder(ctx context.Context, tx model.Transaction) bool {
	res, err := config.DB.Collection("transactions").UpdateOne(
		ctx,
		bson.M{"_id": tx.ID, "status": "pending_payment"},
		bson.M{"$set": bson.M{"status": "cancelled", "escrow_status": "unpaid"}},
	)
	if err != nil || res.ModifiedCount != 1 {
		return false
	}
	// escrow "unpaid" → refundEscrowAndRestoreStock tidak menulis ledger; restock=true
	// mengembalikan stok dan kuota voucher.
	tx.EscrowStatus = "unpaid"
	refundEscrowAndRestoreStock(ctx, tx, true)
	PushUserNotification(tx.BuyerID, "order", unpaidExpiredNotifTitle,
		"Pesanan "+orderRef(tx)+" dibatalkan karena belum dibayar sampai batas waktu. Stok dikembalikan; silakan pesan ulang bila masih berminat.",
		"pesanan.html")
	return true
}

// ExpireUnpaidOrders membatalkan paling banyak UnpaidSweepBatch pesanan belum dibayar yang
// sudah kedaluwarsa (lewat PaymentWindow + UnpaidSweepGrace). Mengembalikan jumlah pesanan
// yang dibatalkan oleh pemanggil ini. Bisa dipanggil dari endpoint cron di masa depan.
func ExpireUnpaidOrders(ctx context.Context) (int, error) {
	if config.DB == nil {
		return 0, nil
	}
	opts := options.Find().
		SetSort(bson.D{{Key: "payment_expires_at", Value: 1}}).
		SetLimit(UnpaidSweepBatch)
	cur, err := config.DB.Collection("transactions").Find(ctx, expiredUnpaidFilter(time.Now(), UnpaidSweepGrace), opts)
	if err != nil {
		return 0, err
	}
	var due []model.Transaction
	err = cur.All(ctx, &due)
	cur.Close(ctx)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, tx := range due {
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		if expireUnpaidOrder(ctx, tx) {
			done++
		}
	}
	return done, nil
}

// sweepGate membatasi penyapu lazy: paling sering sekali per interval per instance.
// Aman dipanggil bersamaan; hanya satu pemanggil per interval yang mendapat true.
type sweepGate struct {
	mu       sync.Mutex
	last     time.Time
	interval time.Duration
}

func (g *sweepGate) due(now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.last.IsZero() && now.Sub(g.last) < g.interval {
		return false
	}
	g.last = now
	return true
}

func (g *sweepGate) reset() {
	g.mu.Lock()
	g.last = time.Time{}
	g.mu.Unlock()
}

var unpaidSweepGate = &sweepGate{interval: AutoSweepMinInterval}

// sweepErrorKind meringkas galat tanpa isi data (log tidak boleh memuat data pelanggan).
func sweepErrorKind(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "dibatalkan"
	default:
		return "galat database"
	}
}

// maybeSweepExpiredUnpaid dipanggil di awal ListProducts dan ListTransactions. Tidak pernah
// mengembalikan galat dan tidak pernah panik ke pemanggil.
func maybeSweepExpiredUnpaid() {
	if config.DB == nil || !unpaidSweepGate.due(time.Now()) {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[sweep-unpaid] panik dipulihkan; permintaan dilanjutkan")
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), UnpaidSweepTimeout)
	defer cancel()
	n, err := ExpireUnpaidOrders(ctx)
	if err != nil {
		log.Printf("[sweep-unpaid] gagal (%s) setelah %d pesanan dibatalkan; permintaan dilanjutkan", sweepErrorKind(err), n)
		return
	}
	if n > 0 {
		log.Printf("[sweep-unpaid] %d pesanan belum dibayar dibatalkan", n)
	}
}
