package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"vendora/chathub"
	"vendora/config"
	"vendora/model"

	"github.com/gofiber/fiber/v2"
	"github.com/gorilla/websocket"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	wsAuthTimeout   = 5 * time.Second
	wsWriteWait     = 10 * time.Second
	wsPongWait      = 60 * time.Second
	wsPingPeriod    = 25 * time.Second
	dedupWindowTTL  = 30 * time.Second
	fallbackSyncGap = 2 * time.Second
)

// ChatWSOptions mengonfigurasi perilaku handler WebSocket (memudahkan produksi & testing).
type ChatWSOptions struct {
	OriginChecker    func(origin string) bool
	AllowEmptyOrigin bool
	EditWindow       time.Duration
	AuthTimeout      time.Duration
	PingPeriod       time.Duration
	PongWait         time.Duration
}

// gorillaConn membungkus *websocket.Conn agar memenuhi antarmuka chathub.Conn
// serta menjaga penulisan frame tetap aman (gorilla melarang concurrent WriteMessage).
type gorillaConn struct {
	ws *websocket.Conn
	mu sync.Mutex
}

func (g *gorillaConn) WriteMessage(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	_ = g.ws.SetWriteDeadline(time.Now().Add(wsWriteWait))
	return g.ws.WriteMessage(websocket.TextMessage, data)
}

func (g *gorillaConn) WritePing() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	_ = g.ws.SetWriteDeadline(time.Now().Add(wsWriteWait))
	return g.ws.WriteMessage(websocket.PingMessage, nil)
}

func (g *gorillaConn) Close() error {
	return g.ws.Close()
}

// recentBroadcastCache mencegah pesan yang sudah disiarkan langsung oleh server WS
// ikut disiarkan dua kali saat MongoDB Change Stream / fallback sync membacanya ulang.
type recentBroadcastCache struct {
	mu    sync.Mutex
	items map[string]time.Time
}

func newRecentBroadcastCache() *recentBroadcastCache {
	return &recentBroadcastCache{items: make(map[string]time.Time)}
}

func (c *recentBroadcastCache) Mark(key string) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[key] = now
	if len(c.items) > 512 {
		for k, ts := range c.items {
			if now.Sub(ts) > dedupWindowTTL {
				delete(c.items, k)
			}
		}
	}
}

func (c *recentBroadcastCache) Seen(key string) bool {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	ts, ok := c.items[key]
	if !ok {
		return false
	}
	if now.Sub(ts) > dedupWindowTTL {
		delete(c.items, key)
		return false
	}
	return true
}

// ChatWSServer menyatukan Hub in-memory dengan persistensi MongoDB dan sinkronisasi lintas-proses.
type ChatWSServer struct {
	Hub    *chathub.Hub
	opts   ChatWSOptions
	upgr   websocket.Upgrader
	dedup  *recentBroadcastCache
	seqGen uint64
}

// NewChatWSServer membuat server WebSocket siap pasang ke http.ServeMux atau httptest.NewServer.
func NewChatWSServer(hub *chathub.Hub, opts ChatWSOptions) *ChatWSServer {
	if hub == nil {
		hub = chathub.NewHub(chathub.DefaultMaxConnsPerUser)
	}
	if opts.EditWindow <= 0 {
		opts.EditWindow = ChatEditWindow()
	}
	if opts.AuthTimeout <= 0 {
		opts.AuthTimeout = wsAuthTimeout
	}
	if opts.PingPeriod <= 0 {
		opts.PingPeriod = wsPingPeriod
	}
	if opts.PongWait <= 0 {
		opts.PongWait = wsPongWait
	}
	s := &ChatWSServer{
		Hub:   hub,
		opts:  opts,
		dedup: newRecentBroadcastCache(),
	}
	s.upgr = websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin: func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			if origin == "" {
				return s.opts.AllowEmptyOrigin
			}
			if s.opts.OriginChecker != nil {
				return s.opts.OriginChecker(origin)
			}
			return true
		},
	}
	return s
}

