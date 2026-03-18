package router

import (
	"equinox/internal/model"
	"testing"
	"time"
)

func TestRouteSelectsBestPrice(t *testing.T) {
	r := New(DefaultConfig())

	match := model.MatchResult{
		EventTitle: "Will X happen?",
		Markets: []model.Market{
			{
				ID:        "venue-a-1",
				VenueSlug: "venue-a",
				Question:  "Will X happen?",
				Outcomes: []model.Outcome{
					{Name: "Yes", Probability: 0.60, BestBid: 0.59, BestAsk: 0.61},
					{Name: "No", Probability: 0.40, BestBid: 0.39, BestAsk: 0.41},
				},
				Liquidity: 100000,
				Volume:    500000,
			},
			{
				ID:        "venue-b-1",
				VenueSlug: "venue-b",
				Question:  "Will X happen?",
				Outcomes: []model.Outcome{
					{Name: "Yes", Probability: 0.65, BestBid: 0.64, BestAsk: 0.66},
					{Name: "No", Probability: 0.35, BestBid: 0.34, BestAsk: 0.36},
				},
				Liquidity: 100000,
				Volume:    500000,
			},
		},
	}

	req := model.RouteRequest{
		Question: "Will X happen?",
		Outcome:  "Yes",
		Amount:   100,
	}

	decision := r.Route(req, match)

	// Venue A has a lower ask price (0.61 vs 0.66), so it should be selected
	if decision.SelectedVenue != "venue-a" {
		t.Errorf("expected venue-a (lower ask), got %s", decision.SelectedVenue)
	}

	if len(decision.Reasons) == 0 {
		t.Error("expected at least one reason for the decision")
	}

	if len(decision.Alternatives) == 0 {
		t.Error("expected at least one alternative")
	}
}

func TestRoutePrefersLiquidity(t *testing.T) {
	r := New(Config{
		PriceWeight:     0.20,
		SpreadWeight:    0.10,
		LiquidityWeight: 0.50, // Heavy weight on liquidity
		VolumeWeight:    0.20,
	})

	match := model.MatchResult{
		EventTitle: "Will Y happen?",
		Markets: []model.Market{
			{
				ID:        "low-liq",
				VenueSlug: "venue-a",
				Question:  "Will Y happen?",
				Outcomes: []model.Outcome{
					{Name: "Yes", Probability: 0.50, BestBid: 0.49, BestAsk: 0.51},
				},
				Liquidity: 100,     // Very low liquidity
				Volume:    1000,
			},
			{
				ID:        "high-liq",
				VenueSlug: "venue-b",
				Question:  "Will Y happen?",
				Outcomes: []model.Outcome{
					{Name: "Yes", Probability: 0.52, BestBid: 0.51, BestAsk: 0.53},
				},
				Liquidity: 1000000, // High liquidity
				Volume:    5000000,
			},
		},
	}

	req := model.RouteRequest{Outcome: "Yes", Amount: 100}
	decision := r.Route(req, match)

	// Despite slightly worse price, venue-b has much more liquidity
	if decision.SelectedVenue != "venue-b" {
		t.Errorf("expected venue-b (high liquidity), got %s", decision.SelectedVenue)
	}
}

func TestRouteWarnsOnLargeOrder(t *testing.T) {
	r := New(DefaultConfig())

	match := model.MatchResult{
		Markets: []model.Market{
			{
				ID:        "m1",
				VenueSlug: "venue-a",
				Outcomes: []model.Outcome{
					{Name: "Yes", BestAsk: 0.50},
				},
				Liquidity: 1000,
				Volume:    5000,
			},
		},
	}

	req := model.RouteRequest{
		Outcome: "Yes",
		Amount:  500, // 50% of liquidity — should trigger warning
	}

	decision := r.Route(req, match)

	hasSlippageWarning := false
	for _, w := range decision.Warnings {
		if len(w) > 0 {
			hasSlippageWarning = true
		}
	}

	if !hasSlippageWarning {
		t.Error("expected slippage warning for large order relative to liquidity")
	}
}

func TestRouteEmptyMarkets(t *testing.T) {
	r := New(DefaultConfig())

	match := model.MatchResult{Markets: []model.Market{}}
	req := model.RouteRequest{Outcome: "Yes", Amount: 100}

	decision := r.Route(req, match)

	if len(decision.Warnings) == 0 {
		t.Error("expected warning for empty markets")
	}
}

func TestEvaluateSpreadScore(t *testing.T) {
	r := New(DefaultConfig())

	// Tight spread
	tight := model.Market{
		Outcomes: []model.Outcome{
			{Name: "Yes", BestBid: 0.50, BestAsk: 0.502},
		},
		Liquidity: 100000,
		Volume:    100000,
	}

	// Wide spread
	wide := model.Market{
		Outcomes: []model.Outcome{
			{Name: "Yes", BestBid: 0.40, BestAsk: 0.60},
		},
		Liquidity: 100000,
		Volume:    100000,
	}

	req := model.RouteRequest{Outcome: "Yes", Amount: 100}

	tightDetail := r.evaluate(req, tight)
	wideDetail := r.evaluate(req, wide)

	if tightDetail.spreadScore <= wideDetail.spreadScore {
		t.Errorf("tight spread (%.3f) should score higher than wide spread (%.3f)",
			tightDetail.spreadScore, wideDetail.spreadScore)
	}

	_ = time.Now() // ensure time import is used
}
