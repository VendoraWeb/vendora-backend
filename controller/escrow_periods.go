package controller

// Satu-satunya tempat periode alur dana Vendora (Fase 3). Dokumentasi lengkap:
// docs/ALUR_DANA.md. Nilai di sini SAMA dengan perilaku sebelumnya; jangan mengubah
// angka tanpa memperbarui teks Bantuan (frontend/bantuan.html) dan dokumen alur dana.

import (
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// PaymentWindow: batas waktu pembeli membayar setelah checkout. Lewat dari ini
	// pesanan "pending_payment" dibatalkan (escrow tetap "unpaid", stok & voucher kembali).
	PaymentWindow = 15 * time.Minute

	// DefaultPendingConfirm: batas waktu penjual mengonfirmasi pesanan yang sudah dibayar
	// (status "pending"). Lewat dari ini pesanan dibatalkan dan dana escrow di-refund.
	DefaultPendingConfirm = 24 * time.Hour
	// EnvPendingConfirmHours menimpa DefaultPendingConfirm (jam, boleh pecahan).
	EnvPendingConfirmHours = "PENDING_CONFIRM_TIMEOUT_HOURS"

	// DefaultAutoComplete: lama pesanan "shipped" otomatis selesai (dana cair ke penjual)
	// bila pembeli tidak menekan "Pesanan Diterima" dan tidak mengajukan komplain.
	// Ini juga PERIODE RETUR/KOMPLAIN: komplain hanya bisa diajukan selama pesanan masih
	// "shipped", yaitu sebelum auto-selesai. Bawaan 7 hari.
	DefaultAutoComplete = 7 * 24 * time.Hour
	// EnvAutoCompleteHours menimpa DefaultAutoComplete (jam, boleh pecahan).
	EnvAutoCompleteHours = "AUTO_COMPLETE_HOURS"

	// AutoSweepMinInterval: jeda minimum penyapu "lazy" yang dipicu permintaan masuk
	// (untuk hosting serverless tanpa proses latar belakang).
	AutoSweepMinInterval = time.Minute
	// AutoCompleteWorkerInterval: interval penyapu berkala untuk server biasa (go run / VPS).
	AutoCompleteWorkerInterval = 5 * time.Minute

	// UnpaidSweepGrace: penyapu hanya membatalkan pesanan belum dibayar yang batas bayarnya
	// sudah lewat lebih dari jeda ini. Mencegah balapan dengan pembeli yang sedang membayar
	// tepat di batas PaymentWindow (PayTransaction sudah lolos cek kedaluwarsa). Pembatalan
	// lewat GET /api/payment/:id/status tetap tepat di batas PaymentWindow.
	UnpaidSweepGrace = time.Minute
	// UnpaidSweepBatch: maksimal pesanan yang dibatalkan per sapuan (sisanya sapuan berikutnya).
	UnpaidSweepBatch = 100
	// UnpaidSweepTimeout: batas waktu satu sapuan sinkron di dalam permintaan pengguna.
	UnpaidSweepTimeout = 3 * time.Second
)

// durationFromEnvHours membaca durasi dalam jam dari env; kosong/tidak valid/<=0 -> fallback.
func durationFromEnvHours(name string, fallback time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		if h, err := strconv.ParseFloat(v, 64); err == nil && h > 0 {
			return time.Duration(h * float64(time.Hour))
		}
	}
	return fallback
}

// AutoCompleteDuration = berapa lama setelah barang dikirim pesanan otomatis selesai bila pembeli
// diam dan tidak komplain. Atur lewat env AUTO_COMPLETE_HOURS (default 168 jam = 7 hari).
func AutoCompleteDuration() time.Duration {
	return durationFromEnvHours(EnvAutoCompleteHours, DefaultAutoComplete)
}

// DisputeWindow = periode retur/komplain. Sengaja sama dengan AutoCompleteDuration: komplain
// hanya diterima saat pesanan "shipped" dan dana masih "held", yaitu sebelum auto-selesai.
func DisputeWindow() time.Duration { return AutoCompleteDuration() }

// PendingConfirmDuration = batas waktu penjual wajib mengonfirmasi pesanan baru (status "pending").
// Atur lewat env PENDING_CONFIRM_TIMEOUT_HOURS (default 24 jam).
func PendingConfirmDuration() time.Duration {
	return durationFromEnvHours(EnvPendingConfirmHours, DefaultPendingConfirm)
}
