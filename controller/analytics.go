package controller

import (
	"context"
	"math"
	"sort"
	"time"

	"vendora/config"
	"vendora/helper"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// ─── Analitik penjual (acuan: menu Analitik Shopify) ────────────────────────
// Semua angka dihitung server dengan agregasi MongoDB dan HANYA untuk ruko milik
// penjual yang sedang masuk (tidak ada parameter shop_id). Omzet = nilai barang yang
// dibayar pembeli (subtotal dikurangi voucher), tidak termasuk ongkir, dari pesanan
// yang tidak batal dan sudah dibayar. Kunjungan toko hanya berupa penghitung harian
// per ruko, tanpa data pribadi pengunjung.

const analyticsMaxDays = 366

var wib = time.FixedZone("WIB", 7*3600)

// AnalyticsRange adalah rentang tanggal kalender WIB (inklusif).
type AnalyticsRange struct {
	From time.Time // 00:00 WIB
	To   time.Time // 00:00 WIB hari terakhir
}

func (r AnalyticsRange) Days() int { return int(r.To.Sub(r.From).Hours()/24) + 1 }

// parseAnalyticsRange membaca from/to (YYYY-MM-DD). Bawaan: 30 hari terakhir sampai hari ini.
func parseAnalyticsRange(from, to string, now time.Time) (AnalyticsRange, string) {
	today := time.Date(now.In(wib).Year(), now.In(wib).Month(), now.In(wib).Day(), 0, 0, 0, 0, wib)
	r := AnalyticsRange{From: today.AddDate(0, 0, -29), To: today}
	if to != "" {
		t, err := time.ParseInLocation("2006-01-02", to, wib)
		if err != nil {
			return r, "Tanggal akhir tidak valid (YYYY-MM-DD)"
		}
		r.To = t
	}
	if from != "" {
		f, err := time.ParseInLocation("2006-01-02", from, wib)
		if err != nil {
			return r, "Tanggal awal tidak valid (YYYY-MM-DD)"
		}
		r.From = f
	} else if to != "" {
		r.From = r.To.AddDate(0, 0, -29)
	}
	switch {
	case r.From.After(r.To):
		return r, "Tanggal awal harus sebelum tanggal akhir"
	case r.Days() > analyticsMaxDays:
		return r, "Rentang maksimal 366 hari"
	}
	return r, ""
}

// SeriesPoint adalah satu titik grafik penjualan.
type SeriesPoint struct {
	Date    string  `json:"date"` // awal periode, YYYY-MM-DD
	Orders  int     `json:"orders"`
	Revenue float64 `json:"revenue"`
	Visits  int     `json:"visits"`
}

// fillDailySeries mengisi setiap hari dalam rentang (hari tanpa data bernilai 0).
func fillDailySeries(r AnalyticsRange, data map[string]SeriesPoint) []SeriesPoint {
	out := make([]SeriesPoint, 0, r.Days())
	for d := r.From; !d.After(r.To); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		p := data[key]
		p.Date = key
		out = append(out, p)
	}
	return out
}

// weeklyFromDaily menggabungkan deret harian per minggu (Senin sebagai awal minggu).
func weeklyFromDaily(daily []SeriesPoint) []SeriesPoint {
	out := []SeriesPoint{}
	idx := map[string]int{}
	for _, p := range daily {
		d, err := time.ParseInLocation("2006-01-02", p.Date, wib)
		if err != nil {
			continue
		}
		offset := (int(d.Weekday()) + 6) % 7 // Senin = 0
		key := d.AddDate(0, 0, -offset).Format("2006-01-02")
		i, ok := idx[key]
		if !ok {
			i = len(out)
			idx[key] = i
			out = append(out, SeriesPoint{Date: key})
		}
		out[i].Orders += p.Orders
		out[i].Revenue += p.Revenue
		out[i].Visits += p.Visits
	}
	return out
}

// AnalyticsSummary: angka ringkas untuk kartu KPI.
type AnalyticsSummary struct {
	Revenue         float64 `json:"revenue"`
	Orders          int     `json:"orders"`          // pesanan dibayar & tidak batal
	AvgOrderValue   float64 `json:"avg_order_value"` // omzet / pesanan
	TotalOrders     int     `json:"total_orders"`    // pesanan masuk yang sudah dibayar, termasuk yang kemudian batal
	CancelledOrders int     `json:"cancelled_orders"`
	CancelRate      float64 `json:"cancel_rate"`  // batal / semua (0–1)
	Disputes        int     `json:"disputes"`     // komplain diajukan dalam rentang
	DisputeRate     float64 `json:"dispute_rate"` // komplain / pesanan dibayar (0–1)
	Visits          int     `json:"visits"`
	Conversion      float64 `json:"conversion"` // pesanan dibayar / kunjungan (0–1)
	RatingAvg       float64 `json:"rating_avg"`
	RatingCount     int     `json:"rating_count"`
}

func ratio(a, b int) float64 {
	if b <= 0 {
		return 0
	}
	return math.Round(float64(a)/float64(b)*10000) / 10000
}

