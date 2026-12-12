package controller_test

import (
	"testing"
)

// ─── SKENARIO 17: Ulasan & rating (Fase 1.1) ────────────────────────────────
// Pembeli pesanan selesai bisa mengulas satu kali per produk per pesanan; non-pembeli
// ditolak 403; rata-rata rating produk & ruko benar dan ikut berubah saat admin
// menyembunyikan ulasan; penjual hanya bisa membalas satu kali.
func TestScenario17_ReviewsAndRatings(t *testing.T) {
	app, db := setupIntegrationApp(t)

	_, adminTok := registerAndLogin(t, app, db, "Admin Ulasan", "admin.rv@test.vendora.id", "08120000001", "AdminPass123!", "admin")
	_, sellerTok := registerAndLogin(t, app, db, "Penjual Ulasan", "seller.rv@test.vendora.id", "08120000002", "SellerPass123!", "seller")
	_, buyerTok := registerAndLogin(t, app, db, "Budi Santoso", "buyer.rv@test.vendora.id", "08120000003", "BuyerPass123!", "buyer")
	_, otherTok := registerAndLogin(t, app, db, "Orang Lain", "other.rv@test.vendora.id", "08120000004", "OtherPass123!", "buyer")

	st, rentBody, raw := apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{"category": "elektronik",
		"name": "Ruko Ulasan", "description": "Ruko uji ulasan", "rental_days": 30,
	}, sellerTok)
	if st != 201 {
		t.Fatalf("rent -> %d: %s", st, raw)
	}
	shopID := rentBody["data"].(map[string]interface{})["shop"].(map[string]interface{})["id"].(string)
	if st, _, raw := apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok); st != 200 {
		t.Fatalf("approve -> %d: %s", st, raw)
	}
	st, prodBody, raw := apiReq(t, app, "POST", "/api/product", map[string]interface{}{
		"shop_id": shopID, "name": "Kopi Gayo 250g", "price": 85000, "stock": 20, "category": "elektronik",
		"images": photoOf(t, app, sellerTok)}, sellerTok)
	if st != 201 {
		t.Fatalf("add product -> %d: %s", st, raw)
	}
	prodID := prodBody["data"].(map[string]interface{})["id"].(string)

	order := func(finish bool) string {
		t.Helper()
		st, body, raw := apiReq(t, app, "POST", "/api/checkout", map[string]interface{}{
			"recipient_name": "Budi", "shipping_address": "Jl. Asia Afrika 1, Bandung",
			"courier_code": "JNE", "payment_method": "QRIS",
			"items": []map[string]interface{}{{"product_id": prodID, "quantity": 1}},
		}, buyerTok)
		if st != 201 {
			t.Fatalf("checkout -> %d: %s", st, raw)
		}
		id := body["data"].(map[string]interface{})["transactions"].([]interface{})[0].(map[string]interface{})["id"].(string)
		if !finish {
			return id
		}
		for _, s := range []string{"paid", "shipped"} {
			if st, _, raw := apiReq(t, app, "PUT", "/api/transaction/"+id+"/status", map[string]string{"status": s}, sellerTok); st != 200 {
				t.Fatalf("status %s -> %d: %s", s, st, raw)
			}
		}
		if st, _, raw := apiReq(t, app, "POST", "/api/transaction/"+id+"/confirm-received", nil, buyerTok); st != 200 {
			t.Fatalf("confirm -> %d: %s", st, raw)
		}
		return id
	}
	review := func(tok, txID string, rating int) (int, map[string]interface{}, string) {
		return apiReq(t, app, "POST", "/api/reviews", map[string]interface{}{
			"transaction_id": txID, "product_id": prodID, "rating": rating, "comment": "Aroma mantap",
		}, tok)
	}

	tx1 := order(true)
	tx2 := order(true)
	pending := order(false)

	// Tamu ditolak 401, non-pembeli 403, pesanan belum selesai 400, rating di luar 1–5 400
	if st, _, _ := review("", tx1, 5); st != 401 {
		t.Fatalf("tamu seharusnya 401, dapat %d", st)
	}
	if st, _, _ := review(otherTok, tx1, 5); st != 403 {
		t.Fatalf("non-pembeli seharusnya 403, dapat %d", st)
	}
	if st, _, _ := review(buyerTok, pending, 5); st != 400 {
		t.Fatalf("pesanan belum selesai seharusnya 400, dapat %d", st)
	}
	if st, _, _ := review(buyerTok, tx1, 6); st != 400 {
		t.Fatalf("rating 6 seharusnya 400, dapat %d", st)
	}

	// Ulasan pertama sukses, ulasan kedua untuk pesanan yang sama ditolak 409
	st, rv1Body, raw := review(buyerTok, tx1, 5)
	if st != 201 {
		t.Fatalf("ulasan pertama -> %d: %s", st, raw)
	}
	rv1ID := rv1Body["data"].(map[string]interface{})["id"].(string)
	if st, _, _ := review(buyerTok, tx1, 1); st != 409 {
		t.Fatalf("ulasan ganda seharusnya 409, dapat %d", st)
	}
	st, rv2Body, raw := review(buyerTok, tx2, 2)
	if st != 201 {
		t.Fatalf("ulasan pesanan kedua -> %d: %s", st, raw)
	}
	rv2ID := rv2Body["data"].(map[string]interface{})["id"].(string)

	ratingOf := func(path string) (float64, float64) {
		t.Helper()
		st, body, raw := apiReq(t, app, "GET", path, nil, "")
		if st != 200 {
			t.Fatalf("GET %s -> %d: %s", path, st, raw)
		}
		d := body["data"].(map[string]interface{})
		avg, _ := d["rating_avg"].(float64)
		cnt, _ := d["rating_count"].(float64)
		return avg, cnt
	}
	if avg, cnt := ratingOf("/api/product/" + prodID); avg != 3.5 || cnt != 2 {
		t.Fatalf("rating produk seharusnya 3.5 dari 2 ulasan, dapat %v dari %v", avg, cnt)
	}
	if avg, cnt := ratingOf("/api/shop/" + shopID); avg != 3.5 || cnt != 2 {
		t.Fatalf("rating ruko seharusnya 3.5 dari 2 ulasan, dapat %v dari %v", avg, cnt)
	}

	// Daftar publik: nama disamarkan, ringkasan benar
	st, listBody, raw := apiReq(t, app, "GET", "/api/products/"+prodID+"/reviews", nil, "")
	if st != 200 {
		t.Fatalf("list reviews -> %d: %s", st, raw)
	}
	ld := listBody["data"].(map[string]interface{})
	rows := ld["reviews"].([]interface{})
	if len(rows) != 2 || rows[0].(map[string]interface{})["buyer_name"] != "B***o" {
		t.Fatalf("daftar ulasan publik salah: %s", raw)
	}
	if sum := ld["summary"].(map[string]interface{}); sum["avg"] != 3.5 || sum["count"] != float64(2) {
		t.Fatalf("ringkasan salah: %+v", sum)
	}

	// Balasan penjual: pembeli lain 403, pemilik ruko 200, balasan kedua 409
	if st, _, _ := apiReq(t, app, "POST", "/api/reviews/"+rv1ID+"/reply", map[string]string{"reply": "Hai"}, otherTok); st != 403 {
		t.Fatalf("pembeli membalas seharusnya 403, dapat %d", st)
	}
	if st, _, raw := apiReq(t, app, "POST", "/api/reviews/"+rv1ID+"/reply", map[string]string{"reply": "Terima kasih, Kak!"}, sellerTok); st != 200 {
		t.Fatalf("balasan penjual -> %d: %s", st, raw)
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/reviews/"+rv1ID+"/reply", map[string]string{"reply": "Lagi"}, sellerTok); st != 409 {
		t.Fatalf("balasan kedua seharusnya 409, dapat %d", st)
	}

	// Moderasi admin: alasan wajib; ulasan tersembunyi keluar dari rata-rata
	if st, _, _ := apiReq(t, app, "PATCH", "/api/admin/reviews/"+rv2ID+"/hide", map[string]interface{}{"hidden": true}, adminTok); st != 400 {
		t.Fatalf("sembunyikan tanpa alasan seharusnya 400, dapat %d", st)
	}
	if st, _, _ := apiReq(t, app, "PATCH", "/api/admin/reviews/"+rv2ID+"/hide", map[string]interface{}{"hidden": true, "reason": "x"}, sellerTok); st != 403 {
		t.Fatalf("penjual menyembunyikan ulasan seharusnya 403, dapat %d", st)
	}
	if st, _, raw := apiReq(t, app, "PATCH", "/api/admin/reviews/"+rv2ID+"/hide", map[string]interface{}{"hidden": true, "reason": "Kata kasar"}, adminTok); st != 200 {
		t.Fatalf("admin sembunyikan -> %d: %s", st, raw)
	}
	if avg, cnt := ratingOf("/api/product/" + prodID); avg != 5 || cnt != 1 {
		t.Fatalf("setelah disembunyikan rating seharusnya 5 dari 1, dapat %v dari %v", avg, cnt)
	}
	_, pub, _ := apiReq(t, app, "GET", "/api/products/"+prodID+"/reviews", nil, "")
	_, adm, _ := apiReq(t, app, "GET", "/api/products/"+prodID+"/reviews", nil, adminTok)
	if n := len(pub["data"].(map[string]interface{})["reviews"].([]interface{})); n != 1 {
		t.Fatalf("publik seharusnya melihat 1 ulasan, dapat %d", n)
	}
	if n := len(adm["data"].(map[string]interface{})["reviews"].([]interface{})); n != 2 {
		t.Fatalf("admin seharusnya melihat 2 ulasan, dapat %d", n)
	}
	if st, _, _ := apiReq(t, app, "PATCH", "/api/admin/reviews/"+rv2ID+"/hide", map[string]interface{}{"hidden": false}, adminTok); st != 200 {
		t.Fatalf("tampilkan kembali -> %d", st)
	}
	if avg, cnt := ratingOf("/api/product/" + prodID); avg != 3.5 || cnt != 2 {
		t.Fatalf("setelah ditampilkan kembali seharusnya 3.5 dari 2, dapat %v dari %v", avg, cnt)
	}

	// Ulasan saya
	st, mine, _ := apiReq(t, app, "GET", "/api/reviews/mine", nil, buyerTok)
	if st != 200 || len(mine["data"].([]interface{})) != 2 {
		t.Fatalf("GET /api/reviews/mine -> %d, %v", st, mine["data"])
	}
}
