package controller

import (
	"context"
	"fmt"
	"math"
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

// ─── Kuota ruko per kategori, harga sewa adaptif, kursi cadangan (K1–K3) ────
// K1: admin membatasi jumlah ruko per kategori; bila penuh, sewa ditolak 409 dan penjual
//     bisa masuk daftar tunggu.
// K2: harga sewa naik linear saat okupansi kategori di atas ambang; dihitung server dan
//     dikunci di ruko untuk masa sewa yang dibayar.
// K3: sebagian kursi (premium_slots) hanya untuk Toko Terpercaya. Karena satu penjual hanya
//     punya satu ruko dan ruko baru belum punya tier, kursi cadangan HANYA efektif saat
//     perpanjangan; sewa baru selalu memakai kapasitas toko biasa.
// Angka-angka ada di kategori_quota_config.go. Aturan bisnis = fungsi murni di bawah.

// UnlimitedSeats: kapasitas tanpa batas.
const UnlimitedSeats = -1

func categoryQuotasCol() *mongo.Collection   { return config.DB.Collection("category_quotas") }
func categoryWaitlistCol() *mongo.Collection { return config.DB.Collection("category_waitlist") }

// ─── Fungsi murni ────────────────────────────────────────────────────────────

// CapacityFor: kursi yang boleh dipakai satu jenis toko. total 0 = tanpa batas.
// Toko terpercaya boleh memakai semua kursi; toko biasa tidak boleh memakai kursi cadangan.
func CapacityFor(total, premium int, trusted bool) int {
	if total <= 0 {
		return UnlimitedSeats
	}
	if trusted {
		return total
	}
	if c := total - premium; c > 0 {
		return c
	}
	return 0
}

// SeatAllowed: ruko boleh mendapat kursi bila jumlah ruko di depannya < kapasitas.
func SeatAllowed(ahead, capacity int) bool {
	return capacity == UnlimitedSeats || ahead < capacity
}

// RemainingSeats: sisa kursi (UnlimitedSeats bila tanpa batas, tidak pernah negatif).
func RemainingSeats(occupied, capacity int) int {
	if capacity == UnlimitedSeats {
		return UnlimitedSeats
	}
	if r := capacity - occupied; r > 0 {
		return r
	}
	return 0
}

// PriceMultiplier: pengali harga sewa dengan konfigurasi aktif (env).
func PriceMultiplier(occupied, total int) float64 {
	return priceMultiplierWith(occupied, total, loadQuotaConfig())
}

// priceMultiplierWith: 1.0 bila tanpa batas atau okupansi <= ambang; di atas ambang naik
// linear sampai 1 + PriceMaxSurge saat penuh (okupansi > 100% dianggap penuh).
func priceMultiplierWith(occupied, total int, cfg QuotaConfig) float64 {
	if total <= 0 || occupied <= 0 {
		return 1
	}
	r := math.Min(float64(occupied)/float64(total), 1)
	if r <= cfg.PriceThreshold {
		return 1
	}
	m := 1 + cfg.PriceMaxSurge*(r-cfg.PriceThreshold)/(1-cfg.PriceThreshold)
	return math.Round(m*10000) / 10000
}

// floorRupiah: bulatkan ke bawah ke rupiah penuh (epsilon menahan galat float, mis. 299999.99999).
func floorRupiah(x float64) float64 { return math.Floor(x + 1e-6) }

// ApplyMultiplier: total sewa = total paket (setelah diskon) × pengali, dibulatkan ke bawah.
func ApplyMultiplier(q PlanQuote, m float64) PlanQuote {
	if m <= 0 {
		m = 1
	}
	q.BaseTotal = q.Total
	q.Multiplier = m
	q.Total = floorRupiah(q.Total * m)
	return q
}

// priceChanged: harga server lebih mahal dari yang dilihat penjual (quoted 0 = tidak dicek).
func priceChanged(quoted, total float64) bool { return quoted > 0 && total > quoted }

// HoldsSeat: ruko memegang kursi kategorinya. Ditolak/ditutup tidak; ditangguhkan & menunggu
// verifikasi tetap; selain itu selama masa sewa belum lewat lebih dari graceDays.
func HoldsSeat(status string, expires, now time.Time, graceDays int) bool {
	switch status {
	case "rejected", "closed":
		return false
	case "suspended", "pending":
		return true
	}
	return !expires.Before(now.AddDate(0, 0, -graceDays))
}

// occupiedMatch: filter Mongo yang setara dengan HoldsSeat (tanpa syarat kategori).
func occupiedMatch(now time.Time, graceDays int) bson.M {
	return bson.M{
		"status": bson.M{"$nin": []string{"rejected", "closed"}},
		"$or": []bson.M{
			{"status": bson.M{"$in": []string{"suspended", "pending"}}},
			{"rental_expires": bson.M{"$gte": primitive.NewDateTimeFromTime(now.AddDate(0, 0, -graceDays))}},
		},
	}
}

func normalizeCategory(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func validQuotaCategory(cat string) bool {
	for _, k := range QuotaCategories {
		if k == cat {
			return true
		}
	}
	return false
}

// validateQuota: pesan galat isian admin ("" bila valid).
func validateQuota(total, premium int) string {
	switch {
	case total < 0 || total > maxQuotaSlots:
		return fmt.Sprintf("Total kursi 0–%d (0 = tanpa batas)", maxQuotaSlots)
	case premium < 0:
		return "Kursi cadangan tidak boleh negatif"
	case total == 0 && premium > 0:
		return "Kategori tanpa batas tidak bisa punya kursi cadangan"
	case premium > total:
		return "Kursi cadangan tidak boleh melebihi total kursi"
	}
	return ""
}

func categoryFullMsg(cat string) string {
	return "Kuota kategori " + cat + " sudah penuh. Masuk daftar tunggu untuk kategori ini."
}

// ─── Akses database ──────────────────────────────────────────────────────────

// loadCategoryQuota: kuota kategori; dokumen kosong (tanpa batas) bila belum diatur.
func loadCategoryQuota(ctx context.Context, cat string) model.CategoryQuota {
	q := model.CategoryQuota{Category: cat}
	_ = categoryQuotasCol().FindOne(ctx, bson.M{"category": cat}).Decode(&q)
	return q
}

// countOccupied: ruko pemegang kursi di kategori, ditambah syarat extra (mis. _id).
func countOccupied(ctx context.Context, cat string, extra bson.M) int {
	f := occupiedMatch(time.Now(), loadQuotaConfig().ExpiredGraceDays)
	f["category"] = cat
	for k, v := range extra {
		f[k] = v
	}
	n, _ := shopsCol().CountDocuments(ctx, f)
	return int(n)
}

// rentSeat: hasil penilaian kursi & harga satu kategori untuk satu ruko.
type rentSeat struct {
	Allowed    bool
	Multiplier float64
}

// newRentSeat: penilaian sebelum sewa baru (penjual baru = toko biasa, lihat K3 di atas).
func newRentSeat(ctx context.Context, cat string) (rentSeat, model.CategoryQuota) {
	qc := loadCategoryQuota(ctx, cat)
	if qc.TotalSlots <= 0 {
		return rentSeat{Allowed: true, Multiplier: 1}, qc
	}
	occ := countOccupied(ctx, cat, nil)
	return rentSeat{
		Allowed:    SeatAllowed(occ, CapacityFor(qc.TotalSlots, qc.PremiumSlots, false)),
		Multiplier: PriceMultiplier(occ, qc.TotalSlots),
	}, qc
}

// verifyNewSeat: dipanggil SETELAH ruko baru disimpan. Ruko mendapat kursi bila jumlah
// pemegang kursi dengan _id lebih kecil < kapasitas, sehingga dua penjual yang berebut kursi
// terakhir sepakat siapa yang menang. Bukan jaminan mutlak: ObjectID dibuat sebelum insert,
// jadi pada kasus langka urutan _id bisa berbeda dengan urutan masuk (lihat laporan risiko).
func verifyNewSeat(ctx context.Context, cat string, qc model.CategoryQuota, shopID primitive.ObjectID) bool {
	if qc.TotalSlots <= 0 {
		return true
	}
	ahead := countOccupied(ctx, cat, bson.M{"_id": bson.M{"$lt": shopID}})
	return SeatAllowed(ahead, CapacityFor(qc.TotalSlots, qc.PremiumSlots, false))
}

// renewSeat: penilaian perpanjangan. Ruko yang masih memegang kursi dinilai menurut
// senioritas (_id lebih kecil di depan), jadi bila admin menurunkan kuota, ruko paling lama
// yang bertahan. Ruko yang sudah lewat masa tenggang dinilai seperti pendatang baru.
// K3: hanya di sini tier Toko Terpercaya bisa memakai kursi cadangan.
func renewSeat(ctx context.Context, s *model.Shop) rentSeat {
	if s.Category == "" {
		return rentSeat{Allowed: true, Multiplier: 1}
	}
	qc := loadCategoryQuota(ctx, s.Category)
	if qc.TotalSlots <= 0 {
		return rentSeat{Allowed: true, Multiplier: 1}
	}
	others := countOccupied(ctx, s.Category, bson.M{"_id": bson.M{"$ne": s.ID}})
	ahead := others
	if HoldsSeat(s.Status, s.RentalExpires.Time(), time.Now(), loadQuotaConfig().ExpiredGraceDays) {
		ahead = countOccupied(ctx, s.Category, bson.M{"_id": bson.M{"$lt": s.ID}})
	}
	return rentSeat{
		Allowed:    SeatAllowed(ahead, CapacityFor(qc.TotalSlots, qc.PremiumSlots, displayTier(s) == TierTrusted)),
		Multiplier: PriceMultiplier(others, qc.TotalSlots),
	}
}

// quoteMultiplier: pengali untuk /rent/quote; ruko milik penanya sendiri tidak dihitung,
// sama seperti perhitungan saat perpanjangan.
func quoteMultiplier(ctx context.Context, cat string, ownShop primitive.ObjectID) float64 {
	qc := loadCategoryQuota(ctx, cat)
	if qc.TotalSlots <= 0 {
		return 1
	}
	var extra bson.M
	if !ownShop.IsZero() {
		extra = bson.M{"_id": bson.M{"$ne": ownShop}}
	}
	return PriceMultiplier(countOccupied(ctx, cat, extra), qc.TotalSlots)
}

// ─── Handler ─────────────────────────────────────────────────────────────────

// GetCategoryQuotas menangani GET /api/categories/quota (publik).
func GetCategoryQuotas(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	quotas := map[string]model.CategoryQuota{}
	if cur, err := categoryQuotasCol().Find(ctx, bson.M{}); err == nil {
		var list []model.CategoryQuota
		_ = cur.All(ctx, &list)
		for _, q := range list {
			quotas[q.Category] = q
		}
	}
	occupied := map[string]int{}
	match := occupiedMatch(time.Now(), loadQuotaConfig().ExpiredGraceDays)
	match["category"] = bson.M{"$in": QuotaCategories}
	if cur, err := shopsCol().Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: match}},
		{{Key: "$group", Value: bson.M{"_id": "$category", "n": bson.M{"$sum": 1}}}},
	}); err == nil {
		var rows []struct {
			ID string `bson:"_id"`
			N  int    `bson:"n"`
		}
		_ = cur.All(ctx, &rows)
		for _, r := range rows {
			occupied[r.ID] = r.N
		}
	}
	mine := []string{}
	if u := currentUser(c); u != nil {
		if cur, err := categoryWaitlistCol().Find(ctx, bson.M{"user_id": u.ID}); err == nil {
			var ws []model.CategoryWaitlist
			_ = cur.All(ctx, &ws)
			for _, w := range ws {
				mine = append(mine, w.Category)
			}
		}
	}

	out := []fiber.Map{}
	for _, cat := range QuotaCategories {
		q, occ := quotas[cat], occupied[cat]
		out = append(out, fiber.Map{
			"category":           cat,
			"total_slots":        q.TotalSlots,
			"premium_slots":      q.PremiumSlots,
			"unlimited":          q.TotalSlots <= 0,
			"occupied":           occ,
			"remaining_standard": RemainingSeats(occ, CapacityFor(q.TotalSlots, q.PremiumSlots, false)),
			"remaining_trusted":  RemainingSeats(occ, CapacityFor(q.TotalSlots, q.PremiumSlots, true)),
			"price_multiplier":   PriceMultiplier(occ, q.TotalSlots),
		})
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Kuota kategori", fiber.Map{
		"categories": out, "config": loadQuotaConfig(), "my_waitlist": mine,
	})
}

