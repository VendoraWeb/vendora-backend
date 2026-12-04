package controller

// Daftar langkah awal penjual (Fase 2.4, acuan kartu onboarding dasbor Shopify).
// Status tiap langkah dihitung dari data yang sudah ada (ruko, produk, tema, rekening,
// voucher), tanpa koleksi baru. Langkah yang butuh fitur paket yang tidak dimiliki
// ditandai "locked": tetap tampil sebagai opsional, tapi tidak dihitung, supaya
// daftar seller paket Basic tetap bisa selesai.

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"vendora/helper"
	"vendora/model"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// OnboardingInput adalah fakta yang dibutuhkan untuk menilai langkah awal.
type OnboardingInput struct {
	Status       string            // status efektif ruko: pending | active | expired | suspended
	Plan         *model.RentalPlan // paket ruko (nil = anggap semua fitur tersedia)
	ProductCount int64             // jumlah produk ruko (cukup 0 atau 1)
	HasTheme     bool              // tampilan ruko pernah disimpan
	HasPayout    bool              // rekening penarikan tersimpan
	VoucherCount int64             // jumlah voucher ruko (cukup 0 atau 1)
}

// OnboardingStep adalah satu baris daftar centang. Target dipakai frontend untuk menautkan
// ke panel dasbor (id menu sidebar, atau aksi khusus "add-product" / "payout").
type OnboardingStep struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	Hint    string `json:"hint"`
	Done    bool   `json:"done"`
	Locked  bool   `json:"locked"`
	Feature string `json:"feature,omitempty"`
	Target  string `json:"target"`
}

// OnboardingResult: Done/Total hanya menghitung langkah yang tidak terkunci.
type OnboardingResult struct {
	Steps    []OnboardingStep `json:"steps"`
	Done     int              `json:"done"`
	Total    int              `json:"total"`
	Complete bool             `json:"complete"`
}

// onboardingSteps menilai lima langkah awal. Fungsi murni (tanpa database) agar mudah diuji.
func onboardingSteps(in OnboardingInput) OnboardingResult {
	has := func(feature string) bool { return in.Plan == nil || planHasFeature(in.Plan, feature) }
	planName := "ini"
	if in.Plan != nil && in.Plan.Name != "" {
		planName = in.Plan.Name
	}

	activeHint := "Ruko sudah tampil di katalog."
	switch in.Status {
	case "pending":
		activeHint = "Menunggu verifikasi admin."
	case "expired":
		activeHint = "Masa sewa habis. Perpanjang supaya ruko tampil lagi."
	case "suspended":
		activeHint = "Ruko ditangguhkan admin. Hubungi Bantuan."
	}

	steps := []OnboardingStep{
		{Key: "shop_active", Title: "Ruko aktif", Hint: activeHint, Done: in.Status == "active", Target: "menu-ruko"},
		{Key: "first_product", Title: "Tambah produk pertama", Hint: "Produk tampil di katalog setelah ruko aktif.",
			Done: in.ProductCount > 0, Target: "add-product"},
		{Key: "theme", Title: "Atur tampilan ruko", Hint: "Warna, logo, banner, dan tautan sosial.",
			Done: in.HasTheme, Feature: "customization", Target: "menu-tampilan"},
		{Key: "payout", Title: "Atur rekening penarikan", Hint: "Tujuan pencairan Saldo Aktif.",
			Done: in.HasPayout, Target: "payout"},
		{Key: "first_voucher", Title: "Buat voucher pertama", Hint: "Diskon ditanggung rukomu, menarik pembeli baru.",
			Done: in.VoucherCount > 0, Feature: "voucher", Target: "menu-voucher"},
	}

	res := OnboardingResult{}
	for i := range steps {
		s := &steps[i]
		if s.Feature != "" && !has(s.Feature) && !s.Done {
			s.Locked = true
			s.Hint = "Opsional: tidak termasuk paket " + planName + ". Naikkan paket untuk membukanya."
			continue
		}
		res.Total++
		if s.Done {
			res.Done++
		}
	}
	res.Steps = steps
	res.Complete = res.Done == res.Total
	return res
}

