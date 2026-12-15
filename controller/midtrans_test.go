package controller

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestVerifyMidtransSignature(t *testing.T) {
	orderID := "VDR-12345678-99999"
	statusCode := "200"
	grossAmount := "150000.00"
	serverKey := "SB-Mid-server-test-secret"

	sum := sha512.Sum512([]byte(orderID + statusCode + grossAmount + serverKey))
	validSig := hex.EncodeToString(sum[:])

	if !VerifyMidtransSignature(orderID, statusCode, grossAmount, serverKey, validSig) {
		t.Fatal("expected valid signature to pass")
	}
	if !VerifyMidtransSignature(orderID, statusCode, grossAmount, serverKey, strings.ToUpper(validSig)) {
		t.Fatal("expected uppercase valid signature to pass")
	}
	if VerifyMidtransSignature(orderID, statusCode, "150001.00", serverKey, validSig) {
		t.Fatal("expected tampered gross_amount to fail")
	}
	if VerifyMidtransSignature(orderID, statusCode, grossAmount, "wrong-key", validSig) {
		t.Fatal("expected wrong server key to fail")
	}
	if VerifyMidtransSignature("", statusCode, grossAmount, serverKey, validSig) {
		t.Fatal("expected empty order_id to fail")
	}
}

func TestClassifyMidtransStatus(t *testing.T) {
	cases := []struct {
		txStatus    string
		fraudStatus string
		want        string
	}{
		{"settlement", "", "paid"},
		{"capture", "accept", "paid"},
		{"capture", "challenge", "pending"},
		{"capture", "deny", "cancelled"},
		{"pending", "", "pending"},
		{"expire", "", "cancelled"},
		{"cancel", "", "cancelled"},
		{"deny", "", "cancelled"},
		{"weird", "", "unknown"},
	}
	for _, tc := range cases {
		if got := ClassifyMidtransStatus(tc.txStatus, tc.fraudStatus); got != tc.want {
			t.Errorf("ClassifyMidtransStatus(%q, %q) = %q, want %q", tc.txStatus, tc.fraudStatus, got, tc.want)
		}
	}
}

func TestGetPaymentConfig_DoesNotExposeServerKey(t *testing.T) {
	t.Setenv("MIDTRANS_SERVER_KEY", "SB-Mid-server-super-secret")
	t.Setenv("MIDTRANS_CLIENT_KEY", "SB-Mid-client-public-123")
	t.Setenv("MIDTRANS_IS_PRODUCTION", "false")

	app := fiber.New()
	app.Get("/api/payment/config", GetPaymentConfig)

	req := httptest.NewRequest(http.MethodGet, "/api/payment/config", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var body struct {
		Data map[string]interface{} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if body.Data["midtrans_enabled"] != true {
		t.Fatalf("expected midtrans_enabled=true, got %v", body.Data["midtrans_enabled"])
	}
	if body.Data["client_key"] != "SB-Mid-client-public-123" {
		t.Fatalf("unexpected client_key: %v", body.Data["client_key"])
	}
	if _, leaked := body.Data["server_key"]; leaked {
		t.Fatal("server_key must never be exposed in /api/payment/config")
	}
}
