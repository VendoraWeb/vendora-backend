package controller

// Kait khusus test (hanya dikompilasi saat `go test`). Dipakai test integrasi (package
// controller_test) untuk membuka gerbang penyapu lazy tanpa menunggu AutoSweepMinInterval.

// ResetUnpaidSweepGateForTest membuat panggilan maybeSweepExpiredUnpaid berikutnya langsung berjalan.
func ResetUnpaidSweepGateForTest() { unpaidSweepGate.reset() }

// UnpaidExpiredNotifTitle adalah judul notifikasi pembatalan karena batas bayar habis.
const UnpaidExpiredNotifTitle = unpaidExpiredNotifTitle
