package controller

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"vendora/chathub"
	"vendora/config"
	"vendora/helper"
	"vendora/model"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Chat pembeli ↔ penjual.
// "Real-time" memakai polling singkat (±2 detik) dari browser, karena backend
// berjalan di Vercel (serverless) yang tidak mendukung WebSocket.

const (
	maxChatText  = 2000
	maxChatImage = 3 << 20 // 3 MB setelah didekode (foto sudah dikompres di browser)
	maxChatFile  = 5 << 20 // 5 MB untuk lampiran dokumen (PDF, DOCX, DOC, XLSX, TXT, CSV)
)

var allowedChatMime = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
	"image/gif":  true,
}

var allowedChatDocMime = map[string]string{
	"application/pdf": ".pdf",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
	"application/msword": ".doc",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": ".xlsx",
	"text/plain": ".txt",
	"text/csv":   ".csv",
}

type SendMsgReq struct {
	ReceiverID string                 `json:"receiver_id"` // diisi pihak ruko: ID pembeli yang dibalas
	ShopID     string                 `json:"shop_id"`
	Text       string                 `json:"text"`
	Image      string                 `json:"image"`               // data URL foto (kompatibilitas lama)
	File       string                 `json:"file,omitempty"`      // data URL foto atau dokumen (PDF/DOCX/XLSX/TXT/CSV)
	FileName   string                 `json:"file_name,omitempty"` // nama asli file yang dikirim
	ReplyTo    string                 `json:"reply_to,omitempty"`  // opsional: ID pesan yang dibalas
	Context    *model.ChatContextCard `json:"context,omitempty"`   // opsional: kartu konteks produk/pesanan
}

// sanitizeChatFilename membersihkan nama file dari path traversal, karakter kontrol,
// serta tanda kutip agar aman pada header Content-Disposition.
func sanitizeChatFilename(raw, fallbackExt string) string {
	base := strings.TrimSpace(filepath.Base(strings.ReplaceAll(raw, "\\", "/")))
	if base == "" || base == "." || base == "/" {
		base = "lampiran" + fallbackExt
	}
	var b strings.Builder
	count := 0
	for _, r := range base {
		if r < 32 || r == 127 || r == '"' || r == '\'' || r == '/' || r == '\\' || r == ';' {
			continue
		}
		b.WriteRune(r)
		count++
		if count >= 100 {
			break
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "lampiran" + fallbackExt
	}
	if fallbackExt != "" && !strings.Contains(out, ".") {
		out += fallbackExt
	}
	return out
}

// verifyChatDocMagic memastikan isi file dokumen cocok dengan tanda tangan binernya
// (magic bytes) sehingga file berbahaya seperti HTML/JS/EXE yang diganti ekstensinya ditolak.
func verifyChatDocMagic(mime string, data []byte) bool {
	if len(data) == 0 {
		return false
	}
	switch mime {
	case "application/pdf":
		return bytes.HasPrefix(data, []byte("%PDF-"))
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return bytes.HasPrefix(data, []byte("PK\x03\x04"))
	case "application/msword":
		return bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	case "text/plain", "text/csv":
		if !utf8.Valid(data) {
			return false
		}
		headLen := len(data)
		if headLen > 512 {
			headLen = 512
		}
		lower := strings.ToLower(string(data[:headLen]))
		if strings.Contains(lower, "<script") || strings.Contains(lower, "<!doctype html") || strings.Contains(lower, "<html") || strings.Contains(lower, "<svg") {
			return false
		}
		return true
	default:
		return false
	}
}

// decodeChatAttachment memvalidasi & mendekode lampiran foto maupun dokumen (PDF, DOCX, DOC, XLSX, TXT, CSV).
func decodeChatAttachment(s, rawName string) (mime, safeName, kind string, data []byte, errMsg string) {
	const prefix = "data:"
	if !strings.HasPrefix(s, prefix) {
		return "", "", "", nil, "Format lampiran tidak dikenali"
	}
	comma := strings.IndexByte(s, ',')
	if comma < 0 {
		return "", "", "", nil, "Format lampiran tidak dikenali"
	}
	meta := s[len(prefix):comma]
	if !strings.HasSuffix(meta, ";base64") {
		return "", "", "", nil, "Format lampiran tidak dikenali"
	}
	rawMime := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(meta, ";base64")))
	if semi := strings.IndexByte(rawMime, ';'); semi >= 0 {
		rawMime = strings.TrimSpace(rawMime[:semi])
	}

	isImg := allowedChatMime[rawMime]
	docExt, isDoc := allowedChatDocMime[rawMime]
	if !isImg && !isDoc {
		return "", "", "", nil, "Format didukung: JPG, PNG, WEBP, GIF, PDF, DOCX, DOC, XLSX, TXT, atau CSV"
	}

	limit := maxChatFile
	if isImg {
		limit = maxChatImage
	}
	payload := s[comma+1:]
	if base64.StdEncoding.DecodedLen(len(payload)) > limit+4 {
		if isImg {
			return "", "", "", nil, "Ukuran foto maksimal 3 MB"
		}
		return "", "", "", nil, "Ukuran file maksimal 5 MB"
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(data) == 0 {
		return "", "", "", nil, "File rusak atau kosong, coba pilih ulang"
	}
	if len(data) > limit {
		if isImg {
			return "", "", "", nil, "Ukuran foto maksimal 3 MB"
		}
		return "", "", "", nil, "Ukuran file maksimal 5 MB"
	}

	if isImg {
		sniffed := http.DetectContentType(data)
		if !allowedChatMime[sniffed] {
			return "", "", "", nil, "File yang dikirim bukan foto valid"
		}
		ext := ".jpg"
		switch sniffed {
		case "image/png":
			ext = ".png"
		case "image/webp":
			ext = ".webp"
		case "image/gif":
			ext = ".gif"
		}
		return sniffed, sanitizeChatFilename(rawName, ext), "image", data, ""
	}

	if !verifyChatDocMagic(rawMime, data) {
		return "", "", "", nil, "Isi dokumen tidak sesuai format atau ditolak demi keamanan"
	}
	return rawMime, sanitizeChatFilename(rawName, docExt), "file", data, ""
}

