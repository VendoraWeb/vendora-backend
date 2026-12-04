package controller

import (
	"context"
	"fmt"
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

// ─── Wishlist & ikuti toko (acuan: Tokopedia) ───────────────────────────────
// Menyimpan dan mengikuti bersifat idempoten: klik dua kali tidak menggandakan data
// (indeks unik), dan jumlah pengikut ruko hanya berubah bila dokumen benar-benar
// ditambah atau dihapus, lewat $inc atomik.

const (
	wishlistMax        = 200  // batas produk tersimpan per pengguna
	followerNotifLimit = 1000 // batas penerima notifikasi produk baru per kiriman
)

func wishlistsCol() *mongo.Collection { return config.DB.Collection("wishlists") }
func followsCol() *mongo.Collection   { return config.DB.Collection("follows") }

// productUnavailableReason: alasan produk tidak bisa dibeli dari wishlist ("" = tersedia).
func productUnavailableReason(p *model.Product, s *model.Shop) string {
	switch {
	case p == nil:
		return "Produk sudah dihapus penjual"
	case p.Hidden:
		return "Produk sedang ditinjau moderator"
	case s == nil:
		return "Toko tidak ditemukan"
	case effectiveStatus(s) != "active":
		return "Toko sedang tidak berjualan"
	case p.Stock <= 0:
		return "Stok habis"
	}
	return ""
}

// AddWishlist menangani POST /api/wishlist/:product_id.
func AddWishlist(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	prodOID, err := primitive.ObjectIDFromHex(c.Params("product_id"))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "ID produk tidak valid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var p model.Product
	if err := productsCol().FindOne(ctx, bson.M{"_id": prodOID}).Decode(&p); err != nil || p.Hidden {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Produk tidak ditemukan")
	}
	if shop, err := loadShop(ctx, p.ShopID); err != nil || effectiveStatus(shop) != "active" {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Produk tidak ditemukan")
	}
	if n, _ := wishlistsCol().CountDocuments(ctx, bson.M{"user_id": user.ID}); n >= wishlistMax {
		if exists, _ := wishlistsCol().CountDocuments(ctx, bson.M{"user_id": user.ID, "product_id": prodOID}); exists == 0 {
			return helper.ErrorResponse(c, fiber.StatusBadRequest, fmt.Sprintf("Wishlist penuh (maksimal %d produk). Hapus beberapa dulu.", wishlistMax))
		}
	}

	w := model.Wishlist{ID: primitive.NewObjectID(), UserID: user.ID, ProductID: prodOID, CreatedAt: primitive.NewDateTimeFromTime(time.Now())}
	if _, err := wishlistsCol().InsertOne(ctx, w); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return helper.SuccessResponse(c, fiber.StatusOK, "Produk sudah ada di wishlist", fiber.Map{"product_id": prodOID, "saved": true})
		}
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan ke wishlist")
	}
	return helper.SuccessResponse(c, fiber.StatusCreated, "Disimpan ke wishlist", fiber.Map{"product_id": prodOID, "saved": true})
}

// RemoveWishlist menangani DELETE /api/wishlist/:product_id (idempoten).
func RemoveWishlist(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	prodOID, err := primitive.ObjectIDFromHex(c.Params("product_id"))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "ID produk tidak valid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := wishlistsCol().DeleteOne(ctx, bson.M{"user_id": user.ID, "product_id": prodOID}); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menghapus dari wishlist")
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Dihapus dari wishlist", fiber.Map{"product_id": prodOID, "saved": false})
}

// ListWishlist menangani GET /api/wishlist: produk tersimpan beserta status ketersediaannya.
// Produk yang sudah dihapus penjual dibuang dari wishlist secara otomatis.
func ListWishlist(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cur, err := wishlistsCol().Find(ctx, bson.M{"user_id": user.ID}, options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat wishlist")
	}
	rows := []model.Wishlist{}
	_ = cur.All(ctx, &rows)
	cur.Close(ctx)

	ids := make([]primitive.ObjectID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ProductID)
	}
	products := map[primitive.ObjectID]*model.Product{}
	shopIDs := []primitive.ObjectID{}
	if len(ids) > 0 {
		pc, err := productsCol().Find(ctx, bson.M{"_id": bson.M{"$in": ids}})
		if err == nil {
			var ps []model.Product
			_ = pc.All(ctx, &ps)
			pc.Close(ctx)
			for i := range ps {
				products[ps[i].ID] = &ps[i]
				shopIDs = append(shopIDs, ps[i].ShopID)
			}
		}
	}
	shops := map[primitive.ObjectID]*model.Shop{}
	if len(shopIDs) > 0 {
		sc, err := shopsCol().Find(ctx, bson.M{"_id": bson.M{"$in": shopIDs}})
		if err == nil {
			var ss []model.Shop
			_ = sc.All(ctx, &ss)
			sc.Close(ctx)
			for i := range ss {
				shops[ss[i].ID] = &ss[i]
			}
		}
	}

	out := []fiber.Map{}
	var gone []primitive.ObjectID
	for _, r := range rows {
		p := products[r.ProductID]
		if p == nil {
			gone = append(gone, r.ID)
			continue
		}
		s := shops[p.ShopID]
		reason := productUnavailableReason(p, s)
		item := fiber.Map{"product": p, "added_at": r.CreatedAt, "available": reason == "", "reason": reason}
		if s != nil {
			item["shop_name"] = s.Name
		}
		if p.Hidden {
			// produk yang disembunyikan moderator: jangan bocorkan detailnya
			item["product"] = fiber.Map{"id": p.ID, "name": p.Name, "shop_id": p.ShopID}
		}
		out = append(out, item)
	}
	if len(gone) > 0 {
		_, _ = wishlistsCol().DeleteMany(ctx, bson.M{"_id": bson.M{"$in": gone}, "user_id": user.ID})
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Wishlist", out)
}

