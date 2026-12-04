package controller

import (
	"testing"
	"time"
)

func TestParseAnalyticsRange(t *testing.T) {
	now := time.Date(2026, 12, 4, 23, 30, 0, 0, wib)
	r, msg := parseAnalyticsRange("", "", now)
	if msg != "" || r.From.Format("2006-01-02") != "2026-11-05" || r.To.Format("2006-01-02") != "2026-12-04" || r.Days() != 30 {
		t.Fatalf("rentang bawaan salah: %v %v %d %q", r.From, r.To, r.Days(), msg)
	}
	// 17:30 UTC = 00:30 WIB keesokan hari → "hari ini" mengikuti WIB
	r, _ = parseAnalyticsRange("", "", time.Date(2026, 12, 4, 17, 30, 0, 0, time.UTC))
	if r.To.Format("2006-01-02") != "2026-12-05" {
		t.Fatalf("hari ini harus mengikuti WIB, dapat %v", r.To)
	}
	if r, msg := parseAnalyticsRange("2026-12-01", "2026-12-07", now); msg != "" || r.Days() != 7 {
		t.Fatalf("rentang 7 hari salah: %d %q", r.Days(), msg)
	}
	for name, c := range map[string][2]string{
		"format salah":       {"01-12-2026", "2026-12-07"},
		"awal setelah akhir": {"2026-12-08", "2026-12-07"},
		"lebih dari 366":     {"2025-01-01", "2026-12-07"},
	} {
		if _, msg := parseAnalyticsRange(c[0], c[1], now); msg == "" {
			t.Fatalf("%s seharusnya ditolak", name)
		}
	}
}

func TestSeriesFillAndWeekly(t *testing.T) {
	r, _ := parseAnalyticsRange("2026-11-30", "2026-12-13", time.Now()) // Senin s.d. Minggu, 2 minggu
	daily := fillDailySeries(r, map[string]SeriesPoint{
		"2026-11-30": {Orders: 2, Revenue: 100000, Visits: 10},
		"2026-12-06": {Orders: 1, Revenue: 50000},
		"2026-12-07": {Orders: 3, Revenue: 90000, Visits: 4},
	})
	if len(daily) != 14 || daily[0].Date != "2026-11-30" || daily[1].Orders != 0 || daily[13].Date != "2026-12-13" {
		t.Fatalf("deret harian salah: %+v", daily)
	}
	weekly := weeklyFromDaily(daily)
	if len(weekly) != 2 || weekly[0].Date != "2026-11-30" || weekly[0].Orders != 3 || weekly[0].Revenue != 150000 || weekly[1].Date != "2026-12-07" || weekly[1].Visits != 4 {
		t.Fatalf("deret mingguan salah: %+v", weekly)
	}
}

func TestSummarizeAnalytics(t *testing.T) {
	daily := []SeriesPoint{{Orders: 3, Revenue: 300000, Visits: 40}, {Orders: 1, Revenue: 50000, Visits: 10}}
	s := summarizeAnalytics(daily, map[string]int{"success": 3, "shipped": 1, "cancelled": 1, "pending_payment": 5}, 1, 4.6, 7)
	if s.Revenue != 350000 || s.Orders != 4 || s.AvgOrderValue != 87500 || s.Visits != 50 {
		t.Fatalf("angka dasar salah: %+v", s)
	}
	if s.TotalOrders != 5 || s.CancelRate != 0.2 || s.DisputeRate != 0.25 || s.Conversion != 0.08 {
		t.Fatalf("rasio salah (belum dibayar tidak dihitung): %+v", s)
	}
	empty := summarizeAnalytics(nil, nil, 0, 0, 0)
	if empty.AvgOrderValue != 0 || empty.CancelRate != 0 || empty.Conversion != 0 {
		t.Fatalf("tanpa data tidak boleh membagi nol: %+v", empty)
	}
}
