# Vendora Backend — E-Commerce & Virtual Shophouse API

Backend REST API untuk platform e-commerce **Vendora** (sewa ruko virtual, katalog produk bervariasi, checkout multi-kurir, rekening bersama **Escrow**, dompet penjual, pelacakan peta, komplain/dispute, tiket bantuan CS, chat real-time polling + media, notifikasi, dan verifikasi OTP Email/WhatsApp).

- **Production API:** `https://vendora-backend-zeta.vercel.app/api`
- **Live Frontend:** `https://www.vendorashop.my.id`
- **Stack:** Go 1.21 · Fiber v2 · MongoDB Atlas (`mongo-driver`) · Bcrypt · Vercel Serverless (`api/index.go`)

---

## Struktur Direktori

```text
backend/
├── api/index.go              # Entrypoint Vercel Serverless (Fiber adaptor + BodyLimit 10 MB + recover)
├── chathub/                  # Inti hub WebSocket "1 server untuk semua" (Hub RWMutex, protokol frame JSON, aturan murni)
├── cmd/
│   ├── chatserver/main.go    # Server WebSocket chat terpisah (always-on, Render/Railway/lokal, berbagi sesi & MongoDB)
│   └── migrate/main.go       # Utilitas migrasi data
├── Dockerfile.chatserver     # Container build server chat terpisah
├── render.yaml               # Blueprint deploy server chat ke Render
├── main.go                   # Entrypoint server lokal + AutoCompleteWorker
├── config/db.go              # Koneksi MongoDB, loader .env lokal, dan seed akun demo
├── url/
│   ├── route.go              # Registrasi seluruh rute API, CORS terpusat, dan middleware RBAC
│   └── route_test.go         # Uji whitelist CORS & guard 401 seluruh rute privat
├── model/                    # Struct & skema koleksi MongoDB (User, Shop, Product, Transaction, Dispute, WalletLedger, Message, ChatMedia, Notification, OTPChallenge, Report, SupportTicket)
│   └── product_test.go       # Uji perhitungan harga efektif & promo
├── helper/                   # HTTP response helper, masking PII, generator/hash OTP, pengirim SMTP/Resend/Fonnte/Twilio
│   ├── helper_test.go
│   └── otp_test.go
└── controller/               # Business logic CRUD & pengujian otomatis
    ├── admin.go              # Ekspor CSV transaksi (anti-CSV injection), moderasi produk, laporan pelanggaran
    ├── chat.go               # Chat pembeli ↔ penjual, media foto, inbox & unread counter
    ├── dispute.go            # Komplain pesanan & keputusan refund/release Escrow
    ├── notification.go       # Notifikasi personal & broadcast + sanitasi link anti-XSS
    ├── otp.go                # Login, kirim/verifikasi OTP, dan reset kata sandi
    ├── product.go            # CRUD produk & validasi variasi multi-grup
    ├── session.go            # Token sesi Bearer (SHA-256), middleware AuthOptional/RequireAuth/RequireRole/RequireAdmin
    ├── shop.go               # CRUD ruko, tarif sewa, perpanjangan, persetujuan status & penangguhan
    ├── ticket.go             # Tiket bantuan CS & balasan admin
    ├── transaction.go        # Checkout, pembayaran real-time, transisi status, Escrow, tracking peta, wallet & auto-complete worker
    ├── escrow_periods.go     # Satu-satunya tempat periode alur dana (batas bayar, konfirmasi, auto-selesai = periode retur)
    ├── escrow_ledger.go      # Teks keterangan baris ledger escrow (angka dari escrowSplit yang sama)
    ├── unpaid_sweep.go       # Penyapu lazy pesanan belum dibayar yang lewat batas bayar (stok & voucher kembali)
    ├── money_flow_integration_test.go # Skenario 26: alur dana end-to-end (release, refund sengketa, auto-selesai, voucher + gratis ongkir)
    ├── user.go               # Registrasi, profil, daftar pengguna (PII masked untuk admin), ban user
    ├── scenarios_test.go     # Skenario 01–10: uji unit & keamanan offline (CI-safe)
    └── crud_integration_test.go # Skenario 11–16: uji integrasi CRUD & Escrow end-to-end (DB sementara terisolasi)
```

---

## Ringkasan Endpoint API (CRUD & Layanan Inti)

