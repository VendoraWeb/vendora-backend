package controller_test

import (
	"testing"
	"time"
)

// ─── SKENARIO 24: Analitik penjual (Fase 2.3) ───────────────────────────────
// Angka analitik cocok dengan data transaksi; hanya ruko sendiri; terikat paket;
// kunjungan pemilik tidak dihitung.
func TestScenario24_SellerAnalytics(t *testing.T) {
	app, db := setupIntegrationApp(t)

	_, adminTok := registerAndLogin(t, app, db, "Admin Analitik", "admin.an@test.vendora.id", "08190000001", "AdminPass123!", "admin")
	_, sellerTok := registerAndLogin(t, app, db, "Penjual Analitik", "seller.an@test.vendora.id", "08190000002", "SellerPass123!", "seller")
	_, otherTok := registerAndLogin(t, app, db, "Penjual Lain", "other.an@test.vendora.id", "08190000003", "SellerPass123!", "seller")
	_, buyerTok := registerAndLogin(t, app, db, "Pembeli Analitik", "buyer.an@test.vendora.id", "08190000004", "BuyerPass123!", "buyer")

	rent := func(tok, name, plan string) string {
		t.Helper()
		st, b, raw := apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{"category": "elektronik", "name": name, "description": "Uji analitik", "rental_days": 30, "plan": plan}, tok)
		if st != 201 {
			t.Fatalf("rent -> %d: %s", st, raw)
		}
		id := b["data"].(map[string]interface{})["shop"].(map[string]interface{})["id"].(string)
		apiReq(t, app, "PUT", "/api/shop/"+id+"/status", map[string]string{"status": "active"}, adminTok)
		return id
	}
	shopID := rent(sellerTok, "Ruko Analitik", "basic")
	rent(otherTok, "Ruko Lain", "grow")

	// Paket Basic belum termasuk analitik
	if st, _, _ := apiReq(t, app, "GET", "/api/shop/analytics", nil, sellerTok); st != 403 {
		t.Fatalf("paket basic seharusnya 403, dapat %d", st)
	}
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/renew", map[string]interface{}{"rental_days": 30, "plan": "grow"}, sellerTok)

	product := func(name string, price int) string {
		t.Helper()
		st, b, raw := apiReq(t, app, "POST", "/api/product", map[string]interface{}{"shop_id": shopID, "name": name, "price": price, "stock": 50, "category": "elektronik", "images": photoOf(t, app, sellerTok)}, sellerTok)
		if st != 201 {
			t.Fatalf("product -> %d: %s", st, raw)
		}
		return b["data"].(map[string]interface{})["id"].(string)
	}
	p1 := product("Lampu Meja", 100000)
	p2 := product("Kipas Mini", 60000)
	apiReq(t, app, "POST", "/api/shop/vouchers", map[string]interface{}{"code": "HEMAT10K", "type": "fixed", "value": 10000, "quota": 5, "ends_at": time.Now().AddDate(0, 1, 0).Format("2006-01-02")}, sellerTok)

	order := func(pid string, qty int, extra map[string]interface{}) string {
		t.Helper()
		body := map[string]interface{}{
			"recipient_name": "Penerima", "shipping_address": "Jl. Gajah Mada 9, Medan", "courier_code": "JNE", "payment_method": "QRIS",
			"items": []map[string]interface{}{{"product_id": pid, "quantity": qty}},
		}
		for k, v := range extra {
			body[k] = v
		}
		st, out, raw := apiReq(t, app, "POST", "/api/checkout", body, buyerTok)
		if st != 201 {
			t.Fatalf("checkout -> %d: %s", st, raw)
		}
		return out["data"].(map[string]interface{})["transactions"].([]interface{})[0].(map[string]interface{})["id"].(string)
	}
	status := func(id string, s ...string) {
		for _, x := range s {
			apiReq(t, app, "PUT", "/api/transaction/"+id+"/status", map[string]string{"status": x}, sellerTok)
		}
	}
	// A: selesai, 2 × 100.000
	a := order(p1, 2, nil)
	status(a, "paid", "shipped")
	apiReq(t, app, "POST", "/api/transaction/"+a+"/confirm-received", nil, buyerTok)
	// B: dikirim lalu dikomplain, 1 × 60.000 − voucher 10.000
	b := order(p2, 1, map[string]interface{}{"vouchers": map[string]string{shopID: "HEMAT10K"}})
	status(b, "paid", "shipped")
	apiReq(t, app, "POST", "/api/disputes", map[string]interface{}{"transaction_id": b, "reason": "damaged", "description": "Baling-baling kipas patah"}, buyerTok)
	// C: dibatalkan pembeli
	c := order(p1, 1, nil)
	apiReq(t, app, "PUT", "/api/transaction/"+c+"/status", map[string]string{"status": "cancelled"}, buyerTok)
	// D: belum dibayar (tidak dihitung sebagai pesanan masuk)
	order(p1, 1, map[string]interface{}{"wait_payment": true})

	// Kunjungan: 3 tamu + 1 pemilik (tidak dihitung)
	for i := 0; i < 3; i++ {
		apiReq(t, app, "POST", "/api/shops/"+shopID+"/visit", nil, "")
	}
	apiReq(t, app, "POST", "/api/shops/"+shopID+"/visit", nil, sellerTok)

	st, an, raw := apiReq(t, app, "GET", "/api/shop/analytics", nil, sellerTok)
	if st != 200 {
		t.Fatalf("analytics -> %d: %s", st, raw)
	}
	d := an["data"].(map[string]interface{})
	s := d["summary"].(map[string]interface{})
	want := map[string]float64{
		"orders": 2, "revenue": 250000, "avg_order_value": 125000,
		"total_orders": 3, "cancelled_orders": 1, "disputes": 1, "visits": 3,
	}
	for k, v := range want {
		if s[k] != v {
			t.Fatalf("summary.%s seharusnya %v, dapat %v (%+v)", k, v, s[k], s)
		}
	}
	if r := s["cancel_rate"].(float64); r < 0.333 || r > 0.334 {
		t.Fatalf("cancel_rate seharusnya 1/3, dapat %v", r)
	}
	if s["dispute_rate"] != 0.5 || s["conversion"] != 0.6667 {
		t.Fatalf("rasio sengketa/konversi salah: %+v", s)
	}
	series := d["series"].([]interface{})
	last := series[len(series)-1].(map[string]interface{})
	if len(series) != 30 || last["orders"] != float64(2) || last["revenue"] != float64(250000) || last["visits"] != float64(3) {
		t.Fatalf("deret harian salah (%d titik), hari ini %+v", len(series), last)
	}
	top := d["top_products"].([]interface{})
	if len(top) != 2 || top[0].(map[string]interface{})["name"] != "Lampu Meja" || top[0].(map[string]interface{})["quantity"] != float64(2) {
		t.Fatalf("produk terlaris salah (pesanan batal tidak dihitung): %+v", top)
	}

	// Mingguan & validasi rentang
	if st, w, _ := apiReq(t, app, "GET", "/api/shop/analytics?group=week", nil, sellerTok); st != 200 || w["data"].(map[string]interface{})["group"] != "week" {
		t.Fatalf("group=week -> %d", st)
	}
	if st, _, _ := apiReq(t, app, "GET", "/api/shop/analytics?from=2026-12-10&to=2026-12-01", nil, sellerTok); st != 400 {
		t.Fatalf("rentang terbalik seharusnya 400, dapat %d", st)
	}

	// Penjual lain hanya melihat rukonya sendiri (parameter shop_id diabaikan)
	st, o, _ := apiReq(t, app, "GET", "/api/shop/analytics?shop_id="+shopID, nil, otherTok)
	if st != 200 || o["data"].(map[string]interface{})["summary"].(map[string]interface{})["orders"] != float64(0) {
		t.Fatalf("penjual lain tidak boleh melihat data ruko ini: %d %+v", st, o["data"])
	}
	if st, _, _ := apiReq(t, app, "GET", "/api/shop/analytics", nil, buyerTok); st != 403 {
		t.Fatalf("pembeli seharusnya 403, dapat %d", st)
	}
}