func (s *ChatWSServer) nextClientID() string {
	n := atomic.AddUint64(&s.seqGen, 1)
	return fmt.Sprintf("ws-%d-%d", time.Now().UnixNano(), n)
}

func wsErrorCode(err error) (code, msg string) {
	switch {
	case errors.Is(err, fiber.ErrUnauthorized):
		return "unauthorized", "Sesi tidak valid atau sudah berakhir"
	case errors.Is(err, fiber.ErrForbidden):
		return "forbidden", "Kamu tidak memiliki akses ke ruang chat ini"
	case errors.Is(err, fiber.ErrNotFound):
		return "not_found", "Data chat tidak ditemukan"
	case errors.Is(err, chathub.ErrChatLockedDispute):
		return "chat_locked_dispute", err.Error()
	case errors.Is(err, chathub.ErrNotMessageOwner):
		return "not_owner", err.Error()
	case errors.Is(err, chathub.ErrMessageDeleted):
		return "already_deleted", err.Error()
	case errors.Is(err, chathub.ErrAutoMessageImmutable):
		return "immutable_message", err.Error()
	case errors.Is(err, chathub.ErrEditWindowExpired):
		return "edit_window_expired", err.Error()
	case errors.Is(err, chathub.ErrProfanityDetected):
		return "profanity_blocked", err.Error()
	case errors.Is(err, chathub.ErrEmptyMessage),
		errors.Is(err, chathub.ErrMessageTooLong),
		errors.Is(err, chathub.ErrInvalidFrame):
		return "bad_request", err.Error()
	case errors.Is(err, chathub.ErrTooManyConnections):
		return "too_many_connections", err.Error()
	default:
		return "server_error", "Terjadi kesalahan saat memproses chat"
	}
}

func sendImmediateError(gc *gorillaConn, code, msg string) {
	_ = gc.WriteMessage(chathub.MustMarshal(chathub.OutboundFrame{
		Type:  "error",
		Code:  code,
		Error: msg,
	}))
}

