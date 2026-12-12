package controller

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTemplateFor(t *testing.T) {
	cases := map[string]string{
		"fashion": "fashion", "makanan": "sembako", "elektronik": "elektronik",
		" Elektronik ": "elektronik", "dapur": "lainnya", "": "lainnya", "senjata": "lainnya",
	}
	for cat, want := range cases {
		if got := TemplateFor(cat).Key; got != want {
			t.Errorf("TemplateFor(%q) = %s, ingin %s", cat, got, want)
		}
	}
}

// Kesehatan data: 30–40 barang per template utama, kelompok barang ada, kunci unik, isian bawaan dikenal.
func TestTemplateDataSanity(t *testing.T) {
	for _, tpl := range []*ShopTemplate{&templateFashion, &templateSembako, &templateElektronik, &templateOther} {
		groups := map[string]*TemplateGroup{}
		for i, g := range tpl.Groups {
			if g.Key == "" || g.Name == "" || len(g.Fields) == 0 {
				t.Errorf("%s: kelompok %d tidak lengkap", tpl.Key, i)
			}
			if groups[g.Key] != nil {
				t.Errorf("%s: kunci kelompok ganda %s", tpl.Key, g.Key)
			}
			groups[g.Key] = &tpl.Groups[i]
			fk := map[string]bool{}
			for _, f := range g.Fields {
				if fk[f.Key] {
					t.Errorf("%s/%s: isian ganda %s", tpl.Key, g.Key, f.Key)
				}
				fk[f.Key] = true
			}
		}
		if tpl != &templateOther && (len(tpl.Items) < 30 || len(tpl.Items) > 40) {
			t.Errorf("%s: %d barang bawaan, ingin 30–40", tpl.Key, len(tpl.Items))
		}
		names := map[string]bool{}
		for _, it := range tpl.Items {
			g := groups[it.Group]
			if g == nil {
				t.Errorf("%s: barang %q di kelompok tak dikenal %q", tpl.Key, it.Name, it.Group)
				continue
			}
			key := it.Name + "|" + it.Fields["isi"]
			if names[key] {
				t.Errorf("%s: barang ganda %q", tpl.Key, key)
			}
			names[key] = true
			for k := range it.Fields {
				if !groupHasField(g, k) {
					t.Errorf("%s: isian bawaan %q tidak ada di kelompok %s", tpl.Key, k, g.Key)
				}
			}
		}
	}
}

func TestBuildDescriptionPerTemplate(t *testing.T) {
	cases := []struct {
		name   string
		tpl    *ShopTemplate
		group  string
		fields map[string]string
		want   []string // potongan yang wajib ada, berurutan
	}{
		{"fashion atasan", &templateFashion, "atasan",
			map[string]string{"nama": "Kemeja lengan panjang", "bahan": "Katun", "ukuran": "M", "warna": "Biru", "kondisi": "Baru"},
			[]string{"Kemeja lengan panjang (Atasan).", "• Bahan: Katun", "• Ukuran: M", "• Warna: Biru", "• Kondisi: Baru", templateFashion.Closing}},
		{"sembako mi", &templateSembako, "mi",
			map[string]string{"nama": "Mi instan goreng", "merek": "Merek A", "isi": "1 bungkus", "rasa": "Ayam bawang"},
			[]string{"Mi instan goreng (Mi dan makanan instan).", "• Merek: Merek A", "• Isi/kemasan: 1 bungkus", "• Rasa: Ayam bawang"}},
		{"sembako kebutuhan rumah", &templateSembako, "rumah",
			map[string]string{"nama": "Sabun cuci piring", "isi": "780 ml", "aroma": "Jeruk nipis"},
			[]string{"(Kebutuhan rumah).", "• Isi/kemasan: 780 ml", "• Aroma: Jeruk nipis"}},
		{"elektronik aksesoris", &templateElektronik, "aksesoris",
			map[string]string{"nama": "Power bank", "merek": "Merek B", "tipe": "10000 mAh", "garansi": "Garansi toko 1 bulan", "kondisi": "Baru", "kelengkapan": "Kabel, dus"},
			[]string{"Power bank (Aksesoris gadget).", "• Merek: Merek B", "• Tipe: 10000 mAh", "• Garansi: Garansi toko 1 bulan", "• Kondisi: Baru", "• Kelengkapan: Kabel, dus", templateElektronik.Closing}},
		{"lainnya umum", &templateOther, "umum",
			map[string]string{"nama": "Pot tanah liat", "ukuran": "20 cm", "bahan": "Tanah liat", "kondisi": "Baru"},
			[]string{"Pot tanah liat (Produk umum).", "• Ukuran: 20 cm", "• Bahan: Tanah liat", templateOther.Closing}},
		{"isian kosong semua", &templateFashion, "hijab", map[string]string{},
			[]string{"Produk kelompok Hijab.", templateFashion.Closing}},
		{"kelompok tak dikenal tapi ada nama", &templateSembako, "xyz", map[string]string{"nama": "Gula", "merek": "Abaikan"},
			[]string{"Gula.", templateSembako.Closing}},
		{"template nil = lainnya", nil, "umum", map[string]string{"ukuran": "L"},
			[]string{"Produk kelompok Produk umum.", "• Ukuran: L"}},
	}
	for _, c := range cases {
		got := BuildDescription(c.tpl, c.group, c.fields)
		pos := 0
		for _, w := range c.want {
			i := strings.Index(got[pos:], w)
			if i < 0 {
				t.Errorf("%s: %q tidak ditemukan (berurutan) di:\n%s", c.name, w, got)
				break
			}
			pos += i + len(w)
		}
	}
	// Isian di luar kelompok diabaikan
	if got := BuildDescription(&templateSembako, "xyz", map[string]string{"merek": "Abaikan"}); strings.Contains(got, "Abaikan") {
		t.Errorf("isian kelompok tak dikenal seharusnya diabaikan: %q", got)
	}
	// Template tanpa penutup & tanpa isian → kosong
	if got := BuildDescription(&ShopTemplate{}, "", nil); got != "" {
		t.Errorf("template kosong seharusnya deskripsi kosong, dapat %q", got)
	}
}

