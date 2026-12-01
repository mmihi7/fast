// Command fast-relay is the FAST receipt relay: a minimal hosted service that
// coordinates venue sessions, connected-customer presence, and generic receipt
// transfer for non-Tabeza venues. It serves the customer PWA and the venue QR.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tabeza/fast/internal/relayserver"
)

var version = "dev"

func main() {
	var (
		addr    = flag.String("addr", defaultAddr(), "HTTP bind address (PORT/ADDR env)")
		db      = flag.String("db", envOr("DB_PATH", "relay.db"), "SQLite database path")
		baseURL = flag.String("base-url", envOr("BASE_URL", "http://localhost:8080"), "Public base URL (for QR/join links)")
		ttl     = flag.Duration("ttl", 12*time.Hour, "Receipt pending TTL before expiry")
		showVer = flag.Bool("version", false, "Show version and exit")
	)
	flag.Parse()

	if *showVer {
		fmt.Println("fast-relay", version)
		os.Exit(0)
	}

	store, err := relayserver.NewStore(*db)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	defer store.Close()

	hub := relayserver.NewHub()
	srv := relayserver.NewServer(store, hub, *baseURL, *ttl)

	// TTL sweep: expire stale pending receipts and purge expired/declined rows.
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for range t.C {
			now := time.Now()
			if n, err := store.ExpirePending(now); err == nil && n > 0 {
				log.Printf("expired %d pending receipt(s)", n)
			}
			_ = store.DeleteExpired(now)
		}
	}()

	log.Printf("fast-relay %s listening on %s (base %s)", version, *addr, *baseURL)

	httpServer := &http.Server{
		Addr:    *addr,
		Handler: srv.Handler(),
	}

	go func() {
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("serve: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	log.Println("shutting down")
}

// defaultAddr honours PORT (PaaS convention) then ADDR, else :8080.
func defaultAddr() string {
	if p := os.Getenv("PORT"); p != "" {
		return ":" + p
	}
	return envOr("ADDR", ":8080")
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
