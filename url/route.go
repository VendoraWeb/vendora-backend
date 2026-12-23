package url

import (
	"os"
	"strings"
	"sync"
	"time"

	"vendora/controller"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
)

// Asal (origin) frontend yang boleh memanggil API. Bisa ditambah lewat env CORS_ORIGINS (pisahkan koma).
func allowedOriginSet() map[string]bool {
	set := map[string]bool{
		"https://vendorashop.my.id":              true,
		"https://www.vendorashop.my.id":          true,
		"https://vendora-frontend-nu.vercel.app": true,
	}
	if extra := strings.TrimSpace(os.Getenv("CORS_ORIGINS")); extra != "" {
		for _, item := range strings.Split(extra, ",") {
			if o := strings.TrimRight(strings.TrimSpace(item), "/"); o != "" {
				set[o] = true
			}
		}
	}
	return set
}

// Pengembangan lokal: frontend dari localhost / 127.0.0.1 di port mana pun.
func isLocalOrigin(origin string) bool {
	for _, p := range []string{"http://localhost:", "http://127.0.0.1:"} {
		if strings.HasPrefix(origin, p) {
			return true
		}
	}
	return origin == "http://localhost" || origin == "http://127.0.0.1"
}

// IsAllowedOrigin memeriksa apakah header Origin berasal dari domain Vendora
// atau localhost. Diekspor agar server WebSocket terpisah memakai daftar izin yang sama.
func IsAllowedOrigin(origin string) bool {
	return isAllowedOrigin(origin)
}

func isAllowedOrigin(origin string) bool {
	o := strings.TrimRight(strings.TrimSpace(origin), "/")
	if o == "" {
		return false
	}
	return allowedOriginSet()[o] || isLocalOrigin(o)
}

var ensureIndexesOnce sync.Once

// EnsureAllIndexes memastikan seluruh indeks koleksi dan paket sewa bawaan terpasang.
// Dijalankan paralel agar singkat pada server lokal, perintah migrasi indeks (`cmd/ensure_indexes`),
// dan pengujian integrasi, tanpa mengubah perilaku masing-masing fungsi Ensure*.
func EnsureAllIndexes() {
	tasks := []func(){
		controller.EnsureOTPIndexes,
		controller.EnsureChatIndexes,
		controller.EnsureSessionIndexes,
		controller.EnsureReviewIndexes,
		controller.EnsureVoucherIndexes,
		controller.EnsureWishlistIndexes,
		controller.EnsureTierIndexes,
		controller.EnsureRentalPlans,
		controller.EnsureAnalyticsIndexes,
		controller.EnsureCategoryQuotaIndexes,
	}
	var wg sync.WaitGroup
	wg.Add(len(tasks))
	for _, fn := range tasks {
		go func(run func()) {
			defer wg.Done()
			run()
		}(fn)
	}
	wg.Wait()
}

// EnsureAllIndexesOnce menjalankan EnsureAllIndexes maksimal sekali per proses
// (dipakai di latar belakang pada cold start serverless agar tidak memblokir permintaan).
func EnsureAllIndexesOnce() {
	ensureIndexesOnce.Do(EnsureAllIndexes)
}

// SetupRoutes memasang indeks lalu mendaftarkan seluruh rute (server lokal & tes integrasi).
func SetupRoutes(app *fiber.App) {
	EnsureAllIndexes()
	SetupRoutesWithoutIndexes(app)
}

