// Package matcher implements cross-venue market equivalence detection.
//
// # What Does "Equivalent" Mean?
//
// This is the central question of the matching problem. We define equivalence
// as: two markets are equivalent if they will resolve based on the same
// real-world outcome, regardless of differences in phrasing, venue, or
// participant pool.
//
// This is deliberately distinct from "same market". Two venues may have
// entirely different participants, liquidity, and pricing for what is
// functionally the same bet. We call this "event equivalence" rather than
// "market equivalence" to acknowledge that the markets themselves are
// different trading environments that happen to reference the same event.
//
// # Methodology
//
// We use a hybrid approach combining:
//   1. Text similarity (normalized question comparison using token overlap)
//   2. Category matching (markets in different categories rarely match)
//   3. Temporal proximity (close times should be similar for equivalent events)
//   4. Keyword extraction (proper nouns, numbers, dates are strong signals)
//
// This is rule-based rather than ML-based, which is a deliberate tradeoff:
// - Pro: Transparent, debuggable, no training data needed
// - Con: Less robust to creative rephrasing, requires maintenance
// - Future: Could add embedding-based similarity as an additional signal
package matcher

import (
	"equinox/internal/model"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
)

// Config controls the matching behavior.
type Config struct {
	// MinConfidence is the threshold below which matches are discarded.
	MinConfidence float64

	// TextWeight controls how much text similarity affects the score.
	TextWeight float64

	// CategoryWeight controls how much category matching affects the score.
	CategoryWeight float64

	// TimeWeight controls how much close-time proximity affects the score.
	TimeWeight float64
}

// DefaultConfig returns sensible defaults for matching.
func DefaultConfig() Config {
	return Config{
		MinConfidence:  0.45,
		TextWeight:     0.6,
		CategoryWeight: 0.15,
		TimeWeight:     0.25,
	}
}

// Matcher detects equivalent markets across venues.
type Matcher struct {
	config Config
}

// New creates a Matcher with the given config.
func New(cfg Config) *Matcher {
	return &Matcher{config: cfg}
}

// FindMatches takes markets from all venues and returns groups of markets
// that appear to reference the same real-world event.
func (m *Matcher) FindMatches(markets []model.Market) []model.MatchResult {
	// Group by venue first; we only match across venues, not within.
	// Filter out low-quality or novelty markets that aren't useful for comparison.
	byVenue := make(map[string][]model.Market)
	for _, mkt := range markets {
		if mkt.Volume < 100 && mkt.Liquidity < 100 {
			continue // Skip markets with negligible activity
		}
		if isNoveltyMarket(mkt.Question) {
			continue // Skip meme/novelty markets
		}
		byVenue[mkt.VenueSlug] = append(byVenue[mkt.VenueSlug], mkt)
	}

	venues := make([]string, 0, len(byVenue))
	for v := range byVenue {
		venues = append(venues, v)
	}

	// Track which markets have been matched to avoid duplicates
	matched := make(map[string]bool)
	var results []model.MatchResult

	// Compare every pair of markets across different venues
	for i := 0; i < len(venues); i++ {
		for j := i + 1; j < len(venues); j++ {
			for _, a := range byVenue[venues[i]] {
				if matched[a.ID] {
					continue
				}
				for _, b := range byVenue[venues[j]] {
					if matched[b.ID] {
						continue
					}

					confidence, method, explanation := m.compare(a, b)
					if confidence >= m.config.MinConfidence {
						// Check if this event already has a match result we can extend
						extended := false
						for k := range results {
							for _, em := range results[k].Markets {
								if em.ID == a.ID || em.ID == b.ID {
									// Add the other market to this existing group
									if em.ID == a.ID {
										results[k].Markets = append(results[k].Markets, b)
										matched[b.ID] = true
									} else {
										results[k].Markets = append(results[k].Markets, a)
										matched[a.ID] = true
									}
									if confidence > results[k].Confidence {
										results[k].Confidence = confidence
									}
									extended = true
									break
								}
							}
							if extended {
								break
							}
						}

						if !extended {
							results = append(results, model.MatchResult{
								EventTitle:  inferEventTitle(a, b),
								Markets:     []model.Market{a, b},
								Confidence:  confidence,
								Method:      method,
								Explanation: explanation,
								MatchedAt:   time.Now(),
							})
							matched[a.ID] = true
							matched[b.ID] = true
						}
					}
				}
			}
		}
	}

	return results
}

// compare evaluates how likely two markets refer to the same event.
// Returns confidence (0-1), method name, and human-readable explanation.
func (m *Matcher) compare(a, b model.Market) (float64, string, string) {
	textScore := textSimilarity(a.Question, b.Question)
	categoryScore := categoryMatch(a.Category, b.Category)
	timeScore := timeProximity(a.CloseTime, b.CloseTime)

	confidence := textScore*m.config.TextWeight +
		categoryScore*m.config.CategoryWeight +
		timeScore*m.config.TimeWeight

	// Build explanation
	var parts []string
	if textScore > 0.3 {
		parts = append(parts, formatScore("text similarity", textScore))
	}
	if categoryScore > 0 {
		parts = append(parts, formatScore("category match", categoryScore))
	}
	if timeScore > 0.5 {
		parts = append(parts, formatScore("close time proximity", timeScore))
	}

	method := "hybrid (text+category+time)"
	explanation := "Matched based on: " + strings.Join(parts, ", ")

	return confidence, method, explanation
}

