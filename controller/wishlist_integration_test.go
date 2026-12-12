package controller_test

import (
	"context"
	"testing"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ─── SKENARIO 19: Wishlist & ikuti toko (Fase 1.4) ──────────────────────────
// Klik dua kali tidak menggandakan data; jumlah pengikut konsisten dan tidak pernah
// negatif; pengikut mendapat notifikasi produk baru; wishlist menandai produk yang
// tidak tersedia dan membuang produk yang dihapus.
func TestScenario19_WishlistAndFollow(t *testing.T) {
	app, db := setupIntegrationApp(t)
	ctx := context.Background()

	_, adminTok := registerAndLogin(t, app, db, "Admin WL", "admin.wl@test.vendora.id", "08140000001", "AdminPass123!", "admin")
	_, sellerTok := registerAndLogin(t, app, db, "Penjual WL", "seller.wl@test.vendora.id", "08140000002", "SellerPass123!", "seller")
	b1ID, b1 := registerAndLogin(t, app, db, "Pembeli Satu", "b1.wl@test.vendora.id", "08140000003", "BuyerPass123!", "buyer")
	b2ID, b2 := registerAndLogin(t, app, db, "Pembeli Dua", "b2.wl@test.vendora.id", "08140000004", "BuyerPass123!", "buyer")

	_, rentBody, _ := apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{"category": "elektronik", "name": "Ruko WL", "description": "Uji wishlist", "rental_days": 30}, sellerTok)
	shopID := rentBody["data"].(map[string]interface{})["shop"].(map[string]interface{})["id"].(string)
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok)
	addProduct := func(name string) string {
		t.Helper()
		st, body, raw := apiReq(t, app, "POST", "/api/product", map[string]interface{}{"shop_id": shopID, "name": name, "price": 50000, "stock": 5, "category": "elektronik", "images": photoOf(t, app, sellerTok)}, sellerTok)
		if st != 201 {
			t.Fatalf("product -> %d: %s", st, raw)
		}
		return body["data"].(map[string]interface{})["id"].(string)
	}
	p1 := addProduct("Kabel Data")
	p2 := addProduct("Charger Cepat")

	// ── Wishlist ──
	if st, _, _ := apiReq(t, app, "POST", "/api/wishlist/"+p1, nil, ""); st != 401 {
		t.Fatalf("tamu seharusnya 401, dapat %d", st)
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/wishlist/bukan-id", nil, b1); st != 400 {
		t.Fatalf("ID tidak valid seharusnya 400, dapat %d", st)
	}
	if st, _, raw := apiReq(t, app, "POST", "/api/wishlist/"+p1, nil, b1); st != 201 {
		t.Fatalf("simpan -> %d: %s", st, raw)
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/wishlist/"+p1, nil, b1); st != 200 {
		t.Fatalf("simpan kedua seharusnya 200 (idempoten), dapat %d", st)
	}
	apiReq(t, app, "POST", "/api/wishlist/"+p2, nil, b1)
	b1OID, _ := primitive.ObjectIDFromHex(b1ID)
	if n, _ := db.Collection("wishlists").CountDocuments(ctx, bson.M{"user_id": b1OID}); n != 2 {
		t.Fatalf("wishlist seharusnya 2 dokumen tanpa duplikat, dapat %d", n)
	}

	// Disembunyikan admin → tetap di wishlist tapi tidak tersedia; dihapus penjual → hilang
	apiReq(t, app, "PUT", "/api/admin/product/"+p2+"/visibility", map[string]interface{}{"hidden": true, "reason": "Uji"}, adminTok)
	if st, _, _ := apiReq(t, app, "POST", "/api/wishlist/"+p2, nil, b2); st != 404 {
		t.Fatalf("menyimpan produk tersembunyi seharusnya 404, dapat %d", st)
	}
	_, list, _ := apiReq(t, app, "GET", "/api/wishlist", nil, b1)
	items := list["data"].([]interface{})
	if len(items) != 2 {
		t.Fatalf("wishlist seharusnya 2 item, dapat %d", len(items))
	}
	for _, it := range items {
		m := it.(map[string]interface{})
		pid := m["product"].(map[string]interface{})["id"]
		if pid == p2 && m["available"] != false {
			t.Fatalf("produk tersembunyi seharusnya tidak tersedia: %+v", m)
		}
		if pid == p1 && m["available"] != true {
			t.Fatalf("produk aktif seharusnya tersedia: %+v", m)
		}
	}
	apiReq(t, app, "DELETE", "/api/product/"+p2, nil, sellerTok)
	_, list, _ = apiReq(t, app, "GET", "/api/wishlist", nil, b1)
	if n := len(list["data"].([]interface{})); n != 1 {
		t.Fatalf("produk yang dihapus seharusnya hilang dari wishlist, sisa %d", n)
	}
	if st, _, _ := apiReq(t, app, "DELETE", "/api/wishlist/"+p1, nil, b1); st != 200 {
		t.Fatalf("hapus -> %d", st)
	}
	if st, _, _ := apiReq(t, app, "DELETE", "/api/wishlist/"+p1, nil, b1); st != 200 {
		t.Fatalf("hapus kedua seharusnya 200 (idempoten), dapat %d", st)
	}

	// ── Ikuti toko ──
	followers := func() float64 {
		t.Helper()
		_, body, _ := apiReq(t, app, "GET", "/api/shop/"+shopID, nil, "")
		n, _ := body["data"].(map[string]interface{})["follower_count"].(float64)
		return n
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/shops/"+shopID+"/follow", nil, sellerTok); st != 400 {
		t.Fatalf("mengikuti toko sendiri seharusnya 400, dapat %d", st)
	}
	if st, _, raw := apiReq(t, app, "POST", "/api/shops/"+shopID+"/follow", nil, b1); st != 201 {
		t.Fatalf("ikuti -> %d: %s", st, raw)
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/shops/"+shopID+"/follow", nil, b1); st != 200 {
		t.Fatalf("ikuti kedua seharusnya 200, dapat %d", st)
	}
	apiReq(t, app, "POST", "/api/shops/"+shopID+"/follow", nil, b2)
	if n := followers(); n != 2 {
		t.Fatalf("pengikut seharusnya 2, dapat %v", n)
	}
	if st, body, _ := apiReq(t, app, "GET", "/api/me/following", nil, b1); st != 200 || len(body["data"].([]interface{})) != 1 {
		t.Fatalf("GET /api/me/following -> %d %v", st, body["data"])
	}
	apiReq(t, app, "DELETE", "/api/shops/"+shopID+"/follow", nil, b1)
	apiReq(t, app, "DELETE", "/api/shops/"+shopID+"/follow", nil, b1)
	if n := followers(); n != 1 {
		t.Fatalf("setelah berhenti mengikuti (dua kali) pengikut seharusnya 1, dapat %v", n)
	}

	// Produk baru → hanya pengikut yang diberi tahu
	addProduct("Powerbank 10.000 mAh")
	b2OID, _ := primitive.ObjectIDFromHex(b2ID)
	if n, _ := db.Collection("notifications").CountDocuments(ctx, bson.M{"user_id": b2OID, "type": "follow"}); n != 1 {
		t.Fatalf("pengikut seharusnya dapat 1 notifikasi produk baru, dapat %d", n)
	}
	if n, _ := db.Collection("notifications").CountDocuments(ctx, bson.M{"user_id": b1OID, "type": "follow"}); n != 0 {
		t.Fatalf("yang sudah berhenti mengikuti tidak boleh dapat notifikasi, dapat %d", n)
	}
}
