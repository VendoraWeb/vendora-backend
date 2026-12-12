package controller

// ─── Data template Ruko Siap Pakai (Kebaruan 2) ─────────────────────────────
// Satu template per jenis usaha. Jenis usaha = kategori ruko (Shop.Category, dari kuota
// kategori). Barang bawaan memakai nama umum tanpa merek dan tanpa foto: penjual tinggal
// mencentang, mengisi harga & stok, lalu memotret barangnya sendiri.

// TemplateField: satu isian pilihan. Options kosong = isian teks bebas.
type TemplateField struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Options []string `json:"options,omitempty"`
}

// TemplateGroup: kelompok produk dalam satu ruko beserta isiannya sendiri.
type TemplateGroup struct {
	Key    string          `json:"key"`
	Name   string          `json:"name"`
	Fields []TemplateField `json:"fields"`
}

// TemplateItem: barang bawaan yang bisa dicentang penjual.
type TemplateItem struct {
	Name   string            `json:"name"`
	Group  string            `json:"group"`
	Fields map[string]string `json:"fields,omitempty"` // isian awal, mis. {"isi": "1 kg"}
}

// ShopTemplate: paket awal satu jenis usaha.
type ShopTemplate struct {
	Key     string          `json:"key"`
	Name    string          `json:"name"`
	Closing string          `json:"closing"` // kalimat penutup deskripsi
	Groups  []TemplateGroup `json:"groups"`
	Items   []TemplateItem  `json:"items"`
}

var (
	condFashion = []string{"Baru", "Bekas layak pakai"}
	sizeFashion = []string{"S", "M", "L", "XL", "XXL", "All size"}
	fabric      = []string{"Katun", "Linen", "Rayon", "Polyester", "Denim", "Sifon", "Jersey", "Wol"}
	condElec    = []string{"Baru", "Bekas"}
	warranty    = []string{"Tanpa garansi", "Garansi toko 1 bulan", "Garansi toko 3 bulan", "Garansi resmi 1 tahun"}
)

func fashionFields() []TemplateField {
	return []TemplateField{
		{Key: "bahan", Label: "Bahan", Options: fabric},
		{Key: "ukuran", Label: "Ukuran", Options: sizeFashion},
		{Key: "warna", Label: "Warna"},
		{Key: "kondisi", Label: "Kondisi", Options: condFashion},
	}
}

func groceryFields(extra ...TemplateField) []TemplateField {
	return append([]TemplateField{{Key: "merek", Label: "Merek"}, {Key: "isi", Label: "Isi/kemasan"}}, extra...)
}

func elecFields() []TemplateField {
	return []TemplateField{
		{Key: "merek", Label: "Merek"},
		{Key: "tipe", Label: "Tipe"},
		{Key: "garansi", Label: "Garansi", Options: warranty},
		{Key: "kondisi", Label: "Kondisi", Options: condElec},
		{Key: "kelengkapan", Label: "Kelengkapan"},
	}
}

func items(group string, names ...string) []TemplateItem {
	out := make([]TemplateItem, 0, len(names))
	for _, n := range names {
		out = append(out, TemplateItem{Name: n, Group: group})
	}
	return out
}

// sized: barang dengan isi/kemasan bawaan (nama|isi).
func sized(group string, pairs ...[2]string) []TemplateItem {
	out := make([]TemplateItem, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, TemplateItem{Name: p[0], Group: group, Fields: map[string]string{"isi": p[1]}})
	}
	return out
}

