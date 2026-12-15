package controller

import (
	"bytes"
	"context"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"

	"vendora/config"
	"vendora/helper"
	"vendora/model"

	"github.com/gofiber/fiber/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

const (
	midtransSandboxSnapURL    = "https://app.sandbox.midtrans.com/snap/v1/transactions"
	midtransProdSnapURL       = "https://app.midtrans.com/snap/v1/transactions"
	midtransSandboxSnapJSURL  = "https://app.sandbox.midtrans.com/snap/snap.js"
	midtransProdSnapJSURL     = "https://app.midtrans.com/snap/snap.js"
	midtransSandboxAPIURL     = "https://api.sandbox.midtrans.com/v2"
	midtransProdAPIURL        = "https://api.midtrans.com/v2"
)

func midtransServerKey() string {
	return strings.TrimSpace(os.Getenv("MIDTRANS_SERVER_KEY"))
}

func midtransClientKey() string {
	return strings.TrimSpace(os.Getenv("MIDTRANS_CLIENT_KEY"))
}

func midtransIsProduction() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("MIDTRANS_IS_PRODUCTION")))
	return v == "true" || v == "1" || v == "yes"
}

func isMidtransEnabled() bool {
	return midtransServerKey() != "" && midtransClientKey() != ""
}

func midtransSnapEndpoint() string {
	if midtransIsProduction() {
		return midtransProdSnapURL
	}
	return midtransSandboxSnapURL
}

func midtransSnapJSURL() string {
	if midtransIsProduction() {
		return midtransProdSnapJSURL
	}
	return midtransSandboxSnapJSURL
}

func midtransStatusEndpoint(orderID string) string {
	base := midtransSandboxAPIURL
	if midtransIsProduction() {
		base = midtransProdAPIURL
	}
	return fmt.Sprintf("%s/%s/status", base, orderID)
}

func midtransAuthHeader(serverKey string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(serverKey+":"))
}

// VerifyMidtransSignature memverifikasi SHA-512 signature_key dari webhook Midtrans:
// sha512(order_id + status_code + gross_amount + server_key).
func VerifyMidtransSignature(orderID, statusCode, grossAmount, serverKey, signatureKey string) bool {
	if orderID == "" || statusCode == "" || grossAmount == "" || serverKey == "" || signatureKey == "" {
		return false
	}
	sum := sha512.Sum512([]byte(orderID + statusCode + grossAmount + serverKey))
	expected := hex.EncodeToString(sum[:])
	got := strings.ToLower(strings.TrimSpace(signatureKey))
	return subtle.ConstantTimeCompare([]byte(expected), []byte(got)) == 1
}

// ClassifyMidtransStatus memetakan (transaction_status, fraud_status) Midtrans menjadi
// salah satu dari: "paid", "pending", "cancelled", atau "unknown".
func ClassifyMidtransStatus(txStatus, fraudStatus string) string {
	st := strings.ToLower(strings.TrimSpace(txStatus))
	fraud := strings.ToLower(strings.TrimSpace(fraudStatus))
	switch st {
	case "settlement":
		return "paid"
	case "capture":
		if fraud == "" || fraud == "accept" {
			return "paid"
		}
		if fraud == "deny" {
			return "cancelled"
		}
		return "pending"
	case "pending":
		return "pending"
	case "deny", "cancel", "expire", "failure":
		return "cancelled"
	default:
		return "unknown"
	}
}

func formatMidtransPaymentMethod(paymentType string) string {
	pt := strings.ToLower(strings.TrimSpace(paymentType))
	if pt == "" {
		return "MIDTRANS"
	}
	switch pt {
	case "qris":
		return "MIDTRANS_QRIS"
	case "gopay":
		return "MIDTRANS_GOPAY"
	case "shopeepay":
		return "MIDTRANS_SHOPEEPAY"
	case "bank_transfer":
		return "MIDTRANS_VA"
	case "echannel":
		return "MIDTRANS_MANDIRI"
	case "credit_card":
		return "MIDTRANS_CARD"
	case "cstore":
		return "MIDTRANS_RETAIL"
	default:
		return "MIDTRANS_" + strings.ToUpper(pt)
	}
}