// PutCategoryQuota menangani PUT /api/admin/category-quotas/:category (admin).
// Ruko yang sudah ada tidak terpengaruh sampai perpanjangan berikutnya.
func PutCategoryQuota(c *fiber.Ctx) error {
	cat := normalizeCategory(c.Params("category"))
	if !validQuotaCategory(cat) {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Kategori tidak dikenal")
	}
	var req struct {
		TotalSlots   *int `json:"total_slots"`
		PremiumSlots *int `json:"premium_slots"`
	}
	if err := c.BodyParser(&req); err != nil || req.TotalSlots == nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "total_slots wajib diisi")
	}
	premium := 0
	if req.PremiumSlots != nil {
		premium = *req.PremiumSlots
	}
	if msg := validateQuota(*req.TotalSlots, premium); msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	q := model.CategoryQuota{Category: cat, TotalSlots: *req.TotalSlots, PremiumSlots: premium,
		UpdatedAt: primitive.NewDateTimeFromTime(time.Now())}
	if u := currentUser(c); u != nil {
		q.UpdatedBy = u.ID
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := categoryQuotasCol().ReplaceOne(ctx, bson.M{"category": cat}, q, options.Replace().SetUpsert(true)); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan kuota")
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Kuota kategori disimpan", q)
}

// DeleteCategoryQuota menangani DELETE /api/admin/category-quotas/:category (admin):
// kategori kembali tanpa batas dan harga normal.
func DeleteCategoryQuota(c *fiber.Ctx) error {
	cat := normalizeCategory(c.Params("category"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := categoryQuotasCol().DeleteOne(ctx, bson.M{"category": cat})
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menghapus kuota")
	}
	if res.DeletedCount == 0 {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Kategori ini belum punya kuota")
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Kuota kategori dihapus (tanpa batas)", nil)
}

// JoinCategoryWaitlist menangani POST /api/categories/:category/waitlist (penjual).
// Hanya bila kategori penuh untuk toko biasa; satu antrean per pengguna per kategori.
func JoinCategoryWaitlist(c *fiber.Ctx) error {
	u, aerr := requireAuth(c)
	if u == nil {
		return aerr
	}
	cat := normalizeCategory(c.Params("category"))
	if !validQuotaCategory(cat) {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Kategori tidak dikenal")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if seat, _ := newRentSeat(ctx, cat); seat.Allowed {
		return helper.ErrorResponse(c, fiber.StatusConflict, "Kategori "+cat+" masih punya sisa kuota. Langsung sewa saja.")
	}
	w := model.CategoryWaitlist{ID: primitive.NewObjectID(), Category: cat, UserID: u.ID, CreatedAt: primitive.NewDateTimeFromTime(time.Now())}
	if _, err := categoryWaitlistCol().InsertOne(ctx, w); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return helper.ErrorResponse(c, fiber.StatusConflict, "Kamu sudah ada di daftar tunggu kategori ini")
		}
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal masuk daftar tunggu")
	}
	pos, _ := categoryWaitlistCol().CountDocuments(ctx, bson.M{"category": cat, "created_at": bson.M{"$lte": w.CreatedAt}})
	return helper.SuccessResponse(c, fiber.StatusCreated, "Masuk daftar tunggu", fiber.Map{"waitlist": w, "position": pos})
}

