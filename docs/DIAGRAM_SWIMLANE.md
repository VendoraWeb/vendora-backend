# Diagram Swimlane Alur Kerja Vendora

Dokumen ini memuat spesifikasi dan diagram swimlane resmi untuk aplikasi **Vendora** (marketplace ruko virtual murni daring) yang digunakan pada laporan Proyek 2 dan bimbingan. Seluruh alur, peran, dan batas waktu merujuk langsung pada implementasi backend dan frontend Vendora saat ini.

## 1. Peran (Role) dan Lajur Swimlane

Vendora memiliki **3 role pengguna** (`buyer`, `seller`, `admin`) yang konsisten di backend maupun frontend (`frontend/js/main.js`, `frontend/js/controller/auth.js`, `frontend/js/controller/account.js`, `frontend/js/controller/chat.js`, `frontend/js/controller/dashboard.js`). Pada diagram ditambahkan satu lajur **Sistem** sebagai aktor otomatis (backend, escrow, penyapu pesanan kedaluwarsa, dan notifikasi).

Urutan lajur tetap dari kiri ke kanan:

| Urutan | Lajur | Warna | Keterangan |
|---|---|---|---|
| 1 | Pembeli (`buyer`) | Teal | Mendaftar melalui `/api/register` |
| 2 | Sistem | Abu-abu | Bukan role pengguna, hanya aktor otomatis |
| 3 | Penjual (`seller`) | Ungu | Mendaftar melalui `/api/register` |
| 4 | Admin (`admin`) | Coral | Tidak dapat mendaftar melalui API; dibuat melalui database/seed |

> **Catatan:**
> - Nilai `"system"` pada `backend/controller/chat_service.go` adalah pengirim pesan otomatis di ruang chat, bukan role pengguna.
> - Setiap lajur yang digambar wajib memiliki minimal satu langkah. Apabila suatu lajur tidak terlibat dalam sebuah diagram (seperti Admin pada Diagram 2), lajur tersebut dihapus agar tidak dibiarkan kosong.

---

## 2. Diagram 1: Daftar Seller, Sewa Ruko, Produk, dan Interaksi Pembeli

Diagram ini sudah menerapkan **Koreksi 1 (wajib)** sehingga lajur Pembeli tidak kosong: setelah produk tampil di katalog, pembeli menjelajahi katalog, menggunakan wishlist, serta menghubungi penjual melalui ruang chat DM Pembeli ↔ Penjual.

### Urutan Langkah

1. **[Penjual]** Daftar seller — isi data dan OTP
2. **[Sistem]** Buat akun — token sesi Bearer
3. **[Penjual]** Sewa ruko — pilih paket sewa
4. **[Sistem]** Buat pengajuan — status `pending`
5. **[Admin]** Verifikasi ruko — aktif / tangguhkan
6. **[Sistem]** Ruko aktif — kirim notifikasi
7. **[Penjual]** Kelola produk — produk dan voucher
8. **[Sistem]** Cek kuota paket — tampil di katalog
9. **[Pembeli]** Jelajah katalog — cari dan wishlist *(koreksi 1)*
10. **[Pembeli]** Chat penjual — tanya stok produk *(koreksi 1)*
11. **[Penjual]** Balas chat — lewat ruang chat *(koreksi 1)*

### Versi Mermaid

```mermaid
flowchart TB
  subgraph Pembeli
    P1[Jelajah katalog<br/>cari dan wishlist]
    P2[Chat penjual<br/>tanya stok produk]
  end
  subgraph Sistem
    S1[Buat akun<br/>token sesi Bearer]
    S2[Buat pengajuan<br/>status pending]
    S3[Ruko aktif<br/>kirim notifikasi]
    S4[Cek kuota paket<br/>tampil di katalog]
  end
  subgraph Penjual
    J1[Daftar seller<br/>isi data dan OTP]
    J2[Sewa ruko<br/>pilih paket sewa]
    J3[Kelola produk<br/>produk dan voucher]
    J4[Balas chat<br/>lewat ruang chat]
  end
  subgraph Admin
    A1[Verifikasi ruko<br/>aktif / tangguhkan]
  end
  J1 --> S1 --> J2 --> S2 --> A1 --> S3 --> J3 --> S4 --> P1 --> P2 --> J4
```

