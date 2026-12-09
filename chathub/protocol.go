package chathub

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	// OwnersGroupRoom adalah ruang grup bersama untuk seluruh pemilik ruko (seller) dan admin.
	// Dipilih satu nama tetap agar semua pemilik ruko langsung bertemu di hub yang sama
	// seperti pola "1 server untuk semua" pada praktikum Netpro Modul 8.
	OwnersGroupRoom = "group:owners"

	// CommunityGroupRoom adalah forum komunitas terbuka bagi semua pengguna yang login
	// (pembeli, penjual, dan admin) dalam satu ruang real-time yang sama.
	CommunityGroupRoom = "group:community"

	// MaxWSFrameBytes membatasi ukuran satu frame JSON WebSocket agar koneksi tidak
	// dibebani payload besar (pengiriman foto hingga 3 MB tetap memakai REST /chat/send).
	MaxWSFrameBytes = 64 << 10 // 64 KB

	// MaxMessageRunes disamakan dengan batas teks di REST controller/chat.go.
	MaxMessageRunes = 2000

	// DefaultSendQueueSize membatasi antrean kirim per client supaya satu koneksi lambat
	// tidak menahan memori atau memblokir broadcast ke client lain.
	DefaultSendQueueSize = 64

	// DefaultMaxConnsPerUser mencegah satu akun membuka ratusan tab/koneksi sekaligus.
	DefaultMaxConnsPerUser = 5

	// DefaultEditWindow membatasi waktu edit/hapus pesan sebelum sengketa dibuka.
	DefaultEditWindow = 15 * time.Minute
)

// ConvRoom menyusun kunci ruang percakapan 2 pihak (pembeli + ruko) yang dapat meluas
// menjadi ruang sengketa 3 pihak (pembeli + penjual + admin) tanpa memutus riwayat chat.
func ConvRoom(shopID, buyerID string) string {
	return "conv:" + strings.TrimSpace(shopID) + ":" + strings.TrimSpace(buyerID)
}

// ParseRoom memecah nama ruang menjadi jenis ("owners", "community", atau "conv") beserta komponennya.
func ParseRoom(room string) (kind, shopID, buyerID string, ok bool) {
	room = strings.TrimSpace(room)
	if room == OwnersGroupRoom {
		return "owners", "", "", true
	}
	if room == CommunityGroupRoom {
		return "community", "", "", true
	}
	if !strings.HasPrefix(room, "conv:") {
		return "", "", "", false
	}
	parts := strings.Split(room, ":")
	if len(parts) != 3 || parts[1] == "" || parts[2] == "" {
		return "", "", "", false
	}
	return "conv", parts[1], parts[2], true
}

// PresenceUser merepresentasikan satu pengguna yang sedang terhubung di sebuah ruang.
type PresenceUser struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	Role   string `json:"role"`
}

// InboundFrame adalah format frame JSON dari browser ke server chat.
// Field `type` menggantikan prefix perintah teks ("/users", "/error") di Netpro Modul 8.
type InboundFrame struct {
	Type        string `json:"type"`
	Token       string `json:"token,omitempty"`
	Room        string `json:"room,omitempty"`
	ShopID      string `json:"shop_id,omitempty"`
	BuyerID     string `json:"buyer_id,omitempty"`
	ClientMsgID string `json:"client_msg_id,omitempty"`
	MessageID   string `json:"message_id,omitempty"`
	Text        string `json:"text,omitempty"`
	ReplyTo     string `json:"reply_to,omitempty"`
	IsTyping    bool   `json:"is_typing,omitempty"`
}

// OutboundFrame adalah format frame JSON dari server chat ke browser.
type OutboundFrame struct {
	Type        string         `json:"type"`
	Room        string         `json:"room,omitempty"`
	Action      string         `json:"action,omitempty"`
	ClientMsgID string         `json:"client_msg_id,omitempty"`
	Message     interface{}    `json:"message,omitempty"`
	MessageID   string         `json:"message_id,omitempty"`
	Users       []PresenceUser `json:"users,omitempty"`
	UserID      string         `json:"user_id,omitempty"`
	UserName    string         `json:"user_name,omitempty"`
	Role        string         `json:"role,omitempty"`
	IsTyping    bool           `json:"is_typing,omitempty"`
	Locked      bool           `json:"locked,omitempty"`
	ReadCount   int64          `json:"read_count,omitempty"`
	Code        string         `json:"code,omitempty"`
	Error       string         `json:"error,omitempty"`
}

// MustMarshal mengubah frame menjadi JSON untuk dikirim ke antrean client.
func MustMarshal(frame OutboundFrame) []byte {
	b, err := json.Marshal(frame)
	if err != nil {
		return []byte(`{"type":"error","code":"encode_failed","error":"gagal menyusun pesan"}`)
	}
	return b
}
