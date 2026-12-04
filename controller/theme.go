package controller

import (
	"context"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"vendora/config"
	"vendora/helper"
	"vendora/model"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ─── Kustomisasi ruko (acuan: tema Shopify, disederhanakan) ─────────────────
// Penjual hanya memilih dari nilai terkontrol: warna hex, salah satu dari 3 preset
// tata letak, URL gambar https, tagline teks biasa, dan handle sosial. Server tidak
// pernah menyimpan atau mengirim CSS/HTML dari penjual; frontend memasang nilai ini
// sebagai CSS variable. Warna teks di atas warna utama dipilih otomatis agar kontras
// selalu memenuhi WCAG AA (≥ 4,5:1).

var (
	themeLayouts   = map[string]string{"classic": "Klasik", "banner": "Banner besar", "minimal": "Minimal"}
	hexColorRe     = regexp.MustCompile(`^#?([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
	socialHandleRe = regexp.MustCompile(`^[A-Za-z0-9._]{1,30}$`)
)

const themeTaglineMax = 120

// normalizeHex: "#ABC" / "abc" / "#aabbcc" → "#aabbcc". ok=false bila bukan warna hex.
func normalizeHex(s string) (string, bool) {
	s = strings.TrimSpace(s)
	m := hexColorRe.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	h := strings.ToLower(m[1])
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	return "#" + h, true
}

// relativeLuminance menurut WCAG 2.1.
func relativeLuminance(hex string) float64 {
	v, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	ch := func(c uint64) float64 {
		x := float64(c) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(v>>16&0xff) + 0.7152*ch(v>>8&0xff) + 0.0722*ch(v&0xff)
}

func contrastRatio(a, b string) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// readableTextColor: warna teks di atas bg dengan kontras ≥ 4,5:1 (WCAG AA). Utamakan
// putih atau warna tinta merek; bila keduanya kurang (warna tengah), pakai hitam murni.
// Putih atau hitam murni selalu mencapai ≥ 4,58:1, jadi syarat AA selalu terpenuhi.
func readableTextColor(bg string) string {
	const white, ink, black = "#ffffff", "#14181f", "#000000"
	if contrastRatio(bg, white) >= 4.5 && contrastRatio(bg, white) >= contrastRatio(bg, ink) {
		return white
	}
	if contrastRatio(bg, ink) >= 4.5 {
		return ink
	}
	if contrastRatio(bg, white) >= contrastRatio(bg, black) {
		return white
	}
	return black
}

// cleanHTTPSImage: URL gambar https tanpa karakter berbahaya ("" bila kosong).
func cleanHTTPSImage(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || strings.ContainsAny(raw, " \"<>'\\()") || len(raw) > 500 {
		return "", false
	}
	return raw, true
}

// cleanHandle: "@nama.toko" atau URL profil → "nama.toko".
func cleanHandle(raw, domain string) (string, bool) {
	h := strings.TrimSpace(raw)
	if h == "" {
		return "", true
	}
	if i := strings.Index(strings.ToLower(h), domain+"/"); i >= 0 {
		h = h[i+len(domain)+1:]
	}
	if q := strings.IndexAny(h, "?#"); q >= 0 {
		h = h[:q]
	}
	h = strings.TrimPrefix(strings.Trim(h, "/"), "@")
	if !socialHandleRe.MatchString(h) {
		return "", false
	}
	return h, true
}

// ThemeInput adalah isian tampilan dari penjual.
type ThemeInput struct {
	PrimaryColor string `json:"primary_color"`
	AccentColor  string `json:"accent_color"`
	Layout       string `json:"layout"`
	LogoURL      string `json:"logo_url"`
	BannerURL    string `json:"banner_url"`
	Tagline      string `json:"tagline"`
	Instagram    string `json:"instagram"`
	TikTok       string `json:"tiktok"`
	Website      string `json:"website"`
}

// validateTheme menormalkan isian dan mengembalikan pesan galat pertama ("" bila valid).
func validateTheme(in ThemeInput) (model.ShopTheme, string) {
	var t model.ShopTheme
	var ok bool
	if strings.TrimSpace(in.PrimaryColor) != "" {
		if t.PrimaryColor, ok = normalizeHex(in.PrimaryColor); !ok {
			return t, "Warna utama harus kode hex, mis. #0b5d4b"
		}
	}
	if strings.TrimSpace(in.AccentColor) != "" {
		if t.AccentColor, ok = normalizeHex(in.AccentColor); !ok {
			return t, "Warna aksen harus kode hex, mis. #f4b63d"
		}
	}
	t.Layout = strings.ToLower(strings.TrimSpace(in.Layout))
	if t.Layout == "" {
		t.Layout = "classic"
	}
	if _, ok := themeLayouts[t.Layout]; !ok {
		return t, "Pilih tata letak: classic, banner, atau minimal"
	}
	if t.LogoURL, ok = cleanHTTPSImage(in.LogoURL); !ok {
		return t, "URL logo harus alamat gambar https"
	}
	if t.BannerURL, ok = cleanHTTPSImage(in.BannerURL); !ok {
		return t, "URL banner harus alamat gambar https"
	}
	t.Tagline = strings.Join(strings.Fields(in.Tagline), " ")
	if len([]rune(t.Tagline)) > themeTaglineMax {
		return t, "Tagline maksimal 120 karakter"
	}
	if strings.ContainsAny(t.Tagline, "<>") {
		return t, "Tagline tidak boleh berisi tanda < atau >"
	}
	if t.Instagram, ok = cleanHandle(in.Instagram, "instagram.com"); !ok {
		return t, "Akun Instagram tidak valid (huruf, angka, titik, garis bawah)"
	}
	if t.TikTok, ok = cleanHandle(in.TikTok, "tiktok.com"); !ok {
		return t, "Akun TikTok tidak valid (huruf, angka, titik, garis bawah)"
	}
	if w := strings.TrimSpace(in.Website); w != "" {
		u, err := url.Parse(w)
		if err != nil || u.Scheme != "https" || u.Host == "" || strings.ContainsAny(w, " \"<>'\\") || len(w) > 200 {
			return t, "Situs web harus alamat https"
		}
		t.Website = w
	}
	return t, ""
}

// publicTheme: tema siap pakai untuk frontend (warna teks otomatis & URL sosial dibangun server).
func publicTheme(t *model.ShopTheme) fiber.Map {
	if t == nil {
		return nil
	}
	out := fiber.Map{"layout": t.Layout, "logo_url": t.LogoURL, "banner_url": t.BannerURL, "tagline": t.Tagline}
	if t.PrimaryColor != "" {
		out["primary_color"] = t.PrimaryColor
		out["on_primary"] = readableTextColor(t.PrimaryColor)
	}
	if t.AccentColor != "" {
		out["accent_color"] = t.AccentColor
		out["on_accent"] = readableTextColor(t.AccentColor)
	}
	social := []fiber.Map{}
	if t.Instagram != "" {
		social = append(social, fiber.Map{"type": "instagram", "handle": t.Instagram, "url": "https://instagram.com/" + url.PathEscape(t.Instagram)})
	}
	if t.TikTok != "" {
		social = append(social, fiber.Map{"type": "tiktok", "handle": t.TikTok, "url": "https://www.tiktok.com/@" + url.PathEscape(t.TikTok)})
	}
	if t.Website != "" {
		social = append(social, fiber.Map{"type": "website", "handle": t.Website, "url": t.Website})
	}
	out["social"] = social
	return out
}

// ── cache paket singkat: publicShop dipanggil per ruko di daftar ruko ──
var planCache = struct {
	sync.Mutex
	at    time.Time
	plans map[primitive.ObjectID]*model.RentalPlan
}{}

func cachedPlanHas(ctx context.Context, s *model.Shop, feature string) bool {
	if config.DB == nil {
		return planHasFeature(defaultPlan(ctx), feature)
	}
	planCache.Lock()
	if time.Since(planCache.at) > 60*time.Second || planCache.plans == nil {
		planCache.plans = map[primitive.ObjectID]*model.RentalPlan{}
		if cur, err := plansCol().Find(ctx, bson.M{}); err == nil {
			var ps []model.RentalPlan
			_ = cur.All(ctx, &ps)
			for i := range ps {
				planCache.plans[ps[i].ID] = &ps[i]
			}
		}
		planCache.at = time.Now()
	}
	p := planCache.plans[s.PlanID]
	planCache.Unlock()
	if p == nil {
		p = planForShop(ctx, s) // paket baru yang belum masuk cache, atau ruko tanpa paket
	}
	return planHasFeature(p, feature)
}

func invalidatePlanCache() {
	planCache.Lock()
	planCache.at = time.Time{}
	planCache.Unlock()
}

// shopThemeForDisplay: tema hanya tampil bila paket ruko memuat fitur kustomisasi.
// Data tema tidak dihapus saat turun paket, hanya tidak ditampilkan.
func shopThemeForDisplay(ctx context.Context, s *model.Shop) fiber.Map {
	if s.Theme == nil || !cachedPlanHas(ctx, s, "customization") {
		return nil
	}
	return publicTheme(s.Theme)
}

// UpdateShopTheme menangani PATCH /api/shop/theme (penjual; paket dengan fitur kustomisasi).
// Body {"reset": true} mengembalikan tampilan bawaan.
func UpdateShopTheme(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	var req struct {
		ThemeInput
		Reset bool `json:"reset"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Invalid request payload")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shop, err := sellerShop(ctx, user)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Sewa ruko dulu sebelum mengatur tampilan")
	}
	if plan := planForShop(ctx, shop); !planHasFeature(plan, "customization") {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Paket "+plan.Name+" belum termasuk kustomisasi tampilan. Naikkan paket di menu Sewa ruko.")
	}
	if req.Reset {
		if _, err := shopsCol().UpdateOne(ctx, bson.M{"_id": shop.ID}, bson.M{"$unset": bson.M{"theme": ""}}); err != nil {
			return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan tampilan")
		}
		return helper.SuccessResponse(c, fiber.StatusOK, "Tampilan dikembalikan ke bawaan", nil)
	}
	theme, msg := validateTheme(req.ThemeInput)
	if msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	now := primitive.NewDateTimeFromTime(time.Now())
	theme.UpdatedAt = &now
	if _, err := shopsCol().UpdateOne(ctx, bson.M{"_id": shop.ID}, bson.M{"$set": bson.M{"theme": theme}}); err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan tampilan")
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Tampilan ruko disimpan", publicTheme(&theme))
}