### Varian Opsional — Koreksi 2 (Gambaran Seluruh Aplikasi)

Jika Diagram 1 dipakai sebagai gambaran menyeluruh aplikasi (bukan hanya alur ruko), tambahkan jalur awal paralel pendaftaran pembeli sejajar dengan pendaftaran penjual:

- **[Pembeli]** Daftar buyer — isi data dan OTP → **[Sistem]** Buat akun dan sesi — token sesi Bearer → berlanjut ke **Jelajah katalog**.

```mermaid
flowchart TB
  subgraph Pembeli
    P0[Daftar buyer<br/>isi data dan OTP]
    P1[Jelajah katalog<br/>cari dan wishlist]
    P2[Chat penjual<br/>tanya stok produk]
  end
  subgraph Sistem
    S0[Buat akun dan sesi<br/>token sesi Bearer]
    S1[Buat akun<br/>token sesi Bearer]
    S2[Buat pengajuan<br/>status pending]
    S3[Ruko aktif<br/>kirim notifikasi]
    S4[Cek kuota paket<br/>tampil di katalog]
  end
  subgraph Penjual
    J1[Daftar seller<br/>isi data dan OTP]
    J2[Sewa ruko<br/>pilih paket sewa]
    J3[Kelola produk<br/>produk dan voucher]
    J4[Balas chat<br/>lewat ruang chat]
  end
  subgraph Admin
    A1[Verifikasi ruko<br/>aktif / tangguhkan]
  end
  P0 --> S0 --> P1
  J1 --> S1 --> J2 --> S2 --> A1 --> S3 --> J3 --> S4 --> P1 --> P2 --> J4
```

---

## 3. Diagram 2: Transaksi dengan Escrow

Diagram ini hanya menampilkan 3 lajur aktif (**Pembeli**, **Sistem**, **Penjual**). Lajur **Admin** dihapus karena tidak terlibat dalam alur transaksi normal.

### Urutan Langkah

1. **[Pembeli]** Checkout — kurir dan voucher
2. **[Sistem]** Buat pesanan — hitung ulang total
3. **[Pembeli]** Bayar — batas 15 menit
4. **[Sistem]** Tahan dana — escrow `held`
5. **[Penjual]** Konfirmasi — batas 24 jam
6. **[Penjual]** Kirim barang — status dikirim
7. **[Pembeli]** Terima barang — auto-selesai 7 hari
8. **[Sistem]** Cairkan dana — ke saldo penjual

### Cabang Proses (Dijelaskan dalam Teks)

1. **Belum dibayar melewati 15 menit:** pesanan otomatis menjadi `cancelled`; stok produk dan kuota voucher dikembalikan oleh penyapu otomatis tanpa mutasi ledger.
2. **Penjual tidak konfirmasi dalam 24 jam, atau pesanan dibatalkan:** status pesanan menjadi `cancelled` dan dana escrow dikembalikan (`refunded`).
3. **Tanpa konfirmasi penerimaan atau pengajuan komplain selama 7 hari setelah barang dikirim:** pesanan otomatis diselesaikan (`success`) dan dana escrow dicairkan (`released`) ke saldo penjual.

### Versi Mermaid

```mermaid
flowchart TB
  subgraph Pembeli
    P1[Checkout<br/>kurir dan voucher]
    P2[Bayar<br/>batas 15 menit]
    P3[Terima barang<br/>auto-selesai 7 hari]
  end
  subgraph Sistem
    S1[Buat pesanan<br/>hitung ulang total]
    S2[Tahan dana<br/>escrow held]
    S3[Cairkan dana<br/>ke saldo penjual]
  end
  subgraph Penjual
    J1[Konfirmasi<br/>batas 24 jam]
    J2[Kirim barang<br/>status dikirim]
  end
  P1 --> S1 --> P2 --> S2 --> J1 --> J2 --> P3 --> S3
```

