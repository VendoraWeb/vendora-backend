package controller

import (
	"context"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"vendora/config"
	"vendora/helper"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ─── Ruko Siap Pakai (Kebaruan 2) ───────────────────────────────────────────
// Penjual tidak mulai dari halaman kosong: jenis usaha (kategori ruko) menentukan template
// berisi kelompok produk, isian pilihan, dan barang bawaan. Deskripsi disusun otomatis dari
// pilihan penjual (berbasis aturan, tanpa LLM) dan tetap bisa diedit. Produk baru wajib punya
// 1–10 foto asli hasil unggahan penjual sendiri (bukan URL dari internet).

const (
	MaxProductImages  = 10     // foto per produk
	LowStockThreshold = 5      // stok <= angka ini ditandai "stok menipis" di dasbor
	maxProductStock   = 100000 // batas wajar stok satu produk
	maxFieldRunes     = 80     // panjang maksimal satu isian pilihan
	maxDescRunes      = 1000   // panjang maksimal deskripsi otomatis
)

// mediaPathRe: foto hasil unggahan /api/media/upload, boleh diawali host & /api.
var mediaPathRe = regexp.MustCompile(`(?:^|/)media/([0-9a-f]{24})$`)

// ─── Fungsi murni ────────────────────────────────────────────────────────────

// TemplateFor: template jenis usaha untuk kategori ruko (selalu ada; cadangan "Lainnya").
func TemplateFor(category string) *ShopTemplate {
	if t, ok := templateByCategory[normalizeCategory(category)]; ok {
		return t
	}
	return &templateOther
}

func (t *ShopTemplate) group(key string) *TemplateGroup {
	for i := range t.Groups {
		if t.Groups[i].Key == key {
			return &t.Groups[i]
		}
	}
	return nil
}

// cleanText: buang karakter kontrol, rapikan spasi, batasi panjang (dalam rune).
func cleanText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > max {
		s = strings.TrimSpace(string([]rune(s)[:max]))
	}
	return s
}

// BuildDescription menyusun deskripsi produk dari pilihan penjual. Baris pertama nama produk
// (fields["nama"]) dan kelompoknya, lalu satu baris per isian kelompok yang terisi (urutan
// mengikuti template), lalu kalimat penutup template. Isian di luar template diabaikan.
// Teks tidak di-escape HTML di sini; frontend selalu meng-escape saat menampilkan.
func BuildDescription(t *ShopTemplate, groupKey string, fields map[string]string) string {
	if t == nil {
		t = &templateOther
	}
	g := t.group(groupKey)
	name := cleanText(fields["nama"], maxFieldRunes)
	lines := []string{}
	switch {
	case name != "" && g != nil:
		lines = append(lines, name+" ("+g.Name+").")
	case name != "":
		lines = append(lines, name+".")
	case g != nil:
		lines = append(lines, "Produk kelompok "+g.Name+".")
	}
	if g != nil {
		for _, f := range g.Fields {
			if v := cleanText(fields[f.Key], maxFieldRunes); v != "" {
				lines = append(lines, "• "+f.Label+": "+v)
			}
		}
	}
	if t.Closing != "" {
		lines = append(lines, t.Closing)
	}
	desc := strings.Join(lines, "\n")
	if utf8.RuneCountInString(desc) > maxDescRunes {
		desc = string([]rune(desc)[:maxDescRunes])
	}
	return desc
}

// validateProductBasics: harga wajib > 0, stok 0..maxProductStock. "" bila valid.
func validateProductBasics(price float64, stock int) string {
	switch {
	case price <= 0:
		return "Harga wajib lebih dari 0"
	case stock < 0:
		return "Stok tidak boleh negatif"
	case stock > maxProductStock:
		return "Stok terlalu besar"
	}
	return ""
}

// validateProductImages memeriksa daftar foto: 1–10 setelah duplikat dibuang; tiap foto harus
// hasil unggahan (…/media/<id>) kecuali sudah ada di produk sebelumnya (existing, untuk edit
// produk lama). Mengembalikan foto bersih, ID unggahan baru yang perlu dicek pemiliknya, dan
// pesan galat ("" bila valid).
func validateProductImages(images, existing []string) ([]string, []primitive.ObjectID, string) {
	keep := map[string]bool{}
	for _, e := range existing {
		keep[strings.TrimSpace(e)] = true
	}
	seen := map[string]bool{}
	clean := []string{}
	ids := []primitive.ObjectID{}
	for _, raw := range images {
		img := strings.TrimSpace(raw)
		if img == "" || seen[img] {
			continue
		}
		seen[img] = true
		if !keep[img] {
			m := mediaPathRe.FindStringSubmatch(img)
			if m == nil {
				return nil, nil, "Foto harus diunggah atau dipotret langsung dari perangkat, bukan tautan dari internet"
			}
			oid, _ := primitive.ObjectIDFromHex(m[1])
			ids = append(ids, oid)
		}
		clean = append(clean, img)
	}
	switch {
	case len(clean) == 0:
		return nil, nil, "Produk wajib punya minimal 1 foto asli"
	case len(clean) > MaxProductImages:
		return nil, nil, "Foto produk maksimal 10"
	}
	return clean, ids, ""
}

// ─── Akses database ──────────────────────────────────────────────────────────

// mediaOwnedBy: semua foto unggahan ada dan diunggah oleh pengguna ini.
func mediaOwnedBy(ctx context.Context, ids []primitive.ObjectID, owner primitive.ObjectID) bool {
	if len(ids) == 0 {
		return true
	}
	n, err := config.DB.Collection("product_media").CountDocuments(ctx, bson.M{"_id": bson.M{"$in": ids}, "sender_id": owner})
	return err == nil && int(n) == len(ids)
}

// checkProductImages: validasi foto + kepemilikan unggahan (admin boleh memakai foto siapa pun).
func checkProductImages(ctx context.Context, images, existing []string, uid primitive.ObjectID, admin bool) ([]string, string) {
	clean, ids, msg := validateProductImages(images, existing)
	if msg != "" {
		return nil, msg
	}
	if !admin && !mediaOwnedBy(ctx, ids, uid) {
		return nil, "Foto tidak ditemukan atau bukan unggahanmu. Unggah ulang fotonya."
	}
	return clean, ""
}

// ─── Handler ─────────────────────────────────────────────────────────────────

// GetShopTemplate menangani GET /api/shop-templates/:category (publik).
func GetShopTemplate(c *fiber.Ctx) error {
	cat := normalizeCategory(c.Params("category"))
	if !validQuotaCategory(cat) {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Kategori tidak dikenal")
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Template ruko siap pakai", fiber.Map{
		"category": cat, "template": TemplateFor(cat),
		"max_images": MaxProductImages, "low_stock_threshold": LowStockThreshold,
	})
}

// DescribeProduct menangani POST /api/shop-templates/describe (penjual): deskripsi otomatis.
func DescribeProduct(c *fiber.Ctx) error {
	var req struct {
		Category string            `json:"category"`
		Group    string            `json:"group"`
		Name     string            `json:"name"`
		Fields   map[string]string `json:"fields"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Permintaan tidak valid")
	}
	fields := map[string]string{}
	for k, v := range req.Fields {
		fields[k] = v
	}
	if strings.TrimSpace(req.Name) != "" {
		fields["nama"] = req.Name
	}
	t := TemplateFor(req.Category)
	return helper.SuccessResponse(c, fiber.StatusOK, "Deskripsi dibuat", fiber.Map{
		"description": BuildDescription(t, req.Group, fields), "template": t.Key,
	})
}
