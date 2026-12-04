package controller

import (
	"context"
	"fmt"
	"math"
	"regexp"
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

// ─── Voucher toko (acuan: Tokopedia) ────────────────────────────────────────
// Penjual membuat kode diskon untuk rukonya sendiri. Satu pesanan = satu ruko, jadi satu
// voucher hanya memotong pesanan ruko itu. Diskon DITANGGUNG PENJUAL: total pembeli dan
// pendapatan ruko sama-sama berkurang sebesar potongan, sedangkan komisi platform 2,5%
// dihitung dari harga setelah diskon (lihat shopGrossInTx di transaction.go).
// Kuota total dijaga dengan $inc bersyarat; batas per pembeli dijaga indeks unik
// (voucher_id, buyer_id, slot) di koleksi voucher_usages.

const (
	voucherMaxPercent = 90
	voucherMaxLife    = 366 * 24 * time.Hour
)

var voucherCodeRe = regexp.MustCompile(`^[A-Z0-9]{3,20}$`)

func vouchersCol() *mongo.Collection      { return config.DB.Collection("vouchers") }
func voucherUsagesCol() *mongo.Collection { return config.DB.Collection("voucher_usages") }

func normalizeVoucherCode(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

// formatRupiah: 150000 → "150.000".
func formatRupiah(n float64) string {
	s := fmt.Sprintf("%.0f", math.Round(n))
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var out []byte
	for i := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, '.')
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

// validateVoucher memeriksa isian voucher dari penjual. Mengembalikan pesan galat ("" bila valid).
func validateVoucher(v model.Voucher) string {
	switch {
	case !voucherCodeRe.MatchString(v.Code):
		return "Kode voucher 3–20 karakter, hanya huruf dan angka"
	case v.Type != "percent" && v.Type != "fixed":
		return "Pilih jenis voucher: persen atau potongan tetap"
	case v.Type == "percent" && (v.Value < 1 || v.Value > voucherMaxPercent):
		return fmt.Sprintf("Diskon persen harus 1–%d%%", voucherMaxPercent)
	case v.Type == "percent" && v.MaxDiscount <= 0:
		return "Voucher persen wajib punya batas maksimal potongan (rupiah)"
	case v.Type == "fixed" && v.Value < 1000:
		return "Potongan tetap minimal Rp 1.000"
	case v.MinSpend < 0:
		return "Minimal belanja tidak boleh negatif"
	case v.Type == "fixed" && v.MinSpend > 0 && v.Value > v.MinSpend:
		return "Potongan tidak boleh lebih besar dari minimal belanja"
	case v.Quota < 1:
		return "Kuota minimal 1"
	case v.PerBuyerLimit < 1 || v.PerBuyerLimit > v.Quota:
		return "Batas per pembeli minimal 1 dan tidak melebihi kuota"
	case v.Quota < v.UsedCount:
		return fmt.Sprintf("Kuota tidak boleh di bawah jumlah yang sudah terpakai (%d)", v.UsedCount)
	case !v.EndsAt.Time().After(v.StartsAt.Time()):
		return "Tanggal berakhir harus setelah tanggal mulai"
	case v.EndsAt.Time().Sub(v.StartsAt.Time()) > voucherMaxLife:
		return "Masa berlaku voucher maksimal 1 tahun"
	}
	return ""
}

// computeVoucherDiscount menghitung potongan untuk subtotal barang dari ruko pemilik voucher.
// Potongan dibulatkan ke bawah (rupiah) dan tidak pernah melebihi subtotal.
func computeVoucherDiscount(v model.Voucher, subtotal float64, now time.Time) (float64, string) {
	switch {
	case !v.Active:
		return 0, "Voucher sedang tidak aktif"
	case now.Before(v.StartsAt.Time()):
		return 0, "Voucher belum bisa dipakai"
	case now.After(v.EndsAt.Time()):
		return 0, "Voucher sudah kedaluwarsa"
	case v.UsedCount >= v.Quota:
		return 0, "Kuota voucher sudah habis"
	case subtotal < v.MinSpend:
		return 0, fmt.Sprintf("Minimal belanja Rp %s di toko ini untuk memakai voucher", formatRupiah(v.MinSpend))
	}
	d := v.Value
	if v.Type == "percent" {
		d = math.Floor(subtotal * v.Value / 100)
		if v.MaxDiscount > 0 && d > v.MaxDiscount {
			d = v.MaxDiscount
		}
	}
	if d > subtotal {
		d = subtotal
	}
	return math.Floor(d), ""
}

// voucherClaim adalah pemakaian voucher yang sudah dicadangkan saat checkout.
type voucherClaim struct {
	Voucher  model.Voucher
	UsageID  primitive.ObjectID
	Discount float64
}

// claimVoucher mencadangkan satu pemakaian secara atomik: kuota total lewat $inc bersyarat,
// batas per pembeli lewat slot unik. Mengembalikan pesan galat ("" bila berhasil).
func claimVoucher(ctx context.Context, v model.Voucher, buyerID primitive.ObjectID, discount float64) (primitive.ObjectID, string) {
	res, err := vouchersCol().UpdateOne(ctx,
		bson.M{"_id": v.ID, "active": true, "$expr": bson.M{"$lt": bson.A{"$used_count", "$quota"}}},
		bson.M{"$inc": bson.M{"used_count": 1}})
	if err != nil {
		return primitive.NilObjectID, "Gagal memakai voucher, coba lagi"
	}
	if res.ModifiedCount == 0 {
		return primitive.NilObjectID, "Kuota voucher sudah habis"
	}
	for slot := 1; slot <= v.PerBuyerLimit; slot++ {
		u := model.VoucherUsage{
			ID: primitive.NewObjectID(), VoucherID: v.ID, ShopID: v.ShopID, BuyerID: buyerID,
			Slot: slot, Discount: discount, CreatedAt: primitive.NewDateTimeFromTime(time.Now()),
		}
		if _, err := voucherUsagesCol().InsertOne(ctx, u); err == nil {
			return u.ID, ""
		} else if !mongo.IsDuplicateKeyError(err) {
			break
		}
	}
	_, _ = vouchersCol().UpdateOne(ctx, bson.M{"_id": v.ID, "used_count": bson.M{"$gt": 0}}, bson.M{"$inc": bson.M{"used_count": -1}})
	if v.PerBuyerLimit == 1 {
		return primitive.NilObjectID, "Kamu sudah pernah memakai voucher ini"
	}
	return primitive.NilObjectID, fmt.Sprintf("Voucher ini maksimal %d kali per pembeli", v.PerBuyerLimit)
}

// releaseVoucherClaim mengembalikan kuota (checkout gagal atau pesanan dibatalkan sebelum dikirim).
func releaseVoucherClaim(ctx context.Context, usageID, voucherID primitive.ObjectID) {
	res, err := voucherUsagesCol().DeleteOne(ctx, bson.M{"_id": usageID})
	if err == nil && res.DeletedCount == 1 {
		_, _ = vouchersCol().UpdateOne(ctx, bson.M{"_id": voucherID, "used_count": bson.M{"$gt": 0}}, bson.M{"$inc": bson.M{"used_count": -1}})
	}
}

// releaseVoucherForTx mengembalikan kuota voucher milik pesanan yang dibatalkan.
func releaseVoucherForTx(ctx context.Context, tx model.Transaction) {
	if tx.VoucherID.IsZero() {
		return
	}
	var u model.VoucherUsage
	if err := voucherUsagesCol().FindOne(ctx, bson.M{"transaction_id": tx.ID}).Decode(&u); err == nil {
		releaseVoucherClaim(ctx, u.ID, u.VoucherID)
	}
}

func findShopVoucher(ctx context.Context, shopID primitive.ObjectID, code string) (*model.Voucher, error) {
	var v model.Voucher
	if err := vouchersCol().FindOne(ctx, bson.M{"shop_id": shopID, "code": normalizeVoucherCode(code)}).Decode(&v); err != nil {
		return nil, err
	}
	return &v, nil
}

// sellerShop: ruko milik penjual yang sedang masuk.
func sellerShop(ctx context.Context, u *model.User) (*model.Shop, error) {
	if !u.ShopID.IsZero() {
		if s, err := loadShop(ctx, u.ShopID); err == nil && isShopOwner(s, u.ID) {
			return s, nil
		}
	}
	var s model.Shop
	if err := shopsCol().FindOne(ctx, bson.M{"owner_id": u.ID}).Decode(&s); err != nil {
		return nil, err
	}
	return &s, nil
}

// parseVoucherTime menerima "2006-01-02" (awal/akhir hari, WIB) atau RFC3339.
func parseVoucherTime(s string, endOfDay bool) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	wib := time.FixedZone("WIB", 7*3600)
	if t, err := time.ParseInLocation("2006-01-02", s, wib); err == nil {
		if endOfDay {
			t = t.Add(24*time.Hour - time.Second)
		}
		return t, true
	}
	return time.Time{}, false
}

type voucherReq struct {
	Code          *string  `json:"code"`
	Type          *string  `json:"type"`
	Value         *float64 `json:"value"`
	MaxDiscount   *float64 `json:"max_discount"`
	MinSpend      *float64 `json:"min_spend"`
	Quota         *int     `json:"quota"`
	PerBuyerLimit *int     `json:"per_buyer_limit"`
	StartsAt      *string  `json:"starts_at"`
	EndsAt        *string  `json:"ends_at"`
	Active        *bool    `json:"active"`
}

// apply menimpa field voucher dengan isian yang dikirim. Kode hanya bisa diisi saat membuat.
func (r voucherReq) apply(v *model.Voucher, creating bool) string {
	if creating && r.Code != nil {
		v.Code = normalizeVoucherCode(*r.Code)
	}
	if r.Type != nil {
		v.Type = strings.ToLower(strings.TrimSpace(*r.Type))
	}
	if r.Value != nil {
		v.Value = *r.Value
	}
	if r.MaxDiscount != nil {
		v.MaxDiscount = *r.MaxDiscount
	}
	if r.MinSpend != nil {
		v.MinSpend = *r.MinSpend
	}
	if r.Quota != nil {
		v.Quota = *r.Quota
	}
	if r.PerBuyerLimit != nil {
		v.PerBuyerLimit = *r.PerBuyerLimit
	}
	if r.StartsAt != nil && strings.TrimSpace(*r.StartsAt) != "" {
		t, ok := parseVoucherTime(*r.StartsAt, false)
		if !ok {
			return "Format tanggal mulai tidak valid"
		}
		v.StartsAt = primitive.NewDateTimeFromTime(t)
	}
	if r.EndsAt != nil {
		t, ok := parseVoucherTime(*r.EndsAt, true)
		if !ok {
			return "Isi tanggal berakhir voucher"
		}
		v.EndsAt = primitive.NewDateTimeFromTime(t)
	}
	if r.Active != nil {
		v.Active = *r.Active
	}
	if v.Type == "fixed" {
		v.MaxDiscount = 0
	}
	return ""
}

// CreateVoucher menangani POST /api/shop/vouchers (penjual).
func CreateVoucher(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	var req voucherReq
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Invalid request payload")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shop, err := sellerShop(ctx, user)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Sewa ruko dulu sebelum membuat voucher")
	}
	if effectiveStatus(shop) == "suspended" {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Ruko sedang ditangguhkan admin")
	}
	if plan := planForShop(ctx, shop); !planHasFeature(plan, "voucher") {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Paket "+plan.Name+" belum termasuk fitur voucher. Naikkan paket di menu Sewa ruko.")
	}

	now := time.Now()
	v := model.Voucher{
		ID: primitive.NewObjectID(), ShopID: shop.ID, PerBuyerLimit: 1, Active: true,
		StartsAt: primitive.NewDateTimeFromTime(now), CreatedAt: primitive.NewDateTimeFromTime(now),
	}
	if msg := req.apply(&v, true); msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	if msg := validateVoucher(v); msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	if _, err := vouchersCol().InsertOne(ctx, v); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return helper.ErrorResponse(c, fiber.StatusConflict, "Kode voucher ini sudah ada di rukomu")
		}
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan voucher")
	}
	return helper.SuccessResponse(c, fiber.StatusCreated, "Voucher dibuat", v)
}

