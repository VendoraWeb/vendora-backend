package controller

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"vendora/helper"

	"github.com/gofiber/fiber/v2"
)

type rateBucket struct {
	count   int
	resetAt time.Time
}

type rateLimiterStore struct {
	mu      sync.Mutex
	buckets map[string]*rateBucket
}

var globalRateLimiter = &rateLimiterStore{
	buckets: make(map[string]*rateBucket),
}

// ResetRateLimiters membersihkan seluruh counter rate limit (dipakai di unit test).
func ResetRateLimiters() {
	globalRateLimiter.mu.Lock()
	globalRateLimiter.buckets = make(map[string]*rateBucket)
	globalRateLimiter.mu.Unlock()
}

func (s *rateLimiterStore) allow(key string, max int, window time.Duration, now time.Time) (bool, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.buckets) > 2000 {
		for k, b := range s.buckets {
			if now.After(b.resetAt) {
				delete(s.buckets, k)
			}
		}
	}

	b, ok := s.buckets[key]
	if !ok || now.After(b.resetAt) {
		s.buckets[key] = &rateBucket{
			count:   1,
			resetAt: now.Add(window),
		}
		return true, 0
	}

	if b.count >= max {
		retryAfter := b.resetAt.Sub(now)
		if retryAfter < time.Second {
			retryAfter = time.Second
		}
		return false, retryAfter
	}

	b.count++
	return true, 0
}

func rateLimitClientKey(c *fiber.Ctx) string {
	if xff := strings.TrimSpace(c.Get("X-Forwarded-For")); xff != "" {
		if idx := strings.IndexByte(xff, ','); idx > 0 {
			xff = strings.TrimSpace(xff[:idx])
		}
		if xff != "" {
			return xff
		}
	}
	if ip := strings.TrimSpace(c.IP()); ip != "" {
		return ip
	}
	return "unknown"
}

// RateLimit membatasi jumlah permintaan per IP pada jendela waktu tertentu (fixed window in-memory).
// Mengembalikan 429 Too Many Requests + header Retry-After bila melebihi batas.
func RateLimit(scope string, max int, window time.Duration) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if os.Getenv("VENDORA_DISABLE_RATE_LIMIT") == "1" {
			return c.Next()
		}
		key := scope + ":" + rateLimitClientKey(c)
		ok, retryAfter := globalRateLimiter.allow(key, max, window, time.Now())
		if !ok {
			secs := int(retryAfter.Seconds())
			if secs < 1 {
				secs = 1
			}
			c.Set("Retry-After", strconv.Itoa(secs))
			return helper.ErrorResponse(c, fiber.StatusTooManyRequests, "Terlalu banyak permintaan. Coba lagi beberapa saat.")
		}
		return c.Next()
	}
}
