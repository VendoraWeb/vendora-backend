package model

import "go.mongodb.org/mongo-driver/bson/primitive"

// Address adalah satu alamat di buku alamat pengguna. Kota dan provinsi diisi server dari
// daftar resmi (paket wilayah) berdasarkan CityCode.
type Address struct {
	ID            primitive.ObjectID `bson:"id" json:"id"`
	Label         string             `bson:"label" json:"label"` // Rumah, Kantor, Kos, Lainnya
	RecipientName string             `bson:"recipient_name" json:"recipient_name"`
	Phone         string             `bson:"phone" json:"phone"`
	CityCode      string             `bson:"city_code" json:"city_code"` // kode Kemendagri, mis. 33.02
	Province      string             `bson:"province" json:"province"`
	City          string             `bson:"city" json:"city"`
	District      string             `bson:"district" json:"district"` // kecamatan
	Village       string             `bson:"village" json:"village"`   // desa/kelurahan
	PostalCode    string             `bson:"postal_code" json:"postal_code"`
	Street        string             `bson:"street" json:"street"` // jalan, nomor, RT/RW, blok
	Landmark      string             `bson:"landmark,omitempty" json:"landmark"`
	IsPrimary     bool               `bson:"is_primary" json:"is_primary"`
}
