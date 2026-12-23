import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const BACKEND_ROOT = path.resolve(__dirname, '..');

const COV_PATH = path.join(BACKEND_ROOT, 'coverage.out');
const FUNC_PATH = path.join(BACKEND_ROOT, 'docs', 'COVERAGE_FUNC_TERBARU.txt');
const OUT_PATH = path.join(BACKEND_ROOT, 'coverage_report.html');
const MODULE_PREFIX = 'vendora/';

// Keterangan bahasa Indonesia singkat untuk setiap file agar mudah dijelaskan saat presentasi
const FILE_LABELS = {
  'chathub/hub.go': 'Pusat Koneksi Online & Siaran Pesan Real-Time',
  'chathub/protocol.go': 'Format Pesan & Penamaan Ruang Chat',
  'chathub/rules.go': 'Filter Kata Kasar, Batas Edit 15 Menit & Kunci Sengketa',
  'controller/chat.go': 'Kirim Pesan, Lampiran Foto/File & Kotak Masuk',
  'controller/chat_service.go': 'Simpan, Edit, Hapus & Riwayat Pesan Semua Ruang',
  'controller/chat_ws.go': 'Koneksi WebSocket & Status Mengetik Real-Time',

  'controller/shop.go': 'Sewa, Perpanjang & Pengaturan Ruko Virtual',
  'controller/rental_plan.go': 'Paket Sewa Ruko (Basic, Grow, Advanced) & Diskon',
  'controller/category_quota.go': 'Kuota Ruko per Kategori & Daftar Tunggu',
  'controller/kategori_quota_config.go': 'Aturan Kapasitas & Pengali Harga Kuota',
  'controller/ready_shop.go': 'Ruko Siap Pakai & Generator Deskripsi Produk',
  'controller/ready_shop_templates.go': 'Template Jenis Usaha per Kategori',
  'controller/onboarding.go': 'Panduan Langkah Awal Pemilik Ruko & Rekening',
  'controller/tier.go': 'Perhitungan Badge Toko Terpercaya',
  'controller/theme.go': 'Kustomisasi Warna, Logo & Banner Ruko',
  'controller/analytics.go': 'Statistik Penjualan, Produk Terlaris & Kunjungan',

  'controller/transaction.go': 'Checkout Pesanan, Status Pengiriman & Konfirmasi',
  'controller/midtrans.go': 'Pembayaran Real-Time Midtrans Snap & Webhook',
  'controller/escrow_ledger.go': 'Pencatatan Dana Tertahan & Pencairan Escrow',
  'controller/escrow_periods.go': 'Aturan Batas Waktu Pembayaran & Pencairan Dana',
  'controller/dispute.go': 'Pengajuan Komplain, Balasan & Keputusan Admin',
  'controller/unpaid_sweep.go': 'Pembatalan Otomatis Pesanan Belum Dibayar',

  'controller/product.go': 'Tambah, Ubah, Hapus & Pencarian Produk',
  'controller/media.go': 'Unggah & Ambil Foto Produk',
  'controller/voucher.go': 'Pembuatan & Validasi Voucher Diskon Toko',
  'controller/freeship.go': 'Pengaturan Subsidi Gratis Ongkir Penjual',
  'controller/review.go': 'Ulasan Pembeli, Rating & Balasan Penjual',
  'controller/wishlist.go': 'Simpan & Hapus Produk Favorit (Wishlist)',

  'controller/auth.go': 'Pendaftaran Akun Pengguna Baru',
  'controller/session.go': 'Login, Logout & Validasi Token Sesi',
  'controller/otp.go': 'Verifikasi Kode OTP & Lupa Kata Sandi',
  'controller/user.go': 'Ubah Profil, Foto & Data Akun',
  'controller/address.go': 'Kelola Buku Alamat Pengiriman',
  'controller/notification.go': 'Pusat Notifikasi Pesanan & Sistem',
  'helper/otp.go': 'Pembuat & Pemeriksa Kode OTP 6 Digit',

  'controller/admin.go': 'Moderasi Produk, Laporan Pelanggaran & Ekspor CSV',
  'controller/ticket.go': 'Tiket Bantuan & Balasan Layanan Pelanggan',
  'controller/ratelimit.go': 'Pembatas Permintaan (Rate Limiting Keamanan)',
  'url/route.go': 'Daftar Seluruh Rute API & Keamanan Akses',
  'helper/mask.go': 'Penyamaran Nomor HP & Alamat Demi Privasi',
  'helper/notify.go': 'Pengiriman Email & WhatsApp Eksternal',
  'helper/response.go': 'Format Standar Balasan JSON Server',
  'model/product.go': 'Struktur Data & Validasi Model Produk',
  'wilayah/wilayah.go': 'Pencarian Provinsi, Kota, Kecamatan & Kode Pos',
};

