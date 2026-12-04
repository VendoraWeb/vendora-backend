package model

import "go.mongodb.org/mongo-driver/bson/primitive"

// RentalPlan adalah paket sewa ruko (koleksi rental_plans), acuan pola paket Shopify.
// Dikelola admin. Harga per 30 hari; komisi dipotong saat dana escrow cair.
type RentalPlan struct {
	ID                       primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	Code                     string             `bson:"code" json:"code"` // unik, mis. "basic"
	Name                     string             `bson:"name" json:"name"`
	Description              string             `bson:"description,omitempty" json:"description,omitempty"`
	PricePerMonth            float64            `bson:"price_per_month" json:"price_per_month"` // harga per 30 hari
	MaxProducts              int                `bson:"max_products" json:"max_products"`       // 0 = tanpa batas
	CommissionRate           float64            `bson:"commission_rate" json:"commission_rate"` // mis. 0.025
	Features                 []string           `bson:"features" json:"features"`               // voucher, free_shipping, customization, analytics
	TrialDays                int                `bson:"trial_days" json:"trial_days"`           // hari gratis pada sewa pertama
	FirstRentDiscountPercent int                `bson:"first_rent_discount_percent" json:"first_rent_discount_percent"`
	Active                   bool               `bson:"active" json:"active"`
	IsDefault                bool               `bson:"is_default" json:"is_default"`
	SortOrder                int                `bson:"sort_order" json:"sort_order"`
	CreatedAt                primitive.DateTime `bson:"created_at" json:"created_at"`
}

// PlanTrial mencatat penjual yang sudah memakai uji coba (koleksi plan_trials, owner_id unik).
type PlanTrial struct {
	ID        primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	OwnerID   primitive.ObjectID `bson:"owner_id" json:"owner_id"`
	ShopID    primitive.ObjectID `bson:"shop_id" json:"shop_id"`
	PlanID    primitive.ObjectID `bson:"plan_id" json:"plan_id"`
	CreatedAt primitive.DateTime `bson:"created_at" json:"created_at"`
}
