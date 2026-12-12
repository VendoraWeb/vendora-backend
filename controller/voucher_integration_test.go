package controller_test

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ─── SKENARIO 18: Voucher toko (Fase 1.2) ───────────────────────────────────
// Voucher kedaluwarsa / habis / di atas batas per pembeli ditolak; total di server sama
// dengan pratinjau; komisi dihitung dari harga setelah diskon; saldo cair & refund
// memperhitungkan potongan; pembatalan mengembalikan kuota.
func TestScenario18_ShopVouchers(t *testing.T) {
	app, db := setupIntegrationApp(t)
	ctx := context.Background()

	_, adminTok := registerAndLogin(t, app, db, "Admin Voucher", "admin.vc@test.vendora.id", "08130000001", "AdminPass123!", "admin")
	_, sellerTok := registerAndLogin(t, app, db, "Penjual Voucher", "seller.vc@test.vendora.id", "08130000002", "SellerPass123!", "seller")
	_, b1 := registerAndLogin(t, app, db, "Pembeli Satu", "b1.vc@test.vendora.id", "08130000003", "BuyerPass123!", "buyer")
	_, b2 := registerAndLogin(t, app, db, "Pembeli Dua", "b2.vc@test.vendora.id", "08130000004", "BuyerPass123!", "buyer")
	_, b3 := registerAndLogin(t, app, db, "Pembeli Tiga", "b3.vc@test.vendora.id", "08130000005", "BuyerPass123!", "buyer")

	st, rentBody, raw := apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{"category": "elektronik", "name": "Ruko Voucher", "description": "Uji voucher", "rental_days": 30}, sellerTok)
	if st != 201 {
		t.Fatalf("rent -> %d: %s", st, raw)
	}
	shopID := rentBody["data"].(map[string]interface{})["shop"].(map[string]interface{})["id"].(string)
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok)
	st, prodBody, raw := apiReq(t, app, "POST", "/api/product", map[string]interface{}{
		"shop_id": shopID, "name": "Sepatu Lari", "price": 200000, "stock": 30, "category": "elektronik",
		"images": photoOf(t, app, sellerTok)}, sellerTok)
	if st != 201 {
		t.Fatalf("product -> %d: %s", st, raw)
	}
	prodID := prodBody["data"].(map[string]interface{})["id"].(string)

	// ── CRUD voucher ──
	good := map[string]interface{}{
		"code": "hemat10", "type": "percent", "value": 10, "max_discount": 15000,
		"min_spend": 100000, "quota": 2, "per_buyer_limit": 1, "ends_at": time.Now().AddDate(0, 1, 0).Format("2006-01-02"),
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/shop/vouchers", map[string]interface{}{"code": "X1", "type": "percent", "value": 10, "quota": 1, "ends_at": time.Now().AddDate(0, 1, 0).Format("2006-01-02")}, sellerTok); st != 400 {
		t.Fatalf("voucher tidak valid seharusnya 400, dapat %d", st)
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/shop/vouchers", good, b1); st != 403 {
		t.Fatalf("pembeli membuat voucher seharusnya 403, dapat %d", st)
	}
	st, vBody, raw := apiReq(t, app, "POST", "/api/shop/vouchers", good, sellerTok)
	if st != 201 {
		t.Fatalf("buat voucher -> %d: %s", st, raw)
	}
	voucherID := vBody["data"].(map[string]interface{})["id"].(string)
	if code := vBody["data"].(map[string]interface{})["code"]; code != "HEMAT10" {
		t.Fatalf("kode harus huruf besar, dapat %v", code)
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/shop/vouchers", good, sellerTok); st != 409 {
		t.Fatalf("kode ganda seharusnya 409, dapat %d", st)
	}
	st, expBody, raw := apiReq(t, app, "POST", "/api/shop/vouchers", map[string]interface{}{
		"code": "LAWAS", "type": "fixed", "value": 5000, "quota": 5, "starts_at": "2020-01-01", "ends_at": "2020-01-02",
	}, sellerTok)
	if st != 201 {
		t.Fatalf("voucher lampau -> %d: %s", st, raw)
	}
	expiredID := expBody["data"].(map[string]interface{})["id"].(string)
	if st, list, _ := apiReq(t, app, "GET", "/api/shop/vouchers", nil, sellerTok); st != 200 || len(list["data"].([]interface{})) != 2 {
		t.Fatalf("GET /api/shop/vouchers -> %d, %v", st, list["data"])
	}

	// ── Pratinjau ──
	st, pv, raw := apiReq(t, app, "POST", "/api/vouchers/validate", map[string]interface{}{"code": "hemat10", "shop_id": shopID, "subtotal": 200000}, b1)
	if st != 200 || pv["data"].(map[string]interface{})["discount"] != float64(15000) {
		t.Fatalf("pratinjau seharusnya potong 15.000 -> %d: %s", st, raw)
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/vouchers/validate", map[string]interface{}{"code": "HEMAT10", "shop_id": shopID, "subtotal": 50000}, b1); st != 400 {
		t.Fatalf("di bawah minimal belanja seharusnya 400, dapat %d", st)
	}

	checkout := func(tok, code string) (int, map[string]interface{}, string) {
		body := map[string]interface{}{
			"recipient_name": "Penerima", "shipping_address": "Jl. Sudirman 10, Jakarta",
			"courier_code": "JNE", "payment_method": "QRIS",
			"items": []map[string]interface{}{{"product_id": prodID, "quantity": 1}},
		}
		if code != "" {
			body["vouchers"] = map[string]string{shopID: code}
		}
		st, out, raw := apiReq(t, app, "POST", "/api/checkout", body, tok)
		if st != 201 {
			return st, nil, raw
		}
		return st, out["data"].(map[string]interface{})["transactions"].([]interface{})[0].(map[string]interface{}), raw
	}

	if st, _, _ := checkout(b1, "LAWAS"); st != 400 {
		t.Fatalf("voucher kedaluwarsa seharusnya 400, dapat %d", st)
	}
	if st, _, _ := checkout(b1, "TIDAKADA"); st != 400 {
		t.Fatalf("kode tak dikenal seharusnya 400, dapat %d", st)
	}

	// ── Checkout dengan voucher: total server = pratinjau ──
	st, tx1, raw := checkout(b1, "hemat10")
	if st != 201 {
		t.Fatalf("checkout voucher -> %d: %s", st, raw)
	}
	want := map[string]float64{"subtotal_amount": 200000, "voucher_discount": 15000, "total_amount": 185000 + 18000, "platform_fee": 4625, "seller_net_amount": 180375}
	for k, v := range want {
		if tx1[k] != v {
			t.Fatalf("%s seharusnya %v, dapat %v", k, v, tx1[k])
		}
	}
	tx1ID := tx1["id"].(string)
	tx1OID, _ := primitive.ObjectIDFromHex(tx1ID)
	var hold struct {
		GrossAmount float64 `bson:"gross_amount"`
		TaxAmount   float64 `bson:"tax_amount"`
	}
	if err := db.Collection("wallet_ledgers").FindOne(ctx, bson.M{"transaction_id": tx1OID, "type": "escrow_hold"}).Decode(&hold); err != nil || hold.GrossAmount != 185000 || hold.TaxAmount != 4625 {
		t.Fatalf("escrow_hold harus 185.000 / pajak 4.625, dapat %+v (%v)", hold, err)
	}

	// Batas per pembeli & kuota
	if st, _, raw := checkout(b1, "HEMAT10"); st != 400 {
		t.Fatalf("pemakaian kedua oleh pembeli yang sama seharusnya 400, dapat %d: %s", st, raw)
	}
	st, tx2, raw := checkout(b2, "HEMAT10")
	if st != 201 {
		t.Fatalf("pembeli dua -> %d: %s", st, raw)
	}
	if st, _, _ := checkout(b3, "HEMAT10"); st != 400 {
		t.Fatalf("kuota habis seharusnya 400, dapat %d", st)
	}
	// Pembatalan sebelum dikirim mengembalikan kuota
	if st, _, raw := apiReq(t, app, "PUT", "/api/transaction/"+tx2["id"].(string)+"/status", map[string]string{"status": "cancelled"}, b2); st != 200 {
		t.Fatalf("batal -> %d: %s", st, raw)
	}
	vOID, _ := primitive.ObjectIDFromHex(voucherID)
	var vdoc struct {
		UsedCount int `bson:"used_count"`
	}
	_ = db.Collection("vouchers").FindOne(ctx, bson.M{"_id": vOID}).Decode(&vdoc)
	if vdoc.UsedCount != 1 {
		t.Fatalf("kuota seharusnya kembali ke 1 terpakai, dapat %d", vdoc.UsedCount)
	}
	st, tx3, raw := checkout(b3, "HEMAT10")
	if st != 201 {
		t.Fatalf("setelah kuota kembali, pembeli tiga -> %d: %s", st, raw)
	}

	// ── Saldo cair memakai harga setelah diskon ──
	for _, s := range []string{"paid", "shipped"} {
		apiReq(t, app, "PUT", "/api/transaction/"+tx1ID+"/status", map[string]string{"status": s}, sellerTok)
	}
	if st, _, raw := apiReq(t, app, "POST", "/api/transaction/"+tx1ID+"/confirm-received", nil, b1); st != 200 {
		t.Fatalf("confirm -> %d: %s", st, raw)
	}
	st, wBody, raw := apiReq(t, app, "GET", "/api/wallet/summary?shop_id="+shopID, nil, sellerTok)
	if st != 200 {
		t.Fatalf("wallet -> %d: %s", st, raw)
	}
	if got := wBody["data"].(map[string]interface{})["total_released_net"]; got != float64(180375) {
		t.Fatalf("saldo cair seharusnya 180.375, dapat %v", got)
	}

	// ── Refund lewat sengketa memakai nilai setelah voucher ──
	tx3ID := tx3["id"].(string)
	for _, s := range []string{"paid", "shipped"} {
		apiReq(t, app, "PUT", "/api/transaction/"+tx3ID+"/status", map[string]string{"status": s}, sellerTok)
	}
	st, dBody, raw := apiReq(t, app, "POST", "/api/disputes", map[string]interface{}{
		"transaction_id": tx3ID, "reason": "damaged", "description": "Sol sepatu lepas saat dibuka",
	}, b3)
	if st != 201 {
		t.Fatalf("dispute -> %d: %s", st, raw)
	}
	if amt := dBody["data"].(map[string]interface{})["amount"]; amt != float64(185000) {
		t.Fatalf("nilai sengketa seharusnya 185.000, dapat %v", amt)
	}
	dID := dBody["data"].(map[string]interface{})["id"].(string)
	if st, _, raw := apiReq(t, app, "PUT", "/api/dispute/"+dID+"/resolve", map[string]string{"decision": "refund", "note": "ok"}, adminTok); st != 200 {
		t.Fatalf("resolve -> %d: %s", st, raw)
	}
	tx3OID, _ := primitive.ObjectIDFromHex(tx3ID)
	var refund struct {
		GrossAmount float64 `bson:"gross_amount"`
	}
	if err := db.Collection("wallet_ledgers").FindOne(ctx, bson.M{"transaction_id": tx3OID, "type": "escrow_refund"}).Decode(&refund); err != nil || refund.GrossAmount != 185000 {
		t.Fatalf("refund seharusnya 185.000, dapat %+v (%v)", refund, err)
	}

	// ── Nonaktifkan & hapus ──
	if st, _, _ := apiReq(t, app, "PATCH", "/api/shop/vouchers/"+voucherID, map[string]interface{}{"active": false}, sellerTok); st != 200 {
		t.Fatalf("nonaktifkan -> %d", st)
	}
	if st, _, _ := apiReq(t, app, "POST", "/api/vouchers/validate", map[string]interface{}{"code": "HEMAT10", "shop_id": shopID, "subtotal": 200000}, b2); st != 400 {
		t.Fatalf("voucher nonaktif seharusnya 400, dapat %d", st)
	}
	if st, _, _ := apiReq(t, app, "DELETE", "/api/shop/vouchers/"+voucherID, nil, sellerTok); st != 409 {
		t.Fatalf("hapus voucher terpakai seharusnya 409, dapat %d", st)
	}
	if st, _, _ := apiReq(t, app, "DELETE", "/api/shop/vouchers/"+expiredID, nil, sellerTok); st != 200 {
		t.Fatalf("hapus voucher belum terpakai seharusnya 200, dapat %d", st)
	}
}
