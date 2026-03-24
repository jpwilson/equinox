// Equinox: Cross-Venue Prediction Market Aggregation & Routing Simulation
//
// This is the entry point for the Equinox server. It wires together:
// - Venue adapters (Polymarket, Kalshi, Manifold Markets)
// - The equivalence matcher
// - The routing engine
// - The FAQ store
// - The HTTP API and web dashboard
package main

import (
	"context"
	"equinox/internal/api"
	"equinox/internal/faq"
	"equinox/internal/matcher"
	"equinox/internal/router"
	"equinox/internal/venue"
	"equinox/internal/venue/kalshi"
	"equinox/internal/venue/manifold"
	"equinox/internal/venue/polymarket"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	faqPath := os.Getenv("FAQ_PATH")
	if faqPath == "" {
		faqPath = "data/faq.json"
	}

	// Initialize venue adapters
	venues := []venue.Venue{
		polymarket.New(),
		kalshi.New(),
		manifold.New(),
	}

	log.Printf("INFO: initialized %d venue adapters", len(venues))
	for _, v := range venues {
		log.Printf("INFO:   - %s (%s)", v.Name(), v.Slug())
	}

	// Initialize matcher with default config
	m := matcher.New(matcher.DefaultConfig())

	// Initialize router with default config
	r := router.New(router.DefaultConfig())

	// Initialize FAQ store
	fs, err := faq.NewStore(faqPath)
	if err != nil {
		log.Fatalf("FATAL: initializing FAQ store: %v", err)
	}

	// Create API server
	srv, err := api.NewServer(venues, m, r, fs)
	if err != nil {
		log.Fatalf("FATAL: creating server: %v", err)
	}

	// Register routes
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	// Create HTTP server
	httpServer := &http.Server{
		Addr:         ":" + port,
		Handler:      mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	// Start background sync: initial sync + every 5 minutes
	syncCtx, syncCancel := context.WithCancel(context.Background())
	srv.StartBackgroundSync(syncCtx, 5*time.Minute)

	// Graceful shutdown
	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)

	go func() {
		log.Printf("INFO: Equinox server starting on http://localhost:%s", port)
		fmt.Printf("\n  Equinox | Prediction Market Aggregator\n")
		fmt.Printf("  Dashboard:  http://localhost:%s\n", port)
		fmt.Printf("  Markets:    http://localhost:%s/markets\n", port)
		fmt.Printf("  Matches:    http://localhost:%s/matches\n", port)
		fmt.Printf("  Routing:    http://localhost:%s/routing\n", port)
		fmt.Printf("  Status:     http://localhost:%s/status\n", port)
		fmt.Printf("  FAQ:        http://localhost:%s/faq\n", port)
		fmt.Printf("  Health:     http://localhost:%s/health\n\n", port)

		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("FATAL: server error: %v", err)
		}
	}()

	<-done
	syncCancel()
	log.Println("INFO: shutting down...")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		log.Fatalf("FATAL: shutdown error: %v", err)
	}

	log.Println("INFO: server stopped")
}
