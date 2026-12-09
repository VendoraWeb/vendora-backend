package controller

import (
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
)

func TestCapacityFor(t *testing.T) {
	cases := []struct {
		name           string
		total, premium int
		trusted        bool
		want           int
	}{
		{"tanpa batas biasa", 0, 0, false, UnlimitedSeats},
		{"tanpa batas terpercaya", 0, 0, true, UnlimitedSeats},
		{"total negatif = tanpa batas", -3, 0, false, UnlimitedSeats},
		{"biasa tanpa cadangan", 10, 0, false, 10},
		{"biasa dikurangi cadangan", 10, 3, false, 7},
		{"terpercaya memakai semua kursi", 10, 3, true, 10},
		{"cadangan sama dengan total, biasa", 5, 5, false, 0},
		{"cadangan sama dengan total, terpercaya", 5, 5, true, 5},
		{"cadangan melebihi total tidak negatif", 2, 4, false, 0},
	}
	for _, c := range cases {
		if got := CapacityFor(c.total, c.premium, c.trusted); got != c.want {
			t.Errorf("%s: CapacityFor(%d,%d,%v) = %d, ingin %d", c.name, c.total, c.premium, c.trusted, got, c.want)
		}
	}
}

func TestSeatAllowedAndRemaining(t *testing.T) {
	seat := []struct {
		ahead, capacity int
		want            bool
	}{
		{0, UnlimitedSeats, true}, {999, UnlimitedSeats, true},
		{0, 1, true}, {1, 1, false}, {4, 5, true}, {5, 5, false}, {0, 0, false},
	}
	for _, c := range seat {
		if got := SeatAllowed(c.ahead, c.capacity); got != c.want {
			t.Errorf("SeatAllowed(%d,%d) = %v, ingin %v", c.ahead, c.capacity, got, c.want)
		}
	}
	rem := []struct{ occ, capacity, want int }{
		{3, UnlimitedSeats, UnlimitedSeats}, {3, 10, 7}, {10, 10, 0}, {12, 10, 0},
	}
	for _, c := range rem {
		if got := RemainingSeats(c.occ, c.capacity); got != c.want {
			t.Errorf("RemainingSeats(%d,%d) = %d, ingin %d", c.occ, c.capacity, got, c.want)
		}
	}
}

func TestPriceMultiplier(t *testing.T) {
	cfg := DefaultQuotaConfig // ambang 0.70, kenaikan maks 0.50
	cases := []struct {
		name            string
		occupied, total int
		want            float64
	}{
		{"total 0 (tanpa batas)", 50, 0, 1},
		{"kosong", 0, 10, 1},
		{"di bawah ambang", 6, 10, 1},
		{"tepat ambang", 7, 10, 1},
		{"tengah (85%)", 17, 20, 1.25},
		{"sedikit di atas ambang (80%)", 8, 10, 1.1667},
		{"penuh", 10, 10, 1.5},
		{"lebih dari penuh dianggap penuh", 15, 10, 1.5},
	}
	for _, c := range cases {
		if got := priceMultiplierWith(c.occupied, c.total, cfg); got != c.want {
			t.Errorf("%s: priceMultiplierWith(%d,%d) = %v, ingin %v", c.name, c.occupied, c.total, got, c.want)
		}
	}
	// PriceMultiplier memakai konfigurasi env
	t.Setenv("QUOTA_PRICE_THRESHOLD", "0.5")
	t.Setenv("QUOTA_PRICE_MAX_SURGE", "1")
	if got := PriceMultiplier(10, 10); got != 2 {
		t.Errorf("PriceMultiplier penuh dengan surge 1 = %v, ingin 2", got)
	}
	if got := PriceMultiplier(5, 10); got != 1 {
		t.Errorf("PriceMultiplier tepat ambang 0.5 = %v, ingin 1", got)
	}
}

func TestApplyMultiplierRounding(t *testing.T) {
	base := PlanQuote{Subtotal: 450000, Total: 450000}
	cases := []struct {
		name            string
		total, m, want  float64
		baseTotal, mult float64
	}{
		{"pengali 1", 450000, 1, 450000, 450000, 1},
		{"pengali 1.25", 450000, 1.25, 562500, 450000, 1.25},
		{"pembulatan ke bawah", 100001, 1.1667, 116671, 100001, 1.1667}, // 116671.1667
		{"galat float tidak memotong rupiah", 300000, 1.1, 330000, 300000, 1.1},
		{"pengali tidak valid = 1", 450000, 0, 450000, 450000, 1},
	}
	for _, c := range cases {
		q := base
		q.Total = c.total
		got := ApplyMultiplier(q, c.m)
		if got.Total != c.want || got.BaseTotal != c.baseTotal || got.Multiplier != c.mult {
			t.Errorf("%s: dapat total %v base %v m %v, ingin %v %v %v", c.name, got.Total, got.BaseTotal, got.Multiplier, c.want, c.baseTotal, c.mult)
		}
	}
}