// shopOnboarding mengumpulkan fakta dari database lalu menilai langkah awal ruko ini.
func shopOnboarding(ctx context.Context, s *model.Shop) OnboardingResult {
	one := options.Count().SetLimit(1)
	products, _ := productsCol().CountDocuments(ctx, bson.M{"shop_id": s.ID}, one)
	vouchers, _ := vouchersCol().CountDocuments(ctx, bson.M{"shop_id": s.ID}, one)
	return onboardingSteps(OnboardingInput{
		Status:       effectiveStatus(s),
		Plan:         planForShop(ctx, s),
		ProductCount: products,
		HasTheme:     s.Theme != nil,
		HasPayout:    s.PayoutAccount != nil && s.PayoutAccount.AccountNumber != "",
		VoucherCount: vouchers,
	})
}

// ─── Rekening penarikan ─────────────────────────────────────────────────────

var (
	bankNameRe   = regexp.MustCompile(`^[\p{L}\p{N} .&()-]+$`)
	holderNameRe = regexp.MustCompile(`^[\p{L} .,'-]+$`)
	accountSepRe = regexp.MustCompile(`[\s-]`)
	digitsRe     = regexp.MustCompile(`^[0-9]{6,20}$`)
)

// validatePayoutAccount merapikan dan memeriksa isian rekening. Nomor boleh memakai spasi
// atau tanda hubung (dibuang); hasilnya harus 6–20 digit (rekening bank atau nomor e-wallet).
func validatePayoutAccount(bank, number, holder string) (model.PayoutAccount, string) {
	bank = strings.Join(strings.Fields(bank), " ")
	holder = strings.Join(strings.Fields(holder), " ")
	number = accountSepRe.ReplaceAllString(number, "")
	switch {
	case utf8.RuneCountInString(bank) < 2 || utf8.RuneCountInString(bank) > 40 || !bankNameRe.MatchString(bank):
		return model.PayoutAccount{}, "Nama bank / e-wallet 2–40 karakter (huruf, angka, spasi)"
	case !digitsRe.MatchString(number):
		return model.PayoutAccount{}, "Nomor rekening / HP harus 6–20 digit angka"
	case utf8.RuneCountInString(holder) < 2 || utf8.RuneCountInString(holder) > 60 || !holderNameRe.MatchString(holder):
		return model.PayoutAccount{}, "Nama pemilik rekening 2–60 huruf"
	}
	return model.PayoutAccount{BankName: bank, AccountNumber: number, AccountHolder: holder}, ""
}

// maskedPayout adalah satu-satunya bentuk rekening yang dikirim ke klien (hanya ke pemilik).
func maskedPayout(p *model.PayoutAccount) fiber.Map {
	if p == nil || p.AccountNumber == "" {
		return nil
	}
	return fiber.Map{
		"bank_name":             p.BankName,
		"account_number_masked": helper.MaskAccount(p.AccountNumber),
		"account_holder":        p.AccountHolder,
		"updated_at":            p.UpdatedAt,
	}
}

// UpdatePayoutAccount menangani PATCH /api/shop/payout-account (penjual, ruko sendiri).
// Penarikan masih simulasi; nomor lengkap hanya disimpan di server dan tidak pernah dikembalikan.
func UpdatePayoutAccount(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	var req struct {
		BankName      string `json:"bank_name"`
		AccountNumber string `json:"account_number"`
		AccountHolder string `json:"account_holder"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Invalid request payload")
	}
	acc, msg := validatePayoutAccount(req.BankName, req.AccountNumber, req.AccountHolder)
	if msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shop, err := sellerShop(ctx, user)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Sewa ruko dulu sebelum mengatur rekening")
	}
	now := primitive.NewDateTimeFromTime(time.Now())
	acc.UpdatedAt = &now
	if _, err := shopsCol().UpdateOne(ctx, bson.M{"_id": shop.ID}, bson.M{"$set": bson.M{"payout_account": acc}}); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan rekening")
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Rekening penarikan disimpan", maskedPayout(&acc))
}