// sanitizeContextCard memvalidasi kartu konteks produk/pesanan agar bebas tautan berbahaya.
func sanitizeContextCard(in *model.ChatContextCard) *model.ChatContextCard {
	if in == nil {
		return nil
	}
	kind := strings.ToLower(strings.TrimSpace(in.Type))
	if kind != "product" && kind != "order" {
		return nil
	}
	title := cleanText(in.Title, 120)
	if title == "" {
		return nil
	}
	meta := cleanText(in.Meta, 80)
	refID := cleanText(in.RefID, 48)
	link := safeNotifLink(in.Link)
	img := strings.TrimSpace(in.Image)
	if img != "" && !strings.HasPrefix(img, "https://") && !strings.HasPrefix(img, "/media/") && !strings.HasPrefix(img, "/api/media/") {
		img = ""
	}
	return &model.ChatContextCard{
		Type:  kind,
		RefID: refID,
		Title: title,
		Meta:  meta,
		Image: img,
		Link:  link,
	}
}

// decodeDataURL memvalidasi & mendekode foto dari browser.
func decodeDataURL(s string) (mime string, data []byte, errMsg string) {
	const prefix = "data:"
	if !strings.HasPrefix(s, prefix) {
		return "", nil, "Format foto tidak dikenali"
	}
	comma := strings.IndexByte(s, ',')
	if comma < 0 {
		return "", nil, "Format foto tidak dikenali"
	}
	meta := s[len(prefix):comma] // image/jpeg;base64
	if !strings.HasSuffix(meta, ";base64") {
		return "", nil, "Format foto tidak dikenali"
	}
	mime = strings.TrimSuffix(meta, ";base64")
	if !allowedChatMime[mime] {
		return "", nil, "Hanya foto JPG, PNG, WEBP, atau GIF yang bisa dikirim"
	}
	payload := s[comma+1:]
	if base64.StdEncoding.DecodedLen(len(payload)) > maxChatImage+4 {
		return "", nil, "Ukuran foto maksimal 3 MB"
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", nil, "Foto rusak, coba pilih ulang"
	}
	if len(data) > maxChatImage {
		return "", nil, "Ukuran foto maksimal 3 MB"
	}
	// Pastikan isinya benar-benar gambar, bukan sekadar label MIME
	sniffed := http.DetectContentType(data)
	if !allowedChatMime[sniffed] {
		return "", nil, "File yang dikirim bukan foto"
	}
	return sniffed, data, ""
}

