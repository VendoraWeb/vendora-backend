package controller_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"vendora/controller"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ─── SKENARIO 27: Penyapu pesanan belum dibayar yang kedaluwarsa ────────────
// Pesanan "pending_payment" yang lewat PaymentWindow + UnpaidSweepGrace dibatalkan tanpa
// menunggu pembeli membuka status pembayaran: status "cancelled", escrow tetap "unpaid",
// stok & kuota voucher kembali tepat sekali, tanpa baris ledger, pembeli diberi notifikasi.
// Dua sapuan bersamaan tidak boleh mengembalikan stok ganda.
func TestScenario27_ExpiredUnpaidSweep(t *testing.T) {
	app, db := setupIntegrationApp(t)
	ctx := context.Background()

	_, adminTok := registerAndLogin(t, app, db, "Admin Sapu", "admin.sapu@test.vendora.id", "08270000001", "AdminPass123!", "admin")
	_, sellerTok := registerAndLogin(t, app, db, "Penjual Sapu", "seller.sapu@test.vendora.id", "08270000002", "SellerPass123!", "seller")
	buyerID, buyerTok := registerAndLogin(t, app, db, "Pembeli Sapu", "buyer.sapu@test.vendora.id", "08270000003", "BuyerPass123!", "buyer")
	buyerOID, _ := primitive.ObjectIDFromHex(buyerID)

	_, rentBody, _ := apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{"category": "elektronik", "name": "Ruko Sapu", "description": "Uji penyapu", "rental_days": 30, "plan": "basic"}, sellerTok)
	shopID := rentBody["data"].(map[string]interface{})["shop"].(map[string]interface{})["id"].(string)
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok)

	product := func(name string) string {
		t.Helper()
		st, b, raw := apiReq(t, app, "POST", "/api/product", map[string]interface{}{"shop_id": shopID, "name": name, "price": 100000, "stock": 10, "category": "elektronik", "images": photoOf(t, app, sellerTok)}, sellerTok)
		if st != 201 {
			t.Fatalf("product -> %d: %s", st, raw)
		}
		return b["data"].(map[string]interface{})["id"].(string)
	}
	pP, pQ := product("Produk P"), product("Produk Q")
	if st, _, raw := apiReq(t, app, "POST", "/api/shop/vouchers", map[string]interface{}{"code": "SAPU10", "type": "fixed", "value": 10000, "quota": 5, "per_buyer_limit": 5, "ends_at": time.Now().AddDate(0, 1, 0).Format("2006-01-02")}, sellerTok); st != 201 {
		t.Fatalf("voucher -> %d: %s", st, raw)
	}

	// ── Pembantu ──
	oid := func(id string) primitive.ObjectID { o, _ := primitive.ObjectIDFromHex(id); return o }
	stock := func(pid string) int {
		t.Helper()
		var p struct {
			Stock int `bson:"stock"`
		}
		if err := db.Collection("products").FindOne(ctx, bson.M{"_id": oid(pid)}).Decode(&p); err != nil {
			t.Fatal(err)
		}
		return p.Stock
	}
	type txDoc struct {
		Status       string `bson:"status"`
		EscrowStatus string `bson:"escrow_status"`
	}
	loadTx := func(id string) txDoc {
		t.Helper()
		var d txDoc
		if err := db.Collection("transactions").FindOne(ctx, bson.M{"_id": oid(id)}).Decode(&d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	expectTx := func(id, status, escrow string) {
		t.Helper()
		if d := loadTx(id); d.Status != status || d.EscrowStatus != escrow {
			t.Fatalf("pesanan %s: %s/%s, mau %s/%s", id, d.Status, d.EscrowStatus, status, escrow)
		}
	}
	count := func(col string, filter bson.M) int64 {
		t.Helper()
		n, err := db.Collection(col).CountDocuments(ctx, filter)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	usedCount := func() int {
		var v struct {
			UsedCount int `bson:"used_count"`
		}
		_ = db.Collection("vouchers").FindOne(ctx, bson.M{"code": "SAPU10"}).Decode(&v)
		return v.UsedCount
	}
	expiredNotifs := func() int64 {
		return count("notifications", bson.M{"user_id": buyerOID, "title": controller.UnpaidExpiredNotifTitle})
	}
	shiftExpiry := func(id string, d time.Duration) {
		t.Helper()
		at := primitive.NewDateTimeFromTime(time.Now().Add(d))
		if _, err := db.Collection("transactions").UpdateOne(ctx, bson.M{"_id": oid(id)}, bson.M{"$set": bson.M{"payment_expires_at": at}}); err != nil {
			t.Fatal(err)
		}
	}
	order := func(pid string, qty int, voucher bool) (id, token string) {
		t.Helper()
		body := map[string]interface{}{
			"recipient_name": "Penerima", "shipping_address": "Jl. Pemuda 5, Surabaya",
			"courier_code": "JNE", "payment_method": "VA_BCA", "wait_payment": true,
			"items": []map[string]interface{}{{"product_id": pid, "quantity": qty}},
		}
		if voucher {
			body["vouchers"] = map[string]string{shopID: "SAPU10"}
		}
		st, out, raw := apiReq(t, app, "POST", "/api/checkout", body, buyerTok)
		if st != 201 {
			t.Fatalf("checkout -> %d: %s", st, raw)
		}
		tx := out["data"].(map[string]interface{})["transactions"].([]interface{})[0].(map[string]interface{})
		return tx["id"].(string), tx["payment_token"].(string)
	}

	// ── Siapkan 4 pesanan belum dibayar ──
	o1, _ := order(pP, 2, true)  // kedaluwarsa, memakai voucher
	o2, _ := order(pQ, 1, false) // kedaluwarsa
	o3, _ := order(pQ, 1, false) // lewat batas bayar tapi masih dalam jeda → tidak disapu
	o4, tok4 := order(pP, 1, false)
	if st, _, raw := apiReq(t, app, "POST", "/api/payment/"+o4+"/pay", map[string]string{"payment_token": tok4}, buyerTok); st != 200 {
		t.Fatalf("bayar o4 -> %d: %s", st, raw)
	}
	if stock(pP) != 7 || stock(pQ) != 8 || usedCount() != 1 {
		t.Fatalf("awal: stok P=%d Q=%d voucher terpakai=%d", stock(pP), stock(pQ), usedCount())
	}
	shiftExpiry(o1, -10*time.Minute)
	shiftExpiry(o2, -10*time.Minute)
	shiftExpiry(o3, -30*time.Second)
	shiftExpiry(o4, -10*time.Minute) // sudah dibayar: tidak boleh disentuh walau batas bayar lewat

	// ── Dua sapuan bersamaan ──
	var wg sync.WaitGroup
	results := make([]int, 2)
	errs := make([]error, 2)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = controller.ExpireUnpaidOrders(ctx)
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("sapuan gagal: %v", err)
		}
	}
	if results[0]+results[1] != 2 {
		t.Fatalf("total pesanan dibatalkan dua sapuan = %d (%v), mau 2", results[0]+results[1], results)
	}

	expectTx(o1, "cancelled", "unpaid")
	expectTx(o2, "cancelled", "unpaid")
	expectTx(o3, "pending_payment", "unpaid")
	if d := loadTx(o4); d.Status == "cancelled" || d.EscrowStatus != "held" {
		t.Fatalf("pesanan dibayar tersentuh: %s/%s", d.Status, d.EscrowStatus)
	}
	if stock(pP) != 9 || stock(pQ) != 9 {
		t.Fatalf("stok harus kembali tepat sekali: P=%d (mau 9) Q=%d (mau 9)", stock(pP), stock(pQ))
	}
	if usedCount() != 0 || count("voucher_usages", bson.M{"transaction_id": oid(o1)}) != 0 {
		t.Fatalf("kuota voucher belum kembali: terpakai=%d", usedCount())
	}
	if n := count("wallet_ledgers", bson.M{"transaction_id": bson.M{"$in": bson.A{oid(o1), oid(o2), oid(o3)}}}); n != 0 {
		t.Fatalf("pembatalan belum dibayar tidak boleh menulis ledger, ada %d baris", n)
	}
	if n := expiredNotifs(); n != 2 {
		t.Fatalf("notifikasi batas bayar = %d, mau 2", n)
	}

	// ── Idempoten: sapuan ulang tidak mengubah apa pun ──
	if n, err := controller.ExpireUnpaidOrders(ctx); err != nil || n != 0 {
		t.Fatalf("sapuan ulang: n=%d err=%v", n, err)
	}
	if stock(pP) != 9 || stock(pQ) != 9 || expiredNotifs() != 2 {
		t.Fatal("sapuan ulang mengubah stok/notifikasi")
	}

	// ── Pemicu lazy: GET /api/products menyapu o3 setelah jeda lewat ──
	shiftExpiry(o3, -2*time.Minute)
	controller.ResetUnpaidSweepGateForTest()
	if st, _, raw := apiReq(t, app, "GET", "/api/products", nil, ""); st != 200 {
		t.Fatalf("GET /api/products -> %d: %s", st, raw)
	}
	expectTx(o3, "cancelled", "unpaid")
	if stock(pQ) != 10 || expiredNotifs() != 3 {
		t.Fatalf("setelah pemicu produk: stok Q=%d notifikasi=%d", stock(pQ), expiredNotifs())
	}

	// ── Pemicu lazy: GET /api/transactions juga menyapu ──
	o5, _ := order(pQ, 1, false)
	shiftExpiry(o5, -5*time.Minute)
	controller.ResetUnpaidSweepGateForTest()
	if st, _, raw := apiReq(t, app, "GET", "/api/transactions", nil, buyerTok); st != 200 {
		t.Fatalf("GET /api/transactions -> %d: %s", st, raw)
	}
	expectTx(o5, "cancelled", "unpaid")
	if stock(pQ) != 10 {
		t.Fatalf("setelah pemicu transaksi: stok Q=%d", stock(pQ))
	}

	// ── Gerbang: dalam interval yang sama pemicu tidak menyapu lagi ──
	o6, _ := order(pQ, 1, false)
	shiftExpiry(o6, -5*time.Minute)
	apiReq(t, app, "GET", "/api/products", nil, "")
	expectTx(o6, "pending_payment", "unpaid")

	// ── Status pembayaran pada pesanan yang sudah disapu tidak mengembalikan stok lagi ──
	if st, b, raw := apiReq(t, app, "GET", "/api/payment/"+o1+"/status", nil, buyerTok); st != 200 || b["data"].(map[string]interface{})["status"] != "cancelled" {
		t.Fatalf("status o1 -> %d: %s", st, raw)
	}
	if stock(pP) != 9 || expiredNotifs() != 4 {
		t.Fatalf("status pembayaran memicu pengembalian ganda: stok P=%d notifikasi=%d", stock(pP), expiredNotifs())
	}

	// ── GetPaymentStatus memakai logika yang sama (tepat di batas bayar, tanpa jeda) ──
	shiftExpiry(o6, -time.Second)
	if st, b, raw := apiReq(t, app, "GET", "/api/payment/"+o6+"/status", nil, buyerTok); st != 200 || b["data"].(map[string]interface{})["status"] != "cancelled" {
		t.Fatalf("status o6 -> %d: %s", st, raw)
	}
	if stock(pQ) != 10 || expiredNotifs() != 5 || count("wallet_ledgers", bson.M{"transaction_id": oid(o6)}) != 0 {
		t.Fatalf("pembatalan lewat status: stok Q=%d notifikasi=%d", stock(pQ), expiredNotifs())
	}
}
