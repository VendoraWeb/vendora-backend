# Alur Dana Vendora

Dokumen ini menjelaskan alur dana yang **berlaku di kode saat ini**: kapan dana pembeli ditahan di escrow, kapan cair ke penjual, kapan dikembalikan, dan apa yang tercatat di ledger. Semua angka dan aturan diambil dari kode, bukan rencana.

Sumber utama di kode:

| Hal | Berkas |
|---|---|
| Periode (batas bayar, konfirmasi, auto-selesai, retur) | `controller/escrow_periods.go` |
| Hold, release, refund, rumus pembagian dana | `controller/transaction.go` (`holdEscrowFunds`, `releaseEscrowFunds`, `refundEscrowAndRestoreStock`, `escrowSplit`) |
| Teks keterangan baris ledger | `controller/escrow_ledger.go` |
| Komplain dan keputusan admin | `controller/dispute.go` |
| Model data | `model/transaction.go` (`Transaction`, `WalletLedger`, `Dispute`), `model/shop.go` |
| Test yang menjaga alur ini | `controller/escrow_periods_test.go`, `controller/money_flow_integration_test.go` (Skenario 26) |

---

## 1. Status escrow

Escrow hanya memakai empat status. Fase 3 tidak menambah atau mengubah status apa pun.

| `escrow_status` | Arti | Saldo yang terpengaruh |
|---|---|---|
| `unpaid` | Pesanan dibuat, pembeli belum membayar | Tidak ada |
| `held` | Pembayaran terverifikasi; dana ditahan di Escrow Admin | Saldo tertahan (`escrow_balance`) penjual bertambah |
| `released` | Dana cair ke penjual | Saldo tertahan berkurang, Saldo Aktif (`balance`) bertambah |
| `refunded` | Dana dikembalikan ke pembeli | Saldo tertahan berkurang; penjual tidak menerima apa pun |

Status pesanan (`status`) yang terkait: `pending_payment`, `pending`, `paid` (dikemas), `shipped`, `disputed`, `success`, `cancelled`.

## 2. Diagram alur

```
Checkout ──(bayar instan, bawaan)──────────────┐
   │                                           ▼
   └─(wait_payment)→ pending_payment/unpaid ─bayar→ pending/held ──penjual konfirmasi→ paid/held
                         │                         │                                 │
                         │ lewat 15 menit           │ lewat 24 jam tanpa konfirmasi   │ penjual kirim
                         ▼                         ▼  atau dibatalkan                 ▼
                  cancelled/unpaid          cancelled/refunded               shipped/held
                  (tanpa ledger)            (escrow_refund)                     │
                                                                               ├─ pembeli "Pesanan Diterima" ─→ success/released
                                                                               ├─ 7 hari tanpa konfirmasi/komplain ─→ success/released (auto_completed)
                                                                               └─ pembeli komplain ─→ disputed/held (dana beku)
                                                                                     ├─ admin "release" ─→ success/released
                                                                                     └─ admin "refund"  ─→ cancelled/refunded
```

## 3. Periode

Semua periode ada di satu tempat, `controller/escrow_periods.go`. Nilai di bawah adalah bawaan kode.

| Konstanta / fungsi | Nilai bawaan | Bisa ditimpa env | Dipakai untuk |
|---|---|---|---|
| `PaymentWindow` | 15 menit | Tidak | Batas bayar pesanan `pending_payment` |
| `PendingConfirmDuration()` (`DefaultPendingConfirm`) | 24 jam | `PENDING_CONFIRM_TIMEOUT_HOURS` | Batas penjual mengonfirmasi pesanan yang sudah dibayar |
| `AutoCompleteDuration()` (`DefaultAutoComplete`) | **7 hari** (168 jam) | `AUTO_COMPLETE_HOURS` | Pesanan `shipped` otomatis selesai, dana cair |
| `DisputeWindow()` | sama dengan `AutoCompleteDuration()` | ikut `AUTO_COMPLETE_HOURS` | Periode retur/komplain |
| `AutoSweepMinInterval` | 1 menit | Tidak | Jeda minimum penyapu "lazy" per instance (auto-selesai dipicu `GET /api/transactions`; pesanan belum dibayar dipicu `GET /api/products` dan `GET /api/transactions`) |
| `AutoCompleteWorkerInterval` | 5 menit | Tidak | Penyapu berkala bila server dijalankan lewat `main.go` |
| `UnpaidSweepGrace` | 1 menit | Tidak | Penyapu pesanan belum dibayar hanya membatalkan pesanan yang batas bayarnya lewat **lebih dari** jeda ini, supaya tidak balapan dengan pembeli yang sedang membayar tepat di batas 15 menit |
| `UnpaidSweepBatch` | 100 | Tidak | Maksimal pesanan belum dibayar yang dibatalkan per sapuan; sisanya di sapuan berikutnya |
| `UnpaidSweepTimeout` | 3 detik | Tidak | Batas waktu satu sapuan sinkron di dalam permintaan pengguna |