// GetChatMedia mengirim foto chat. ID foto acak (ObjectID) dan tidak bisa ditebak dari daftar.
func GetChatMedia(c *fiber.Ctx) error {
	oid, err := primitive.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("ID foto tidak valid")
	}
	if config.DB == nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Database belum terhubung")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	var media model.ChatMedia
	if err := config.DB.Collection("chat_media").FindOne(ctx, bson.M{"_id": oid}).Decode(&media); err != nil {
		return c.Status(fiber.StatusNotFound).SendString("Foto tidak ditemukan")
	}
	c.Set(fiber.HeaderContentType, media.Mime)
	c.Set(fiber.HeaderCacheControl, "private, max-age=31536000, immutable")
	c.Set("X-Content-Type-Options", "nosniff")
	if !allowedChatMime[media.Mime] {
		name := sanitizeChatFilename(media.FileName, allowedChatDocMime[media.Mime])
		c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
		c.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	return c.Send(media.Data)
}

// ─── Percakapan = (ruko, pembeli) ────────────────────────────────────────────
// Pemilik ruko membalas dari kotak masuk rukonya.
// Pengirim selalu pengguna yang sedang masuk — tidak bisa mengirim atas nama orang lain.

const greetingText = "Terima kasih sudah menghubungi kami! Pesanmu sudah diterima dan akan segera dibalas oleh penjual."

func conversationFilter(shopOID, buyerOID primitive.ObjectID) bson.M {
	return bson.M{"shop_id": shopOID, "$or": []bson.M{{"sender_id": buyerOID}, {"receiver_id": buyerOID}}}
}

func SendMessage(c *fiber.Ctx) error {
	var req SendMsgReq
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Permintaan tidak valid")
	}
	req.Text = strings.TrimSpace(req.Text)
	rawAttachment := strings.TrimSpace(req.File)
	if rawAttachment == "" {
		rawAttachment = strings.TrimSpace(req.Image)
	}
	if req.ShopID == "" || (req.Text == "" && rawAttachment == "") {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Pesan atau lampiran wajib diisi")
	}
	if utf8.RuneCountInString(req.Text) > maxChatText {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Pesan terlalu panjang (maksimal 2000 karakter)")
	}
	if req.Text != "" {
		if _, bad := chathub.CheckProfanity(req.Text); bad {
			return helper.ErrorResponse(c, fiber.StatusBadRequest, chathub.ErrProfanityDetected.Error())
		}
	}
	shopOID, err := primitive.ObjectIDFromHex(req.ShopID)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Ruko tidak valid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	shop, err := loadShop(ctx, shopOID)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Ruko tidak ditemukan")
	}
	me := currentUser(c)
	shopSide := isShopOwner(shop, me.ID)

	var buyerOID, receiverOID primitive.ObjectID
	if shopSide {
		receiverOID, err = primitive.ObjectIDFromHex(req.ReceiverID)
		if err != nil || isShopOwner(shop, receiverOID) {
			return helper.ErrorResponse(c, fiber.StatusBadRequest, "Pilih pembeli yang akan dibalas")
		}
		buyerOID = receiverOID
	} else {
		buyerOID, receiverOID = me.ID, shop.OwnerID
	}
	isFirst := false
	if !shopSide {
		n, _ := config.DB.Collection("messages").CountDocuments(ctx, conversationFilter(shopOID, buyerOID))
		isFirst = n == 0
	}

	now := time.Now()
	room := chathub.ConvRoom(shopOID.Hex(), buyerOID.Hex())
	senderRole := me.Role
	if shopSide && senderRole != "admin" {
		senderRole = "seller"
	}
	msg := model.Message{
		ID:         primitive.NewObjectID(),
		Room:       room,
		SenderID:   me.ID,
		SenderName: me.Name,
		SenderRole: senderRole,
		ReceiverID: receiverOID,
		ShopID:     shopOID,
		Text:       req.Text,
		CreatedAt:  primitive.NewDateTimeFromTime(now),
	}
	if _, openDisputeID, _ := CheckConversationDispute(ctx, shopOID, buyerOID); openDisputeID != nil {
		msg.DisputeID = openDisputeID
	}
	if strings.TrimSpace(req.ReplyTo) != "" {
		if refID, preview, rerr := resolveReplyTarget(ctx, room, shopOID, buyerOID, req.ReplyTo); rerr == nil && refID != nil {
			msg.ReplyTo = refID
			msg.ReplyPreview = preview
		}
	}
	msg.Context = sanitizeContextCard(req.Context)
	if rawAttachment != "" {
		mime, safeName, kind, data, msgErr := decodeChatAttachment(rawAttachment, req.FileName)
		if msgErr != "" {
			return helper.ErrorResponse(c, fiber.StatusBadRequest, msgErr)
		}
		media := model.ChatMedia{
			ID:        primitive.NewObjectID(),
			ShopID:    shopOID,
			SenderID:  me.ID,
			FileName:  safeName,
			Mime:      mime,
			Data:      data,
			CreatedAt: primitive.NewDateTimeFromTime(now),
		}
		if _, err := config.DB.Collection("chat_media").InsertOne(ctx, media); err != nil {
			return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan lampiran")
		}
		if kind == "image" {
			msg.Image = media.ID.Hex()
		}
		msg.Attachment = &model.ChatAttachment{
			ID:   media.ID.Hex(),
			Name: safeName,
			Mime: mime,
			Size: int64(len(data)),
			Kind: kind,
		}
	}
	if _, err := config.DB.Collection("messages").InsertOne(ctx, msg); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Pesan gagal terkirim")
	}
	// Pesan pertama pembeli → salam otomatis toko (ditandai auto)
	if isFirst {
		_, _ = config.DB.Collection("messages").InsertOne(ctx, model.Message{
			ID:         primitive.NewObjectID(),
			Room:       room,
			SenderID:   shop.OwnerID,
			SenderName: shop.Name,
			SenderRole: "seller",
			ReceiverID: buyerOID,
			ShopID:     shopOID,
			Text:       greetingText,
			Kind:       "greeting",
			Auto:       true,
			CreatedAt:  primitive.NewDateTimeFromTime(now.Add(time.Second)),
		})
	}
	return helper.SuccessResponse(c, fiber.StatusCreated, "Pesan terkirim", msg)
}

