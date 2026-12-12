package wilayah

import "testing"

func TestCitiesComplete(t *testing.T) {
	if len(cities) != 514 || len(provinces) != 38 {
		t.Fatalf("kota %d (harus 514), provinsi %d (harus 38)", len(cities), len(provinces))
	}
	for code, p := range cities {
		if p.Name == "" || p.Province != provinces[code[:2]].Name {
			t.Errorf("%s: %+v tidak cocok dengan provinsinya", code, p)
		}
		if p.Lat < -11.5 || p.Lat > 6.5 || p.Lng < 94 || p.Lng > 142 {
			t.Errorf("%s %s di luar Indonesia: %v, %v", code, p.Name, p.Lat, p.Lng)
		}
	}
}

func TestCityAndShortName(t *testing.T) {
	p, ok := City("33.02")
	if !ok || p.Name != "Kabupaten Banyumas" || p.Province != "Jawa Tengah" || p.ShortName() != "Kab. Banyumas" {
		t.Fatalf("33.02 = %+v", p)
	}
	if p, _ := City("32.73"); p.ShortName() != "Bandung" {
		t.Fatalf("32.73 = %+v", p)
	}
	if _, ok := City("99.99"); ok {
		t.Fatal("kode asing seharusnya tidak ditemukan")
	}
}

func TestFindInText(t *testing.T) {
	for text, want := range map[string]string{
		"Jl. Surabaya 5, Malang":                                           "Kota Malang",
		"Jl. Braga 1, Kab. Bandung 40911":                                  "Kabupaten Bandung",
		"Jl. Melati, Kebokura, Kec. Sumpiuh 53195, Kab. Banyumas":          "Kabupaten Banyumas",
		"Jl. Tebet 1, Kec. Tebet 12810, Kota Jakarta Selatan, DKI Jakarta": "Kota Jakarta Selatan",
		"Dusun Krajan, Jawa Timur":                                         "Jawa Timur",
		"Alamat tanpa kota":                                                "",
	} {
		if p, _ := FindInText(text); p.Name != want {
			t.Errorf("FindInText(%q) = %q, harus %q", text, p.Name, want)
		}
	}
}
