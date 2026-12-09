package controller

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"vendora/config"
	"vendora/helper"
	"vendora/model"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// ─── Paket sewa bertingkat + uji coba (acuan: paket Shopify) ────────────────
// Harga sewa, batas produk, dan komisi mengikuti paket ruko. Paket bawaan "basic"
// sama dengan tarif lama (Rp 15.000/hari, komisi 2,5%) sehingga ruko & pesanan lama
// tidak berubah. Komisi disimpan di setiap transaksi saat checkout supaya perubahan
// tarif paket tidak mengubah hitungan escrow pesanan yang sudah berjalan.
// Uji coba (hari gratis + diskon sewa pertama) hanya sekali per penjual: dijaga indeks
// unik owner_id di koleksi plan_trials.

const daysPerPlanMonth = 30

// Fitur yang bisa dibatasi per paket.
var planFeatures = map[string]string{
	"voucher":       "Voucher toko",
	"free_shipping": "Gratis ongkir",
	"customization": "Kustomisasi tampilan ruko",
	"analytics":     "Analitik penjual",
}

var planCodeRe = regexp.MustCompile(`^[a-z0-9-]{2,20}$`)

func plansCol() *mongo.Collection  { return config.DB.Collection("rental_plans") }
func trialsCol() *mongo.Collection { return config.DB.Collection("plan_trials") }

// defaultPlans: paket awal bila koleksi masih kosong. Admin bisa mengubahnya kapan saja.
func defaultPlans(now primitive.DateTime) []model.RentalPlan {
	return []model.RentalPlan{
		{Code: "basic", Name: "Basic", Description: "Untuk mulai berjualan", PricePerMonth: dailyRent * daysPerPlanMonth,
			MaxProducts: 100, CommissionRate: PlatformFeeRate, Features: []string{"voucher", "free_shipping"},
			TrialDays: 7, Active: true, IsDefault: true, SortOrder: 1, CreatedAt: now},
		{Code: "grow", Name: "Grow", Description: "Untuk toko yang sedang tumbuh", PricePerMonth: 900000,
			MaxProducts: 500, CommissionRate: 0.02, Features: []string{"voucher", "free_shipping", "customization", "analytics"},
			TrialDays: 14, FirstRentDiscountPercent: 20, Active: true, SortOrder: 2, CreatedAt: now},
		{Code: "advanced", Name: "Advanced", Description: "Untuk toko dengan katalog besar", PricePerMonth: 2000000,
			MaxProducts: 0, CommissionRate: 0.015, Features: []string{"voucher", "free_shipping", "customization", "analytics"},
			TrialDays: 14, FirstRentDiscountPercent: 20, Active: true, SortOrder: 3, CreatedAt: now},
	}
}

// ─── Perhitungan (murni) ─────────────────────────────────────────────────────

// PlanQuote adalah rincian harga sewa satu paket.
type PlanQuote struct {
	PlanID    primitive.ObjectID `json:"plan_id"`
	PlanCode  string             `json:"plan_code"`
	PlanName  string             `json:"plan_name"`
	Days      int                `json:"days"`       // hari yang dibayar
	DailyRate float64            `json:"daily_rate"` // harga per hari (dibulatkan)
	Subtotal  float64            `json:"subtotal"`
	Discount  float64            `json:"discount"`   // diskon sewa pertama
	TrialDays int                `json:"trial_days"` // hari gratis tambahan
	TotalDays int                `json:"total_days"` // masa sewa yang didapat
	Total     float64            `json:"total"`      // yang dibayar
	// Harga adaptif kuota kategori (category_quota.go). Kosong bila kategori tidak dinilai.
	Category   string  `json:"category,omitempty"`
	Multiplier float64 `json:"multiplier,omitempty"` // pengali harga saat ini
	BaseTotal  float64 `json:"base_total,omitempty"` // total sebelum pengali
}