func joinItems(lists ...[]TemplateItem) []TemplateItem {
	out := []TemplateItem{}
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

var templateFashion = ShopTemplate{
	Key: "fashion", Name: "Fashion",
	Closing: "Tanyakan detail ukuran lewat chat sebelum memesan.",
	Groups: []TemplateGroup{
		{Key: "atasan", Name: "Atasan", Fields: fashionFields()},
		{Key: "bawahan", Name: "Bawahan", Fields: fashionFields()},
		{Key: "hijab", Name: "Hijab", Fields: fashionFields()},
		{Key: "luaran", Name: "Luaran", Fields: fashionFields()},
	},
	Items: joinItems(
		items("atasan", "Kaos polos lengan pendek", "Kaos polos lengan panjang", "Kemeja lengan pendek", "Kemeja lengan panjang",
			"Kemeja flanel", "Blus wanita", "Tunik", "Kaos oversize", "Polo shirt", "Kaos anak", "Atasan rajut"),
		items("bawahan", "Celana jeans", "Celana chino", "Celana kulot", "Celana jogger", "Celana pendek", "Rok plisket",
			"Rok jeans", "Celana kain kerja", "Legging", "Sarung"),
		items("hijab", "Hijab segi empat", "Pashmina", "Hijab instan", "Bergo", "Ciput", "Hijab sport", "Khimar"),
		items("luaran", "Jaket jeans", "Hoodie", "Cardigan", "Jaket parasut", "Sweater", "Blazer"),
	),
}

var templateSembako = ShopTemplate{
	Key: "sembako", Name: "Sembako dan Warung",
	Closing: "Cek tanggal kedaluwarsa tertera pada kemasan.",
	Groups: []TemplateGroup{
		{Key: "mi", Name: "Mi dan makanan instan", Fields: groceryFields(TemplateField{Key: "rasa", Label: "Rasa"})},
		{Key: "bumbu", Name: "Bumbu dapur", Fields: groceryFields()},
		{Key: "pokok", Name: "Beras, minyak, gula", Fields: groceryFields()},
		{Key: "minuman", Name: "Minuman", Fields: groceryFields(TemplateField{Key: "rasa", Label: "Rasa"})},
		{Key: "snack", Name: "Snack", Fields: groceryFields(TemplateField{Key: "rasa", Label: "Rasa"})},
		{Key: "rumah", Name: "Kebutuhan rumah", Fields: groceryFields(TemplateField{Key: "aroma", Label: "Aroma"})},
	},
	Items: joinItems(
		sized("mi", [2]string{"Mi instan goreng", "1 bungkus"}, [2]string{"Mi instan kuah", "1 bungkus"},
			[2]string{"Mi instan goreng (dus)", "40 bungkus"}, [2]string{"Bihun jagung", "1 bungkus"},
			[2]string{"Sarden kaleng", "155 g"}, [2]string{"Kornet kaleng", "198 g"}),
		sized("bumbu", [2]string{"Kecap manis", "520 ml"}, [2]string{"Saus sambal", "340 ml"}, [2]string{"Garam dapur", "250 g"},
			[2]string{"Penyedap rasa", "250 g"}, [2]string{"Merica bubuk", "1 sachet"}, [2]string{"Bumbu nasi goreng", "1 sachet"},
			[2]string{"Terasi", "1 bungkus"}),
		sized("pokok", [2]string{"Beras premium", "5 kg"}, [2]string{"Beras medium", "5 kg"}, [2]string{"Minyak goreng", "1 liter"},
			[2]string{"Minyak goreng", "2 liter"}, [2]string{"Gula pasir", "1 kg"}, [2]string{"Tepung terigu", "1 kg"},
			[2]string{"Telur ayam", "1 kg"}),
		sized("minuman", [2]string{"Air mineral botol", "600 ml"}, [2]string{"Air mineral galon", "19 liter"},
			[2]string{"Teh celup", "25 kantong"}, [2]string{"Kopi bubuk sachet", "10 sachet"}, [2]string{"Susu kental manis", "370 g"},
			[2]string{"Minuman serbuk rasa jeruk", "10 sachet"}),
		sized("snack", [2]string{"Keripik singkong", "1 bungkus"}, [2]string{"Biskuit kelapa", "1 bungkus"},
			[2]string{"Wafer cokelat", "1 bungkus"}, [2]string{"Kacang goreng", "1 bungkus"}, [2]string{"Permen", "1 bungkus"}),
		sized("rumah", [2]string{"Sabun cuci piring", "780 ml"}, [2]string{"Deterjen bubuk", "800 g"}, [2]string{"Sabun mandi batang", "1 batang"},
			[2]string{"Sampo sachet", "12 sachet"}, [2]string{"Pasta gigi", "190 g"}, [2]string{"Tisu wajah", "1 pak"}),
	),
}

var templateElektronik = ShopTemplate{
	Key: "elektronik", Name: "Elektronik",
	Closing: "Barang dicek sebelum dikirim. Tanyakan kelengkapan lewat chat.",
	Groups: []TemplateGroup{
		{Key: "hp", Name: "HP dan tablet", Fields: elecFields()},
		{Key: "aksesoris", Name: "Aksesoris gadget", Fields: elecFields()},
		{Key: "audio", Name: "Audio", Fields: elecFields()},
		{Key: "komputer", Name: "Komputer", Fields: elecFields()},
		{Key: "rumah", Name: "Elektronik rumah", Fields: elecFields()},
	},
	Items: joinItems(
		items("hp", "HP Android", "Tablet", "HP fitur (non-smartphone)", "Smartwatch", "HP bekas"),
		items("aksesoris", "Charger HP", "Kabel data USB-C", "Kabel data micro USB", "Power bank", "Casing HP",
			"Pelindung layar", "Tongsis", "Holder HP motor", "Kartu memori", "Flashdisk"),
		items("audio", "Earphone kabel", "Earphone nirkabel", "Headphone", "Speaker bluetooth", "Mikrofon clip-on"),
		items("komputer", "Mouse", "Keyboard", "Laptop bekas", "Webcam", "Kipas laptop"),
		items("rumah", "Lampu LED", "Kipas angin", "Rice cooker", "Setrika", "Stop kontak", "Blender"),
	),
}

// templateOther: jenis usaha lain, isian umum agar tidak ada penjual yang terkunci.
var templateOther = ShopTemplate{
	Key: "lainnya", Name: "Lainnya",
	Closing: "Tanyakan detail produk lewat chat sebelum memesan.",
	Groups: []TemplateGroup{{Key: "umum", Name: "Produk umum", Fields: []TemplateField{
		{Key: "ukuran", Label: "Ukuran"},
		{Key: "bahan", Label: "Bahan"},
		{Key: "kondisi", Label: "Kondisi", Options: []string{"Baru", "Bekas"}},
	}}},
	Items: []TemplateItem{},
}

// templateByCategory: kategori ruko → template. Kategori lain memakai templateOther.
var templateByCategory = map[string]*ShopTemplate{
	"fashion":    &templateFashion,
	"makanan":    &templateSembako,
	"elektronik": &templateElektronik,
}