// ServeHTTP melayani upgrade koneksi WebSocket pada endpoint /ws.
// Autentikasi WAJIB lewat frame JSON pertama (`{"type":"auth","token":"vdr_..."}`)
// agar token sesi tidak pernah tercatat di URL, log proxy, atau riwayat browser.
func (s *ChatWSServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ws, err := s.upgr.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(chathub.MaxWSFrameBytes)
	gc := &gorillaConn{ws: ws}

	// Tahap 1: tunggu frame `auth` pertama dengan batas waktu singkat.
	_ = ws.SetReadDeadline(time.Now().Add(s.opts.AuthTimeout))
	_, rawAuth, err := ws.ReadMessage()
	if err != nil {
		sendImmediateError(gc, "unauthorized", "Autentikasi WebSocket habis waktu atau gagal")
		_ = ws.Close()
		return
	}
	var authFrame chathub.InboundFrame
	if err := json.Unmarshal(rawAuth, &authFrame); err != nil || authFrame.Type != "auth" {
		sendImmediateError(gc, "unauthorized", "Frame pertama wajib berupa autentikasi")
		_ = ws.Close()
		return
	}

	authCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	user, _, err := VerifySessionToken(authCtx, authFrame.Token)
	cancel()
	if err != nil || user == nil || user.Banned {
		sendImmediateError(gc, "unauthorized", "Token sesi tidak valid, kedaluwarsa, atau akun diblokir")
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4001, "unauthorized"), time.Now().Add(time.Second))
		_ = ws.Close()
		return
	}

	client := chathub.NewClient(s.nextClientID(), user.ID.Hex(), user.Name, user.Role, gc, chathub.DefaultSendQueueSize)
	if err := s.Hub.Register(client); err != nil {
		code, msg := wsErrorCode(err)
		sendImmediateError(gc, code, msg)
		_ = ws.Close()
		return
	}

	// Mulai goroutine penulis (1 goroutine per client) + heartbeat ping berkala.
	stopPing := make(chan struct{})
	go client.WritePump()
	go func() {
		ticker := time.NewTicker(s.opts.PingPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := gc.WritePing(); err != nil {
					_ = gc.Close()
					return
				}
			case <-stopPing:
				return
			}
		}
	}()

	defer func() {
		close(stopPing)
		affected := s.Hub.Unregister(client)
		for _, room := range affected {
			s.broadcastPresence(room)
		}
	}()

	client.Enqueue(chathub.MustMarshal(chathub.OutboundFrame{
		Type:     "ack",
		Action:   "auth",
		UserID:   user.ID.Hex(),
		UserName: user.Name,
		Role:     user.Role,
	}))

	// Tahap 2: loop baca pesan selama koneksi hidup (1 goroutine per koneksi).
	_ = ws.SetReadDeadline(time.Now().Add(s.opts.PongWait))
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(s.opts.PongWait))
	})

	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(s.opts.PongWait))

		var frame chathub.InboundFrame
		if err := json.Unmarshal(data, &frame); err != nil {
			client.Enqueue(chathub.MustMarshal(chathub.OutboundFrame{
				Type:  "error",
				Code:  "bad_request",
				Error: "Format JSON tidak valid",
			}))
			continue
		}
		if err := chathub.ValidateInboundFrame(frame); err != nil {
			code, msg := wsErrorCode(err)
			client.Enqueue(chathub.MustMarshal(chathub.OutboundFrame{
				Type:        "error",
				Code:        code,
				Error:       msg,
				ClientMsgID: frame.ClientMsgID,
			}))
			continue
		}
		s.handleFrame(r.Context(), client, user, frame)
	}
}

func (s *ChatWSServer) broadcastPresence(room string) {
	payload := chathub.MustMarshal(chathub.OutboundFrame{
		Type:  "presence",
		Room:  room,
		Users: s.Hub.OnlineUsers(room),
	})
	s.Hub.Broadcast(room, payload, "")
}

