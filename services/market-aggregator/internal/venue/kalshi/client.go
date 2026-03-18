// Package kalshi implements the venue adapter for Kalshi.
//
// Kalshi is a CFTC-regulated prediction market exchange. Their public API
// provides market data including order book information.
//
// Key normalization challenges:
// - Prices are in cents (0 to 100) rather than probability (0 to 1)
// - Markets are organized into "events" with multiple contracts
// - Regulatory status differs from crypto-based venues
// - Has explicit yes/no bid-ask prices
package kalshi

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
	baseURL = "https://api.elections.kalshi.com/trade-api/v2"
)

// Client implements the venue.Venue interface for Kalshi.
type Client struct {
	httpClient *http.Client
}

// New creates a new Kalshi client.
func New() *Client {
	return &Client{
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *Client) Slug() string { return "kalshi" }
func (c *Client) Name() string { return "Kalshi" }

// kalshiResponse is the top-level API response.
type kalshiResponse struct {
	Markets []kalshiMarket `json:"markets"`
	Cursor  string         `json:"cursor"`
}

// kalshiMarket represents a market from the Kalshi API.
type kalshiMarket struct {
	Ticker       string  `json:"ticker"`
	EventTicker  string  `json:"event_ticker"`
	Title        string  `json:"title"`
	Subtitle     string  `json:"subtitle"`
	Status       string  `json:"status"`
	MarketType   string  `json:"market_type"`
	YesBid       float64 `json:"yes_bid"`
	YesAsk       float64 `json:"yes_ask"`
	NoBid        float64 `json:"no_bid"`
	NoAsk        float64 `json:"no_ask"`
	LastPrice    float64 `json:"last_price"`
	YesBidDollars string `json:"yes_bid_dollars"`
	YesAskDollars string `json:"yes_ask_dollars"`
	NoBidDollars  string `json:"no_bid_dollars"`
	NoAskDollars  string `json:"no_ask_dollars"`
	LastPriceDollars string `json:"last_price_dollars"`
	Volume       float64 `json:"volume"`
	VolumeStr    string  `json:"volume_fp"`
	Volume24h    string  `json:"volume_24h_fp"`
	Liquidity    float64 `json:"liquidity"`
	LiquidityDollars string `json:"liquidity_dollars"`
	OpenInterest string  `json:"open_interest_fp"`
	CloseTime    string  `json:"close_time"`
	ExpTime      string  `json:"expiration_time"`
	Category     string  `json:"category"`
}

// FetchMarkets retrieves active markets from Kalshi's API.
func (c *Client) FetchMarkets(ctx context.Context, limit int) ([]model.Market, error) {
	url := fmt.Sprintf("%s/markets?limit=%d&status=open", baseURL, limit)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("kalshi: creating request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("kalshi: fetching markets: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("kalshi: unexpected status %d", resp.StatusCode)
	}

	var result kalshiResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("kalshi: decoding response: %w", err)
	}

	markets := make([]model.Market, 0, len(result.Markets))
	for _, km := range result.Markets {
		m := c.normalize(km)
		markets = append(markets, m)
	}

	return markets, nil
}

// normalize converts a Kalshi API market into our canonical model.
// Kalshi prices are in cents (0-100); we normalize to probability (0-1).
func (c *Client) normalize(km kalshiMarket) model.Market {
	// Kalshi uses cents (0-100 scale), normalize to 0-1
	yesBid := km.YesBid / 100.0
	yesAsk := km.YesAsk / 100.0
	noBid := km.NoBid / 100.0
	noAsk := km.NoAsk / 100.0
	lastPrice := km.LastPrice / 100.0

	// If dollar prices are available, prefer those
	if km.YesBidDollars != "" {
		// Dollar prices are already in 0-1 range (e.g., "0.65")
		fmt.Sscanf(km.YesBidDollars, "%f", &yesBid)
		fmt.Sscanf(km.YesAskDollars, "%f", &yesAsk)
		fmt.Sscanf(km.NoBidDollars, "%f", &noBid)
		fmt.Sscanf(km.NoAskDollars, "%f", &noAsk)
		fmt.Sscanf(km.LastPriceDollars, "%f", &lastPrice)
	}

	outcomes := []model.Outcome{
		{
			Name:        "Yes",
			Probability: lastPrice,
			BestBid:     yesBid,
			BestAsk:     yesAsk,
		},
		{
			Name:        "No",
			Probability: 1 - lastPrice,
			BestBid:     noBid,
			BestAsk:     noAsk,
		},
	}

	closeTime := time.Time{}
	if km.CloseTime != "" {
		closeTime, _ = time.Parse(time.RFC3339, km.CloseTime)
	}

	question := km.Title
	if km.Subtitle != "" {
		question = km.Title + " — " + km.Subtitle
	}

	category := strings.ToLower(km.Category)
	if category == "" {
		category = "politics" // Kalshi elections API is politics-focused
	}

	return model.Market{
		ID:          fmt.Sprintf("kalshi-%s", km.Ticker),
		VenueSlug:   "kalshi",
		VenueID:     km.Ticker,
		Question:    question,
		Category:    category,
		Outcomes:    outcomes,
		CloseTime:   closeTime,
		Volume:      km.Volume,
		Liquidity:   km.Liquidity,
		LastUpdated: time.Now(),
		SourceURL:   fmt.Sprintf("https://kalshi.com/markets/%s", km.EventTicker),
		RawData: map[string]interface{}{
			"ticker":       km.Ticker,
			"event_ticker": km.EventTicker,
			"market_type":  km.MarketType,
			"status":       km.Status,
		},
	}
}
