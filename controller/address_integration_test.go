package controller_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

// ─── Buku alamat: CRUD, batas 5, privasi, dan pemakaiannya saat checkout ────
func TestAddressBook_Integration(t *testing.T) {
	app, db := setupIntegrationApp(t)
	_, adminTok := registerAndLogin(t, app, db, "Admin Alamat", "admin.al@test.vendora.id", "08140000001", "AdminPass123!", "admin")
	_, sellerTok := registerAndLogin(t, app, db, "Penjual Alamat", "seller.al@test.vendora.id", "08140000002", "SellerPass123!", "seller")
	_, buyerTok := registerAndLogin(t, app, db, "Pembeli Alamat", "buyer.al@test.vendora.id", "08140000003", "BuyerPass123!", "buyer")

	form := func(label, street, city, district, village, post string) map[string]interface{} {
		return map[string]interface{}{"label": label, "recipient_name": "Siti Aminah", "phone": "081234567890", "city_code": city,
			"district": district, "village": village, "postal_code": post, "street": street, "landmark": "pagar hijau"}
	}
	home := form("Rumah", "Jl. Rahasia No. 99, RT 02/RW 03", "33.02", "Sumpiuh", "Kebokura", "53195")
	office := form("Kantor", "Jl. Tunjungan No. 1", "35.78", "Genteng", "Genteng", "60275")
	book := func(body map[string]interface{}) (list []map[string]interface{}, text string) {
		data := body["data"].(map[string]interface{})
		for _, x := range data["addresses"].([]interface{}) {
			list = append(list, x.(map[string]interface{}))
		}
		return list, data["address"].(string)
	}

	if st, _, _ := apiReq(t, app, "GET", "/api/user/addresses", nil, ""); st != 401 {
		t.Fatalf("tanpa login -> %d", st)
	}

	// Alamat teks lama tetap ada dan dikirim agar bisa dilengkapi
	profile := map[string]interface{}{"name": "Pembeli Alamat", "email": "buyer.al@test.vendora.id", "phone": "08140000003", "address": "Alamat lama, Bandung"}
	if st, _, raw := apiReq(t, app, "PUT", "/api/user/profile", profile, buyerTok); st != 200 {
		t.Fatalf("profil -> %d: %s", st, raw)
	}
	_, body, _ := apiReq(t, app, "GET", "/api/user/addresses", nil, buyerTok)
	if list, text := book(body); len(list) != 0 || text != "Alamat lama, Bandung" {
		t.Fatalf("alamat lama hilang: %v %q", list, text)
	}
	// Profil tanpa kolom address tidak menghapus alamat
	delete(profile, "address")
	apiReq(t, app, "PUT", "/api/user/profile", profile, buyerTok)
	if _, body, _ = apiReq(t, app, "GET", "/api/me", nil, buyerTok); body["data"].(map[string]interface{})["address"] != "Alamat lama, Bandung" {
		t.Fatalf("profil menghapus alamat: %v", body)
	}

	// Tambah dua alamat
	st, body, raw := apiReq(t, app, "POST", "/api/user/addresses", home, buyerTok)
	if st != 201 {
		t.Fatalf("tambah -> %d: %s", st, raw)
	}
	list, text := book(body)
	homeID := list[0]["id"].(string)
	if list[0]["is_primary"] != true || list[0]["city"] != "Kabupaten Banyumas" || !strings.HasSuffix(text, "Kabupaten Banyumas, Jawa Tengah") {
		t.Fatalf("alamat pertama: %v %q", list, text)
	}
	_, body, _ = apiReq(t, app, "POST", "/api/user/addresses", office, buyerTok)
	list, _ = book(body)
	officeID := list[1]["id"].(string)
	bad := form("Rumah", "Jl. Mawar No. 1", "99.99", "Sumpiuh", "Kebokura", "53195")
	if st, _, _ := apiReq(t, app, "POST", "/api/user/addresses", bad, buyerTok); st != 400 {
		t.Fatalf("kota tidak dikenal -> %d", st)
	}

	// Simpan profil tidak menimpa alamat utama dari buku alamat
	profile["address"] = "timpa"
	apiReq(t, app, "PUT", "/api/user/profile", profile, buyerTok)
	if _, body, _ = apiReq(t, app, "GET", "/api/me", nil, buyerTok); body["data"].(map[string]interface{})["address"] != text {
		t.Fatalf("profil menimpa alamat utama: %v", body)
	}

	// Privasi: orang lain tidak bisa mengubah, dan buku alamat tidak ikut daftar pengguna
	for _, m := range []string{"PUT", "DELETE"} {
		if st, _, _ := apiReq(t, app, m, "/api/user/addresses/"+homeID, home, sellerTok); st != 404 {
			t.Fatalf("%s alamat orang lain -> %d", m, st)
		}
	}
	if _, _, raw := apiReq(t, app, "GET", "/api/users", nil, adminTok); strings.Contains(raw, "Rahasia") || strings.Contains(raw, "city_code") {
		t.Fatal("daftar pengguna membocorkan buku alamat")
	}

	// Ubah, jadikan utama, dan id yang salah
	home["street"] = "Jl. Rahasia No. 100"
	if st, body, _ = apiReq(t, app, "PUT", "/api/user/addresses/"+homeID, home, buyerTok); st != 200 {
		t.Fatalf("ubah -> %d", st)
	}
	if st, body, _ = apiReq(t, app, "PUT", "/api/user/addresses/"+officeID+"/primary", nil, buyerTok); st != 200 {
		t.Fatalf("jadikan utama -> %d", st)
	}
	if _, text = book(body); !strings.HasSuffix(text, "Kota Surabaya, Jawa Timur") {
		t.Fatalf("alamat utama baru = %q", text)
	}
	for _, path := range []string{"/api/user/addresses/salah/primary", "/api/user/addresses/salah"} {
		if st, _, _ := apiReq(t, app, "PUT", path, home, buyerTok); st != 404 {
			t.Fatalf("PUT %s -> %d", path, st)
		}
	}

	// Enam permintaan bersamaan tidak boleh melewati batas 5
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			apiReq(t, app, "POST", "/api/user/addresses", form("Kos", fmt.Sprintf("Jl. Kos No. %d", i), "32.73", "Coblong", "Dago", "40135"), buyerTok)
		}(i)
	}
	wg.Wait()
	_, body, _ = apiReq(t, app, "GET", "/api/user/addresses", nil, buyerTok)
	list, _ = book(body)
	if len(list) < 3 || len(list) > 5 {
		t.Fatalf("jumlah alamat = %d", len(list))
	}
	for len(list) < 5 {
		_, body, _ = apiReq(t, app, "POST", "/api/user/addresses", office, buyerTok)
		list, _ = book(body)
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/user/addresses", office, buyerTok); st != 409 {
		t.Fatalf("alamat keenam -> %d", st)
	}

	// Ruko penjual: publik hanya melihat kota dan provinsi
	st, body, raw = apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{"category": "elektronik", "name": "Ruko Alamat", "description": "Uji alamat", "rental_days": 30}, sellerTok)
	if st != 201 {
		t.Fatalf("rent -> %d: %s", st, raw)
	}
	shopID := body["data"].(map[string]interface{})["shop"].(map[string]interface{})["id"].(string)
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok)
	apiReq(t, app, "POST", "/api/user/addresses", home, sellerTok)
	_, body, raw = apiReq(t, app, "GET", "/api/shop/"+shopID, nil, buyerTok)
	if !strings.Contains(raw, `"ship_from":"Kabupaten Banyumas, Jawa Tengah"`) || strings.Contains(raw, "Rahasia") || strings.Contains(raw, "pagar hijau") {
		t.Fatalf("halaman ruko publik: %s", raw)
	}

	// Checkout memakai alamat tersimpan, dan pesanan lama tidak ikut berubah
	st, body, raw = apiReq(t, app, "POST", "/api/product", map[string]interface{}{"shop_id": shopID, "name": "Lampu Meja", "price": 50000,
		"stock": 10, "category": "elektronik", "images": photoOf(t, app, sellerTok)}, sellerTok)
	if st != 201 {
		t.Fatalf("produk -> %d: %s", st, raw)
	}
	items := []map[string]interface{}{{"product_id": body["data"].(map[string]interface{})["id"], "shop_id": shopID, "quantity": 1}}
	buy := func(extra map[string]interface{}, tok string) (int, map[string]interface{}, string) {
		extra["items"], extra["courier_code"], extra["payment_method"] = items, "JNE", "QRIS"
		st, out, raw := apiReq(t, app, "POST", "/api/checkout", extra, tok)
		if st != 201 {
			return st, nil, raw
		}
		return st, out["data"].(map[string]interface{})["transactions"].([]interface{})[0].(map[string]interface{}), raw
	}
	st, tx, raw := buy(map[string]interface{}{"address_id": homeID}, buyerTok)
	if st != 201 {
		t.Fatalf("checkout alamat tersimpan -> %d: %s", st, raw)
	}
	if tx["recipient_name"] != "Siti Aminah" || tx["recipient_phone"] != "081234567890" || !strings.Contains(tx["shipping_address"].(string), "Jl. Rahasia No. 100") {
		t.Fatalf("pesanan: %v", tx)
	}
	if dest := tx["route_destination"].(map[string]interface{}); dest["city"] != "Kab. Banyumas" {
		t.Fatalf("titik peta: %v", dest)
	}
	if st, _, _ := buy(map[string]interface{}{"address_id": homeID}, adminTok); st != 403 {
		t.Fatalf("admin checkout -> %d", st)
	}
	if st, _, _ := buy(map[string]interface{}{"address_id": homeID}, sellerTok); st != 400 {
		t.Fatalf("checkout dengan alamat orang lain -> %d", st)
	}
	if st, once, raw := buy(map[string]interface{}{"address": office}, buyerTok); st != 201 || !strings.HasSuffix(once["shipping_address"].(string), "Kota Surabaya, Jawa Timur") {
		t.Fatalf("alamat sekali pakai -> %d: %s", st, raw)
	}
	if st, _, _ = apiReq(t, app, "DELETE", "/api/user/addresses/"+homeID, nil, buyerTok); st != 200 {
		t.Fatalf("hapus -> %d", st)
	}
	path := "/api/transaction/" + tx["id"].(string)
	if st, _, raw := apiReq(t, app, "GET", path, nil, sellerTok); st != 200 || !strings.Contains(raw, "Jl. Rahasia No. 100") || !strings.Contains(raw, "081234567890") {
		t.Fatalf("penjual harus melihat alamat & HP penerima -> %d: %s", st, raw)
	}
	if st, _, raw := apiReq(t, app, "GET", path, nil, adminTok); st != 200 || strings.Contains(raw, "Rahasia") || strings.Contains(raw, "081234567890") {
		t.Fatalf("admin seharusnya melihat data tersamar -> %d: %s", st, raw)
	}
}
