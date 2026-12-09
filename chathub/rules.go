package chathub

import (
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Error terstruktur untuk aturan pesan agar pemanggil (WS maupun REST)
// dapat memetakan kode error secara konsisten.
var (
	ErrEmptyMessage         = errors.New("isi pesan tidak boleh kosong")
	ErrMessageTooLong       = errors.New("pesan terlalu panjang (maksimal 2000 karakter)")
	ErrProfanityDetected    = errors.New("pesan mengandung kata kasar atau tidak pantas. Mohon gunakan bahasa yang sopan")
	ErrInvalidFrame         = errors.New("format frame tidak valid")
	ErrChatLockedDispute    = errors.New("percakapan terkunci karena sengketa sedang atau pernah dibuka; pesan tidak dapat diedit atau dihapus")
	ErrNotMessageOwner      = errors.New("hanya pengirim asli yang dapat mengubah atau menghapus pesan")
	ErrMessageDeleted       = errors.New("pesan sudah dihapus")
	ErrAutoMessageImmutable = errors.New("pesan otomatis atau sistem tidak dapat diubah atau dihapus")
	ErrEditWindowExpired    = errors.New("batas waktu ubah atau hapus pesan telah lewat")
)

// MessageRuleInput membawa atribut minimal pesan untuk diperiksa oleh fungsi murni
// tanpa ketergantungan pada MongoDB maupun tipe bson.
type MessageRuleInput struct {
	SenderID  string
	CreatedAt time.Time
	Deleted   bool
	Auto      bool
	Kind      string
}

// blockedProfanityWords berisi daftar kata kasar/maki-makian (Indonesia & Inggris)
// yang dicek per batas kata (token) agar tidak salah memblokir kata normal seperti "kontak" atau "analisa".
var blockedProfanityWords = map[string]bool{
	"anjing": true, "anjng": true, "anjg": true, "babi": true, "bangsat": true, "bgst": true,
	"bajingan": true, "keparat": true, "brengsek": true, "kampret": true,
	"kontol": true, "kntl": true, "memek": true,
	"ngentot": true, "ngentod": true, "entot": true, "pepek": true,
	"puki": true, "pukimak": true, "jembut": true, "lonte": true,
	"perek": true, "jalang": true, "pelacur": true, "tolol": true,
	"goblok": true, "goblog": true, "taik": true, "tai": true,
	"bacot": true, "bacod": true, "jancok": true, "jancuk": true,
	"dancok": true, "asu": true, "kimak": true,
	"fuck": true, "fucking": true, "shit": true, "bitch": true,
	"ashole": true, "bastard": true, "dick": true, "pusy": true,
}

func normalizeProfanityToken(raw string) string {
	var b strings.Builder
	var prev rune
	for _, r := range strings.ToLower(raw) {
		switch r {
		case '4', '@':
			r = 'a'
		case '3':
			r = 'e'
		case '1':
			r = 'i'
		case '0':
			r = 'o'
		case '5', '$':
			r = 's'
		case '7':
			r = 't'
		}
		if !unicode.IsLetter(r) {
			continue
		}
		// Ringkas huruf berulang (mis. "anjiiing" -> "anjing") agar tidak mudah diakali.
		if r == prev {
			continue
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

// CheckProfanity memeriksa apakah teks mengandung kata kasar/maki-makian.
// Mengembalikan kata yang terdeteksi dan true bila melanggar.
func CheckProfanity(text string) (string, bool) {
	tokens := strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || (unicode.IsPunct(r) && r != '@' && r != '$')
	})
	for _, tok := range tokens {
		norm := normalizeProfanityToken(tok)
		if norm == "" {
			continue
		}
		if blockedProfanityWords[norm] {
			return norm, true
		}
	}
	return "", false
}

// ValidateMessageText merapikan spasi tepi lalu memastikan teks tidak kosong,
// tidak melebihi batas 2000 karakter (rune), dan bebas dari kata kasar/maki-makian.
func ValidateMessageText(text string) (string, error) {
	cleaned := strings.TrimSpace(text)
	if cleaned == "" {
		return "", ErrEmptyMessage
	}
	if utf8.RuneCountInString(cleaned) > MaxMessageRunes {
		return "", ErrMessageTooLong
	}
	if _, bad := CheckProfanity(cleaned); bad {
		return "", ErrProfanityDetected
	}
	return cleaned, nil
}

// ValidateInboundFrame memeriksa kelengkapan field wajib per jenis frame JSON.
func ValidateInboundFrame(f InboundFrame) error {
	switch f.Type {
	case "auth":
		if strings.TrimSpace(f.Token) == "" {
			return ErrInvalidFrame
		}
	case "join", "leave":
		if resolveRoomName(f) == "" {
			return ErrInvalidFrame
		}
	case "send":
		if resolveRoomName(f) == "" {
			return ErrInvalidFrame
		}
		if _, err := ValidateMessageText(f.Text); err != nil {
			return err
		}
	case "edit":
		if strings.TrimSpace(f.MessageID) == "" {
			return ErrInvalidFrame
		}
		if _, err := ValidateMessageText(f.Text); err != nil {
			return err
		}
	case "delete":
		if strings.TrimSpace(f.MessageID) == "" {
			return ErrInvalidFrame
		}
	case "read", "typing":
		if resolveRoomName(f) == "" {
			return ErrInvalidFrame
		}
	default:
		return ErrInvalidFrame
	}
	return nil
}

// ResolveRoomName mengambil nama ruang dari field `room` atau membentuknya dari `shop_id` + `buyer_id`.
func ResolveRoomName(f InboundFrame) string {
	return resolveRoomName(f)
}

func resolveRoomName(f InboundFrame) string {
	if r := strings.TrimSpace(f.Room); r != "" {
		if _, _, _, ok := ParseRoom(r); ok {
			return r
		}
		return ""
	}
	if strings.TrimSpace(f.ShopID) != "" && strings.TrimSpace(f.BuyerID) != "" {
		return ConvRoom(f.ShopID, f.BuyerID)
	}
	return ""
}

// CanEditMessage menentukan apakah pengguna boleh mengedit pesan.
// Begitu sengketa dibuka (disputeLocked=true), seluruh pengeditan ditolak
// agar riwayat percakapan tetap utuh sebagai bukti mediasi escrow.
func CanEditMessage(msg MessageRuleInput, actorID string, now time.Time, disputeLocked bool, window time.Duration) error {
	return canMutateMessage(msg, actorID, now, disputeLocked, window)
}

// CanDeleteMessage menentukan apakah pengguna boleh menghapus lunak pesan.
// Aturan kuncinya sama dengan edit: bukti chat tidak boleh dihilangkan saat/setelah sengketa.
func CanDeleteMessage(msg MessageRuleInput, actorID string, now time.Time, disputeLocked bool, window time.Duration) error {
	return canMutateMessage(msg, actorID, now, disputeLocked, window)
}

func canMutateMessage(msg MessageRuleInput, actorID string, now time.Time, disputeLocked bool, window time.Duration) error {
	if disputeLocked {
		return ErrChatLockedDispute
	}
	if msg.Deleted {
		return ErrMessageDeleted
	}
	if msg.Auto || msg.Kind == "system" || msg.Kind == "greeting" {
		return ErrAutoMessageImmutable
	}
	if actorID == "" || actorID != msg.SenderID {
		return ErrNotMessageOwner
	}
	if window <= 0 {
		window = DefaultEditWindow
	}
	if now.Sub(msg.CreatedAt) > window {
		return ErrEditWindowExpired
	}
	return nil
}

// CanJoinOwnersGroup memastikan hanya pemilik ruko (seller) dan admin yang boleh
// masuk ke Grup Pemilik Ruko (pembeli biasa tidak diizinkan).
func CanJoinOwnersGroup(role string) bool {
	return role == "seller" || role == "admin"
}

// CanJoinCommunityGroup mengizinkan seluruh pengguna yang sudah login
// (pembeli, penjual, dan admin) untuk berdiskusi di Forum Komunitas Vendora.
func CanJoinCommunityGroup(role string) bool {
	return role == "buyer" || role == "seller" || role == "admin"
}

// CanAccessConversation memastikan privasi percakapan 2 pihak dan aturan ruang sengketa 3 pihak:
// pembeli dan pemilik ruko selalu boleh masuk; admin HANYA boleh masuk jika ada sengketa terbuka.
func CanAccessConversation(role, actorID, shopOwnerID, buyerID string, hasOpenDispute bool) bool {
	if actorID == "" {
		return false
	}
	if actorID == buyerID || actorID == shopOwnerID {
		return true
	}
	if role == "admin" && hasOpenDispute {
		return true
	}
	return false
}
