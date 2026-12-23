package controller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"vendora/chathub"
	"vendora/config"
	"vendora/helper"
	"vendora/model"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// RoomContext merangkum hasil otorisasi ruang chat (Grup Pemilik Ruko atau Percakapan/Sengketa).
type RoomContext struct {
	Room           string
	Kind           string // "owners" atau "conv"
	ShopID         primitive.ObjectID
	BuyerID        primitive.ObjectID
	Shop           *model.Shop
	DisputeLocked  bool
	HasOpenDispute bool
	OpenDisputeID  *primitive.ObjectID
}

// ChatEditWindow membaca batas waktu edit/hapus dari env CHAT_EDIT_WINDOW_MINUTES
// (bawaan 15 menit). Nilai tidak valid otomatis kembali ke bawaan.
func ChatEditWindow() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("CHAT_EDIT_WINDOW_MINUTES")); raw != "" {
		if mins, err := strconv.Atoi(raw); err == nil && mins > 0 && mins <= 1440 {
			return time.Duration(mins) * time.Minute
		}
	}
	return chathub.DefaultEditWindow
}

func convRoomFilter(room string, shopOID, buyerOID primitive.ObjectID) bson.M {
	return bson.M{
		"$or": []bson.M{
			{"room": room},
			conversationFilter(shopOID, buyerOID),
		},
	}
}

func roomQueryFilter(rc *RoomContext) bson.M {
	if rc.Kind == "owners" || rc.Kind == "community" {
		return bson.M{"room": rc.Room}
	}
	return convRoomFilter(rc.Room, rc.ShopID, rc.BuyerID)
}

// CheckConversationDispute memeriksa koleksi `disputes` untuk pasangan (shop_id, buyer_id).
// Begitu sengketa pernah dibuka (status "open" atau sudah selesai "resolved_*"),
// hasAny=true sehingga seluruh edit/hapus di percakapan itu terkunci permanen sebagai bukti audit.
// Admin hanya diizinkan bergabung ke ruang sengketa 3 pihak saat openDisputeID != nil.
func CheckConversationDispute(ctx context.Context, shopOID, buyerOID primitive.ObjectID) (hasAny bool, openDisputeID *primitive.ObjectID, err error) {
	if config.DB == nil || shopOID.IsZero() || buyerOID.IsZero() {
		return false, nil, nil
	}
	filter := bson.M{"buyer_id": buyerOID, "shop_ids": shopOID}
	opts := options.Find().
		SetProjection(bson.M{"_id": 1, "status": 1}).
		SetSort(bson.M{"created_at": -1}).
		SetLimit(10)
	cur, err := config.DB.Collection("disputes").Find(ctx, filter, opts)
	if err != nil {
		return false, nil, err
	}
	defer cur.Close(ctx)

	var list []struct {
		ID     primitive.ObjectID `bson:"_id"`
		Status string             `bson:"status"`
	}
	if err := cur.All(ctx, &list); err != nil {
		return false, nil, err
	}
	for _, d := range list {
		hasAny = true
		if d.Status == "open" && openDisputeID == nil {
			id := d.ID
			openDisputeID = &id
		}
	}
	return hasAny, openDisputeID, nil
}

// AuthorizeRoom memvalidasi izin pengguna masuk ke suatu ruang chat.
func AuthorizeRoom(ctx context.Context, user *model.User, room string) (*RoomContext, error) {
	if user == nil || user.Banned {
		return nil, fiber.ErrUnauthorized
	}
	kind, shopHex, buyerHex, ok := chathub.ParseRoom(room)
	if !ok {
		return nil, chathub.ErrInvalidFrame
	}
	if kind == "owners" {
		if !chathub.CanJoinOwnersGroup(user.Role) {
			return nil, fiber.ErrForbidden
		}
		return &RoomContext{Room: chathub.OwnersGroupRoom, Kind: "owners"}, nil
	}
	if kind == "community" {
		if !chathub.CanJoinCommunityGroup(user.Role) {
			return nil, fiber.ErrForbidden
		}
		return &RoomContext{Room: chathub.CommunityGroupRoom, Kind: "community"}, nil
	}

	shopOID, err1 := primitive.ObjectIDFromHex(shopHex)
	buyerOID, err2 := primitive.ObjectIDFromHex(buyerHex)
	if err1 != nil || err2 != nil {
		return nil, chathub.ErrInvalidFrame
	}
	shop, err := loadShop(ctx, shopOID)
	if err != nil {
		return nil, fiber.ErrNotFound
	}
	hasAny, openID, derr := CheckConversationDispute(ctx, shopOID, buyerOID)
	if derr != nil {
		return nil, derr
	}
	hasOpen := openID != nil
	if !chathub.CanAccessConversation(user.Role, user.ID.Hex(), shop.OwnerID.Hex(), buyerOID.Hex(), hasOpen) {
		return nil, fiber.ErrForbidden
	}
	return &RoomContext{
		Room:           chathub.ConvRoom(shopOID.Hex(), buyerOID.Hex()),
		Kind:           "conv",
		ShopID:         shopOID,
		BuyerID:        buyerOID,
		Shop:           shop,
		DisputeLocked:  hasAny,
		HasOpenDispute: hasOpen,
		OpenDisputeID:  openID,
	}, nil
}

