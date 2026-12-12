// Package wilayah menyimpan daftar resmi provinsi dan kota/kabupaten Indonesia beserta
// titik koordinatnya. Nama kota di alamat selalu diambil dari sini, bukan dari kiriman klien.
package wilayah

import "strings"

// Place: Name = nama kota/kabupaten (atau provinsi), Province = nama provinsinya.
type Place struct {
	Name     string
	Province string
	Lat      float64
	Lng      float64
}

// City mencari kota/kabupaten dari kode Kemendagri, mis. "33.02" = Kabupaten Banyumas.
func City(code string) (Place, bool) {
	p, ok := cities[code]
	return p, ok
}

// ShortName: "Kota Bandung" → "Bandung", "Kabupaten Banyumas" → "Kab. Banyumas".
func (p Place) ShortName() string {
	if strings.HasPrefix(p.Name, "Kabupaten ") {
		return "Kab. " + strings.TrimPrefix(p.Name, "Kabupaten ")
	}
	return strings.TrimPrefix(p.Name, "Kota ")
}

// FindInText mencari kota (atau, bila tidak ada, provinsi) yang tertulis sebagai salah satu
// bagian alamat di antara koma, dari belakang. "Jl. Surabaya 5, Kota Malang" → Malang.
func FindInText(address string) (Place, bool) {
	parts := strings.Split(address, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		if p, ok := cityByName[cleanPart(parts[i])]; ok {
			return p, true
		}
	}
	for i := len(parts) - 1; i >= 0; i-- {
		name := cleanPart(parts[i])
		for _, p := range provinces {
			if strings.ToLower(p.Name) == name {
				return p, true
			}
		}
	}
	return Place{}, false
}

// cleanPart merapikan satu bagian alamat: huruf kecil, tanpa angka kode pos, "kab." → "kabupaten".
func cleanPart(s string) string {
	words := []string{}
	for _, w := range strings.Fields(strings.ToLower(s)) {
		w = strings.Trim(w, ".()")
		if w == "" || strings.Trim(w, "0123456789") == "" {
			continue
		}
		if w == "kab" {
			w = "kabupaten"
		}
		words = append(words, w)
	}
	return strings.Join(words, " ")
}

// cityByName: nama lengkap dan nama tanpa awalan. Bila kota dan kabupaten bernama sama, kota menang.
var cityByName = func() map[string]Place {
	out := map[string]Place{}
	for _, p := range cities {
		full := strings.ToLower(p.Name)
		out[full] = p
		base := strings.TrimPrefix(strings.TrimPrefix(full, "kota "), "kabupaten ")
		if _, taken := out[base]; !taken || strings.HasPrefix(full, "kota ") {
			out[base] = p
		}
	}
	return out
}()