const MODULES = [
  {
    id: 'chat',
    name: 'Live Chat & Mediasi 3 Pihak',
    desc: 'Chat real-time pembeli, penjual, admin, forum komunitas, lampiran file, dan ruang sengketa.',
    files: [
      'chathub/hub.go',
      'chathub/protocol.go',
      'chathub/rules.go',
      'controller/chat.go',
      'controller/chat_service.go',
      'controller/chat_ws.go',
    ],
  },
  {
    id: 'ruko',
    name: 'Ruko Virtual & Kuota Kategori',
    desc: 'Sewa & perpanjang ruko, paket sewa, kuota kategori, tampilan toko, dan analitik.',
    files: [
      'controller/shop.go',
      'controller/rental_plan.go',
      'controller/category_quota.go',
      'controller/kategori_quota_config.go',
      'controller/ready_shop.go',
      'controller/ready_shop_templates.go',
      'controller/onboarding.go',
      'controller/tier.go',
      'controller/theme.go',
      'controller/analytics.go',
    ],
  },
  {
    id: 'transaksi',
    name: 'Transaksi, Escrow & Sengketa',
    desc: 'Checkout, penahanan dana escrow, pencairan saldo, pembatalan otomatis, dan komplain.',
    files: [
      'controller/transaction.go',
      'controller/midtrans.go',
      'controller/escrow_ledger.go',
      'controller/escrow_periods.go',
      'controller/dispute.go',
      'controller/unpaid_sweep.go',
    ],
  },
  {
    id: 'katalog',
    name: 'Produk, Promosi & Ulasan',
    desc: 'Produk toko, foto produk, voucher diskon, gratis ongkir, ulasan pembeli, dan wishlist.',
    files: [
      'controller/product.go',
      'controller/media.go',
      'controller/voucher.go',
      'controller/freeship.go',
      'controller/review.go',
      'controller/wishlist.go',
    ],
  },
  {
    id: 'akun',
    name: 'Akun, Login, Alamat & Notifikasi',
    desc: 'Pendaftaran akun, masuk/keluar, kode OTP, buku alamat, dan notifikasi pengguna.',
    files: [
      'controller/auth.go',
      'controller/session.go',
      'controller/otp.go',
      'controller/user.go',
      'controller/address.go',
      'controller/notification.go',
      'helper/otp.go',
    ],
  },
  {
    id: 'admin',
    name: 'Admin, Rute API & Data Wilayah',
    desc: 'Moderasi admin, tiket bantuan, rute server, privasi data, dan kode pos wilayah Indonesia.',
    files: [
      'controller/admin.go',
      'controller/ticket.go',
      'controller/ratelimit.go',
      'url/route.go',
      'helper/mask.go',
      'helper/notify.go',
      'helper/response.go',
      'model/product.go',
      'wilayah/wilayah.go',
    ],
  },
];

function parseCoverageOut(covPath) {
  const raw = fs.readFileSync(covPath, 'utf8').trim();
  const lines = raw.split(/\r?\n/);
  const byFile = new Map();

  for (let i = 1; i < lines.length; i++) {
    const line = lines[i].trim();
    if (!line) continue;
    const colon = line.lastIndexOf(':');
    if (colon < 0) continue;
    const fullFile = line.slice(0, colon);
    const rel = fullFile.startsWith(MODULE_PREFIX) ? fullFile.slice(MODULE_PREFIX.length) : fullFile;
    const rest = line.slice(colon + 1).trim().split(/\s+/);
    if (rest.length < 3) continue;
    const [span, stmtsRaw, countRaw] = rest;
    const [startPos, endPos] = span.split(',');
    const startLine = parseInt(startPos.split('.')[0], 10);
    const endLine = parseInt(endPos.split('.')[0], 10);
    const stmts = parseInt(stmtsRaw, 10) || 0;
    const count = parseInt(countRaw, 10) || 0;

    if (!byFile.has(rel)) {
      byFile.set(rel, { rel, stmts: 0, covered: 0, blocks: [] });
    }
    const f = byFile.get(rel);
    f.stmts += stmts;
    if (count > 0) f.covered += stmts;
    f.blocks.push({ startLine, endLine, stmts, count });
  }
  return byFile;
}

function parseFuncReport(funcPath) {
  const byFile = new Map();
  if (!fs.existsSync(funcPath)) return byFile;
  const lines = fs.readFileSync(funcPath, 'utf8').split(/\r?\n/);
  for (const raw of lines) {
    const line = raw.trim();
    if (!line || line.startsWith('total:')) continue;
    const m = line.match(/^([^:]+):(\d+):\s+(\S+)\s+([\d.]+)%$/);
    if (!m) continue;
    const [, fullFile, lineNum, fnName, pctStr] = m;
    const rel = fullFile.startsWith(MODULE_PREFIX) ? fullFile.slice(MODULE_PREFIX.length) : fullFile;
    if (!byFile.has(rel)) byFile.set(rel, []);
    byFile.get(rel).push({
      name: fnName,
      line: parseInt(lineNum, 10),
      pct: parseFloat(pctStr),
    });
  }
  return byFile;
}

function buildLineStates(rel, blocks) {
  const diskPath = path.join(BACKEND_ROOT, rel);
  let srcLines = [];
  if (fs.existsSync(diskPath)) {
    srcLines = fs.readFileSync(diskPath, 'utf8').replace(/\r\n/g, '\n').split('\n');
  }
  const maxLine = Math.max(srcLines.length, ...blocks.map((b) => b.endLine), 0);
  const state = new Array(maxLine + 1).fill(0);
  const hits = new Array(maxLine + 1).fill(0);

  for (const b of blocks) {
    for (let ln = b.startLine; ln <= b.endLine; ln++) {
      if (b.count > 0) {
        state[ln] = 1;
        hits[ln] = Math.max(hits[ln], b.count);
      } else if (state[ln] === 0) {
        state[ln] = -1;
      }
    }
  }

  const outLines = [];
  for (let i = 1; i <= srcLines.length; i++) {
    outLines.push([state[i] || 0, hits[i] || 0, srcLines[i - 1]]);
  }
  return outLines;
}

