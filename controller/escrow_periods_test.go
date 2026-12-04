package controller

import (
	"strings"
	"testing"
	"time"

	"vendora/model"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Nilai periode tidak boleh berubah tanpa sengaja (dokumentasi & teks Bantuan mengacu ke sini).
func TestEscrowPeriodDefaults(t *testing.T) {
	if PaymentWindow != 15*time.Minute || DefaultPendingConfirm != 24*time.Hour || DefaultAutoComplete != 7*24*time.Hour {
		t.Fatalf("nilai bawaan berubah: bayar=%v konfirmasi=%v auto=%v", PaymentWindow, DefaultPendingConfirm, DefaultAutoComplete)
	}
	if AutoSweepMinInterval != time.Minute || AutoCompleteWorkerInterval != 5*time.Minute {
		t.Fatalf("interval penyapu berubah: %v %v", AutoSweepMinInterval, AutoCompleteWorkerInterval)
	}
	t.Setenv(EnvAutoCompleteHours, "")
	t.Setenv(EnvPendingConfirmHours, "")
	if AutoCompleteDuration() != 7*24*time.Hour || PendingConfirmDuration() != 24*time.Hour {
		t.Fatalf("tanpa env harus memakai bawaan: %v %v", AutoCompleteDuration(), PendingConfirmDuration())
	}
	if DisputeWindow() != AutoCompleteDuration() {
		t.Fatal("periode retur harus sama dengan periode auto-selesai")
	}
}

func TestEscrowPeriodEnvOverride(t *testing.T) {
	t.Setenv(EnvAutoCompleteHours, "72")
	t.Setenv(EnvPendingConfirmHours, "0.5")
	if AutoCompleteDuration() != 72*time.Hour || DisputeWindow() != 72*time.Hour {
		t.Fatalf("override auto-selesai: %v / %v", AutoCompleteDuration(), DisputeWindow())
	}
	if PendingConfirmDuration() != 30*time.Minute {
		t.Fatalf("override konfirmasi: %v", PendingConfirmDuration())
	}
	// Nilai tidak valid diabaikan, kembali ke bawaan
	for _, bad := range []string{"abc", "0", "-5", " "} {
		t.Setenv(EnvAutoCompleteHours, bad)
		t.Setenv(EnvPendingConfirmHours, bad)
		if AutoCompleteDuration() != DefaultAutoComplete || PendingConfirmDuration() != DefaultPendingConfirm {
			t.Fatalf("env %q seharusnya diabaikan", bad)
		}
	}
}

// Pembagian dana per ruko: voucher mengurangi dasar komisi, subsidi gratis ongkir mengurangi
// yang cair ke penjual tapi bukan dasar komisi. Angka contoh sama dengan docs/ALUR_DANA.md.
func TestEscrowSplitVoucherAndFreeShipping(t *testing.T) {
	shop := primitive.NewObjectID()
	other := primitive.NewObjectID()
	tx := model.Transaction{
		ID: primitive.NewObjectID(), ShopID: shop,
		Items: []model.TransactionItem{
			{ShopID: shop, Price: 100000, Quantity: 2},
		},
		SubtotalAmount: 200000, VoucherCode: "HEMAT20", VoucherDiscount: 20000, ShippingSubsidy: 15000,
		ShippingCost: 18000, CommissionRate: 0.025,
	}
	s := shopEscrowSplit(tx, shop)
	if s.Gross != 180000 || s.Tax != 4500 || s.Subsidy != 15000 {
		t.Fatalf("split salah: %+v", s)
	}
	if s.AfterCommission() != 175500 || s.SellerNet() != 160500 {
		t.Fatalf("net salah: setelah komisi=%v bersih=%v", s.AfterCommission(), s.SellerNet())
	}
	// Ruko lain tidak ikut menanggung voucher/subsidi pesanan ini
	if o := shopEscrowSplit(tx, other); o.Gross != 0 || o.Subsidy != 0 || o.SellerNet() != 0 {
		t.Fatalf("ruko lain: %+v", o)
	}
	// Komisi dibulatkan ke rupiah terdekat; tarif kosong = 2,5%
	tx2 := model.Transaction{ShopID: shop, Items: []model.TransactionItem{{ShopID: shop, Price: 33333, Quantity: 1}}}
	if s2 := shopEscrowSplit(tx2, shop); s2.Tax != 833 || s2.SellerNet() != 32500 {
		t.Fatalf("pembulatan komisi: %+v", s2)
	}
	// Paket Grow 2%
	tx.CommissionRate = 0.02
	if s3 := shopEscrowSplit(tx, shop); s3.Tax != 3600 || s3.SellerNet() != 161400 {
		t.Fatalf("komisi paket 2%%: %+v", s3)
	}
	// Konsistensi: hold = release (setelah komisi) - subsidi
	if s.AfterCommission()-s.Subsidy != s.SellerNet() {
		t.Fatal("hold harus sama dengan release dikurangi subsidi")
	}
}

// Teks ledger memuat angka yang sama dengan kolom jumlah.
func TestEscrowLedgerTexts(t *testing.T) {
	shop := primitive.NewObjectID()
	tx := model.Transaction{
		ID: primitive.NewObjectID(), ShopID: shop,
		Items:       []model.TransactionItem{{ShopID: shop, Price: 100000, Quantity: 2}},
		VoucherCode: "HEMAT20", VoucherDiscount: 20000, ShippingSubsidy: 15000,
	}
	s := shopEscrowSplit(tx, shop)
	hold, rel, ref := holdLedgerText(tx, s), releaseLedgerText(tx, s), refundLedgerText(tx, s)
	for name, want := range map[string][]string{
		hold: {"Dana ditahan", "2,5%", "Rp 4.500", "voucher HEMAT20 Rp 20.000", "Rp 15.000"},
		rel:  {"Pencairan Escrow", "Rp 4.500", "voucher HEMAT20"},
		ref:  {"Pengembalian dana", "voucher HEMAT20 Rp 20.000", "tidak ditagihkan"},
	} {
		for _, w := range want {
			if !strings.Contains(name, w) {
				t.Fatalf("teks %q tidak memuat %q", name, w)
			}
		}
	}
	// Tanpa voucher & subsidi: teks ringkas seperti sebelumnya
	plain := model.Transaction{ID: tx.ID, ShopID: shop, Items: tx.Items}
	ps := shopEscrowSplit(plain, shop)
	if strings.Contains(holdLedgerText(plain, ps), "voucher") || strings.Contains(refundLedgerText(plain, ps), "voucher") || strings.Contains(refundLedgerText(plain, ps), "ditagihkan") {
		t.Fatalf("teks tanpa voucher/subsidi: %q / %q", holdLedgerText(plain, ps), refundLedgerText(plain, ps))
	}
}