func resolveReplyTarget(ctx context.Context, room string, shopOID, buyerOID primitive.ObjectID, replyToHex string) (*primitive.ObjectID, *model.ReplyPreview, error) {
	targetOID, err := primitive.ObjectIDFromHex(strings.TrimSpace(replyToHex))
	if err != nil {
		return nil, nil, nil
	}
	var target model.Message
	if err := config.DB.Collection("messages").FindOne(ctx, bson.M{"_id": targetOID}).Decode(&target); err != nil {
		return nil, nil, nil
	}
	// Pastikan pesan yang dibalas memang berasal dari ruang yang sama agar tidak bisa
	// mengintip cuplikan pesan dari ruang percakapan lain.
	sameRoom := target.Room == room
	if !sameRoom && !shopOID.IsZero() && !buyerOID.IsZero() {
		sameRoom = target.ShopID == shopOID && (target.SenderID == buyerOID || target.ReceiverID == buyerOID)
	}
	if !sameRoom {
		return nil, nil, fiber.ErrForbidden
	}
	snippet := target.Text
	deleted := target.DeletedAt != nil
	if deleted {
		snippet = "Pesan telah dihapus"
	} else if snippet == "" && target.Attachment != nil {
		if target.Attachment.Kind == "image" {
			snippet = "[Foto]"
		} else {
			snippet = "[File] " + target.Attachment.Name
		}
	} else if snippet == "" && target.Image != "" {
		snippet = "[Foto]"
	}
	runes := []rune(snippet)
	if len(runes) > 120 {
		snippet = string(runes[:120]) + "…"
	}
	senderName := target.SenderName
	if senderName == "" && !target.SenderID.IsZero() {
		var u model.User
		if err := usersCol().FindOne(ctx, bson.M{"_id": target.SenderID}).Decode(&u); err == nil {
			senderName = u.Name
		}
	}
	return &targetOID, &model.ReplyPreview{
		ID:         target.ID,
		SenderID:   target.SenderID,
		SenderName: senderName,
		Text:       snippet,
		Deleted:    deleted,
	}, nil
}

// CreateRoomMessage menyimpan pesan teks baru ke koleksi `messages` (dipakai bersama WS & REST).
func CreateRoomMessage(ctx context.Context, user *model.User, room, rawText, replyToHex string) (msg *model.Message, greetingMsg *model.Message, rc *RoomContext, err error) {
	return CreateRoomMessageWithMedia(ctx, user, room, rawText, replyToHex, "", "", nil)
}

