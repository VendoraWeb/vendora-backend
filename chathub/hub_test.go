package chathub

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

type fakeConn struct {
	mu       sync.Mutex
	messages [][]byte
	closed   bool
	failErr  error
	gotCh    chan []byte
}

func newFakeConn() *fakeConn {
	return &fakeConn{gotCh: make(chan []byte, 64)}
}

func (f *fakeConn) WriteMessage(data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failErr != nil {
		return f.failErr
	}
	cp := append([]byte(nil), data...)
	f.messages = append(f.messages, cp)
	select {
	case f.gotCh <- cp:
	default:
	}
	return nil
}

func (f *fakeConn) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

func (f *fakeConn) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func TestHubBroadcastRoomIsolationAndPresence(t *testing.T) {
	hub := NewHub(5)

	connA := newFakeConn()
	connB := newFakeConn()
	connC := newFakeConn()

	cA := NewClient("c1", "u1", "Nabila", "buyer", connA, 8)
	cB := NewClient("c2", "u2", "Toko A", "seller", connB, 8)
	cC := NewClient("c3", "u3", "Toko B", "seller", connC, 8)

	for _, c := range []*Client{cA, cB, cC} {
		if err := hub.Register(c); err != nil {
			t.Fatalf("Register(%s) error: %v", c.ID, err)
		}
		go c.WritePump()
	}

	room1 := ConvRoom("shop1", "u1")
	room2 := ConvRoom("shop2", "u3")
	hub.Join(cA, room1)
	hub.Join(cB, room1)
	hub.Join(cC, room2)

	if hub.RoomCount(room1) != 2 || hub.RoomCount(room2) != 1 {
		t.Fatalf("unexpected room counts: r1=%d r2=%d", hub.RoomCount(room1), hub.RoomCount(room2))
	}
	if !hub.IsUserOnline("u1") || hub.IsUserOnline("ghost") {
		t.Fatalf("IsUserOnline mismatch")
	}

	online := hub.OnlineUsers(room1)
	if len(online) != 2 {
		t.Fatalf("expected 2 online users in room1, got %d", len(online))
	}

	payload := MustMarshal(OutboundFrame{Type: "message", Room: room1, UserName: "Nabila"})
	sent := hub.Broadcast(room1, payload, "")
	if sent != 2 {
		t.Fatalf("expected 2 deliveries, got %d", sent)
	}

	select {
	case <-connA.gotCh:
	case <-time.After(time.Second):
		t.Fatal("client A did not receive broadcast")
	}
	select {
	case <-connB.gotCh:
	case <-time.After(time.Second):
		t.Fatal("client B did not receive broadcast")
	}
	select {
	case msg := <-connC.gotCh:
		t.Fatalf("client C in other room should not receive message, got %s", string(msg))
	case <-time.After(80 * time.Millisecond):
	}

	// Test excludeClientID & Leave & Unregister
	sentExcl := hub.Broadcast(room1, payload, cA.ID)
	if sentExcl != 1 {
		t.Fatalf("expected 1 delivery with exclude, got %d", sentExcl)
	}

	hub.Leave(cB, room1)
	if hub.RoomCount(room1) != 1 {
		t.Fatalf("expected room1 count 1 after Leave, got %d", hub.RoomCount(room1))
	}

	affected := hub.Unregister(cA)
	if len(affected) != 1 || affected[0] != room1 {
		t.Fatalf("unexpected affected rooms on Unregister: %v", affected)
	}
	if !connA.isClosed() {
		t.Fatal("expected connA to be closed after Unregister")
	}
	if hub.RoomCount(room1) != 0 {
		t.Fatalf("expected empty room1, got %d", hub.RoomCount(room1))
	}

	hub.Unregister(cB)
	hub.Unregister(cC)
}

