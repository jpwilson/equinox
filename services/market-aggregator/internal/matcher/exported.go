package matcher

// TextSimilarityExported exposes textSimilarity for use by the API layer
// (e.g., to find the best match group for a routing request).
func TextSimilarityExported(a, b string) float64 {
	return textSimilarity(a, b)
}

// SimilarityDetail holds the breakdown of a similarity comparison.
type SimilarityDetail struct {
	TextScore     float64  `json:"text_score"`
	CategoryScore float64  `json:"category_score"`
	TimeScore     float64  `json:"time_score"`
	Overall       float64  `json:"overall"`
	TokensA       []string `json:"tokens_a"`
	TokensB       []string `json:"tokens_b"`
	SharedTokens  []string `json:"shared_tokens"`
}

// CompareTwoQuestions computes the full similarity breakdown between two
// question strings. Category and time scores are not applicable when
// comparing raw strings, so they default to neutral values.
func CompareTwoQuestions(a, b string) SimilarityDetail {
	cfg := DefaultConfig()

	tokA := tokenize(a)
	tokB := tokenize(b)
	textScore := textSimilarity(a, b)

	// Build shared tokens list
	setA := make(map[string]bool)
	for _, t := range tokA {
		setA[t] = true
	}
	var shared []string
	seen := make(map[string]bool)
	for _, t := range tokB {
		if setA[t] && !seen[t] {
			shared = append(shared, t)
			seen[t] = true
		}
	}

	// Category and time are not available for raw question pairs;
	// use neutral defaults (category unknown = 0.5, time unknown = 0.5).
	catScore := 0.5
	timeScore := 0.5

	overall := textScore*cfg.TextWeight +
		catScore*cfg.CategoryWeight +
		timeScore*cfg.TimeWeight

	return SimilarityDetail{
		TextScore:     textScore,
		CategoryScore: catScore,
		TimeScore:     timeScore,
		Overall:       overall,
		TokensA:       tokA,
		TokensB:       tokB,
		SharedTokens:  shared,
	}
}