// FollowShop menangani POST /api/shops/:id/follow.
func FollowShop(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	shopOID, err := primitive.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "ID toko tidak valid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	shop, err := loadShop(ctx, shopOID)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Toko tidak ditemukan")
	}
	if isShopOwner(shop, user.ID) {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Kamu tidak bisa mengikuti toko sendiri")
	}
	f := model.Follow{ID: primitive.NewObjectID(), UserID: user.ID, ShopID: shopOID, CreatedAt: primitive.NewDateTimeFromTime(time.Now())}
	status, msg := fiber.StatusCreated, "Kamu mengikuti toko ini"
	if _, err := followsCol().InsertOne(ctx, f); err != nil {
		if !mongo.IsDuplicateKeyError(err) {
			return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal mengikuti toko")
		}
		status, msg = fiber.StatusOK, "Kamu sudah mengikuti toko ini"
	} else {
		_, _ = shopsCol().UpdateOne(ctx, bson.M{"_id": shopOID}, bson.M{"$inc": bson.M{"follower_count": 1}})
	}
	return helper.SuccessResponse(c, status, msg, fiber.Map{"shop_id": shopOID, "following": true, "follower_count": currentFollowerCount(ctx, shopOID)})
}

// UnfollowShop menangani DELETE /api/shops/:id/follow (idempoten).
func UnfollowShop(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	shopOID, err := primitive.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "ID toko tidak valid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := followsCol().DeleteOne(ctx, bson.M{"user_id": user.ID, "shop_id": shopOID})
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal berhenti mengikuti")
	}
	if res.DeletedCount == 1 {
		_, _ = shopsCol().UpdateOne(ctx, bson.M{"_id": shopOID, "follower_count": bson.M{"$gt": 0}}, bson.M{"$inc": bson.M{"follower_count": -1}})
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Berhenti mengikuti toko", fiber.Map{"shop_id": shopOID, "following": false, "follower_count": currentFollowerCount(ctx, shopOID)})
}

func currentFollowerCount(ctx context.Context, shopOID primitive.ObjectID) int {
	var s struct {
		FollowerCount int `bson:"follower_count"`
	}
	_ = shopsCol().FindOne(ctx, bson.M{"_id": shopOID}, options.FindOne().SetProjection(bson.M{"follower_count": 1})).Decode(&s)
	return s.FollowerCount
}

// ListFollowing menangani GET /api/me/following: toko yang diikuti pengguna.
func ListFollowing(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cur, err := followsCol().Find(ctx, bson.M{"user_id": user.ID}, options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat toko yang diikuti")
	}
	rows := []model.Follow{}
	_ = cur.All(ctx, &rows)
	cur.Close(ctx)

	out := []fiber.Map{}
	for _, f := range rows {
		s, err := loadShop(ctx, f.ShopID)
		if err != nil {
			continue
		}
		item := publicShop(ctx, s, user)
		item["followed_at"] = f.CreatedAt
		out = append(out, item)
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Toko yang diikuti", out)
}

// notifyShopFollowers mengirim notifikasi ke pengikut ruko (mis. produk baru).
// Ditulis sekaligus dengan InsertMany; dibatasi followerNotifLimit penerima.
func notifyShopFollowers(ctx context.Context, shopOID primitive.ObjectID, title, message, link string) int {
	if config.DB == nil {
		return 0
	}
	cur, err := followsCol().Find(ctx, bson.M{"shop_id": shopOID},
		options.Find().SetProjection(bson.M{"user_id": 1}).SetLimit(followerNotifLimit))
	if err != nil {
		return 0
	}
	defer cur.Close(ctx)
	now := primitive.NewDateTimeFromTime(time.Now())
	docs := []interface{}{}
	for cur.Next(ctx) {
		var row struct {
			UserID primitive.ObjectID `bson:"user_id"`
		}
		if cur.Decode(&row) == nil {
			docs = append(docs, model.Notification{
				ID: primitive.NewObjectID(), UserID: row.UserID, Type: "follow",
				Title: title, Message: message, Link: link, CreatedAt: now,
			})
		}
	}
	if len(docs) == 0 {
		return 0
	}
	if _, err := config.DB.Collection("notifications").InsertMany(ctx, docs, options.InsertMany().SetOrdered(false)); err != nil {
		return 0
	}
	return len(docs)
}

// EnsureWishlistIndexes: wishlist & follow unik per pasangan, plus indeks baca.
func EnsureWishlistIndexes() {
	if config.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = wishlistsCol().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "user_id", Value: 1}, {Key: "product_id", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "user_id", Value: 1}, {Key: "created_at", Value: -1}}},
	})
	_, _ = followsCol().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "user_id", Value: 1}, {Key: "shop_id", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "shop_id", Value: 1}}},
	})
}
