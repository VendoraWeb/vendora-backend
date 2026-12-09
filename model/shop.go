package model

import "go.mongodb.org/mongo-driver/bson/primitive"

type Shop struct {
	ID             primitive.ObjectID  `bson:"_id,omitempty" json:"id,omitempty"`
	Name           string              `bson:"name" json:"name"`
	Description    string              `bson:"description" json:"description"`
	OwnerID        primitive.ObjectID  `bson:"owner_id" json:"owner_id"`         // References User (role: seller)
	Status         string              `bson:"status" json:"status"`             // pending (menunggu verifikasi admin), active, suspended
	RentalPrice    float64             `bson:"rental_price" json:"rental_price"` // total sewa yang sudah dibayarkan
	RentalExpires  primitive.DateTime  `bson:"rental_expires" json:"rental_expires"`
	Balance        float64             `bson:"balance" json:"balance"`                                     // Saldo aktif penjual (sudah cair dari Escrow & dipotong pajak)
	EscrowBalance  float64             `bson:"escrow_balance" json:"escrow_balance"`                       // Saldo tertahan di Escrow sampai pembeli terima barang
	TotalWithdrawn float64             `bson:"total_withdrawn,omitempty" json:"total_withdrawn,omitempty"` // Total dana yang sudah dicairkan ke rekening penjual
	City           string              `bson:"city,omitempty" json:"city,omitempty"`                       // Kota asal pengiriman ruko (mis. "Jakarta Pusat")
	Lat            float64             `bson:"lat,omitempty" json:"lat,omitempty"`                         // Koordinat peta asal toko
	Lng            float64             `bson:"lng,omitempty" json:"lng,omitempty"`
	ApprovedAt     *primitive.DateTime `bson:"approved_at,omitempty" json:"approved_at,omitempty"`
	RatingAvg      float64             `bson:"rating_avg,omitempty" json:"rating_avg,omitempty"`     // rata-rata semua ulasan produk ruko ini (turunan)
	RatingCount    int                 `bson:"rating_count,omitempty" json:"rating_count,omitempty"` // jumlah ulasan yang tampil
	// Gratis ongkir ditanggung penjual: subsidi = min(ongkir, FreeShippingMaxSubsidy) bila
	// belanja (setelah voucher) >= FreeShippingMinOrder. Dipotong dari pendapatan saat dana cair.
	FreeShippingEnabled    bool                `bson:"free_shipping_enabled,omitempty" json:"free_shipping_enabled,omitempty"`
	FreeShippingMinOrder   float64             `bson:"free_shipping_min_order,omitempty" json:"free_shipping_min_order,omitempty"`
	FreeShippingMaxSubsidy float64             `bson:"free_shipping_max_subsidy,omitempty" json:"free_shipping_max_subsidy,omitempty"`
	Theme                  *ShopTheme          `bson:"theme,omitempty" json:"theme,omitempty"`     // tampilan ruko (fitur paket "customization")
	PlanID                 primitive.ObjectID  `bson:"plan_id,omitempty" json:"plan_id,omitempty"` // paket sewa (kosong = paket bawaan)
	Tier                   string              `bson:"tier,omitempty" json:"tier,omitempty"`       // standar | terpercaya (lihat controller/tier.go)
	TierUpdatedAt          *primitive.DateTime `bson:"tier_updated_at,omitempty" json:"tier_updated_at,omitempty"`
	// Rekening penarikan penjual (simulasi). json:"-" supaya nomor lengkap tidak pernah ikut
	// terserialisasi dari model mentah (publik/admin); pemilik hanya menerima versi tersamar.
	PayoutAccount *PayoutAccount `bson:"payout_account,omitempty" json:"-"`
	FollowerCount int            `bson:"follower_count,omitempty" json:"follower_count,omitempty"` // jumlah pengikut (diperbarui atomik)
	// Kuota kategori (controller/category_quota.go). Kategori dipilih saat sewa dan tidak bisa
	// diubah; ruko lama tanpa kategori tidak dihitung kuota. Pengali & harga dasar dikunci
	// untuk masa sewa yang terakhir dibayar.
	Category        string             `bson:"category,omitempty" json:"category,omitempty"`
	PriceMultiplier float64            `bson:"price_multiplier,omitempty" json:"price_multiplier,omitempty"`
	BaseRentalPrice float64            `bson:"base_rental_price,omitempty" json:"base_rental_price,omitempty"`
	CreatedAt       primitive.DateTime `bson:"created_at" json:"created_at"`
}

// PayoutAccount adalah tujuan pencairan Saldo Aktif penjual. Penarikan masih simulasi.
type PayoutAccount struct {
	BankName      string              `bson:"bank_name" json:"bank_name"`
	AccountNumber string              `bson:"account_number" json:"-"` // hanya dipakai server saat penarikan
	AccountHolder string              `bson:"account_holder" json:"account_holder"`
	UpdatedAt     *primitive.DateTime `bson:"updated_at,omitempty" json:"updated_at,omitempty"`
}