// summarizeAnalytics menghitung KPI dari deret harian dan hitungan status. Fungsi murni.
func summarizeAnalytics(daily []SeriesPoint, byStatus map[string]int, disputes int, ratingAvg float64, ratingCount int) AnalyticsSummary {
	s := AnalyticsSummary{Disputes: disputes, RatingAvg: ratingAvg, RatingCount: ratingCount}
	for _, p := range daily {
		s.Revenue += p.Revenue
		s.Orders += p.Orders
		s.Visits += p.Visits
	}
	for st, n := range byStatus {
		if st != "pending_payment" { // belum dibayar: belum dianggap pesanan masuk
			s.TotalOrders += n
		}
	}
	s.CancelledOrders = byStatus["cancelled"]
	if s.Orders > 0 {
		s.AvgOrderValue = math.Round(s.Revenue / float64(s.Orders))
	}
	s.CancelRate = ratio(s.CancelledOrders, s.TotalOrders)
	s.DisputeRate = ratio(disputes, s.Orders)
	s.Conversion = ratio(s.Orders, s.Visits)
	return s
}

// paidOrderMatch: pesanan yang dihitung sebagai penjualan (dibayar & tidak batal).
var paidStatuses = bson.A{"pending", "paid", "processing", "shipped", "success", "disputed"}

// goodsPaidExpr: nilai barang pesanan setelah voucher (pesanan lama tanpa subtotal → dari item).
var goodsPaidExpr = bson.M{"$subtract": bson.A{
	bson.M{"$cond": bson.A{
		bson.M{"$gt": bson.A{bson.M{"$ifNull": bson.A{"$subtotal_amount", 0}}, 0}},
		"$subtotal_amount",
		bson.M{"$reduce": bson.M{"input": bson.M{"$ifNull": bson.A{"$items", bson.A{}}}, "initialValue": 0,
			"in": bson.M{"$add": bson.A{"$$value", bson.M{"$multiply": bson.A{"$$this.price", "$$this.quantity"}}}}}},
	}},
	bson.M{"$ifNull": bson.A{"$voucher_discount", 0}},
}}

