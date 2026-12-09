package chathub

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParseRoom(t *testing.T) {
	tests := []struct {
		name      string
		room      string
		wantKind  string
		wantShop  string
		wantBuyer string
		wantOK    bool
	}{
		{"owners group", OwnersGroupRoom, "owners", "", "", true},
		{"community group", CommunityGroupRoom, "community", "", "", true},
		{"valid conv", ConvRoom("shop1", "buyer1"), "conv", "shop1", "buyer1", true},
		{"empty", "", "", "", "", false},
		{"bad prefix", "dm:shop1:buyer1", "", "", "", false},
		{"missing buyer", "conv:shop1:", "", "", "", false},
		{"too many parts", "conv:a:b:c", "", "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			k, s, b, ok := ParseRoom(tc.room)
			if ok != tc.wantOK || k != tc.wantKind || s != tc.wantShop || b != tc.wantBuyer {
				t.Fatalf("ParseRoom(%q) = (%q,%q,%q,%v), want (%q,%q,%q,%v)",
					tc.room, k, s, b, ok, tc.wantKind, tc.wantShop, tc.wantBuyer, tc.wantOK)
			}
		})
	}
}

func TestValidateMessageText(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr error
	}{
		{"normal trimmed", "  Halo stok masih ada?  ", "Halo stok masih ada?", nil},
		{"empty", "   \n\t ", "", ErrEmptyMessage},
		{"exact limit 2000 runes", strings.Repeat("a", MaxMessageRunes), strings.Repeat("a", MaxMessageRunes), nil},
		{"exceeds limit", strings.Repeat("é", MaxMessageRunes+1), "", ErrMessageTooLong},
		{"profanity direct", "dasar anjing lu", "", ErrProfanityDetected},
		{"profanity leetspeak", "barang rusak g0bl0k banget", "", ErrProfanityDetected},
		{"profanity repeated letters", "dasar baaaangsattt!!", "", ErrProfanityDetected},
		{"safe similar words allowed", "tolong kirim kontak dan analisa bantuan pesanan saya", "tolong kirim kontak dan analisa bantuan pesanan saya", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateMessageText(tc.in)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateInboundFrame(t *testing.T) {
	tests := []struct {
		name    string
		frame   InboundFrame
		wantErr error
	}{
		{"valid auth", InboundFrame{Type: "auth", Token: "vdr_123"}, nil},
		{"auth missing token", InboundFrame{Type: "auth"}, ErrInvalidFrame},
		{"valid join owners", InboundFrame{Type: "join", Room: OwnersGroupRoom}, nil},
		{"valid join conv via ids", InboundFrame{Type: "join", ShopID: "s1", BuyerID: "b1"}, nil},
		{"join invalid room", InboundFrame{Type: "join", Room: "invalid"}, ErrInvalidFrame},
		{"valid send", InboundFrame{Type: "send", Room: OwnersGroupRoom, Text: "Halo semua"}, nil},
		{"send empty text", InboundFrame{Type: "send", Room: OwnersGroupRoom, Text: "   "}, ErrEmptyMessage},
		{"valid edit", InboundFrame{Type: "edit", MessageID: "m1", Text: "Revisi teks"}, nil},
		{"edit missing id", InboundFrame{Type: "edit", Text: "Revisi"}, ErrInvalidFrame},
		{"valid delete", InboundFrame{Type: "delete", MessageID: "m1"}, nil},
		{"delete missing id", InboundFrame{Type: "delete"}, ErrInvalidFrame},
		{"valid typing", InboundFrame{Type: "typing", ShopID: "s1", BuyerID: "b1", IsTyping: true}, nil},
		{"valid read", InboundFrame{Type: "read", Room: ConvRoom("s1", "b1")}, nil},
		{"unknown type", InboundFrame{Type: "ping_custom"}, ErrInvalidFrame},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateInboundFrame(tc.frame)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidateInboundFrame(%+v) = %v, want %v", tc.frame, err, tc.wantErr)
			}
		})
	}
}

func TestCanEditAndDeleteMessage(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	freshMsg := MessageRuleInput{
		SenderID:  "user-1",
		CreatedAt: now.Add(-5 * time.Minute),
	}

	tests := []struct {
		name          string
		msg           MessageRuleInput
		actorID       string
		disputeLocked bool
		window        time.Duration
		wantErr       error
	}{
		{"owner within 15m before dispute", freshMsg, "user-1", false, 15 * time.Minute, nil},
		{"locked by dispute", freshMsg, "user-1", true, 15 * time.Minute, ErrChatLockedDispute},
		{"not owner", freshMsg, "user-2", false, 15 * time.Minute, ErrNotMessageOwner},
		{"already deleted", MessageRuleInput{SenderID: "user-1", CreatedAt: now, Deleted: true}, "user-1", false, 15 * time.Minute, ErrMessageDeleted},
		{"auto greeting immutable", MessageRuleInput{SenderID: "user-1", CreatedAt: now, Auto: true}, "user-1", false, 15 * time.Minute, ErrAutoMessageImmutable},
		{"system message immutable", MessageRuleInput{SenderID: "user-1", CreatedAt: now, Kind: "system"}, "user-1", false, 15 * time.Minute, ErrAutoMessageImmutable},
		{"expired after 15m", MessageRuleInput{SenderID: "user-1", CreatedAt: now.Add(-16 * time.Minute)}, "user-1", false, 15 * time.Minute, ErrEditWindowExpired},
		{"exact boundary 15m allowed", MessageRuleInput{SenderID: "user-1", CreatedAt: now.Add(-15 * time.Minute)}, "user-1", false, 15 * time.Minute, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := CanEditMessage(tc.msg, tc.actorID, now, tc.disputeLocked, tc.window); !errors.Is(err, tc.wantErr) {
				t.Fatalf("CanEditMessage = %v, want %v", err, tc.wantErr)
			}
			if err := CanDeleteMessage(tc.msg, tc.actorID, now, tc.disputeLocked, tc.window); !errors.Is(err, tc.wantErr) {
				t.Fatalf("CanDeleteMessage = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestRoomAccessRules(t *testing.T) {
	if !CanJoinOwnersGroup("seller") || !CanJoinOwnersGroup("admin") {
		t.Fatal("seller and admin must be allowed into owners group")
	}
	if CanJoinOwnersGroup("buyer") || CanJoinOwnersGroup("") {
		t.Fatal("buyer must not join owners group")
	}
	if !CanJoinCommunityGroup("buyer") || !CanJoinCommunityGroup("seller") || !CanJoinCommunityGroup("admin") {
		t.Fatal("buyer, seller, and admin must be allowed into community group")
	}
	if CanJoinCommunityGroup("") {
		t.Fatal("empty role must not join community group")
	}

	tests := []struct {
		name           string
		role           string
		actorID        string
		shopOwnerID    string
		buyerID        string
		hasOpenDispute bool
		want           bool
	}{
		{"buyer own conv", "buyer", "b1", "s1", "b1", false, true},
		{"shop owner conv", "seller", "s1", "s1", "b1", false, true},
		{"other buyer blocked", "buyer", "b2", "s1", "b1", false, false},
		{"admin blocked without open dispute", "admin", "adm1", "s1", "b1", false, false},
		{"admin allowed with open dispute", "admin", "adm1", "s1", "b1", true, true},
		{"empty actor blocked", "admin", "", "s1", "b1", true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanAccessConversation(tc.role, tc.actorID, tc.shopOwnerID, tc.buyerID, tc.hasOpenDispute); got != tc.want {
				t.Fatalf("CanAccessConversation = %v, want %v", got, tc.want)
			}
		})
	}
}