// canSeeConversation: pembeli itu sendiri, pemilik ruko, atau admin (untuk moderasi REST).
// Catatan: pada ruang chat real-time WebSocket (`AuthorizeRoom`), admin dibatasi hanya
// dapat bergabung ke percakapan yang memiliki sengketa terbuka (status "open").
func canSeeConversation(me *model.User, shop *model.Shop, buyerOID primitive.ObjectID) bool {
	return me.ID == buyerOID || isAdmin(me) || isShopOwner(shop, me.ID)
}

func GetChatHistory(c *fiber.Ctx) error {
	buyerOID, err1 := primitive.ObjectIDFromHex(c.Query("buyer_id"))
	shopOID, err2 := primitive.ObjectIDFromHex(c.Query("shop_id"))
	if err1 != nil || err2 != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "buyer_id dan shop_id wajib diisi")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shop, err := loadShop(ctx, shopOID)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Ruko tidak ditemukan")
	}
	if !canSeeConversation(currentUser(c), shop, buyerOID) {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Kamu bukan peserta percakapan ini")
	}
	room := chathub.ConvRoom(shopOID.Hex(), buyerOID.Hex())
	// Ambil 500 pesan terbaru lalu balik ke urutan kronologis agar pesan ke-501+ tidak terpotong
	opts := options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}, {Key: "_id", Value: -1}}).SetLimit(500)
	cursor, err := config.DB.Collection("messages").Find(ctx, convRoomFilter(room, shopOID, buyerOID), opts)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat pesan")
	}
	defer cursor.Close(ctx)
	messages := []model.Message{}
	if err = cursor.All(ctx, &messages); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal membaca pesan")
	}
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "ok", messages)
}

type MarkReadReq struct {
	BuyerID string `json:"buyer_id"`
	ShopID  string `json:"shop_id"`
}