// CreateRoomMessageWithMedia menyimpan pesan baru (teks, lampiran foto/dokumen aman, dan kartu konteks)
// untuk seluruh jenis ruang: DM, Ruang Sengketa 3 Pihak (termasuk Admin), Grup Pemilik Ruko, dan Forum Komunitas.
func CreateRoomMessageWithMedia(ctx context.Context, user *model.User, room, rawText, replyToHex, fileDataURL, fileName string, card *model.ChatContextCard) (msg *model.Message, greetingMsg *model.Message, rc *RoomContext, err error) {
	rawAttachment := strings.TrimSpace(fileDataURL)
	cleaned := strings.TrimSpace(rawText)
	if rawAttachment == "" {
		cleaned, err = chathub.ValidateMessageText(rawText)
		if err != nil {
			return nil, nil, nil, err
		}
	} else if cleaned != "" {
		cleaned, err = chathub.ValidateMessageText(cleaned)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	rc, err = AuthorizeRoom(ctx, user, room)
	if err != nil {
		return nil, nil, nil, err
	}

	now := time.Now()
	m := model.Message{
		ID:         primitive.NewObjectID(),
		Room:       rc.Room,
		SenderID:   user.ID,
		SenderName: user.Name,
		SenderRole: user.Role,
		Text:       cleaned,
		Context:    sanitizeContextCard(card),
		CreatedAt:  primitive.NewDateTimeFromTime(now),
	}

	isFirstBuyerDM := false
	if rc.Kind == "conv" {
		m.ShopID = rc.ShopID
		switch {
		case user.ID == rc.BuyerID:
			m.ReceiverID = rc.Shop.OwnerID
			m.SenderRole = "buyer"
			n, _ := config.DB.Collection("messages").CountDocuments(ctx, convRoomFilter(rc.Room, rc.ShopID, rc.BuyerID))
			isFirstBuyerDM = n == 0
		case isShopOwner(rc.Shop, user.ID):
			m.ReceiverID = rc.BuyerID
			m.SenderRole = "seller"
		default:
			// Admin bergabung pada ruang sengketa 3 pihak: receiver diarahkan ke buyer
			// agar filter percakapan lama tetap menemukan pesan admin secara utuh.
			m.ReceiverID = rc.BuyerID
			m.SenderRole = "admin"
		}
		if rc.OpenDisputeID != nil {
			m.DisputeID = rc.OpenDisputeID
		}
	}

	if rawAttachment != "" {
		mime, safeName, kind, data, msgErr := decodeChatAttachment(rawAttachment, fileName)
		if msgErr != "" {
			return nil, nil, rc, fmt.Errorf("%w: %s", chathub.ErrInvalidFrame, msgErr)
		}
		media := model.ChatMedia{
			ID:        primitive.NewObjectID(),
			ShopID:    rc.ShopID,
			SenderID:  user.ID,
			FileName:  safeName,
			Mime:      mime,
			Data:      data,
			CreatedAt: primitive.NewDateTimeFromTime(now),
		}
		if _, merr := config.DB.Collection("chat_media").InsertOne(ctx, media); merr != nil {
			return nil, nil, rc, merr
		}
		if kind == "image" {
			m.Image = media.ID.Hex()
		}
		m.Attachment = &model.ChatAttachment{
			ID:   media.ID.Hex(),
			Name: safeName,
			Mime: mime,
			Size: int64(len(data)),
			Kind: kind,
		}
	}

	if strings.TrimSpace(replyToHex) != "" {
		refID, preview, rerr := resolveReplyTarget(ctx, rc.Room, rc.ShopID, rc.BuyerID, replyToHex)
		if rerr != nil {
			return nil, nil, rc, rerr
		}
		m.ReplyTo = refID
		m.ReplyPreview = preview
	}

	if _, err := config.DB.Collection("messages").InsertOne(ctx, m); err != nil {
		return nil, nil, rc, err
	}

	if isFirstBuyerDM {
		g := model.Message{
			ID:         primitive.NewObjectID(),
			Room:       rc.Room,
			SenderID:   rc.Shop.OwnerID,
			SenderName: rc.Shop.Name,
			SenderRole: "seller",
			ReceiverID: rc.BuyerID,
			ShopID:     rc.ShopID,
			Text:       greetingText,
			Kind:       "greeting",
			Auto:       true,
			CreatedAt:  primitive.NewDateTimeFromTime(now.Add(time.Second)),
		}
		if _, gerr := config.DB.Collection("messages").InsertOne(ctx, g); gerr == nil {
			greetingMsg = &g
		}
	}
	return &m, greetingMsg, rc, nil
}

// resolveMessageRoom menentukan kunci ruang dan status kunci sengketa dari dokumen Message.
func resolveMessageRoom(ctx context.Context, m *model.Message) (room string, disputeLocked bool, err error) {
	if m.Room == chathub.OwnersGroupRoom || m.Room == chathub.CommunityGroupRoom {
		return m.Room, false, nil
	}
	if m.ShopID.IsZero() {
		return chathub.OwnersGroupRoom, false, nil
	}
	room = m.Room
	var buyerOID primitive.ObjectID
	if kind, _, buyerHex, ok := chathub.ParseRoom(room); ok && kind == "conv" {
		if oid, perr := primitive.ObjectIDFromHex(buyerHex); perr == nil {
			buyerOID = oid
		}
	}
	if buyerOID.IsZero() {
		shop, serr := loadShop(ctx, m.ShopID)
		if serr == nil {
			if m.SenderID == shop.OwnerID || m.SenderRole == "admin" || m.SenderRole == "system" {
				buyerOID = m.ReceiverID
			} else {
				buyerOID = m.SenderID
			}
		}
	}
	if room == "" && !buyerOID.IsZero() {
		room = chathub.ConvRoom(m.ShopID.Hex(), buyerOID.Hex())
	}
	if !buyerOID.IsZero() {
		hasAny, _, derr := CheckConversationDispute(ctx, m.ShopID, buyerOID)
		if derr != nil {
			return room, false, derr
		}
		disputeLocked = hasAny
	}
	return room, disputeLocked, nil
}

// EditRoomMessage memperbarui teks pesan milik pengirim sambil menyimpan versi lama
// ke `edit_history` untuk jejak audit. Ditolak bila percakapan terkunci karena sengketa.
func EditRoomMessage(ctx context.Context, user *model.User, msgIDHex, newRawText string, now time.Time, window time.Duration) (*model.Message, string, error) {
	if user == nil || user.Banned {
		return nil, "", fiber.ErrUnauthorized
	}
	cleaned, err := chathub.ValidateMessageText(newRawText)
	if err != nil {
		return nil, "", err
	}
	msgOID, err := primitive.ObjectIDFromHex(strings.TrimSpace(msgIDHex))
	if err != nil {
		return nil, "", chathub.ErrInvalidFrame
	}

	var existing model.Message
	if err := config.DB.Collection("messages").FindOne(ctx, bson.M{"_id": msgOID}).Decode(&existing); err != nil {
		return nil, "", fiber.ErrNotFound
	}
	room, disputeLocked, err := resolveMessageRoom(ctx, &existing)
	if err != nil {
		return nil, "", err
	}
	ruleInput := chathub.MessageRuleInput{
		SenderID:  existing.SenderID.Hex(),
		CreatedAt: existing.CreatedAt.Time(),
		Deleted:   existing.DeletedAt != nil,
		Auto:      existing.Auto,
		Kind:      existing.Kind,
	}
	if err := chathub.CanEditMessage(ruleInput, user.ID.Hex(), now, disputeLocked, window); err != nil {
		return nil, room, err
	}

	editedAt := primitive.NewDateTimeFromTime(now)
	rev := model.MessageRevision{Text: existing.Text, EditedAt: editedAt}
	update := bson.M{
		"$set": bson.M{
			"text":      cleaned,
			"edited_at": editedAt,
			"room":      room,
		},
		"$push": bson.M{
			"edit_history": rev,
		},
	}
	if _, err := config.DB.Collection("messages").UpdateOne(ctx, bson.M{"_id": msgOID}, update); err != nil {
		return nil, room, err
	}
	existing.Text = cleaned
	existing.EditedAt = &editedAt
	existing.Room = room
	return &existing, room, nil
}

// SoftDeleteRoomMessage menghapus lunak pesan (teks tampil kosong / "Pesan telah dihapus",
// sedangkan isi asli tetap disimpan pada `original_text` di MongoDB untuk audit).
func SoftDeleteRoomMessage(ctx context.Context, user *model.User, msgIDHex string, now time.Time, window time.Duration) (*model.Message, string, error) {
	if user == nil || user.Banned {
		return nil, "", fiber.ErrUnauthorized
	}
	msgOID, err := primitive.ObjectIDFromHex(strings.TrimSpace(msgIDHex))
	if err != nil {
		return nil, "", chathub.ErrInvalidFrame
	}

	var existing model.Message
	if err := config.DB.Collection("messages").FindOne(ctx, bson.M{"_id": msgOID}).Decode(&existing); err != nil {
		return nil, "", fiber.ErrNotFound
	}
	room, disputeLocked, err := resolveMessageRoom(ctx, &existing)
	if err != nil {
		return nil, "", err
	}
	ruleInput := chathub.MessageRuleInput{
		SenderID:  existing.SenderID.Hex(),
		CreatedAt: existing.CreatedAt.Time(),
		Deleted:   existing.DeletedAt != nil,
		Auto:      existing.Auto,
		Kind:      existing.Kind,
	}
	if err := chathub.CanDeleteMessage(ruleInput, user.ID.Hex(), now, disputeLocked, window); err != nil {
		return nil, room, err
	}

	deletedAt := primitive.NewDateTimeFromTime(now)
	original := existing.OriginalText
	if original == "" {
		original = existing.Text
	}
	update := bson.M{
		"$set": bson.M{
			"text":          "",
			"deleted_at":    deletedAt,
			"original_text": original,
			"room":          room,
		},
	}
	if _, err := config.DB.Collection("messages").UpdateOne(ctx, bson.M{"_id": msgOID}, update); err != nil {
		return nil, room, err
	}
	existing.Text = ""
	existing.DeletedAt = &deletedAt
	existing.Room = room
	return &existing, room, nil
}

// MarkRoomRead menandai pesan masuk yang belum dibaca dalam percakapan 2/3 pihak.
func MarkRoomRead(ctx context.Context, user *model.User, room string) (int64, *RoomContext, error) {
	rc, err := AuthorizeRoom(ctx, user, room)
	if err != nil {
		return 0, nil, err
	}
	if rc.Kind == "owners" || rc.Kind == "community" {
		return 0, rc, nil
	}
	filter := bson.M{"shop_id": rc.ShopID, "read_at": bson.M{"$exists": false}}
	switch {
	case user.ID == rc.BuyerID:
		filter["receiver_id"] = rc.BuyerID
	case isShopOwner(rc.Shop, user.ID):
		filter["sender_id"] = rc.BuyerID
	default:
		// Admin membaca ruang sengketa tidak mengubah status centang biru pembeli/penjual.
		return 0, rc, nil
	}
	res, err := config.DB.Collection("messages").UpdateMany(ctx, filter,
		bson.M{"$set": bson.M{"read_at": primitive.NewDateTimeFromTime(time.Now())}})
	if err != nil {
		return 0, rc, err
	}
	return res.ModifiedCount, rc, nil
}

// ListRoomHistory memuat riwayat pesan dalam suatu ruang beserta status kunci sengketa.
func ListRoomHistory(ctx context.Context, user *model.User, room string, limit int64) ([]model.Message, *RoomContext, error) {
	rc, err := AuthorizeRoom(ctx, user, room)
	if err != nil {
		return nil, nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	opts := options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}, {Key: "_id", Value: -1}}).SetLimit(limit)
	cursor, err := config.DB.Collection("messages").Find(ctx, roomQueryFilter(rc), opts)
	if err != nil {
		return nil, rc, err
	}
	defer cursor.Close(ctx)

	messages := []model.Message{}
	if err := cursor.All(ctx, &messages); err != nil {
		return nil, rc, err
	}
	// Balik ke urutan kronologis (terlama -> terbaru)
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
	return messages, rc, nil
}

