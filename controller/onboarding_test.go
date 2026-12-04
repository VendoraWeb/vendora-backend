package controller

import (
	"strings"
	"testing"

	"vendora/model"
)

func stepByKey(r OnboardingResult, key string) OnboardingStep {
	for _, s := range r.Steps {
		if s.Key == key {
			return s
		}
	}
	return OnboardingStep{}
}

func TestOnboardingStepsBasicPlanLocksTheme(t *testing.T) {
	basic := &model.RentalPlan{Name: "Basic", Features: []string{"voucher", "free_shipping"}}

	r := onboardingSteps(OnboardingInput{Status: "pending", Plan: basic})
	if len(r.Steps) != 5 || r.Total != 4 || r.Done != 0 || r.Complete {
		t.Fatalf("ruko baru basic: %+v", r)
	}
	if th := stepByKey(r, "theme"); !th.Locked || th.Done || !strings.Contains(th.Hint, "Basic") {
		t.Fatalf("langkah tampilan seharusnya terkunci untuk Basic: %+v", th)
	}
	if a := stepByKey(r, "shop_active"); a.Done || !strings.Contains(a.Hint, "verifikasi") {
		t.Fatalf("ruko pending belum aktif: %+v", a)
	}

	// Semua langkah yang tersedia selesai -> daftar selesai walau tampilan terkunci
	r = onboardingSteps(OnboardingInput{Status: "active", Plan: basic, ProductCount: 1, HasPayout: true, VoucherCount: 1})
	if !r.Complete || r.Done != 4 || r.Total != 4 {
		t.Fatalf("basic lengkap seharusnya selesai: %+v", r)
	}

	// Tema yang tersimpan dari paket lama tetap dihitung selesai (tidak terkunci)
	r = onboardingSteps(OnboardingInput{Status: "active", Plan: basic, HasTheme: true})
	if th := stepByKey(r, "theme"); th.Locked || !th.Done || r.Total != 5 {
		t.Fatalf("tema lama di basic: %+v total=%d", th, r.Total)
	}
}

func TestOnboardingStepsGrowRequiresTheme(t *testing.T) {
	grow := &model.RentalPlan{Name: "Grow", Features: []string{"voucher", "free_shipping", "customization", "analytics"}}
	in := OnboardingInput{Status: "active", Plan: grow, ProductCount: 3, HasPayout: true, VoucherCount: 2}
	r := onboardingSteps(in)
	if r.Complete || r.Done != 4 || r.Total != 5 || stepByKey(r, "theme").Locked {
		t.Fatalf("grow tanpa tema belum selesai: %+v", r)
	}
	in.HasTheme = true
	if r = onboardingSteps(in); !r.Complete || r.Done != 5 {
		t.Fatalf("grow lengkap: %+v", r)
	}
	// Ruko kedaluwarsa membuat langkah 1 kembali belum selesai
	in.Status = "expired"
	if r = onboardingSteps(in); r.Complete || stepByKey(r, "shop_active").Done {
		t.Fatalf("ruko expired: %+v", r)
	}
	// Paket tanpa fitur voucher: langkah voucher terkunci, bukan penghalang
	noVoucher := &model.RentalPlan{Name: "Mini", Features: []string{"customization"}}
	r = onboardingSteps(OnboardingInput{Status: "active", Plan: noVoucher, ProductCount: 1, HasTheme: true, HasPayout: true})
	if !r.Complete || !stepByKey(r, "first_voucher").Locked {
		t.Fatalf("voucher terkunci: %+v", r)
	}
	// Setiap langkah punya tujuan tautan
	for _, s := range r.Steps {
		if s.Target == "" || s.Title == "" {
			t.Fatalf("langkah tanpa tautan/judul: %+v", s)
		}
	}
}

func TestValidatePayoutAccount(t *testing.T) {
	acc, msg := validatePayoutAccount("  Bank  BCA ", "8800-1234 5678", " Siti  Aminah ")
	if msg != "" || acc.BankName != "Bank BCA" || acc.AccountNumber != "880012345678" || acc.AccountHolder != "Siti Aminah" {
		t.Fatalf("rekening valid: %+v %q", acc, msg)
	}
	if _, msg := validatePayoutAccount("GoPay", "081234567890", "Budi O'Neil"); msg != "" {
		t.Fatalf("e-wallet valid ditolak: %q", msg)
	}
	bad := [][3]string{
		{"", "1234567890", "Siti"},                      // bank kosong
		{"<script>", "1234567890", "Siti"},              // bank berisi tag
		{"BCA", "12345", "Siti"},                        // terlalu pendek
		{"BCA", "123456789012345678901", "Siti"},        // terlalu panjang
		{"BCA", "12ab567890", "Siti"},                   // bukan angka
		{"BCA", "1234567890", "S"},                      // pemilik terlalu pendek
		{"BCA", "1234567890", "<img src=x onerror=1>"},  // pemilik berisi tag
		{strings.Repeat("B", 41), "1234567890", "Siti"}, // bank terlalu panjang
	}
	for _, b := range bad {
		if _, msg := validatePayoutAccount(b[0], b[1], b[2]); msg == "" {
			t.Fatalf("seharusnya ditolak: %q", b)
		}
	}
	// Bentuk yang dikirim ke klien hanya nomor tersamar
	m := maskedPayout(&acc)
	if m["account_number_masked"] == "880012345678" || !strings.HasSuffix(m["account_number_masked"].(string), "678") {
		t.Fatalf("nomor harus tersamar: %+v", m)
	}
	if _, has := m["account_number"]; has {
		t.Fatal("nomor lengkap tidak boleh ada di bentuk klien")
	}
	if maskedPayout(nil) != nil {
		t.Fatal("tanpa rekening -> nil")
	}
}
