package controller_test

import (
	"testing"
)

// ─── SKENARIO 23: Kustomisasi ruko (Fase 2.2) ───────────────────────────────
// Hanya paket dengan fitur kustomisasi; nilai tidak valid ditolak; tema tampil di data
// ruko publik tanpa login; turun paket menyembunyikan tema tanpa menghapusnya; reset.
func TestScenario23_ShopTheme(t *testing.T) {
	app, db := setupIntegrationApp(t)

	_, adminTok := registerAndLogin(t, app, db, "Admin Tema", "admin.tm@test.vendora.id", "08180000001", "AdminPass123!", "admin")
	_, sellerTok := registerAndLogin(t, app, db, "Penjual Tema", "seller.tm@test.vendora.id", "08180000002", "SellerPass123!", "seller")

	_, rentBody, _ := apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{"category": "elektronik", "name": "Ruko Tema", "description": "Uji tema", "rental_days": 30, "plan": "basic"}, sellerTok)
	shopID := rentBody["data"].(map[string]interface{})["shop"].(map[string]interface{})["id"].(string)
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok)

	good := map[string]interface{}{
		"primary_color": "#0B5D4B", "accent_color": "#f4b63d", "layout": "banner",
		"logo_url": "https://cdn.example.com/logo.png", "banner_url": "https://cdn.example.com/banner.jpg",
		"tagline": "Kopi lokal pilihan", "instagram": "@kopi.lokal", "tiktok": "kopi_lokal", "website": "https://kopi.id",
	}
	// Paket Basic tidak punya fitur kustomisasi
	if st, _, _ := apiReq(t, app, "PATCH", "/api/shop/theme", good, sellerTok); st != 403 {
		t.Fatalf("paket basic seharusnya 403, dapat %d", st)
	}
	if st, _, raw := apiReq(t, app, "PUT", "/api/shop/"+shopID+"/renew", map[string]interface{}{"rental_days": 30, "plan": "grow"}, sellerTok); st != 200 {
		t.Fatalf("naik ke grow -> %d: %s", st, raw)
	}

	for name, body := range map[string]map[string]interface{}{
		"warna CSS":    {"primary_color": "red;background:url(x)"},
		"logo js":      {"logo_url": "javascript:alert(1)"},
		"tagline HTML": {"tagline": "<img src=x onerror=alert(1)>"},
		"layout asing": {"layout": "<style>"},
	} {
		if st, _, _ := apiReq(t, app, "PATCH", "/api/shop/theme", body, sellerTok); st != 400 {
			t.Fatalf("%s seharusnya 400, dapat %d", name, st)
		}
	}
	st, tb, raw := apiReq(t, app, "PATCH", "/api/shop/theme", good, sellerTok)
	if st != 200 {
		t.Fatalf("simpan tema -> %d: %s", st, raw)
	}
	if th := tb["data"].(map[string]interface{}); th["primary_color"] != "#0b5d4b" || th["on_primary"] != "#ffffff" {
		t.Fatalf("tema tersimpan salah: %+v", th)
	}

	// Publik tanpa login melihat tema (lewat detail ruko & daftar ruko)
	_, pub, _ := apiReq(t, app, "GET", "/api/shop/"+shopID, nil, "")
	theme, ok := pub["data"].(map[string]interface{})["theme"].(map[string]interface{})
	if !ok || theme["layout"] != "banner" || theme["tagline"] != "Kopi lokal pilihan" || len(theme["social"].([]interface{})) != 3 {
		t.Fatalf("tema publik salah: %+v", pub["data"].(map[string]interface{})["theme"])
	}
	if _, has := pub["data"].(map[string]interface{})["theme_settings"]; has {
		t.Fatal("isian mentah tema tidak boleh terlihat publik")
	}
	_, list, _ := apiReq(t, app, "GET", "/api/shops", nil, "")
	found := false
	for _, s := range list["data"].([]interface{}) {
		m := s.(map[string]interface{})
		if m["id"] == shopID && m["theme"] != nil {
			found = true
		}
	}
	if !found {
		t.Fatal("tema seharusnya ikut di daftar ruko publik")
	}

	// Turun ke Basic: tema disembunyikan, datanya tetap ada untuk pemilik
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/renew", map[string]interface{}{"rental_days": 30, "plan": "basic"}, sellerTok)
	_, pub, _ = apiReq(t, app, "GET", "/api/shop/"+shopID, nil, "")
	if pub["data"].(map[string]interface{})["theme"] != nil {
		t.Fatal("tema seharusnya tidak tampil di paket tanpa fitur kustomisasi")
	}
	_, mine, _ := apiReq(t, app, "GET", "/api/shop/mine", nil, sellerTok)
	if mine["data"].(map[string]interface{})["theme_settings"] == nil {
		t.Fatal("isian tema tidak boleh hilang saat turun paket")
	}

	// Naik lagi lalu reset
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/renew", map[string]interface{}{"rental_days": 30, "plan": "grow"}, sellerTok)
	if st, _, _ := apiReq(t, app, "PATCH", "/api/shop/theme", map[string]interface{}{"reset": true}, sellerTok); st != 200 {
		t.Fatalf("reset -> %d", st)
	}
	_, pub, _ = apiReq(t, app, "GET", "/api/shop/"+shopID, nil, "")
	if pub["data"].(map[string]interface{})["theme"] != nil {
		t.Fatal("setelah reset tema seharusnya kosong")
	}
}