function main() {
  if (!fs.existsSync(COV_PATH)) {
    console.error('coverage.out tidak ditemukan di:', COV_PATH);
    process.exit(1);
  }
  const byFile = parseCoverageOut(COV_PATH);
  const funcsByFile = parseFuncReport(FUNC_PATH);

  const fileToMod = new Map();
  for (const mod of MODULES) {
    for (const f of mod.files) fileToMod.set(f, mod.id);
  }

  const modMap = new Map();
  for (const mod of MODULES) {
    modMap.set(mod.id, {
      id: mod.id,
      name: mod.name,
      desc: mod.desc,
      stmts: 0,
      covered: 0,
      funcCount: 0,
      files: [],
    });
  }

  let totalStmts = 0;
  let totalCovered = 0;
  let totalFuncs = 0;
  let tierHigh = 0;
  let tierMid = 0;
  let tierLow = 0;

  for (const [rel, fData] of [...byFile.entries()].sort((a, b) => a[0].localeCompare(b[0]))) {
    let modId = fileToMod.get(rel);
    if (!modId) {
      if (!modMap.has('lainnya')) {
        modMap.set('lainnya', { id: 'lainnya', name: 'Lainnya', desc: 'File tambahan.', stmts: 0, covered: 0, funcCount: 0, files: [] });
      }
      modId = 'lainnya';
    }
    const pct = fData.stmts ? (fData.covered / fData.stmts) * 100 : 0;
    const funcs = funcsByFile.get(rel) || [];
    const lines = buildLineStates(rel, fData.blocks);

    if (pct >= 80) tierHigh++;
    else if (pct >= 60) tierMid++;
    else tierLow++;

    const fileObj = {
      rel,
      base: path.basename(rel),
      label: FILE_LABELS[rel] || path.basename(rel),
      modId,
      stmts: fData.stmts,
      covered: fData.covered,
      pct: Math.round(pct * 10) / 10,
      funcs,
      lines,
    };
    const mod = modMap.get(modId);
    mod.files.push(fileObj);
    mod.stmts += fData.stmts;
    mod.covered += fData.covered;
    mod.funcCount += funcs.length;

    totalStmts += fData.stmts;
    totalCovered += fData.covered;
    totalFuncs += funcs.length;
  }

  const modulesOut = [...modMap.values()]
    .filter((m) => m.files.length > 0)
    .map((m) => ({
      ...m,
      pct: m.stmts ? Math.round((m.covered / m.stmts) * 1000) / 10 : 0,
      files: m.files.sort((a, b) => b.pct - a.pct),
    }));

  const totalPct = totalStmts ? Math.round((totalCovered / totalStmts) * 1000) / 10 : 0;

  const payload = {
    totalPct,
    totalStmts,
    totalCovered,
    totalFiles: byFile.size,
    totalFuncs,
    tiers: { high: tierHigh, mid: tierMid, low: tierLow },
    modules: modulesOut,
  };

  const safeJson = JSON.stringify(payload).replace(/<\/script>/gi, '<\\/script>').replace(/<!--/g, '<\\!--');
  fs.writeFileSync(OUT_PATH, buildHTML(safeJson, payload), 'utf8');
  console.log(`Generated ${OUT_PATH}`);
  console.log(`Total: ${totalPct.toFixed(1)}% (${totalCovered}/${totalStmts}), ${byFile.size} files, ${totalFuncs} functions, ${modulesOut.length} modules.`);
}