// PushDisputeLockedSystemMessage menyisipkan pesan sistem saat sengketa dibuka agar
// pembeli, penjual, dan admin melihat dengan jelas bahwa riwayat chat terkunci sebagai bukti.
func PushDisputeLockedSystemMessage(ctx context.Context, shopOID, buyerOID, disputeID primitive.ObjectID, shortID string) {
	if config.DB == nil || shopOID.IsZero() || buyerOID.IsZero() {
		return
	}
	room := chathub.ConvRoom(shopOID.Hex(), buyerOID.Hex())
	did := disputeID
	sysMsg := model.Message{
		ID:         primitive.NewObjectID(),
		Room:       room,
		SenderID:   primitive.NilObjectID,
		SenderName: "Sistem Vendora",
		SenderRole: "system",
		ReceiverID: buyerOID,
		ShopID:     shopOID,
		Text:       fmt.Sprintf("Sengketa pesanan #%s dibuka. Admin dapat bergabung untuk mediasi 3 pihak, dan riwayat pesan pada percakapan ini terkunci (tidak dapat diedit atau dihapus) sebagai bukti.", shortID),
		Kind:       "system",
		Auto:       true,
		DisputeID:  &did,
		CreatedAt:  primitive.NewDateTimeFromTime(time.Now()),
	}
	_, _ = config.DB.Collection("messages").InsertOne(ctx, sysMsg)
}