func truncateMidtransName(name string, maxRunes int) string {
	r := []rune(strings.TrimSpace(name))
	if len(r) == 0 {
		return "Produk Vendora"
	}
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes-1]) + "…"
}

// GetPaymentConfig menangani GET /api/payment/config (publik — tidak pernah mengekspos Server Key).
func GetPaymentConfig(c *fiber.Ctx) error {
	enabled := isMidtransEnabled()
	data := fiber.Map{
		"midtrans_enabled": enabled,
		"is_production":    midtransIsProduction(),
	}
	if enabled {
		data["client_key"] = midtransClientKey()
		data["snap_js_url"] = midtransSnapJSURL()
	}
	return helper.SuccessResponse(c, fiber.StatusOK, "Konfigurasi pembayaran", data)
}

// CreateMidtransSnap menangani POST /api/payment/midtrans/snap.
// Menerima satu atau beberapa transaction_ids milik pembeli yang sedang login,
// menghitung total dari database, lalu meminta Snap Token resmi ke Midtrans.
func CreateMidtransSnap(c *fiber.Ctx) error {
	if config.DB == nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Database connection not initialized")
	}
	if !isMidtransEnabled() {
		return helper.ErrorResponse(c, fiber.StatusServiceUnavailable, "Midtrans belum dikonfigurasi di server (isi MIDTRANS_SERVER_KEY dan MIDTRANS_CLIENT_KEY di .env)")
	}
	authUser, aerr := requireAuth(c)
	if authUser == nil {
		return aerr
	}

	var req struct {
		TransactionID  string   `json:"transaction_id"`
		TransactionIDs []string `json:"transaction_ids"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Format permintaan tidak valid")
	}

	rawIDs := make([]string, 0, len(req.TransactionIDs)+1)
	if strings.TrimSpace(req.TransactionID) != "" {
		rawIDs = append(rawIDs, strings.TrimSpace(req.TransactionID))
	}
	for _, id := range req.TransactionIDs {
		if s := strings.TrimSpace(id); s != "" {
			rawIDs = append(rawIDs, s)
		}
	}
	if len(rawIDs) == 0 {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "transaction_ids wajib diisi")
	}

	seen := make(map[primitive.ObjectID]bool, len(rawIDs))
	oids := make([]primitive.ObjectID, 0, len(rawIDs))
	for _, s := range rawIDs {
		oid, err := primitive.ObjectIDFromHex(s)
		if err != nil {
			return helper.ErrorResponse(c, fiber.StatusBadRequest, "Format transaction_id tidak valid")
		}
		if !seen[oid] {
			seen[oid] = true
			oids = append(oids, oid)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cur, err := config.DB.Collection("transactions").Find(ctx, bson.M{"_id": bson.M{"$in": oids}})
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memuat data transaksi")
	}
	var txs []model.Transaction
	if err := cur.All(ctx, &txs); err != nil {
		cur.Close(ctx)
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal membaca data transaksi")
	}
	cur.Close(ctx)

	if len(txs) != len(oids) {
		return helper.ErrorResponse(c, fiber.StatusNotFound, "Sebagian transaksi tidak ditemukan")
	}

	now := time.Now()
	var grossAmount int64
	var itemDetails []fiber.Map
	existingToken := ""
	existingOrderID := ""
	existingRedirect := ""
	canReuse := len(txs) == 1

	for _, tx := range txs {
		if authUser.Role != "admin" && tx.BuyerID != authUser.ID {
			return helper.ErrorResponse(c, fiber.StatusForbidden, "Hanya pembeli pemilik pesanan yang dapat membayar")
		}
		if tx.Status == "cancelled" {
			return helper.ErrorResponse(c, fiber.StatusBadRequest, "Pesanan sudah dibatalkan")
		}
		if tx.EscrowStatus == "held" || tx.EscrowStatus == "released" {
			return helper.ErrorResponse(c, fiber.StatusBadRequest, "Pesanan sudah dibayar dan diamankan di Escrow")
		}
		if tx.PaymentExpiresAt != nil && now.After(tx.PaymentExpiresAt.Time()) {
			return helper.ErrorResponse(c, fiber.StatusBadRequest, "Batas waktu pembayaran sudah habis")
		}

		if canReuse && tx.MidtransSnapToken != "" && tx.MidtransOrderID != "" {
			existingToken = tx.MidtransSnapToken
			existingOrderID = tx.MidtransOrderID
			existingRedirect = tx.MidtransRedirectURL
		}

		txTotal := int64(math.Round(tx.TotalAmount))
		if txTotal < 1 {
			txTotal = 1
		}
		grossAmount += txTotal

		// Kirim 1 baris ringkasan per transaksi agar gross_amount selalu 100% cocok dengan sum(item_details)
		// (menghindari selisih pembulatan voucher/subsidi ongkir di validasi ketat Midtrans).
		label := fmt.Sprintf("Pesanan #%s", strings.ToUpper(tx.ID.Hex()[len(tx.ID.Hex())-6:]))
		if len(tx.Items) == 1 {
			label = fmt.Sprintf("%s (%s)", tx.Items[0].Name, label)
		} else if len(tx.Items) > 1 {
			label = fmt.Sprintf("%s +%d item (%s)", tx.Items[0].Name, len(tx.Items)-1, label)
		}
		itemDetails = append(itemDetails, fiber.Map{
			"id":       tx.ID.Hex(),
			"price":    txTotal,
			"quantity": 1,
			"name":     truncateMidtransName(label, 50),
		})
	}

	if existingToken != "" {
		return helper.SuccessResponse(c, fiber.StatusOK, "Snap token Midtrans siap digunakan", fiber.Map{
			"snap_token":   existingToken,
			"redirect_url": existingRedirect,
			"order_id":     existingOrderID,
			"gross_amount": grossAmount,
			"client_key":   midtransClientKey(),
			"snap_js_url":  midtransSnapJSURL(),
		})
	}

	suffix := strings.ToUpper(txs[0].ID.Hex()[len(txs[0].ID.Hex())-8:])
	orderID := fmt.Sprintf("VDR-%s-%d", suffix, now.Unix()%100000)

	customerName := strings.TrimSpace(txs[0].RecipientName)
	if customerName == "" {
		customerName = strings.TrimSpace(authUser.Name)
	}
	if customerName == "" {
		customerName = "Pembeli Vendora"
	}
	customerEmail := strings.TrimSpace(authUser.Email)
	if customerEmail == "" {
		customerEmail = "buyer@vendorashop.my.id"
	}
	customerPhone := strings.TrimSpace(txs[0].RecipientPhone)
	if customerPhone == "" {
		customerPhone = strings.TrimSpace(authUser.Phone)
	}

	payload := fiber.Map{
		"transaction_details": fiber.Map{
			"order_id":     orderID,
			"gross_amount": grossAmount,
		},
		"item_details": itemDetails,
		"customer_details": fiber.Map{
			"first_name": truncateMidtransName(customerName, 40),
			"email":      customerEmail,
			"phone":      customerPhone,
		},
		"expiry": fiber.Map{
			"unit":     "minutes",
			"duration": int(PaymentWindow.Minutes()),
		},
	}

	rawBody, _ := json.Marshal(payload)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, midtransSnapEndpoint(), bytes.NewReader(rawBody))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyiapkan permintaan Midtrans")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", midtransAuthHeader(midtransServerKey()))

	client := &http.Client{Timeout: 12 * time.Second}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadGateway, "Gagal terhubung ke server Midtrans")
	}
	defer httpResp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(httpResp.Body, 1<<20))
	var snapResp struct {
		Token         string   `json:"token"`
		RedirectURL   string   `json:"redirect_url"`
		ErrorMessages []string `json:"error_messages"`
	}
	_ = json.Unmarshal(respBytes, &snapResp)

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 || snapResp.Token == "" {
		msg := "Midtrans menolak pembuatan transaksi"
		if len(snapResp.ErrorMessages) > 0 {
			msg = "Midtrans: " + strings.Join(snapResp.ErrorMessages, "; ")
		}
		return helper.ErrorResponse(c, fiber.StatusBadGateway, msg)
	}

	_, _ = config.DB.Collection("transactions").UpdateMany(
		ctx,
		bson.M{"_id": bson.M{"$in": oids}, "escrow_status": "unpaid"},
		bson.M{"$set": bson.M{
			"midtrans_order_id":     orderID,
			"midtrans_snap_token":   snapResp.Token,
			"midtrans_redirect_url": snapResp.RedirectURL,
			"midtrans_status":       "pending",
		}},
	)

	return helper.SuccessResponse(c, fiber.StatusOK, "Snap token Midtrans berhasil dibuat", fiber.Map{
		"snap_token":   snapResp.Token,
		"redirect_url": snapResp.RedirectURL,
		"order_id":     orderID,
		"gross_amount": grossAmount,
		"client_key":   midtransClientKey(),
		"snap_js_url":  midtransSnapJSURL(),
	})
}

// applyMidtransStatus menyelaraskan status transaksi di MongoDB berdasarkan status resmi dari Midtrans
// (dipakai bersama oleh MidtransWebhook dan SyncMidtransStatus, 100% idempoten).
func applyMidtransStatus(ctx context.Context, orderID, txStatus, fraudStatus, paymentType string) (string, int, error) {
	classification := ClassifyMidtransStatus(txStatus, fraudStatus)

	cur, err := config.DB.Collection("transactions").Find(ctx, bson.M{"midtrans_order_id": orderID})
	if err != nil {
		return classification, 0, err
	}
	var txs []model.Transaction
	if err := cur.All(ctx, &txs); err != nil {
		cur.Close(ctx)
		return classification, 0, err
	}
	cur.Close(ctx)
	if len(txs) == 0 {
		return classification, 0, nil
	}

	method := formatMidtransPaymentMethod(paymentType)
	updated := 0

	switch classification {
	case "paid":
		now := time.Now()
		nowDT := primitive.NewDateTimeFromTime(now)
		confirmByDT := primitive.NewDateTimeFromTime(now.Add(PendingConfirmDuration()))

		for _, tx := range txs {
			if tx.EscrowStatus == "held" || tx.EscrowStatus == "released" {
				continue
			}
			res, uerr := config.DB.Collection("transactions").UpdateOne(
				ctx,
				bson.M{"_id": tx.ID, "escrow_status": "unpaid", "status": bson.M{"$ne": "cancelled"}},
				bson.M{"$set": bson.M{
					"status":          "pending",
					"escrow_status":   "held",
					"payment_method":  method,
					"midtrans_status": strings.ToLower(strings.TrimSpace(txStatus)),
					"paid_at":         nowDT,
					"confirm_by":      confirmByDT,
				}},
			)
			if uerr == nil && res.ModifiedCount > 0 {
				tx.Status = "pending"
				tx.EscrowStatus = "held"
				tx.PaymentMethod = method
				holdEscrowFunds(tx, escrowGrossByShop(tx))
				updated++
			}
		}

	case "cancelled":
		for _, tx := range txs {
			if tx.Status != "pending_payment" || tx.EscrowStatus != "unpaid" {
				continue
			}
			res, uerr := config.DB.Collection("transactions").UpdateOne(
				ctx,
				bson.M{"_id": tx.ID, "status": "pending_payment", "escrow_status": "unpaid"},
				bson.M{"$set": bson.M{
					"status":          "cancelled",
					"midtrans_status": strings.ToLower(strings.TrimSpace(txStatus)),
				}},
			)
			if uerr == nil && res.ModifiedCount > 0 {
				tx.EscrowStatus = "unpaid"
				refundEscrowAndRestoreStock(ctx, tx, true)
				updated++
			}
		}

	case "pending":
		_, _ = config.DB.Collection("transactions").UpdateMany(
			ctx,
			bson.M{"midtrans_order_id": orderID, "escrow_status": "unpaid"},
			bson.M{"$set": bson.M{
				"payment_method":  method,
				"midtrans_status": strings.ToLower(strings.TrimSpace(txStatus)),
			}},
		)
	}

	return classification, updated, nil
}

// MidtransWebhook menangani POST /api/payment/midtrans/webhook (notifikasi server-to-server dari Midtrans).
func MidtransWebhook(c *fiber.Ctx) error {
	if config.DB == nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Database connection not initialized")
	}
	serverKey := midtransServerKey()
	if serverKey == "" {
		return helper.ErrorResponse(c, fiber.StatusServiceUnavailable, "Midtrans server key belum dikonfigurasi")
	}

	var notif struct {
		OrderID           string `json:"order_id"`
		StatusCode        string `json:"status_code"`
		GrossAmount       string `json:"gross_amount"`
		SignatureKey      string `json:"signature_key"`
		TransactionStatus string `json:"transaction_status"`
		FraudStatus       string `json:"fraud_status"`
		PaymentType       string `json:"payment_type"`
	}
	if err := c.BodyParser(&notif); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Payload notifikasi Midtrans tidak valid")
	}

	if !VerifyMidtransSignature(notif.OrderID, notif.StatusCode, notif.GrossAmount, serverKey, notif.SignatureKey) {
		return helper.ErrorResponse(c, fiber.StatusForbidden, "Signature Midtrans tidak valid")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	classification, updated, err := applyMidtransStatus(ctx, notif.OrderID, notif.TransactionStatus, notif.FraudStatus, notif.PaymentType)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memperbarui status transaksi")
	}

	return helper.SuccessResponse(c, fiber.StatusOK, "Notifikasi Midtrans diproses", fiber.Map{
		"order_id":       notif.OrderID,
		"classification": classification,
		"updated":        updated,
	})
}

// SyncMidtransStatus menangani POST /api/payment/midtrans/sync.
// Mengecek status pembayaran langsung ke Midtrans Status API (GET /v2/{order_id}/status)
// agar pembayaran di lingkungan lokal (127.0.0.1) maupun pasca-popup langsung sinkron tanpa menunggu webhook.
func SyncMidtransStatus(c *fiber.Ctx) error {
	if config.DB == nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Database connection not initialized")
	}
	if !isMidtransEnabled() {
		return helper.ErrorResponse(c, fiber.StatusServiceUnavailable, "Midtrans belum dikonfigurasi")
	}
	authUser, aerr := requireAuth(c)
	if authUser == nil {
		return aerr
	}

	var req struct {
		OrderID       string `json:"order_id"`
		TransactionID string `json:"transaction_id"`
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Format permintaan tidak valid")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	orderID := strings.TrimSpace(req.OrderID)
	if orderID == "" && strings.TrimSpace(req.TransactionID) != "" {
		oid, err := primitive.ObjectIDFromHex(strings.TrimSpace(req.TransactionID))
		if err != nil {
			return helper.ErrorResponse(c, fiber.StatusBadRequest, "Format transaction_id tidak valid")
		}
		var tx model.Transaction
		if err := config.DB.Collection("transactions").FindOne(ctx, bson.M{"_id": oid}).Decode(&tx); err != nil {
			return helper.ErrorResponse(c, fiber.StatusNotFound, "Transaksi tidak ditemukan")
		}
		if authUser.Role != "admin" && tx.BuyerID != authUser.ID {
			return helper.ErrorResponse(c, fiber.StatusForbidden, "Tidak berhak mengakses transaksi ini")
		}
		orderID = tx.MidtransOrderID
	} else if orderID != "" {
		var tx model.Transaction
		if err := config.DB.Collection("transactions").FindOne(ctx, bson.M{"midtrans_order_id": orderID}).Decode(&tx); err != nil {
			return helper.ErrorResponse(c, fiber.StatusNotFound, "Order Midtrans tidak ditemukan")
		}
		if authUser.Role != "admin" && tx.BuyerID != authUser.ID {
			return helper.ErrorResponse(c, fiber.StatusForbidden, "Tidak berhak mengakses order ini")
		}
	}

	if orderID == "" {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Order Midtrans belum dibuat untuk transaksi ini")
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, midtransStatusEndpoint(orderID), nil)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal membuat permintaan status Midtrans")
	}
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", midtransAuthHeader(midtransServerKey()))

	client := &http.Client{Timeout: 10 * time.Second}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadGateway, "Gagal menghubungi Midtrans")
	}
	defer httpResp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(httpResp.Body, 1<<20))
	var stResp struct {
		StatusCode        string `json:"status_code"`
		StatusMessage     string `json:"status_message"`
		OrderID           string `json:"order_id"`
		TransactionStatus string `json:"transaction_status"`
		FraudStatus       string `json:"fraud_status"`
		PaymentType       string `json:"payment_type"`
	}
	_ = json.Unmarshal(respBytes, &stResp)

	if stResp.StatusCode == "404" || stResp.TransactionStatus == "" {
		return helper.SuccessResponse(c, fiber.StatusOK, "Menunggu pembayaran di Midtrans", fiber.Map{
			"order_id":           orderID,
			"transaction_status": "pending",
			"classification":     "pending",
			"updated":            0,
		})
	}

	classification, updated, err := applyMidtransStatus(ctx, orderID, stResp.TransactionStatus, stResp.FraudStatus, stResp.PaymentType)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyinkronkan status pembayaran")
	}

	return helper.SuccessResponse(c, fiber.StatusOK, "Status Midtrans tersinkronisasi", fiber.Map{
		"order_id":           orderID,
		"transaction_status": stResp.TransactionStatus,
		"payment_type":       stResp.PaymentType,
		"classification":     classification,
		"updated":            updated,
	})
}

// CreateShopRentalMidtransSnap menangani POST /api/payment/midtrans/shop-snap.
// Membuat Snap Token Midtrans untuk pembayaran sewa ruko baru atau perpanjangan ruko.
func CreateShopRentalMidtransSnap(c *fiber.Ctx) error {
	if !isMidtransEnabled() {
		return helper.ErrorResponse(c, fiber.StatusServiceUnavailable, "Midtrans belum dikonfigurasi di server")
	}
	authUser, aerr := requireAuth(c)
	if authUser == nil {
		return aerr
	}

	var req struct {
		Amount float64 `json:"amount"`
		Title  string  `json:"title"`
		ShopID string  `json:"shop_id"`
		Kind   string  `json:"kind"` // "rent" | "renew"
	}
	if err := c.BodyParser(&req); err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Format permintaan tidak valid")
	}
	grossAmount := int64(math.Round(req.Amount))
	if grossAmount < 1000 {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Nominal pembayaran sewa minimal Rp 1.000")
	}

	title := truncateMidtransName(req.Title, 50)
	if title == "Produk Vendora" {
		title = "Sewa Ruko Vendora"
	}
	now := time.Now()
	uidTail := strings.ToUpper(authUser.ID.Hex()[len(authUser.ID.Hex())-6:])
	orderID := fmt.Sprintf("VDR-RENT-%s-%d", uidTail, now.Unix()%1000000)

	customerName := strings.TrimSpace(authUser.Name)
	if customerName == "" {
		customerName = "Penjual Vendora"
	}
	customerEmail := strings.TrimSpace(authUser.Email)
	if customerEmail == "" {
		customerEmail = "seller@vendorashop.my.id"
	}

	payload := fiber.Map{
		"transaction_details": fiber.Map{
			"order_id":     orderID,
			"gross_amount": grossAmount,
		},
		"item_details": []fiber.Map{
			{
				"id":       orderID,
				"price":    grossAmount,
				"quantity": 1,
				"name":     title,
			},
		},
		"customer_details": fiber.Map{
			"first_name": truncateMidtransName(customerName, 40),
			"email":      customerEmail,
			"phone":      strings.TrimSpace(authUser.Phone),
		},
		"expiry": fiber.Map{
			"unit":     "minutes",
			"duration": int(PaymentWindow.Minutes()),
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	rawBody, _ := json.Marshal(payload)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, midtransSnapEndpoint(), bytes.NewReader(rawBody))
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal menyiapkan permintaan Midtrans")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", midtransAuthHeader(midtransServerKey()))

	client := &http.Client{Timeout: 12 * time.Second}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadGateway, "Gagal terhubung ke server Midtrans")
	}
	defer httpResp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(httpResp.Body, 1<<20))
	var snapResp struct {
		Token         string   `json:"token"`
		RedirectURL   string   `json:"redirect_url"`
		ErrorMessages []string `json:"error_messages"`
	}
	_ = json.Unmarshal(respBytes, &snapResp)

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 || snapResp.Token == "" {
		msg := "Midtrans menolak pembuatan transaksi sewa ruko"
		if len(snapResp.ErrorMessages) > 0 {
			msg = "Midtrans: " + strings.Join(snapResp.ErrorMessages, "; ")
		}
		return helper.ErrorResponse(c, fiber.StatusBadGateway, msg)
	}

	return helper.SuccessResponse(c, fiber.StatusOK, "Snap token sewa ruko berhasil dibuat", fiber.Map{
		"snap_token":   snapResp.Token,
		"redirect_url": snapResp.RedirectURL,
		"order_id":     orderID,
		"gross_amount": grossAmount,
		"client_key":   midtransClientKey(),
		"snap_js_url":  midtransSnapJSURL(),
	})
}

// SyncShopRentalMidtransStatus menangani POST /api/payment/midtrans/shop-sync.
// Mengecek langsung ke Midtrans Status API apakah pembayaran sewa/perpanjangan ruko sudah lunas.
func SyncShopRentalMidtransStatus(c *fiber.Ctx) error {
	if !isMidtransEnabled() {
		return helper.ErrorResponse(c, fiber.StatusServiceUnavailable, "Midtrans belum dikonfigurasi")
	}
	authUser, aerr := requireAuth(c)
	if authUser == nil {
		return aerr
	}

	var req struct {
		OrderID string `json:"order_id"`
	}
	if err := c.BodyParser(&req); err != nil || !strings.HasPrefix(strings.TrimSpace(req.OrderID), "VDR-RENT-") {
		return helper.ErrorResponse(c, fiber.StatusBadRequest, "Order ID sewa ruko tidak valid")
	}
	orderID := strings.TrimSpace(req.OrderID)

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, midtransStatusEndpoint(orderID), nil)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusInternalServerError, "Gagal memeriksa status Midtrans")
	}
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", midtransAuthHeader(midtransServerKey()))

	client := &http.Client{Timeout: 10 * time.Second}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		return helper.ErrorResponse(c, fiber.StatusBadGateway, "Gagal menghubungi Midtrans")
	}
	defer httpResp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(httpResp.Body, 1<<20))
	var stResp struct {
		StatusCode        string `json:"status_code"`
		TransactionStatus string `json:"transaction_status"`
		FraudStatus       string `json:"fraud_status"`
		PaymentType       string `json:"payment_type"`
	}
	_ = json.Unmarshal(respBytes, &stResp)

	if stResp.StatusCode == "404" || stResp.TransactionStatus == "" {
		return helper.SuccessResponse(c, fiber.StatusOK, "Menunggu pembayaran di Midtrans", fiber.Map{
			"order_id":           orderID,
			"transaction_status": "pending",
			"classification":     "pending",
		})
	}

	classification := ClassifyMidtransStatus(stResp.TransactionStatus, stResp.FraudStatus)
	return helper.SuccessResponse(c, fiber.StatusOK, "Status pembayaran sewa ruko", fiber.Map{
		"order_id":           orderID,
		"transaction_status": stResp.TransactionStatus,
		"payment_type":       stResp.PaymentType,
		"classification":     classification,
	})
}
