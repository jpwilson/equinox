// Package model defines the canonical, venue-agnostic market representation.
//
// Design Decision: We deliberately separate "what happened in the real world"
// (an Event) from "how a venue lets you trade on it" (a Market). Two venues
// may offer markets on the same event but with different contract structures,
// fee models, and participant pools. Our canonical model captures this
// distinction rather than flattening it away.
package model

import "time"

// Event represents a real-world occurrence that prediction markets trade on.
// Multiple Markets across different Venues may reference the same Event.
type Event struct {
	ID          string
	Title       string // Normalized, human-readable description
	Category    string // e.g., "politics", "sports", "crypto", "science"
	Keywords    []string
	ExpectedEnd time.Time // When the event outcome is expected to be known
}

// Market represents a single tradeable contract on a specific venue.
// This is the canonical internal representation — venue adapters translate
// their native formats into this structure.
type Market struct {
	ID          string
	VenueSlug   string    // e.g., "polymarket", "kalshi", "manifold"
	VenueID     string    // The venue's native identifier
	Question    string    // The market question as stated on the venue
	Description string    // Additional context if available
	Category    string    // Normalized category
	Outcomes    []Outcome // Possible outcomes (usually Yes/No for binary)
	CloseTime   time.Time // When trading closes
	Volume      float64   // Total volume traded (normalized to USD where possible)
	Liquidity   float64   // Available liquidity (normalized to USD)
	LastUpdated time.Time
	SourceURL   string                 // Link to the market on the venue
	RawData     map[string]interface{} // Preserve the original venue data
}

// Outcome represents one possible outcome in a market.
type Outcome struct {
	Name        string  // e.g., "Yes", "No", "Trump", "Biden"
	Probability float64 // Current implied probability (0.0 to 1.0)
	BestBid     float64 // Best available bid price (0.0 to 1.0)
	BestAsk     float64 // Best available ask price (0.0 to 1.0)
}

// Spread returns the bid-ask spread for this outcome.
func (o Outcome) Spread() float64 {
	if o.BestAsk == 0 && o.BestBid == 0 {
		return 0
	}
	return o.BestAsk - o.BestBid
}

// MatchResult represents a detected equivalence between markets on different venues.
type MatchResult struct {
	EventTitle  string    // Inferred event title
	Markets     []Market  // Markets that appear to reference the same event
	Confidence  float64   // Confidence score (0.0 to 1.0)
	Method      string    // How the match was determined
	Explanation string    // Human-readable explanation of why these match
	MatchedAt   time.Time // When the match was detected
}

// RouteRequest represents a hypothetical order to be routed.
type RouteRequest struct {
	Question string  // What event to trade on (used to find matched markets)
	Outcome  string  // Which outcome to buy (e.g., "Yes")
	Amount   float64 // Hypothetical order size in USD
}

// RouteDecision represents the routing engine's recommendation.
type RouteDecision struct {
	Request       RouteRequest
	SelectedVenue string      // Which venue was chosen
	Market        Market      // The specific market to trade on
	Reasons       []string    // Why this venue was selected
	Alternatives  []Alternative // Other venues considered
	Warnings      []string    // Any caveats or risks
}

// Alternative represents a venue that was considered but not selected.
type Alternative struct {
	VenueSlug string
	Market    Market
	Reason    string // Why it wasn't selected
}