// ─── Handler REST Fallback untuk Ruang Grup, Reply, Edit & Soft-Delete ───────

func mapChatError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, fiber.ErrUnauthorized):
		return helper.ErrorResponse(c, fiber.StatusUnauthorized, "Sesi tidak valid atau sudah berakhir")
	case errors.Is(err, fiber.ErrForbidden):
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Kamu tidak memiliki akses ke ruang chat ini")
	case errors.Is(err, fiber.ErrNotFound):
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Data chat tidak ditemukan")
	case errors.Is(err, chathub.ErrChatLockedDispute),
		errors.Is(err, chathub.ErrNotMessageOwner),
		errors.Is(err, chathub.ErrAutoMessageImmutable),
		errors.Is(err, chathub.ErrEditWindowExpired):
		return helper.ErrorResponse(c, fiber.StatusForbidden, err.Error())
	case errors.Is(err, chathub.ErrMessageDeleted):
		return helper.ErrorResponse(c, fiber.StatusConflict, err.Error())
	case errors.Is(err, chathub.ErrEmptyMessage),
		errors.Is(err, chathub.ErrMessageTooLong),
		errors.Is(err, chathub.ErrProfanityDetected),
		errors.Is(err, chathub.ErrInvalidFrame):
		return helper.ErrorResponse(c, fiber.StatusBadRequest, err.Error())
	default:
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memproses permintaan chat")
	}
}

