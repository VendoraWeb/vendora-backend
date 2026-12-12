package controller

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"vendora/helper"
	"vendora/model"
	"vendora/wilayah"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ─── Buku alamat ─────────────────────────────────────────────────────────────
// Setiap akun punya maksimal MaxAddresses alamat dan tepat satu alamat utama. Alamat utama
// juga disimpan sebagai satu kalimat di user.address, dipakai "Dikirim dari" di halaman toko.

const MaxAddresses = 5

var addressLabels = []string{"Rumah", "Kantor", "Kos", "Lainnya"}

var postalCodeRe = regexp.MustCompile(`^[1-9][0-9]{4}$`)

// AddressReq adalah isian formulir alamat. Nama kota/provinsi tidak diterima dari klien.
type AddressReq struct {
	Label         string `json:"label"`
	RecipientName string `json:"recipient_name"`
	Phone         string `json:"phone"`
	CityCode      string `json:"city_code"`
	District      string `json:"district"`
	Village       string `json:"village"`
	PostalCode    string `json:"postal_code"`
	Street        string `json:"street"`
	Landmark      string `json:"landmark"`
	IsPrimary     bool   `json:"is_primary"`
}

// buildAddress memeriksa dan merapikan isian. msg kosong = valid.
func buildAddress(req AddressReq) (a model.Address, msg string) {
	tidy := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	between := func(s string, min, max int) bool { n := len([]rune(s)); return n >= min && n <= max }

	a = model.Address{
		Label: "Lainnya", RecipientName: tidy(req.RecipientName), Phone: tidy(req.Phone),
		CityCode: strings.TrimSpace(req.CityCode), District: tidy(req.District), Village: tidy(req.Village),
		PostalCode: strings.TrimSpace(req.PostalCode), Street: strings.Trim(tidy(req.Street), " ,"), Landmark: tidy(req.Landmark),
		IsPrimary: req.IsPrimary,
	}
	for _, l := range addressLabels {
		if strings.EqualFold(l, strings.TrimSpace(req.Label)) {
			a.Label = l
		}
	}
	city, ok := wilayah.City(a.CityCode)
	a.City, a.Province = city.Name, city.Province

	switch {
	case !between(a.RecipientName, 2, 60):
		return a, "Nama penerima 2–60 karakter"
	case helper.NormalizePhone(a.Phone) == "":
		return a, "Nomor HP penerima belum benar. Contoh: 0812 3456 7890"
	case !ok:
		return a, "Pilih provinsi dan kota/kabupaten dari daftar"
	case !between(a.District, 2, 60):
		return a, "Pilih kecamatan"
	case !between(a.Village, 2, 60):
		return a, "Pilih desa/kelurahan"
	case !postalCodeRe.MatchString(a.PostalCode):
		return a, "Kode pos harus 5 angka"
	case !between(a.Street, 5, 200):
		return a, "Isi alamat lengkap 5–200 karakter: jalan, nomor rumah, RT/RW"
	case !between(a.Landmark, 0, 100):
		return a, "Patokan maksimal 100 karakter"
	}
	return a, ""
}

// composeAddress menyusun satu kalimat alamat. Urutannya penting: dua bagian terakhir harus
// kota dan provinsi, karena hanya itu yang ditampilkan ke publik (lihat shipFrom).
func composeAddress(a model.Address) string {
	street := a.Street
	if a.Landmark != "" {
		street += " (patokan: " + a.Landmark + ")"
	}
	return strings.Join([]string{street, a.Village, "Kec. " + a.District + " " + a.PostalCode, a.City, a.Province}, ", ")
}

// addressDestination adalah titik tujuan di peta: pusat kota dari alamat yang dipilih.
func addressDestination(a model.Address) model.GeoLocation {
	city, ok := wilayah.City(a.CityCode)
	if !ok {
		return inferDestinationCoords(composeAddress(a))
	}
	return placeDestination(city)
}

func placeDestination(p wilayah.Place) model.GeoLocation {
	return model.GeoLocation{Label: "Alamat Pembeli (" + p.ShortName() + ")", City: p.ShortName(), Lat: p.Lat, Lng: p.Lng}
}

