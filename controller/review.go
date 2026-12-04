package controller

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"vendora/config"
	"vendora/helper"
	"vendora/model"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// ─── Ulasan & rating produk (acuan: Tokopedia) ──────────────────────────────
// Pembeli menilai produk setelah pesanannya berstatus "success" (dana sudah diteruskan
// ke penjual). Satu ulasan per produk per transaksi. Penjual boleh membalas satu kali,
// admin boleh menyembunyikan ulasan yang melanggar. Rata-rata rating disimpan sebagai
// field turunan di Product dan Shop dan dihitung ulang setiap kali ulasan dibuat,
// disembunyikan, atau ditampilkan kembali.

const (
	reviewMaxComment = 500
	reviewMaxReply   = 500
	reviewMaxImages  = 3
	reviewListLimit  = 50
)

func reviewsCol() *mongo.Collection { return config.DB.Collection("reviews") }

// validateReviewInput memeriksa rating dan merapikan komentar serta foto.
// Mengembalikan pesan galat ("" bila valid).
func validateReviewInput(rating int, comment string, images []string) (string, []string, string) {
	if rating < 1 || rating > 5 {
		return "", nil, "Pilih rating 1 sampai 5 bintang"
	}
	comment = strings.TrimSpace(comment)
	if len([]rune(comment)) > reviewMaxComment {
		return "", nil, fmt.Sprintf("Ulasan maksimal %d karakter", reviewMaxComment)
	}
	return comment, cleanImageURLs(images, reviewMaxImages), ""
}

// cleanImageURLs hanya menerima alamat http(s) tanpa karakter berbahaya (pola sama
// dengan bukti komplain), sisanya dibuang diam-diam.
func cleanImageURLs(raw []string, max int) []string {
	out := []string{}
	for _, r := range raw {
		u := strings.TrimSpace(r)
		lower := strings.ToLower(u)
		if (strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://")) && !strings.ContainsAny(u, " \"<>'\\") {
			out = append(out, u)
			if len(out) >= max {
				break
			}
		}
	}
	return out
}

// RatingSummary adalah ringkasan rating: rata-rata (2 desimal), jumlah, dan sebaran bintang.
type RatingSummary struct {
	Avg          float64     `json:"avg"`
	Count        int         `json:"count"`
	Distribution map[int]int `json:"distribution"` // bintang → jumlah ulasan
}

// summarizeRatings menghitung ringkasan dari daftar rating. Nilai di luar 1–5 diabaikan.
func summarizeRatings(ratings []int) RatingSummary {
	s := RatingSummary{Distribution: map[int]int{1: 0, 2: 0, 3: 0, 4: 0, 5: 0}}
	sum := 0
	for _, r := range ratings {
		if r < 1 || r > 5 {
			continue
		}
		sum += r
		s.Count++
		s.Distribution[r]++
	}
	if s.Count > 0 {
		s.Avg = math.Round(float64(sum)/float64(s.Count)*100) / 100
	}
	return s
}

// maskReviewerName menyamarkan nama pengulas untuk publik, mis. "Budi Santoso" → "B***o".
func maskReviewerName(name string) string {
	r := []rune(strings.TrimSpace(name))
	switch {
	case len(r) == 0:
		return "Pembeli"
	case len(r) <= 2:
		return string(r[0]) + "***"
	default:
		return string(r[0]) + "***" + string(r[len(r)-1])
	}
}

// visibleRatings mengambil rating dari ulasan yang tidak disembunyikan.
func visibleRatings(ctx context.Context, filter bson.M) []int {
	filter["hidden"] = bson.M{"$ne": true}
	cur, err := reviewsCol().Find(ctx, filter, options.Find().SetProjection(bson.M{"rating": 1}))
	if err != nil {
		return nil
	}
	defer cur.Close(ctx)
	out := []int{}
	for cur.Next(ctx) {
		var row struct {
			Rating int `bson:"rating"`
		}
		if cur.Decode(&row) == nil {
			out = append(out, row.Rating)
		}
	}
	return out
}

// recomputeRatings memperbarui field turunan rating_avg & rating_count di produk dan ruko.
func recomputeRatings(ctx context.Context, productID, shopID primitive.ObjectID) {
	apply := func(col *mongo.Collection, id primitive.ObjectID, key string) {
		if id.IsZero() {
			return
		}
		s := summarizeRatings(visibleRatings(ctx, bson.M{key: id}))
		update := bson.M{"$set": bson.M{"rating_avg": s.Avg, "rating_count": s.Count}}
		if s.Count == 0 {
			update = bson.M{"$unset": bson.M{"rating_avg": "", "rating_count": ""}}
		}
		_, _ = col.UpdateOne(ctx, bson.M{"_id": id}, update)
	}
	apply(productsCol(), productID, "product_id")
	apply(shopsCol(), shopID, "shop_id")
}

