package controller_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"vendora/chathub"
	"vendora/controller"
	"vendora/model"
	"vendora/url"

	"github.com/gofiber/fiber/v2"
	"github.com/gorilla/websocket"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

func startTestChatWS(t *testing.T) (*httptest.Server, *controller.ChatWSServer, string) {
	t.Helper()
	hub := chathub.NewHub(5)
	wsSrv := controller.NewChatWSServer(hub, controller.ChatWSOptions{
		OriginChecker:    url.IsAllowedOrigin,
		AllowEmptyOrigin: true,
		EditWindow:       15 * time.Minute,
		AuthTimeout:      3 * time.Second,
	})
	ts := httptest.NewServer(wsSrv)
	t.Cleanup(ts.Close)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")
	return ts, wsSrv, wsURL
}

func dialAndAuth(t *testing.T, wsURL, token string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws failed: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if err := conn.WriteJSON(chathub.InboundFrame{Type: "auth", Token: token}); err != nil {
		t.Fatalf("write auth failed: %v", err)
	}
	f := readWSFrame(t, conn, 3*time.Second)
	if f.Type != "ack" || f.Action != "auth" {
		t.Fatalf("expected auth ack, got %+v", f)
	}
	return conn
}

func readWSFrame(t *testing.T, conn *websocket.Conn, wait time.Duration) chathub.OutboundFrame {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read ws frame failed: %v", err)
	}
	var f chathub.OutboundFrame
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("unmarshal ws frame %s: %v", string(data), err)
	}
	return f
}

func waitForFrameType(t *testing.T, conn *websocket.Conn, wantType string, wait time.Duration) chathub.OutboundFrame {
	t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("timeout waiting for frame %q: %v", wantType, err)
		}
		var f chathub.OutboundFrame
		if err := json.Unmarshal(data, &f); err == nil && f.Type == wantType {
			return f
		}
	}
	t.Fatalf("frame %q not received within %v", wantType, wait)
	return chathub.OutboundFrame{}
}

func waitForJoinAck(t *testing.T, conn *websocket.Conn, wantRoom string, wait time.Duration) chathub.OutboundFrame {
	t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("timeout waiting for join ack %q: %v", wantRoom, err)
		}
		var f chathub.OutboundFrame
		if err := json.Unmarshal(data, &f); err == nil && f.Type == "ack" && f.Action == "join" && f.Room == wantRoom {
			return f
		}
	}
	t.Fatalf("join ack %q not received within %v", wantRoom, wait)
	return chathub.OutboundFrame{}
}

func waitForSendAck(t *testing.T, conn *websocket.Conn, clientMsgID string, wait time.Duration) chathub.OutboundFrame {
	t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("timeout waiting for send ack %q: %v", clientMsgID, err)
		}
		var f chathub.OutboundFrame
		if err := json.Unmarshal(data, &f); err == nil && f.Type == "ack" && f.Action == "send" && f.ClientMsgID == clientMsgID {
			return f
		}
	}
	t.Fatalf("send ack %q not received within %v", clientMsgID, wait)
	return chathub.OutboundFrame{}
}

func waitForMessageText(t *testing.T, conn *websocket.Conn, wantSubstr string, wait time.Duration) chathub.OutboundFrame {
	t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("timeout waiting for message containing %q: %v", wantSubstr, err)
		}
		var f chathub.OutboundFrame
		if err := json.Unmarshal(data, &f); err == nil && f.Type == "message" {
			if m, ok := f.Message.(map[string]interface{}); ok {
				if txt, _ := m["text"].(string); strings.Contains(txt, wantSubstr) {
					return f
				}
			}
		}
	}
	t.Fatalf("message containing %q not received within %v", wantSubstr, wait)
	return chathub.OutboundFrame{}
}