func findAddress(list []model.Address, id primitive.ObjectID) int {
	for i := range list {
		if list[i].ID == id {
			return i
		}
	}
	return -1
}

// withPrimary menjadikan alamat id satu-satunya alamat utama. Bila id tidak ada di daftar,
// alamat utama yang lama dipertahankan, atau alamat pertama yang dipakai.
func withPrimary(list []model.Address, id primitive.ObjectID) []model.Address {
	pick := findAddress(list, id)
	for i := range list {
		if pick < 0 && list[i].IsPrimary {
			pick = i
		}
	}
	if pick < 0 {
		pick = 0
	}
	for i := range list {
		list[i].IsPrimary = i == pick
	}
	return list
}

// primaryAddressText adalah isi user.address untuk buku alamat ini.
func primaryAddressText(list []model.Address) string {
	for _, a := range list {
		if a.IsPrimary {
			return composeAddress(a)
		}
	}
	return ""
}

// errAddress adalah penolakan yang pesannya boleh ditampilkan ke pengguna.
type errAddress struct {
	status int
	msg    string
}

func (e errAddress) Error() string { return e.msg }

var errAddressNotFound = errAddress{fiber.StatusNotFound, "Alamat tidak ditemukan"}

func addAddress(list []model.Address, a model.Address) ([]model.Address, error) {
	if len(list) >= MaxAddresses {
		return nil, errAddress{fiber.StatusConflict, "Maksimal 5 alamat. Hapus salah satu dulu."}
	}
	return pickPrimary(append(list, a), a), nil
}

func replaceAddress(list []model.Address, a model.Address) ([]model.Address, error) {
	i := findAddress(list, a.ID)
	if i < 0 {
		return nil, errAddressNotFound
	}
	a.IsPrimary = a.IsPrimary || list[i].IsPrimary // alamat utama hanya bisa diganti, tidak dilepas
	list[i] = a
	return pickPrimary(list, a), nil
}

func removeAddress(list []model.Address, id primitive.ObjectID) ([]model.Address, error) {
	i := findAddress(list, id)
	if i < 0 {
		return nil, errAddressNotFound
	}
	return withPrimary(append(list[:i:i], list[i+1:]...), primitive.NilObjectID), nil
}

func makePrimary(list []model.Address, id primitive.ObjectID) ([]model.Address, error) {
	if findAddress(list, id) < 0 {
		return nil, errAddressNotFound
	}
	return withPrimary(list, id), nil
}

func pickPrimary(list []model.Address, a model.Address) []model.Address {
	if a.IsPrimary {
		return withPrimary(list, a.ID)
	}
	return withPrimary(list, primitive.NilObjectID)
}

// changeAddresses membaca daftar, menerapkan change, lalu menyimpan. address_rev mencegah dua
// permintaan bersamaan saling menimpa (mis. batas 5 alamat terlewati).
func changeAddresses(userID primitive.ObjectID, change func([]model.Address) ([]model.Address, error)) ([]model.Address, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for try := 0; try < 5; try++ {
		var u model.User
		if err := usersCol().FindOne(ctx, bson.M{"_id": userID}).Decode(&u); err != nil {
			return nil, err
		}
		list, err := change(u.Addresses)
		if err != nil {
			return nil, err
		}
		filter := bson.M{"_id": userID, "address_rev": u.AddressRev}
		if u.AddressRev == 0 {
			filter["address_rev"] = bson.M{"$in": bson.A{0, nil}} // akun lama belum punya field ini
		}
		res, err := usersCol().UpdateOne(ctx, filter, bson.M{
			"$set": bson.M{"addresses": list, "address": primaryAddressText(list)},
			"$inc": bson.M{"address_rev": 1},
		})
		if err != nil {
			return nil, err
		}
		if res.MatchedCount == 1 {
			return list, nil
		}
	}
	return nil, errAddress{fiber.StatusConflict, "Alamat sedang diubah di perangkat lain. Coba lagi."}
}

func addressResponse(c *fiber.Ctx, status int, msg string, list []model.Address, err error) error {
	var reject errAddress
	switch {
	case errors.As(err, &reject):
		return helper.ErrorResponse(c, reject.status, reject.msg)
	case err != nil:
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyimpan alamat")
	}
	if list == nil {
		list = []model.Address{}
	}
	return helper.SuccessResponse(c, status, msg, fiber.Map{
		"addresses": list, "address": primaryAddressText(list), "max": MaxAddresses,
	})
}

