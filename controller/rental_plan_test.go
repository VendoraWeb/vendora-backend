package controller

import (
	"testing"

	"vendora/model"
)

func TestBuildPlanQuote(t *testing.T) {
	grow := model.RentalPlan{Code: "grow", Name: "Grow", PricePerMonth: 900000, TrialDays: 14, FirstRentDiscountPercent: 20}
	q := buildPlanQuote(grow, 30, true)
	if q.Subtotal != 900000 || q.Discount != 180000 || q.Total != 720000 || q.TrialDays != 14 || q.TotalDays != 44 {
		t.Fatalf("sewa pertama grow salah: %+v", q)
	}
	q = buildPlanQuote(grow, 90, false)
	if q.Subtotal != 2700000 || q.Discount != 0 || q.Total != 2700000 || q.TrialDays != 0 || q.TotalDays != 90 {
		t.Fatalf("perpanjangan tanpa uji coba salah: %+v", q)
	}
	if q := buildPlanQuote(grow, 7, false); q.Total != 210000 || q.DailyRate != 30000 {
		t.Fatalf("harga harian prorata salah: %+v", q)
	}
	free := model.RentalPlan{PricePerMonth: 100000, FirstRentDiscountPercent: 100}
	if q := buildPlanQuote(free, 30, true); q.Total != 0 {
		t.Fatalf("diskon 100%% seharusnya gratis: %+v", q)
	}
}

func TestValidatePlan(t *testing.T) {
	ok := model.RentalPlan{Code: "basic-2", Name: "Basic 2", PricePerMonth: 300000, CommissionRate: 0.025, Features: []string{"voucher"}}
	if msg := validatePlan(ok); msg != "" {
		t.Fatalf("paket valid ditolak: %s", msg)
	}
	bad := map[string]func(p *model.RentalPlan){
		"kode huruf besar": func(p *model.RentalPlan) { p.Code = "Basic" },
		"nama kosong":      func(p *model.RentalPlan) { p.Name = " " },
		"harga negatif":    func(p *model.RentalPlan) { p.PricePerMonth = -1 },
		"komisi > 20%":     func(p *model.RentalPlan) { p.CommissionRate = 0.3 },
		"uji coba > 90":    func(p *model.RentalPlan) { p.TrialDays = 91 },
		"diskon > 100":     func(p *model.RentalPlan) { p.FirstRentDiscountPercent = 101 },
		"fitur asing":      func(p *model.RentalPlan) { p.Features = []string{"live"} },
		"batas produk < 0": func(p *model.RentalPlan) { p.MaxProducts = -1 },
	}
	for name, mutate := range bad {
		p := ok
		mutate(&p)
		if validatePlan(p) == "" {
			t.Fatalf("%s seharusnya ditolak", name)
		}
	}
}

func TestPlanLimitsAndFeeRate(t *testing.T) {
	p := &model.RentalPlan{Name: "Mini", MaxProducts: 2, Features: []string{"voucher"}}
	if productLimitReason(p, 1) != "" || productLimitReason(p, 2) == "" {
		t.Fatal("batas produk salah")
	}
	if productLimitReason(&model.RentalPlan{MaxProducts: 0}, 10000) != "" {
		t.Fatal("0 seharusnya tanpa batas")
	}
	if !planHasFeature(p, "voucher") || planHasFeature(p, "analytics") {
		t.Fatal("planHasFeature salah")
	}
	if txFeeRate(model.Transaction{}) != PlatformFeeRate || txFeeRate(model.Transaction{CommissionRate: 0.015}) != 0.015 {
		t.Fatal("txFeeRate salah: pesanan lama harus 2,5%, pesanan baru memakai tarif tersimpan")
	}
	for in, want := range map[float64]string{0.025: "2,5%", 0.02: "2%", 0.015: "1,5%", 0.1: "10%"} {
		if got := feePercentText(in); got != want {
			t.Fatalf("feePercentText(%v) = %q, mau %q", in, got, want)
		}
	}
}