// MarkChatRead: tandai pesan dari pihak lawan sebagai dibaca (centang biru).
func MarkChatRead(c *fiber.Ctx) error {
	var req MarkReadReq
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Permintaan tidak valid")
	}
	buyerOID, err1 := primitive.ObjectIDFromHex(req.BuyerID)
	shopOID, err2 := primitive.ObjectIDFromHex(req.ShopID)
	if err1 != nil || err2 != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "ID tidak valid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	shop, err := loadShop(ctx, shopOID)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Ruko tidak ditemukan")
	}
	me := currentUser(c)
	filter := bson.M{"shop_id": shopOID, "read_at": bson.M{"$exists": false}}
	switch {
	case me.ID == buyerOID:
		filter["receiver_id"] = buyerOID
	case isShopOwner(shop, me.ID):
		filter["sender_id"] = buyerOID
	default:
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Kamu bukan peserta percakapan ini")
	}
	res, err := config.DB.Collection("messages").UpdateMany(ctx, filter,
		bson.M{"$set": bson.M{"read_at": primitive.NewDateTimeFromTime(time.Now())}})
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menandai pesan")
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "ok", fiber.Map{"updated": res.ModifiedCount})
}

type ChatInboxItem struct {
	BuyerID     primitive.ObjectID `json:"buyer_id"`
	BuyerName   string             `json:"buyer_name"`
	BuyerAvatar string             `json:"buyer_avatar"`
	LastMsg     string             `json:"last_message"`
	LastIsImage bool               `json:"last_is_image"`
	LastFromMe  bool               `json:"last_from_me"` // dibalas pihak ruko
	Unread      int                `json:"unread"`
	UpdatedAt   primitive.DateTime `json:"updated_at"`
}

type BuyerInboxItem struct {
	ShopID      primitive.ObjectID `json:"shop_id"`
	ShopName    string             `json:"shop_name"`
	OwnerID     primitive.ObjectID `json:"owner_id"`
	LastMsg     string             `json:"last_message"`
	LastIsImage bool               `json:"last_is_image"`
	LastFromMe  bool               `json:"last_from_me"`
	Unread      int                `json:"unread"`
	UpdatedAt   primitive.DateTime `json:"updated_at"`
}

// GetBuyerInbox: daftar ruko yang pernah dichat pengguna sebagai pembeli.
func GetBuyerInbox(c *fiber.Ctx) error {
	me := currentUser(c)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	opts := options.Find().SetSort(bson.M{"created_at": -1}).SetLimit(2000)
	cursor, err := config.DB.Collection("messages").Find(ctx, bson.M{"$or": []bson.M{{"sender_id": me.ID}, {"receiver_id": me.ID}}}, opts)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat chat")
	}
	defer cursor.Close(ctx)
	var messages []model.Message
	if err = cursor.All(ctx, &messages); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat chat")
	}
	byShop := map[primitive.ObjectID]*BuyerInboxItem{}
	order := []primitive.ObjectID{}
	for _, msg := range messages {
		if msg.ShopID.IsZero() {
			continue // abaikan pesan grup pemilik ruko agar tidak masuk kotak masuk DM pembeli
		}
		previewText := msg.Text
		if msg.DeletedAt != nil {
			previewText = "Pesan telah dihapus"
		} else if previewText == "" && msg.Attachment != nil && msg.Attachment.Kind == "file" {
			previewText = "[File] " + msg.Attachment.Name
		}
		item, ok := byShop[msg.ShopID]
		if !ok {
			item = &BuyerInboxItem{ShopID: msg.ShopID, LastMsg: previewText, LastIsImage: msg.Image != "",
				LastFromMe: msg.SenderID == me.ID, UpdatedAt: msg.CreatedAt}
			byShop[msg.ShopID] = item
			order = append(order, msg.ShopID)
		}
		if msg.ReceiverID == me.ID && msg.ReadAt == nil {
			item.Unread++
		}
	}
	inbox := make([]BuyerInboxItem, 0, len(order))
	for _, shopID := range order {
		shop, err := loadShop(ctx, shopID)
		if err != nil || isShopOwner(shop, me.ID) {
			continue // ruko dihapus, atau ruko sendiri (tampil di kotak masuk ruko)
		}
		item := byShop[shopID]
		item.ShopName, item.OwnerID = shop.Name, shop.OwnerID
		inbox = append(inbox, *item)
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "ok", inbox)
}

