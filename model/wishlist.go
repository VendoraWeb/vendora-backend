package model

import "go.mongodb.org/mongo-driver/bson/primitive"

// Wishlist adalah produk yang disimpan pembeli (koleksi wishlists).
// Indeks unik (user_id, product_id) mencegah data ganda saat tombol diklik berulang.
type Wishlist struct {
	ID        primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	UserID    primitive.ObjectID `bson:"user_id" json:"user_id"`
	ProductID primitive.ObjectID `bson:"product_id" json:"product_id"`
	CreatedAt primitive.DateTime `bson:"created_at" json:"created_at"`
}
