package controller

import (
	"testing"
	"time"

	"vendora/model"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestProductUnavailableReason(t *testing.T) {
	active := &model.Shop{Status: "active", RentalExpires: primitive.NewDateTimeFromTime(time.Now().Add(24 * time.Hour))}
	expired := &model.Shop{Status: "active", RentalExpires: primitive.NewDateTimeFromTime(time.Now().Add(-time.Hour))}
	ok := &model.Product{Stock: 3}
	if r := productUnavailableReason(ok, active); r != "" {
		t.Fatalf("produk tersedia ditandai tidak tersedia: %q", r)
	}
	cases := map[string]struct {
		p *model.Product
		s *model.Shop
	}{
		"produk dihapus":    {nil, active},
		"disembunyikan":     {&model.Product{Stock: 3, Hidden: true}, active},
		"toko hilang":       {ok, nil},
		"sewa habis":        {ok, expired},
		"toko ditangguhkan": {ok, &model.Shop{Status: "suspended", RentalExpires: active.RentalExpires}},
		"stok habis":        {&model.Product{Stock: 0}, active},
	}
	for name, c := range cases {
		if productUnavailableReason(c.p, c.s) == "" {
			t.Fatalf("%s seharusnya tidak tersedia", name)
		}
	}
}