| Modul | Method & Endpoint | Akses | Fungsi |
|---|---|---|---|
| **Akun & Auth** | `POST /api/register`, `POST /api/login`, `POST /api/logout` | Publik | Registrasi (buyer/seller), login token Bearer, logout |
| | `GET /api/me`, `PUT /api/user/profile` | Auth | Baca & perbarui profil akun |
| | `POST /api/auth/reset/start`, `/otp/send`, `/otp/verify`, `/reset/complete` | Publik | Lupa kata sandi via OTP Email (SMTP/Resend) atau WhatsApp (Fonnte) |
| | `GET /api/users`, `PUT /api/user/:id/ban` | Admin | Daftar pengguna (PII disamarkan) & blokir/cabut sesi |
| **Ruko (Shop)** | `GET /api/shops`, `GET /api/shop/:id`, `GET /api/rent/quote` | Publik | Read daftar/detail ruko & kalkulasi tarif sewa |
| | `GET /api/shop/mine`, `POST /api/shop/rent` | Auth / Seller | Baca ruko milik sendiri & Create pengajuan sewa ruko |
| | `PUT /api/shop/:id`, `PUT /api/shop/:id/renew` | Owner / Admin | Update profil ruko & perpanjang masa sewa |
| | `PUT /api/shop/:id/status`, `DELETE /api/shop/:id` | Admin | Aktivasi/tangguhkan ruko & Delete ruko beserta produknya |
| **Produk** | `GET /api/products`, `GET /api/product/:id`, `GET /api/products/sold` | Publik | Read katalog aktif, detail produk & jumlah terjual |
| | `POST /api/product`, `PUT /api/product/:id`, `DELETE /api/product/:id` | Seller / Admin | Create, Update (harga/promo/variasi/stok), Delete produk |
| | `GET /api/admin/products`, `PUT /api/admin/product/:id/visibility` | Admin | Moderasi & sembunyikan/tampilkan produk |
| **Transaksi & Escrow** | `GET /api/couriers`, `POST /api/checkout` | Publik / Auth | Daftar kurir & Create pesanan + potong stok atomik |
| | `GET /api/transactions`, `GET /api/transaction/:id`, `GET /api/transaction/:id/track` | Auth | Read riwayat/detail pesanan & pelacakan peta kurir |
| | `POST /api/payment/:id/pay`, `GET /api/payment/:id/status` | Auth | Pembayaran token & status pembayaran real-time |
| | `PUT /api/transaction/:id/status`, `POST /api/transaction/:id/confirm-received` | Auth | Update status (pending → paid → shipped → success/cancelled) & cairkan Escrow |
| | `GET /api/wallet/summary`, `POST /api/wallet/withdraw` | Seller / Admin | Ringkasan saldo Escrow/aktif & tarik saldo ke rekening |
| | `GET /api/admin/transactions/export`, `POST /api/admin/transactions/cancel-stale` | Admin | Ekspor CSV (anti-formula injection) & batalkan pesanan macet |
| **Komplain (Dispute)** | `POST /api/disputes`, `GET /api/disputes`, `PUT /api/dispute/:id/reply`, `PUT /api/dispute/:id/resolve` | Auth / Admin | Ajukan komplain, tanggapan penjual, keputusan refund/release Escrow |
| **Voucher Toko** | `GET/POST /api/shop/vouchers`, `PATCH/DELETE /api/shop/vouchers/:id` | Seller | Kelola voucher ruko (persen dengan batas rupiah atau potongan tetap, kuota, batas per pembeli, masa berlaku) |
| | `POST /api/vouchers/validate`; `POST /api/checkout` dengan `vouchers: {shop_id: kode}` | Auth | Pratinjau potongan; checkout menghitung ulang di server. Diskon ditanggung penjual, komisi 2,5% dari harga setelah diskon |
| **Gratis Ongkir** | `PATCH /api/shop/free-shipping` | Seller | Aktif/nonaktif, minimal belanja (setelah voucher), batas subsidi. Subsidi = min(ongkir, batas), dipotong dari saldo penjual saat cair (ledger `shipping_subsidy`); `free_shipping` ikut di data ruko publik |
| **Paket Sewa** | `GET /api/plans`, `GET /api/rent/quote?days=&plan=&new=1`; `POST /api/admin/plans`, `PATCH /api/admin/plans/:id` | Publik / Admin | Paket bertingkat (harga per 30 hari, batas produk, komisi, fitur, uji coba sekali per penjual). Sewa & perpanjang menerima `plan`; komisi disimpan per transaksi (`commission_rate`). Paket bawaan "basic" = tarif lama (Rp 15.000/hari, 2,5%); ruko lama dipetakan ke paket bawaan saat startup |
| **Analitik Penjual** | `GET /api/shop/analytics?from=&to=&group=day\|week`; `POST /api/shops/:id/visit` | Seller (paket dengan fitur `analytics`) / Publik | Agregasi MongoDB untuk ruko sendiri saja: omzet (barang setelah voucher), pesanan, rasio batal & komplain, produk terlaris, pesanan per status, rating, kunjungan harian (penghitung tanpa data pengunjung) |
| **Langkah Awal Penjual** | `GET /api/shop/mine` (field `onboarding`, `payout_account`); `PATCH /api/shop/payout-account` | Seller (ruko sendiri) | Lima langkah dihitung dari data yang ada (ruko aktif, produk pertama, tampilan ruko, rekening penarikan, voucher pertama). Langkah yang butuh fitur paket yang tidak dimiliki ditandai `locked` (opsional, tidak dihitung). Rekening penarikan (simulasi) disimpan di dokumen ruko; nomor lengkap tidak pernah dikirim ke klien (`json:"-"`), pemilik hanya melihat versi tersamar. `POST /api/wallet/withdraw` tanpa `bank_name`/`account_number` memakai rekening tersimpan |
| **Tampilan Ruko** | `PATCH /api/shop/theme` (body `{"reset": true}` untuk bawaan) | Seller (paket dengan fitur `customization`) | Warna hex, 3 preset tata letak, logo/banner https, tagline teks, handle Instagram/TikTok, situs https. Tanpa CSS/HTML bebas; warna teks otomatis kontras ≥ 4,5:1. `theme` ikut di data ruko publik |
| **Badge Toko Terpercaya** | `POST /api/admin/shops/recompute-tiers`; `GET /api/shop/tier` | Admin / Seller | Penilaian ulang semua ruko (idempoten, cocok untuk cron harian); penjual melihat syarat yang belum terpenuhi. Ambang: env `TIER_WINDOW_DAYS`, `TIER_MIN_ORDERS`, `TIER_MIN_RATING`, `TIER_MIN_RATING_COUNT`, `TIER_MAX_DISPUTE_LOST`. Perubahan dicatat di `tier_changes` |
| **Wishlist & Ikuti Toko** | `GET /api/wishlist`, `POST/DELETE /api/wishlist/:product_id` | Auth | Simpan produk (idempoten, maks. 200), tandai produk yang tidak tersedia |
| | `POST/DELETE /api/shops/:id/follow`, `GET /api/me/following` | Auth | Ikuti toko; `follower_count` diperbarui atomik; pengikut dapat notifikasi produk baru |
| **Ulasan & Rating** | `GET /api/products/:id/reviews`, `POST /api/reviews`, `GET /api/reviews/mine` | Publik / Auth | Daftar ulasan + ringkasan rating; pembeli pesanan `success` mengulas sekali per produk per pesanan |
| | `POST /api/reviews/:id/reply`, `PATCH /api/admin/reviews/:id/hide` | Pemilik ruko / Admin | Balasan penjual (sekali) & moderasi ulasan; rata-rata di `Product`/`Shop` dihitung ulang |
| **Tiket CS & Laporan** | `POST /api/tickets`, `GET /api/tickets`, `PUT /api/ticket/:id/reply` | Auth / Admin | Buat & balas tiket bantuan CS |
| | `POST /api/reports`, `GET /api/admin/reports`, `PUT /api/admin/report/:id/resolve` | Publik / Admin | Laporan pelanggaran produk/toko & penyelesaian moderator |
| **Alur Dana (Escrow)** | `POST /api/payment/:id/pay`, `POST /api/transaction/:id/confirm-received`, `PUT /api/transaction/:id/status`, `POST /api/disputes`, `PUT /api/dispute/:id/resolve`, `GET /api/wallet/summary` | Pembeli / Penjual / Admin | Dokumentasi lengkap di [`docs/ALUR_DANA.md`](docs/ALUR_DANA.md): status `unpaid → held → released/refunded`, ledger per kejadian, rumus voucher & gratis ongkir. Periode di `controller/escrow_periods.go`: batas bayar 15 menit, konfirmasi penjual 24 jam (env `PENDING_CONFIRM_TIMEOUT_HOURS`), auto-selesai **7 hari** (env `AUTO_COMPLETE_HOURS`) yang juga menjadi periode retur/komplain. Pesanan belum dibayar yang lewat batas bayar dibatalkan otomatis oleh penyapu lazy di `GET /api/products` / `GET /api/transactions` |
| **Chat & Notifikasi** | `POST /api/chat/send`, `GET /api/chat/history`, `GET /api/chat/inbox`, `GET /api/chat/unread`, `POST /api/chat/read`, `GET /api/chat/media/:id` | Auth / Media | Pesan teks + foto (max 3 MB), inbox & status baca |
| | `WS /ws` (`cmd/chatserver`), `GET /api/chat/room/history`, `POST /api/chat/room/send`, `PATCH/DELETE /api/chat/messages/:id` | Auth (RBAC ruang) | Chat real-time 1 server (Grup Pemilik Ruko, Ruang Sengketa 3 Pihak, DM), presence online, reply, edit & soft-delete terkunci saat sengketa |
| | `GET /api/notifications`, `POST /api/notifications`, `PUT /api/notifications/:id/read`, `PUT /api/notifications/read-all` | Auth | Baca, buat promo/pengumuman, tandai dibaca |

