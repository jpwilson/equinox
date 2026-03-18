// Package manifold implements the venue adapter for Manifold Markets.
//
// Manifold Markets is an open prediction market platform with a fully
// public API (https://api.manifold.markets). It supports both play-money
// and real-money (sweepstakes) markets.
//
// Key normalization challenges:
// - Uses a CPMM (constant product market maker) mechanism
// - Probability is directly available (not price-based)
// - No traditional order book; prices come from the AMM
// - Mix of play-money and real-money markets
package manifold

import (
	"context"
	"encoding/json"
	"equinox/internal/model"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	baseURL = "https://api.manifold.markets/v0"
)

// Client implements the venue.Venue interface for Manifold Markets.
type Client struct {
	httpClient *http.Client
}

// New creates a new Manifold Markets client.
func New() *Client {
	return &Client{
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *Client) Slug() string { return "manifold" }
func (c *Client) Name() string { return "Manifold Markets" }

// manifoldMarket represents a market from the Manifold API.
type manifoldMarket struct {
	ID               string  `json:"id"`
	Question         string  `json:"question"`
	Description      interface{} `json:"description"` // Can be string or rich text object
	Slug             string  `json:"slug"`
	CreatorUsername   string  `json:"creatorUsername"`
	Probability      float64 `json:"probability"`
	Pool             *pool   `json:"pool"`
	OutcomeType      string  `json:"outcomeType"` // BINARY, MULTIPLE_CHOICE, etc.
	Mechanism        string  `json:"mechanism"`
	Volume           float64 `json:"volume"`
	Volume24Hours    float64 `json:"volume24Hours"`
	TotalLiquidity   float64 `json:"totalLiquidity"`
	CloseTime        int64   `json:"closeTime"` // Unix millis
	IsResolved       bool    `json:"isResolved"`
	URL              string  `json:"url"`
	UniqueBettorCount int    `json:"uniqueBettorCount"`
	GroupSlugs       []string `json:"groupSlugs"` // Topic tags
}

type pool struct {
	YES float64 `json:"YES"`
	NO  float64 `json:"NO"`
}

// FetchMarkets retrieves active markets from Manifold's API.
// We fetch by multiple sort orders to maximize the chance of finding
// cross-venue overlap with Polymarket and Kalshi.
func (c *Client) FetchMarkets(ctx context.Context, limit int) ([]model.Market, error) {
	seen := make(map[string]bool)
	var allMarkets []model.Market

	// Fetch by liquidity (deepest markets) and by volume (most traded)
	sorts := []string{"liquidity", "score"}
	perSort := limit / len(sorts)
	if perSort < 20 {
		perSort = 20
	}

	for _, sort := range sorts {
		url := fmt.Sprintf("%s/search-markets?limit=%d&sort=%s&filter=open&contractType=BINARY", baseURL, perSort, sort)

		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			continue
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			continue
		}

		var raw []manifoldMarket
		json.NewDecoder(resp.Body).Decode(&raw)
		resp.Body.Close()

		for _, mm := range raw {
			if mm.IsResolved || seen[mm.ID] {
				continue
			}
			seen[mm.ID] = true
			allMarkets = append(allMarkets, c.normalize(mm))
		}
	}

	return allMarkets, nil
}

// normalize converts a Manifold API market into our canonical model.
func (c *Client) normalize(mm manifoldMarket) model.Market {
	prob := mm.Probability

	// Manifold gives probability directly. Derive bid/ask from AMM pool
	// In a CPMM, there's no traditional order book. The probability IS the price.
	// We add a small synthetic spread to reflect AMM slippage on small trades.
	spread := 0.01 // 1% synthetic spread for AMM
	outcomes := []model.Outcome{
		{
			Name:        "Yes",
			Probability: prob,
			BestBid:     max(0, prob-spread/2),
			BestAsk:     min(1, prob+spread/2),
		},
		{
			Name:        "No",
			Probability: 1 - prob,
			BestBid:     max(0, (1-prob)-spread/2),
			BestAsk:     min(1, (1-prob)+spread/2),
		},
	}

	closeTime := time.Time{}
	if mm.CloseTime > 0 {
		closeTime = time.UnixMilli(mm.CloseTime)
	}

	category := inferCategory(mm.GroupSlugs)

	return model.Market{
		ID:          fmt.Sprintf("manifold-%s", mm.ID),
		VenueSlug:   "manifold",
		VenueID:     mm.ID,
		Question:    mm.Question,
		Category:    category,
		Outcomes:    outcomes,
		CloseTime:   closeTime,
		Volume:      mm.Volume,
		Liquidity:   mm.TotalLiquidity,
		LastUpdated: time.Now(),
		SourceURL:   fmt.Sprintf("https://manifold.markets/%s/%s", mm.CreatorUsername, mm.Slug),
		RawData: map[string]interface{}{
			"mechanism":     mm.Mechanism,
			"outcome_type":  mm.OutcomeType,
			"bettor_count":  mm.UniqueBettorCount,
			"group_slugs":   mm.GroupSlugs,
		},
	}
}

// inferCategory tries to determine a market's category from Manifold's topic tags.
func inferCategory(slugs []string) string {
	categoryMap := map[string]string{
		"politics":       "politics",
		"us-politics":    "politics",
		"elections":      "politics",
		"trump":          "politics",
		"biden":          "politics",
		"sports":         "sports",
		"nba":            "sports",
		"nfl":            "sports",
		"technology":     "technology",
		"ai":             "technology",
		"crypto":         "crypto",
		"bitcoin":        "crypto",
		"ethereum":       "crypto",
		"science":        "science",
		"climate":        "science",
		"economics":      "economics",
		"finance":        "economics",
		"stocks":         "economics",
	}

	for _, slug := range slugs {
		lower := strings.ToLower(slug)
		if cat, ok := categoryMap[lower]; ok {
			return cat
		}
	}
	return "other"
}