// buildPlanQuote menghitung harga sewa. firstRent = sewa pertama penjual yang belum pernah
// memakai uji coba: mendapat hari gratis & diskon dari paket.
func buildPlanQuote(p model.RentalPlan, days int, firstRent bool) PlanQuote {
	subtotal := math.Round(p.PricePerMonth * float64(days) / daysPerPlanMonth)
	q := PlanQuote{
		PlanID: p.ID, PlanCode: p.Code, PlanName: p.Name, Days: days,
		DailyRate: math.Round(p.PricePerMonth / daysPerPlanMonth), Subtotal: subtotal, TotalDays: days,
	}
	if firstRent {
		if p.FirstRentDiscountPercent > 0 {
			q.Discount = math.Floor(subtotal * float64(p.FirstRentDiscountPercent) / 100)
		}
		q.TrialDays = p.TrialDays
		q.TotalDays = days + p.TrialDays
	}
	q.Total = subtotal - q.Discount
	return q
}

// validatePlan memeriksa isian paket dari admin. Pesan galat ("" bila valid).
func validatePlan(p model.RentalPlan) string {
	switch {
	case !planCodeRe.MatchString(p.Code):
		return "Kode paket 2–20 huruf kecil, angka, atau tanda hubung"
	case strings.TrimSpace(p.Name) == "":
		return "Nama paket wajib diisi"
	case p.PricePerMonth < 0:
		return "Harga paket tidak boleh negatif"
	case p.MaxProducts < 0:
		return "Batas produk tidak boleh negatif (0 = tanpa batas)"
	case p.CommissionRate < 0 || p.CommissionRate > 0.2:
		return "Komisi 0–20%"
	case p.TrialDays < 0 || p.TrialDays > 90:
		return "Hari uji coba 0–90"
	case p.FirstRentDiscountPercent < 0 || p.FirstRentDiscountPercent > 100:
		return "Diskon sewa pertama 0–100%"
	}
	for _, f := range p.Features {
		if _, ok := planFeatures[f]; !ok {
			return "Fitur paket tidak dikenal: " + f
		}
	}
	return ""
}

func planHasFeature(p *model.RentalPlan, feature string) bool {
	for _, f := range p.Features {
		if f == feature {
			return true
		}
	}
	return false
}

// productLimitReason: alasan menolak tambah produk karena batas paket ("" = boleh).
func productLimitReason(p *model.RentalPlan, current int) string {
	if p == nil || p.MaxProducts <= 0 || current < p.MaxProducts {
		return ""
	}
	return fmt.Sprintf("Paket %s maksimal %d produk. Hapus produk lain atau naikkan paket di menu Sewa ruko.", p.Name, p.MaxProducts)
}

// txFeeRate: tarif komisi pesanan. Pesanan lama tanpa tarif tersimpan memakai 2,5%.
func txFeeRate(t model.Transaction) float64 {
	if t.CommissionRate > 0 {
		return t.CommissionRate
	}
	return PlatformFeeRate
}

// feePercentText: 0.025 → "2,5%".
func feePercentText(rate float64) string {
	return strings.Replace(strconv.FormatFloat(math.Round(rate*1000)/10, 'f', -1, 64), ".", ",", 1) + "%"
}

// ─── Akses database ──────────────────────────────────────────────────────────

func defaultPlan(ctx context.Context) *model.RentalPlan {
	var p model.RentalPlan
	if config.DB != nil {
		if err := plansCol().FindOne(ctx, bson.M{"is_default": true}).Decode(&p); err == nil {
			return &p
		}
	}
	// cadangan bila koleksi belum di-seed: tarif lama
	d := defaultPlans(primitive.NewDateTimeFromTime(time.Now()))[0]
	return &d
}

// planForShop: paket ruko; ruko lama tanpa paket memakai paket bawaan.
func planForShop(ctx context.Context, s *model.Shop) *model.RentalPlan {
	if s != nil && !s.PlanID.IsZero() && config.DB != nil {
		var p model.RentalPlan
		if err := plansCol().FindOne(ctx, bson.M{"_id": s.PlanID}).Decode(&p); err == nil {
			return &p
		}
	}
	return defaultPlan(ctx)
}

