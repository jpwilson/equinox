package matcher

import (
	"equinox/internal/model"
	"testing"
	"time"
)

func TestTextSimilarity(t *testing.T) {
	tests := []struct {
		name   string
		a, b   string
		minSim float64
		maxSim float64
	}{
		{
			name:   "identical questions",
			a:      "Will Trump win the 2024 election?",
			b:      "Will Trump win the 2024 election?",
			minSim: 0.9,
			maxSim: 1.0,
		},
		{
			name:   "similar questions different wording",
			a:      "Will Trump win the 2024 presidential election?",
			b:      "Trump to win 2024 US presidential election",
			minSim: 0.4,
			maxSim: 1.0,
		},
		{
			name:   "completely different questions",
			a:      "Will Bitcoin reach $100k?",
			b:      "Will the Lakers win the NBA championship?",
			minSim: 0.0,
			maxSim: 0.15,
		},
		{
			name:   "same topic different framing (synonym expansion)",
			a:      "Bitcoin price above $100,000 by end of 2024?",
			b:      "Will BTC exceed 100000 USD before 2025?",
			minSim: 0.15, // Synonym expansion maps BTC <-> Bitcoin, improving overlap
			maxSim: 0.6,
		},
		{
			name:   "same topic same terminology",
			a:      "Bitcoin price above $100,000 by end of 2024?",
			b:      "Will Bitcoin exceed $100,000 before 2025?",
			minSim: 0.3,
			maxSim: 1.0,
		},
		{
			name:   "empty strings",
			a:      "",
			b:      "Some question",
			minSim: 0.0,
			maxSim: 0.0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			score := textSimilarity(tt.a, tt.b)
			if score < tt.minSim || score > tt.maxSim {
				t.Errorf("textSimilarity(%q, %q) = %.3f, want [%.2f, %.2f]",
					tt.a, tt.b, score, tt.minSim, tt.maxSim)
			}
		})
	}
}

func TestTokenize(t *testing.T) {
	tokens := tokenize("Will Trump win the 2024 election?")
	// Should remove stop words: will, the
	// Should keep: trump, win, 2024, election
	found := map[string]bool{}
	for _, tok := range tokens {
		found[tok] = true
	}

	if !found["trump"] {
		t.Error("expected 'trump' in tokens")
	}
	if !found["2024"] {
		t.Error("expected '2024' in tokens")
	}
	if !found["election"] {
		t.Error("expected 'election' in tokens")
	}
	if found["the"] {
		t.Error("'the' should be filtered as stop word")
	}
	if found["will"] {
		t.Error("'will' should be filtered as stop word")
	}
}

func TestSynonymExpansion(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []string // tokens that should appear after expansion
	}{
		{
			name:     "BTC expands to bitcoin",
			input:    "BTC price rising",
			expected: []string{"btc", "bitcoin", "price", "rising"},
		},
		{
			name:     "bitcoin expands to btc",
			input:    "Bitcoin price rising",
			expected: []string{"bitcoin", "btc", "price", "rising"},
		},
		{
			name:     "ETH expands to ethereum",
			input:    "ETH staking rewards",
			expected: []string{"eth", "ethereum", "staking", "rewards"},
		},
		{
			name:     "GDP expands to gross domestic product",
			input:    "GDP growth forecast",
			expected: []string{"gdp", "gross", "domestic", "product", "growth", "forecast"},
		},
		{
			name:     "Fed expands to federal reserve",
			input:    "Fed raises rates",
			expected: []string{"fed", "federal", "reserve", "raises", "rates"},
		},
		{
			name:     "no synonyms present",
			input:    "weather forecast tomorrow",
			expected: []string{"weather", "forecast", "tomorrow"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokens := tokenize(tt.input)
			tokenSet := make(map[string]bool)
			for _, tok := range tokens {
				tokenSet[tok] = true
			}
			for _, exp := range tt.expected {
				if !tokenSet[exp] {
					t.Errorf("expected token %q in result, got tokens: %v", exp, tokens)
				}
			}
		})
	}
}