---

## Chat Real-Time ("1 Server untuk Semua")

Modul chat Vendora menggabungkan pola arsitektur **Netpro Modul 8** (satu server pusat melayani banyak client bersamaan) dengan kebutuhan e-commerce ruko virtual dan escrow. Server chat berjalan sebagai proses Go terpisah (`cmd/chatserver`) yang **berbagi MongoDB Atlas dan koleksi `sessions` yang sama** dengan backend REST Vercel; bila server WebSocket belum aktif, browser otomatis memakai *fallback* polling REST.

### Pemetaan Konsep Netpro Modul 8 ke Web

| Netpro Modul 8 (Python / Tkinter) | Implementasi di Vendora (Go / Web) |
|---|---|
| Socket TCP | WebSocket (`github.com/gorilla/websocket`) pada endpoint `/ws` |
| Satu thread per client | Satu goroutine baca + satu goroutine `WritePump` per koneksi |
| `clients` dict + `RLock` | `chathub.Hub` dengan peta ruang + `sync.RWMutex` |
| Broadcast: salin daftar dalam lock, kirim di luar lock | `Hub.Broadcast`: snapshot `[]*Client` di dalam `RLock`, enqueue non-blocking di luar lock (antrean terbatas 64 frame agar client lambat tidak menahan client lain) |
| Framing UTF-8 + newline & perintah `/users`, `/error` | Satu frame JSON per pesan dengan field `type` (`auth`, `join`, `send`, `edit`, `delete`, `read`, `typing`, `presence`, `ack`, `error`) |
| Nickname unik | Identitas diverifikasi dari sesi login (`sessions` SHA-256) lewat frame `auth` pertama — **tanpa** menaruh token di URL |
| `log_chat.txt` | Koleksi `messages` di MongoDB (didukung Change Stream + fallback sync ruang aktif untuk pesan foto dari REST) |
| Tkinter GUI | Dock chat HTML/JS (`frontend/js/controller/chat.js`) |

