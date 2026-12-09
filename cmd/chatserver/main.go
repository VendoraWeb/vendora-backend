package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vendora/chathub"
	"vendora/config"
	"vendora/controller"
	"vendora/url"
)

// Server chat terpisah "1 server untuk semua" (Opsi A).
// Berjalan sebagai satu proses hidup terus (Render/Railway/lokal) dengan Hub koneksi
// in-memory ala Netpro Modul 8, berbagi MongoDB Atlas dan koleksi `sessions` yang sama
// dengan backend REST Vercel.
func main() {
	config.ConnectDB()
	controller.EnsureChatIndexes()
	controller.EnsureSessionIndexes()

	maxConns := chathub.DefaultMaxConnsPerUser
	if raw := strings.TrimSpace(os.Getenv("CHAT_MAX_CONNS_PER_USER")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 50 {
			maxConns = n
		}
	}

	hub := chathub.NewHub(maxConns)
	wsServer := controller.NewChatWSServer(hub, controller.ChatWSOptions{
		OriginChecker: url.IsAllowedOrigin,
		EditWindow:    controller.ChatEditWindow(),
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	wsServer.StartMessageSyncWatcher(ctx)

	mux := http.NewServeMux()
	mux.Handle("/ws", wsServer)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":       "ok",
			"service":      "vendora-chatserver",
			"active_rooms": len(hub.ActiveRooms()),
		})
	})

	// Di cloud (Render/Railway), platform menyuntikkan PORT untuk layanan tunggal.
	// Di lokal, backend/.env memakai PORT=8081 untuk server REST, sehingga chatserver
	// memakai CHAT_PORT atau default 8082 agar tidak bentrok dengan REST API.
	port := strings.TrimSpace(os.Getenv("CHAT_PORT"))
	if port == "" && (os.Getenv("RENDER") != "" || os.Getenv("RAILWAY_ENVIRONMENT") != "") {
		port = strings.TrimSpace(os.Getenv("PORT"))
	}
	if port == "" {
		port = "8082"
	}

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("Vendora Chat WebSocket Server berjalan di :%s (endpoint /ws, /health)", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("chatserver error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("chatserver: menerima sinyal berhenti, menutup koneksi dengan rapi...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