// LeaveCategoryWaitlist menangani DELETE /api/categories/:category/waitlist (penjual).
func LeaveCategoryWaitlist(c *fiber.Ctx) error {
	u, aerr := requireAuth(c)
	if u == nil {
		return aerr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := categoryWaitlistCol().DeleteOne(ctx, bson.M{"category": normalizeCategory(c.Params("category")), "user_id": u.ID})
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal keluar dari daftar tunggu")
	}
	if res.DeletedCount == 0 {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Kamu tidak ada di daftar tunggu kategori ini")
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Keluar dari daftar tunggu", nil)
}

// ListCategoryWaitlist menangani GET /api/admin/category-waitlist?category= (admin).
func ListCategoryWaitlist(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	filter := bson.M{}
	if cat := normalizeCategory(c.Query("category")); cat != "" {
		filter["category"] = cat
	}
	cur, err := categoryWaitlistCol().Find(ctx, filter, options.Find().
		SetSort(bson.D{{Key: "category", Value: 1}, {Key: "created_at", Value: 1}}).SetLimit(500))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat daftar tunggu")
	}
	list := []model.CategoryWaitlist{}
	_ = cur.All(ctx, &list)

	ids := []primitive.ObjectID{}
	for _, w := range list {
		ids = append(ids, w.UserID)
	}
	names := map[primitive.ObjectID]string{}
	if len(ids) > 0 {
		if uc, err := usersCol().Find(ctx, bson.M{"_id": bson.M{"$in": ids}}, options.Find().SetProjection(bson.M{"name": 1})); err == nil {
			var us []model.User
			_ = uc.All(ctx, &us)
			for _, x := range us {
				names[x.ID] = x.Name
			}
		}
	}
	out := []fiber.Map{}
	pos := map[string]int{}
	for _, w := range list {
		pos[w.Category]++
		out = append(out, fiber.Map{"id": w.ID, "category": w.Category, "user_id": w.UserID,
			"user_name": names[w.UserID], "created_at": w.CreatedAt, "position": pos[w.Category]})
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Daftar tunggu kategori", out)
}

// EnsureCategoryQuotaIndexes: kuota unik per kategori, antrean unik per pengguna & kategori,
// dan indeks hitung okupansi ruko.
func EnsureCategoryQuotaIndexes() {
	if config.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = categoryQuotasCol().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "category", Value: 1}}, Options: options.Index().SetUnique(true)},
	})
	_, _ = categoryWaitlistCol().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "category", Value: 1}, {Key: "user_id", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "category", Value: 1}, {Key: "created_at", Value: 1}}},
	})
	_, _ = shopsCol().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "category", Value: 1}, {Key: "status", Value: 1}}},
	})
}