func TestBuildDescriptionSpecialChars(t *testing.T) {
	got := BuildDescription(&templateFashion, "atasan", map[string]string{
		"nama":   "  Kaos\t<script>alert(1)</script>  \n polos ",
		"warna":  "Merah\x00\x07 🌶️   muda",
		"bahan":  "   ",
		"ukuran": strings.Repeat("X", 200),
	})
	if strings.ContainsAny(got, "\x00\x07\t") {
		t.Errorf("karakter kontrol seharusnya dibuang: %q", got)
	}
	if !strings.Contains(got, "Kaos <script>alert(1)</script> polos (Atasan).") {
		t.Errorf("spasi seharusnya dirapikan dan teks dipertahankan apa adanya (frontend yang meng-escape): %q", got)
	}
	if !strings.Contains(got, "• Warna: Merah 🌶️ muda") {
		t.Errorf("emoji seharusnya tetap ada: %q", got)
	}
	if strings.Contains(got, "Bahan") {
		t.Errorf("isian berisi spasi saja seharusnya dilewati: %q", got)
	}
	if !strings.Contains(got, "• Ukuran: "+strings.Repeat("X", maxFieldRunes)+"\n") {
		t.Errorf("isian panjang seharusnya dipotong %d rune: %q", maxFieldRunes, got)
	}
	// Deskripsi dibatasi maxDescRunes
	long := &ShopTemplate{Closing: strings.Repeat("é", maxDescRunes+50)}
	if n := utf8.RuneCountInString(BuildDescription(long, "", nil)); n != maxDescRunes {
		t.Errorf("deskripsi seharusnya dipotong %d rune, dapat %d", maxDescRunes, n)
	}
}

func TestValidateProductBasics(t *testing.T) {
	cases := []struct {
		price float64
		stock int
		ok    bool
	}{
		{1000, 0, true}, {1000, 10, true}, {1, maxProductStock, true},
		{0, 10, false}, {-5, 10, false}, {1000, -1, false}, {1000, maxProductStock + 1, false},
	}
	for _, c := range cases {
		if got := validateProductBasics(c.price, c.stock) == ""; got != c.ok {
			t.Errorf("validateProductBasics(%v,%d) valid=%v, ingin %v", c.price, c.stock, got, c.ok)
		}
	}
}

func TestValidateProductImages(t *testing.T) {
	media := func(i int) string {
		return "https://api.vendora.test/api/media/" + strings.Repeat("0", 22) + string(rune('a'+i/16)) + string("0123456789abcdef"[i%16])
	}
	n := func(k int) []string {
		out := []string{}
		for i := 0; i < k; i++ {
			out = append(out, media(i))
		}
		return out
	}
	cases := []struct {
		name     string
		images   []string
		existing []string
		count    int // -1 = ditolak
		newIDs   int
	}{
		{"0 foto ditolak", nil, nil, -1, 0},
		{"hanya string kosong ditolak", []string{"", "  "}, nil, -1, 0},
		{"1 foto diterima", n(1), nil, 1, 1},
		{"path relatif diterima", []string{"/media/" + strings.Repeat("ab", 12)}, nil, 1, 1},
		{"10 foto diterima", n(10), nil, 10, 10},
		{"11 foto ditolak", n(11), nil, -1, 0},
		{"duplikat dibuang", append(n(2), media(0), media(1)), nil, 2, 2},
		{"URL internet ditolak", []string{"https://images.unsplash.com/photo-1.jpg"}, nil, -1, 0},
		{"id bukan hex ditolak", []string{"/media/zzzzzzzzzzzzzzzzzzzzzzzz"}, nil, -1, 0},
		{"id terlalu pendek ditolak", []string{"/media/abc123"}, nil, -1, 0},
		{"foto lama produk boleh dipertahankan", []string{"https://images.unsplash.com/lama.jpg", media(3)},
			[]string{"https://images.unsplash.com/lama.jpg"}, 2, 1},
	}
	for _, c := range cases {
		clean, ids, msg := validateProductImages(c.images, c.existing)
		if c.count < 0 {
			if msg == "" {
				t.Errorf("%s: seharusnya ditolak", c.name)
			}
			continue
		}
		if msg != "" || len(clean) != c.count || len(ids) != c.newIDs {
			t.Errorf("%s: dapat %d foto, %d id, pesan %q; ingin %d foto, %d id", c.name, len(clean), len(ids), msg, c.count, c.newIDs)
		}
	}
}

func groupHasField(g *TemplateGroup, key string) bool {
	for _, f := range g.Fields {
		if f.Key == key {
			return true
		}
	}
	return false
}
