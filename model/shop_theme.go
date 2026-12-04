package model

import "go.mongodb.org/mongo-driver/bson/primitive"

// ShopTheme adalah tampilan ruko yang diatur penjual (acuan: tema Shopify, versi sederhana).
// Hanya nilai terkontrol: warna hex, preset tata letak, URL gambar https, dan handle sosial.
// Tidak ada CSS/HTML bebas dari penjual.
type ShopTheme struct {
	PrimaryColor string              `bson:"primary_color,omitempty" json:"primary_color,omitempty"` // #rrggbb
	AccentColor  string              `bson:"accent_color,omitempty" json:"accent_color,omitempty"`   // #rrggbb
	Layout       string              `bson:"layout,omitempty" json:"layout,omitempty"`               // classic | banner | minimal
	LogoURL      string              `bson:"logo_url,omitempty" json:"logo_url,omitempty"`
	BannerURL    string              `bson:"banner_url,omitempty" json:"banner_url,omitempty"`
	Tagline      string              `bson:"tagline,omitempty" json:"tagline,omitempty"`
	Instagram    string              `bson:"instagram,omitempty" json:"instagram,omitempty"` // handle tanpa @
	TikTok       string              `bson:"tiktok,omitempty" json:"tiktok,omitempty"`       // handle tanpa @
	Website      string              `bson:"website,omitempty" json:"website,omitempty"`     // https://...
	UpdatedAt    *primitive.DateTime `bson:"updated_at,omitempty" json:"updated_at,omitempty"`
}
