package main

import (
	"fmt"
	"log"

	"vendora/config"
	"vendora/url"
)

// Utilitas pemasangan indeks terpisah (`go run ./cmd/ensure_indexes`).
// Memasang seluruh indeks MongoDB dan paket sewa bawaan sekali di luar jalur permintaan HTTP.
func main() {
	config.ConnectDB()
	if config.DB == nil {
		log.Fatal("Database belum terhubung. Periksa MONGO_URI terlebih dahulu.")
	}
	fmt.Println("Memastikan seluruh indeks MongoDB dan paket sewa bawaan...")
	url.EnsureAllIndexes()
	fmt.Println("Selesai: seluruh indeks Vendora sudah terpasang.")
}