// SetupRoutesWithoutIndexes hanya mendaftarkan middleware CORS dan rute API tanpa menunggu
// pembuatan indeks di database, sehingga cold start serverless (Vercel) berlangsung singkat.
func SetupRoutesWithoutIndexes(app *fiber.App) {

	// CORS satu pintu (main.go & api/index.go tidak memasang CORS sendiri)
	app.Use(cors.New(cors.Config{
		AllowOriginsFunc: isAllowedOrigin,
		AllowHeaders:     "Origin, Content-Type, Accept, Authorization",
		ExposeHeaders:    "Content-Disposition",
		AllowMethods:     "GET, POST, HEAD, PUT, PATCH, DELETE, OPTIONS",
	}))

	// Sesi login dibaca sekali per permintaan; rute di bawah menolak tamu lewat auth/admin/seller
	api := app.Group("/api", controller.AuthOptional)
	auth := controller.RequireAuth
	admin := controller.RequireAdmin
	seller := controller.RequireRole("seller", "admin")

	// ── Akun (dengan rate limiting pada endpoint sensitif) ──
	rlLogin := controller.RateLimit("login", 10, time.Minute)
	rlRegister := controller.RateLimit("register", 10, time.Minute)
	rlOTPSend := controller.RateLimit("otp_send", 5, 5*time.Minute)
	rlOTPVerify := controller.RateLimit("otp_verify", 10, 5*time.Minute)
	rlResetStart := controller.RateLimit("reset_start", 5, 5*time.Minute)
	rlResetComplete := controller.RateLimit("reset_complete", 10, 5*time.Minute)
	rlReport := controller.RateLimit("reports", 10, 10*time.Minute)
	rlShopVisit := controller.RateLimit("shop_visit", 30, time.Minute)

	api.Post("/register", rlRegister, controller.Register)
	api.Post("/auth/register/start", rlRegister, controller.RegisterStart)
	api.Post("/login", rlLogin, controller.Login) // email/nomor HP + kata sandi
	api.Post("/logout", controller.Logout)
	api.Get("/me", auth, controller.GetMe)
	api.Get("/user/me", auth, controller.GetMe)
	api.Get("/me/following", auth, controller.ListFollowing)
	api.Post("/auth/otp/send", rlOTPSend, controller.SendOTP)
	api.Post("/auth/otp/verify", rlOTPVerify, controller.VerifyOTP)
	api.Post("/auth/reset/start", rlResetStart, controller.ResetStart)
	api.Post("/auth/reset/complete", rlResetComplete, controller.ResetComplete)
	api.Put("/user/profile", auth, controller.UpdateProfile)
	api.Get("/user/addresses", auth, controller.ListAddresses)
	api.Post("/user/addresses", auth, controller.CreateAddress)
	api.Put("/user/addresses/:id", auth, controller.UpdateAddress)
	api.Put("/user/addresses/:id/primary", auth, controller.SetPrimaryAddress)
	api.Delete("/user/addresses/:id", auth, controller.DeleteAddress)
	api.Get("/users", admin, controller.ListUsers) // data pribadi disamarkan (****)
	api.Put("/user/:id/ban", admin, controller.BanUser)

	// ── Notifikasi (lonceng): status pesanan, escrow, komplain, promo, masa sewa ruko ──
	api.Get("/notifications", auth, controller.ListNotifications)
	api.Post("/notifications", auth, controller.CreateNotification) // penjual: promo ke pembeli; admin: bebas
	api.Put("/notifications/read-all", auth, controller.MarkAllNotificationsRead)
	api.Put("/notifications/:id/read", auth, controller.MarkNotificationRead)

	// ── Ruko ──
	api.Get("/shops", controller.ListShops)
	api.Post("/shops/:id/follow", auth, controller.FollowShop)
	api.Delete("/shops/:id/follow", auth, controller.UnfollowShop)
	api.Post("/shops/:id/visit", rlShopVisit, controller.RecordShopVisit) // penghitung kunjungan harian, tanpa data pengunjung
	api.Get("/shop/mine", auth, controller.MyShop)
	// Voucher toko (diskon ditanggung penjual; satu voucher per ruko/pesanan).
	// Didaftarkan sebelum /shop/:id supaya "vouchers" tidak terbaca sebagai ID ruko.
	api.Get("/shop/vouchers", seller, controller.ListShopVouchers)
	api.Post("/shop/vouchers", seller, controller.CreateVoucher)
	api.Patch("/shop/vouchers/:id", seller, controller.UpdateVoucher)
	api.Delete("/shop/vouchers/:id", seller, controller.DeleteVoucher)
	api.Post("/vouchers/validate", auth, controller.ValidateVoucher)
	// Gratis ongkir ditanggung penjual (subsidi dipotong saat dana cair)
	api.Patch("/shop/free-shipping", seller, controller.UpdateFreeShipping)
	api.Get("/shop/tier", seller, controller.MyShopTier)                      // status badge Toko Terpercaya
	api.Patch("/shop/theme", seller, controller.UpdateShopTheme)              // tampilan ruko (paket dengan fitur kustomisasi)
	api.Patch("/shop/payout-account", seller, controller.UpdatePayoutAccount) // rekening penarikan (simulasi), hanya nomor tersamar yang dikembalikan
	api.Get("/shop/analytics", seller, controller.GetShopAnalytics)           // analitik ruko sendiri (paket dengan fitur analitik)
	api.Get("/shop/:id", controller.GetShop)
	api.Get("/rent/quote", controller.RentQuote)
	api.Get("/plans", controller.ListPlans) // paket sewa aktif (admin: ?all=1)
	// Kuota ruko per kategori + daftar tunggu (K1–K3, controller/category_quota.go)
	api.Get("/categories/quota", controller.GetCategoryQuotas)
	// Ruko Siap Pakai: template jenis usaha & deskripsi otomatis (controller/ready_shop.go)
	api.Get("/shop-templates/:category", controller.GetShopTemplate)
	api.Post("/shop-templates/describe", seller, controller.DescribeProduct)
	api.Post("/categories/:category/waitlist", auth, controller.JoinCategoryWaitlist)
	api.Delete("/categories/:category/waitlist", auth, controller.LeaveCategoryWaitlist)
	api.Post("/shop/rent", auth, controller.RentShop)
	api.Put("/shop/:id", auth, controller.UpdateShop)
	api.Put("/shop/:id/renew", auth, controller.RenewShop) // pemilik ruko atau admin (dicek di handler)
	api.Put("/shop/:id/status", admin, controller.UpdateShopStatus)
	api.Delete("/shop/:id", admin, controller.DeleteShop)

	// ── Produk & Media (mendukung promo_price, discount_percent, promo_label) ──
	api.Post("/media/upload", auth, controller.UploadProductMedia) // upload foto produk, warna variasi, panduan ukuran, & bukti komplain
	api.Get("/media/:id", controller.GetProductMedia)
	api.Get("/products", controller.ListProducts)
	api.Get("/products/sold", controller.SoldCounts)
	api.Get("/product/:id", controller.GetProduct)
	api.Post("/product", seller, controller.AddProduct)
	api.Put("/product/:id", seller, controller.UpdateProduct)
	api.Delete("/product/:id", seller, controller.DeleteProduct) // admin atau pemilik ruko produk itu

	// ── Wishlist (produk tersimpan; idempoten, maksimal 200 per pengguna) ──
	api.Get("/wishlist", auth, controller.ListWishlist)
	api.Post("/wishlist/:product_id", auth, controller.AddWishlist)
	api.Delete("/wishlist/:product_id", auth, controller.RemoveWishlist)

	// ── Ulasan & rating (pembeli pesanan selesai; satu ulasan per produk per pesanan) ──
	api.Get("/products/:id/reviews", controller.ListProductReviews)
	api.Post("/reviews", auth, controller.CreateReview)
	api.Get("/reviews/mine", auth, controller.MyReviews)
	api.Post("/reviews/:id/reply", seller, controller.ReplyReview) // hanya pemilik ruko (dicek di handler)

	// ── Pesanan: checkout, escrow, kurir & pelacakan peta ──
	api.Get("/couriers", controller.ListCouriers)
	api.Post("/checkout", auth, controller.Checkout)
	api.Get("/transactions", auth, controller.ListTransactions)
	api.Get("/transaction/:id", auth, controller.GetTransaction)
	api.Put("/transaction/:id/status", auth, controller.UpdateTransactionStatus)
	api.Post("/transaction/:id/confirm-received", auth, controller.ConfirmOrderReceived)
	api.Get("/transaction/:id/track", auth, controller.GetOrderTracking)

	// Pembayaran real-time (Midtrans Snap + fallback simulasi) & dompet escrow penjual
	api.Get("/payment/config", controller.GetPaymentConfig)
	api.Post("/payment/midtrans/snap", auth, controller.CreateMidtransSnap)
	api.Post("/payment/midtrans/sync", auth, controller.SyncMidtransStatus)
	api.Post("/payment/midtrans/shop-snap", auth, controller.CreateShopRentalMidtransSnap)
	api.Post("/payment/midtrans/shop-sync", auth, controller.SyncShopRentalMidtransStatus)
	api.Post("/payment/midtrans/webhook", controller.MidtransWebhook) // verifikasi SHA-512 signature_key dari Midtrans
	api.Get("/payment/:id/status", auth, controller.GetPaymentStatus)
	api.Post("/payment/:id/pay", auth, controller.PayTransaction)
	api.Get("/wallet/summary", auth, controller.GetWalletSummary)
	api.Post("/wallet/withdraw", auth, controller.WithdrawSellerBalance)

	// Komplain / retur (dana beku di escrow sampai admin memutuskan)
	api.Post("/disputes", auth, controller.CreateDispute)
	api.Get("/disputes", auth, controller.ListDisputes)
	api.Put("/dispute/:id/reply", auth, controller.ReplyDispute)
	api.Put("/dispute/:id/resolve", admin, controller.ResolveDispute)

	// Laporan pelanggaran produk / toko (boleh tanpa masuk, dibatasi rate limit)
	api.Post("/reports", rlReport, controller.CreateReport)

	// ── Konsol admin: semua rute /api/admin/* wajib admin ──
	adminAPI := api.Group("/admin", admin)
	adminAPI.Get("/verify", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": 200, "message": "Admin session verified", "data": c.Locals("auth_user")})
	})
	adminAPI.Post("/transactions/cancel-stale", controller.CancelStalePendingOrders)
	adminAPI.Get("/transactions/export", controller.ExportTransactionsCSV)
	adminAPI.Get("/products", controller.ListAdminProducts)
	adminAPI.Put("/product/:id/visibility", controller.ModerateProductVisibility)
	adminAPI.Delete("/product/:id", controller.DeleteProduct)
	adminAPI.Put("/shop/:id/status", controller.UpdateShopStatus)
	adminAPI.Delete("/shop/:id", controller.DeleteShop)
	adminAPI.Get("/users", controller.ListUsers)
	adminAPI.Put("/user/:id/ban", controller.BanUser)
	adminAPI.Put("/dispute/:id/resolve", controller.ResolveDispute)
	adminAPI.Put("/ticket/:id/reply", controller.ReplyTicket)
	adminAPI.Get("/reports", controller.ListAdminReports)
	adminAPI.Put("/report/:id/resolve", controller.ResolveAdminReport)
	adminAPI.Patch("/reviews/:id/hide", controller.HideReview)
	adminAPI.Post("/shops/recompute-tiers", controller.RecomputeShopTiers) // juga bisa dipanggil cron harian
	adminAPI.Post("/plans", controller.CreatePlan)
	adminAPI.Patch("/plans/:id", controller.UpdatePlan)
	adminAPI.Put("/category-quotas/:category", controller.PutCategoryQuota)
	adminAPI.Delete("/category-quotas/:category", controller.DeleteCategoryQuota)
	adminAPI.Get("/category-waitlist", controller.ListCategoryWaitlist)

	// ── Bantuan (tiket CS) ──
	api.Post("/tickets", auth, controller.CreateTicket)
	api.Get("/tickets", auth, controller.ListTickets)
	api.Put("/ticket/:id/reply", admin, controller.ReplyTicket)

	// ── Chat ──
	api.Post("/chat/send", auth, controller.SendMessage) // teks dan/atau foto
	api.Post("/chat/read", auth, controller.MarkChatRead)
	api.Get("/chat/unread", auth, controller.GetChatUnread)
	api.Get("/chat/media/:id", controller.GetChatMedia) // ID acak; <img> tidak bisa mengirim header login
	api.Get("/chat/history", auth, controller.GetChatHistory)
	api.Get("/chat/inbox", auth, controller.GetSellerInbox)
	// Endpoint ruang chat & aksi pesan (fallback REST saat WebSocket tidak terhubung)
	api.Get("/chat/room/history", auth, controller.GetRoomHistory)
	api.Post("/chat/room/send", auth, controller.SendRoomMessageREST)
	api.Patch("/chat/messages/:id", auth, controller.EditChatMessageREST)
	api.Delete("/chat/messages/:id", auth, controller.DeleteChatMessageREST)
}
