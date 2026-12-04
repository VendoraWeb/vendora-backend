package controller

import (
	"fmt"
	"testing"
)

func TestNormalizeHex(t *testing.T) {
	ok := map[string]string{"#0B5D4B": "#0b5d4b", "abc": "#aabbcc", " #F4b63d ": "#f4b63d"}
	for in, want := range ok {
		if got, valid := normalizeHex(in); !valid || got != want {
			t.Fatalf("normalizeHex(%q) = %q %v, mau %q", in, got, valid, want)
		}
	}
	for _, bad := range []string{"", "red", "#12345", "#1234567", "#ggg000", "#fff;background:url(x)", "rgb(0,0,0)"} {
		if _, valid := normalizeHex(bad); valid {
			t.Fatalf("%q seharusnya ditolak", bad)
		}
	}
}

func TestReadableTextColorAlwaysAA(t *testing.T) {
	if readableTextColor("#0b5d4b") != "#ffffff" || readableTextColor("#f4b63d") != "#14181f" {
		t.Fatal("pilihan warna teks salah untuk warna merek")
	}
	// Seluruh ruang warna (langkah 17) harus punya teks dengan kontras ≥ 4,5:1
	for r := 0; r <= 255; r += 17 {
		for g := 0; g <= 255; g += 17 {
			for b := 0; b <= 255; b += 17 {
				bg := fmt.Sprintf("#%02x%02x%02x", r, g, b)
				if c := contrastRatio(bg, readableTextColor(bg)); c < 4.5 {
					t.Fatalf("kontras %s hanya %.2f", bg, c)
				}
			}
		}
	}
}

func TestValidateTheme(t *testing.T) {
	th, msg := validateTheme(ThemeInput{
		PrimaryColor: "#0B5D4B", AccentColor: "f4b63d", Layout: "Banner",
		LogoURL: "https://cdn.example.com/logo.png", BannerURL: "",
		Tagline: "  Kopi   lokal   pilihan  ", Instagram: "https://instagram.com/kopi.lokal/?hl=id", TikTok: "@kopi_lokal",
		Website: "https://kopilokal.id",
	})
	if msg != "" {
		t.Fatalf("tema valid ditolak: %s", msg)
	}
	if th.PrimaryColor != "#0b5d4b" || th.AccentColor != "#f4b63d" || th.Layout != "banner" || th.Tagline != "Kopi lokal pilihan" || th.Instagram != "kopi.lokal" || th.TikTok != "kopi_lokal" {
		t.Fatalf("normalisasi salah: %+v", th)
	}
	if th, _ := validateTheme(ThemeInput{}); th.Layout != "classic" {
		t.Fatalf("tata letak bawaan seharusnya classic, dapat %q", th.Layout)
	}
	bad := map[string]ThemeInput{
		"warna berisi CSS":        {PrimaryColor: "#fff;background:url(//evil)"},
		"tata letak asing":        {Layout: "custom-css"},
		"logo javascript:":        {LogoURL: "javascript:alert(1)"},
		"logo http":               {LogoURL: "http://cdn.example.com/a.png"},
		"logo dengan kutip":       {LogoURL: "https://a.com/x.png\" onerror=\"alert(1)"},
		"banner url()":            {BannerURL: "https://a.com/x.png);background:url(evil"},
		"tagline tag HTML":        {Tagline: "<script>alert(1)</script>"},
		"tagline terlalu panjang": {Tagline: string(make([]rune, 121))},
		"instagram URL js":        {Instagram: "javascript:alert(1)"},
		"tiktok spasi":            {TikTok: "kopi lokal"},
		"website http":            {Website: "http://kopi.id"},
		"website js":              {Website: "javascript:alert(1)"},
	}
	for name, in := range bad {
		if in.Tagline == string(make([]rune, 121)) {
			in.Tagline = fmt.Sprintf("%0121d", 0)
		}
		if _, msg := validateTheme(in); msg == "" {
			t.Fatalf("%s seharusnya ditolak", name)
		}
	}
}

func TestPublicThemeBuildsSafeURLs(t *testing.T) {
	th, _ := validateTheme(ThemeInput{PrimaryColor: "#f4b63d", Instagram: "kopi.lokal", TikTok: "kopi_lokal", Website: "https://kopi.id"})
	out := publicTheme(&th)
	if out["on_primary"] != "#14181f" {
		t.Fatalf("warna teks di atas kuning seharusnya gelap, dapat %v", out["on_primary"])
	}
	social := fmt.Sprint(out["social"])
	for _, want := range []string{"https://instagram.com/kopi.lokal", "https://www.tiktok.com/@kopi_lokal", "https://kopi.id"} {
		if !contains(social, want) {
			t.Fatalf("tautan sosial %q tidak ada: %s", want, social)
		}
	}
	if publicTheme(nil) != nil {
		t.Fatal("tanpa tema seharusnya nil")
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && (s == sub || indexOf(s, sub) >= 0))
}
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