### Penyapu pesanan belum dibayar (`controller/unpaid_sweep.go`)

- **Pemicu:** awal `GET /api/products` dan `GET /api/transactions`, paling sering sekali per `AutoSweepMinInterval` per instance. Berjalan **sinkron** (bukan goroutine) dengan timeout `UnpaidSweepTimeout`, karena fungsi Vercel bisa dibekukan setelah respons dikirim.
- **Filter:** `status = pending_payment`, `escrow_status = unpaid`, `payment_expires_at` ada dan ≤ sekarang − `UnpaidSweepGrace`. Urut dari batas bayar paling lama, paling banyak `UnpaidSweepBatch`.
- **Per pesanan** (`expireUnpaidOrder`, dipakai juga oleh `GET /api/payment/:id/status`): update bersyarat `{_id, status: pending_payment}` → `cancelled`/`unpaid`. Hanya pemanggil yang berhasil mengubah dokumen yang mengembalikan stok dan kuota voucher serta mengirim notifikasi "Batas Pembayaran Habis" ke pembeli. Dua sapuan bersamaan (atau sapuan + status pembayaran) tidak pernah mengembalikan stok ganda.
- **Gagal atau timeout:** dicatat di log sebagai kategori saja (`timeout` / `galat database`, plus jumlah pesanan yang sudah dibatalkan), tanpa data pelanggan. Handler tetap dilanjutkan dan tidak mengembalikan error. Panic dipulihkan.
- `GET /api/payment/:id/status` tetap membatalkan tepat di batas 15 menit (tanpa jeda), karena pemintanya adalah pembeli sendiri.

Nilai env berupa jam dan boleh pecahan (misalnya `72` atau `0.5`). Nilai kosong, bukan angka, nol, atau negatif diabaikan, dan nilai bawaan yang dipakai.

**Catatan tentang "3 hari":** panduan pengembangan menyebut auto-selesai 3 hari. Itu keliru. Nilai yang berlaku di kode adalah **7 hari** dan dapat ditimpa lewat `AUTO_COMPLETE_HOURS`. Teks halaman Bantuan (`frontend/bantuan.html`) juga menyebut 7 hari, dan notifikasi "Pesanan Dikirim" ke pembeli menghitung jumlah hari dari `AutoCompleteDuration()`.

## 4. Rumus pembagian dana per ruko

Satu pesanan selalu berisi barang dari satu ruko. Pembagian dihitung oleh `escrowSplit` di `controller/transaction.go`. Rumus ini dipakai oleh hold, release, refund, ringkasan dompet, dan penarikan.

```
Gross   = harga barang ruko × jumlah − potongan voucher ruko
Tax     = round(Gross × tarif komisi pesanan)      ← tarif disimpan saat checkout (paket ruko); kosong = 2,5%
Subsidy = subsidi gratis ongkir yang ditanggung ruko (0 bila tidak ada)

AfterCommission = Gross − Tax                  → NetAmount baris escrow_release
SellerNet       = Gross − Tax − Subsidy        → yang ditahan saat dibayar dan yang masuk Saldo Aktif
```

Aturan yang perlu diingat:

- **Voucher ditanggung penjual.** Potongan voucher mengurangi `Gross`, jadi komisi platform dihitung dari harga setelah voucher. Platform tidak memungut komisi atas uang yang tidak dibayar pembeli.
- **Subsidi gratis ongkir ditanggung penjual**, tetapi **bukan** dasar komisi. Subsidi baru ditagihkan saat dana cair, sebagai baris ledger tersendiri.
- **Ongkir tidak masuk dasar escrow penjual.** Pembeli membayar `Total = Subtotal − Voucher + Ongkir − Subsidi`. Bagian ongkir tidak dicatat di ledger penjual.

### Contoh angka (dipakai juga di test)