// GetShopAnalytics menangani GET /api/shop/analytics?from=&to=&group=day|week (penjual).
func GetShopAnalytics(c *fiber.Ctx) error {
	user, aerr := requireAuth(c)
	if user == nil {
		return aerr
	}
	rng, msg := parseAnalyticsRange(c.Query("from"), c.Query("to"), time.Now())
	if msg != "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, msg)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	shop, err := sellerShop(ctx, user)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Belum punya ruko")
	}
	if plan := planForShop(ctx, shop); !planHasFeature(plan, "analytics") {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Paket "+plan.Name+" belum termasuk analitik. Naikkan paket di menu Sewa ruko.")
	}

	start := primitive.NewDateTimeFromTime(rng.From)
	end := primitive.NewDateTimeFromTime(rng.To.AddDate(0, 0, 1))
	// Pesanan baru menyimpan shop_id; pesanan lama hanya punya items.shop_id
	match := bson.M{
		"$or":        bson.A{bson.M{"shop_id": shop.ID}, bson.M{"items.shop_id": shop.ID}},
		"created_at": bson.M{"$gte": start, "$lt": end},
	}
	dayExpr := bson.M{"$dateToString": bson.M{"format": "%Y-%m-%d", "date": "$created_at", "timezone": "+07:00"}}

	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: match}},
		{{Key: "$facet", Value: bson.M{
			"daily": bson.A{
				bson.M{"$match": bson.M{"status": bson.M{"$in": paidStatuses}}},
				bson.M{"$group": bson.M{"_id": dayExpr, "orders": bson.M{"$sum": 1}, "revenue": bson.M{"$sum": goodsPaidExpr}}},
			},
			"by_status": bson.A{
				bson.M{"$group": bson.M{"_id": "$status", "count": bson.M{"$sum": 1}}},
			},
			"top_products": bson.A{
				bson.M{"$match": bson.M{"status": bson.M{"$in": paidStatuses}}},
				bson.M{"$unwind": "$items"},
				bson.M{"$match": bson.M{"$or": bson.A{bson.M{"items.shop_id": shop.ID}, bson.M{"items.shop_id": bson.M{"$exists": false}}}}},
				bson.M{"$group": bson.M{
					"_id":      "$items.product_id",
					"name":     bson.M{"$last": "$items.name"},
					"image":    bson.M{"$last": "$items.image"},
					"quantity": bson.M{"$sum": "$items.quantity"},
					"revenue":  bson.M{"$sum": bson.M{"$multiply": bson.A{"$items.price", "$items.quantity"}}},
					"orders":   bson.M{"$sum": 1},
				}},
				bson.M{"$sort": bson.D{{Key: "quantity", Value: -1}, {Key: "revenue", Value: -1}}},
				bson.M{"$limit": 5},
			},
		}}},
	}
	cur, err := config.DB.Collection("transactions").Aggregate(ctx, pipeline)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menghitung analitik")
	}
	var facets []struct {
		Daily []struct {
			ID      string  `bson:"_id"`
			Orders  int     `bson:"orders"`
			Revenue float64 `bson:"revenue"`
		} `bson:"daily"`
		ByStatus []struct {
			ID    string `bson:"_id"`
			Count int    `bson:"count"`
		} `bson:"by_status"`
		TopProducts []struct {
			ID       primitive.ObjectID `bson:"_id" json:"product_id"`
			Name     string             `bson:"name" json:"name"`
			Image    string             `bson:"image" json:"image,omitempty"`
			Quantity int                `bson:"quantity" json:"quantity"`
			Revenue  float64            `bson:"revenue" json:"revenue"`
			Orders   int                `bson:"orders" json:"orders"`
		} `bson:"top_products"`
	}
	_ = cur.All(ctx, &facets)
	cur.Close(ctx)

	points := map[string]SeriesPoint{}
	byStatus := map[string]int{}
	var top interface{} = []interface{}{}
	if len(facets) > 0 {
		for _, d := range facets[0].Daily {
			points[d.ID] = SeriesPoint{Orders: d.Orders, Revenue: d.Revenue}
		}
		for _, s := range facets[0].ByStatus {
			byStatus[normalizeTxStatus(s.ID)] += s.Count
		}
		if facets[0].TopProducts != nil {
			top = facets[0].TopProducts
		}
	}

	// Kunjungan toko (penghitung harian tanpa data pengunjung)
	vcur, err := visitsCol().Find(ctx, bson.M{"shop_id": shop.ID, "date": bson.M{"$gte": rng.From.Format("2006-01-02"), "$lte": rng.To.Format("2006-01-02")}})
	if err == nil {
		var rows []struct {
			Date  string `bson:"date"`
			Count int    `bson:"count"`
		}
		_ = vcur.All(ctx, &rows)
		vcur.Close(ctx)
		for _, v := range rows {
			p := points[v.Date]
			p.Visits = v.Count
			points[v.Date] = p
		}
	}

	disputes, _ := config.DB.Collection("disputes").CountDocuments(ctx, bson.M{"shop_ids": shop.ID, "created_at": bson.M{"$gte": start, "$lt": end}})

	daily := fillDailySeries(rng, points)
	series := daily
	group := "day"
	if c.Query("group") == "week" {
		series, group = weeklyFromDaily(daily), "week"
	}
	statusList := []fiber.Map{}
	for st, n := range byStatus {
		statusList = append(statusList, fiber.Map{"status": st, "count": n})
	}
	sort.Slice(statusList, func(i, j int) bool { return statusList[i]["count"].(int) > statusList[j]["count"].(int) })

	return helper.SuccessResponse(c, fiber.StatusOK, "Analitik ruko", fiber.Map{
		"from": rng.From.Format("2006-01-02"), "to": rng.To.Format("2006-01-02"), "group": group,
		"summary":      summarizeAnalytics(daily, byStatus, int(disputes), shop.RatingAvg, shop.RatingCount),
		"series":       series,
		"by_status":    statusList,
		"top_products": top,
	})
}

// ─── Kunjungan toko ─────────────────────────────────────────────────────────

func visitsCol() *mongo.Collection { return config.DB.Collection("shop_visits") }

// RecordShopVisit menangani POST /api/shops/:id/visit (publik). Hanya menambah penghitung
// harian ruko; tidak menyimpan IP, akun, atau perangkat pengunjung. Frontend mengirim sekali
// per sesi browser per toko; kunjungan pemilik ruko sendiri tidak dihitung.
func RecordShopVisit(c *fiber.Ctx) error {
	shopOID, err := primitive.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "ID toko tidak valid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	shop, err := loadShop(ctx, shopOID)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Toko tidak ditemukan")
	}
	if u := currentUser(c); u != nil && (isShopOwner(shop, u.ID) || isAdmin(u)) {
		return helper.SuccessResponse(c, fiber.StatusOK, "Kunjungan pemilik/admin tidak dihitung", nil)
	}
	date := time.Now().In(wib).Format("2006-01-02")
	_, err = visitsCol().UpdateOne(ctx, bson.M{"shop_id": shopOID, "date": date},
		bson.M{"$inc": bson.M{"count": 1}}, options.Update().SetUpsert(true))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal mencatat kunjungan")
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "ok", nil)
}

// EnsureAnalyticsIndexes: indeks pendukung agregasi analitik & penghitung kunjungan.
func EnsureAnalyticsIndexes() {
	if config.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = config.DB.Collection("transactions").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "shop_id", Value: 1}, {Key: "created_at", Value: -1}}},
		{Keys: bson.D{{Key: "items.shop_id", Value: 1}, {Key: "created_at", Value: -1}}},
	})
	_, _ = visitsCol().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "shop_id", Value: 1}, {Key: "date", Value: 1}}, Options: options.Index().SetUnique(true)},
	})
}
