package chathub

import (
	"errors"
	"sort"
	"sync"
)

// ErrTooManyConnections dikembalikan saat satu pengguna melebihi batas koneksi aktif.
var ErrTooManyConnections = errors.New("terlalu banyak koneksi chat aktif untuk akun ini")

// Conn adalah antarmuka minimal pengganti socket WebSocket agar Hub dapat diuji
// secara penuh lewat unit test di memori tanpa membuka jaringan sungguhan.
type Conn interface {
	WriteMessage(data []byte) error
	Close() error
}

// Client mewakili satu koneksi pengguna yang terhubung ke Hub (setara satu thread client di Netpro).
type Client struct {
	ID       string
	UserID   string
	UserName string
	Role     string
	Send     chan []byte

	conn      Conn
	closeOnce sync.Once
}

// NewClient membuat objek Client dengan antrean kirim terbatas agar client lambat
// tidak mengganggu pengiriman pesan ke client lain.
func NewClient(id, userID, userName, role string, conn Conn, queueSize int) *Client {
	if queueSize <= 0 {
		queueSize = DefaultSendQueueSize
	}
	return &Client{
		ID:       id,
		UserID:   userID,
		UserName: userName,
		Role:     role,
		Send:     make(chan []byte, queueSize),
		conn:     conn,
	}
}

// Enqueue memasukkan frame ke antrean kirim client tanpa pernah memblokir pemanggil.
// Mengembalikan false bila antrean penuh atau client sudah ditutup.
func (c *Client) Enqueue(data []byte) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	select {
	case c.Send <- data:
		return true
	default:
		return false
	}
}

// CloseChannel menutup channel Send tepat sekali supaya goroutine WritePump berhenti rapi.
func (c *Client) CloseChannel() {
	c.closeOnce.Do(func() {
		close(c.Send)
	})
}

// WritePump mengalirkan frame dari antrean Send ke koneksi tujuan.
// Dijalankan di goroutine tersendiri per client (1 goroutine per koneksi).
func (c *Client) WritePump() {
	for data := range c.Send {
		if c.conn == nil {
			continue
		}
		if err := c.conn.WriteMessage(data); err != nil {
			_ = c.conn.Close()
			return
		}
	}
}

// Hub mengelola seluruh koneksi dan ruang percakapan dalam satu proses ("1 server untuk semua").
// Pola konkurensi mengikuti Netpro Modul 8: salin daftar penerima di dalam RLock,
// lepas lock, baru lakukan pengiriman di luar lock supaya tidak terjadi deadlock.
type Hub struct {
	mu              sync.RWMutex
	rooms           map[string]map[*Client]struct{}
	clientRooms     map[*Client]map[string]struct{}
	byUser          map[string]map[*Client]struct{}
	maxConnsPerUser int
}

// NewHub membuat instance Hub baru dengan batas koneksi per pengguna.
func NewHub(maxConnsPerUser int) *Hub {
	if maxConnsPerUser <= 0 {
		maxConnsPerUser = DefaultMaxConnsPerUser
	}
	return &Hub{
		rooms:           make(map[string]map[*Client]struct{}),
		clientRooms:     make(map[*Client]map[string]struct{}),
		byUser:          make(map[string]map[*Client]struct{}),
		maxConnsPerUser: maxConnsPerUser,
	}
}

