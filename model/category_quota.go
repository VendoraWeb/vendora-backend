package model

import "go.mongodb.org/mongo-driver/bson/primitive"

// CategoryQuota: kuota ruko per kategori (koleksi category_quotas, category unik).
// Kategori tanpa dokumen = tanpa batas dan harga normal.
type CategoryQuota struct {
	Category     string             `bson:"category" json:"category"`
	TotalSlots   int                `bson:"total_slots" json:"total_slots"`     // 0 = tanpa batas
	PremiumSlots int                `bson:"premium_slots" json:"premium_slots"` // cadangan Toko Terpercaya, <= total_slots
	UpdatedAt    primitive.DateTime `bson:"updated_at" json:"updated_at"`
	UpdatedBy    primitive.ObjectID `bson:"updated_by,omitempty" json:"updated_by,omitempty"`
}

// CategoryWaitlist: antrean penjual untuk kategori yang penuh (category + user_id unik).
type CategoryWaitlist struct {
	ID        primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	Category  string             `bson:"category" json:"category"`
	UserID    primitive.ObjectID `bson:"user_id" json:"user_id"`
	CreatedAt primitive.DateTime `bson:"created_at" json:"created_at"`
}
