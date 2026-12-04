package controller

import (
	"testing"
	"time"

	"vendora/model"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func dt(t time.Time) primitive.DateTime { return primitive.NewDateTimeFromTime(t) }

func baseVoucher() model.Voucher {
	now := time.Now()
	return model.Voucher{
		Code: "HEMAT10", Type: "percent", Value: 10, MaxDiscount: 15000, MinSpend: 100000,
		Quota: 10, PerBuyerLimit: 1, Active: true,
		StartsAt: dt(now.Add(-time.Hour)), EndsAt: dt(now.Add(24 * time.Hour)),
	}
}

func TestValidateVoucher(t *testing.T) {
	if msg := validateVoucher(baseVoucher()); msg != "" {
		t.Fatalf("voucher valid ditolak: %s", msg)
	}
	bad := map[string]func(v *model.Voucher){
		"kode pendek":            func(v *model.Voucher) { v.Code = "AB" },
		"kode simbol":            func(v *model.Voucher) { v.Code = "HEMAT-10" },
		"tipe asing":             func(v *model.Voucher) { v.Type = "cashback" },
		"persen > 90":            func(v *model.Voucher) { v.Value = 95 },
		"persen tanpa batas":     func(v *model.Voucher) { v.MaxDiscount = 0 },
		"tetap < 1000":           func(v *model.Voucher) { v.Type, v.Value, v.MaxDiscount = "fixed", 500, 0 },
		"tetap > min belanja":    func(v *model.Voucher) { v.Type, v.Value, v.MinSpend = "fixed", 150000, 100000 },
		"kuota 0":                func(v *model.Voucher) { v.Quota = 0 },
		"per pembeli > kuota":    func(v *model.Voucher) { v.PerBuyerLimit = 11 },
		"kuota < terpakai":       func(v *model.Voucher) { v.UsedCount = 11 },
		"berakhir sebelum mulai": func(v *model.Voucher) { v.EndsAt = dt(v.StartsAt.Time().Add(-time.Minute)) },
		"lebih dari setahun":     func(v *model.Voucher) { v.EndsAt = dt(v.StartsAt.Time().Add(400 * 24 * time.Hour)) },
	}
	for name, mutate := range bad {
		v := baseVoucher()
		mutate(&v)
		if validateVoucher(v) == "" {
			t.Fatalf("%s seharusnya ditolak", name)
		}
	}
}

func TestComputeVoucherDiscount(t *testing.T) {
	now := time.Now()
	v := baseVoucher()
	if d, msg := computeVoucherDiscount(v, 120000, now); msg != "" || d != 12000 {
		t.Fatalf("10%% dari 120.000 = 12.000, dapat %v %q", d, msg)
	}
	if d, _ := computeVoucherDiscount(v, 500000, now); d != 15000 {
		t.Fatalf("batas maksimal 15.000 tidak dipakai, dapat %v", d)
	}
	if d, _ := computeVoucherDiscount(v, 123456, now); d != 12345 {
		t.Fatalf("potongan harus dibulatkan ke bawah, dapat %v", d)
	}
	fixed := v
	fixed.Type, fixed.Value, fixed.MaxDiscount, fixed.MinSpend = "fixed", 20000, 0, 0
	if d, _ := computeVoucherDiscount(fixed, 15000, now); d != 15000 {
		t.Fatalf("potongan tidak boleh melebihi subtotal, dapat %v", d)
	}
	cases := map[string]func(v *model.Voucher) float64{
		"di bawah minimal": func(v *model.Voucher) float64 { return 99999 },
		"nonaktif":         func(v *model.Voucher) float64 { v.Active = false; return 200000 },
		"kedaluwarsa":      func(v *model.Voucher) float64 { v.EndsAt = dt(now.Add(-time.Minute)); return 200000 },
		"belum mulai":      func(v *model.Voucher) float64 { v.StartsAt = dt(now.Add(time.Hour)); return 200000 },
		"kuota habis":      func(v *model.Voucher) float64 { v.UsedCount = v.Quota; return 200000 },
	}
	for name, mutate := range cases {
		x := baseVoucher()
		sub := mutate(&x)
		if d, msg := computeVoucherDiscount(x, sub, now); msg == "" || d != 0 {
			t.Fatalf("%s seharusnya ditolak, dapat %v %q", name, d, msg)
		}
	}
}

func TestEscrowGrossWithVoucher(t *testing.T) {
	shop := primitive.NewObjectID()
	tx := model.Transaction{
		ShopID: shop, VoucherDiscount: 15000,
		Items: []model.TransactionItem{{ShopID: shop, Price: 100000, Quantity: 2}},
	}
	if g := escrowGrossByShop(tx)[shop]; g != 185000 {
		t.Fatalf("dasar escrow harus 200.000 - 15.000 = 185.000, dapat %v", g)
	}
	tx.SubtotalAmount = 200000
	if g := OrderGoodsPaid(tx); g != 185000 {
		t.Fatalf("OrderGoodsPaid salah: %v", g)
	}
	// Pesanan lama multi-ruko tanpa voucher tetap dihitung per ruko
	other := primitive.NewObjectID()
	legacy := model.Transaction{Items: []model.TransactionItem{{ShopID: shop, Price: 5000, Quantity: 1}, {ShopID: other, Price: 7000, Quantity: 2}}}
	m := escrowGrossByShop(legacy)
	if m[shop] != 5000 || m[other] != 14000 {
		t.Fatalf("pesanan lama salah: %v", m)
	}
}

func TestFormatRupiah(t *testing.T) {
	for in, want := range map[float64]string{0: "0", 999: "999", 1000: "1.000", 150000: "150.000", 1234567: "1.234.567"} {
		if got := formatRupiah(in); got != want {
			t.Fatalf("formatRupiah(%v) = %q, mau %q", in, got, want)
		}
	}
}
