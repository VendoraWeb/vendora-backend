package model

import "go.mongodb.org/mongo-driver/bson/primitive"

// Review adalah ulasan pembeli atas satu produk dari satu transaksi yang sudah selesai
// (koleksi reviews). Satu ulasan per produk per transaksi (indeks unik).
type Review struct {
	ID            primitive.ObjectID  `bson:"_id,omitempty" json:"id,omitempty"`
	ProductID     primitive.ObjectID  `bson:"product_id" json:"product_id"`
	ShopID        primitive.ObjectID  `bson:"shop_id" json:"shop_id"`
	TransactionID primitive.ObjectID  `bson:"transaction_id" json:"transaction_id"`
	BuyerID       primitive.ObjectID  `bson:"buyer_id" json:"buyer_id"`
	BuyerName     string              `bson:"buyer_name" json:"buyer_name"`               // disamarkan saat ditampilkan ke publik
	Variant       string              `bson:"variant,omitempty" json:"variant,omitempty"` // variasi yang dibeli, mis. "Hitam"
	Rating        int                 `bson:"rating" json:"rating"`                       // 1 sampai 5
	Comment       string              `bson:"comment,omitempty" json:"comment,omitempty"`
	Images        []string            `bson:"images,omitempty" json:"images,omitempty"` // URL foto (https), maksimal 3
	SellerReply   string              `bson:"seller_reply,omitempty" json:"seller_reply,omitempty"`
	SellerReplyAt *primitive.DateTime `bson:"seller_reply_at,omitempty" json:"seller_reply_at,omitempty"`
	Hidden        bool                `bson:"hidden,omitempty" json:"hidden,omitempty"` // disembunyikan admin (moderasi)
	HiddenReason  string              `bson:"hidden_reason,omitempty" json:"hidden_reason,omitempty"`
	CreatedAt     primitive.DateTime  `bson:"created_at" json:"created_at"`
}