func TestCategoryMatch(t *testing.T) {
	if categoryMatch("politics", "politics") != 1.0 {
		t.Error("same category should score 1.0")
	}
	if categoryMatch("politics", "sports") != 0.0 {
		t.Error("different categories should score 0.0")
	}
	if categoryMatch("unknown", "politics") != 0.5 {
		t.Error("unknown category should score 0.5")
	}
}

func TestTimeProximity(t *testing.T) {
	now := time.Now()

	// Same time
	if score := timeProximity(now, now); score != 1.0 {
		t.Errorf("same time should score 1.0, got %.2f", score)
	}

	// 1 hour apart
	if score := timeProximity(now, now.Add(time.Hour)); score != 1.0 {
		t.Errorf("1 hour apart should score 1.0, got %.2f", score)
	}

	// 15 days apart (half of 30-day window)
	if score := timeProximity(now, now.Add(15*24*time.Hour)); score < 0.4 || score > 0.6 {
		t.Errorf("15 days apart should score ~0.5, got %.2f", score)
	}

	// 60 days apart
	if score := timeProximity(now, now.Add(60*24*time.Hour)); score != 0.0 {
		t.Errorf("60 days apart should score 0.0, got %.2f", score)
	}

	// Zero time
	if score := timeProximity(time.Time{}, now); score != 0.5 {
		t.Errorf("zero time should score 0.5, got %.2f", score)
	}
}

func TestFindMatches(t *testing.T) {
	m := New(DefaultConfig())
	closeTime := time.Now().Add(30 * 24 * time.Hour)

	markets := []model.Market{
		{
			ID:        "poly-1",
			VenueSlug: "polymarket",
			Question:  "Will Trump win the 2024 presidential election?",
			Category:  "politics",
			CloseTime: closeTime,
			Volume:    1000000,
			Liquidity: 500000,
			Outcomes: []model.Outcome{
				{Name: "Yes", Probability: 0.55, BestBid: 0.54, BestAsk: 0.56},
				{Name: "No", Probability: 0.45, BestBid: 0.44, BestAsk: 0.46},
			},
		},
		{
			ID:        "kalshi-1",
			VenueSlug: "kalshi",
			Question:  "Trump to win 2024 presidential election",
			Category:  "politics",
			CloseTime: closeTime,
			Volume:    800000,
			Liquidity: 400000,
			Outcomes: []model.Outcome{
				{Name: "Yes", Probability: 0.53, BestBid: 0.52, BestAsk: 0.54},
				{Name: "No", Probability: 0.47, BestBid: 0.46, BestAsk: 0.48},
			},
		},
		{
			ID:        "manifold-1",
			VenueSlug: "manifold",
			Question:  "Will Bitcoin reach $100,000?",
			Category:  "crypto",
			CloseTime: closeTime.Add(60 * 24 * time.Hour),
			Volume:    50000,
			Liquidity: 20000,
			Outcomes: []model.Outcome{
				{Name: "Yes", Probability: 0.70, BestBid: 0.69, BestAsk: 0.71},
				{Name: "No", Probability: 0.30, BestBid: 0.29, BestAsk: 0.31},
			},
		},
	}

	matches := m.FindMatches(markets)

	// The Trump markets should match; Bitcoin should not match either
	trumpMatched := false
	bitcoinMatched := false

	for _, match := range matches {
		for _, mkt := range match.Markets {
			if mkt.ID == "poly-1" || mkt.ID == "kalshi-1" {
				trumpMatched = true
			}
			if mkt.ID == "manifold-1" {
				bitcoinMatched = true
			}
		}
	}

	if !trumpMatched {
		t.Error("expected Trump markets to be matched across venues")
	}

	// Bitcoin market shouldn't match the Trump markets
	for _, match := range matches {
		hasTrump := false
		hasBitcoin := false
		for _, mkt := range match.Markets {
			if mkt.ID == "poly-1" || mkt.ID == "kalshi-1" {
				hasTrump = true
			}
			if mkt.ID == "manifold-1" {
				hasBitcoin = true
			}
		}
		if hasTrump && hasBitcoin {
			t.Error("Trump and Bitcoin markets should not be in the same match group")
		}
	}

	_ = bitcoinMatched // Bitcoin could match with other bitcoin markets if present
}