function buildHTML(safeJson, meta) {
  return `<!DOCTYPE html>
<html lang="id">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>Vendora — Code Coverage (${meta.totalPct.toFixed(1)}%)</title>
<link rel="preconnect" href="https://fonts.googleapis.com">
<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
<link href="https://fonts.googleapis.com/css2?family=Inter:wght@400;500;600;700;800&family=JetBrains+Mono:wght@400;500;600&display=swap" rel="stylesheet">
<style>
  :root {
    --bg: #F6F5F0;
    --paper: #FFFFFF;
    --ink: #111111;
    --ink-soft: #2D2C2A;
    --mute: #6B6963;
    --line: #E6E3DA;
    --gold: #C9AE87;
    --good: #0F766E;
    --good-bg: #ECFDF5;
    --good-line: #A7F3D0;
    --mid: #B45309;
    --mid-bg: #FFFBEB;
    --mid-line: #FDE68A;
    --bad: #BE123C;
    --bad-bg: #FFF1F2;
    --bad-line: #FECDD3;
    --nav-h: 54px;
    --font-sans: 'Inter', 'Segoe UI', system-ui, -apple-system, sans-serif;
    --font-mono: 'JetBrains Mono', 'Cascadia Mono', Consolas, ui-monospace, monospace;
  }
  * { box-sizing: border-box; }
  html, body { margin: 0; padding: 0; background: var(--bg); color: var(--ink); font-family: var(--font-sans); -webkit-font-smoothing: antialiased; }

  /* ── Topbar 1 Baris Bersih ── */
  .topbar {
    position: sticky; top: 0; z-index: 50; height: var(--nav-h);
    background: #111111; color: #F7F5F0; border-bottom: 1px solid #262522;
    padding: 0 24px; display: flex; align-items: center; justify-content: space-between; gap: 16px;
  }
  .tb-brand {
    border: none; background: none; padding: 0; cursor: pointer; color: inherit;
    display: inline-flex; align-items: center; gap: 10px; font: inherit;
  }
  .tb-mark {
    width: 30px; height: 30px; border-radius: 8px; border: 1px solid rgba(201,174,135,0.5);
    background: #1B1A18; color: var(--gold); display: grid; place-items: center;
    font-weight: 800; font-size: 14px;
  }
  .tb-brand b { font-size: 15px; font-weight: 700; color: #fff; }
  .tb-right { display: flex; align-items: center; gap: 10px; }
  .tb-total {
    display: inline-flex; align-items: center; gap: 7px; height: 30px; padding: 0 12px;
    border-radius: 999px; background: rgba(255,255,255,0.08); border: 1px solid rgba(255,255,255,0.14);
    font-size: 12.5px; color: #fff; font-weight: 600;
  }
  .tb-dot { width: 8px; height: 8px; border-radius: 50%; background: #10B981; }
  .tb-btn {
    height: 30px; padding: 0 13px; border-radius: 999px; border: 1px solid rgba(255,255,255,0.25);
    background: transparent; color: #F7F5F0; font: inherit; font-size: 12.5px; font-weight: 600; cursor: pointer;
  }
  .tb-btn:hover { border-color: var(--gold); color: var(--gold); }

  /* ── Kontainer Utama 1 Kolom Lebar (Tanpa Sidebar Ganda) ── */
  .wrap { max-width: 1120px; margin: 0 auto; padding: 24px 20px 56px; }

  /* Ringkasan Utama */
  .summary-card {
    background: var(--paper); border: 1px solid var(--line); border-radius: 16px;
    padding: 22px 24px; margin-bottom: 18px;
    display: flex; align-items: center; justify-content: space-between; gap: 24px; flex-wrap: wrap;
  }
  .summary-title h1 { margin: 0 0 4px; font-size: 22px; font-weight: 800; letter-spacing: -0.02em; }
  .summary-title p { margin: 0; font-size: 13.5px; color: var(--mute); }
  .summary-right { display: flex; align-items: center; gap: 20px; flex-wrap: wrap; }
  .gauge-box { display: flex; align-items: center; gap: 12px; }
  .gauge-box b { display: block; font-size: 30px; font-weight: 800; line-height: 1; font-variant-numeric: tabular-nums; }
  .gauge-box small { display: block; margin-top: 3px; font-size: 12px; color: var(--mute); }
  .kpi-row { display: flex; gap: 8px; flex-wrap: wrap; }
  .kpi-box {
    padding: 8px 14px; border-radius: 10px; background: var(--bg); border: 1px solid var(--line); text-align: center; min-width: 88px;
  }
  .kpi-box b { display: block; font-size: 16px; font-weight: 800; }
  .kpi-box small { font-size: 11px; color: var(--mute); }

  .dist-bar {
    background: var(--paper); border: 1px solid var(--line); border-radius: 12px;
    padding: 12px 16px; margin-bottom: 20px;
    display: flex; align-items: center; justify-content: space-between; gap: 16px; flex-wrap: wrap;
  }
  .dist-track { flex: 1; min-width: 200px; height: 9px; border-radius: 999px; overflow: hidden; display: flex; background: var(--bg); }
  .dist-legend { display: flex; gap: 16px; flex-wrap: wrap; font-size: 12.5px; font-weight: 600; color: var(--ink-soft); }
  .dist-legend span { display: inline-flex; align-items: center; gap: 6px; }
  .dot { width: 9px; height: 9px; border-radius: 50%; display: inline-block; }

  /* Grid 6 Kartu Modul */
  .mod-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 15px; }
  @media (max-width: 960px) { .mod-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
  @media (max-width: 620px) { .mod-grid { grid-template-columns: 1fr; } }

  .mod-card {
    background: var(--paper); border: 1px solid var(--line); border-radius: 15px; padding: 18px;
    display: flex; flex-direction: column; gap: 10px; cursor: pointer;
    transition: transform 140ms ease, border-color 140ms ease, box-shadow 140ms ease;
  }
  .mod-card:hover { transform: translateY(-2px); border-color: var(--ink); box-shadow: 0 10px 24px rgba(17,17,17,0.07); }
  .mod-card-top { display: flex; align-items: flex-start; justify-content: space-between; gap: 10px; }
  .mod-card h3 { margin: 0 0 4px; font-size: 15.5px; font-weight: 700; line-height: 1.3; }
  .mod-card p { margin: 0; font-size: 12.5px; color: var(--mute); line-height: 1.45; }
  .mod-metric { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; }
  .mod-metric b { font-size: 24px; font-weight: 800; font-variant-numeric: tabular-nums; }
  .mod-metric span { font-size: 12px; color: var(--mute); }
  .bar-track { height: 7px; border-radius: 999px; background: var(--bg); overflow: hidden; }
  .bar-fill { height: 100%; border-radius: 999px; }
  .bar-fill--high { background: linear-gradient(90deg, #0F766E, #10B981); }
  .bar-fill--mid { background: linear-gradient(90deg, #D97706, #F59E0B); }
  .bar-fill--low { background: linear-gradient(90deg, #BE123C, #FB7185); }
  .mod-card-foot {
    margin-top: auto; padding-top: 10px; border-top: 1px solid var(--line);
    display: flex; align-items: center; justify-content: space-between; font-size: 12px; font-weight: 600;
  }

  /* Navigasi Kembali & Pindah File */
  .nav-row {
    display: flex; align-items: center; justify-content: space-between; gap: 12px;
    margin-bottom: 14px; flex-wrap: wrap;
  }
  .crumb { display: flex; align-items: center; gap: 8px; font-size: 13px; color: var(--mute); flex-wrap: wrap; }
  .crumb button {
    border: none; background: none; padding: 0; color: var(--ink); font: inherit; font-weight: 600;
    cursor: pointer; text-decoration: underline; text-underline-offset: 3px;
  }
  .crumb button:hover { color: var(--good); }
  .pager { display: flex; gap: 6px; }
  .pager-btn {
    height: 30px; padding: 0 11px; border-radius: 999px; border: 1px solid var(--line);
    background: #fff; color: var(--ink); font: inherit; font-size: 12px; font-weight: 600; cursor: pointer;
  }
  .pager-btn:hover:not(:disabled) { border-color: var(--ink); background: var(--bg); }
  .pager-btn:disabled { opacity: 0.4; cursor: default; }

  /* Header Modul / File */
  .head-box {
    background: var(--paper); border: 1px solid var(--line); border-radius: 14px;
    padding: 16px 20px; margin-bottom: 16px;
    display: flex; align-items: center; justify-content: space-between; gap: 16px; flex-wrap: wrap;
  }
  .head-box h2 { margin: 0 0 3px; font-size: 18px; font-weight: 800; }
  .head-box p { margin: 0; font-size: 13px; color: var(--mute); }
  .head-stat { display: flex; align-items: center; gap: 12px; }
  .head-stat b { font-size: 25px; font-weight: 800; line-height: 1; font-variant-numeric: tabular-nums; }
  .head-stat small { display: block; margin-top: 2px; font-size: 12px; color: var(--mute); }

  .pct-pill {
    font-family: var(--font-mono); font-size: 11.5px; font-weight: 600; padding: 3px 9px;
    border-radius: 999px; display: inline-block; font-variant-numeric: tabular-nums;
  }
  .pct-pill--high { background: var(--good-bg); color: var(--good); border: 1px solid var(--good-line); }
  .pct-pill--mid { background: var(--mid-bg); color: var(--mid); border: 1px solid var(--mid-line); }
  .pct-pill--low { background: var(--bad-bg); color: var(--bad); border: 1px solid var(--bad-line); }

  /* Tabel Daftar File (Halaman Modul) */
  .file-table { background: var(--paper); border: 1px solid var(--line); border-radius: 14px; overflow: hidden; }
  .file-row {
    width: 100%; border: none; border-bottom: 1px solid var(--line); background: #fff;
    padding: 13px 18px; display: grid; grid-template-columns: minmax(190px, 1.4fr) minmax(120px, 1fr) 92px 135px 96px;
    align-items: center; gap: 14px; text-align: left; font: inherit; cursor: pointer;
  }
  .file-row:last-child { border-bottom: none; }
  .file-row:hover { background: #FAF9F5; }
  .file-row--head {
    background: #F6F5F0; cursor: default; font-size: 11.5px; font-weight: 700; color: var(--mute); padding: 10px 18px;
  }
  .file-row--head:hover { background: #F6F5F0; }
  .file-name b { display: block; font-size: 13.5px; font-weight: 700; color: var(--ink); line-height: 1.3; }
  .file-name small { font-family: var(--font-mono); font-size: 11.5px; color: var(--mute); }
  .cell-num { font-size: 12.5px; color: var(--ink-soft); text-align: right; font-variant-numeric: tabular-nums; }
  @media (max-width: 720px) {
    .file-row { grid-template-columns: 1fr auto; gap: 8px; }
    .file-row .bar-track, .file-row .cell-num { display: none; }
  }

  /* Daftar Fungsi di Dalam File */
  .fn-box {
    background: var(--paper); border: 1px solid var(--line); border-radius: 14px; margin-bottom: 16px; overflow: hidden;
  }
  .fn-box summary {
    padding: 11px 18px; cursor: pointer; list-style: none; display: flex; align-items: center; justify-content: space-between;
    font-size: 13.5px; font-weight: 700; color: var(--ink); background: #FCFBF8; user-select: none;
  }
  .fn-box summary::-webkit-details-marker { display: none; }
  .fn-box summary small { font-size: 12px; font-weight: 500; color: var(--mute); }
  .fn-grid { padding: 12px 16px 14px; border-top: 1px solid var(--line); display: flex; flex-wrap: wrap; gap: 8px; }
  .fn-chip {
    border: 1px solid var(--line); background: #fff; border-radius: 999px; padding: 6px 11px;
    display: inline-flex; align-items: center; gap: 7px; cursor: pointer; font: inherit;
    transition: border-color 120ms ease, background 120ms ease;
  }
  .fn-chip:hover { border-color: var(--ink); background: var(--bg); }
  .fn-chip-name { font-family: var(--font-mono); font-size: 12.5px; font-weight: 600; color: var(--ink); }
  .fn-chip-ln { font-size: 11.5px; color: var(--mute); }

  /* Tampilan Kode Sumber */
  .code-card { background: var(--paper); border: 1px solid var(--line); border-radius: 14px; overflow: hidden; }
  .code-toolbar {
    position: sticky; top: var(--nav-h); z-index: 20;
    padding: 10px 16px; border-bottom: 1px solid var(--line); background: rgba(250,249,245,0.96);
    backdrop-filter: blur(8px);
    display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap;
  }
  .filter-pills { display: flex; gap: 6px; flex-wrap: wrap; }
  .fpill {
    height: 30px; padding: 0 12px; border-radius: 999px; border: 1px solid var(--line); background: #fff;
    color: var(--mute); font: inherit; font-size: 12px; font-weight: 600; cursor: pointer;
  }
  .fpill:hover { border-color: var(--ink); color: var(--ink); }
  .fpill.is-active { background: var(--ink); color: #fff; border-color: var(--ink); }
  .code-legend { display: flex; gap: 14px; font-size: 12px; color: var(--mute); align-items: center; }
  .code-legend i { display: inline-block; width: 11px; height: 11px; border-radius: 3px; vertical-align: -1px; margin-right: 5px; }

  .code-scroll { overflow-x: auto; }
  .code-table { width: 100%; border-collapse: collapse; font-family: var(--font-mono); font-size: 13.5px; line-height: 1.68; }
  .code-table tr.ln-cov td.ln-code { background: #ECFDF5; }
  .code-table tr.ln-cov td.ln-num { background: #D1FAE5; color: #065F46; border-right: 3px solid #10B981; }
  .code-table tr.ln-uncov td.ln-code { background: #FFF1F2; }
  .code-table tr.ln-uncov td.ln-num { background: #FFE4E6; color: #9F1239; border-right: 3px solid #F43F5E; }
  .code-table tr.ln-neu td.ln-num { background: #FAFAF8; color: #A1A1AA; border-right: 3px solid transparent; }
  .code-table tr.is-flash td { background: #FEF3C7 !important; }
  .ln-num { width: 52px; min-width: 52px; padding: 0 10px 0 8px; text-align: right; user-select: none; font-size: 11.5px; vertical-align: top; }
  .ln-hit { width: 44px; min-width: 44px; padding: 0 6px; text-align: right; user-select: none; font-size: 10.5px; color: #0F766E; vertical-align: top; opacity: 0.85; }
  .ln-code { padding: 0 14px 0 10px; white-space: pre; color: #1C1917; }
  .ln-gap { text-align: center; padding: 6px; font-size: 11.5px; color: var(--mute); background: #F6F5F0; border-top: 1px dashed var(--line); border-bottom: 1px dashed var(--line); }
</style>
</head>
<body>

<header class="topbar">
  <button type="button" class="tb-brand" id="tb-brand">
    <span class="tb-mark" aria-hidden="true">V</span>
    <b>Vendora · Code Coverage</b>
  </button>
  <div class="tb-right">
    <span class="tb-total"><span class="tb-dot"></span>Total ${meta.totalPct.toFixed(1)}%</span>
    <button type="button" class="tb-btn" id="btn-home" hidden>← Semua Modul</button>
  </div>
</header>

<main class="wrap" id="app"></main>

<script id="cov-data" type="application/json">${safeJson}</script>
<script>
(function () {
  const DATA = JSON.parse(document.getElementById('cov-data').textContent);
  const fileIndex = new Map();
  DATA.modules.forEach((m) => m.files.forEach((f) => fileIndex.set(f.rel, f)));

  let view = { kind: 'overview', modId: null, fileRel: null };
  let lineFilter = 'all';

  const esc = (s) => String(s || '')
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  const tier = (pct) => pct >= 80 ? 'high' : pct >= 60 ? 'mid' : 'low';
  const tierColor = (pct) => pct >= 80 ? '#10B981' : pct >= 60 ? '#F59E0B' : '#F43F5E';

  function donutSVG(pct, size = 54, stroke = 5.5) {
    const r = (size - stroke) / 2;
    const c = 2 * Math.PI * r;
    const offset = c * (1 - Math.max(0, Math.min(100, pct)) / 100);
    return '<svg width="' + size + '" height="' + size + '" viewBox="0 0 ' + size + ' ' + size + '" aria-hidden="true">' +
      '<circle cx="' + (size/2) + '" cy="' + (size/2) + '" r="' + r + '" fill="none" stroke="#EAE8E0" stroke-width="' + stroke + '"/>' +
      '<circle cx="' + (size/2) + '" cy="' + (size/2) + '" r="' + r + '" fill="none" stroke="' + tierColor(pct) + '" stroke-width="' + stroke + '" stroke-linecap="round" stroke-dasharray="' + c.toFixed(2) + '" stroke-dashoffset="' + offset.toFixed(2) + '" transform="rotate(-90 ' + (size/2) + ' ' + (size/2) + ')"/>' +
      '</svg>';
  }

  function renderOverview() {
    const t = DATA.tiers;
    const total = Math.max(1, DATA.totalFiles);
    return '<section class="summary-card">' +
        '<div class="summary-title">' +
          '<h1>Hasil Code Coverage Backend</h1>' +
          '<p>Pilih salah satu modul di bawah untuk melihat daftar file dan kode yang sudah diuji.</p>' +
        '</div>' +
        '<div class="summary-right">' +
          '<div class="gauge-box">' +
            donutSVG(DATA.totalPct, 62, 6) +
            '<div><b>' + DATA.totalPct.toFixed(1) + '%</b><small>' + DATA.totalCovered.toLocaleString('id-ID') + ' dari ' + DATA.totalStmts.toLocaleString('id-ID') + ' perintah teruji</small></div>' +
          '</div>' +
          '<div class="kpi-row">' +
            '<div class="kpi-box"><b>' + DATA.modules.length + '</b><small>Modul</small></div>' +
            '<div class="kpi-box"><b>' + DATA.totalFiles + '</b><small>File</small></div>' +
            '<div class="kpi-box"><b>' + DATA.totalFuncs + '</b><small>Fungsi</small></div>' +
          '</div>' +
        '</div>' +
      '</section>' +
      '<div class="dist-bar">' +
        '<div class="dist-track">' +
          '<div style="background:#0F766E;width:' + ((t.high/total)*100).toFixed(1) + '%"></div>' +
          '<div style="background:#D97706;width:' + ((t.mid/total)*100).toFixed(1) + '%"></div>' +
          '<div style="background:#E11D48;width:' + ((t.low/total)*100).toFixed(1) + '%"></div>' +
        '</div>' +
        '<div class="dist-legend">' +
          '<span><i class="dot" style="background:#0F766E"></i>Tinggi ≥ 80% (' + t.high + ' file)</span>' +
          '<span><i class="dot" style="background:#D97706"></i>Cukup 60–79% (' + t.mid + ' file)</span>' +
          '<span><i class="dot" style="background:#E11D48"></i>Perlu ditambah &lt; 60% (' + t.low + ' file)</span>' +
        '</div>' +
      '</div>' +
      '<section class="mod-grid">' +
        DATA.modules.map((m) =>
          '<article class="mod-card" data-open-mod="' + m.id + '">' +
            '<div class="mod-card-top">' +
              '<div><h3>' + esc(m.name) + '</h3><p>' + esc(m.desc) + '</p></div>' +
              donutSVG(m.pct, 46, 5) +
            '</div>' +
            '<div class="mod-metric"><b>' + m.pct.toFixed(1) + '%</b><span>' + m.covered + ' dari ' + m.stmts + ' perintah teruji</span></div>' +
            '<div class="bar-track"><div class="bar-fill bar-fill--' + tier(m.pct) + '" style="width:' + m.pct + '%"></div></div>' +
            '<div class="mod-card-foot"><span>' + m.files.length + ' file · ' + m.funcCount + ' fungsi</span><span>Lihat file →</span></div>' +
          '</article>'
        ).join('') +
      '</section>';
  }

  function renderModule(modId) {
    const m = DATA.modules.find((x) => x.id === modId);
    if (!m) return renderOverview();
    return '<div class="nav-row">' +
        '<div class="crumb"><button type="button" data-go-home>← Semua Modul</button><span>/</span><strong>' + esc(m.name) + '</strong></div>' +
      '</div>' +
      '<div class="head-box">' +
        '<div><h2>' + esc(m.name) + '</h2><p>' + esc(m.desc) + '</p></div>' +
        '<div class="head-stat">' + donutSVG(m.pct, 48, 5) + '<div><b>' + m.pct.toFixed(1) + '%</b><small>' + m.covered + ' dari ' + m.stmts + ' perintah teruji · ' + m.files.length + ' file</small></div></div>' +
      '</div>' +
      '<div class="file-table">' +
        '<div class="file-row file-row--head"><span>Fungsi &amp; Nama File</span><span>Tingkat Pengujian</span><span style="text-align:right">Persentase</span><span style="text-align:right">Perintah Teruji</span><span style="text-align:right">Jumlah Fungsi</span></div>' +
        m.files.map((f) =>
          '<button type="button" class="file-row" data-open-file="' + esc(f.rel) + '">' +
            '<span class="file-name"><b>' + esc(f.label) + '</b><small>' + esc(f.rel) + '</small></span>' +
            '<div class="bar-track"><div class="bar-fill bar-fill--' + tier(f.pct) + '" style="width:' + f.pct + '%"></div></div>' +
            '<span style="text-align:right"><span class="pct-pill pct-pill--' + tier(f.pct) + '">' + f.pct.toFixed(1) + '%</span></span>' +
            '<span class="cell-num">' + f.covered + ' dari ' + f.stmts + '</span>' +
            '<span class="cell-num">' + f.funcs.length + ' fungsi</span>' +
          '</button>'
        ).join('') +
      '</div>';
  }

  function renderCodeRows(f) {
    const rows = [];
    let skipped = 0;
    const flushGap = () => {
      if (skipped > 0) {
        rows.push('<tr><td colspan="3" class="ln-gap">··· ' + skipped + ' baris komentar/deklarasi disembunyikan ···</td></tr>');
        skipped = 0;
      }
    };
    for (let i = 0; i < f.lines.length; i++) {
      const [st, hits, txt] = f.lines[i];
      let show = true;
      if (lineFilter === 'cov') show = st === 1;
      else if (lineFilter === 'uncov') show = st === -1;
      else if (lineFilter === 'active') {
        const near = (idx) => idx >= 0 && idx < f.lines.length && f.lines[idx][0] !== 0;
        show = st !== 0 || near(i - 1) || near(i + 1) || near(i - 2) || near(i + 2);
      }
      if (!show) { skipped++; continue; }
      flushGap();
      const cls = st === 1 ? 'ln-cov' : st === -1 ? 'ln-uncov' : 'ln-neu';
      const ln = i + 1;
      rows.push(
        '<tr id="L' + ln + '" class="' + cls + '">' +
          '<td class="ln-num">' + ln + '</td>' +
          '<td class="ln-hit">' + (st === 1 && hits > 0 ? hits + '×' : st === -1 ? '0×' : '') + '</td>' +
          '<td class="ln-code">' + esc(txt) + '</td>' +
        '</tr>'
      );
    }
    flushGap();
    return rows.length ? rows.join('') : '<tr><td colspan="3" class="ln-gap">Semua perintah di file ini sudah teruji.</td></tr>';
  }

  function renderFile(rel) {
    const f = fileIndex.get(rel);
    if (!f) return renderOverview();
    const m = DATA.modules.find((x) => x.id === f.modId);
    const siblings = m ? m.files : [];
    const idx = siblings.findIndex((x) => x.rel === f.rel);
    const prevFile = idx > 0 ? siblings[idx - 1] : null;
    const nextFile = idx >= 0 && idx < siblings.length - 1 ? siblings[idx + 1] : null;
    const uncovLines = f.lines.filter((x) => x[0] === -1).length;
    const covLines = f.lines.filter((x) => x[0] === 1).length;

    return '<div class="nav-row">' +
        '<div class="crumb">' +
          '<button type="button" data-go-home>Semua Modul</button><span>/</span>' +
          (m ? '<button type="button" data-open-mod="' + m.id + '">' + esc(m.name) + '</button><span>/</span>' : '') +
          '<strong>' + esc(f.base) + '</strong>' +
        '</div>' +
        '<div class="pager">' +
          '<button type="button" class="pager-btn"' + (prevFile ? ' data-open-file="' + esc(prevFile.rel) + '"' : ' disabled') + '>← Sebelumnya</button>' +
          '<button type="button" class="pager-btn"' + (nextFile ? ' data-open-file="' + esc(nextFile.rel) + '"' : ' disabled') + '>Berikutnya →</button>' +
        '</div>' +
      '</div>' +
      '<div class="head-box">' +
        '<div><h2>' + esc(f.label) + '</h2>' +
        '<p><span style="font-family:var(--font-mono)">' + esc(f.rel) + '</span> · ' + f.covered + ' dari ' + f.stmts + ' perintah teruji · ' + f.funcs.length + ' fungsi</p></div>' +
        '<div class="head-stat">' + donutSVG(f.pct, 46, 5) + '<div><b>' + f.pct.toFixed(1) + '%</b><small>' + covLines + ' baris teruji · ' + uncovLines + ' belum</small></div></div>' +
      '</div>' +
      (f.funcs.length ? (
        '<details class="fn-box"' + (f.funcs.length <= 6 ? ' open' : '') + '>' +
          '<summary>Daftar Fungsi di File Ini (' + f.funcs.length + ' fungsi) <small>Klik untuk buka / lompat ke baris kode</small></summary>' +
          '<div class="fn-grid">' +
            f.funcs.map((fn) =>
              '<button type="button" class="fn-chip" data-jump-line="' + fn.line + '">' +
                '<span class="fn-chip-name">' + esc(fn.name) + '</span>' +
                '<span class="fn-chip-ln">Baris ' + fn.line + '</span>' +
                '<span class="pct-pill pct-pill--' + tier(fn.pct) + '">' + fn.pct.toFixed(0) + '%</span>' +
              '</button>'
            ).join('') +
          '</div>' +
        '</details>'
      ) : '') +
      '<div class="code-card">' +
        '<div class="code-toolbar">' +
          '<div class="filter-pills">' +
            '<button type="button" class="fpill' + (lineFilter === 'all' ? ' is-active' : '') + '" data-filter="all">Semua Baris (' + f.lines.length + ')</button>' +
            '<button type="button" class="fpill' + (lineFilter === 'cov' ? ' is-active' : '') + '" data-filter="cov">Hanya Teruji (' + covLines + ')</button>' +
            '<button type="button" class="fpill' + (lineFilter === 'uncov' ? ' is-active' : '') + '" data-filter="uncov">Hanya Belum Teruji (' + uncovLines + ')</button>' +
          '</div>' +
          '<div class="code-legend">' +
            '<span><i style="background:#A7F3D0;border:1px solid #10B981"></i>Hijau = Teruji</span>' +
            '<span><i style="background:#FECDD3;border:1px solid #F43F5E"></i>Merah = Belum teruji</span>' +
          '</div>' +
        '</div>' +
        '<div class="code-scroll"><table class="code-table"><tbody id="code-tbody">' + renderCodeRows(f) + '</tbody></table></div>' +
      '</div>';
  }

  function render() {
    document.getElementById('btn-home').hidden = view.kind === 'overview';
    const app = document.getElementById('app');
    if (view.kind === 'module') app.innerHTML = renderModule(view.modId);
    else if (view.kind === 'file') app.innerHTML = renderFile(view.fileRel);
    else app.innerHTML = renderOverview();
  }

  function goHome() { view = { kind: 'overview', modId: null, fileRel: null }; render(); window.scrollTo({ top: 0 }); }
  function openMod(modId) { view = { kind: 'module', modId, fileRel: null }; render(); window.scrollTo({ top: 0 }); }
  function openFile(rel) {
    const f = fileIndex.get(rel);
    if (!f) return;
    lineFilter = 'all';
    view = { kind: 'file', modId: f.modId, fileRel: rel };
    render();
    window.scrollTo({ top: 0 });
  }

  document.getElementById('tb-brand').addEventListener('click', goHome);
  document.getElementById('btn-home').addEventListener('click', goHome);

  document.getElementById('app').addEventListener('click', (e) => {
    if (e.target.closest('[data-go-home]')) { goHome(); return; }
    const fEl = e.target.closest('[data-open-file]');
    if (fEl) { e.stopPropagation(); openFile(fEl.dataset.openFile); return; }
    const mEl = e.target.closest('[data-open-mod]');
    if (mEl) { openMod(mEl.dataset.openMod); return; }
    const flt = e.target.closest('[data-filter]');
    if (flt && view.kind === 'file') {
      lineFilter = flt.dataset.filter;
      const f = fileIndex.get(view.fileRel);
      if (f) {
        document.querySelectorAll('.fpill').forEach((b) => b.classList.toggle('is-active', b === flt));
        document.getElementById('code-tbody').innerHTML = renderCodeRows(f);
      }
      return;
    }
    const jmp = e.target.closest('[data-jump-line]');
    if (jmp && view.kind === 'file') {
      const ln = jmp.dataset.jumpLine;
      if (lineFilter !== 'all') {
        lineFilter = 'all';
        const f = fileIndex.get(view.fileRel);
        if (f) {
          document.querySelectorAll('.fpill').forEach((b) => b.classList.toggle('is-active', b.dataset.filter === 'all'));
          document.getElementById('code-tbody').innerHTML = renderCodeRows(f);
        }
      }
      const tr = document.getElementById('L' + ln);
      if (tr) {
        tr.scrollIntoView({ behavior: 'smooth', block: 'center' });
        tr.classList.remove('is-flash');
        void tr.offsetWidth;
        tr.classList.add('is-flash');
        setTimeout(() => tr.classList.remove('is-flash'), 1600);
      }
    }
  });

  render();
})();
</script>
</body>
</html>`;
}

main();
