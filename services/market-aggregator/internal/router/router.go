// Package router implements the venue routing simulation engine.
//
// # What Is Routing?
//
// Given that the same real-world event may be tradeable on multiple venues,
// "routing" means selecting which venue to execute a hypothetical trade on.
// This is analogous to smart order routing in traditional finance, where
// a broker decides which exchange to send an order to.
//
// # Routing Factors
//
// The router evaluates venues on multiple dimensions:
//   - Price: Which venue offers the best price for the desired outcome?
//   - Spread: Tighter spreads mean lower implicit transaction costs
//   - Liquidity: Can the venue absorb the order without excessive slippage?
//   - Volume: Higher volume suggests more reliable price discovery
//
// # Why Not Just Pick the Best Price?
//
// A naive router would always pick the venue with the best price. But:
//   - A great price with no liquidity is meaningless
//   - A tight spread in a low-volume market may be stale
//   - Venue risk differs (regulated vs unregulated, custody model)
//
// We produce a weighted score and explain the tradeoffs in the decision.
package router

import (
	"equinox/internal/model"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Config controls routing behavior and factor weights.
type Config struct {
	PriceWeight     float64 // How much to weight price advantage
	SpreadWeight    float64 // How much to weight tight spreads
	LiquidityWeight float64 // How much to weight available liquidity
	VolumeWeight    float64 // How much to weight trading volume
}

// DefaultConfig returns sensible routing defaults.
func DefaultConfig() Config {
	return Config{
		PriceWeight:     0.40,
		SpreadWeight:    0.20,
		LiquidityWeight: 0.25,
		VolumeWeight:    0.15,
	}
}

// Router evaluates venues and recommends where to route a hypothetical order.
type Router struct {
	config Config
}

// New creates a Router with the given config.
func New(cfg Config) *Router {
	return &Router{config: cfg}
}

type scored struct {
	market model.Market
	score  float64
	detail venueDetail
}

// Route evaluates matched markets and recommends the best venue for a trade.
func (r *Router) Route(req model.RouteRequest, match model.MatchResult) model.RouteDecision {
	if len(match.Markets) == 0 {
		return model.RouteDecision{
			Request:  req,
			Warnings: []string{"No markets available for routing"},
		}
	}

	var candidates []scored

	for _, mkt := range match.Markets {
		detail := r.evaluate(req, mkt)
		s := detail.priceScore*r.config.PriceWeight +
			detail.spreadScore*r.config.SpreadWeight +
			detail.liquidityScore*r.config.LiquidityWeight +
			detail.volumeScore*r.config.VolumeWeight

		candidates = append(candidates, scored{
			market: mkt,
			score:  s,
			detail: detail,
		})
	}

	// Sort by score descending
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].score > candidates[j].score
	})

	best := candidates[0]

	// Build decision
	decision := model.RouteDecision{
		Request:       req,
		SelectedVenue: best.market.VenueSlug,
		Market:        best.market,
		Reasons:       r.explainSelection(best.market, best.detail, candidates),
	}

	// Build alternatives
	for _, c := range candidates[1:] {
		decision.Alternatives = append(decision.Alternatives, model.Alternative{
			VenueSlug: c.market.VenueSlug,
			Market:    c.market,
			Reason:    r.explainRejection(c.market, c.detail, best.detail),
		})
	}

	// Add warnings
	decision.Warnings = r.checkWarnings(best.market, req)

	return decision
}

type venueDetail struct {
	price          float64 // Best available price for desired outcome
	spread         float64 // Bid-ask spread
	liquidity      float64 // Available liquidity
	volume         float64 // Trading volume
	priceScore     float64 // Normalized 0-1
	spreadScore    float64
	liquidityScore float64
	volumeScore    float64
}

// evaluate computes per-factor scores for a single venue.
func (r *Router) evaluate(req model.RouteRequest, mkt model.Market) venueDetail {
	d := venueDetail{
		liquidity: mkt.Liquidity,
		volume:    mkt.Volume,
	}

	// Find the requested outcome
	for _, o := range mkt.Outcomes {
		if strings.EqualFold(o.Name, req.Outcome) {
			d.price = o.BestAsk // For buying, the ask price matters
			d.spread = o.Spread()
			break
		}
	}

	// Price score: lower ask = better (inverted: 1 - price)
	// A price of 0.60 is better than 0.65 (cheaper to buy)
	d.priceScore = 1.0 - d.price

	// Spread score: tighter = better
	if d.spread <= 0.005 {
		d.spreadScore = 1.0
	} else if d.spread >= 0.10 {
		d.spreadScore = 0.0
	} else {
		d.spreadScore = 1.0 - (d.spread / 0.10)
	}

	// Liquidity score: more = better (log scale)
	if d.liquidity > 0 {
		d.liquidityScore = math.Min(1.0, math.Log10(d.liquidity+1)/6) // 6 = log10(1M)
	}

	// Volume score: more = better (log scale)
	if d.volume > 0 {
		d.volumeScore = math.Min(1.0, math.Log10(d.volume+1)/8) // 8 = log10(100M)
	}

	return d
}

// explainSelection generates human-readable reasons for choosing a venue.
func (r *Router) explainSelection(mkt model.Market, detail venueDetail, all []scored) []string {
	var reasons []string

	reasons = append(reasons, fmt.Sprintf(
		"Best overall score across price (%.2f), spread (%.4f), liquidity ($%.0f), and volume ($%.0f)",
		detail.price, detail.spread, detail.liquidity, detail.volume,
	))

	// Check if this venue had the best price
	bestPrice := true
	for _, c := range all {
		if c.market.ID != mkt.ID && c.detail.price < detail.price && c.detail.price > 0 {
			bestPrice = false
			break
		}
	}
	if bestPrice && detail.price > 0 {
		reasons = append(reasons, fmt.Sprintf("Offers the best ask price at %.2f", detail.price))
	}

	if detail.spreadScore > 0.8 {
		reasons = append(reasons, "Tight bid-ask spread indicates good execution quality")
	}

	if detail.liquidityScore > 0.6 {
		reasons = append(reasons, "Sufficient liquidity to absorb the hypothetical order")
	}

	return reasons
}

// explainRejection explains why a venue was not selected.
func (r *Router) explainRejection(mkt model.Market, detail, bestDetail venueDetail) string {
	var reasons []string

	if detail.price > bestDetail.price && detail.price > 0 {
		reasons = append(reasons, fmt.Sprintf("higher ask price (%.2f vs %.2f)", detail.price, bestDetail.price))
	}
	if detail.spread > bestDetail.spread*1.5 {
		reasons = append(reasons, "wider spread")
	}
	if detail.liquidityScore < bestDetail.liquidityScore*0.5 {
		reasons = append(reasons, "lower liquidity")
	}

	if len(reasons) == 0 {
		return "Close alternative but marginally lower overall score"
	}

	return "Not selected due to: " + strings.Join(reasons, ", ")
}

// checkWarnings identifies potential issues with the routing decision.
func (r *Router) checkWarnings(mkt model.Market, req model.RouteRequest) []string {
	var warnings []string

	if mkt.Liquidity > 0 && req.Amount > mkt.Liquidity*0.1 {
		warnings = append(warnings, fmt.Sprintf(
			"Order size ($%.0f) exceeds 10%% of venue liquidity ($%.0f) — expect significant slippage",
			req.Amount, mkt.Liquidity,
		))
	}

	if mkt.Volume < 1000 {
		warnings = append(warnings, "Low trading volume — price may be stale or unreliable")
	}

	return warnings
}