func (s *ChatWSServer) handleFrame(parentCtx context.Context, client *chathub.Client, user *model.User, frame chathub.InboundFrame) {
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()

	sendErr := func(err error) {
		code, msg := wsErrorCode(err)
		client.Enqueue(chathub.MustMarshal(chathub.OutboundFrame{
			Type:        "error",
			Code:        code,
			Error:       msg,
			ClientMsgID: frame.ClientMsgID,
		}))
	}

	switch frame.Type {
	case "join":
		room := chathub.ResolveRoomName(frame)
		rc, err := AuthorizeRoom(ctx, user, room)
		if err != nil {
			sendErr(err)
			return
		}
		s.Hub.Join(client, rc.Room)
		client.Enqueue(chathub.MustMarshal(chathub.OutboundFrame{
			Type:   "ack",
			Action: "join",
			Room:   rc.Room,
			Locked: rc.DisputeLocked,
			Users:  s.Hub.OnlineUsers(rc.Room),
		}))
		s.broadcastPresence(rc.Room)

	case "leave":
		room := chathub.ResolveRoomName(frame)
		s.Hub.Leave(client, room)
		s.broadcastPresence(room)

	case "send":
		room := chathub.ResolveRoomName(frame)
		msg, greeting, rc, err := CreateRoomMessage(ctx, user, room, frame.Text, frame.ReplyTo)
		if err != nil {
			sendErr(err)
			return
		}
		// Pastikan pengirim tergabung di ruang agar menerima pembaruan selanjutnya.
		s.Hub.Join(client, rc.Room)
		s.dedup.Mark("insert:" + msg.ID.Hex())
		client.Enqueue(chathub.MustMarshal(chathub.OutboundFrame{
			Type:        "ack",
			Action:      "send",
			Room:        rc.Room,
			ClientMsgID: frame.ClientMsgID,
			Message:     msg,
		}))
		s.Hub.Broadcast(rc.Room, chathub.MustMarshal(chathub.OutboundFrame{
			Type:    "message",
			Room:    rc.Room,
			Message: msg,
		}), "")

		if greeting != nil {
			s.dedup.Mark("insert:" + greeting.ID.Hex())
			s.Hub.Broadcast(rc.Room, chathub.MustMarshal(chathub.OutboundFrame{
				Type:    "message",
				Room:    rc.Room,
				Message: greeting,
			}), "")
		}

	case "edit":
		updated, room, err := EditRoomMessage(ctx, user, frame.MessageID, frame.Text, time.Now(), s.opts.EditWindow)
		if err != nil {
			sendErr(err)
			return
		}
		s.dedup.Mark(fmt.Sprintf("edit:%s:%d", updated.ID.Hex(), updated.EditedAt.Time().UnixNano()))
		client.Enqueue(chathub.MustMarshal(chathub.OutboundFrame{
			Type:    "ack",
			Action:  "edit",
			Room:    room,
			Message: updated,
		}))
		s.Hub.Broadcast(room, chathub.MustMarshal(chathub.OutboundFrame{
			Type:    "message_updated",
			Room:    room,
			Message: updated,
		}), "")

	case "delete":
		deleted, room, err := SoftDeleteRoomMessage(ctx, user, frame.MessageID, time.Now(), s.opts.EditWindow)
		if err != nil {
			sendErr(err)
			return
		}
		s.dedup.Mark("delete:" + deleted.ID.Hex())
		client.Enqueue(chathub.MustMarshal(chathub.OutboundFrame{
			Type:      "ack",
			Action:    "delete",
			Room:      room,
			MessageID: deleted.ID.Hex(),
			Message:   deleted,
		}))
		s.Hub.Broadcast(room, chathub.MustMarshal(chathub.OutboundFrame{
			Type:      "message_deleted",
			Room:      room,
			MessageID: deleted.ID.Hex(),
			Message:   deleted,
		}), "")

	case "read":
		room := chathub.ResolveRoomName(frame)
		count, rc, err := MarkRoomRead(ctx, user, room)
		if err != nil {
			sendErr(err)
			return
		}
		if count > 0 {
			s.Hub.Broadcast(rc.Room, chathub.MustMarshal(chathub.OutboundFrame{
				Type:      "read_receipt",
				Room:      rc.Room,
				UserID:    user.ID.Hex(),
				ReadCount: count,
			}), "")
		}

	case "typing":
		room := chathub.ResolveRoomName(frame)
		if _, err := AuthorizeRoom(ctx, user, room); err != nil {
			return
		}
		s.Hub.Broadcast(room, chathub.MustMarshal(chathub.OutboundFrame{
			Type:     "typing",
			Room:     room,
			UserID:   user.ID.Hex(),
			UserName: user.Name,
			Role:     user.Role,
			IsTyping: frame.IsTyping,
		}), client.ID)
	}
}

// StartMessageSyncWatcher memantau perubahan pada koleksi `messages` (mis. foto yang
// dikirim lewat endpoint REST Vercel atau pesan sistem saat sengketa dibuka) lalu
// meneruskannya ke client WebSocket terkait.
// Memakai MongoDB Change Stream bila didukung replica set (Atlas), dan otomatis
// beralih ke polling ringan ruang aktif jika MongoDB standalone tidak mendukung Change Stream.
func (s *ChatWSServer) StartMessageSyncWatcher(ctx context.Context) {
	if config.DB == nil {
		return
	}
	go func() {
		if err := s.watchChangeStream(ctx); err != nil && ctx.Err() == nil {
			log.Printf("chatserver: MongoDB Change Stream tidak aktif (%v); beralih ke sinkronisasi ruang aktif berkala", err)
			s.pollActiveRoomsLoop(ctx)
		}
	}()
}

