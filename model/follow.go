package model

import "go.mongodb.org/mongo-driver/bson/primitive"

// Follow mencatat pembeli yang mengikuti ruko (koleksi follows).
// Indeks unik (user_id, shop_id); Shop.FollowerCount diperbarui atomik dengan $inc.
type Follow struct {
	ID        primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	UserID    primitive.ObjectID `bson:"user_id" json:"user_id"`
	ShopID    primitive.ObjectID `bson:"shop_id" json:"shop_id"`
	CreatedAt primitive.DateTime `bson:"created_at" json:"created_at"`
}