---

## 4. Diagram 3: Komplain (Dispute)

Diagram ini melibatkan seluruh 4 lajur (**Pembeli**, **Sistem**, **Penjual**, **Admin**) untuk menggambarkan penyelesaian sengketa pesanan yang dana escrow-nya dibekukan.

### Urutan Langkah

1. **[Pembeli]** Ajukan komplain — dalam masa 7 hari
2. **[Sistem]** Bekukan dana — status `disputed`
3. **[Penjual]** Tanggapi — balas komplain
4. **[Admin]** Putuskan — release atau refund
5. **[Sistem]** Jalankan putusan — dana cair / kembali
6. **[Pembeli]** Terima hasil — pesanan selesai/batal

### Versi Mermaid

```mermaid
flowchart TB
  subgraph Pembeli
    P1[Ajukan komplain<br/>dalam masa 7 hari]
    P2[Terima hasil<br/>pesanan selesai/batal]
  end
  subgraph Sistem
    S1[Bekukan dana<br/>status disputed]
    S2[Jalankan putusan<br/>dana cair / kembali]
  end
  subgraph Penjual
    J1[Tanggapi<br/>balas komplain]
  end
  subgraph Admin
    A1[Putuskan<br/>release atau refund]
  end
  P1 --> S1 --> J1 --> A1 --> S2 --> P2
```

---

## 5. Batasan dan Konsistensi Sistem

1. **Periode waktu baku:** batas pembayaran **15 menit**, batas konfirmasi penjual **24 jam**, dan batas konfirmasi/komplain serta auto-selesai **7 hari** (dapat ditimpa melalui variabel lingkungan `PENDING_CONFIRM_TIMEOUT_HOURS` dan `AUTO_COMPLETE_HOURS`).
2. **Peran pengguna tetap tiga:** `buyer`, `seller`, dan `admin` (terverifikasi pada backend dan frontend).
3. **Pembayaran simulasi (dummy):** tidak ada integrasi payment gateway eksternal.
4. **Model daring murni:** Vendora adalah marketplace ruko virtual murni daring tanpa konsep lokasi fisik, lantai, maupun denah mal.
5. **Status aktivasi ruko:** pengajuan ruko baru dibuat dengan status `pending` dan berubah menjadi `active` atau `suspended` setelah verifikasi admin (`UpdateShopStatus`).

---

## 6. Sumber Rujukan di Kode

| Aspek | Berkas Sumber |
|---|---|
| Role dan model pengguna | `backend/model/user.go`, `backend/controller/auth.go`, `backend/controller/session.go` |
| Verifikasi role di antarmuka | `frontend/js/main.js`, `frontend/js/controller/auth.js`, `frontend/js/controller/account.js`, `frontend/js/controller/dashboard.js` |
| Sewa ruko dan aktivasi admin | `backend/controller/shop.go` |
| Wishlist pembeli | `backend/controller/wishlist.go` |
| Chat pembeli ↔ penjual | `backend/controller/chat.go`, `backend/controller/chat_service.go`, `backend/controller/chat_ws.go` |
| Escrow, periode waktu, komplain | `backend/docs/ALUR_DANA.md`, `backend/controller/escrow_periods.go`, `backend/controller/dispute.go` |

---

## 7. Versi Visual Siap Cetak / Screenshot

Untuk kebutuhan lampiran laporan Proyek 2 dengan tampilan lajur 4 kolom berwarna (teal, abu-abu, ungu, coral) yang rapi, buka berkas [`diagram_swimlane.html`](./diagram_swimlane.html) di browser lalu gunakan tombol **Cetak / Simpan PDF** atau tangkap layar per diagram.
