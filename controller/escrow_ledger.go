package controller

// Teks Description baris ledger escrow (riwayat mutasi dompet penjual). Hanya teks:
// semua angka diambil dari escrowSplit yang sama dengan kolom GrossAmount/TaxAmount/
// NetAmount, jadi teks tidak bisa berbeda dari jumlah yang tercatat. Tidak ada kode
// atau test yang mencocokkan teks ini (dicek saat Fase 3).

import (
	"strings"

	"vendora/model"
)

func orderRef(tx model.Transaction) string {
	h := tx.ID.Hex()
	return "#" + strings.ToUpper(h[len(h)-6:])
}

func rp(n float64) string { return "Rp " + formatRupiah(n) }

// voucherNote: keterangan voucher ruko bila pesanan ini memakai voucher ruko tersebut.
func voucherNote(tx model.Transaction, split escrowSplit, prefix string) string {
	if tx.VoucherDiscount <= 0 || split.Gross <= 0 {
		return ""
	}
	code := tx.VoucherCode
	if code == "" {
		code = "ruko"
	}
	return prefix + "voucher " + code + " " + rp(tx.VoucherDiscount)
}

// holdLedgerText: baris escrow_hold (dana pembeli ditahan saat pembayaran terverifikasi).
func holdLedgerText(tx model.Transaction, split escrowSplit) string {
	s := "Dana ditahan di Escrow Admin untuk pesanan " + orderRef(tx) +
		" (Komisi platform " + feePercentText(txFeeRate(tx)) + ": " + rp(split.Tax)
	s += voucherNote(tx, split, "; harga barang sudah dipotong ")
	if split.Subsidy > 0 {
		s += "; subsidi gratis ongkir " + rp(split.Subsidy) + " ditanggung penjual saat cair"
	}
	return s + ")"
}

// releaseLedgerText: baris escrow_release (dana cair ke Saldo Aktif). Subsidi gratis ongkir
// punya baris shipping_subsidy sendiri.
func releaseLedgerText(tx model.Transaction, split escrowSplit) string {
	s := "Pencairan Escrow pesanan " + orderRef(tx) + " ke Saldo Aktif Penjual (Potongan komisi " +
		feePercentText(txFeeRate(tx)) + ": " + rp(split.Tax)
	s += voucherNote(tx, split, "; dasar komisi sudah dipotong ")
	return s + ")"
}

// refundLedgerText: baris escrow_refund (dana kembali ke pembeli, penjual tidak menerima apa pun).
func refundLedgerText(tx model.Transaction, split escrowSplit) string {
	s := "Pengembalian dana (Refund Escrow) ke pembeli untuk pesanan " + orderRef(tx) + " yang dibatalkan"
	extra := voucherNote(tx, split, "nilai barang setelah ")
	if split.Subsidy > 0 {
		if extra != "" {
			extra += "; "
		}
		extra += "subsidi gratis ongkir " + rp(split.Subsidy) + " tidak ditagihkan ke penjual"
	}
	if extra != "" {
		s += " (" + extra + ")"
	}
	return s
}