// Register mendaftarkan koneksi client baru ke Hub. Menolak bila batas per user terlampaui.
func (h *Hub) Register(c *Client) error {
	if c == nil {
		return errors.New("client nil")
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	conns := h.byUser[c.UserID]
	if len(conns) >= h.maxConnsPerUser {
		return ErrTooManyConnections
	}
	if conns == nil {
		conns = make(map[*Client]struct{})
		h.byUser[c.UserID] = conns
	}
	conns[c] = struct{}{}
	if h.clientRooms[c] == nil {
		h.clientRooms[c] = make(map[string]struct{})
	}
	return nil
}

// Unregister melepas client dari seluruh ruang dan mengembalikan daftar ruang
// yang terpengaruh agar pemanggil dapat menyiarkan pembaruan daftar online (presence).
func (h *Hub) Unregister(c *Client) []string {
	if c == nil {
		return nil
	}
	h.mu.Lock()
	affected := make([]string, 0, len(h.clientRooms[c]))
	for room := range h.clientRooms[c] {
		if members, ok := h.rooms[room]; ok {
			delete(members, c)
			if len(members) == 0 {
				delete(h.rooms, room)
			}
		}
		affected = append(affected, room)
	}
	delete(h.clientRooms, c)

	if conns, ok := h.byUser[c.UserID]; ok {
		delete(conns, c)
		if len(conns) == 0 {
			delete(h.byUser, c.UserID)
		}
	}
	h.mu.Unlock()

	c.CloseChannel()
	if c.conn != nil {
		_ = c.conn.Close()
	}
	return affected
}

// Join memasukkan client ke suatu ruang percakapan.
func (h *Hub) Join(c *Client, room string) {
	if c == nil || room == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	if _, registered := h.clientRooms[c]; !registered {
		return
	}
	if h.rooms[room] == nil {
		h.rooms[room] = make(map[*Client]struct{})
	}
	h.rooms[room][c] = struct{}{}
	h.clientRooms[c][room] = struct{}{}
}

// Leave mengeluarkan client dari suatu ruang percakapan.
func (h *Hub) Leave(c *Client, room string) {
	if c == nil || room == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	if members, ok := h.rooms[room]; ok {
		delete(members, c)
		if len(members) == 0 {
			delete(h.rooms, room)
		}
	}
	if rooms, ok := h.clientRooms[c]; ok {
		delete(rooms, room)
	}
}

// Broadcast menyiarkan payload hanya ke anggota ruang tertentu.
// Daftar target disalin di dalam RLock lalu pengiriman dilakukan di luar lock;
// client lambat yang antreannya penuh dilepas agar tidak menahan client lain.
func (h *Hub) Broadcast(room string, payload []byte, excludeClientID string) int {
	h.mu.RLock()
	members := h.rooms[room]
	targets := make([]*Client, 0, len(members))
	for c := range members {
		if excludeClientID != "" && c.ID == excludeClientID {
			continue
		}
		targets = append(targets, c)
	}
	h.mu.RUnlock()

	sent := 0
	var slow []*Client
	for _, c := range targets {
		if c.Enqueue(payload) {
			sent++
		} else {
			slow = append(slow, c)
		}
	}
	for _, c := range slow {
		h.Unregister(c)
	}
	return sent
}

// SendToUser mengirim payload ke seluruh koneksi aktif milik satu pengguna (mis. banyak tab).
func (h *Hub) SendToUser(userID string, payload []byte) int {
	h.mu.RLock()
	conns := h.byUser[userID]
	targets := make([]*Client, 0, len(conns))
	for c := range conns {
		targets = append(targets, c)
	}
	h.mu.RUnlock()

	sent := 0
	var slow []*Client
	for _, c := range targets {
		if c.Enqueue(payload) {
			sent++
		} else {
			slow = append(slow, c)
		}
	}
	for _, c := range slow {
		h.Unregister(c)
	}
	return sent
}

// OnlineUsers mengembalikan daftar pengguna unik yang sedang online di suatu ruang.
func (h *Hub) OnlineUsers(room string) []PresenceUser {
	h.mu.RLock()
	members := h.rooms[room]
	seen := make(map[string]PresenceUser, len(members))
	for c := range members {
		if _, exists := seen[c.UserID]; !exists {
			seen[c.UserID] = PresenceUser{
				UserID: c.UserID,
				Name:   c.UserName,
				Role:   c.Role,
			}
		}
	}
	h.mu.RUnlock()

	list := make([]PresenceUser, 0, len(seen))
	for _, u := range seen {
		list = append(list, u)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Role != list[j].Role {
			return list[i].Role < list[j].Role
		}
		return list[i].UserID < list[j].UserID
	})
	return list
}

// ActiveRooms mengembalikan daftar ruang yang saat ini memiliki minimal satu client terhubung.
// Dipakai oleh mekanisme sinkronisasi fallback bila MongoDB Change Stream tidak tersedia.
func (h *Hub) ActiveRooms() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()

	out := make([]string, 0, len(h.rooms))
	for room, members := range h.rooms {
		if len(members) > 0 {
			out = append(out, room)
		}
	}
	return out
}

// RoomCount mengembalikan jumlah koneksi aktif pada suatu ruang.
func (h *Hub) RoomCount(room string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.rooms[room])
}

// IsUserOnline mengecek apakah pengguna memiliki minimal satu koneksi aktif di Hub.
func (h *Hub) IsUserOnline(userID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.byUser[userID]) > 0
}
