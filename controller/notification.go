package controller

import (
	"context"
	"fmt"
	"strings"
	"time"

	"vendora/config"
	"vendora/helper"
	"vendora/model"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// PushUserNotification membuat notifikasi ke satu pengguna spesifik (mis. status pesanan / saldo cair).
func PushUserNotification(userID primitive.ObjectID, notifType, title, message, link string) {
	if config.DB == nil || userID.IsZero() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	notif := model.Notification{
		ID:        primitive.NewObjectID(),
		UserID:    userID,
		Type:      notifType,
		Title:     title,
		Message:   message,
		Link:      link,
		CreatedAt: primitive.NewDateTimeFromTime(time.Now()),
	}
	_, _ = config.DB.Collection("notifications").InsertOne(ctx, notif)
}

// PushBroadcastNotification mengirim notifikasi pengumuman/promo ke seluruh role tertentu ("buyer", "seller", atau "all").
func PushBroadcastNotification(targetRole, notifType, title, message, link, image string) {
	if config.DB == nil {
		return
	}
	if targetRole == "" {
		targetRole = "all"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	notif := model.Notification{
		ID:         primitive.NewObjectID(),
		TargetRole: targetRole,
		Type:       notifType,
		Title:      title,
		Message:    message,
		Link:       link,
		Image:      image,
		CreatedAt:  primitive.NewDateTimeFromTime(time.Now()),
	}
	_, _ = config.DB.Collection("notifications").InsertOne(ctx, notif)
}

// ListNotifications menangani GET /api/notifications?user_id=...&role=...
func ListNotifications(c *fiber.Ctx) error {
	if config.DB == nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Database connection not initialized")
	}

	authUser, aerr := requireAuth(c)
	if authUser == nil {
		return aerr
	}

	userIDStr := strings.TrimSpace(c.Query("user_id"))
	if userIDStr != "" && authUser.Role != "admin" && userIDStr != authUser.ID.Hex() {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Tidak diizinkan membaca notifikasi pengguna lain")
	}

	userOID := authUser.ID
	role := strings.ToLower(strings.TrimSpace(authUser.Role))
	if role == "" {
		role = "buyer"
	}

	orFilters := []bson.M{
		{"target_role": "all"},
		{"target_role": role},
	}
	if !userOID.IsZero() {
		orFilters = append(orFilters, bson.M{"user_id": userOID})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	opts := options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}).SetLimit(40)
	cursor, err := config.DB.Collection("notifications").Find(ctx, bson.M{"$or": orFilters}, opts)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Failed to retrieve notifications")
	}
	defer cursor.Close(ctx)

	var list []model.Notification = []model.Notification{}
	if err := cursor.All(ctx, &list); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Failed to decode notifications")
	}

	// Pengingat masa sewa ruko (dihitung saat dibaca, tidak disimpan)
	list = append(leaseReminders(ctx, authUser), list...)

	unreadCount := 0
	for i := range list {
		read := false
		if !userOID.IsZero() {
			for _, r := range list[i].ReadBy {
				if r == userOID {
					read = true
					break
				}
			}
		}
		list[i].IsRead = read
		if !read {
			unreadCount++
		}
	}

	return helper.SuccessResponse(c, fiber.StatusOK, "Notifications retrieved", fiber.Map{
		"notifications": list,
		"unread_count":  unreadCount,
	})
}