func seedActiveShopForChat(t *testing.T, app *fiber.App, sellerTok, adminTok, shopName string) string {
	t.Helper()
	st, body, raw := apiReq(t, app, "POST", "/api/shop/rent", map[string]interface{}{
		"name":        shopName,
		"description": "Ruko untuk uji chat real-time",
		"rental_days": 30,
		"category":    "elektronik",
	}, sellerTok)
	if st != http.StatusCreated {
		t.Fatalf("rent shop failed (%d): %s", st, raw)
	}
	shopID := body["data"].(map[string]interface{})["shop"].(map[string]interface{})["id"].(string)
	st, _, raw = apiReq(t, app, "PUT", "/api/shop/"+shopID+"/status", map[string]string{"status": "active"}, adminTok)
	if st != http.StatusOK {
		t.Fatalf("activate shop failed (%d): %s", st, raw)
	}
	return shopID
}

// ─── SKENARIO 29–35: Chat Real-Time "1 Server untuk Semua" ───────────────────
// Mencakup: (29) broadcast real-time + reply + read_receipt, (30) isolasi ruang,
// (31) edit & soft-delete + riwayat audit DB, (32) kunci permanen setelah sengketa,
// (33) penolakan token invalid & akun diblokir, (34) Grup Pemilik Ruko multi-seller + admin,
// (35) ruang sengketa 3 pihak (admin hanya diizinkan saat sengketa berstatus open).
func TestScenarios29To35_RealtimeChatHubAndDisputeLock(t *testing.T) {
	app, db := setupIntegrationApp(t)
	_, _, wsURL := startTestChatWS(t)

	adminID, adminTok := registerAndLogin(t, app, db, "Admin Chat", "adm_chat@test.com", "08110000101", "AdminPass123", "admin")
	seller1ID, seller1Tok := registerAndLogin(t, app, db, "Pemilik Ruko 1", "sel1_chat@test.com", "08110000102", "SellerPass123", "seller")
	seller2ID, seller2Tok := registerAndLogin(t, app, db, "Pemilik Ruko 2", "sel2_chat@test.com", "08110000103", "SellerPass123", "seller")
	buyer1ID, buyer1Tok := registerAndLogin(t, app, db, "Pembeli Satu", "buy1_chat@test.com", "08110000104", "BuyerPass123", "buyer")
	buyer2ID, buyer2Tok := registerAndLogin(t, app, db, "Pembeli Dua", "buy2_chat@test.com", "08110000105", "BuyerPass123", "buyer")
	_ = adminID
	_ = seller1ID
	_ = seller2ID

	shop1ID := seedActiveShopForChat(t, app, seller1Tok, adminTok, "Ruko Real-Time A")
	shop2ID := seedActiveShopForChat(t, app, seller2Tok, adminTok, "Ruko Real-Time B")

	room1 := chathub.ConvRoom(shop1ID, buyer1ID)
	room2 := chathub.ConvRoom(shop2ID, buyer2ID)

	// ── SKENARIO 33: Token tidak valid & akun diblokir ditolak pada frame auth ──
	t.Run("Skenario33_InvalidAndBannedTokenRejected", func(t *testing.T) {
		cBad, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		if err != nil {
			t.Fatalf("dial failed: %v", err)
		}
		defer cBad.Close()
		_ = cBad.WriteJSON(chathub.InboundFrame{Type: "auth", Token: "vdr_token_palsu_tidak_ada"})
		f := readWSFrame(t, cBad, 3*time.Second)
		if f.Type != "error" || f.Code != "unauthorized" {
			t.Fatalf("expected unauthorized error for bad token, got %+v", f)
		}

		// Akun diblokir juga wajib ditolak
		banID, banTok := registerAndLogin(t, app, db, "Akun Ban", "ban_chat@test.com", "08110000109", "BanPass123", "buyer")
		banOID, _ := primitive.ObjectIDFromHex(banID)
		_, _ = db.Collection("users").UpdateOne(context.Background(), bson.M{"_id": banOID}, bson.M{"$set": bson.M{"banned": true}})
		cBan, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		if err != nil {
			t.Fatalf("dial failed: %v", err)
		}
		defer cBan.Close()
		_ = cBan.WriteJSON(chathub.InboundFrame{Type: "auth", Token: banTok})
		fb := readWSFrame(t, cBan, 3*time.Second)
		if fb.Type != "error" || fb.Code != "unauthorized" {
			t.Fatalf("expected unauthorized error for banned user, got %+v", fb)
		}
	})

	// ── SKENARIO 29 & 30: Broadcast real-time di ruang sama + isolasi ruang lain ──
	wsBuyer1 := dialAndAuth(t, wsURL, buyer1Tok)
	wsSeller1 := dialAndAuth(t, wsURL, seller1Tok)
	wsBuyer2 := dialAndAuth(t, wsURL, buyer2Tok)

	_ = wsBuyer1.WriteJSON(chathub.InboundFrame{Type: "join", Room: room1})
	_ = waitForFrameType(t, wsBuyer1, "ack", 3*time.Second)
	_ = wsSeller1.WriteJSON(chathub.InboundFrame{Type: "join", Room: room1})
	joinAck := waitForFrameType(t, wsSeller1, "ack", 3*time.Second)
	if len(joinAck.Users) != 2 {
		t.Fatalf("Skenario 29: expected 2 online users in room1, got %d", len(joinAck.Users))
	}
	_ = wsBuyer2.WriteJSON(chathub.InboundFrame{Type: "join", Room: room2})
	_ = waitForFrameType(t, wsBuyer2, "ack", 3*time.Second)

	// Kirim pesan dari buyer1 → seller1 menerima real-time, buyer2 di room2 TIDAK menerima
	_ = wsBuyer1.WriteJSON(chathub.InboundFrame{
		Type:        "send",
		Room:        room1,
		ClientMsgID: "cmsg-1",
		Text:        "Halo kak, barang ini ready?",
	})
	ackSend := waitForSendAck(t, wsBuyer1, "cmsg-1", 3*time.Second)
	msgMap := ackSend.Message.(map[string]interface{})
	firstMsgID := msgMap["id"].(string)

	gotSeller := waitForFrameType(t, wsSeller1, "message", 3*time.Second)
	gotSellerMsg := gotSeller.Message.(map[string]interface{})
	if gotSellerMsg["text"] != "Halo kak, barang ini ready?" {
		t.Fatalf("Skenario 29: seller received wrong message: %+v", gotSellerMsg)
	}

	// Skenario 30: pastikan buyer2 di room2 tidak menerima pesan dari room1
	_ = wsBuyer2.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	for {
		_, data, err := wsBuyer2.ReadMessage()
		if err != nil {
			break // timeout sesuai harapan: tidak ada kebocoran pesan antar ruang
		}
		var f chathub.OutboundFrame
		_ = json.Unmarshal(data, &f)
		if f.Type == "message" && f.Room == room1 {
			t.Fatalf("Skenario 30 GAGAL: client di room2 menerima pesan dari room1: %s", string(data))
		}
	}

	// Reply pesan dari seller1 ke pesan pertama buyer1
	_ = wsSeller1.WriteJSON(chathub.InboundFrame{
		Type:    "send",
		Room:    room1,
		Text:    "Ready kak, silakan checkout!",
		ReplyTo: firstMsgID,
	})
	replyFrame := waitForMessageText(t, wsBuyer1, "Ready kak, silakan checkout!", 3*time.Second)
	replyMsg := replyFrame.Message.(map[string]interface{})
	if replyMsg["reply_to"] != firstMsgID || replyMsg["reply_preview"] == nil {
		t.Fatalf("Skenario 29: reply_to / reply_preview tidak tersimpan: %+v", replyMsg)
	}

	// ── SKENARIO 31: Edit & hapus lunak berhasil sebelum sengketa + audit DB ──
	_ = wsBuyer1.WriteJSON(chathub.InboundFrame{
		Type:      "edit",
		MessageID: firstMsgID,
		Text:      "Halo kak, barang warna hitam ready?",
	})
	editBroadcast := waitForFrameType(t, wsSeller1, "message_updated", 3*time.Second)
	editedMap := editBroadcast.Message.(map[string]interface{})
	if editedMap["text"] != "Halo kak, barang warna hitam ready?" || editedMap["edited_at"] == nil {
		t.Fatalf("Skenario 31: edit broadcast tidak sesuai: %+v", editedMap)
	}

	// Buat pesan kedua lalu soft-delete
	_ = wsBuyer1.WriteJSON(chathub.InboundFrame{
		Type:        "send",
		Room:        room1,
		ClientMsgID: "cmsg-del",
		Text:        "Pesan typo yang akan dihapus",
	})
	ackDelTarget := waitForSendAck(t, wsBuyer1, "cmsg-del", 3*time.Second)
	delMsgID := ackDelTarget.Message.(map[string]interface{})["id"].(string)

	_ = wsBuyer1.WriteJSON(chathub.InboundFrame{
		Type:      "delete",
		MessageID: delMsgID,
	})
	delBroadcast := waitForFrameType(t, wsSeller1, "message_deleted", 3*time.Second)
	delMap := delBroadcast.Message.(map[string]interface{})
	if delMap["text"] != "" || delMap["deleted_at"] == nil {
		t.Fatalf("Skenario 31: soft-delete broadcast tidak sesuai: %+v", delMap)
	}

	// Verifikasi audit trail tersimpan di MongoDB (edit_history & original_text)
	firstOID, _ := primitive.ObjectIDFromHex(firstMsgID)
	var dbFirst model.Message
	if err := db.Collection("messages").FindOne(context.Background(), bson.M{"_id": firstOID}).Decode(&dbFirst); err != nil {
		t.Fatalf("load edited message: %v", err)
	}
	if len(dbFirst.EditHistory) != 1 || dbFirst.EditHistory[0].Text != "Halo kak, barang ini ready?" {
		t.Fatalf("Skenario 31: edit_history audit tidak tercatat: %+v", dbFirst.EditHistory)
	}

	delOID, _ := primitive.ObjectIDFromHex(delMsgID)
	var dbDel model.Message
	if err := db.Collection("messages").FindOne(context.Background(), bson.M{"_id": delOID}).Decode(&dbDel); err != nil {
		t.Fatalf("load deleted message: %v", err)
	}
	if dbDel.OriginalText != "Pesan typo yang akan dihapus" || dbDel.DeletedAt == nil {
		t.Fatalf("Skenario 31: original_text audit tidak tersimpan: %+v", dbDel)
	}

	// ── SKENARIO 34: Grup Pemilik Ruko (multi-seller + admin, buyer ditolak) ──
	wsAdmin := dialAndAuth(t, wsURL, adminTok)
	wsSeller2 := dialAndAuth(t, wsURL, seller2Tok)

	// Buyer wajib ditolak masuk ke Grup Pemilik Ruko
	_ = wsBuyer1.WriteJSON(chathub.InboundFrame{Type: "join", Room: chathub.OwnersGroupRoom})
	errBuyerGroup := waitForFrameType(t, wsBuyer1, "error", 3*time.Second)
	if errBuyerGroup.Code != "forbidden" {
		t.Fatalf("Skenario 34: buyer harus ditolak masuk grup pemilik ruko, got %+v", errBuyerGroup)
	}

	// Seller1, Seller2, dan Admin masuk ke 1 ruang grup yang sama
	_ = wsSeller1.WriteJSON(chathub.InboundFrame{Type: "join", Room: chathub.OwnersGroupRoom})
	_ = waitForFrameType(t, wsSeller1, "ack", 3*time.Second)
	_ = wsSeller2.WriteJSON(chathub.InboundFrame{Type: "join", Room: chathub.OwnersGroupRoom})
	_ = waitForFrameType(t, wsSeller2, "ack", 3*time.Second)
	_ = wsAdmin.WriteJSON(chathub.InboundFrame{Type: "join", Room: chathub.OwnersGroupRoom})
	groupJoinAck := waitForFrameType(t, wsAdmin, "ack", 3*time.Second)
	if len(groupJoinAck.Users) != 3 {
		t.Fatalf("Skenario 34: expected 3 online users in owners group, got %d", len(groupJoinAck.Users))
	}

	_ = wsAdmin.WriteJSON(chathub.InboundFrame{
		Type: "send",
		Room: chathub.OwnersGroupRoom,
		Text: "Halo semua pemilik ruko, kuota elektronik minggu ini diperbarui.",
	})
	for name, conn := range map[string]*websocket.Conn{"seller1": wsSeller1, "seller2": wsSeller2} {
		gm := waitForMessageText(t, conn, "kuota elektronik minggu ini diperbarui", 3*time.Second)
		if gm.Room != chathub.OwnersGroupRoom {
			t.Fatalf("Skenario 34: %s received wrong room %q", name, gm.Room)
		}
	}

	// Forum Komunitas Vendora (group:community): buyer, seller, dan admin dapat berdiskusi bersama
	_ = wsBuyer1.WriteJSON(chathub.InboundFrame{Type: "join", Room: chathub.CommunityGroupRoom})
	_ = waitForJoinAck(t, wsBuyer1, chathub.CommunityGroupRoom, 3*time.Second)
	_ = wsSeller1.WriteJSON(chathub.InboundFrame{Type: "join", Room: chathub.CommunityGroupRoom})
	_ = waitForJoinAck(t, wsSeller1, chathub.CommunityGroupRoom, 3*time.Second)
	_ = wsAdmin.WriteJSON(chathub.InboundFrame{Type: "join", Room: chathub.CommunityGroupRoom})
	commAck := waitForJoinAck(t, wsAdmin, chathub.CommunityGroupRoom, 3*time.Second)
	if len(commAck.Users) != 3 {
		t.Fatalf("Skenario 34: expected 3 online users in community forum, got %d", len(commAck.Users))
	}
	_ = wsBuyer1.WriteJSON(chathub.InboundFrame{
		Type: "send",
		Room: chathub.CommunityGroupRoom,
		Text: "Halo semua, ada rekomendasi sepatu lari di Vendora?",
	})
	for name, conn := range map[string]*websocket.Conn{"seller1": wsSeller1, "admin": wsAdmin} {
		cm := waitForMessageText(t, conn, "rekomendasi sepatu lari", 3*time.Second)
		if cm.Room != chathub.CommunityGroupRoom {
			t.Fatalf("Skenario 34: %s received wrong community room %q", name, cm.Room)
		}
	}

	// ── SKENARIO 35 (bagian 1): Admin ditolak masuk percakapan sebelum sengketa dibuka ──
	_ = wsAdmin.WriteJSON(chathub.InboundFrame{Type: "join", Room: room1})
	errAdminNoDispute := waitForFrameType(t, wsAdmin, "error", 3*time.Second)
	if errAdminNoDispute.Code != "forbidden" {
		t.Fatalf("Skenario 35: admin tidak boleh masuk percakapan tanpa sengketa terbuka, got %+v", errAdminNoDispute)
	}

	// Buat produk → checkout → kirim → buka sengketa pada room1
	st, pBody, pRaw := apiReq(t, app, "POST", "/api/product", map[string]interface{}{
		"shop_id": shop1ID, "name": "Headset Uji Sengketa", "description": "Produk uji", "price": 150000, "stock": 5, "category": "elektronik",
		"images": photoOf(t, app, seller1Tok)}, seller1Tok)
	if st != http.StatusCreated {
		t.Fatalf("add product failed (%d): %s", st, pRaw)
	}
	prodID := pBody["data"].(map[string]interface{})["id"].(string)

	st, txBody, txRaw := apiReq(t, app, "POST", "/api/checkout", map[string]interface{}{
		"recipient_name": "Pembeli Satu", "shipping_address": "Jl. Uji 1, Bandung", "courier_code": "JNE", "payment_method": "QRIS",
		"items": []map[string]interface{}{{"product_id": prodID, "quantity": 1}},
	}, buyer1Tok)
	if st != http.StatusCreated {
		t.Fatalf("checkout failed (%d): %s", st, txRaw)
	}
	txData := txBody["data"].(map[string]interface{})
	txList := txData["transactions"].([]interface{})
	txID := txList[0].(map[string]interface{})["id"].(string)

	_, _, _ = apiReq(t, app, "PUT", "/api/transaction/"+txID+"/status", map[string]string{"status": "paid"}, seller1Tok)
	_, _, _ = apiReq(t, app, "PUT", "/api/transaction/"+txID+"/status", map[string]string{"status": "shipped"}, seller1Tok)

	st, _, dRaw := apiReq(t, app, "POST", "/api/disputes", map[string]interface{}{
		"transaction_id": txID,
		"reason":         "damaged",
		"description":    "Barang diterima dalam kondisi rusak pada kabelnya.",
	}, buyer1Tok)
	if st != http.StatusCreated {
		t.Fatalf("create dispute failed (%d): %s", st, dRaw)
	}

	// ── SKENARIO 32: Edit & hapus ditolak setelah sengketa dibuka (WS & REST) ──
	_ = wsBuyer1.WriteJSON(chathub.InboundFrame{
		Type:      "edit",
		MessageID: firstMsgID,
		Text:      "Mencoba mengubah bukti setelah sengketa",
	})
	lockEditErr := waitForFrameType(t, wsBuyer1, "error", 3*time.Second)
	if lockEditErr.Code != "chat_locked_dispute" {
		t.Fatalf("Skenario 32: edit setelah sengketa wajib ditolak chat_locked_dispute, got %+v", lockEditErr)
	}

	_ = wsBuyer1.WriteJSON(chathub.InboundFrame{
		Type:      "delete",
		MessageID: firstMsgID,
	})
	lockDelErr := waitForFrameType(t, wsBuyer1, "error", 3*time.Second)
	if lockDelErr.Code != "chat_locked_dispute" {
		t.Fatalf("Skenario 32: delete setelah sengketa wajib ditolak chat_locked_dispute, got %+v", lockDelErr)
	}

	// Cek juga fallback REST PATCH & DELETE ditolak 403
	st, _, _ = apiReq(t, app, "PATCH", "/api/chat/messages/"+firstMsgID, map[string]string{"text": "ubah lewat REST"}, buyer1Tok)
	if st != http.StatusForbidden {
		t.Fatalf("Skenario 32: REST PATCH setelah sengketa = %d, want 403", st)
	}
	st, _, _ = apiReq(t, app, "DELETE", "/api/chat/messages/"+firstMsgID, nil, buyer1Tok)
	if st != http.StatusForbidden {
		t.Fatalf("Skenario 32: REST DELETE setelah sengketa = %d, want 403", st)
	}

	// ── SKENARIO 35 (bagian 2): Admin masuk ruang sengketa 3 pihak & pesan terkirim ──
	_ = wsAdmin.WriteJSON(chathub.InboundFrame{Type: "join", Room: room1})
	adminJoinAck := waitForJoinAck(t, wsAdmin, room1, 3*time.Second)
	if !adminJoinAck.Locked {
		t.Fatalf("Skenario 35: join ack pada ruang sengketa wajib menandai locked=true")
	}

	_ = wsAdmin.WriteJSON(chathub.InboundFrame{
		Type: "send",
		Room: room1,
		Text: "Admin bergabung untuk mediasi sengketa. Mohon kirimkan foto paket.",
	})
	adminMsgBuyer := waitForMessageText(t, wsBuyer1, "Admin bergabung untuk mediasi sengketa", 3*time.Second)
	if adminMsgBuyer.Message.(map[string]interface{})["sender_role"] != "admin" {
		t.Fatalf("Skenario 35: pesan admin wajib membawa sender_role=admin: %+v", adminMsgBuyer.Message)
	}

	// Cek REST GET /api/chat/room/history mengembalikan locked=true & pesan sistem sengketa
	st, histBody, histRaw := apiReq(t, app, "GET", "/api/chat/room/history?room="+room1, nil, adminTok)
	if st != http.StatusOK {
		t.Fatalf("GET /api/chat/room/history -> %d: %s", st, histRaw)
	}
	histData := histBody["data"].(map[string]interface{})
	if histData["locked"] != true || histData["has_open_dispute"] != true {
		t.Fatalf("Skenario 35: room history locked/has_open_dispute mismatch: %+v", histData)
	}

	// Pastikan inbox seller tidak menampilkan Admin/System sebagai pembeli palsu
	st, inboxBody, inboxRaw := apiReq(t, app, "GET", "/api/chat/inbox?shop_id="+shop1ID, nil, seller1Tok)
	if st != http.StatusOK {
		t.Fatalf("GET /api/chat/inbox -> %d: %s", st, inboxRaw)
	}
	inboxItems := inboxBody["data"].([]interface{})
	if len(inboxItems) != 1 {
		t.Fatalf("Skenario 35: inbox seller harus tetap berisi 1 pembeli (bukan admin/system), dapat %d: %s", len(inboxItems), inboxRaw)
	}
}

// Pastikan tanda tangan helper tidak berubah (compile check mongo.Database)
var _ *mongo.Database
