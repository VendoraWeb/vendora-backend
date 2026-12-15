package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
)

func TestRateLimit_BlocksAfterMaxAndResetsAfterWindow(t *testing.T) {
	ResetRateLimiters()
	defer ResetRateLimiters()

	app := fiber.New()
	app.Post("/api/login", RateLimit("test_login", 3, 200*time.Millisecond), func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	for i := 1; i <= 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/login", nil)
		req.Header.Set("X-Forwarded-For", "198.51.100.10")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("req %d error: %v", i, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("req %d status = %d, want 200", i, resp.StatusCode)
		}
	}

	// Permintaan ke-4 dari IP sama harus ditolak 429
	req4 := httptest.NewRequest(http.MethodPost, "/api/login", nil)
	req4.Header.Set("X-Forwarded-For", "198.51.100.10")
	resp4, err := app.Test(req4)
	if err != nil {
		t.Fatalf("req 4 error: %v", err)
	}
	if resp4.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("req 4 status = %d, want 429", resp4.StatusCode)
	}
	if resp4.Header.Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header on 429 response")
	}

	// IP lain tetap diizinkan
	reqOther := httptest.NewRequest(http.MethodPost, "/api/login", nil)
	reqOther.Header.Set("X-Forwarded-For", "198.51.100.99")
	respOther, err := app.Test(reqOther)
	if err != nil {
		t.Fatalf("other IP error: %v", err)
	}
	if respOther.StatusCode != http.StatusOK {
		t.Fatalf("other IP status = %d, want 200", respOther.StatusCode)
	}

	// Setelah jendela waktu berlalu, IP awal diizinkan lagi
	time.Sleep(220 * time.Millisecond)
	req5 := httptest.NewRequest(http.MethodPost, "/api/login", nil)
	req5.Header.Set("X-Forwarded-For", "198.51.100.10")
	resp5, err := app.Test(req5)
	if err != nil {
		t.Fatalf("req 5 error: %v", err)
	}
	if resp5.StatusCode != http.StatusOK {
		t.Fatalf("req 5 after window status = %d, want 200", resp5.StatusCode)
	}
}