### Diagram Alur & Ruang Chat

```text
Browser (Pembeli / Penjual / Admin)
   ├── WebSocket /ws ──► cmd/chatserver (1 proses, chathub.Hub in-memory)
   │                        ├─ Frame 1: {"type":"auth","token":"vdr_..."} → verifikasi SHA-256 ke sessions
   │                        ├─ Ruang 1: group:community     (Forum Komunitas Vendora: Pembeli + Penjual + Admin)
   │                        ├─ Ruang 2: group:owners        (Grup Pemilik Ruko: khusus Seller + Admin)
   │                        ├─ Ruang 3: conv:<shop>:<buyer> (DM Pembeli ↔ Penjual)
   │                        └─ Ruang 4: conv:<shop>:<buyer> (Ruang Sengketa 3 Pihak: Admin boleh masuk hanya saat status sengketa "open")
   └── REST Fallback ──► Backend Vercel (/api/chat/*) ──► MongoDB Atlas (messages, chat_media, disputes)
                                                              ▲
                                               Change Stream / fallback sync
```

> **Aturan Bukti Sengketa:** Begitu sengketa dibuka pada percakapan `(shop_id, buyer_id)`, seluruh aksi `edit` dan `delete` di percakapan tersebut dikunci (`chat_locked_dispute`) dan riwayat audit (`edit_history`, `original_text`) disimpan di MongoDB tanpa diekspos ke klien biasa. *(Catatan jujur: mekanisme penguncian edit/hapus chat otomatis saat sengketa escrow dibuka tidak ditemukan padanan langsung dalam pencarian ini dan masih perlu verifikasi lanjutan.)*

### Tabel CRUD Fitur Chat

