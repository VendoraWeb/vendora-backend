package controller

import (
	"context"
	"strings"
	"time"

	"vendora/config"
	"vendora/helper"
	"vendora/model"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// UploadProductMedia menangani POST /api/media/upload (semua pengguna login: pembeli, penjual, admin).
// Menerima data URL foto yang sudah dikompres di browser (JPG, PNG, WEBP, GIF; maks 3 MB),
// menyimpannya di koleksi `product_media` MongoDB agar foto produk, foto warna variasi,
// foto panduan ukuran, dan foto bukti komplain dapat diunggah langsung dari perangkat.
func UploadProductMedia(c *fiber.Ctx) error {
	if config.DB == nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Database belum terhubung")
	}
	me, aerr := requireAuth(c)
	if me == nil {
		return aerr
	}
	var req struct {
		Image string `json:"image"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Permintaan tidak valid")
	}
	raw := strings.TrimSpace(req.Image)
	if raw == "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "File foto wajib dipilih")
	}
	mime, data, errMsg := decodeDataURL(raw)
	if errMsg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, errMsg)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	media := model.ChatMedia{
		ID:        primitive.NewObjectID(),
		SenderID:  me.ID,
		Mime:      mime,
		Data:      data,
		CreatedAt: primitive.NewDateTimeFromTime(time.Now()),
	}
	if _, err := config.DB.Collection("product_media").InsertOne(ctx, media); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan foto")
	}
	idHex := media.ID.Hex()
	return helper.SuccessResponse(c, fiber.StatusCreated, "Foto berhasil diunggah", fiber.Map{
		"id":   idHex,
		"path": "/media/" + idHex,
	})
}

// GetProductMedia melayani GET /api/media/:id secara publik untuk elemen <img>
// pada katalog produk, variasi warna, dan panduan ukuran.
func GetProductMedia(c *fiber.Ctx) error {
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
	if err := config.DB.Collection("product_media").FindOne(ctx, bson.M{"_id": oid}).Decode(&media); err != nil {
		return c.Status(fiber.StatusNotFound).SendString("Foto tidak ditemukan")
	}
	c.Set(fiber.HeaderContentType, media.Mime)
	c.Set(fiber.HeaderCacheControl, "public, max-age=31536000, immutable")
	c.Set("X-Content-Type-Options", "nosniff")
	return c.Send(media.Data)
}
