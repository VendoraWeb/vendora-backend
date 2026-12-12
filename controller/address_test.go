package controller

import (
	"errors"
	"strings"
	"testing"

	"vendora/model"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func sampleAddressReq() AddressReq {
	return AddressReq{
		Label: "rumah", RecipientName: " Siti   Aminah ", Phone: "0812 3456 7890", CityCode: "33.02",
		District: "Sumpiuh", Village: "Kebokura", PostalCode: "53195", Street: "Jl. Melati No. 5, RT 02/RW 03,", Landmark: "dekat masjid, pagar hijau",
	}
}

func TestBuildAddress(t *testing.T) {
	a, msg := buildAddress(sampleAddressReq())
	if msg != "" {
		t.Fatalf("alamat benar ditolak: %s", msg)
	}
	if a.Label != "Rumah" || a.RecipientName != "Siti Aminah" || a.City != "Kabupaten Banyumas" || a.Province != "Jawa Tengah" || a.Street != "Jl. Melati No. 5, RT 02/RW 03" {
		t.Fatalf("hasil tidak rapi: %+v", a)
	}

	for name, change := range map[string]func(*AddressReq){
		"Nama":      func(r *AddressReq) { r.RecipientName = "A" },
		"HP":        func(r *AddressReq) { r.Phone = "123" },
		"kota":      func(r *AddressReq) { r.CityCode = "99.99" },
		"kecamatan": func(r *AddressReq) { r.District = " " },
		"desa":      func(r *AddressReq) { r.Village = "" },
		"Kode pos":  func(r *AddressReq) { r.PostalCode = "5319" },
		"lengkap":   func(r *AddressReq) { r.Street = "Jl" },
		"Patokan":   func(r *AddressReq) { r.Landmark = strings.Repeat("x", 101) },
	} {
		r := sampleAddressReq()
		change(&r)
		if _, msg := buildAddress(r); !strings.Contains(msg, name) {
			t.Errorf("%s salah: pesan = %q", name, msg)
		}
	}
	r := sampleAddressReq()
	r.Label = "<b>aneh</b>"
	if a, _ := buildAddress(r); a.Label != "Lainnya" {
		t.Errorf("label asing = %q, harus Lainnya", a.Label)
	}
}

// Publik hanya boleh melihat kota dan provinsi, walau jalan dan patokan berisi koma.
func TestComposeAddressKeepsShipFromPrivate(t *testing.T) {
	a, _ := buildAddress(sampleAddressReq())
	text := composeAddress(a)
	want := "Jl. Melati No. 5, RT 02/RW 03 (patokan: dekat masjid, pagar hijau), Kebokura, Kec. Sumpiuh 53195, Kabupaten Banyumas, Jawa Tengah"
	if text != want {
		t.Fatalf("composeAddress = %q", text)
	}
	if got := shipFrom(text); got != "Kabupaten Banyumas, Jawa Tengah" {
		t.Fatalf("shipFrom membocorkan alamat: %q", got)
	}
}

func TestAddressDestinationFollowsCity(t *testing.T) {
	a, _ := buildAddress(sampleAddressReq())
	d := addressDestination(a)
	if d.City != "Kab. Banyumas" || d.Lat > -7 || d.Lat < -8 {
		t.Fatalf("tujuan = %+v", d)
	}
	if got := inferDestinationCoords(composeAddress(a)); got != d {
		t.Fatalf("tebakan dari teks %+v, harus %+v", got, d)
	}
	a.CityCode = ""
	if got := addressDestination(a); got != d {
		t.Fatalf("tanpa kode kota = %+v", got)
	}
}

func primaries(list []model.Address) (n int, label string) {
	for _, a := range list {
		if a.IsPrimary {
			n, label = n+1, a.Street
		}
	}
	return
}

func TestAddressBookRules(t *testing.T) {
	item := func(street string, primary bool) model.Address {
		return model.Address{ID: primitive.NewObjectID(), Street: street, IsPrimary: primary}
	}
	check := func(step string, list []model.Address, err error, size int, primary string) {
		t.Helper()
		n, got := primaries(list)
		if err != nil || len(list) != size || n != 1 || got != primary {
			t.Fatalf("%s: err=%v jumlah=%d utama=%d (%s), harus %d alamat dengan utama %s", step, err, len(list), n, got, size, primary)
		}
	}
	a, b, c := item("A", false), item("B", false), item("C", true)

	list, err := addAddress(nil, a)
	check("alamat pertama otomatis utama", list, err, 1, "A")
	list, err = addAddress(list, b)
	check("alamat kedua tidak menggeser", list, err, 2, "A")
	list, err = addAddress(list, c)
	check("alamat baru sebagai utama", list, err, 3, "C")
	list, err = makePrimary(list, b.ID)
	check("ganti utama", list, err, 3, "B")
	b.Street = "B2"
	list, err = replaceAddress(list, b)
	check("ubah tidak melepas utama", list, err, 3, "B2")
	list, err = removeAddress(list, b.ID)
	check("hapus utama pindah ke yang pertama", list, err, 2, "A")

	for _, street := range []string{"D", "E", "F"} {
		list, err = addAddress(list, item(street, false))
		check("tambah "+street, list, err, len(list), "A")
	}
	if _, err = addAddress(list, item("G", false)); err == nil {
		t.Fatal("alamat keenam seharusnya ditolak")
	}
	if _, err = removeAddress(list, b.ID); !errors.Is(err, errAddressNotFound) {
		t.Fatalf("hapus alamat yang tidak ada: %v", err)
	}
	if _, err = makePrimary(list, b.ID); !errors.Is(err, errAddressNotFound) {
		t.Fatalf("utama yang tidak ada: %v", err)
	}
	if _, err = replaceAddress(list, b); !errors.Is(err, errAddressNotFound) {
		t.Fatalf("ubah yang tidak ada: %v", err)
	}
	if list, _ = removeAddress([]model.Address{a}, a.ID); len(list) != 0 || primaryAddressText(list) != "" {
		t.Fatalf("buku alamat kosong: %+v", list)
	}
}

func TestCheckoutAddress(t *testing.T) {
	saved, _ := buildAddress(sampleAddressReq())
	saved.ID = primitive.NewObjectID()
	book := []model.Address{saved}

	name, phone, text, dest, msg := checkoutAddress(CheckoutReq{AddressID: saved.ID.Hex(), ShippingAddress: "diabaikan saja"}, book)
	if msg != "" || name != "Siti Aminah" || phone != "0812 3456 7890" || text != composeAddress(saved) || dest.City != "Kab. Banyumas" {
		t.Fatalf("alamat tersimpan: %q %q %q %+v %q", name, phone, text, dest, msg)
	}
	for _, id := range []string{primitive.NewObjectID().Hex(), "bukan-id"} {
		if _, _, _, _, msg = checkoutAddress(CheckoutReq{AddressID: id}, book); msg == "" {
			t.Fatalf("alamat %s seharusnya ditolak", id)
		}
	}
	once := sampleAddressReq()
	once.CityCode = "35.78"
	if _, _, text, dest, msg = checkoutAddress(CheckoutReq{Address: &once}, nil); msg != "" || dest.City != "Surabaya" || !strings.HasSuffix(text, "Kota Surabaya, Jawa Timur") {
		t.Fatalf("alamat sekali pakai: %q %+v %q", text, dest, msg)
	}
	once.Phone = ""
	if _, _, _, _, msg = checkoutAddress(CheckoutReq{Address: &once}, nil); msg == "" {
		t.Fatal("alamat sekali pakai tanpa HP seharusnya ditolak")
	}
	if name, _, _, dest, msg = checkoutAddress(CheckoutReq{RecipientName: " Budi ", ShippingAddress: "Jl. Braga No 1, Bandung"}, nil); msg != "" || name != "Budi" || dest.City != "Bandung" {
		t.Fatalf("teks bebas: %q %+v %q", name, dest, msg)
	}
	if _, _, _, _, msg = checkoutAddress(CheckoutReq{RecipientName: "Budi", ShippingAddress: "pendek"}, nil); msg == "" {
		t.Fatal("teks pendek seharusnya ditolak")
	}
}

func TestMaskRecipientPhone(t *testing.T) {
	if maskRecipientPhone("") != "" || strings.Contains(maskRecipientPhone("081234567890"), "4567") {
		t.Fatal("nomor penerima tidak disamarkan dengan benar")
	}
}