// CreateReview menangani POST /api/reviews (pembeli mengulas produk dari pesanan yang selesai).
func CreateReview(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	var req struct {
		TransactionID string   `json:"transaction_id"`
		ProductID     string   `json:"product_id"`
		Rating        int      `json:"rating"`
		Comment       string   `json:"comment"`
		Images        []string `json:"images"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Invalid request payload")
	}
	txOID, err1 := primitive.ObjectIDFromHex(req.TransactionID)
	prodOID, err2 := primitive.ObjectIDFromHex(req.ProductID)
	if err1 != nil || err2 != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "ID pesanan atau produk tidak valid")
	}
	comment, images, msg := validateReviewInput(req.Rating, req.Comment, req.Images)
	if msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var tx model.Transaction
	if err := config.DB.Collection("transactions").FindOne(ctx, bson.M{"_id": txOID}).Decode(&tx); err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Pesanan tidak ditemukan")
	}
	if tx.BuyerID != user.ID {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Hanya pembeli pesanan ini yang bisa memberi ulasan")
	}
	if tx.Status != "success" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Ulasan bisa diberikan setelah pesanan selesai")
	}
	var item *model.TransactionItem
	for i := range tx.Items {
		if tx.Items[i].ProductID == prodOID {
			item = &tx.Items[i]
			break
		}
	}
	if item == nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Produk ini tidak ada di pesanan tersebut")
	}

	shopID := item.ShopID
	if shopID.IsZero() {
		shopID = tx.ShopID
	}
	if shopID.IsZero() {
		var p model.Product
		if err := productsCol().FindOne(ctx, bson.M{"_id": prodOID}).Decode(&p); err == nil {
			shopID = p.ShopID
		}
	}

	key := bson.M{"transaction_id": txOID, "product_id": prodOID, "buyer_id": user.ID}
	if n, _ := reviewsCol().CountDocuments(ctx, key); n > 0 {
		return helper.ErrorResponse(c, fiber.StatusConflict, "Kamu sudah mengulas produk ini untuk pesanan tersebut")
	}

	rv := model.Review{
		ID:            primitive.NewObjectID(),
		ProductID:     prodOID,
		ShopID:        shopID,
		TransactionID: txOID,
		BuyerID:       user.ID,
		BuyerName:     user.Name,
		Variant:       item.Variant,
		Rating:        req.Rating,
		Comment:       comment,
		Images:        images,
		CreatedAt:     primitive.NewDateTimeFromTime(time.Now()),
	}
	if _, err := reviewsCol().InsertOne(ctx, rv); err != nil {
		// indeks unik menahan klik ganda yang lolos pemeriksaan di atas
		if mongo.IsDuplicateKeyError(err) {
			return helper.ErrorResponse(c, fiber.StatusConflict, "Kamu sudah mengulas produk ini untuk pesanan tersebut")
		}
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan ulasan")
	}
	recomputeRatings(ctx, prodOID, shopID)

	if !shopID.IsZero() {
		if shop, err := loadShop(ctx, shopID); err == nil {
			PushUserNotification(shop.OwnerID, "review", "Ulasan Baru",
				fmt.Sprintf("%s memberi %d bintang untuk %s.", maskReviewerName(user.Name), rv.Rating, item.Name),
				"index.html?p="+prodOID.Hex())
		}
	}
	return helper.SuccessResponse(c, fiber.StatusCreated, "Terima kasih! Ulasanmu sudah tayang.", rv)
}

// publicReview: bentuk ulasan untuk ditampilkan. Nama pembeli selalu disamarkan;
// status moderasi hanya terlihat oleh admin.
func publicReview(r model.Review, viewer *model.User) fiber.Map {
	out := fiber.Map{
		"id":              r.ID,
		"product_id":      r.ProductID,
		"rating":          r.Rating,
		"comment":         r.Comment,
		"images":          r.Images,
		"variant":         r.Variant,
		"buyer_name":      maskReviewerName(r.BuyerName),
		"seller_reply":    r.SellerReply,
		"seller_reply_at": r.SellerReplyAt,
		"created_at":      r.CreatedAt,
		"mine":            viewer != nil && viewer.ID == r.BuyerID,
	}
	if isAdmin(viewer) {
		out["hidden"] = r.Hidden
		out["hidden_reason"] = r.HiddenReason
	}
	return out
}

// ListProductReviews menangani GET /api/products/:id/reviews (publik).
// Admin juga melihat ulasan yang disembunyikan agar bisa menampilkannya kembali.
func ListProductReviews(c *fiber.Ctx) error {
	prodOID, err := primitive.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "ID produk tidak valid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var product model.Product
	if err := productsCol().FindOne(ctx, bson.M{"_id": prodOID}).Decode(&product); err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Produk tidak ditemukan")
	}

	viewer := currentUser(c)
	canReply := false
	if viewer != nil {
		if shop, err := loadShop(ctx, product.ShopID); err == nil {
			canReply = isShopOwner(shop, viewer.ID)
		}
	}

	filter := bson.M{"product_id": prodOID}
	if !isAdmin(viewer) {
		filter["hidden"] = bson.M{"$ne": true}
	}
	limit := int64(c.QueryInt("limit", 20))
	if limit < 1 || limit > reviewListLimit {
		limit = reviewListLimit
	}
	cur, err := reviewsCol().Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}).SetLimit(limit))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat ulasan")
	}
	defer cur.Close(ctx)
	var rows []model.Review
	_ = cur.All(ctx, &rows)

	list := make([]fiber.Map, 0, len(rows))
	for _, r := range rows {
		list = append(list, publicReview(r, viewer))
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Ulasan produk", fiber.Map{
		"summary":      summarizeRatings(visibleRatings(ctx, bson.M{"product_id": prodOID})),
		"reviews":      list,
		"can_reply":    canReply,
		"can_moderate": isAdmin(viewer),
	})
}

// MyReviews menangani GET /api/reviews/mine: ulasan milik pembeli, dipakai halaman
// "Pesanan saya" untuk menandai barang yang sudah diulas.
func MyReviews(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cur, err := reviewsCol().Find(ctx, bson.M{"buyer_id": user.ID}, options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat ulasan")
	}
	defer cur.Close(ctx)
	rows := []model.Review{}
	_ = cur.All(ctx, &rows)
	return helper.SuccessResponse(c, fiber.StatusOK, "Ulasan saya", rows)
}

// ReplyReview menangani POST /api/reviews/:id/reply (pemilik ruko, satu kali per ulasan).
func ReplyReview(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	oid, err := primitive.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "ID ulasan tidak valid")
	}
	var req struct {
		Reply string `json:"reply"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Invalid request payload")
	}
	reply := strings.TrimSpace(req.Reply)
	if reply == "" || len([]rune(reply)) > reviewMaxReply {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, fmt.Sprintf("Tulis balasan 1 sampai %d karakter", reviewMaxReply))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var rv model.Review
	if err := reviewsCol().FindOne(ctx, bson.M{"_id": oid}).Decode(&rv); err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Ulasan tidak ditemukan")
	}
	shop, err := loadShop(ctx, rv.ShopID)
	if err != nil || !isShopOwner(shop, user.ID) {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Hanya pemilik ruko yang bisa membalas ulasan ini")
	}

	now := primitive.NewDateTimeFromTime(time.Now())
	// Satu kali saja: hanya berhasil bila belum ada balasan (atomik, aman dari klik ganda)
	res, err := reviewsCol().UpdateOne(ctx,
		bson.M{"_id": oid, "seller_reply": bson.M{"$in": bson.A{nil, ""}}},
		bson.M{"$set": bson.M{"seller_reply": reply, "seller_reply_at": now}},
	)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan balasan")
	}
	if res.ModifiedCount == 0 {
		return helper.ErrorResponse(c, fiber.StatusConflict, "Ulasan ini sudah kamu balas")
	}

	PushUserNotification(rv.BuyerID, "review", "Penjual Membalas Ulasanmu",
		fmt.Sprintf("%s membalas ulasanmu.", shop.Name), "index.html?p="+rv.ProductID.Hex())

	rv.SellerReply = reply
	rv.SellerReplyAt = &now
	return helper.SuccessResponse(c, fiber.StatusOK, "Balasan terkirim", publicReview(rv, user))
}

