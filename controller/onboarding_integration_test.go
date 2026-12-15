package controller_test

import (
	"strings"
	"testing"
	"time"
)

// ─── SKENARIO 25: Langkah awal penjual + rekening penarikan (Fase 2.4) ──────
// Status centang dihitung dari data yang ada; Basic selesai tanpa langkah tampilan
// (terkunci), Grow wajib mengatur tampilan; rekening tersimpan hanya tampil tersamar
// untuk pemilik dan tidak bocor di respons publik maupun admin; penarikan tanpa isian
// bank memakai rekening tersimpan.
func TestScenario25_SellerOnboarding(t *testing.T) {
	app, db := setupIntegrationApp(t)

	_, adminTok := registerAndLogin(t, app, db, "Admin Onb", "admin.onb@test.vendora.id", "08190000001", "AdminPass123!", "admin")
	_, sellerTok := registerAndLogin(t, app, db, "Penjual Basic", "seller.onb@test.vendora.id", "08190000002", "SellerPass123!", "seller")
	_, growTok := registerAndLogin(t, app, db, "Penjual Grow", "grow.onb@test.vendora.id", "08190000003", "SellerPass123!", "seller")
	_, otherTok := registerAndLogin(t, app, db, "Penjual Lain", "other.onb@test.vendora.id", "08190000004", "SellerPass123!", "seller")

	type onb struct {
		steps       map[string]map[string]interface{}
		done, total int
		complete    bool
		payout      map[string]interface{}
		raw         string
	}
	mine := func(tok string) onb {
		t.Helper()
		st, b, raw := apiReq(t, app, "GET", "/api/shop/mine", nil, tok)
		if st != 200 {
			t.Fatalf("GET /api/shop/mine -> %d: %s", st, raw)
		}
		d := b["data"].(map[string]interface{})
		o := d["onboarding"].(map[string]interface{})
		out := onb{steps: map[string]map[string]interface{}{}, done: int(o["done"].(float64)),
			total: int(o["total"].(float64)), complete: o["complete"].(bool), raw: raw}
		for _, s := range o["steps"].([]interface{}) {
			m := s.(map[string]interface{})
			out.steps[m["key"].(string)] = m
		}
		if p, ok := d["payout_account"].(map[string]interface{}); ok {
			out.payout = p
		}
		return out
	}
	rent := func(tok, name, plan string) string {
		t.Helper()
		st, b, raw := apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{"category": "elektronik", "name": name, "description": "Uji onboarding", "rental_days": 30, "plan": plan}, tok)
		if st != 201 {
			t.Fatalf("rent %s -> %d: %s", name, st, raw)
		}
		return b["data"].(map[string]interface{})["shop"].(map[string]interface{})["id"].(string)
	}
	voucher := map[string]interface{}{"code": "AWAL10", "type": "percent", "value": 10, "max_discount": 10000,
		"quota": 5, "ends_at": time.Now().AddDate(0, 1, 0).Format("2006-01-02")}

	// ── Seller Basic: ruko baru langsung aktif setelah bayar sewa ──
	shopID := rent(sellerTok, "Ruko Langkah Awal", "basic")
	o := mine(sellerTok)
	if len(o.steps) != 5 || o.total != 4 || o.done != 1 || o.complete {
		t.Fatalf("ruko baru: done=%d total=%d complete=%v", o.done, o.total, o.complete)
	}
	if o.steps["theme"]["locked"] != true || o.steps["shop_active"]["done"] != true || o.payout != nil {
		t.Fatalf("basic: tampilan harus terkunci, ruko langsung aktif, belum ada rekening: %s", o.raw)
	}

	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok)

	// Penarikan tanpa isian bank & tanpa rekening tersimpan ditolak
	st, wb, raw := apiReq(t, app, "POST", "/api/wallet/withdraw", map[string]interface{}{"shop_id": shopID, "amount": 20000}, sellerTok)
	if st != 400 || !strings.Contains(strings.ToLower(wb["message"].(string)), "rekening") {
		t.Fatalf("penarikan tanpa rekening seharusnya 400 'atur rekening', dapat %d: %s", st, raw)
	}

	if st, _, raw := apiReq(t, app, "POST", "/api/product", map[string]interface{}{"shop_id": shopID, "name": "Kopi Awal", "price": 50000, "stock": 10, "category": "elektronik", "images": photoOf(t, app, sellerTok)}, sellerTok); st != 201 {
		t.Fatalf("product -> %d: %s", st, raw)
	}
	o = mine(sellerTok)
	if o.done != 2 || o.steps["shop_active"]["done"] != true || o.steps["first_product"]["done"] != true {
		t.Fatalf("setelah aktif + produk: done=%d %s", o.done, o.raw)
	}

	// ── Rekening penarikan ──
	const fullNumber = "880012345678"
	for name, body := range map[string]map[string]interface{}{
		"nomor huruf":  {"bank_name": "BCA", "account_number": "12ab567890", "account_holder": "Siti Aminah"},
		"nomor pendek": {"bank_name": "BCA", "account_number": "123", "account_holder": "Siti Aminah"},
		"bank kosong":  {"bank_name": "", "account_number": fullNumber, "account_holder": "Siti Aminah"},
		"pemilik tag":  {"bank_name": "BCA", "account_number": fullNumber, "account_holder": "<script>x</script>"},
	} {
		if st, _, _ := apiReq(t, app, "PATCH", "/api/shop/payout-account", body, sellerTok); st != 400 {
			t.Fatalf("%s seharusnya 400, dapat %d", name, st)
		}
	}
	if st, _, _ := apiReq(t, app, "PATCH", "/api/shop/payout-account", map[string]interface{}{"bank_name": "BCA", "account_number": fullNumber, "account_holder": "Siti"}, ""); st != 401 {
		t.Fatalf("tamu seharusnya 401, dapat %d", st)
	}
	st, pb, raw := apiReq(t, app, "PATCH", "/api/shop/payout-account", map[string]interface{}{
		"bank_name": "BCA", "account_number": "8800-1234 5678", "account_holder": "Siti Aminah"}, sellerTok)
	if st != 200 {
		t.Fatalf("simpan rekening -> %d: %s", st, raw)
	}
	if strings.Contains(raw, fullNumber) || !strings.HasSuffix(pb["data"].(map[string]interface{})["account_number_masked"].(string), "678") {
		t.Fatalf("respons simpan harus tersamar: %s", raw)
	}
	o = mine(sellerTok)
	if o.payout == nil || o.payout["bank_name"] != "BCA" || o.steps["payout"]["done"] != true || o.done != 3 {
		t.Fatalf("rekening tersimpan: %s", o.raw)
	}
	if strings.Contains(o.raw, fullNumber) {
		t.Fatal("tampilan pemilik hanya boleh nomor tersamar")
	}

	// Penarikan tanpa isian bank kini memakai rekening tersimpan: lolos cek rekening,
	// lalu ditolak karena saldo aktif masih 0 (logika saldo tidak berubah).
	st, wb, raw = apiReq(t, app, "POST", "/api/wallet/withdraw", map[string]interface{}{"shop_id": shopID, "amount": 20000}, sellerTok)
	if st != 400 || !strings.Contains(wb["message"].(string), "tidak mencukupi") {
		t.Fatalf("penarikan dengan rekening tersimpan seharusnya sampai ke cek saldo, dapat %d: %s", st, raw)
	}

	// ── Nomor lengkap tidak boleh muncul di respons publik maupun admin ──
	leakChecks := []struct{ name, path, tok string }{
		{"publik /shop/:id", "/api/shop/" + shopID, ""},
		{"publik /shops", "/api/shops", ""},
		{"seller lain /shop/:id", "/api/shop/" + shopID, otherTok},
		{"admin /shop/:id", "/api/shop/" + shopID, adminTok},
		{"admin /shops", "/api/shops", adminTok},
		{"admin /wallet/summary", "/api/wallet/summary", adminTok},
		{"admin /admin/users", "/api/admin/users", adminTok},
		{"admin /admin/products", "/api/admin/products", adminTok},
	}
	for _, lc := range leakChecks {
		st, _, raw := apiReq(t, app, "GET", lc.path, nil, lc.tok)
		if st != 200 {
			t.Fatalf("%s -> %d: %s", lc.name, st, raw)
		}
		if strings.Contains(raw, fullNumber) || strings.Contains(raw, "8800-1234") {
			t.Fatalf("%s membocorkan nomor rekening lengkap", lc.name)
		}
		if strings.Contains(raw, "payout_account") || strings.Contains(raw, "Siti Aminah") {
			t.Fatalf("%s tidak boleh memuat data rekening sama sekali", lc.name)
		}
	}

	// ── Voucher pertama: Basic selesai (tampilan terkunci tidak menghalangi) ──
	if st, _, raw := apiReq(t, app, "POST", "/api/shop/vouchers", voucher, sellerTok); st != 201 {
		t.Fatalf("voucher -> %d: %s", st, raw)
	}
	o = mine(sellerTok)
	if !o.complete || o.done != 4 || o.total != 4 || o.steps["theme"]["locked"] != true {
		t.Fatalf("basic lengkap seharusnya complete: done=%d total=%d %s", o.done, o.total, o.raw)
	}

	// Naik ke Grow: langkah tampilan jadi wajib, daftar muncul lagi sampai tema diatur
	if st, _, raw := apiReq(t, app, "PUT", "/api/shop/"+shopID+"/renew", map[string]interface{}{"rental_days": 30, "plan": "grow"}, sellerTok); st != 200 {
		t.Fatalf("naik ke grow -> %d: %s", st, raw)
	}
	o = mine(sellerTok)
	if o.complete || o.total != 5 || o.steps["theme"]["locked"] != false {
		t.Fatalf("setelah naik ke grow tampilan wajib: %s", o.raw)
	}

	// ── Seller Grow dari awal: wajib mengatur tampilan ──
	growID := rent(growTok, "Ruko Grow Awal", "grow")
	apiReq(t, app, "PUT", "/api/shop/"+growID+"/status", map[string]string{"status": "active"}, adminTok)
	apiReq(t, app, "POST", "/api/product", map[string]interface{}{"shop_id": growID, "name": "Teh Awal", "price": 30000, "stock": 5, "category": "elektronik", "images": photoOf(t, app, growTok)}, growTok)
	apiReq(t, app, "PATCH", "/api/shop/payout-account", map[string]interface{}{"bank_name": "GoPay", "account_number": "081299990000", "account_holder": "Budi Grow"}, growTok)
	apiReq(t, app, "POST", "/api/shop/vouchers", voucher, growTok)
	o = mine(growTok)
	if o.complete || o.done != 4 || o.total != 5 || o.steps["theme"]["done"] != false {
		t.Fatalf("grow tanpa tema belum selesai: %s", o.raw)
	}
	if st, _, raw := apiReq(t, app, "PATCH", "/api/shop/theme", map[string]interface{}{"primary_color": "#0b5d4b", "layout": "classic"}, growTok); st != 200 {
		t.Fatalf("simpan tema -> %d: %s", st, raw)
	}
	if o = mine(growTok); !o.complete || o.done != 5 {
		t.Fatalf("grow lengkap seharusnya complete: %s", o.raw)
	}
	// Onboarding hanya ada di /shop/mine (pemilik), bukan di data ruko publik
	if _, _, raw := apiReq(t, app, "GET", "/api/shop/"+growID, nil, ""); strings.Contains(raw, `"onboarding":`) {
		t.Fatal("daftar langkah awal tidak boleh tampil publik")
	}
}