// GET /api/user/addresses
func ListAddresses(c *fiber.Ctx) error {
	u := currentUser(c)
	if len(u.Addresses) == 0 {
		// Alamat lama (satu kotak teks) tidak dihapus: dikirim agar bisa dilengkapi di formulir.
		return helper.SuccessResponse(c, fiber.StatusOK, "Buku alamat", fiber.Map{
			"addresses": []model.Address{}, "address": u.Address, "max": MaxAddresses,
		})
	}
	return addressResponse(c, fiber.StatusOK, "Buku alamat", u.Addresses, nil)
}

// POST /api/user/addresses
func CreateAddress(c *fiber.Ctx) error { return saveAddress(c, primitive.NewObjectID(), addAddress) }

// PUT /api/user/addresses/:id
func UpdateAddress(c *fiber.Ctx) error {
	id, err := primitive.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return addressResponse(c, 0, "", nil, errAddressNotFound)
	}
	return saveAddress(c, id, replaceAddress)
}

func saveAddress(c *fiber.Ctx, id primitive.ObjectID, put func([]model.Address, model.Address) ([]model.Address, error)) error {
	var req AddressReq
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Data alamat tidak valid")
	}
	a, msg := buildAddress(req)
	if msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	a.ID = id
	list, err := changeAddresses(currentUser(c).ID, func(l []model.Address) ([]model.Address, error) { return put(l, a) })
	status := fiber.StatusOK
	if c.Method() == fiber.MethodPost {
		status = fiber.StatusCreated
	}
	return addressResponse(c, status, "Alamat disimpan", list, err)
}

// PUT /api/user/addresses/:id/primary
func SetPrimaryAddress(c *fiber.Ctx) error {
	return editAddress(c, "Alamat utama diganti", makePrimary)
}

// DELETE /api/user/addresses/:id
func DeleteAddress(c *fiber.Ctx) error { return editAddress(c, "Alamat dihapus", removeAddress) }

func editAddress(c *fiber.Ctx, msg string, edit func([]model.Address, primitive.ObjectID) ([]model.Address, error)) error {
	id, err := primitive.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return addressResponse(c, 0, "", nil, errAddressNotFound)
	}
	list, err := changeAddresses(currentUser(c).ID, func(l []model.Address) ([]model.Address, error) { return edit(l, id) })
	return addressResponse(c, fiber.StatusOK, msg, list, err)
}

// checkoutAddress menentukan alamat tujuan pesanan: alamat tersimpan (address_id), alamat sekali
// pakai (address), atau teks bebas (shipping_address) dari klien lama. msg kosong = valid.
func checkoutAddress(req CheckoutReq, saved []model.Address) (name, phone, text string, dest model.GeoLocation, msg string) {
	var a model.Address
	switch {
	case strings.TrimSpace(req.AddressID) != "":
		id, _ := primitive.ObjectIDFromHex(strings.TrimSpace(req.AddressID))
		i := findAddress(saved, id)
		if i < 0 {
			return "", "", "", dest, "Alamat tidak ditemukan. Pilih alamat lain."
		}
		a = saved[i]
	case req.Address != nil:
		if a, msg = buildAddress(*req.Address); msg != "" {
			return "", "", "", dest, msg
		}
	default:
		name, text = strings.TrimSpace(req.RecipientName), strings.TrimSpace(req.ShippingAddress)
		if name == "" || len([]rune(text)) < 10 {
			return "", "", "", dest, "Lengkapi nama penerima dan alamat pengiriman"
		}
		return name, "", text, inferDestinationCoords(text), ""
	}
	return a.RecipientName, a.Phone, composeAddress(a), addressDestination(a), ""
}

// maskRecipientPhone menyamarkan nomor penerima untuk admin; pesanan lama tidak punya nomor.
func maskRecipientPhone(phone string) string {
	if phone == "" {
		return ""
	}
	return helper.MaskPhone(helper.NormalizePhone(phone))
}
