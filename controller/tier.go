package controller

import (
	"context"
	"fmt"
	"math"
	"os"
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

// ─── Badge / tingkatan toko (acuan: Power Shop Tokopedia) ───────────────────
// Dua tingkat: "standar" dan "terpercaya". Penilaian murni (evaluateTier) dari statistik
// 30 hari terakhir. Dihitung ulang lewat endpoint admin (bisa dipanggil cron eksternal),
// bukan proses yang terus berjalan, karena backend berjalan di Vercel serverless.
// Toko yang tidak aktif (ditangguhkan, jatuh tempo, menunggu) otomatis tampil "standar".

const (
	TierStandard = "standar"
	TierTrusted  = "terpercaya"
)

// TierRules: ambang badge. Nilai bawaan bisa diubah lewat env (lihat loadTierRules).
type TierRules struct {
	WindowDays     int     // rentang hari yang dinilai
	MinOrders      int     // minimal pesanan selesai dalam rentang
	MinRating      float64 // minimal rata-rata rating
	MinRatingCount int     // minimal jumlah ulasan agar rating dianggap
	MaxDisputeLost float64 // maksimal porsi sengketa kalah (refund) dari pesanan dinilai, 0–1
}

var DefaultTierRules = TierRules{WindowDays: 30, MinOrders: 5, MinRating: 4.5, MinRatingCount: 3, MaxDisputeLost: 0.10}

// loadTierRules: DefaultTierRules ditimpa env TIER_WINDOW_DAYS, TIER_MIN_ORDERS,
// TIER_MIN_RATING, TIER_MIN_RATING_COUNT, TIER_MAX_DISPUTE_LOST bila diisi & valid.
func loadTierRules() TierRules {
	r := DefaultTierRules
	if v, err := strconv.Atoi(os.Getenv("TIER_WINDOW_DAYS")); err == nil && v > 0 {
		r.WindowDays = v
	}
	if v, err := strconv.Atoi(os.Getenv("TIER_MIN_ORDERS")); err == nil && v >= 0 {
		r.MinOrders = v
	}
	if v, err := strconv.ParseFloat(os.Getenv("TIER_MIN_RATING"), 64); err == nil && v >= 0 && v <= 5 {
		r.MinRating = v
	}
	if v, err := strconv.Atoi(os.Getenv("TIER_MIN_RATING_COUNT")); err == nil && v >= 0 {
		r.MinRatingCount = v
	}
	if v, err := strconv.ParseFloat(os.Getenv("TIER_MAX_DISPUTE_LOST"), 64); err == nil && v >= 0 && v <= 1 {
		r.MaxDisputeLost = v
	}
	return r
}

// TierStats: angka yang dinilai untuk satu ruko.
type TierStats struct {
	Status          string  `json:"status"`           // status efektif ruko
	CompletedOrders int     `json:"completed_orders"` // pesanan selesai dalam rentang
	DisputesLost    int     `json:"disputes_lost"`    // sengketa diputus refund dalam rentang
	RatingAvg       float64 `json:"rating_avg"`
	RatingCount     int     `json:"rating_count"`
}

// evaluateTier menilai tier dari statistik. Fungsi murni: tidak membaca database.
// Mengembalikan tier dan daftar syarat yang belum terpenuhi (kosong bila terpercaya).
func evaluateTier(s TierStats, r TierRules) (string, []string) {
	var miss []string
	if s.Status != "active" {
		miss = append(miss, "Ruko tidak sedang aktif")
	}
	if s.CompletedOrders < r.MinOrders {
		miss = append(miss, fmt.Sprintf("Pesanan selesai %d dari minimal %d dalam %d hari", s.CompletedOrders, r.MinOrders, r.WindowDays))
	}
	if s.RatingCount < r.MinRatingCount {
		miss = append(miss, fmt.Sprintf("Ulasan %d dari minimal %d", s.RatingCount, r.MinRatingCount))
	} else if s.RatingAvg < r.MinRating {
		miss = append(miss, fmt.Sprintf("Rating %.1f di bawah minimal %.1f", s.RatingAvg, r.MinRating))
	}
	if judged := s.CompletedOrders + s.DisputesLost; judged > 0 {
		if rate := float64(s.DisputesLost) / float64(judged); rate > r.MaxDisputeLost {
			miss = append(miss, fmt.Sprintf("Sengketa kalah %.0f%% di atas batas %.0f%%", math.Round(rate*100), r.MaxDisputeLost*100))
		}
	}
	if len(miss) > 0 {
		return TierStandard, miss
	}
	return TierTrusted, nil
}

// displayTier: tier yang ditampilkan ke publik. Toko tidak aktif kehilangan badge seketika.
func displayTier(s *model.Shop) string {
	if s.Tier == TierTrusted && effectiveStatus(s) == "active" {
		return TierTrusted
	}
	return TierStandard
}

// collectTierStats membaca statistik ruko dari transaksi & sengketa dalam rentang.
func collectTierStats(ctx context.Context, s *model.Shop, r TierRules) TierStats {
	since := primitive.NewDateTimeFromTime(time.Now().AddDate(0, 0, -r.WindowDays))
	completed, _ := config.DB.Collection("transactions").CountDocuments(ctx, bson.M{
		"items.shop_id": s.ID,
		"status":        "success",
		"$or": []bson.M{
			{"released_at": bson.M{"$gte": since}},
			{"released_at": bson.M{"$exists": false}, "created_at": bson.M{"$gte": since}},
		},
	})
	lost, _ := config.DB.Collection("disputes").CountDocuments(ctx, bson.M{
		"shop_ids":    s.ID,
		"status":      "resolved_refund",
		"resolved_at": bson.M{"$gte": since},
	})
	return TierStats{
		Status: effectiveStatus(s), CompletedOrders: int(completed), DisputesLost: int(lost),
		RatingAvg: s.RatingAvg, RatingCount: s.RatingCount,
	}
}

// TierChange mencatat perubahan tier (koleksi tier_changes) untuk jejak audit.
type TierChange struct {
	ID        primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	ShopID    primitive.ObjectID `bson:"shop_id" json:"shop_id"`
	From      string             `bson:"from" json:"from"`
	To        string             `bson:"to" json:"to"`
	Reasons   []string           `bson:"reasons,omitempty" json:"reasons,omitempty"`
	Stats     TierStats          `bson:"stats" json:"stats"`
	CreatedAt primitive.DateTime `bson:"created_at" json:"created_at"`
}

// recomputeShopTier menilai satu ruko, menyimpan hasilnya, dan mencatat bila tier berubah.
func recomputeShopTier(ctx context.Context, s *model.Shop, r TierRules) (string, bool, []string) {
	stats := collectTierStats(ctx, s, r)
	tier, miss := evaluateTier(stats, r)
	prev := s.Tier
	if prev == "" {
		prev = TierStandard
	}
	now := primitive.NewDateTimeFromTime(time.Now())
	_, _ = shopsCol().UpdateOne(ctx, bson.M{"_id": s.ID}, bson.M{"$set": bson.M{"tier": tier, "tier_updated_at": now}})
	if tier == prev {
		return tier, false, miss
	}
	_, _ = config.DB.Collection("tier_changes").InsertOne(ctx, TierChange{
		ID: primitive.NewObjectID(), ShopID: s.ID, From: prev, To: tier, Reasons: miss, Stats: stats, CreatedAt: now,
	})
	notifyTierChange(s, tier, miss)
	return tier, true, miss
}

// recordTierChange mencatat perubahan tier di luar penilaian berkala (mis. ruko ditangguhkan).
func recordTierChange(ctx context.Context, s *model.Shop, from, to string, reasons []string) {
	_, _ = config.DB.Collection("tier_changes").InsertOne(ctx, TierChange{
		ID: primitive.NewObjectID(), ShopID: s.ID, From: from, To: to, Reasons: reasons,
		Stats:     TierStats{Status: "suspended", RatingAvg: s.RatingAvg, RatingCount: s.RatingCount},
		CreatedAt: primitive.NewDateTimeFromTime(time.Now()),
	})
}

func notifyTierChange(s *model.Shop, tier string, miss []string) {
	if tier == TierTrusted {
		PushUserNotification(s.OwnerID, "tier", "Selamat! Rukomu Jadi Toko Terpercaya",
			"Badge Toko Terpercaya kini tampil di produk dan halaman rukomu. Pertahankan pesanan selesai, rating, dan minim sengketa.", "seller.html")
	} else {
		PushUserNotification(s.OwnerID, "tier", "Badge Toko Terpercaya Dilepas",
			"Syarat yang belum terpenuhi: "+strings.Join(miss, "; ")+".", "seller.html")
	}
}

// RecomputeShopTiers menangani POST /api/admin/shops/recompute-tiers (admin).
// Menilai ulang semua ruko; aman dipanggil berulang (idempoten).
func RecomputeShopTiers(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	r := loadTierRules()
	cur, err := shopsCol().Find(ctx, bson.M{})
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat ruko")
	}
	var shops []model.Shop
	_ = cur.All(ctx, &shops)
	cur.Close(ctx)

	trusted, changed := 0, []fiber.Map{}
	for i := range shops {
		from := shops[i].Tier
		tier, didChange, miss := recomputeShopTier(ctx, &shops[i], r)
		if tier == TierTrusted {
			trusted++
		}
		if didChange {
			changed = append(changed, fiber.Map{"shop_id": shops[i].ID, "name": shops[i].Name, "from": from, "to": tier, "reasons": miss})
		}
	}
	return helper.SuccessResponse(c, fiber.StatusOK,
		fmt.Sprintf("%d ruko dinilai, %d terpercaya, %d berubah", len(shops), trusted, len(changed)),
		fiber.Map{"evaluated": len(shops), "trusted": trusted, "changed": changed, "rules": r})
}

// MyShopTier menangani GET /api/shop/tier (penjual): status badge & syarat yang belum terpenuhi.
func MyShopTier(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shop, err := sellerShop(ctx, user)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Belum punya ruko")
	}
	r := loadTierRules()
	stats := collectTierStats(ctx, shop, r)
	_, miss := evaluateTier(stats, r)
	return helper.SuccessResponse(c, fiber.StatusOK, "Status badge ruko", fiber.Map{
		"tier": displayTier(shop), "tier_updated_at": shop.TierUpdatedAt, "stats": stats, "missing": miss, "rules": r,
	})
}

// EnsureTierIndexes: riwayat perubahan tier per ruko.
func EnsureTierIndexes() {
	if config.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = config.DB.Collection("tier_changes").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "shop_id", Value: 1}, {Key: "created_at", Value: -1}}},
	})
	_, _ = config.DB.Collection("disputes").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "shop_ids", Value: 1}, {Key: "status", Value: 1}, {Key: "resolved_at", Value: -1}}},
	}, options.CreateIndexes())
}