// ListShopVouchers menangani GET /api/shop/vouchers (penjual: voucher rukonya sendiri).
func ListShopVouchers(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shop, err := sellerShop(ctx, user)
	if err != nil {
		return helper.SuccessResponse(c, fiber.StatusOK, "Belum punya ruko", []model.Voucher{})
	}
	cur, err := vouchersCol().Find(ctx, bson.M{"shop_id": shop.ID}, options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat voucher")
	}
	defer cur.Close(ctx)
	list := []model.Voucher{}
	_ = cur.All(ctx, &list)
	return helper.SuccessResponse(c, fiber.StatusOK, "Voucher ruko", list)
}

// ownedVoucher memuat voucher dari parameter :id dan memastikan milik ruko penjual ini.
func ownedVoucher(c *fiber.Ctx, ctx context.Context, user *model.User) (*model.Voucher, error) {
	oid, err := primitive.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return nil, helper.ErrorResponse(c, fiber.StatusBadRequest, "ID voucher tidak valid")
	}
	var v model.Voucher
	if err := vouchersCol().FindOne(ctx, bson.M{"_id": oid}).Decode(&v); err != nil {
		return nil, helper.ErrorResponse(c, fiber.StatusNotFound, "Voucher tidak ditemukan")
	}
	shop, err := loadShop(ctx, v.ShopID)
	if err != nil || !isShopOwner(shop, user.ID) {
		return nil, helper.ErrorResponse(c, fiber.StatusForbidden, "Voucher ini bukan milik rukomu")
	}
	return &v, nil
}

