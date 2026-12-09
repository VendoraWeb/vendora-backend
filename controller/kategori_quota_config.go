package controller

import (
	"os"
	"strconv"
)

// ─── Konfigurasi kuota kategori (K1–K3) ─────────────────────────────────────
// Semua angka fitur kuota kategori ada di file ini. Nilai bawaan bisa ditimpa env:
//   QUOTA_PRICE_THRESHOLD     ambang okupansi mulai harga naik, 0–<1   (bawaan 0.70)
//   QUOTA_PRICE_MAX_SURGE     kenaikan maksimal saat penuh, 0–5        (bawaan 0.50 → ×1.5)
//   QUOTA_EXPIRED_GRACE_DAYS  hari tenggang ruko jatuh tempo tetap memegang kursi (bawaan 7)

// QuotaConfig: aturan harga adaptif dan masa tenggang kursi.
type QuotaConfig struct {
	PriceThreshold   float64 `json:"price_threshold"`
	PriceMaxSurge    float64 `json:"price_max_surge"`
	ExpiredGraceDays int     `json:"expired_grace_days"`
}

var DefaultQuotaConfig = QuotaConfig{PriceThreshold: 0.70, PriceMaxSurge: 0.50, ExpiredGraceDays: 7}

// Batas isian kuota dari admin.
const maxQuotaSlots = 100000

// QuotaCategories: kunci kategori yang sah (sama dengan frontend/js/categories.js).
var QuotaCategories = []string{
	"fashion", "elektronik", "dapur", "rumah", "kecantikan", "kesehatan",
	"olahraga", "ibu-bayi", "makanan", "otomotif", "buku", "hewan",
}

// loadQuotaConfig: DefaultQuotaConfig ditimpa env bila diisi & valid.
func loadQuotaConfig() QuotaConfig {
	q := DefaultQuotaConfig
	if v, err := strconv.ParseFloat(os.Getenv("QUOTA_PRICE_THRESHOLD"), 64); err == nil && v >= 0 && v < 1 {
		q.PriceThreshold = v
	}
	if v, err := strconv.ParseFloat(os.Getenv("QUOTA_PRICE_MAX_SURGE"), 64); err == nil && v >= 0 && v <= 5 {
		q.PriceMaxSurge = v
	}
	if v, err := strconv.Atoi(os.Getenv("QUOTA_EXPIRED_GRACE_DAYS")); err == nil && v >= 0 && v <= 365 {
		q.ExpiredGraceDays = v
	}
	return q
}