// HideReview menangani PATCH /api/admin/reviews/:id/hide (admin).
// Body: {"hidden": true, "reason": "..."}; hidden=false menampilkan kembali.
func HideReview(c *fiber.Ctx) error {
	oid, err := primitive.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "ID ulasan tidak valid")
	}
	var req struct {
		Hidden *bool  `json:"hidden"`
		Reason string `json:"reason"`
	}
	_ = c.BodyParser(&req)
	hidden := req.Hidden == nil || *req.Hidden
	reason := strings.TrimSpace(req.Reason)
	if hidden && reason == "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Alasan menyembunyikan ulasan wajib diisi")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var rv model.Review
	if err := reviewsCol().FindOne(ctx, bson.M{"_id": oid}).Decode(&rv); err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Ulasan tidak ditemukan")
	}
	update := bson.M{"$set": bson.M{"hidden": true, "hidden_reason": reason}}
	if !hidden {
		update = bson.M{"$unset": bson.M{"hidden": "", "hidden_reason": ""}}
	}
	if _, err := reviewsCol().UpdateOne(ctx, bson.M{"_id": oid}, update); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memperbarui ulasan")
	}
	recomputeRatings(ctx, rv.ProductID, rv.ShopID)

	msg := "Ulasan ditampilkan kembali"
	if hidden {
		msg = "Ulasan disembunyikan"
	}
	return helper.SuccessResponse(c, fiber.StatusOK, msg, fiber.Map{"id": oid, "hidden": hidden, "hidden_reason": reason})
}

// EnsureReviewIndexes: satu ulasan per produk per transaksi per pembeli + indeks baca.
func EnsureReviewIndexes() {
	if config.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = reviewsCol().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "transaction_id", Value: 1}, {Key: "product_id", Value: 1}, {Key: "buyer_id", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		{Keys: bson.D{{Key: "product_id", Value: 1}, {Key: "created_at", Value: -1}}},
		{Keys: bson.D{{Key: "shop_id", Value: 1}}},
		{Keys: bson.D{{Key: "buyer_id", Value: 1}}},
	})
}