// findPlan mencari paket aktif dari kode atau ID ("" = paket bawaan).
func findPlan(ctx context.Context, ref string) (*model.RentalPlan, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || config.DB == nil {
		return defaultPlan(ctx), nil
	}
	filter := bson.M{"code": strings.ToLower(ref), "active": true}
	if oid, err := primitive.ObjectIDFromHex(ref); err == nil {
		filter = bson.M{"_id": oid, "active": true}
	}
	var p model.RentalPlan
	if err := plansCol().FindOne(ctx, filter).Decode(&p); err != nil {
		return nil, err
	}
	return &p, nil
}

// trialAvailable: penjual ini belum pernah memakai uji coba.
func trialAvailable(ctx context.Context, ownerID primitive.ObjectID) bool {
	if ownerID.IsZero() || config.DB == nil {
		return true
	}
	n, _ := trialsCol().CountDocuments(ctx, bson.M{"owner_id": ownerID})
	return n == 0
}

// claimTrial mencatat pemakaian uji coba secara atomik. false bila sudah pernah dipakai.
func claimTrial(ctx context.Context, ownerID, shopID, planID primitive.ObjectID) bool {
	_, err := trialsCol().InsertOne(ctx, model.PlanTrial{
		ID: primitive.NewObjectID(), OwnerID: ownerID, ShopID: shopID, PlanID: planID,
		CreatedAt: primitive.NewDateTimeFromTime(time.Now()),
	})
	return err == nil
}

func planSummary(p *model.RentalPlan) fiber.Map {
	return fiber.Map{
		"id": p.ID, "code": p.Code, "name": p.Name, "commission_rate": p.CommissionRate,
		"max_products": p.MaxProducts, "features": p.Features, "price_per_month": p.PricePerMonth,
	}
}

// ─── Handler ─────────────────────────────────────────────────────────────────

// ListPlans menangani GET /api/plans: paket aktif (publik). Admin dengan ?all=1 melihat semua.
func ListPlans(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	filter := bson.M{"active": true}
	if c.Query("all") == "1" && isAdmin(currentUser(c)) {
		filter = bson.M{}
	}
	cur, err := plansCol().Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "sort_order", Value: 1}, {Key: "price_per_month", Value: 1}}))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat paket")
	}
	plans := []model.RentalPlan{}
	_ = cur.All(ctx, &plans)
	cur.Close(ctx)
	trial := true
	if u := currentUser(c); u != nil {
		trial = trialAvailable(ctx, u.ID)
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Paket sewa", fiber.Map{"plans": plans, "features": planFeatures, "trial_available": trial})
}

type planReq struct {
	Code                     *string   `json:"code"`
	Name                     *string   `json:"name"`
	Description              *string   `json:"description"`
	PricePerMonth            *float64  `json:"price_per_month"`
	MaxProducts              *int      `json:"max_products"`
	CommissionRate           *float64  `json:"commission_rate"`
	Features                 *[]string `json:"features"`
	TrialDays                *int      `json:"trial_days"`
	FirstRentDiscountPercent *int      `json:"first_rent_discount_percent"`
	Active                   *bool     `json:"active"`
	IsDefault                *bool     `json:"is_default"`
	SortOrder                *int      `json:"sort_order"`
}

func (r planReq) apply(p *model.RentalPlan, creating bool) {
	if creating && r.Code != nil {
		p.Code = strings.ToLower(strings.TrimSpace(*r.Code))
	}
	if r.Name != nil {
		p.Name = strings.TrimSpace(*r.Name)
	}
	if r.Description != nil {
		p.Description = strings.TrimSpace(*r.Description)
	}
	if r.PricePerMonth != nil {
		p.PricePerMonth = math.Round(*r.PricePerMonth)
	}
	if r.MaxProducts != nil {
		p.MaxProducts = *r.MaxProducts
	}
	if r.CommissionRate != nil {
		p.CommissionRate = *r.CommissionRate
	}
	if r.Features != nil {
		p.Features = *r.Features
	}
	if r.TrialDays != nil {
		p.TrialDays = *r.TrialDays
	}
	if r.FirstRentDiscountPercent != nil {
		p.FirstRentDiscountPercent = *r.FirstRentDiscountPercent
	}
	if r.Active != nil {
		p.Active = *r.Active
	}
	if r.IsDefault != nil {
		p.IsDefault = *r.IsDefault
	}
	if r.SortOrder != nil {
		p.SortOrder = *r.SortOrder
	}
	if p.Features == nil {
		p.Features = []string{}
	}
}