// UpdateVoucher menangani PATCH /api/shop/vouchers/:id (ubah isian atau aktif/nonaktif).
func UpdateVoucher(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	var req voucherReq
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Invalid request payload")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, err := ownedVoucher(c, ctx, user)
	if v == nil {
		return err
	}
	if msg := req.apply(v, false); msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	if msg := validateVoucher(*v); msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	// used_count tidak ikut ditimpa supaya tidak bentrok dengan checkout yang berjalan bersamaan
	_, uerr := vouchersCol().UpdateOne(ctx, bson.M{"_id": v.ID}, bson.M{"$set": bson.M{
		"type": v.Type, "value": v.Value, "max_discount": v.MaxDiscount, "min_spend": v.MinSpend,
		"quota": v.Quota, "per_buyer_limit": v.PerBuyerLimit, "starts_at": v.StartsAt, "ends_at": v.EndsAt, "active": v.Active,
	}})
	if uerr != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan voucher")
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Voucher diperbarui", v)
}

// DeleteVoucher menangani DELETE /api/shop/vouchers/:id. Voucher yang sudah pernah dipakai
// tidak dihapus (riwayat pesanan masih merujuk), cukup dinonaktifkan.
func DeleteVoucher(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, err := ownedVoucher(c, ctx, user)
	if v == nil {
		return err
	}
	res, derr := vouchersCol().DeleteOne(ctx, bson.M{"_id": v.ID, "used_count": 0})
	if derr != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menghapus voucher")
	}
	if res.DeletedCount == 0 {
		return helper.ErrorResponse(c, fiber.StatusConflict, "Voucher sudah pernah dipakai. Nonaktifkan saja supaya riwayat pesanan tetap utuh.")
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Voucher dihapus", nil)
}