func TestPriceChanged(t *testing.T) {
	cases := []struct {
		quoted, total float64
		want          bool
	}{
		{0, 500000, false},      // tidak dikirim
		{500000, 500000, false}, // sama
		{500000, 450000, false}, // server lebih murah: tetap boleh
		{450000, 500000, true},  // server lebih mahal
	}
	for _, c := range cases {
		if got := priceChanged(c.quoted, c.total); got != c.want {
			t.Errorf("priceChanged(%v,%v) = %v, ingin %v", c.quoted, c.total, got, c.want)
		}
	}
}

func TestHoldsSeatGrace(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	days := func(d int) time.Time { return now.AddDate(0, 0, d) }
	cases := []struct {
		name    string
		status  string
		expires time.Time
		want    bool
	}{
		{"aktif berjalan", "active", days(10), true},
		{"jatuh tempo dalam tenggang", "active", days(-3), true},
		{"tepat batas tenggang", "active", days(-7), true},
		{"lewat tenggang", "active", days(-7).Add(-time.Second), false},
		{"lewat jauh", "active", days(-30), false},
		{"ditangguhkan tetap memegang kursi", "suspended", days(-30), true},
		{"menunggu verifikasi tetap memegang kursi", "pending", days(-30), true},
		{"ditolak", "rejected", days(10), false},
		{"ditutup", "closed", days(10), false},
	}
	for _, c := range cases {
		if got := HoldsSeat(c.status, c.expires, now, 7); got != c.want {
			t.Errorf("%s: HoldsSeat = %v, ingin %v", c.name, got, c.want)
		}
	}
	if HoldsSeat("active", days(-1), now, 0) {
		t.Error("tenggang 0: jatuh tempo kemarin seharusnya tidak memegang kursi")
	}
}

func TestOccupiedMatchMirrorsHoldsSeat(t *testing.T) {
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	f := occupiedMatch(now, 7)
	nin := f["status"].(bson.M)["$nin"].([]string)
	if len(nin) != 2 || nin[0] != "rejected" || nin[1] != "closed" {
		t.Fatalf("status $nin salah: %v", nin)
	}
	or := f["$or"].([]bson.M)
	cutoff := or[1]["rental_expires"].(bson.M)["$gte"]
	if got := cutoff.(interface{ Time() time.Time }).Time().UTC(); !got.Equal(now.AddDate(0, 0, -7)) {
		t.Fatalf("batas tenggang = %v, ingin %v", got, now.AddDate(0, 0, -7))
	}
}

func TestValidateQuotaAndCategory(t *testing.T) {
	cases := []struct {
		total, premium int
		ok             bool
	}{
		{0, 0, true}, {10, 0, true}, {10, 10, true}, {10, 3, true},
		{-1, 0, false}, {maxQuotaSlots + 1, 0, false}, {10, -1, false}, {0, 2, false}, {5, 6, false},
	}
	for _, c := range cases {
		if got := validateQuota(c.total, c.premium) == ""; got != c.ok {
			t.Errorf("validateQuota(%d,%d) valid=%v, ingin %v", c.total, c.premium, got, c.ok)
		}
	}
	if !validQuotaCategory("elektronik") || !validQuotaCategory("ibu-bayi") || validQuotaCategory("senjata") || validQuotaCategory("") {
		t.Error("validQuotaCategory salah")
	}
	if normalizeCategory("  Elektronik ") != "elektronik" {
		t.Error("normalizeCategory salah")
	}
	if categoryFullMsg("dapur") == "" {
		t.Error("pesan penuh kosong")
	}
}

func TestLoadQuotaConfig(t *testing.T) {
	if got := loadQuotaConfig(); got != DefaultQuotaConfig {
		t.Fatalf("tanpa env seharusnya bawaan, dapat %+v", got)
	}
	t.Setenv("QUOTA_PRICE_THRESHOLD", "0.8")
	t.Setenv("QUOTA_PRICE_MAX_SURGE", "0.3")
	t.Setenv("QUOTA_EXPIRED_GRACE_DAYS", "14")
	if got := loadQuotaConfig(); got != (QuotaConfig{PriceThreshold: 0.8, PriceMaxSurge: 0.3, ExpiredGraceDays: 14}) {
		t.Fatalf("env tidak terbaca: %+v", got)
	}
	// nilai tidak valid diabaikan
	t.Setenv("QUOTA_PRICE_THRESHOLD", "1")
	t.Setenv("QUOTA_PRICE_MAX_SURGE", "-1")
	t.Setenv("QUOTA_EXPIRED_GRACE_DAYS", "abc")
	if got := loadQuotaConfig(); got != DefaultQuotaConfig {
		t.Fatalf("env tidak valid seharusnya diabaikan, dapat %+v", got)
	}
}
