package controller_test

import (
	"context"
	"testing"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ─── SKENARIO 21: Badge Toko Terpercaya (Fase 1.5) ──────────────────────────
// Ambang dibaca dari env; penilaian ulang idempoten; perubahan tercatat di tier_changes;
// sengketa kalah mencabut badge; toko ditangguhkan langsung kehilangan badge.
func TestScenario21_ShopTier(t *testing.T) {
	app, db := setupIntegrationApp(t)
	ctx := context.Background()
	t.Setenv("TIER_MIN_ORDERS", "3")
	t.Setenv("TIER_MIN_RATING_COUNT", "2")

	_, adminTok := registerAndLogin(t, app, db, "Admin Tier", "admin.tr@test.vendora.id", "08160000001", "AdminPass123!", "admin")
	_, sellerTok := registerAndLogin(t, app, db, "Penjual Tier", "seller.tr@test.vendora.id", "08160000002", "SellerPass123!", "seller")
	_, buyerTok := registerAndLogin(t, app, db, "Pembeli Tier", "buyer.tr@test.vendora.id", "08160000003", "BuyerPass123!", "buyer")

	_, rentBody, _ := apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{"category": "elektronik", "name": "Ruko Tier", "description": "Uji badge", "rental_days": 30}, sellerTok)
	shopID := rentBody["data"].(map[string]interface{})["shop"].(map[string]interface{})["id"].(string)
	shopOID, _ := primitive.ObjectIDFromHex(shopID)
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok)
	_, pb, _ := apiReq(t, app, "POST", "/api/product", map[string]interface{}{"shop_id": shopID, "name": "Mouse Wireless", "price": 90000, "stock": 30, "category": "elektronik", "images": photoOf(t, app, sellerTok)}, sellerTok)
	prodID := pb["data"].(map[string]interface{})["id"].(string)

	order := func(status string) string {
		t.Helper()
		_, co, raw := apiReq(t, app, "POST", "/api/checkout", map[string]interface{}{
			"recipient_name": "Penerima", "shipping_address": "Jl. Malioboro 3, Yogyakarta", "courier_code": "JNE", "payment_method": "QRIS",
			"items": []map[string]interface{}{{"product_id": prodID, "quantity": 1}},
		}, buyerTok)
		d, ok := co["data"].(map[string]interface{})
		if !ok {
			t.Fatalf("checkout gagal: %s", raw)
		}
		id := d["transactions"].([]interface{})[0].(map[string]interface{})["id"].(string)
		for _, s := range []string{"paid", "shipped"} {
			apiReq(t, app, "PUT", "/api/transaction/"+id+"/status", map[string]string{"status": s}, sellerTok)
		}
		if status == "success" {
			if st, _, raw := apiReq(t, app, "POST", "/api/transaction/"+id+"/confirm-received", nil, buyerTok); st != 200 {
				t.Fatalf("confirm -> %d: %s", st, raw)
			}
		}
		return id
	}
	recompute := func() map[string]interface{} {
		t.Helper()
		st, body, raw := apiReq(t, app, "POST", "/api/admin/shops/recompute-tiers", nil, adminTok)
		if st != 200 {
			t.Fatalf("recompute -> %d: %s", st, raw)
		}
		return body["data"].(map[string]interface{})
	}
	publicTier := func() string {
		t.Helper()
		_, body, _ := apiReq(t, app, "GET", "/api/shop/"+shopID, nil, "")
		return body["data"].(map[string]interface{})["tier"].(string)
	}
	changes := func() int64 {
		n, _ := db.Collection("tier_changes").CountDocuments(ctx, bson.M{"shop_id": shopOID})
		return n
	}

	if st, _, _ := apiReq(t, app, "POST", "/api/admin/shops/recompute-tiers", nil, sellerTok); st != 403 {
		t.Fatalf("penjual memanggil penilaian ulang seharusnya 403, dapat %d", st)
	}

	// Belum memenuhi syarat
	tx1 := order("success")
	recompute()
	if publicTier() != "standar" {
		t.Fatal("1 pesanan tanpa ulasan seharusnya standar")
	}
	_, mine, _ := apiReq(t, app, "GET", "/api/shop/tier", nil, sellerTok)
	if miss := mine["data"].(map[string]interface{})["missing"].([]interface{}); len(miss) < 2 {
		t.Fatalf("penjual seharusnya melihat syarat yang kurang, dapat %v", miss)
	}

	// Penuhi syarat: 3 pesanan selesai + 2 ulasan bintang 5
	tx2 := order("success")
	order("success")
	for _, tx := range []string{tx1, tx2} {
		if st, _, raw := apiReq(t, app, "POST", "/api/reviews", map[string]interface{}{"transaction_id": tx, "product_id": prodID, "rating": 5}, buyerTok); st != 201 {
			t.Fatalf("ulasan -> %d: %s", st, raw)
		}
	}
	if r := recompute(); r["trusted"] != float64(1) {
		t.Fatalf("seharusnya 1 toko terpercaya, dapat %+v", r)
	}
	if publicTier() != "terpercaya" || changes() != 1 {
		t.Fatalf("seharusnya terpercaya dengan 1 catatan perubahan, dapat %s / %d", publicTier(), changes())
	}
	// Idempoten: dinilai ulang tanpa perubahan data tidak menambah catatan
	if r := recompute(); len(r["changed"].([]interface{})) != 0 || changes() != 1 {
		t.Fatalf("penilaian ulang seharusnya tanpa perubahan, dapat %+v / %d", r["changed"], changes())
	}

	// Sengketa kalah 1 dari 4 (25% > 10%) → badge dicabut
	txD := order("shipped")
	_, d, raw := apiReq(t, app, "POST", "/api/disputes", map[string]interface{}{"transaction_id": txD, "reason": "damaged", "description": "Klik kiri mouse tidak berfungsi"}, buyerTok)
	dd, ok := d["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("dispute gagal: %s", raw)
	}
	apiReq(t, app, "PUT", "/api/dispute/"+dd["id"].(string)+"/resolve", map[string]string{"decision": "refund", "note": "ok"}, adminTok)
	recompute()
	if publicTier() != "standar" || changes() != 2 {
		t.Fatalf("sengketa kalah seharusnya mencabut badge, dapat %s / %d", publicTier(), changes())
	}

	// Ambang sengketa dilonggarkan lewat konfigurasi → terpercaya lagi
	t.Setenv("TIER_MAX_DISPUTE_LOST", "0.5")
	recompute()
	if publicTier() != "terpercaya" || changes() != 3 {
		t.Fatalf("ambang longgar seharusnya terpercaya lagi, dapat %s / %d", publicTier(), changes())
	}

	// Ditangguhkan → langsung standar & tercatat; diaktifkan lagi tidak otomatis kembali
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "suspended"}, adminTok)
	if publicTier() != "standar" || changes() != 4 {
		t.Fatalf("toko ditangguhkan seharusnya kehilangan badge & tercatat, dapat %s / %d", publicTier(), changes())
	}
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok)
	if publicTier() != "standar" {
		t.Fatal("badge baru kembali setelah dinilai ulang, bukan otomatis saat diaktifkan")
	}
}
