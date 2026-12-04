package controller

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestUnpaidSweepConstants(t *testing.T) {
	if UnpaidSweepGrace != time.Minute || UnpaidSweepBatch != 100 || UnpaidSweepTimeout <= 0 || UnpaidSweepTimeout > 5*time.Second {
		t.Fatalf("konstanta penyapu berubah: grace=%v batch=%v timeout=%v", UnpaidSweepGrace, UnpaidSweepBatch, UnpaidSweepTimeout)
	}
	if unpaidSweepGate.interval != AutoSweepMinInterval {
		t.Fatalf("gerbang penyapu harus memakai AutoSweepMinInterval, dapat %v", unpaidSweepGate.interval)
	}
}

// Filter hanya menyentuh pesanan belum dibayar yang lewat batas bayar + jeda.
func TestExpiredUnpaidFilter(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	f := expiredUnpaidFilter(now, UnpaidSweepGrace)
	if f["status"] != "pending_payment" || f["escrow_status"] != "unpaid" {
		t.Fatalf("status/escrow filter salah: %v", f)
	}
	exp, ok := f["payment_expires_at"].(bson.M)
	if !ok {
		t.Fatalf("payment_expires_at harus berupa kondisi: %v", f["payment_expires_at"])
	}
	if exp["$exists"] != true || exp["$ne"] != nil {
		t.Fatalf("pesanan tanpa batas bayar tidak boleh ikut: %v", exp)
	}
	cutoff, ok := exp["$lte"].(primitive.DateTime)
	if !ok || !cutoff.Time().Equal(now.Add(-time.Minute)) {
		t.Fatalf("batas potong harus now-1m, dapat %v", exp["$lte"])
	}
	// Jeda nol = tepat di batas bayar
	if c := expiredUnpaidFilter(now, 0)["payment_expires_at"].(bson.M)["$lte"].(primitive.DateTime); !c.Time().Equal(now) {
		t.Fatalf("jeda nol: %v", c.Time())
	}
}

func TestSweepGateOncePerInterval(t *testing.T) {
	g := &sweepGate{interval: time.Minute}
	t0 := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	if !g.due(t0) {
		t.Fatal("panggilan pertama harus jalan")
	}
	if g.due(t0.Add(59 * time.Second)) {
		t.Fatal("sebelum interval tidak boleh jalan")
	}
	if !g.due(t0.Add(time.Minute)) {
		t.Fatal("setelah interval harus jalan lagi")
	}
	g.reset()
	if !g.due(t0.Add(61 * time.Second)) {
		t.Fatal("setelah reset harus langsung jalan")
	}
}

// Banyak permintaan bersamaan pada satu instance: hanya satu yang menjalankan sapuan.
func TestSweepGateConcurrent(t *testing.T) {
	g := &sweepGate{interval: time.Minute}
	now := time.Now()
	var wins int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if g.due(now) {
				atomic.AddInt32(&wins, 1)
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("harus tepat satu pemenang, dapat %d", wins)
	}
}

func TestSweepErrorKindHidesDetails(t *testing.T) {
	if sweepErrorKind(fmt.Errorf("find: %w", context.DeadlineExceeded)) != "timeout" {
		t.Fatal("deadline harus dilaporkan sebagai timeout")
	}
	if k := sweepErrorKind(errors.New("server selection error: buyer@example.com")); k != "galat database" {
		t.Fatalf("galat lain harus diringkas tanpa isi, dapat %q", k)
	}
}
