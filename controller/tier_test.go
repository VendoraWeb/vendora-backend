package controller

import (
	"testing"
	"time"

	"vendora/model"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestEvaluateTier(t *testing.T) {
	r := TierRules{WindowDays: 30, MinOrders: 5, MinRating: 4.5, MinRatingCount: 3, MaxDisputeLost: 0.10}
	good := TierStats{Status: "active", CompletedOrders: 12, DisputesLost: 1, RatingAvg: 4.8, RatingCount: 10}
	if tier, miss := evaluateTier(good, r); tier != TierTrusted || len(miss) != 0 {
		t.Fatalf("toko sehat seharusnya terpercaya, dapat %s %v", tier, miss)
	}
	cases := map[string]func(s *TierStats){
		"ditangguhkan":           func(s *TierStats) { s.Status = "suspended" },
		"jatuh tempo":            func(s *TierStats) { s.Status = "expired" },
		"pesanan kurang":         func(s *TierStats) { s.CompletedOrders = 4 },
		"rating rendah":          func(s *TierStats) { s.RatingAvg = 4.4 },
		"ulasan terlalu sedikit": func(s *TierStats) { s.RatingCount = 2 },
		"sengketa kalah tinggi":  func(s *TierStats) { s.DisputesLost = 3 }, // 3/15 = 20%
	}
	for name, mutate := range cases {
		s := good
		mutate(&s)
		if tier, miss := evaluateTier(s, r); tier != TierStandard || len(miss) == 0 {
			t.Fatalf("%s seharusnya standar dengan alasan, dapat %s %v", name, tier, miss)
		}
	}
	// Tepat di ambang tetap lolos
	edge := TierStats{Status: "active", CompletedOrders: 9, DisputesLost: 1, RatingAvg: 4.5, RatingCount: 3} // 1/10 = 10%
	if tier, miss := evaluateTier(edge, r); tier != TierTrusted {
		t.Fatalf("nilai tepat di ambang seharusnya lolos, dapat %v", miss)
	}
	// Banyak syarat gagal → semua alasan dilaporkan
	if _, miss := evaluateTier(TierStats{Status: "pending"}, r); len(miss) != 3 {
		t.Fatalf("seharusnya 3 alasan (status, pesanan, ulasan), dapat %v", miss)
	}
}

func TestDisplayTier(t *testing.T) {
	future := primitive.NewDateTimeFromTime(time.Now().Add(48 * time.Hour))
	past := primitive.NewDateTimeFromTime(time.Now().Add(-time.Hour))
	if got := displayTier(&model.Shop{Tier: TierTrusted, Status: "active", RentalExpires: future}); got != TierTrusted {
		t.Fatalf("toko aktif terpercaya: %s", got)
	}
	if got := displayTier(&model.Shop{Tier: TierTrusted, Status: "suspended", RentalExpires: future}); got != TierStandard {
		t.Fatalf("toko ditangguhkan harus kehilangan badge: %s", got)
	}
	if got := displayTier(&model.Shop{Tier: TierTrusted, Status: "active", RentalExpires: past}); got != TierStandard {
		t.Fatalf("toko jatuh tempo harus kehilangan badge: %s", got)
	}
	if got := displayTier(&model.Shop{Status: "active", RentalExpires: future}); got != TierStandard {
		t.Fatalf("toko baru tanpa penilaian: %s", got)
	}
}

func TestLoadTierRulesFromEnv(t *testing.T) {
	t.Setenv("TIER_MIN_ORDERS", "8")
	t.Setenv("TIER_MIN_RATING", "4.2")
	t.Setenv("TIER_MAX_DISPUTE_LOST", "abc") // tidak valid → pakai bawaan
	r := loadTierRules()
	if r.MinOrders != 8 || r.MinRating != 4.2 || r.MaxDisputeLost != DefaultTierRules.MaxDisputeLost || r.WindowDays != DefaultTierRules.WindowDays {
		t.Fatalf("aturan dari env salah: %+v", r)
	}
}
