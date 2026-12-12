package controller_test

import (
	"context"
	"testing"
	"time"

	"vendora/controller"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ─── SKENARIO 22: Paket sewa bertingkat + uji coba (Fase 2.1) ───────────────
// Harga sewa, batas produk, fitur, dan komisi mengikuti paket; uji coba tidak bisa
// diulang; ruko lama dipetakan ke paket bawaan tanpa mengubah harga & masa sewa;
// komisi pesanan memakai tarif saat checkout walau paket diubah sesudahnya.
func TestScenario22_RentalPlans(t *testing.T) {
	app, db := setupIntegrationApp(t)
	ctx := context.Background()

	_, adminTok := registerAndLogin(t, app, db, "Admin Paket", "admin.pk@test.vendora.id", "08170000001", "AdminPass123!", "admin")
	sellerID, sellerTok := registerAndLogin(t, app, db, "Penjual Paket", "seller.pk@test.vendora.id", "08170000002", "SellerPass123!", "seller")
	_, buyerTok := registerAndLogin(t, app, db, "Pembeli Paket", "buyer.pk@test.vendora.id", "08170000003", "BuyerPass123!", "buyer")

	// ── Paket bawaan ter-seed ──
	st, pl, raw := apiReq(t, app, "GET", "/api/plans", nil, sellerTok)
	if st != 200 {
		t.Fatalf("GET /api/plans -> %d: %s", st, raw)
	}
	plans := pl["data"].(map[string]interface{})
	if n := len(plans["plans"].([]interface{})); n != 3 || plans["trial_available"] != true {
		t.Fatalf("seharusnya 3 paket & uji coba tersedia, dapat %d / %v", n, plans["trial_available"])
	}
	_, qb, _ := apiReq(t, app, "GET", "/api/rent/quote?days=30&plan=grow&new=1", nil, sellerTok)
	if q := qb["data"].(map[string]interface{}); q["total"] != float64(720000) || q["trial_days"] != float64(14) || q["total_days"] != float64(44) {
		t.Fatalf("quote grow sewa pertama salah: %+v", q)
	}

	// ── Sewa pertama dengan uji coba ──
	rent := func(plan string) map[string]interface{} {
		t.Helper()
		st, body, raw := apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{"category": "elektronik", "name": "Ruko Paket " + plan, "description": "Uji paket", "rental_days": 30, "plan": plan}, sellerTok)
		if st != 201 {
			t.Fatalf("rent %s -> %d: %s", plan, st, raw)
		}
		return body["data"].(map[string]interface{})
	}
	r1 := rent("grow")
	if q := r1["quote"].(map[string]interface{}); q["total"] != float64(720000) {
		t.Fatalf("harga sewa pertama seharusnya 720.000, dapat %v", q["total"])
	}
	shop1 := r1["shop"].(map[string]interface{})
	exp, _ := time.Parse(time.RFC3339, shop1["rental_expires"].(string))
	if d := time.Until(exp).Hours() / 24; d < 43 || d > 45 {
		t.Fatalf("masa sewa seharusnya 30 + 14 hari uji coba, dapat %.1f hari", d)
	}
	if p := shop1["plan"].(map[string]interface{}); p["code"] != "grow" {
		t.Fatalf("paket ruko seharusnya grow, dapat %v", p["code"])
	}

	// Ruko dihapus lalu sewa lagi: uji coba TIDAK diberikan lagi
	if st, _, raw := apiReq(t, app, "DELETE", "/api/shop/"+shop1["id"].(string), nil, adminTok); st != 200 {
		t.Fatalf("hapus ruko -> %d: %s", st, raw)
	}
	_, qb, _ = apiReq(t, app, "GET", "/api/rent/quote?days=30&plan=grow&new=1", nil, sellerTok)
	if q := qb["data"].(map[string]interface{}); q["discount"] != float64(0) || q["trial_days"] != float64(0) {
		t.Fatalf("uji coba seharusnya sudah terpakai, dapat %+v", q)
	}
	r2 := rent("grow")
	if q := r2["quote"].(map[string]interface{}); q["total"] != float64(900000) || q["total_days"] != float64(30) {
		t.Fatalf("sewa kedua seharusnya harga penuh tanpa uji coba, dapat %+v", q)
	}
	shopID := r2["shop"].(map[string]interface{})["id"].(string)
	shopOID, _ := primitive.ObjectIDFromHex(shopID)
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok)

	// ── Admin kelola paket ──
	if st, _, _ := apiReq(t, app, "POST", "/api/admin/plans", map[string]interface{}{"code": "x!", "name": "Mini"}, adminTok); st != 400 {
		t.Fatalf("kode tidak valid seharusnya 400, dapat %d", st)
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/admin/plans", map[string]interface{}{"code": "mini", "name": "Mini"}, sellerTok); st != 403 {
		t.Fatalf("penjual membuat paket seharusnya 403, dapat %d", st)
	}
	st, mb, raw := apiReq(t, app, "POST", "/api/admin/plans", map[string]interface{}{
		"code": "mini", "name": "Mini", "price_per_month": 150000, "max_products": 1, "commission_rate": 0.05, "features": []string{},
	}, adminTok)
	if st != 201 {
		t.Fatalf("buat paket -> %d: %s", st, raw)
	}
	miniID := mb["data"].(map[string]interface{})["id"].(string)
	if st, _, _ := apiReq(t, app, "POST", "/api/admin/plans", map[string]interface{}{"code": "mini", "name": "Mini 2"}, adminTok); st != 409 {
		t.Fatalf("kode ganda seharusnya 409, dapat %d", st)
	}

	// Perpanjang sambil pindah ke paket Mini: harga ikut paket baru
	st, rb, raw := apiReq(t, app, "PUT", "/api/shop/"+shopID+"/renew", map[string]interface{}{"rental_days": 30, "plan": "mini"}, sellerTok)
	if st != 200 || rb["data"].(map[string]interface{})["quote"].(map[string]interface{})["total"] != float64(150000) {
		t.Fatalf("perpanjang ke mini -> %d: %s", st, raw)
	}

	// Batas produk & fitur paket
	addProduct := func(name string) (int, string) {
		st, b, _ := apiReq(t, app, "POST", "/api/product", map[string]interface{}{"shop_id": shopID, "name": name, "price": 100000, "stock": 10, "category": "elektronik", "images": photoOf(t, app, sellerTok)}, sellerTok)
		if st != 201 {
			return st, ""
		}
		return st, b["data"].(map[string]interface{})["id"].(string)
	}
	st, prodID := addProduct("Keyboard")
	if st != 201 {
		t.Fatalf("produk pertama seharusnya boleh, dapat %d", st)
	}
	if st, _ := addProduct("Keyboard 2"); st != 403 {
		t.Fatalf("melebihi batas produk paket seharusnya 403, dapat %d", st)
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/shop/vouchers", map[string]interface{}{"code": "MINI10", "type": "fixed", "value": 5000, "quota": 1, "ends_at": time.Now().AddDate(0, 1, 0).Format("2006-01-02")}, sellerTok); st != 403 {
		t.Fatalf("paket tanpa fitur voucher seharusnya 403, dapat %d", st)
	}

	// ── Komisi paket tersimpan di transaksi ──
	_, co, raw := apiReq(t, app, "POST", "/api/checkout", map[string]interface{}{
		"recipient_name": "Penerima", "shipping_address": "Jl. Diponegoro 7, Semarang", "courier_code": "JNE", "payment_method": "QRIS",
		"items": []map[string]interface{}{{"product_id": prodID, "quantity": 1}},
	}, buyerTok)
	d, ok := co["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("checkout gagal: %s", raw)
	}
	tx := d["transactions"].([]interface{})[0].(map[string]interface{})
	if tx["commission_rate"] != 0.05 || tx["platform_fee"] != float64(5000) {
		t.Fatalf("komisi paket mini 5%% seharusnya 5.000, dapat %v / %v", tx["commission_rate"], tx["platform_fee"])
	}
	// Admin menaikkan komisi paket SETELAH checkout → pesanan ini tetap 5%
	if st, _, raw := apiReq(t, app, "PATCH", "/api/admin/plans/"+miniID, map[string]interface{}{"commission_rate": 0.1}, adminTok); st != 200 {
		t.Fatalf("ubah paket -> %d: %s", st, raw)
	}
	txID := tx["id"].(string)
	for _, s := range []string{"paid", "shipped"} {
		apiReq(t, app, "PUT", "/api/transaction/"+txID+"/status", map[string]string{"status": s}, sellerTok)
	}
	apiReq(t, app, "POST", "/api/transaction/"+txID+"/confirm-received", nil, buyerTok)
	txOID, _ := primitive.ObjectIDFromHex(txID)
	var rel struct {
		TaxAmount float64 `bson:"tax_amount"`
		NetAmount float64 `bson:"net_amount"`
	}
	if err := db.Collection("wallet_ledgers").FindOne(ctx, bson.M{"transaction_id": txOID, "type": "escrow_release"}).Decode(&rel); err != nil || rel.TaxAmount != 5000 || rel.NetAmount != 95000 {
		t.Fatalf("pencairan seharusnya tetap komisi 5%% (5.000 / 95.000), dapat %+v (%v)", rel, err)
	}

	// ── Migrasi ruko lama: plan_id diisi paket bawaan, harga & masa sewa tetap ──
	legacyID := primitive.NewObjectID()
	expires := primitive.NewDateTimeFromTime(time.Now().AddDate(0, 0, 10).Truncate(time.Second))
	ownerOID, _ := primitive.ObjectIDFromHex(sellerID)
	_, _ = db.Collection("shops").InsertOne(ctx, bson.M{"_id": legacyID, "name": "Ruko Lama", "owner_id": ownerOID, "status": "active", "rental_price": 123000.0, "rental_expires": expires})
	controller.EnsureRentalPlans()
	var legacy struct {
		PlanID        primitive.ObjectID `bson:"plan_id"`
		RentalPrice   float64            `bson:"rental_price"`
		RentalExpires primitive.DateTime `bson:"rental_expires"`
	}
	_ = db.Collection("shops").FindOne(ctx, bson.M{"_id": legacyID}).Decode(&legacy)
	var basic struct {
		ID primitive.ObjectID `bson:"_id"`
	}
	_ = db.Collection("rental_plans").FindOne(ctx, bson.M{"is_default": true}).Decode(&basic)
	if legacy.PlanID != basic.ID || legacy.RentalPrice != 123000 || legacy.RentalExpires != expires {
		t.Fatalf("migrasi ruko lama salah: %+v (basic %v)", legacy, basic.ID)
	}
	if n, _ := db.Collection("rental_plans").CountDocuments(ctx, bson.M{}); n != 4 {
		t.Fatalf("seed paket tidak boleh berulang, dapat %d paket", n)
	}
	_ = shopOID
}
