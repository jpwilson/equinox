// Package polymarket implements the venue adapter for Polymarket.
//
// Polymarket is a crypto-based prediction market platform. We use their
// Gamma API (https://gamma-api.polymarket.com) which is fully public
// and requires no authentication for reading market data.
//
// Key normalization challenges:
// - Prices are expressed as token prices (0 to 1)
// - Markets can be multi-outcome (not just binary)
// - Volume is in USDC (stablecoin, ~1:1 USD)
package polymarket

import (
	"context"
	"encoding/json"
	"equinox/internal/model"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	baseURL = "https://gamma-api.polymarket.com"
)

// Client implements the venue.Venue interface for Polymarket.
type Client struct {
	httpClient *http.Client
}

// New creates a new Polymarket client.
func New() *Client {
	return &Client{
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *Client) Slug() string { return "polymarket" }
func (c *Client) Name() string { return "Polymarket" }

// gammaMarket represents a market as returned by the Polymarket Gamma API.
type gammaMarket struct {
	ID              string `json:"id"`
	Question        string `json:"question"`
	Description     string `json:"description"`
	Slug            string `json:"slug"`
	Active          bool   `json:"active"`
	Closed          bool   `json:"closed"`
	OutcomePrices   string `json:"outcomePrices"`   // JSON string: "[\"0.85\",\"0.15\"]"
	Outcomes        string `json:"outcomes"`         // JSON string: "[\"Yes\",\"No\"]"
	Volume          string `json:"volume"`           // String number
	Liquidity       string `json:"liquidity"`        // String number
	EndDateISO      string `json:"end_date_iso"`
	Category        string `json:"category"`
	MarketSlug      string `json:"market_slug"`
}

// FetchMarkets retrieves active markets from Polymarket's Gamma API.
func (c *Client) FetchMarkets(ctx context.Context, limit int) ([]model.Market, error) {
	url := fmt.Sprintf("%s/markets?limit=%d&active=true&closed=false", baseURL, limit)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("polymarket: creating request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("polymarket: fetching markets: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("polymarket: unexpected status %d", resp.StatusCode)
	}

	var raw []gammaMarket
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("polymarket: decoding response: %w", err)
	}

	markets := make([]model.Market, 0, len(raw))
	for _, gm := range raw {
		m, err := c.normalize(gm)
		if err != nil {
			continue // Skip markets we can't normalize; log in production
		}
		markets = append(markets, m)
	}

	return markets, nil
}

// normalize converts a Polymarket Gamma API market into our canonical model.
func (c *Client) normalize(gm gammaMarket) (model.Market, error) {
	// Parse outcomes and prices from JSON-encoded strings
	var outcomeNames []string
	var outcomePrices []string

	if gm.Outcomes != "" {
		if err := json.Unmarshal([]byte(gm.Outcomes), &outcomeNames); err != nil {
			return model.Market{}, fmt.Errorf("parsing outcomes: %w", err)
		}
	}
	if gm.OutcomePrices != "" {
		if err := json.Unmarshal([]byte(gm.OutcomePrices), &outcomePrices); err != nil {
			return model.Market{}, fmt.Errorf("parsing outcome prices: %w", err)
		}
	}

	outcomes := make([]model.Outcome, 0, len(outcomeNames))
	for i, name := range outcomeNames {
		prob := 0.0
		if i < len(outcomePrices) {
			prob, _ = strconv.ParseFloat(outcomePrices[i], 64)
		}
		outcomes = append(outcomes, model.Outcome{
			Name:        name,
			Probability: prob,
			BestBid:     prob, // Gamma API doesn't give order book; use price as proxy
			BestAsk:     prob,
		})
	}

	closeTime := time.Time{}
	if gm.EndDateISO != "" {
		closeTime, _ = time.Parse(time.RFC3339, gm.EndDateISO)
	}

	volume, _ := strconv.ParseFloat(gm.Volume, 64)
	liquidity, _ := strconv.ParseFloat(gm.Liquidity, 64)

	category := strings.ToLower(gm.Category)
	if category == "" {
		category = "unknown"
	}

	return model.Market{
		ID:        fmt.Sprintf("polymarket-%s", gm.ID),
		VenueSlug: "polymarket",
		VenueID:   gm.ID,
		Question:  gm.Question,
		Description: gm.Description,
		Category:  category,
		Outcomes:  outcomes,
		CloseTime: closeTime,
		Volume:    volume, // USDC ≈ USD
		Liquidity: liquidity,
		LastUpdated: time.Now(),
		SourceURL:   fmt.Sprintf("https://polymarket.com/event/%s", gm.Slug),
		RawData: map[string]interface{}{
			"gamma_id":  gm.ID,
			"slug":      gm.Slug,
			"active":    gm.Active,
		},
	}, nil
}