// CreateNotification menangani POST /api/notifications (Seller/Admin kirim pengumuman atau promo)
func CreateNotification(c *fiber.Ctx) error {
	authUser, aerr := requireAuth(c)
	if authUser == nil {
		return aerr
	}
	if authUser.Role != "admin" && authUser.Role != "seller" {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Hanya penjual atau admin yang bisa mengirim notifikasi")
	}
	if config.DB == nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Database connection not initialized")
	}

	var req struct {
		UserID     string `json:"user_id"`
		TargetRole string `json:"target_role"` // "all", "buyer", "seller"
		Type       string `json:"type"`        // "promo", "system", "order"
		Title      string `json:"title"`
		Message    string `json:"message"`
		Link       string `json:"link"`
		Image      string `json:"image"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Invalid request payload")
	}

	req.Title = strings.TrimSpace(req.Title)
	req.Message = strings.TrimSpace(req.Message)
	if req.Title == "" || req.Message == "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Judul dan isi notifikasi wajib diisi")
	}
	if req.Type == "" {
		req.Type = "promo"
	}
	if authUser.Role != "admin" {
		req.Type = "promo" // penjual hanya boleh mengirim promo
	}
	req.Link = safeNotifLink(req.Link)
	req.Image = strings.TrimSpace(req.Image)
	if req.Image != "" && !strings.HasPrefix(req.Image, "https://") {
		req.Image = ""
	}
	if len([]rune(req.Title)) > 120 || len([]rune(req.Message)) > 500 {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Judul maksimal 120 karakter dan isi maksimal 500 karakter")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	// Penjual hanya boleh mengirim promo ke pengikut (followers) rukonya sendiri dengan kuota harian.
	if authUser.Role != "admin" {
		const sellerPromoDailyQuota = 2

		var shop model.Shop
		if err := config.DB.Collection("shops").FindOne(ctx, bson.M{"owner_id": authUser.ID}).Decode(&shop); err != nil {
			return helper.ErrorResponse(c, fiber.StatusForbidden, "Kamu harus memiliki ruko terlebih dahulu untuk mengirim promo")
		}
		if effectiveStatus(&shop) != "active" {
			return helper.ErrorResponse(c, fiber.StatusForbidden, "Ruko harus dalam status aktif untuk mengirim notifikasi promo")
		}

		since := primitive.NewDateTimeFromTime(time.Now().Add(-24 * time.Hour))
		batches, err := config.DB.Collection("notifications").Distinct(ctx, "broadcast_id", bson.M{
			"shop_id":      shop.ID,
			"type":         "promo",
			"broadcast_id": bson.M{"$exists": true, "$ne": ""},
			"created_at":   bson.M{"$gte": since},
		})
		if err != nil {
			return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memeriksa kuota promo harian")
		}
		if len(batches) >= sellerPromoDailyQuota {
			return helper.ErrorResponse(c, fiber.StatusTooManyRequests, fmt.Sprintf("Kuota promo harian habis (maksimal %d kali per 24 jam per ruko).", sellerPromoDailyQuota))
		}

		cur, err := config.DB.Collection("follows").Find(ctx, bson.M{"shop_id": shop.ID})
		if err != nil {
			return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat daftar pengikut ruko")
		}
		var follows []model.Follow
		if err := cur.All(ctx, &follows); err != nil {
			cur.Close(ctx)
			return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal membaca daftar pengikut ruko")
		}
		cur.Close(ctx)

		if len(follows) == 0 {
			return helper.ErrorResponse(c, fiber.StatusBadRequest, "Ruko kamu belum memiliki pengikut. Notifikasi promo hanya dikirim ke pembeli yang mengikuti tokomu.")
		}

		batchID := primitive.NewObjectID().Hex()
		nowDT := primitive.NewDateTimeFromTime(time.Now())
		link := strings.TrimSpace(req.Link)
		if link == "" {
			link = "index.html?shop=" + shop.Name
		}
		docs := make([]interface{}, 0, len(follows))
		for _, f := range follows {
			if f.UserID.IsZero() || f.UserID == authUser.ID {
				continue
			}
			docs = append(docs, model.Notification{
				ID:          primitive.NewObjectID(),
				UserID:      f.UserID,
				ShopID:      shop.ID,
				BroadcastID: batchID,
				Type:        "promo",
				Title:       req.Title,
				Message:     req.Message,
				Link:        link,
				Image:       strings.TrimSpace(req.Image),
				CreatedAt:   nowDT,
			})
		}
		if len(docs) == 0 {
			return helper.ErrorResponse(c, fiber.StatusBadRequest, "Belum ada pengikut aktif yang dapat menerima promo.")
		}
		if _, err := config.DB.Collection("notifications").InsertMany(ctx, docs); err != nil {
			return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal mengirim notifikasi promo ke pengikut")
		}

		return helper.SuccessResponse(c, fiber.StatusCreated, fmt.Sprintf("Promo berhasil dikirim ke %d pengikut ruko", len(docs)), fiber.Map{
			"shop_id":      shop.ID,
			"broadcast_id": batchID,
			"sent_to":      len(docs),
			"quota_used":   len(batches) + 1,
			"quota_limit":  sellerPromoDailyQuota,
		})
	}

	notif := model.Notification{
		ID:        primitive.NewObjectID(),
		Type:      req.Type,
		Title:     req.Title,
		Message:   req.Message,
		Link:      strings.TrimSpace(req.Link),
		Image:     strings.TrimSpace(req.Image),
		CreatedAt: primitive.NewDateTimeFromTime(time.Now()),
	}

	if req.UserID != "" {
		if oid, err := primitive.ObjectIDFromHex(req.UserID); err == nil {
			notif.UserID = oid
		}
	}
	if notif.UserID.IsZero() {
		if req.TargetRole == "" {
			notif.TargetRole = "buyer"
		} else {
			notif.TargetRole = req.TargetRole
		}
	}

	if _, err := config.DB.Collection("notifications").InsertOne(ctx, notif); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan notifikasi")
	}

	return helper.SuccessResponse(c, fiber.StatusCreated, "Notifikasi berhasil dikirim", notif)
}

// MarkNotificationRead menangani PUT /api/notifications/:id/read
func MarkNotificationRead(c *fiber.Ctx) error {
	if config.DB == nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Database connection not initialized")
	}

	authUser, aerr := requireAuth(c)
	if authUser == nil {
		return aerr
	}

	id := c.Params("id")
	notifOID, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Invalid notification ID")
	}

	var req struct {
		UserID string `json:"user_id"`
	}
	_ = c.BodyParser(&req)
	if req.UserID == "" {
		req.UserID = c.Query("user_id")
	}
	if strings.TrimSpace(req.UserID) != "" && authUser.Role != "admin" && strings.TrimSpace(req.UserID) != authUser.ID.Hex() {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Tidak diizinkan menandai notifikasi pengguna lain")
	}
	userOID := authUser.ID
	role := strings.ToLower(strings.TrimSpace(authUser.Role))
	if role == "" {
		role = "buyer"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, _ = config.DB.Collection("notifications").UpdateOne(
		ctx,
		bson.M{
			"_id": notifOID,
			"$or": []bson.M{
				{"user_id": userOID},
				{"target_role": "all"},
				{"target_role": role},
			},
		},
		bson.M{"$addToSet": bson.M{"read_by": userOID}},
	)

	return helper.SuccessResponse(c, fiber.StatusOK, "Notification marked as read", nil)
}

// MarkAllNotificationsRead menangani PUT /api/notifications/read-all
func MarkAllNotificationsRead(c *fiber.Ctx) error {
	if config.DB == nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Database connection not initialized")
	}

	authUser, aerr := requireAuth(c)
	if authUser == nil {
		return aerr
	}

	var req struct {
		UserID string `json:"user_id"`
	}
	_ = c.BodyParser(&req)
	if req.UserID == "" {
		req.UserID = c.Query("user_id")
	}
	if strings.TrimSpace(req.UserID) != "" && authUser.Role != "admin" && strings.TrimSpace(req.UserID) != authUser.ID.Hex() {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Tidak diizinkan menandai notifikasi pengguna lain")
	}
	userOID := authUser.ID
	role := strings.ToLower(strings.TrimSpace(authUser.Role))
	if role == "" {
		role = "buyer"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, _ = config.DB.Collection("notifications").UpdateMany(
		ctx,
		bson.M{
			"$or": []bson.M{
				{"user_id": userOID},
				{"target_role": "all"},
				{"target_role": role},
			},
		},
		bson.M{"$addToSet": bson.M{"read_by": userOID}},
	)

	return helper.SuccessResponse(c, fiber.StatusOK, "All notifications marked as read", nil)
}

// leaseReminders: status ruko milik pengguna yang perlu tindakan (menunggu verifikasi,
// sewa hampir habis, atau sudah habis).
func leaseReminders(ctx context.Context, u *model.User) []model.Notification {
	out := []model.Notification{}
	if u == nil || u.ShopID.IsZero() {
		return out
	}
	s, err := loadShop(ctx, u.ShopID)
	if err != nil || !isShopOwner(s, u.ID) {
		return out
	}
	exp := s.RentalExpires.Time()
	switch effectiveStatus(s) {
	case "pending":
		out = append(out, model.Notification{Type: "shop", Title: "Ruko " + s.Name + " menunggu verifikasi admin",
			Message: "Kamu bisa menambah produk setelah ruko disetujui.", Link: "seller.html", CreatedAt: s.CreatedAt})
	case "expired":
		out = append(out, model.Notification{Type: "shop", Title: "Masa sewa ruko habis",
			Message: "Produkmu disembunyikan dari katalog. Perpanjang sewa untuk berjualan lagi.", Link: "seller.html#ruko",
			CreatedAt: s.RentalExpires})
	case "active":
		if left := time.Until(exp); left < 3*24*time.Hour {
			days := int(left.Hours()/24) + 1
			out = append(out, model.Notification{Type: "shop", Title: fmt.Sprintf("Sewa ruko berakhir dalam %d hari", days),
				Message: "Perpanjang sekarang supaya produkmu tetap tampil di katalog.", Link: "seller.html#ruko",
				CreatedAt: primitive.NewDateTimeFromTime(exp.Add(-3 * 24 * time.Hour))})
		}
	}
	return out
}

// safeNotifLink: hanya halaman Vendora (path relatif) atau alamat https. Skema lain
// (javascript:, data:, dsb.) dibuang supaya tautan notifikasi tidak bisa menjalankan skrip.
func safeNotifLink(link string) string {
	link = strings.TrimSpace(link)
	if link == "" || strings.ContainsAny(link, " \"<>'\\") {
		return ""
	}
	lower := strings.ToLower(link)
	if strings.HasPrefix(lower, "https://") {
		return link
	}
	if strings.Contains(lower, ":") || strings.HasPrefix(lower, "//") {
		return ""
	}
	return link
}