// ValidateVoucher menangani POST /api/vouchers/validate (pratinjau potongan sebelum bayar).
// Subtotal dari klien hanya untuk pratinjau; checkout menghitung ulang dari harga di server.
func ValidateVoucher(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	var req struct {
		Code     string  `json:"code"`
		ShopID   string  `json:"shop_id"`
		Subtotal float64 `json:"subtotal"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Invalid request payload")
	}
	shopOID, err := primitive.ObjectIDFromHex(req.ShopID)
	if err != nil || strings.TrimSpace(req.Code) == "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Isi kode voucher")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, err := findShopVoucher(ctx, shopOID, req.Code)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Kode voucher tidak ditemukan di toko ini")
	}
	discount, msg := computeVoucherDiscount(*v, req.Subtotal, time.Now())
	if msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	if n, _ := voucherUsagesCol().CountDocuments(ctx, bson.M{"voucher_id": v.ID, "buyer_id": user.ID}); int(n) >= v.PerBuyerLimit {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Kamu sudah memakai voucher ini sebanyak batas per pembeli")
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Voucher bisa dipakai", fiber.Map{
		"code": v.Code, "shop_id": v.ShopID, "type": v.Type, "value": v.Value,
		"max_discount": v.MaxDiscount, "min_spend": v.MinSpend, "discount": discount, "ends_at": v.EndsAt,
	})
}

// EnsureVoucherIndexes: kode unik per ruko, slot pemakaian unik per pembeli.
func EnsureVoucherIndexes() {
	if config.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = vouchersCol().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "shop_id", Value: 1}, {Key: "code", Value: 1}}, Options: options.Index().SetUnique(true)},
	})
	_, _ = voucherUsagesCol().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "voucher_id", Value: 1}, {Key: "buyer_id", Value: 1}, {Key: "slot", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "transaction_id", Value: 1}}},
	})
}
