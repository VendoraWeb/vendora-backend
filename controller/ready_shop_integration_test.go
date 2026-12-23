package controller_test

import (
	"strings"
	"testing"
)

// ─── SKENARIO 36: Ruko Siap Pakai (Kebaruan 2) ──────────────────────────────
// Penjual menyewa ruko dengan jenis usaha (kategori), mengambil template berisi kelompok &
// barang bawaan, membuat deskripsi otomatis, lalu menambah produk dari daftar bawaan.
// Produk tanpa foto, dengan foto dari internet, foto milik orang lain, atau lebih dari 10 foto
// ditolak; produk dengan beberapa foto unggahan tersimpan dan tampil dengan semua fotonya.
func TestScenario36_ReadyShop(t *testing.T) {
	app, db := setupIntegrationApp(t)
	type m = map[string]interface{}

	_, adminTok := registerAndLogin(t, app, db, "Admin Siap", "admin.rsp@test.vendora.id", "08290000001", "AdminPass123!", "admin")
	_, sellerTok := registerAndLogin(t, app, db, "Penjual Warung", "seller.rsp@test.vendora.id", "08290000002", "SellerPass123!", "seller")
	_, buyerTok := registerAndLogin(t, app, db, "Pembeli Siap", "buyer.rsp@test.vendora.id", "08290000003", "BuyerPass123!", "buyer")
	expect := func(what string, st, want int, raw string) {
		t.Helper()
		if st != want {
			t.Fatalf("%s -> %d (ingin %d): %s", what, st, want, raw)
		}
	}

	// ── Sewa ruko dengan jenis usaha Sembako (kategori makanan) ──
	st, rb, raw := apiReq(t, app, "POST", "/api/shop/rent", m{"name": "Warung Bu Siti", "description": "Warung sembako", "rental_days": 30, "category": "makanan"}, sellerTok)
	expect("sewa ruko", st, 201, raw)
	shopID := rb["data"].(m)["shop"].(m)["id"].(string)
	st, _, raw = apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", m{"status": "active"}, adminTok)
	expect("setujui ruko", st, 200, raw)

	// ── Template jenis usaha ──
	st, tb, raw := apiReq(t, app, "GET", "/api/shop-templates/makanan", nil, "")
	expect("ambil template", st, 200, raw)
	td := tb["data"].(m)
	tpl := td["template"].(m)
	if tpl["key"] != "sembako" || len(tpl["groups"].([]interface{})) != 6 || td["max_images"].(float64) != 10 {
		t.Fatalf("template sembako salah: %v", td)
	}
	items := tpl["items"].([]interface{})
	if len(items) < 30 || len(items) > 40 {
		t.Fatalf("barang bawaan %d, ingin 30–40", len(items))
	}
	var item m
	for _, x := range items {
		if x.(m)["group"] == "pokok" {
			item = x.(m)
			break
		}
	}
	if item == nil {
		t.Fatal("tidak ada barang bawaan kelompok pokok")
	}
	st, _, raw = apiReq(t, app, "GET", "/api/shop-templates/senjata", nil, "")
	expect("template kategori tak dikenal", st, 400, raw)
	_, ob, _ := apiReq(t, app, "GET", "/api/shop-templates/dapur", nil, "")
	if ob["data"].(m)["template"].(m)["key"] != "lainnya" {
		t.Fatal("kategori tanpa template khusus seharusnya memakai Lainnya")
	}

	// ── Deskripsi otomatis (penjual saja) ──
	isi := item["fields"].(m)["isi"].(string)
	descReq := m{"category": "makanan", "group": "pokok", "name": item["name"], "fields": m{"merek": "Merek Lokal", "isi": isi}}
	st, _, raw = apiReq(t, app, "POST", "/api/shop-templates/describe", descReq, buyerTok)
	expect("pembeli membuat deskripsi", st, 403, raw)
	st, _, raw = apiReq(t, app, "POST", "/api/shop-templates/describe", descReq, "")
	expect("tamu membuat deskripsi", st, 401, raw)
	st, db2, raw := apiReq(t, app, "POST", "/api/shop-templates/describe", descReq, sellerTok)
	expect("deskripsi otomatis", st, 200, raw)
	desc := db2["data"].(m)["description"].(string)
	for _, want := range []string{item["name"].(string) + " (Beras, minyak, gula).", "• Merek: Merek Lokal", "• Isi/kemasan: " + isi} {
		if !strings.Contains(desc, want) {
			t.Fatalf("deskripsi tidak memuat %q:\n%s", want, desc)
		}
	}

	// ── Tambah produk dari daftar bawaan: aturan foto, stok, harga ──
	product := func(images interface{}, price float64, stock int) (int, m, string) {
		t.Helper()
		body := m{"shop_id": shopID, "name": item["name"], "description": desc, "category": "makanan", "price": price, "stock": stock}
		if images != nil {
			body["images"] = images
		}
		return apiReq(t, app, "POST", "/api/product", body, sellerTok)
	}
	photos := func(n int, tok string) []string {
		t.Helper()
		out := []string{}
		for i := 0; i < n; i++ {
			out = append(out, photoOf(t, app, tok)...)
		}
		return out
	}
	st, _, raw = product(nil, 15000, 10)
	expect("produk tanpa foto", st, 400, raw)
	st, _, raw = product([]string{}, 15000, 10)
	expect("produk dengan daftar foto kosong", st, 400, raw)
	st, _, raw = product([]string{"https://images.unsplash.com/photo-123.jpg"}, 15000, 10)
	expect("produk dengan foto dari internet", st, 400, raw)
	st, _, raw = product(photoOf(t, app, buyerTok), 15000, 10)
	expect("produk dengan foto milik orang lain", st, 400, raw)
	eleven := photos(11, sellerTok)
	st, _, raw = product(eleven, 15000, 10)
	expect("produk dengan 11 foto", st, 400, raw)
	st, _, raw = product(eleven[:1], 0, 10)
	expect("produk harga 0", st, 400, raw)
	st, _, raw = product(eleven[:1], 15000, -1)
	expect("produk stok negatif", st, 400, raw)

	three := eleven[:3]
	st, pb, raw := product(three, 75000, 20)
	expect("produk dengan 3 foto", st, 201, raw)
	prodID := pb["data"].(m)["id"].(string)

	// Tampil di katalog dan detail dengan ketiga fotonya
	_, lb, _ := apiReq(t, app, "GET", "/api/products?shop_id="+shopID, nil, "")
	found := false
	for _, x := range lb["data"].([]interface{}) {
		if x.(m)["id"] == prodID {
			found = true
			if n := len(x.(m)["images"].([]interface{})); n != 3 {
				t.Fatalf("katalog: %d foto, ingin 3", n)
			}
		}
	}
	if !found {
		t.Fatal("produk tidak tampil di katalog ruko")
	}
	_, gb, _ := apiReq(t, app, "GET", "/api/product/"+prodID, nil, "")
	if imgs := gb["data"].(m)["images"].([]interface{}); len(imgs) != 3 || imgs[0] != three[0] {
		t.Fatalf("detail produk: foto salah %v", imgs)
	}

	// ── Edit: foto lama dipertahankan + foto baru boleh; foto internet & stok negatif ditolak ──
	st, _, raw = apiReq(t, app, "PUT", "/api/product/"+prodID, m{"images": append(append([]string{}, three...), eleven[3])}, sellerTok)
	expect("edit tambah foto", st, 200, raw)
	st, _, raw = apiReq(t, app, "PUT", "/api/product/"+prodID, m{"images": append(append([]string{}, three...), "https://evil.example.com/x.jpg")}, sellerTok)
	expect("edit dengan foto internet", st, 400, raw)
	st, _, raw = apiReq(t, app, "PUT", "/api/product/"+prodID, m{"stock": -3}, sellerTok)
	expect("edit stok negatif", st, 400, raw)
	_, gb, _ = apiReq(t, app, "GET", "/api/product/"+prodID, nil, "")
	if d := gb["data"].(m); len(d["images"].([]interface{})) != 4 || d["stock"].(float64) != 20 {
		t.Fatalf("produk setelah edit salah: images=%v stock=%v", d["images"], d["stock"])
	}
}