// makeOnlyDefault: hanya satu paket bawaan; paket bawaan wajib aktif.
func makeOnlyDefault(ctx context.Context, id primitive.ObjectID) {
	_, _ = plansCol().UpdateMany(ctx, bson.M{"_id": bson.M{"$ne": id}}, bson.M{"$set": bson.M{"is_default": false}})
}

// CreatePlan menangani POST /api/admin/plans.
func CreatePlan(c *fiber.Ctx) error {
	var req planReq
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Invalid request payload")
	}
	p := model.RentalPlan{ID: primitive.NewObjectID(), Active: true, CommissionRate: PlatformFeeRate, CreatedAt: primitive.NewDateTimeFromTime(time.Now())}
	req.apply(&p, true)
	if msg := validatePlan(p); msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	if p.IsDefault && !p.Active {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Paket bawaan harus aktif")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := plansCol().InsertOne(ctx, p); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return helper.ErrorResponse(c, fiber.StatusConflict, "Kode paket sudah dipakai")
		}
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan paket")
	}
	if p.IsDefault {
		makeOnlyDefault(ctx, p.ID)
	}
	invalidatePlanCache()
	return helper.SuccessResponse(c, fiber.StatusCreated, "Paket dibuat", p)
}

// UpdatePlan menangani PATCH /api/admin/plans/:id. Ruko yang sedang memakai paket ini ikut
// tarif baru pada pesanan & perpanjangan berikutnya; pesanan yang sudah ada tidak berubah.
func UpdatePlan(c *fiber.Ctx) error {
	oid, err := primitive.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "ID paket tidak valid")
	}
	var req planReq
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Invalid request payload")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var p model.RentalPlan
	if err := plansCol().FindOne(ctx, bson.M{"_id": oid}).Decode(&p); err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Paket tidak ditemukan")
	}
	wasDefault := p.IsDefault
	req.apply(&p, false)
	if msg := validatePlan(p); msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	if wasDefault && !p.IsDefault {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Jadikan paket lain sebagai bawaan dulu")
	}
	if p.IsDefault && !p.Active {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Paket bawaan harus aktif")
	}
	if _, err := plansCol().ReplaceOne(ctx, bson.M{"_id": oid}, p); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan paket")
	}
	if p.IsDefault && !wasDefault {
		makeOnlyDefault(ctx, p.ID)
	}
	invalidatePlanCache()
	return helper.SuccessResponse(c, fiber.StatusOK, "Paket diperbarui", p)
}

// EnsureRentalPlans: indeks, paket bawaan (bila kosong), dan migrasi ruko lama ke paket
// bawaan. Migrasi hanya mengisi plan_id; harga & masa sewa ruko tidak disentuh.
func EnsureRentalPlans() {
	if config.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, _ = plansCol().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "code", Value: 1}}, Options: options.Index().SetUnique(true)},
	})
	_, _ = trialsCol().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "owner_id", Value: 1}}, Options: options.Index().SetUnique(true)},
	})
	if n, err := plansCol().CountDocuments(ctx, bson.M{}); err == nil && n == 0 {
		docs := []interface{}{}
		for _, p := range defaultPlans(primitive.NewDateTimeFromTime(time.Now())) {
			p.ID = primitive.NewObjectID()
			docs = append(docs, p)
		}
		_, _ = plansCol().InsertMany(ctx, docs, options.InsertMany().SetOrdered(false))
	}
	if d := defaultPlan(ctx); !d.ID.IsZero() {
		_, _ = shopsCol().UpdateMany(ctx, bson.M{"plan_id": bson.M{"$exists": false}}, bson.M{"$set": bson.M{"plan_id": d.ID}})
	}
}
