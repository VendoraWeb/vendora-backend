package model

import "go.mongodb.org/mongo-driver/bson/primitive"

// Voucher adalah kode diskon milik satu ruko (koleksi vouchers). Diskon ditanggung penjual:
// dipotong dari pendapatan ruko, bukan dari komisi platform.
type Voucher struct {
	ID            primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	ShopID        primitive.ObjectID `bson:"shop_id" json:"shop_id"`
	Code          string             `bson:"code" json:"code"`                                     // huruf besar, unik per ruko
	Type          string             `bson:"type" json:"type"`                                     // percent | fixed
	Value         float64            `bson:"value" json:"value"`                                   // persen (1–90) atau rupiah
	MaxDiscount   float64            `bson:"max_discount,omitempty" json:"max_discount,omitempty"` // batas rupiah untuk tipe percent
	MinSpend      float64            `bson:"min_spend" json:"min_spend"`                           // minimal subtotal barang dari ruko ini
	Quota         int                `bson:"quota" json:"quota"`                                   // total pemakaian
	UsedCount     int                `bson:"used_count" json:"used_count"`
	PerBuyerLimit int                `bson:"per_buyer_limit" json:"per_buyer_limit"`
	StartsAt      primitive.DateTime `bson:"starts_at" json:"starts_at"`
	EndsAt        primitive.DateTime `bson:"ends_at" json:"ends_at"`
	Active        bool               `bson:"active" json:"active"`
	CreatedAt     primitive.DateTime `bson:"created_at" json:"created_at"`
}

// VoucherUsage mencatat satu pemakaian voucher (koleksi voucher_usages). Slot 1..PerBuyerLimit
// dengan indeks unik (voucher_id, buyer_id, slot) membuat batas per pembeli tetap atomik.
type VoucherUsage struct {
	ID            primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	VoucherID     primitive.ObjectID `bson:"voucher_id" json:"voucher_id"`
	ShopID        primitive.ObjectID `bson:"shop_id" json:"shop_id"`
	BuyerID       primitive.ObjectID `bson:"buyer_id" json:"buyer_id"`
	Slot          int                `bson:"slot" json:"slot"`
	TransactionID primitive.ObjectID `bson:"transaction_id,omitempty" json:"transaction_id,omitempty"`
	Discount      float64            `bson:"discount" json:"discount"`
	CreatedAt     primitive.DateTime `bson:"created_at" json:"created_at"`
}
