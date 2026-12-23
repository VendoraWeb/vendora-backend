package controller

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"vendora/chathub"
	"vendora/model"

	"github.com/gofiber/fiber/v2"
)

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{R: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecodeDataURL(t *testing.T) {
	raw := tinyPNG(t)
	ok := "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)

	mime, data, msg := decodeDataURL(ok)
	if msg != "" || mime != "image/png" || !bytes.Equal(data, raw) {
		t.Fatalf("foto PNG valid ditolak: mime=%q msg=%q", mime, msg)
	}

	cases := map[string]string{
		"bukan data URL":        "https://contoh.com/a.png",
		"MIME bukan gambar":     "data:text/html;base64," + base64.StdEncoding.EncodeToString([]byte("<script>alert(1)</script>")),
		"label PNG isi HTML":    "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("<html><body>x</body></html>")),
		"base64 rusak":          "data:image/png;base64,@@@",
		"tanpa penanda base64":  "data:image/png," + string(raw),
		"lebih dari batas 3 MB": "data:image/jpeg;base64," + strings.Repeat("A", (maxChatImage/3+10)*4),
	}
	for name, in := range cases {
		if _, _, msg := decodeDataURL(in); msg == "" {
			t.Errorf("%s: seharusnya ditolak", name)
		}
	}
}

func TestResolveVariant(t *testing.T) {
	p := model.Product{
		Name: "iPhone 18 Pro", Price: 27499000, Images: []string{"utama.jpg"},
		Options: []model.OptionGroup{
			{Name: "Warna", Values: []model.OptionValue{{Label: "Burgundy", Image: "burgundy.jpg"}, {Label: "Silver"}}},
			{Name: "Kapasitas", Values: []model.OptionValue{{Label: "256 GB"}, {Label: "512 GB", PriceDelta: 5500000}}},
		},
	}
	price, label, img, msg := resolveVariant(p, map[string]string{"Warna": "burgundy", "Kapasitas": "512 GB"})
	if msg != "" || price != 32999000 || label != "Burgundy, 512 GB" || img != "burgundy.jpg" {
		t.Fatalf("variasi valid salah hitung: %v %q %q %q", price, label, img, msg)
	}
	if _, _, _, msg := resolveVariant(p, map[string]string{"Warna": "Burgundy"}); msg == "" {
		t.Error("kapasitas kosong seharusnya ditolak")
	}
	if _, _, _, msg := resolveVariant(p, map[string]string{"Warna": "Ungu", "Kapasitas": "256 GB"}); msg == "" {
		t.Error("warna yang tidak dijual seharusnya ditolak")
	}
	plain := model.Product{Name: "Topi", Price: 299000}
	if price, label, _, msg := resolveVariant(plain, nil); msg != "" || price != 299000 || label != "" {
		t.Error("produk tanpa variasi harus memakai harga dasar")
	}
}

func TestCleanOptions(t *testing.T) {
	in := []model.OptionGroup{
		{Name: " Ukuran ", Values: []model.OptionValue{{Label: "S"}, {Label: " s "}, {Label: ""}, {Label: "M"}}},
		{Name: "", Values: []model.OptionValue{{Label: "x"}}},
	}
	out, msg := cleanOptions(in, 100000)
	if msg != "" || len(out) != 1 || out[0].Name != "Ukuran" || len(out[0].Values) != 2 {
		t.Fatalf("hasil cleanOptions tidak sesuai: %+v %q", out, msg)
	}
	if _, msg := cleanOptions([]model.OptionGroup{{Name: "Paket", Values: []model.OptionValue{{Label: "Diskon", PriceDelta: -200000}}}}, 100000); msg == "" {
		t.Error("tambahan harga yang membuat harga minus seharusnya ditolak")
	}
}

func TestChatEditWindowAndWSErrorMapping(t *testing.T) {
	t.Setenv("CHAT_EDIT_WINDOW_MINUTES", "")
	if got := ChatEditWindow(); got != chathub.DefaultEditWindow {
		t.Fatalf("default ChatEditWindow = %v, want %v", got, chathub.DefaultEditWindow)
	}
	t.Setenv("CHAT_EDIT_WINDOW_MINUTES", "30")
	if got := ChatEditWindow(); got != 30*time.Minute {
		t.Fatalf("custom ChatEditWindow = %v, want 30m", got)
	}
	t.Setenv("CHAT_EDIT_WINDOW_MINUTES", "-5")
	if got := ChatEditWindow(); got != chathub.DefaultEditWindow {
		t.Fatalf("invalid negative ChatEditWindow = %v, want default", got)
	}

	codes := map[error]string{
		fiber.ErrUnauthorized:           "unauthorized",
		fiber.ErrForbidden:              "forbidden",
		fiber.ErrNotFound:               "not_found",
		chathub.ErrChatLockedDispute:    "chat_locked_dispute",
		chathub.ErrNotMessageOwner:      "not_owner",
		chathub.ErrMessageDeleted:       "already_deleted",
		chathub.ErrAutoMessageImmutable: "immutable_message",
		chathub.ErrEditWindowExpired:    "edit_window_expired",
		chathub.ErrProfanityDetected:    "profanity_blocked",
		chathub.ErrEmptyMessage:         "bad_request",
		chathub.ErrTooManyConnections:   "too_many_connections",
		errors.New("unexpected"):        "server_error",
	}
	for err, want := range codes {
		if got, _ := wsErrorCode(err); got != want {
			t.Errorf("wsErrorCode(%v) = %q, want %q", err, got, want)
		}
	}

	cache := newRecentBroadcastCache()
	if cache.Seen("k1") {
		t.Fatal("unmarked key should not be seen")
	}
	cache.Mark("k1")
	if !cache.Seen("k1") {
		t.Fatal("marked key should be seen")
	}
}

func TestDecodeChatAttachmentAndContextCard(t *testing.T) {
	// 1. Foto PNG valid
	pngRaw := tinyPNG(t)
	mime, name, kind, data, msg := decodeChatAttachment(
		"data:image/png;base64,"+base64.StdEncoding.EncodeToString(pngRaw),
		`..\..\foto"bukti.png`,
	)
	if msg != "" || mime != "image/png" || kind != "image" || !bytes.Equal(data, pngRaw) || strings.Contains(name, "..") || strings.Contains(name, `"`) {
		t.Fatalf("PNG valid gagal: mime=%q name=%q kind=%q msg=%q", mime, name, kind, msg)
	}

	// 2. Dokumen PDF valid (%PDF-)
	pdfBytes := []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n%%EOF")
	mime, name, kind, data, msg = decodeChatAttachment(
		"data:application/pdf;base64,"+base64.StdEncoding.EncodeToString(pdfBytes),
		"Bukti Resi #123.pdf",
	)
	if msg != "" || mime != "application/pdf" || kind != "file" || name != "Bukti Resi #123.pdf" || !bytes.Equal(data, pdfBytes) {
		t.Fatalf("PDF valid gagal: mime=%q name=%q kind=%q msg=%q", mime, name, kind, msg)
	}

	// 3. Dokumen DOCX (ZIP magic PK\x03\x04) & DOC (OLE2) & TXT/CSV valid
	docxBytes := []byte("PK\x03\x04dummy-docx-content")
	if _, _, k, _, m := decodeChatAttachment(
		"data:application/vnd.openxmlformats-officedocument.wordprocessingml.document;base64,"+base64.StdEncoding.EncodeToString(docxBytes),
		"laporan.docx",
	); m != "" || k != "file" {
		t.Fatalf("DOCX valid ditolak: kind=%q msg=%q", k, m)
	}
	docBytes := []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1, 0x00, 0x01}
	if _, _, k, _, m := decodeChatAttachment(
		"data:application/msword;base64,"+base64.StdEncoding.EncodeToString(docBytes),
		"surat.doc",
	); m != "" || k != "file" {
		t.Fatalf("DOC valid ditolak: kind=%q msg=%q", k, m)
	}
	if _, nm, k, _, m := decodeChatAttachment(
		"data:text/plain;charset=utf-8;base64,"+base64.StdEncoding.EncodeToString([]byte("Catatan pesanan aman.")),
		"catatan",
	); m != "" || k != "file" || nm != "catatan.txt" {
		t.Fatalf("TXT valid ditolak: name=%q kind=%q msg=%q", nm, k, m)
	}

	// 4. Kasus berbahaya yang WAJIB ditolak (XSS/HTML, spoofed PDF, EXE, >5MB)
	badCases := map[string]string{
		"PDF palsu isi HTML":   "data:application/pdf;base64," + base64.StdEncoding.EncodeToString([]byte("<script>alert(1)</script>")),
		"TXT sisipan script":   "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte("halo <script>alert(1)</script>")),
		"DOCX bukan ZIP":       "data:application/vnd.openxmlformats-officedocument.wordprocessingml.document;base64," + base64.StdEncoding.EncodeToString([]byte("bukan zip")),
		"MIME HTML dilarang":   "data:text/html;base64," + base64.StdEncoding.EncodeToString([]byte("<b>x</b>")),
		"MIME SVG dilarang":    "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte("<svg></svg>")),
		"File melebihi 5 MB":   "data:application/pdf;base64," + strings.Repeat("A", (maxChatFile/3+10)*4),
	}
	for label, payload := range badCases {
		if _, _, _, _, errMsg := decodeChatAttachment(payload, "file"); errMsg == "" {
			t.Errorf("%s: seharusnya ditolak", label)
		}
	}

	// 5. Validasi Context Card (produk & pesanan)
	goodCard := sanitizeContextCard(&model.ChatContextCard{
		Type:  "product",
		RefID: "p123",
		Title: "Kemeja Linen Putih",
		Meta:  "Rp 185.000",
		Image: "https://example.com/a.jpg",
		Link:  "index.html?p=p123",
	})
	if goodCard == nil || goodCard.Title != "Kemeja Linen Putih" || goodCard.Link != "index.html?p=p123" {
		t.Fatalf("context card valid rusak: %+v", goodCard)
	}
	xssCard := sanitizeContextCard(&model.ChatContextCard{
		Type:  "order",
		Title: "Pesanan #ABC123",
		Image: "javascript:alert(1)",
		Link:  "javascript:alert(1)",
	})
	if xssCard == nil || xssCard.Link != "" || xssCard.Image != "" {
		t.Fatalf("tautan berbahaya pada context card harus dibersihkan: %+v", xssCard)
	}
	if sanitizeContextCard(&model.ChatContextCard{Type: "evil", Title: "X"}) != nil {
		t.Error("tipe context card tak dikenal seharusnya nil")
	}
}

func TestMapChatErrorStatuses(t *testing.T) {
	app := fiber.New()
	cases := []struct {
		path string
		err  error
		want int
	}{
		{"/unauth", fiber.ErrUnauthorized, fiber.StatusUnauthorized},
		{"/forbid", fiber.ErrForbidden, fiber.StatusForbidden},
		{"/notfound", fiber.ErrNotFound, fiber.StatusNotFound},
		{"/locked", chathub.ErrChatLockedDispute, fiber.StatusForbidden},
		{"/deleted", chathub.ErrMessageDeleted, fiber.StatusConflict},
		{"/profanity", chathub.ErrProfanityDetected, fiber.StatusBadRequest},
		{"/internal", errors.New("boom"), fiber.StatusInternalServerError},
	}
	for _, tc := range cases {
		errVal := tc.err
		app.Get(tc.path, func(c *fiber.Ctx) error { return mapChatError(c, errVal) })
		resp, err := app.Test(httptest.NewRequest("GET", tc.path, nil))
		if err != nil {
			t.Fatalf("%s: %v", tc.path, err)
		}
		if resp.StatusCode != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.path, resp.StatusCode, tc.want)
		}
	}
}