Barang Rp 200.000, voucher `HEMAT20` Rp 20.000, ongkir JNE Rp 18.000, gratis ongkir aktif (minimal belanja Rp 100.000, subsidi maksimal Rp 15.000), paket Basic 2,5%.

| Komponen | Nilai |
|---|---|
| Dibayar pembeli | 200.000 − 20.000 + 18.000 − 15.000 = **Rp 183.000** |
| Gross | 200.000 − 20.000 = **Rp 180.000** |
| Tax (2,5%) | **Rp 4.500** |
| Subsidy | min(18.000, 15.000) = **Rp 15.000** |
| AfterCommission | **Rp 175.500** |
| SellerNet (ditahan, lalu masuk Saldo Aktif) | **Rp 160.500** |

## 5. Kejadian dan baris ledger

Ledger disimpan di koleksi `wallet_ledgers` (`model.WalletLedger`). Setiap baris punya `type`, `gross_amount`, `tax_amount`, `net_amount`, dan `description`. Teks `description` dibuat dari angka yang sama dengan kolom jumlah.

| Kejadian | Pemicu di kode | Status sesudah | Baris ledger (per ruko) | Saldo penjual |
|---|---|---|---|---|
| **Dibayar** | Checkout bawaan (bayar instan), atau `POST /api/payment/:id/pay` untuk `wait_payment` | `pending` / `held` | `escrow_hold`: gross = Gross, tax = Tax, net = SellerNet | `escrow_balance` += SellerNet |
| **Dana cair** | Pembeli `confirm-received`; auto-selesai; admin memutuskan sengketa `release` | `success` / `released` | `escrow_release`: gross = Gross, tax = Tax, net = AfterCommission. Bila ada subsidi, tambah `shipping_subsidy`: gross = Subsidy, net = −Subsidy | `escrow_balance` −= SellerNet; `balance` += SellerNet |
| **Batal sebelum dikirim** | Pembeli/penjual membatalkan, batas konfirmasi 24 jam lewat, atau admin `cancel-stale` | `cancelled` / `refunded` | `escrow_refund`: gross = Gross, tax = 0, net = Gross | `escrow_balance` −= SellerNet. Stok dan kuota voucher dikembalikan |
| **Refund karena sengketa** | Admin memutuskan sengketa `refund` | `cancelled` / `refunded` | `escrow_refund` seperti di atas | `escrow_balance` −= SellerNet. Stok dan kuota voucher **tidak** dikembalikan (barang sudah dikirim) |
| **Admin membatalkan pesanan yang sudah dikirim** | `PUT /api/transaction/:id/status` oleh admin | `cancelled` / `refunded` | `escrow_refund` seperti di atas | `escrow_balance` −= SellerNet. Stok tidak dikembalikan; kuota voucher tidak dikembalikan |
| **Batas bayar lewat** | `GET /api/payment/:id/status` setelah 15 menit, atau penyapu lazy (`GET /api/products` / `GET /api/transactions`) setelah 15 menit + 1 menit jeda | `cancelled` / `unpaid` | Tidak ada (dana belum pernah ditahan) | Tidak berubah. Stok dan kuota voucher dikembalikan tepat sekali; pembeli mendapat notifikasi |
| **Penarikan saldo** | `POST /api/wallet/withdraw` | (pesanan tidak berubah) | `withdrawal`: gross = net = nominal, nomor rekening disamarkan | `total_withdrawn` += nominal |

Invarian yang dijaga test:

- `escrow_release.net + shipping_subsidy.net = escrow_hold.net` (yang cair sama dengan yang ditahan).
- Refund tidak pernah membuat baris `escrow_release` maupun `shipping_subsidy`. Subsidi tidak ditagihkan ke penjual bila pesanan di-refund.
- Auto-selesai yang dipanggil berulang tidak menambah baris ledger (klaim status atomik).
- Setiap pesanan punya paling banyak satu baris per `type`.

Contoh ledger untuk angka di bagian 4:

| Alur | Baris | gross | tax | net |
|---|---|---|---|---|
| Release | `escrow_hold` | 180.000 | 4.500 | 160.500 |
| | `escrow_release` | 180.000 | 4.500 | 175.500 |
| | `shipping_subsidy` | 15.000 | 0 | −15.000 |
| Refund | `escrow_hold` | 180.000 | 4.500 | 160.500 |
| | `escrow_refund` | 180.000 | 0 | 180.000 |

## 6. Sengketa (komplain)