// GetSellerInbox: kotak masuk ruko untuk pemiliknya.
func GetSellerInbox(c *fiber.Ctx) error {
	if c.Query("shop_id") == "" {
		return GetBuyerInbox(c)
	}
	shopOID, err := primitive.ObjectIDFromHex(c.Query("shop_id"))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "shop_id tidak valid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shop, err := loadShop(ctx, shopOID)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Ruko tidak ditemukan")
	}
	me := currentUser(c)
	if !isShopOwner(shop, me.ID) && !isAdmin(me) {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Kamu bukan pemilik ruko ini")
	}
	opts := options.Find().SetSort(bson.M{"created_at": -1}).SetLimit(2000)
	cursor, err := config.DB.Collection("messages").Find(ctx, bson.M{"shop_id": shopOID}, opts)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat kotak masuk")
	}
	defer cursor.Close(ctx)
	var messages []model.Message
	if err = cursor.All(ctx, &messages); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat kotak masuk")
	}
	byBuyer := map[primitive.ObjectID]*ChatInboxItem{}
	order := []primitive.ObjectID{}
	for _, msg := range messages {
		buyer := msg.SenderID
		if msg.SenderID == shop.OwnerID || msg.SenderRole == "admin" || msg.SenderRole == "system" || msg.Kind == "system" {
			buyer = msg.ReceiverID
		}
		if buyer.IsZero() || buyer == shop.OwnerID {
			continue // pesan ke diri sendiri tidak ditampilkan
		}
		previewText := msg.Text
		if msg.DeletedAt != nil {
			previewText = "Pesan telah dihapus"
		} else if previewText == "" && msg.Attachment != nil && msg.Attachment.Kind == "file" {
			previewText = "[File] " + msg.Attachment.Name
		}
		item, ok := byBuyer[buyer]
		if !ok {
			item = &ChatInboxItem{BuyerID: buyer, LastMsg: previewText, LastIsImage: msg.Image != "",
				LastFromMe: msg.SenderID == shop.OwnerID, UpdatedAt: msg.CreatedAt}
			byBuyer[buyer] = item
			order = append(order, buyer)
		}
		if msg.SenderID == buyer && msg.ReadAt == nil {
			item.Unread++
		}
	}
	inbox := make([]ChatInboxItem, 0, len(order))
	for _, buyerID := range order {
		item := byBuyer[buyerID]
		var buyer model.User
		if err := usersCol().FindOne(ctx, bson.M{"_id": buyerID}).Decode(&buyer); err == nil {
			item.BuyerName, item.BuyerAvatar = buyer.Name, buyer.Avatar
		}
		if item.BuyerName == "" {
			item.BuyerName = "Pembeli"
		}
		inbox = append(inbox, *item)
	}
	sort.SliceStable(inbox, func(i, j int) bool { return inbox[i].UpdatedAt > inbox[j].UpdatedAt })
	return helper.SuccessResponse(c, fiber.StatusOK, "ok", inbox)
}

// GetChatUnread: jumlah pesan belum dibaca untuk badge tombol chat.
func GetChatUnread(c *fiber.Ctx) error {
	me := currentUser(c)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	col := config.DB.Collection("messages")
	asBuyer := bson.M{"receiver_id": me.ID, "read_at": bson.M{"$exists": false}}
	total := int64(0)
	if me.ShopID != primitive.NilObjectID {
		if shop, err := loadShop(ctx, me.ShopID); err == nil && isShopOwner(shop, me.ID) {
			asBuyer["shop_id"] = bson.M{"$ne": shop.ID}
			n, _ := col.CountDocuments(ctx, bson.M{"shop_id": shop.ID, "sender_id": bson.M{"$ne": shop.OwnerID},
				"read_at": bson.M{"$exists": false}})
			total += n
		}
	}
	n, _ := col.CountDocuments(ctx, asBuyer)
	total += n
	return helper.SuccessResponse(c, fiber.StatusOK, "ok", fiber.Map{"unread": total})
}

// EnsureChatIndexes membuat indeks agar pencarian riwayat per ruang dan unread tetap cepat.
func EnsureChatIndexes() {
	if config.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = config.DB.Collection("messages").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "room", Value: 1}, {Key: "created_at", Value: -1}}},
		{Keys: bson.D{{Key: "shop_id", Value: 1}, {Key: "created_at", Value: -1}}},
		{Keys: bson.D{{Key: "receiver_id", Value: 1}, {Key: "read_at", Value: 1}}},
	})
}