// GetRoomHistory menangani GET /api/chat/room/history?room=...
func GetRoomHistory(c *fiber.Ctx) error {
	room := strings.TrimSpace(c.Query("room"))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	messages, rc, err := ListRoomHistory(ctx, currentUser(c), room, 200)
	if err != nil {
		return mapChatError(c, err)
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "ok", fiber.Map{
		"room":             rc.Room,
		"kind":             rc.Kind,
		"locked":           rc.DisputeLocked,
		"has_open_dispute": rc.HasOpenDispute,
		"messages":         messages,
	})
}

// SendRoomMessageREST menangani POST /api/chat/room/send (fallback REST & unggah file/dokumen lintas ruang).
func SendRoomMessageREST(c *fiber.Ctx) error {
	var req struct {
		Room     string                 `json:"room"`
		Text     string                 `json:"text"`
		ReplyTo  string                 `json:"reply_to,omitempty"`
		Image    string                 `json:"image,omitempty"`
		File     string                 `json:"file,omitempty"`
		FileName string                 `json:"file_name,omitempty"`
		Context  *model.ChatContextCard `json:"context,omitempty"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Permintaan tidak valid")
	}
	rawAttachment := strings.TrimSpace(req.File)
	if rawAttachment == "" {
		rawAttachment = strings.TrimSpace(req.Image)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	msg, _, _, err := CreateRoomMessageWithMedia(ctx, currentUser(c), req.Room, req.Text, req.ReplyTo, rawAttachment, req.FileName, req.Context)
	if err != nil {
		return mapChatError(c, err)
	}
	return helper.SuccessResponse(c, fiber.StatusCreated, "Pesan terkirim", msg)
}

// EditChatMessageREST menangani PATCH /api/chat/messages/:id.
func EditChatMessageREST(c *fiber.Ctx) error {
	var req struct {
		Text string `json:"text"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Permintaan tidak valid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	updated, _, err := EditRoomMessage(ctx, currentUser(c), c.Params("id"), req.Text, time.Now(), ChatEditWindow())
	if err != nil {
		return mapChatError(c, err)
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Pesan diperbarui", updated)
}

// DeleteChatMessageREST menangani DELETE /api/chat/messages/:id (soft-delete).
func DeleteChatMessageREST(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	deleted, _, err := SoftDeleteRoomMessage(ctx, currentUser(c), c.Params("id"), time.Now(), ChatEditWindow())
	if err != nil {
		return mapChatError(c, err)
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Pesan dihapus", deleted)
}