- **Kapan bisa diajukan:** hanya oleh pembeli pesanan itu, saat status `shipped` dan escrow masih `held`. Artinya komplain hanya bisa diajukan dalam **periode retur, yang sama dengan periode auto-selesai** (bawaan 7 hari sejak dikirim).
- **Efek saat diajukan:** status menjadi `disputed` dan `auto_complete_at` dihapus. Dana beku: tidak bisa auto-selesai, pembeli tidak bisa menekan "Pesanan Diterima" (409), dan penjual tidak bisa mengubah status.
- **Nilai yang disengketakan** (`Dispute.Amount`) adalah nilai barang setelah voucher.
- **Penjual** boleh memberi tanggapan dan memperbaruinya selama komplain masih terbuka.
- **Keputusan admin** wajib disertai catatan, dan hanya satu keputusan yang berlaku (klaim atomik):
  - `release`: dana cair ke penjual, sama seperti pesanan diterima. Hasilnya `success` / `released`.
  - `refund`: dana dikembalikan ke pembeli. Hasilnya `cancelled` / `refunded`.

## 7. Saldo di dompet penjual

`GET /api/wallet/summary?shop_id=` menghitung ulang angka dari transaksi, bukan dari ledger. Tujuannya supaya data lama tetap akurat. Ledger adalah riwayat mutasi (20 baris terakhir ikut dikirim).

- **Tertahan di Escrow** = jumlah SellerNet pesanan yang belum cair. Pesanan `cancelled` dan `pending_payment` tidak dihitung; pesanan `disputed` dihitung.
- **Saldo Aktif** = jumlah SellerNet pesanan `success`/`released` − total yang sudah ditarik.
- **Komisi dibayar** = jumlah Tax pesanan yang sudah cair.

Penarikan minimal Rp 10.000 dan tidak boleh melebihi Saldo Aktif. Tujuannya adalah rekening tersimpan di ruko (Fase 2.4), atau isian bank pada body permintaan (alur lama).

## 8. Catatan keterbatasan

- **Pembayaran dan penarikan masih simulasi.** `PayTransaction` hanya mencocokkan `payment_token` simulasi; tidak ada gateway pembayaran. Penarikan hanya mencatat baris ledger `withdrawal` dan menaikkan `total_withdrawn`; tidak ada transfer bank. Integrasi asli direncanakan di Fase 4.
- **Nomor rekening belum diverifikasi ulang.** Rekening penarikan disimpan apa adanya setelah validasi format. Belum ada pengecekan ke bank (nama pemilik, nomor aktif), dan mengubah rekening belum meminta OTP atau kata sandi.
- **Periode retur sama dengan periode auto-selesai.** Tidak ada masa retur terpisah setelah pesanan selesai. Setelah pembeli menekan "Pesanan Diterima" atau pesanan auto-selesai, komplain tidak bisa diajukan lagi.
- **Pesanan belum dibayar yang kedaluwarsa** dibatalkan oleh penyapu lazy (lihat bagian 3) atau saat status pembayarannya diminta. Bila tidak ada lalu lintas ke `GET /api/products` atau `GET /api/transactions`, stok pesanan itu tetap terpotong sampai permintaan berikutnya. Gerbang "sekali per menit" berlaku per instance; beberapa instance Vercel bisa menyapu bersamaan, dan itu aman karena pembatalan atomik. Bila ada lebih dari 100 pesanan kedaluwarsa, sisanya diproses di sapuan berikutnya.
- **Penyapu auto-selesai di Vercel bisa tidak selesai (pekerjaan lanjutan).** `maybeSweepAutoComplete()` menjalankan `go AutoCompleteDueOrders()` sebagai goroutine setelah dipicu `GET /api/transactions`. Di Vercel, fungsi serverless dapat dibekukan segera setelah respons dikirim, sehingga goroutine itu bisa terhenti di tengah jalan atau tidak berjalan sama sekali. Karena klaim statusnya atomik, sapuan yang terpotong tidak merusak data, tetapi pesanan `shipped` yang jatuh tempo bisa terlambat selesai, dan pesanan `pending` yang lewat batas konfirmasi bisa terlambat dibatalkan. Usulan lanjutan: jalankan secara sinkron seperti penyapu pesanan belum dibayar, atau pindahkan ke Vercel Cron yang memanggil endpoint khusus. Perilakunya sengaja tidak diubah di fase ini.
- **Bagian ongkir** dari pembayaran pembeli tidak dicatat di ledger penjual, karena belum ada integrasi kurir asli.