func TestHubSlowConsumerDoesNotBlockOtherClients(t *testing.T) {
	hub := NewHub(5)

	fastConn := newFakeConn()
	slowConn := newFakeConn()

	// slowClient tidak menjalankan WritePump dan punya antrean kecil (kapasitas 1)
	fast := NewClient("fast", "u-fast", "Fast", "seller", fastConn, 8)
	slow := NewClient("slow", "u-slow", "Slow", "seller", slowConn, 1)

	_ = hub.Register(fast)
	_ = hub.Register(slow)
	go fast.WritePump()

	hub.Join(fast, OwnersGroupRoom)
	hub.Join(slow, OwnersGroupRoom)

	msg := []byte(`{"type":"message"}`)
	// Kirim 3 kali: pesan pertama mengisi buffer slow, pesan ke-2 memicu pemutusan slow
	hub.Broadcast(OwnersGroupRoom, msg, "")
	hub.Broadcast(OwnersGroupRoom, msg, "")
	hub.Broadcast(OwnersGroupRoom, msg, "")

	if !slowConn.isClosed() {
		t.Fatal("expected slow client to be evicted and closed when send queue overflows")
	}
	if hub.IsUserOnline("u-slow") {
		t.Fatal("expected slow client to be removed from Hub")
	}
	if !hub.IsUserOnline("u-fast") {
		t.Fatal("expected fast client to remain online")
	}

	// Fast client harus tetap menerima seluruh 3 pesan
	for i := 0; i < 3; i++ {
		select {
		case <-fastConn.gotCh:
		case <-time.After(time.Second):
			t.Fatalf("fast client missed message #%d", i+1)
		}
	}
	hub.Unregister(fast)
}

func TestHubMaxConnectionsPerUserAndSendToUser(t *testing.T) {
	hub := NewHub(2)

	c1 := NewClient("c1", "u1", "User 1", "buyer", newFakeConn(), 4)
	c2 := NewClient("c2", "u1", "User 1", "buyer", newFakeConn(), 4)
	c3 := NewClient("c3", "u1", "User 1", "buyer", newFakeConn(), 4)

	if err := hub.Register(c1); err != nil {
		t.Fatalf("c1 register failed: %v", err)
	}
	if err := hub.Register(c2); err != nil {
		t.Fatalf("c2 register failed: %v", err)
	}
	if err := hub.Register(c3); !errors.Is(err, ErrTooManyConnections) {
		t.Fatalf("expected ErrTooManyConnections for c3, got %v", err)
	}

	// OnlineUsers harus deduplikasi 2 tab dari user yang sama menjadi 1 entri
	hub.Join(c1, OwnersGroupRoom)
	hub.Join(c2, OwnersGroupRoom)
	if got := len(hub.OnlineUsers(OwnersGroupRoom)); got != 1 {
		t.Fatalf("expected 1 unique online user across 2 tabs, got %d", got)
	}

	if sent := hub.SendToUser("u1", []byte(`{"type":"ack"}`)); sent != 2 {
		t.Fatalf("expected SendToUser to reach 2 tabs, got %d", sent)
	}

	rooms := hub.ActiveRooms()
	if len(rooms) != 1 || rooms[0] != OwnersGroupRoom {
		t.Fatalf("unexpected ActiveRooms: %v", rooms)
	}

	hub.Unregister(c1)
	hub.Unregister(c2)
}

func TestHubConcurrentOperations(t *testing.T) {
	hub := NewHub(20)
	var wg sync.WaitGroup

	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			conn := newFakeConn()
			c := NewClient(fmt.Sprintf("cid-%d", idx), fmt.Sprintf("uid-%d", idx), "User", "seller", conn, 16)
			if err := hub.Register(c); err != nil {
				return
			}
			go c.WritePump()
			hub.Join(c, OwnersGroupRoom)
			for j := 0; j < 5; j++ {
				hub.Broadcast(OwnersGroupRoom, []byte(`{"type":"message"}`), "")
				_ = hub.OnlineUsers(OwnersGroupRoom)
			}
			hub.Unregister(c)
		}(i)
	}
	wg.Wait()

	if hub.RoomCount(OwnersGroupRoom) != 0 {
		t.Fatalf("expected 0 remaining clients after concurrent lifecycle, got %d", hub.RoomCount(OwnersGroupRoom))
	}
}

func TestWritePumpClosesOnConnError(t *testing.T) {
	fc := newFakeConn()
	fc.failErr = errors.New("broken pipe")
	c := NewClient("err1", "u1", "Err", "buyer", fc, 2)
	done := make(chan struct{})
	go func() {
		c.WritePump()
		close(done)
	}()
	c.Enqueue([]byte("hello"))
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("WritePump did not exit after write error")
	}
	if !fc.isClosed() {
		t.Fatal("expected conn closed after write error")
	}
}
