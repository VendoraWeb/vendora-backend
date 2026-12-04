package controller

import (
	"testing"

	"vendora/model"
)

func TestComputeShippingSubsidy(t *testing.T) {
	s := model.Shop{FreeShippingEnabled: true, FreeShippingMinOrder: 100000, FreeShippingMaxSubsidy: 15000}
	cases := []struct {
		name              string
		shop              model.Shop
		goods, ship, want float64
	}{
		{"di atas minimal, ongkir > batas", s, 120000, 18000, 15000},
		{"tepat minimal", s, 100000, 18000, 15000},
		{"ongkir < batas: gratis penuh", s, 150000, 12000, 12000},
		{"di bawah minimal", s, 99999, 18000, 0},
		{"nonaktif", model.Shop{FreeShippingMinOrder: 0, FreeShippingMaxSubsidy: 15000}, 500000, 18000, 0},
		{"tanpa minimal", model.Shop{FreeShippingEnabled: true, FreeShippingMaxSubsidy: 20000}, 1000, 35000, 20000},
		{"batas 0", model.Shop{FreeShippingEnabled: true}, 500000, 18000, 0},
	}
	for _, c := range cases {
		if got := computeShippingSubsidy(c.shop, c.goods, c.ship); got != c.want {
			t.Fatalf("%s: dapat %v, mau %v", c.name, got, c.want)
		}
	}
}

func TestValidateFreeShipping(t *testing.T) {
	if msg := validateFreeShipping(true, 50000, 15000); msg != "" {
		t.Fatalf("pengaturan valid ditolak: %s", msg)
	}
	if msg := validateFreeShipping(false, 0, 0); msg != "" {
		t.Fatalf("mematikan gratis ongkir harus boleh: %s", msg)
	}
	for name, c := range map[string][3]float64{
		"min negatif":      {1, -1, 15000},
		"batas < 1000":     {1, 0, 500},
		"batas > maksimal": {1, 0, freeShippingMaxCap + 1},
	} {
		if validateFreeShipping(c[0] == 1, c[1], c[2]) == "" {
			t.Fatalf("%s seharusnya ditolak", name)
		}
	}
}
