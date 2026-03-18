package matcher

// TextSimilarityExported exposes textSimilarity for use by the API layer
// (e.g., to find the best match group for a routing request).
func TextSimilarityExported(a, b string) float64 {
	return textSimilarity(a, b)
}