// textSimilarity computes normalized token overlap between two questions.
// This is a simple but effective baseline. It handles rewordings like
// "Will Trump win?" vs "Trump to win the election?" reasonably well.
func textSimilarity(a, b string) float64 {
	tokensA := tokenize(a)
	tokensB := tokenize(b)

	if len(tokensA) == 0 || len(tokensB) == 0 {
		return 0
	}

	// Count overlapping tokens (Jaccard-like but weighted toward important tokens)
	setA := make(map[string]bool)
	for _, t := range tokensA {
		setA[t] = true
	}

	overlap := 0
	for _, t := range tokensB {
		if setA[t] {
			overlap++
		}
	}

	// Jaccard similarity
	union := len(setA)
	for _, t := range tokensB {
		if !setA[t] {
			union++
		}
	}

	if union == 0 {
		return 0
	}

	return float64(overlap) / float64(union)
}

// tokenize normalizes and splits text into meaningful tokens.
// Removes common stop words to focus on content-bearing terms.
func tokenize(s string) []string {
	s = strings.ToLower(s)

	// Remove punctuation
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsSpace(r) {
			return r
		}
		return ' '
	}, s)

	words := strings.Fields(s)

	// Filter stop words
	stopWords := map[string]bool{
		"the": true, "a": true, "an": true, "is": true, "are": true,
		"will": true, "be": true, "to": true, "of": true, "in": true,
		"for": true, "on": true, "at": true, "by": true, "or": true,
		"and": true, "it": true, "this": true, "that": true, "with": true,
		"do": true, "does": true, "did": true, "has": true, "have": true,
		"had": true, "was": true, "were": true, "been": true, "being": true,
		"what": true, "which": true, "who": true, "whom": true, "how": true,
		"if": true, "then": true, "than": true, "but": true, "not": true,
		"no": true, "yes": true, "before": true, "after": true,
	}

	var tokens []string
	for _, w := range words {
		if len(w) > 1 && !stopWords[w] {
			tokens = append(tokens, w)
		}
	}

	// Synonym expansion: bidirectional mapping so both forms match each other.
	// Each entry maps a token to the tokens of its expanded form.
	synonymPairs := [][2]string{
		{"btc", "bitcoin"},
		{"trump", "donald"},
		{"eth", "ethereum"},
		{"ai", "artificial intelligence"},
		{"gdp", "gross domestic product"},
		{"fed", "federal reserve"},
		{"fifa", "world cup"},
		{"gop", "republican"},
		{"dem", "democrat"},
		{"uk", "united kingdom"},
		{"us", "united states"},
	}

	// Build bidirectional synonym map: short -> expanded tokens, and each
	// expanded token -> short form tokens.
	synonymMap := make(map[string][]string)
	for _, pair := range synonymPairs {
		short := pair[0]
		expandedTokens := strings.Fields(pair[1])
		// short -> expanded tokens
		synonymMap[short] = append(synonymMap[short], expandedTokens...)
		// each expanded token -> short
		for _, et := range expandedTokens {
			synonymMap[et] = append(synonymMap[et], short)
		}
	}

	// Expand synonyms for existing tokens
	var expanded []string
	seen := make(map[string]bool)
	for _, t := range tokens {
		seen[t] = true
	}
	for _, t := range tokens {
		if syns, ok := synonymMap[t]; ok {
			for _, s := range syns {
				if !seen[s] {
					expanded = append(expanded, s)
					seen[s] = true
				}
			}
		}
	}
	tokens = append(tokens, expanded...)

	return tokens
}

// categoryMatch returns 1.0 if categories match, 0.0 if they don't.
// Categories of "unknown" or "other" are treated as partial matches.
func categoryMatch(a, b string) float64 {
	if a == b {
		return 1.0
	}
	if a == "unknown" || a == "other" || b == "unknown" || b == "other" {
		return 0.5
	}
	return 0.0
}

// timeProximity scores how close two close times are.
// Markets closing within a day of each other score 1.0.
// Score decays over 30 days to 0.
func timeProximity(a, b time.Time) float64 {
	if a.IsZero() || b.IsZero() {
		return 0.5 // Can't tell; give partial credit
	}

	diff := math.Abs(a.Sub(b).Hours())

	if diff <= 24 {
		return 1.0
	}
	if diff > 720 { // 30 days
		return 0.0
	}

	// Linear decay from 1.0 to 0.0 over 30 days
	return 1.0 - (diff / 720.0)
}

// inferEventTitle picks the most concise market question as the event title.
func inferEventTitle(a, b model.Market) string {
	if len(a.Question) <= len(b.Question) {
		return a.Question
	}
	return b.Question
}

// isNoveltyMarket returns true for meme/joke markets that would
// clutter results without adding analytical value.
func isNoveltyMarket(question string) bool {
	q := strings.ToLower(question)
	noveltyPhrases := []string{
		"gta vi", "gta 6",
		"jesus christ return",
		"second coming",
	}
	for _, phrase := range noveltyPhrases {
		if strings.Contains(q, phrase) {
			return true
		}
	}
	return false
}

func formatScore(label string, score float64) string {
	return fmt.Sprintf("%s (%d%%)", label, int(score*100))
}
