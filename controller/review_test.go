package controller

import (
	"strings"
	"testing"
)

func TestValidateReviewInput(t *testing.T) {
	for _, r := range []int{0, -1, 6} {
		if _, _, msg := validateReviewInput(r, "", nil); msg == "" {
			t.Fatalf("rating %d seharusnya ditolak", r)
		}
	}
	if _, _, msg := validateReviewInput(5, strings.Repeat("a", reviewMaxComment+1), nil); msg == "" {
		t.Fatal("komentar terlalu panjang seharusnya ditolak")
	}
	comment, imgs, msg := validateReviewInput(4, "  Barang bagus  ", []string{
		"javascript:alert(1)", "https://a.id/1.jpg", "https://a.id/2.jpg\"><script>", "http://a.id/3.jpg", "https://a.id/4.jpg", "https://a.id/5.jpg",
	})
	if msg != "" || comment != "Barang bagus" {
		t.Fatalf("input valid ditolak: %q %q", msg, comment)
	}
	if len(imgs) != reviewMaxImages || imgs[0] != "https://a.id/1.jpg" || imgs[1] != "http://a.id/3.jpg" {
		t.Fatalf("foto tidak disaring dengan benar: %v", imgs)
	}
}

func TestSummarizeRatings(t *testing.T) {
	s := summarizeRatings(nil)
	if s.Count != 0 || s.Avg != 0 {
		t.Fatalf("tanpa ulasan: %+v", s)
	}
	s = summarizeRatings([]int{5, 4, 4, 2, 9, 0})
	if s.Count != 4 || s.Avg != 3.75 {
		t.Fatalf("rata-rata salah: %+v", s)
	}
	if s.Distribution[4] != 2 || s.Distribution[5] != 1 || s.Distribution[2] != 1 || s.Distribution[1] != 0 {
		t.Fatalf("sebaran bintang salah: %+v", s.Distribution)
	}
	if got := summarizeRatings([]int{5, 4, 4}).Avg; got != 4.33 {
		t.Fatalf("pembulatan 2 desimal: dapat %v", got)
	}
}

func TestMaskReviewerName(t *testing.T) {
	cases := map[string]string{"": "Pembeli", "Al": "A***", "Budi Santoso": "B***o", " Siti ": "S***i"}
	for in, want := range cases {
		if got := maskReviewerName(in); got != want {
			t.Fatalf("maskReviewerName(%q) = %q, mau %q", in, got, want)
		}
	}
}
