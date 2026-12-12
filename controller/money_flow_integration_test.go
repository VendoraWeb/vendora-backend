package controller_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"vendora/controller"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ─── SKENARIO 26: Alur dana end-to-end (Fase 3, lihat docs/ALUR_DANA.md) ────
// A. bayar → kirim → diterima → saldo cair
// B. bayar → kirim → komplain → admin refund
// C. bayar → kirim → auto-selesai
// D. voucher + gratis ongkir: ledger benar saat release (D1) dan refund (D2)
// Status escrow yang dipakai hanya unpaid → held → released/refunded.
func TestScenario26_MoneyFlow(t *testing.T) {
	app, db := setupIntegrationApp(t)
	ctx := context.Background()

	_, adminTok := registerAndLogin(t, app, db, "Admin Dana", "admin.dana@test.vendora.id", "08200000001", "AdminPass123!", "admin")
	_, sellerTok := registerAndLogin(t, app, db, "Penjual Dana", "seller.dana@test.vendora.id", "08200000002", "SellerPass123!", "seller")
	_, buyerTok := registerAndLogin(t, app, db, "Pembeli Dana", "buyer.dana@test.vendora.id", "08200000003", "BuyerPass123!", "buyer")

	_, rentBody, _ := apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{"category": "elektronik", "name": "Ruko Alur Dana", "description": "Uji alur dana", "rental_days": 30, "plan": "basic"}, sellerTok)
	shopID := rentBody["data"].(map[string]interface{})["shop"].(map[string]interface{})["id"].(string)
	shopOID, _ := primitive.ObjectIDFromHex(shopID)
	apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok)

	product := func(name string, price int) string {
		t.Helper()
		st, b, raw := apiReq(t, app, "POST", "/api/product", map[string]interface{}{"shop_id": shopID, "name": name, "price": price, "stock": 50, "category": "elektronik", "images": photoOf(t, app, sellerTok)}, sellerTok)
		if st != 201 {
			t.Fatalf("product -> %d: %s", st, raw)
		}
		return b["data"].(map[string]interface{})["id"].(string)
	}
	small := product("Gantungan Kunci", 50000) // di bawah minimal gratis ongkir
	big := product("Tas Ransel", 200000)

	// Gratis ongkir: min. belanja 100.000 (setelah voucher), subsidi maks. 15.000
	if st, _, raw := apiReq(t, app, "PATCH", "/api/shop/free-shipping", map[string]interface{}{"enabled": true, "min_order": 100000, "max_subsidy": 15000}, sellerTok); st != 200 {
		t.Fatalf("gratis ongkir -> %d: %s", st, raw)
	}
	if st, _, raw := apiReq(t, app, "POST", "/api/shop/vouchers", map[string]interface{}{"code": "HEMAT20", "type": "fixed", "value": 20000, "quota": 10, "per_buyer_limit": 5, "ends_at": time.Now().AddDate(0, 1, 0).Format("2006-01-02")}, sellerTok); st != 201 {
		t.Fatalf("voucher -> %d: %s", st, raw)
	}

	// ── Pembantu ──
	type txDoc struct {
		Status          string              `bson:"status"`
		EscrowStatus    string              `bson:"escrow_status"`
		AutoCompleteAt  *primitive.DateTime `bson:"auto_complete_at"`
		AutoCompleted   bool                `bson:"auto_completed"`
		ReleasedAt      *primitive.DateTime `bson:"released_at"`
		VoucherDiscount float64             `bson:"voucher_discount"`
		ShippingSubsidy float64             `bson:"shipping_subsidy"`
		TotalAmount     float64             `bson:"total_amount"`
		PlatformFee     float64             `bson:"platform_fee"`
	}
	loadTx := func(id string) txDoc {
		t.Helper()
		oid, _ := primitive.ObjectIDFromHex(id)
		var d txDoc
		if err := db.Collection("transactions").FindOne(ctx, bson.M{"_id": oid}).Decode(&d); err != nil {
			t.Fatalf("baca transaksi %s: %v", id, err)
		}
		return d
	}
	type ledgerRow struct {
		Type        string  `bson:"type"`
		GrossAmount float64 `bson:"gross_amount"`
		TaxAmount   float64 `bson:"tax_amount"`
		NetAmount   float64 `bson:"net_amount"`
		Description string  `bson:"description"`
	}
	ledgers := func(id string) map[string]ledgerRow {
		t.Helper()
		oid, _ := primitive.ObjectIDFromHex(id)
		cur, err := db.Collection("wallet_ledgers").Find(ctx, bson.M{"transaction_id": oid})
		if err != nil {
			t.Fatal(err)
		}
		var rows []ledgerRow
		_ = cur.All(ctx, &rows)
		out := map[string]ledgerRow{}
		for _, r := range rows {
			if _, dup := out[r.Type]; dup {
				t.Fatalf("baris ledger %s ganda untuk pesanan %s", r.Type, id)
			}
			out[r.Type] = r
		}
		return out
	}
	expectRow := func(name string, r ledgerRow, gross, tax, net float64) {
		t.Helper()
		if r.GrossAmount != gross || r.TaxAmount != tax || r.NetAmount != net {
			t.Fatalf("%s: dapat gross=%v tax=%v net=%v, mau %v/%v/%v", name, r.GrossAmount, r.TaxAmount, r.NetAmount, gross, tax, net)
		}
	}
	type shopDoc struct {
		Balance       float64 `bson:"balance"`
		EscrowBalance float64 `bson:"escrow_balance"`
	}
	shop := func() shopDoc {
		var s shopDoc
		_ = db.Collection("shops").FindOne(ctx, bson.M{"_id": shopOID}).Decode(&s)
		return s
	}
	wallet := func() map[string]interface{} {
		t.Helper()
		_, w, raw := apiReq(t, app, "GET", "/api/wallet/summary?shop_id="+shopID, nil, sellerTok)
		d, ok := w["data"].(map[string]interface{})
		if !ok {
			t.Fatalf("wallet summary: %s", raw)
		}
		return d
	}
	// Bayar memakai jalur wait_payment → POST /payment/:id/pay (PayTransaction tidak diubah)
	orderAndPay := func(pid string, voucher bool) string {
		t.Helper()
		body := map[string]interface{}{
			"recipient_name": "Penerima", "shipping_address": "Jl. Pemuda 5, Surabaya",
			"courier_code": "JNE", "payment_method": "VA_BCA", "wait_payment": true,
			"items": []map[string]interface{}{{"product_id": pid, "quantity": 1}},
		}
		if voucher {
			body["vouchers"] = map[string]string{shopID: "HEMAT20"}
		}
		st, out, raw := apiReq(t, app, "POST", "/api/checkout", body, buyerTok)
		if st != 201 {
			t.Fatalf("checkout -> %d: %s", st, raw)
		}
		tx := out["data"].(map[string]interface{})["transactions"].([]interface{})[0].(map[string]interface{})
		id := tx["id"].(string)
		if d := loadTx(id); d.Status != "pending_payment" || d.EscrowStatus != "unpaid" || len(ledgers(id)) != 0 {
			t.Fatalf("sebelum bayar harus pending_payment/unpaid tanpa ledger: %+v", d)
		}
		if st, _, raw := apiReq(t, app, "POST", "/api/payment/"+id+"/pay", map[string]string{"payment_token": tx["payment_token"].(string)}, buyerTok); st != 200 {
			t.Fatalf("bayar -> %d: %s", st, raw)
		}
		if d := loadTx(id); d.Status != "pending" || d.EscrowStatus != "held" {
			t.Fatalf("setelah bayar harus pending/held: %+v", d)
		}
		return id
	}
	ship := func(id string) {
		t.Helper()
		for _, s := range []string{"paid", "shipped"} {
			if st, _, raw := apiReq(t, app, "PUT", "/api/transaction/"+id+"/status", map[string]string{"status": s}, sellerTok); st != 200 {
				t.Fatalf("status %s -> %d: %s", s, st, raw)
			}
		}
	}
	dispute := func(id string) string {
		t.Helper()
		st, b, raw := apiReq(t, app, "POST", "/api/disputes", map[string]interface{}{"transaction_id": id, "reason": "damaged", "description": "Barang tiba dalam keadaan rusak"}, buyerTok)
		if st != 201 {
			t.Fatalf("komplain -> %d: %s", st, raw)
		}
		return b["data"].(map[string]interface{})["id"].(string)
	}

	// ── A. bayar → kirim → diterima → saldo cair ──
	a := orderAndPay(small, false)
	expectRow("A escrow_hold", ledgers(a)["escrow_hold"], 50000, 1250, 48750)
	if s := shop(); s.EscrowBalance != 48750 || s.Balance != 0 {
		t.Fatalf("A ditahan: %+v", s)
	}
	before := time.Now()
	ship(a)
	da := loadTx(a)
	if da.Status != "shipped" || da.EscrowStatus != "held" || da.AutoCompleteAt == nil {
		t.Fatalf("A dikirim: %+v", da)
	}
	// Batas auto-selesai = waktu kirim + 7 hari (bawaan)
	if due := da.AutoCompleteAt.Time(); due.Before(before.Add(controller.DefaultAutoComplete-time.Minute)) || due.After(time.Now().Add(controller.DefaultAutoComplete+time.Minute)) {
		t.Fatalf("auto_complete_at seharusnya ±7 hari dari pengiriman, dapat %v", due)
	}
	if st, _, raw := apiReq(t, app, "POST", "/api/transaction/"+a+"/confirm-received", nil, buyerTok); st != 200 {
		t.Fatalf("A diterima -> %d: %s", st, raw)
	}
	if d := loadTx(a); d.Status != "success" || d.EscrowStatus != "released" || d.ReleasedAt == nil {
		t.Fatalf("A selesai: %+v", d)
	}
	la := ledgers(a)
	expectRow("A escrow_release", la["escrow_release"], 50000, 1250, 48750)
	if _, has := la["shipping_subsidy"]; has || len(la) != 2 {
		t.Fatalf("A tanpa subsidi hanya punya hold+release, dapat %v", la)
	}
	if s := shop(); s.Balance != 48750 || s.EscrowBalance != 0 {
		t.Fatalf("A cair: %+v", s)
	}
	if w := wallet(); w["available_balance"] != float64(48750) || w["escrow_held_balance"] != float64(0) {
		t.Fatalf("A dompet: %+v", w)
	}

	// ── B. bayar → kirim → komplain → admin refund ──
	b := orderAndPay(small, false)
	ship(b)
	var stockBefore struct {
		Stock int `bson:"stock"`
	}
	smallOID, _ := primitive.ObjectIDFromHex(small)
	_ = db.Collection("products").FindOne(ctx, bson.M{"_id": smallOID}).Decode(&stockBefore)
	dispB := dispute(b)
	if d := loadTx(b); d.Status != "disputed" || d.EscrowStatus != "held" || d.AutoCompleteAt != nil {
		t.Fatalf("B dibekukan: status=disputed, held, tanpa auto_complete_at; dapat %+v", d)
	}
	// Dana beku: pembeli tidak bisa menyelesaikan, penjual tidak bisa membatalkan
	if st, _, _ := apiReq(t, app, "POST", "/api/transaction/"+b+"/confirm-received", nil, buyerTok); st != 409 {
		t.Fatalf("pesanan disengketakan seharusnya 409 untuk konfirmasi, dapat %d", st)
	}
	if st, _, raw := apiReq(t, app, "PUT", "/api/dispute/"+dispB+"/resolve", map[string]string{"decision": "refund", "note": "Foto bukti valid"}, adminTok); st != 200 {
		t.Fatalf("refund -> %d: %s", st, raw)
	}
	if d := loadTx(b); d.Status != "cancelled" || d.EscrowStatus != "refunded" {
		t.Fatalf("B refund: %+v", d)
	}
	lb := ledgers(b)
	expectRow("B escrow_refund", lb["escrow_refund"], 50000, 0, 50000)
	if _, has := lb["escrow_release"]; has || len(lb) != 2 {
		t.Fatalf("B refund hanya punya hold+refund, dapat %v", lb)
	}
	var stockAfter struct {
		Stock int `bson:"stock"`
	}
	_ = db.Collection("products").FindOne(ctx, bson.M{"_id": smallOID}).Decode(&stockAfter)
	if stockAfter.Stock != stockBefore.Stock {
		t.Fatalf("refund sengketa (barang sudah dikirim) tidak mengembalikan stok: %d -> %d", stockBefore.Stock, stockAfter.Stock)
	}
	if s := shop(); s.Balance != 48750 || s.EscrowBalance != 0 {
		t.Fatalf("B tidak boleh mengubah saldo aktif: %+v", s)
	}

	// ── C. bayar → kirim → auto-selesai ──
	c := orderAndPay(small, false)
	ship(c)
	cOID, _ := primitive.ObjectIDFromHex(c)
	// Majukan waktu: batas auto-selesai sudah lewat (hanya di DB test vdr_test_*)
	past := primitive.NewDateTimeFromTime(time.Now().Add(-time.Minute))
	if _, err := db.Collection("transactions").UpdateOne(ctx, bson.M{"_id": cOID}, bson.M{"$set": bson.M{"auto_complete_at": past}}); err != nil {
		t.Fatal(err)
	}
	controller.AutoCompleteDueOrders()
	if d := loadTx(c); d.Status != "success" || d.EscrowStatus != "released" || !d.AutoCompleted {
		t.Fatalf("C auto-selesai: %+v", d)
	}
	expectRow("C escrow_release", ledgers(c)["escrow_release"], 50000, 1250, 48750)
	controller.AutoCompleteDueOrders() // aman dipanggil ulang: tidak ada pencairan ganda (dicek ledgers())
	if len(ledgers(c)) != 2 {
		t.Fatal("C: auto-selesai berulang tidak boleh menambah baris ledger")
	}
	if s := shop(); s.Balance != 97500 || s.EscrowBalance != 0 {
		t.Fatalf("C cair: %+v", s)
	}

	// ── D1. voucher + gratis ongkir → release ──
	// Barang 200.000 - voucher 20.000 = 180.000 (≥ min 100.000) → subsidi min(ongkir JNE 18.000, 15.000) = 15.000
	d1 := orderAndPay(big, true)
	dd1 := loadTx(d1)
	if dd1.VoucherDiscount != 20000 || dd1.ShippingSubsidy != 15000 || dd1.TotalAmount != 183000 || dd1.PlatformFee != 4500 {
		t.Fatalf("D1 rincian: %+v", dd1)
	}
	hold := ledgers(d1)["escrow_hold"]
	expectRow("D1 escrow_hold", hold, 180000, 4500, 160500) // komisi dari harga setelah voucher; net sudah minus subsidi
	if !strings.Contains(hold.Description, "HEMAT20") || !strings.Contains(hold.Description, "Rp 15.000") {
		t.Fatalf("D1 deskripsi hold harus menyebut voucher & subsidi: %q", hold.Description)
	}
	if s := shop(); s.EscrowBalance != 160500 {
		t.Fatalf("D1 ditahan: %+v", s)
	}
	ship(d1)
	apiReq(t, app, "POST", "/api/transaction/"+d1+"/confirm-received", nil, buyerTok)
	l1 := ledgers(d1)
	expectRow("D1 escrow_release", l1["escrow_release"], 180000, 4500, 175500)
	expectRow("D1 shipping_subsidy", l1["shipping_subsidy"], 15000, 0, -15000)
	if l1["escrow_release"].NetAmount+l1["shipping_subsidy"].NetAmount != hold.NetAmount {
		t.Fatal("D1: release + subsidi harus sama dengan yang ditahan")
	}
	if s := shop(); s.Balance != 97500+160500 || s.EscrowBalance != 0 {
		t.Fatalf("D1 cair: saldo seharusnya naik tepat 160.500, dapat %+v", s)
	}

	// ── D2. voucher + gratis ongkir → komplain → refund ──
	d2 := orderAndPay(big, true)
	expectRow("D2 escrow_hold", ledgers(d2)["escrow_hold"], 180000, 4500, 160500)
	ship(d2)
	dispD2 := dispute(d2)
	apiReq(t, app, "PUT", "/api/dispute/"+dispD2+"/resolve", map[string]string{"decision": "refund", "note": "Barang rusak"}, adminTok)
	if d := loadTx(d2); d.Status != "cancelled" || d.EscrowStatus != "refunded" {
		t.Fatalf("D2 refund: %+v", d)
	}
	l2 := ledgers(d2)
	expectRow("D2 escrow_refund", l2["escrow_refund"], 180000, 0, 180000) // nilai barang setelah voucher
	if _, has := l2["shipping_subsidy"]; has {
		t.Fatal("D2: subsidi tidak boleh ditagihkan ke penjual saat refund")
	}
	if _, has := l2["escrow_release"]; has || len(l2) != 2 {
		t.Fatalf("D2 hanya punya hold+refund, dapat %v", l2)
	}
	if !strings.Contains(l2["escrow_refund"].Description, "tidak ditagihkan") {
		t.Fatalf("D2 deskripsi refund: %q", l2["escrow_refund"].Description)
	}
	if s := shop(); s.Balance != 258000 || s.EscrowBalance != 0 {
		t.Fatalf("D2 tidak boleh mengubah saldo aktif & escrow harus kembali 0: %+v", s)
	}

	// ── Ringkasan dompet cocok dengan ledger ──
	w := wallet()
	if w["total_released_net"] != float64(258000) || w["available_balance"] != float64(258000) ||
		w["escrow_held_balance"] != float64(0) || w["total_tax_paid"] != float64(1250+1250+4500) {
		t.Fatalf("ringkasan dompet akhir: %+v", w)
	}
	// Semua status escrow yang tercatat hanya dari himpunan resmi
	seen, _ := db.Collection("transactions").Distinct(ctx, "escrow_status", bson.M{})
	for _, v := range seen {
		if s, _ := v.(string); s != "released" && s != "refunded" && s != "held" && s != "unpaid" {
			t.Fatalf("status escrow tidak dikenal: %v", v)
		}
	}
}