func (s *ChatWSServer) watchChangeStream(ctx context.Context) error {
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.D{
			{Key: "operationType", Value: bson.D{{Key: "$in", Value: bson.A{"insert", "update"}}}},
		}}},
	}
	opts := options.ChangeStream().SetFullDocument(options.UpdateLookup)
	stream, err := config.DB.Collection("messages").Watch(ctx, pipeline, opts)
	if err != nil {
		return err
	}
	defer stream.Close(ctx)

	log.Println("chatserver: MongoDB Change Stream aktif pada koleksi messages")
	for stream.Next(ctx) {
		var evt struct {
			OperationType string        `bson:"operationType"`
			FullDocument  model.Message `bson:"fullDocument"`
		}
		if err := stream.Decode(&evt); err != nil {
			continue
		}
		s.relaySyncedMessage(ctx, evt.OperationType, &evt.FullDocument)
	}
	return stream.Err()
}

func (s *ChatWSServer) pollActiveRoomsLoop(ctx context.Context) {
	ticker := time.NewTicker(fallbackSyncGap)
	defer ticker.Stop()
	lastSeen := time.Now().Add(-2 * time.Second)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rooms := s.Hub.ActiveRooms()
			if len(rooms) == 0 {
				lastSeen = time.Now()
				continue
			}
			qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			cur, err := config.DB.Collection("messages").Find(qCtx, bson.M{
				"room":       bson.M{"$in": rooms},
				"created_at": bson.M{"$gt": primitive.NewDateTimeFromTime(lastSeen)},
			}, options.Find().SetSort(bson.M{"created_at": 1}).SetLimit(50))
			if err == nil {
				var msgs []model.Message
				_ = cur.All(qCtx, &msgs)
				cur.Close(qCtx)
				for i := range msgs {
					s.relaySyncedMessage(qCtx, "insert", &msgs[i])
					if t := msgs[i].CreatedAt.Time(); t.After(lastSeen) {
						lastSeen = t
					}
				}
			}
			cancel()
		}
	}
}

func (s *ChatWSServer) relaySyncedMessage(ctx context.Context, op string, m *model.Message) {
	if m == nil || m.ID.IsZero() {
		return
	}
	room, _, err := resolveMessageRoom(ctx, m)
	if err != nil || room == "" {
		return
	}
	if s.Hub.RoomCount(room) == 0 {
		return
	}
	switch {
	case op == "insert":
		key := "insert:" + m.ID.Hex()
		if s.dedup.Seen(key) {
			return
		}
		s.dedup.Mark(key)
		s.Hub.Broadcast(room, chathub.MustMarshal(chathub.OutboundFrame{
			Type:    "message",
			Room:    room,
			Message: m,
		}), "")
		if m.Kind == "system" && m.DisputeID != nil {
			s.Hub.Broadcast(room, chathub.MustMarshal(chathub.OutboundFrame{
				Type:   "room_locked",
				Room:   room,
				Locked: true,
			}), "")
		}
	case op == "update" && m.DeletedAt != nil:
		key := "delete:" + m.ID.Hex()
		if s.dedup.Seen(key) {
			return
		}
		s.dedup.Mark(key)
		s.Hub.Broadcast(room, chathub.MustMarshal(chathub.OutboundFrame{
			Type:      "message_deleted",
			Room:      room,
			MessageID: m.ID.Hex(),
			Message:   m,
		}), "")
	case op == "update" && m.EditedAt != nil:
		key := fmt.Sprintf("edit:%s:%d", m.ID.Hex(), m.EditedAt.Time().UnixNano())
		if s.dedup.Seen(key) {
			return
		}
		s.dedup.Mark(key)
		s.Hub.Broadcast(room, chathub.MustMarshal(chathub.OutboundFrame{
			Type:    "message_updated",
			Room:    room,
			Message: m,
		}), "")
	}
}
