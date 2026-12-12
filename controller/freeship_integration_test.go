package controller_test

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ─── SKENARIO 20: Gratis ongkir ditanggung penjual (Fase 1.3) ───────────────
// Subsidi tidak melebihi batas, hanya berlaku di atas minimal belanja (setelah voucher),
// dipotong dari saldo penjual saat cair dengan baris ledger "shipping_subsidy", dan
// tidak ditagihkan bila pesanan batal.
func TestScenario20_FreeShipping(t *testing.T) {
	app, db := setupIntegrationApp(t)
	ctx := context.Background()

	_, adminTok := registerAndLogin(t, app, db, "Admin FS", "admin.fs@test.vendora.id", "08150000001", "AdminPass123!", "admin")
	_, sellerTok := registerAndLogin(t, app, db, "Penjual FS", "seller.fs@test.vendora.id", "08150000002", "SellerPass123!", "seller")
	_, buyerTok := registerAndLogin(t, app, db, "Pembeli FS", "buyer.fs@test.vendora.id", "08150000003", "BuyerPass123!", "buyer")

	_, rentBody, _ := apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{"category": "elektronik", "name": "Ruko FS", "description": "Uji gratis ongkir", "rental_days": 30}, sellerTok)
	shopID := rentBody["data"].(map[string]interface{})["shop"].(map[string]interface{})["id"].(string)
	shopOID, _ := primitive.ObjectIDFromHex(shopID)
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok)
	product := func(name string, price int) string {
		t.Helper()
		st, b, raw := apiReq(t, app, "POST", "/api/product", map[string]interface{}{"shop_id": shopID, "name": name, "price": price, "stock": 20, "category": "elektronik", "images": photoOf(t, app, sellerTok)}, sellerTok)
		if st != 201 {
			t.Fatalf("product -> %d: %s", st, raw)
		}
		return b["data"].(map[string]interface{})["id"].(string)
	}
	big := product("Speaker Bluetooth", 120000)
	small := product("Kabel Audio", 50000)

	// ── Pengaturan ──
	if st, _, _ := apiReq(t, app, "PATCH", "/api/shop/free-shipping", map[string]interface{}{"enabled": true, "max_subsidy": 500}, sellerTok); st != 400 {
		t.Fatalf("batas < 1000 seharusnya 400, dapat %d", st)
	}
	if st, _, _ := apiReq(t, app, "PATCH", "/api/shop/free-shipping", map[string]interface{}{"enabled": true, "min_order": 100000, "max_subsidy": 15000}, buyerTok); st != 403 {
		t.Fatalf("pembeli seharusnya 403, dapat %d", st)
	}
	if st, _, raw := apiReq(t, app, "PATCH", "/api/shop/free-shipping", map[string]interface{}{"enabled": true, "min_order": 100000, "max_subsidy": 15000}, sellerTok); st != 200 {
		t.Fatalf("aktifkan -> %d: %s", st, raw)
	}
	_, shopBody, _ := apiReq(t, app, "GET", "/api/shop/"+shopID, nil, "")
	if fs := shopBody["data"].(map[string]interface{})["free_shipping"].(map[string]interface{}); fs["enabled"] != true || fs["max_subsidy"] != float64(15000) {
		t.Fatalf("data gratis ongkir publik salah: %+v", fs)
	}

	checkout := func(pid, courier string, vouchers map[string]string) map[string]interface{} {
		t.Helper()
		body := map[string]interface{}{
			"recipient_name": "Penerima", "shipping_address": "Jl. Pemuda 5, Surabaya",
			"courier_code": courier, "payment_method": "QRIS",
			"items": []map[string]interface{}{{"product_id": pid, "quantity": 1}},
		}
		if vouchers != nil {
			body["vouchers"] = vouchers
		}
		st, out, raw := apiReq(t, app, "POST", "/api/checkout", body, buyerTok)
		if st != 201 {
			t.Fatalf("checkout -> %d: %s", st, raw)
		}
		return out["data"].(map[string]interface{})["transactions"].([]interface{})[0].(map[string]interface{})
	}
	expect := func(tx map[string]interface{}, want map[string]float64) {
		t.Helper()
		for k, v := range want {
			got, _ := tx[k].(float64)
			if got != v {
				t.Fatalf("%s seharusnya %v, dapat %v", k, v, got)
			}
		}
	}

	// Di atas minimal: subsidi dibatasi 15.000 dari ongkir JNE 18.000
	tx1 := checkout(big, "JNE", nil)
	expect(tx1, map[string]float64{"shipping_cost": 18000, "shipping_subsidy": 15000, "total_amount": 123000, "platform_fee": 3000, "seller_net_amount": 102000})
	var shop struct {
		EscrowBalance float64 `bson:"escrow_balance"`
		Balance       float64 `bson:"balance"`
	}
	_ = db.Collection("shops").FindOne(ctx, bson.M{"_id": shopOID}).Decode(&shop)
	if shop.EscrowBalance != 102000 {
		t.Fatalf("escrow ditahan seharusnya 102.000 (setelah komisi & subsidi), dapat %v", shop.EscrowBalance)
	}
	// Kurir mahal: subsidi tetap maksimal 15.000
	tx2 := checkout(big, "INSTANT", nil)
	expect(tx2, map[string]float64{"shipping_cost": 35000, "shipping_subsidy": 15000, "total_amount": 140000})
	// Di bawah minimal: tidak ada subsidi
	tx3 := checkout(small, "JNE", nil)
	expect(tx3, map[string]float64{"shipping_subsidy": 0, "total_amount": 68000})
	// Voucher membuat belanja di bawah minimal → subsidi hilang
	apiReq(t, app, "POST", "/api/shop/vouchers", map[string]interface{}{"code": "POTONG30", "type": "fixed", "value": 30000, "quota": 5, "ends_at": time.Now().AddDate(0, 1, 0).Format("2006-01-02")}, sellerTok)
	tx4 := checkout(big, "JNE", map[string]string{shopID: "POTONG30"})
	expect(tx4, map[string]float64{"voucher_discount": 30000, "shipping_subsidy": 0, "total_amount": 108000})

	// ── Batal sebelum dikirim: subsidi tidak ditagihkan, escrow kembali bersih ──
	for _, tx := range []map[string]interface{}{tx2, tx3, tx4} {
		if st, _, raw := apiReq(t, app, "PUT", "/api/transaction/"+tx["id"].(string)+"/status", map[string]string{"status": "cancelled"}, buyerTok); st != 200 {
			t.Fatalf("batal -> %d: %s", st, raw)
		}
	}
	_ = db.Collection("shops").FindOne(ctx, bson.M{"_id": shopOID}).Decode(&shop)
	if shop.EscrowBalance != 102000 {
		t.Fatalf("setelah pembatalan escrow seharusnya tinggal 102.000, dapat %v", shop.EscrowBalance)
	}

	// ── Cair: saldo berkurang tepat sebesar subsidi, ada baris ledger tersendiri ──
	id1 := tx1["id"].(string)
	for _, s := range []string{"paid", "shipped"} {
		apiReq(t, app, "PUT", "/api/transaction/"+id1+"/status", map[string]string{"status": s}, sellerTok)
	}
	if st, _, raw := apiReq(t, app, "POST", "/api/transaction/"+id1+"/confirm-received", nil, buyerTok); st != 200 {
		t.Fatalf("confirm -> %d: %s", st, raw)
	}
	_ = db.Collection("shops").FindOne(ctx, bson.M{"_id": shopOID}).Decode(&shop)
	if shop.Balance != 102000 || shop.EscrowBalance != 0 {
		t.Fatalf("saldo seharusnya 102.000 & escrow 0, dapat %v / %v", shop.Balance, shop.EscrowBalance)
	}
	tx1OID, _ := primitive.ObjectIDFromHex(id1)
	var sub struct {
		NetAmount float64 `bson:"net_amount"`
	}
	if err := db.Collection("wallet_ledgers").FindOne(ctx, bson.M{"transaction_id": tx1OID, "type": "shipping_subsidy"}).Decode(&sub); err != nil || sub.NetAmount != -15000 {
		t.Fatalf("ledger shipping_subsidy seharusnya -15.000, dapat %+v (%v)", sub, err)
	}
	if n, _ := db.Collection("wallet_ledgers").CountDocuments(ctx, bson.M{"shop_id": shopOID, "type": "shipping_subsidy"}); n != 1 {
		t.Fatalf("hanya pesanan yang cair yang boleh punya ledger subsidi, dapat %d", n)
	}
	_, w, _ := apiReq(t, app, "GET", "/api/wallet/summary?shop_id="+shopID, nil, sellerTok)
	if got := w["data"].(map[string]interface{})["total_released_net"]; got != float64(102000) {
		t.Fatalf("ringkasan dompet seharusnya 102.000, dapat %v", got)
	}

	// ── Dimatikan: tidak ada subsidi lagi ──
	apiReq(t, app, "PATCH", "/api/shop/free-shipping", map[string]interface{}{"enabled": false}, sellerTok)
	expect(checkout(big, "JNE", nil), map[string]float64{"shipping_subsidy": 0, "total_amount": 138000})
}
