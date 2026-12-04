package controller

import (
	"context"
	"fmt"
	"math"
	"time"

	"vendora/helper"
	"vendora/model"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
)

// ─── Gratis ongkir ditanggung penjual (acuan: program Gratis Ongkir Tokopedia) ──
// Penjual menyalakan gratis ongkir per ruko. Bila belanja di ruko itu (setelah voucher)
// mencapai minimal, pembeli mendapat potongan ongkir sebesar min(ongkir, batas subsidi).
// Ongkir penuh tetap dihitung server dari tarif kurir; subsidi dipotong dari pendapatan
// penjual saat dana cair dan dicatat sebagai baris ledger "shipping_subsidy".
// Subsidi tidak mengurangi dasar komisi platform (komisi hanya dari harga barang).

const freeShippingMaxCap = 100000 // batas subsidi tertinggi yang boleh diatur penjual (rupiah)

// computeShippingSubsidy: subsidi ongkir untuk satu pesanan. goodsPaid = harga barang setelah voucher.
func computeShippingSubsidy(s model.Shop, goodsPaid, shippingCost float64) float64 {
	if !s.FreeShippingEnabled || s.FreeShippingMaxSubsidy <= 0 || shippingCost <= 0 || goodsPaid < s.FreeShippingMinOrder {
		return 0
	}
	return math.Floor(math.Min(shippingCost, s.FreeShippingMaxSubsidy))
}

// validateFreeShipping memeriksa pengaturan gratis ongkir. Pesan galat ("" bila valid).
func validateFreeShipping(enabled bool, minOrder, maxSubsidy float64) string {
	switch {
	case minOrder < 0:
		return "Minimal belanja tidak boleh negatif"
	case maxSubsidy < 0:
		return "Batas subsidi tidak boleh negatif"
	case enabled && maxSubsidy < 1000:
		return "Batas subsidi minimal Rp 1.000"
	case maxSubsidy > freeShippingMaxCap:
		return fmt.Sprintf("Batas subsidi maksimal Rp %s per pesanan", formatRupiah(freeShippingMaxCap))
	}
	return ""
}

// freeShippingInfo: data gratis ongkir untuk publik (lencana di toko, produk, checkout).
func freeShippingInfo(s *model.Shop) fiber.Map {
	return fiber.Map{
		"enabled":     s.FreeShippingEnabled,
		"min_order":   s.FreeShippingMinOrder,
		"max_subsidy": s.FreeShippingMaxSubsidy,
	}
}

// UpdateFreeShipping menangani PATCH /api/shop/free-shipping (penjual, ruko miliknya).
func UpdateFreeShipping(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	var req struct {
		Enabled    *bool    `json:"enabled"`
		MinOrder   *float64 `json:"min_order"`
		MaxSubsidy *float64 `json:"max_subsidy"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Invalid request payload")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shop, err := sellerShop(ctx, user)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Sewa ruko dulu sebelum mengatur gratis ongkir")
	}
	if plan := planForShop(ctx, shop); !planHasFeature(plan, "free_shipping") && (req.Enabled == nil || *req.Enabled) {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Paket "+plan.Name+" belum termasuk fitur gratis ongkir. Naikkan paket di menu Sewa ruko.")
	}
	enabled, minOrder, maxSubsidy := shop.FreeShippingEnabled, shop.FreeShippingMinOrder, shop.FreeShippingMaxSubsidy
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if req.MinOrder != nil {
		minOrder = math.Floor(*req.MinOrder)
	}
	if req.MaxSubsidy != nil {
		maxSubsidy = math.Floor(*req.MaxSubsidy)
	}
	if msg := validateFreeShipping(enabled, minOrder, maxSubsidy); msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	if _, err := shopsCol().UpdateOne(ctx, bson.M{"_id": shop.ID}, bson.M{"$set": bson.M{
		"free_shipping_enabled": enabled, "free_shipping_min_order": minOrder, "free_shipping_max_subsidy": maxSubsidy,
	}}); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan pengaturan")
	}
	shop.FreeShippingEnabled, shop.FreeShippingMinOrder, shop.FreeShippingMaxSubsidy = enabled, minOrder, maxSubsidy
	msg := "Gratis ongkir dimatikan"
	if enabled {
		msg = "Gratis ongkir aktif"
	}
	return helper.SuccessResponse(c, fiber.StatusOK, msg, freeShippingInfo(shop))
}
