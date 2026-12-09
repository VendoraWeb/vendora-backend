package controller_test

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ─── SKENARIO 28: Kuota ruko per kategori, harga adaptif, kursi cadangan ────
// K1 kuota penuh menolak toko biasa + daftar tunggu; K2 harga naik sesuai okupansi, dihitung
// server, dikunci di ruko, dan quoted_total yang usang ditolak 409; K3 Toko Terpercaya memakai
// kursi cadangan (hanya saat perpanjangan); ruko lama tidak terpengaruh sampai perpanjangan;
// ruko jatuh tempo lewat masa tenggang melepas kursi; kategori tanpa kuota normal.
// Ruko dibuat berurutan dalam satu proses, jadi urutan _id = urutan sewa. Test ini TIDAK
// menguji perebutan serentak (verifikasi peringkat bukan jaminan mutlak).
func TestScenario28_CategoryQuota(t *testing.T) {
	app, db := setupIntegrationApp(t)
	ctx := context.Background()
	t.Setenv("QUOTA_PRICE_THRESHOLD", "0.5") // ambang 50%, kenaikan maks bawaan 0.5
	t.Setenv("QUOTA_EXPIRED_GRACE_DAYS", "7")
	const basic = 450000.0 // paket basic: Rp 15.000 × 30 hari

	_, adminTok := registerAndLogin(t, app, db, "Admin Kuota", "admin.kq@test.vendora.id", "08280000001", "AdminPass123!", "admin")
	tok := map[int]string{}
	for i := 1; i <= 6; i++ {
		_, tok[i] = registerAndLogin(t, app, db, "Penjual Kuota", "seller"+string(rune('0'+i))+".kq@test.vendora.id",
			"0828000001"+string(rune('0'+i)), "SellerPass123!", "seller")
	}

	type m = map[string]interface{}
	rent := func(i int, cat string, quoted float64) (int, m, string) {
		t.Helper()
		body := m{"name": "Ruko Kuota " + string(rune('0'+i)), "description": "Uji kuota", "rental_days": 30, "plan": "basic",
			"category": cat, "rental_price": 1} // rental_price dari klien harus diabaikan
		if quoted > 0 {
			body["quoted_total"] = quoted
		}
		return apiReq(t, app, "POST", "/api/shop/rent", body, tok[i])
	}
	mustRent := func(i int, cat string, quoted float64) (string, m) {
		t.Helper()
		st, b, raw := rent(i, cat, quoted)
		if st != 201 {
			t.Fatalf("penjual %d sewa %s -> %d: %s", i, cat, st, raw)
		}
		d := b["data"].(m)
		return d["shop"].(m)["id"].(string), d["quote"].(m)
	}
	quota := func(cat, token string) m {
		t.Helper()
		_, b, _ := apiReq(t, app, "GET", "/api/categories/quota", nil, token)
		for _, x := range b["data"].(m)["categories"].([]interface{}) {
			if x.(m)["category"] == cat {
				return x.(m)
			}
		}
		t.Fatalf("kategori %s tidak ada di /categories/quota", cat)
		return nil
	}
	shopDoc := func(id string) bson.M {
		t.Helper()
		oid, _ := primitive.ObjectIDFromHex(id)
		var s bson.M
		if err := db.Collection("shops").FindOne(ctx, bson.M{"_id": oid}).Decode(&s); err != nil {
			t.Fatalf("ruko %s tidak ditemukan: %v", id, err)
		}
		return s
	}
	setShop := func(id string, set bson.M) {
		t.Helper()
		oid, _ := primitive.ObjectIDFromHex(id)
		if _, err := db.Collection("shops").UpdateOne(ctx, bson.M{"_id": oid}, bson.M{"$set": set}); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(what string, st, want int, raw string) {
		t.Helper()
		if st != want {
			t.Fatalf("%s -> %d (ingin %d): %s", what, st, want, raw)
		}
	}
	renew := func(i int, shopID string, quoted float64) (int, m, string) {
		t.Helper()
		body := m{"rental_days": 30}
		if quoted > 0 {
			body["quoted_total"] = quoted
		}
		return apiReq(t, app, "PUT", "/api/shop/"+shopID+"/renew", body, tok[i])
	}
	approve := func(id string) {
		t.Helper()
		st, _, raw := apiReq(t, app, "PUT", "/api/shop/"+id+"/status", m{"status": "active"}, adminTok)
		expect("setujui ruko", st, 200, raw)
	}

	// ── Validasi ──
	st, _, raw := rent(1, "", 0)
	expect("sewa tanpa kategori", st, 400, raw)
	st, _, raw = rent(1, "senjata", 0)
	expect("sewa kategori tak dikenal", st, 400, raw)
	st, _, raw = apiReq(t, app, "PUT", "/api/admin/category-quotas/fashion", m{"total_slots": 5, "premium_slots": 6}, adminTok)
	expect("cadangan > total", st, 400, raw)
	st, _, raw = apiReq(t, app, "PUT", "/api/admin/category-quotas/senjata", m{"total_slots": 5}, adminTok)
	expect("kuota kategori tak dikenal", st, 400, raw)
	st, _, raw = apiReq(t, app, "PUT", "/api/admin/category-quotas/fashion", m{"total_slots": 5}, tok[1])
	expect("penjual mengatur kuota", st, 403, raw)

	// ── Ruko lama: disewa sebelum kuota diatur, harga normal ──
	s1, q1 := mustRent(1, "fashion", 0)
	if q1["total"].(float64) != basic || q1["multiplier"].(float64) != 1 {
		t.Fatalf("ruko lama seharusnya harga normal, dapat %v", q1)
	}
	if shopDoc(s1)["rental_price"].(float64) != basic {
		t.Fatal("rental_price dari klien tidak boleh dipakai")
	}

	// ── Admin mengatur kuota fashion: 5 kursi, 1 cadangan → toko biasa 4 ──
	st, _, raw = apiReq(t, app, "PUT", "/api/admin/category-quotas/fashion", m{"total_slots": 5, "premium_slots": 1}, adminTok)
	expect("atur kuota", st, 200, raw)
	f := quota("fashion", "")
	if f["occupied"].(float64) != 1 || f["remaining_standard"].(float64) != 3 || f["remaining_trusted"].(float64) != 4 || f["price_multiplier"].(float64) != 1 {
		t.Fatalf("kuota fashion awal salah: %v", f)
	}
	st, _, raw = apiReq(t, app, "POST", "/api/categories/fashion/waitlist", nil, tok[5])
	expect("daftar tunggu saat masih ada sisa", st, 409, raw)

	s2, _ := mustRent(2, "fashion", 0)  // okupansi 1/5 → ×1
	s3, q3 := mustRent(3, "fashion", 0) // okupansi 2/5 = 40% → ×1
	if q3["total"].(float64) != basic {
		t.Fatalf("di bawah ambang seharusnya harga normal, dapat %v", q3["total"])
	}

	// ── Harga naik sesuai okupansi (3/5 = 60% → 1 + 0.5×0.1/0.5 = ×1.1), dihitung server ──
	_, qb, _ := apiReq(t, app, "GET", "/api/rent/quote?days=30&plan=basic&category=fashion", nil, tok[4])
	quoted := qb["data"].(m)
	if quoted["multiplier"].(float64) != 1.1 || quoted["total"].(float64) != 495000 || quoted["base_total"].(float64) != basic {
		t.Fatalf("quote fashion 60%% salah: %v", quoted)
	}
	// quoted_total usang (lebih murah dari harga server) ditolak tanpa memakai uji coba
	st, b, raw := rent(4, "fashion", basic)
	expect("quoted_total usang", st, 409, raw)
	if b["message"] != "Harga berubah, muat ulang" {
		t.Fatalf("pesan harga berubah salah: %v", b["message"])
	}
	if n, _ := db.Collection("plan_trials").CountDocuments(ctx, bson.M{}); n != 3 {
		t.Fatalf("uji coba seharusnya dikembalikan saat harga berubah, plan_trials=%d", n)
	}
	s4, q4 := mustRent(4, "fashion", 495000)
	if q4["total"].(float64) != 495000 {
		t.Fatalf("total sewa ruko 4 = %v, ingin 495000", q4["total"])
	}
	d4 := shopDoc(s4)
	if d4["rental_price"].(float64) != 495000 || d4["price_multiplier"].(float64) != 1.1 || d4["base_rental_price"].(float64) != basic || d4["category"] != "fashion" {
		t.Fatalf("harga ruko 4 tidak terkunci di dokumen: %v", d4)
	}

	// ── Kuota penuh untuk toko biasa (4/4) → 409; tidak ada ruko tersisa ──
	f = quota("fashion", "")
	if f["remaining_standard"].(float64) != 0 || f["remaining_trusted"].(float64) != 1 || f["price_multiplier"].(float64) != 1.3 {
		t.Fatalf("kuota fashion penuh salah: %v", f)
	}
	st, _, raw = rent(5, "fashion", 0)
	expect("sewa saat penuh", st, 409, raw)
	if n, _ := db.Collection("shops").CountDocuments(ctx, bson.M{"name": "Ruko Kuota 5"}); n != 0 {
		t.Fatal("ruko yang ditolak kuota tidak boleh tersimpan")
	}

	// ── Daftar tunggu: masuk, ganda ditolak, admin melihat, keluar ──
	st, b, raw = apiReq(t, app, "POST", "/api/categories/fashion/waitlist", nil, tok[5])
	expect("masuk daftar tunggu", st, 201, raw)
	if b["data"].(m)["position"].(float64) != 1 {
		t.Fatalf("posisi antrean = %v", b["data"].(m)["position"])
	}
	st, _, raw = apiReq(t, app, "POST", "/api/categories/fashion/waitlist", nil, tok[5])
	expect("masuk daftar tunggu dua kali", st, 409, raw)
	st, _, raw = apiReq(t, app, "GET", "/api/admin/category-waitlist", nil, tok[5])
	expect("penjual melihat antrean admin", st, 403, raw)
	st, b, raw = apiReq(t, app, "GET", "/api/admin/category-waitlist?category=fashion", nil, adminTok)
	expect("admin melihat antrean", st, 200, raw)
	if list := b["data"].([]interface{}); len(list) != 1 || list[0].(m)["user_name"] != "Penjual Kuota" {
		t.Fatalf("antrean admin salah: %v", list)
	}
	_, b, _ = apiReq(t, app, "GET", "/api/categories/quota", nil, tok[5])
	if mine := b["data"].(m)["my_waitlist"].([]interface{}); len(mine) != 1 || mine[0] != "fashion" {
		t.Fatalf("my_waitlist salah: %v", mine)
	}
	st, _, raw = apiReq(t, app, "DELETE", "/api/categories/fashion/waitlist", nil, tok[5])
	expect("keluar antrean", st, 200, raw)
	st, _, raw = apiReq(t, app, "DELETE", "/api/categories/fashion/waitlist", nil, tok[5])
	expect("keluar antrean dua kali", st, 404, raw)
	st, _, raw = apiReq(t, app, "POST", "/api/categories/fashion/waitlist", nil, tok[5])
	expect("masuk antrean lagi", st, 201, raw)

	// ── Admin menurunkan kuota (4 kursi, 1 cadangan → biasa 3): ruko lama tidak terpengaruh ──
	approve(s1)
	approve(s4)
	st, _, raw = apiReq(t, app, "PUT", "/api/admin/category-quotas/fashion", m{"total_slots": 4, "premium_slots": 1}, adminTok)
	expect("turunkan kuota", st, 200, raw)
	before := shopDoc(s4)
	if before["status"] != "active" || before["rental_price"].(float64) != 495000 || before["price_multiplier"].(float64) != 1.1 {
		t.Fatalf("ruko 4 berubah setelah kuota diturunkan: %v", before)
	}

	// ── K3: ruko 4 (urutan ke-4) toko biasa ditolak saat perpanjang; terpercaya memakai kursi cadangan ──
	st, _, raw = renew(4, s4, 0)
	expect("perpanjang toko biasa di luar kapasitas", st, 409, raw)
	setShop(s4, bson.M{"tier": "terpercaya"})
	// okupansi ruko lain 3/4 = 75% → 1 + 0.5×0.25/0.5 = ×1.25 → 562.500
	_, qb, _ = apiReq(t, app, "GET", "/api/rent/quote?days=30&plan=basic&category=fashion", nil, tok[4])
	if qb["data"].(m)["total"].(float64) != 562500 {
		t.Fatalf("quote perpanjangan ruko 4 = %v, ingin 562500", qb["data"].(m)["total"])
	}
	st, b, raw = renew(4, s4, 562500)
	expect("perpanjang Toko Terpercaya di kursi cadangan", st, 200, raw)
	if b["data"].(m)["quote"].(m)["total"].(float64) != 562500 {
		t.Fatalf("harga perpanjangan ruko 4 salah: %v", b["data"])
	}
	if d := shopDoc(s4); d["rental_price"].(float64) != 495000+562500 || d["price_multiplier"].(float64) != 1.25 {
		t.Fatalf("harga perpanjangan tidak terkunci: %v", d)
	}
	// Ruko paling lama (senioritas) tetap bisa perpanjang sebagai toko biasa, dengan harga baru
	st, b, raw = renew(1, s1, 0)
	expect("perpanjang ruko lama", st, 200, raw)
	if b["data"].(m)["quote"].(m)["total"].(float64) != 562500 {
		t.Fatalf("ruko lama seharusnya membayar harga adaptif saat perpanjang: %v", b["data"])
	}

	// ── Masa tenggang: jatuh tempo ≤ 7 hari tetap memegang kursi, lewat 7 hari melepas kursi ──
	approve(s2)
	now := time.Now()
	setShop(s2, bson.M{"rental_expires": primitive.NewDateTimeFromTime(now.AddDate(0, 0, -6))})
	if f = quota("fashion", ""); f["occupied"].(float64) != 4 {
		t.Fatalf("jatuh tempo 6 hari seharusnya masih memegang kursi, terisi=%v", f["occupied"])
	}
	setShop(s2, bson.M{"rental_expires": primitive.NewDateTimeFromTime(now.AddDate(0, 0, -8))})
	if f = quota("fashion", ""); f["occupied"].(float64) != 3 {
		t.Fatalf("jatuh tempo 8 hari seharusnya melepas kursi, terisi=%v", f["occupied"])
	}
	// Ditangguhkan tetap memegang kursi walau masa sewanya lewat jauh
	st, _, raw = apiReq(t, app, "PUT", "/api/shop/"+s3+"/status", m{"status": "suspended"}, adminTok)
	expect("tangguhkan ruko 3", st, 200, raw)
	setShop(s3, bson.M{"rental_expires": primitive.NewDateTimeFromTime(now.AddDate(0, 0, -30))})
	if f = quota("fashion", ""); f["occupied"].(float64) != 3 {
		t.Fatalf("ruko ditangguhkan seharusnya tetap memegang kursi, terisi=%v", f["occupied"])
	}
	// Ruko 2 sudah melepas kursi → dinilai seperti pendatang baru: 3 ruko lain ≥ 3 kursi biasa
	st, _, raw = renew(2, s2, 0)
	expect("perpanjang ruko lewat masa tenggang saat penuh", st, 409, raw)

	// ── Kategori tanpa kuota: normal ──
	_, q6 := mustRent(6, "dapur", 0)
	if q6["total"].(float64) != basic || q6["multiplier"].(float64) != 1 {
		t.Fatalf("kategori tanpa kuota seharusnya harga normal: %v", q6)
	}
	if d := quota("dapur", ""); d["unlimited"] != true || d["remaining_standard"].(float64) != -1 || d["price_multiplier"].(float64) != 1 {
		t.Fatalf("kuota dapur seharusnya tanpa batas: %v", d)
	}

	// ── Hapus kuota → kategori kembali tanpa batas; sewa sukses mengeluarkan penjual dari antrean ──
	st, _, raw = apiReq(t, app, "DELETE", "/api/admin/category-quotas/fashion", nil, adminTok)
	expect("hapus kuota", st, 200, raw)
	st, _, raw = apiReq(t, app, "DELETE", "/api/admin/category-quotas/fashion", nil, adminTok)
	expect("hapus kuota dua kali", st, 404, raw)
	_, q5 := mustRent(5, "fashion", 0)
	if q5["total"].(float64) != basic {
		t.Fatalf("fashion tanpa kuota seharusnya harga normal: %v", q5)
	}
	if n, _ := db.Collection("category_waitlist").CountDocuments(ctx, bson.M{"category": "fashion"}); n != 0 {
		t.Fatalf("penjual yang sudah menyewa seharusnya keluar dari antrean, sisa %d", n)
	}
}