| Operasi CRUD | Aksi di Vendora | Jalur WebSocket / Endpoint REST | Aturan Bisnis Server |
|---|---|---|---|
| **Create** | Kirim pesan teks, balas pesan (`reply_to`), kirim foto (maks. 3 MB), salam otomatis & pesan sistem sengketa | Frame `send` / `POST /api/chat/room/send` / `POST /api/chat/send` | Maks. 2.000 karakter, verifikasi target `reply_to` berada di ruang yang sama, hak akses ruang dicek di server |
| **Read** | Baca riwayat ruang, kotak masuk pembeli/penjual, penghitung belum dibaca, daftar pengguna online (`presence`) | Frame `join` (`presence`) / `GET /api/chat/room/history`, `/chat/history`, `/chat/inbox`, `/chat/unread`, `/chat/media/:id` | Buyer ditolak dari `group:owners`; Admin hanya dapat bergabung ke percakapan yang memiliki sengketa `open` |
| **Update** | Edit isi pesan & tandai pesan dibaca (centang biru) | Frame `edit`, `read` / `PATCH /api/chat/messages/:id`, `POST /api/chat/read` | Hanya pengirim asli dalam batas waktu 15 menit (`CHAT_EDIT_WINDOW_MINUTES`), teks lama dicatat ke `edit_history`, ditolak saat terkunci sengketa |
| **Delete** | Hapus lunak (*soft delete*) pesan | Frame `delete` / `DELETE /api/chat/messages/:id` | Teks tampil sebagai `"Pesan telah dihapus"`, isi asli disimpan pada `original_text` untuk audit, ditolak saat terkunci sengketa |

### Menjalankan Server Chat Lokal & Variabel Lingkungan

```powershell
# Terminal 1: Backend REST (port 8081)
go run .

# Terminal 2: Server WebSocket Chat "1 Server untuk Semua" (port 8082)
go run ./cmd/chatserver
```

Variabel lingkungan `cmd/chatserver` (lihat `.env.example` untuk template, jangan pernah commit `.env`):
- `MONGO_URI` & `DB_NAME`: database MongoDB Atlas yang sama dengan backend REST
- `CHAT_PORT` (cadangan `PORT`, bawaan `8082`): port server WebSocket (`/ws` & `/health`)
- `CORS_ORIGINS`: daftar origin tambahan yang diizinkan pada pemeriksaan Origin WebSocket
- `CHAT_MAX_CONNS_PER_USER` (bawaan `5`): batas koneksi WebSocket bersamaan per akun
- `CHAT_EDIT_WINDOW_MINUTES` (bawaan `15`): batas menit edit/hapus pesan sebelum sengketa

---

## Menjalankan Server Lokal

1. Salin `.env.example` menjadi `.env` dan isi kredensial MongoDB Atlas serta penyedia OTP:
   ```powershell
   Copy-Item .env.example .env
   ```
2. Jalankan server lokal (default `http://localhost:8081` sesuai `PORT` di `.env`):
   ```powershell
   go run .
   ```

---

## Pengujian Otomatis & Laporan Code Coverage (Proyek 2)

Tersedia **16 skenario pengujian otomatis** yang mencakup validasi autentikasi/RBAC, keamanan anti-XSS & anti-exploit harga negatif, matriks transisi Escrow, hingga pengujian integrasi **CRUD end-to-end** terhadap seluruh koleksi utama.

### 1. Mode Offline / CI (Tanpa Database)
Menjalankan Skenario 01–10 dan seluruh unit test (`model`, `helper`, `url`, `controller`):
```powershell
go vet ./...
go test -v -cover ./...
```

### 2. Mode Integrasi CRUD Penuh + Generate Laporan Coverage
Menjalankan seluruh **16 skenario** termasuk Skenario 11–16 pada **database sementara terisolasi (`vdr_test_*`)** yang otomatis dihapus saat tes selesai (dilindungi *safety guard* agar tidak pernah menyentuh database produksi `vendora_db`):
```powershell
$env:VENDORA_INTEGRATION_TEST = "1"
go test -count=1 -timeout 30m -coverpkg "./chathub,./controller,./helper,./model,./url" -coverprofile "coverage.out" ./chathub ./controller ./helper ./model ./url
go tool cover -func coverage.out
go tool cover -html coverage.out -o coverage.html
```

### Hasil Empiris Code Coverage Terakhir
| Package | Statement Tercakup | Persentase |
|---|---|---|
| `vendora/model` | 3 / 3 | **100,0%** |
| `vendora/url` | 94 / 94 | **100,0%** |
| `vendora/controller` | 1.846 / 2.571 | **71,8%** |
| `vendora/helper` | 103 / 182 | **56,6%** *(sisanya pemanggil jaringan eksternal SMTP/Resend/Fonnte/Twilio)* |
| **Total Core Backend** | **2.046 / 2.850** | **71,8%** |
