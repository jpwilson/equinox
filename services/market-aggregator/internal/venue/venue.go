// Package venue defines the interface that all venue adapters must implement.
//
// Each prediction market platform (Polymarket, Kalshi, Manifold) has its own
// API, data format, and contract structure. Venue adapters translate these
// platform-specific details into our canonical model.
package venue

import (
	"context"
	"equinox/internal/model"
)

// Venue is the interface every prediction market adapter must implement.
// It provides a uniform way to fetch and normalize market data regardless
// of the underlying platform's API structure.
type Venue interface {
	// Slug returns a short, unique identifier for this venue (e.g., "polymarket").
	Slug() string

	// Name returns the human-readable venue name.
	Name() string

	// FetchMarkets retrieves active markets from the venue and returns them
	// in canonical form. The limit parameter controls how many markets to fetch.
	FetchMarkets(ctx context.Context, limit int) ([]model.Market, error)
}
