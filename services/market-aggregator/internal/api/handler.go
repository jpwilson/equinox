// Package api provides the HTTP handlers and web dashboard for Equinox.
package api

import (
	"context"
	"embed"
	"encoding/json"
	"equinox/internal/faq"
	"equinox/internal/matcher"
	"equinox/internal/model"
	"equinox/internal/router"
	"equinox/internal/venue"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

//go:embed templates/*.html
var templateFS embed.FS

// Server is the main HTTP server for Equinox.
type Server struct {
	venues  []venue.Venue
	matcher *matcher.Matcher
	router  *router.Router
	faqStore *faq.Store
	pages   map[string]*template.Template

	// Cached data
	mu            sync.RWMutex
	markets       []model.Market
	matches       []model.MatchResult
	lastSync      time.Time
	venueHealth   []model.VenueHealth
	arbitrages    []model.ArbitrageOpportunity
	priceHistory  []model.PriceSnapshot
	matchFeedback map[string]model.MatchFeedback // eventTitle -> feedback
}

var funcMap = template.FuncMap{
	"pct": func(f float64) string {
		return fmt.Sprintf("%.1f%%", f*100)
	},
	"price": func(f float64) string {
		return fmt.Sprintf("%.2f", f)
	},
	"dollars": func(f float64) string {
		if f >= 1000000 {
			return fmt.Sprintf("$%.1fM", f/1000000)
		}
		if f >= 1000 {
			return fmt.Sprintf("$%.0fK", f/1000)
		}
		return fmt.Sprintf("$%.0f", f)
	},
	"timeformat": func(t time.Time) string {
		if t.IsZero() {
			return "N/A"
		}
		return t.Format("Jan 2, 2006")
	},
	"json": func(v interface{}) template.JS {
		b, _ := json.MarshalIndent(v, "", "  ")
		return template.JS(b)
	},
	"lower": strings.ToLower,
	"hasKey": func(m map[string]model.MatchFeedback, key string) bool {
		_, ok := m[key]
		return ok
	},
	"getFeedback": func(m map[string]model.MatchFeedback, key string) string {
		if f, ok := m[key]; ok {
			return f.Vote
		}
		return ""
	},
	"nl2br": func(s string) template.HTML {
		escaped := template.HTMLEscapeString(s)
		escaped = strings.ReplaceAll(escaped, "\n\n", "</p><p>")
		escaped = strings.ReplaceAll(escaped, "\n", "<br>")
		// Convert **bold** to <strong>
		for {
			start := strings.Index(escaped, "**")
			if start == -1 {
				break
			}
			end := strings.Index(escaped[start+2:], "**")
			if end == -1 {
				break
			}
			before := escaped[:start]
			bold := escaped[start+2 : start+2+end]
			after := escaped[start+2+end+2:]
			escaped = before + "<strong>" + bold + "</strong>" + after
		}
		return template.HTML("<p>" + escaped + "</p>")
	},
}

// NewServer creates a new API server.
func NewServer(venues []venue.Venue, m *matcher.Matcher, r *router.Router, fs *faq.Store) (*Server, error) {
	// Parse each page template separately with the layout to avoid
	// {{define "content"}} collisions across pages.
	pageNames := []string{"dashboard.html", "markets.html", "matches.html", "routing.html", "faq.html", "trymatch.html", "architecture.html", "status.html"}
	pages := make(map[string]*template.Template)

	for _, page := range pageNames {
		t, err := template.New("").Funcs(funcMap).ParseFS(templateFS, "templates/layout.html", "templates/"+page)
		if err != nil {
			return nil, fmt.Errorf("parsing template %s: %w", page, err)
		}
		pages[page] = t
	}

	return &Server{
		venues:        venues,
		matcher:       m,
		router:        r,
		faqStore:      fs,
		pages:         pages,
		matchFeedback: make(map[string]model.MatchFeedback),
	}, nil
}

// RegisterRoutes sets up all HTTP routes.
func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	// Web dashboard
	mux.HandleFunc("GET /", s.handleDashboard)
	mux.HandleFunc("GET /markets", s.handleMarketsPage)
	mux.HandleFunc("GET /matches", s.handleMatchesPage)
	mux.HandleFunc("GET /routing", s.handleRoutingPage)
	mux.HandleFunc("GET /faq", s.handleFAQPage)
	mux.HandleFunc("GET /try-match", s.handleTryMatchPage)
	mux.HandleFunc("GET /architecture", s.handleArchitecturePage)
	mux.HandleFunc("GET /status", s.handleStatusPage)

	// API endpoints
	mux.HandleFunc("POST /api/sync", s.handleSync)
	mux.HandleFunc("GET /api/markets", s.handleAPIMarkets)
	mux.HandleFunc("GET /api/matches", s.handleAPIMatches)
	mux.HandleFunc("POST /api/route", s.handleAPIRoute)
	mux.HandleFunc("POST /api/try-match", s.handleAPITryMatch)
	mux.HandleFunc("GET /api/arbitrages", s.handleAPIArbitrages)
	mux.HandleFunc("GET /api/venue-health", s.handleAPIVenueHealth)
	mux.HandleFunc("GET /api/price-history", s.handleAPIPriceHistory)
	mux.HandleFunc("POST /api/match-feedback", s.handleAPIMatchFeedback)

	// FAQ CRUD API
	mux.HandleFunc("GET /api/faq", s.handleAPIFAQList)
	mux.HandleFunc("POST /api/faq", s.handleAPIFAQCreate)
	mux.HandleFunc("PUT /api/faq/{id}", s.handleAPIFAQUpdate)
	mux.HandleFunc("DELETE /api/faq/{id}", s.handleAPIFAQDelete)

	// Health check
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})
}

// syncMarkets fetches from all venues and runs the matcher.
func (s *Server) syncMarkets(ctx context.Context) error {
	var allMarkets []model.Market
	var mu sync.Mutex
	var wg sync.WaitGroup
	var errs []string
	var health []model.VenueHealth

	for _, v := range s.venues {
		wg.Add(1)
		go func(v venue.Venue) {
			defer wg.Done()
			h := model.VenueHealth{
				VenueSlug: v.Slug(),
				VenueName: v.Name(),
				Status:    "pending",
			}
			start := time.Now()
			markets, err := v.FetchMarkets(ctx, 100)
			h.LatencyMs = time.Since(start).Milliseconds()
			h.LastFetched = time.Now()

			if err != nil {
				h.Status = "error"
				h.Error = err.Error()
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %v", v.Name(), err))
				health = append(health, h)
				mu.Unlock()
				log.Printf("WARN: failed to fetch from %s: %v", v.Name(), err)
				return
			}
			h.Status = "ok"
			h.MarketsCount = len(markets)
			mu.Lock()
			allMarkets = append(allMarkets, markets...)
			health = append(health, h)
			mu.Unlock()
			log.Printf("INFO: fetched %d markets from %s in %dms", len(markets), v.Name(), h.LatencyMs)
		}(v)
	}

	wg.Wait()

	if len(allMarkets) == 0 && len(errs) > 0 {
		return fmt.Errorf("all venues failed: %s", strings.Join(errs, "; "))
	}

	matches := s.matcher.FindMatches(allMarkets)
	arbs := detectArbitrages(matches)

	// Build price snapshot
	snapshot := model.PriceSnapshot{
		Timestamp: time.Now(),
		Prices:    make(map[string]map[string]float64),
	}
	for _, mkt := range allMarkets {
		outcomes := make(map[string]float64)
		for _, o := range mkt.Outcomes {
			outcomes[o.Name] = o.Probability
		}
		snapshot.Prices[mkt.VenueSlug+":"+mkt.VenueID] = outcomes
	}

	s.mu.Lock()
	s.markets = allMarkets
	s.matches = matches
	s.lastSync = time.Now()
	s.venueHealth = health
	s.arbitrages = arbs
	// Keep last 50 snapshots (enough for a few hours of history)
	s.priceHistory = append(s.priceHistory, snapshot)
	if len(s.priceHistory) > 50 {
		s.priceHistory = s.priceHistory[len(s.priceHistory)-50:]
	}
	s.mu.Unlock()

	log.Printf("INFO: synced %d markets, found %d matches, %d potential arbitrages", len(allMarkets), len(matches), len(arbs))
	return nil
}

// detectArbitrages finds cross-venue price discrepancies in matched markets.
func detectArbitrages(matches []model.MatchResult) []model.ArbitrageOpportunity {
	var arbs []model.ArbitrageOpportunity

	for _, match := range matches {
		if len(match.Markets) < 2 {
			continue
		}
		// For each outcome, find the lowest ask and highest bid across venues
		outcomeNames := make(map[string]bool)
		for _, mkt := range match.Markets {
			for _, o := range mkt.Outcomes {
				outcomeNames[o.Name] = true
			}
		}

		for outcome := range outcomeNames {
			var bestAsk float64 = 2.0 // impossibly high
			var bestBid float64 = -1.0
			var askMarket, bidMarket model.Market

			for _, mkt := range match.Markets {
				for _, o := range mkt.Outcomes {
					if !strings.EqualFold(o.Name, outcome) {
						continue
					}
					ask := o.BestAsk
					bid := o.BestBid
					// If no explicit bid/ask, use probability as proxy
					if ask == 0 && bid == 0 {
						ask = o.Probability
						bid = o.Probability
					}
					if ask > 0 && ask < bestAsk {
						bestAsk = ask
						askMarket = mkt
					}
					if bid > bestBid {
						bestBid = bid
						bidMarket = mkt
					}
				}
			}

			// Arb exists if you can buy on one venue and sell higher on another
			if bestBid > bestAsk && askMarket.VenueSlug != bidMarket.VenueSlug {
				spread := bestBid - bestAsk
				if spread > 0.01 { // Only flag spreads > 1%
					arbs = append(arbs, model.ArbitrageOpportunity{
						EventTitle: match.EventTitle,
						Outcome:    outcome,
						BuyVenue:   askMarket.VenueSlug,
						BuyPrice:   bestAsk,
						SellVenue:  bidMarket.VenueSlug,
						SellPrice:  bestBid,
						Spread:     spread,
						BuyMarket:  askMarket,
						SellMarket: bidMarket,
					})
				}
			}
		}
	}

	return arbs
}

// StartBackgroundSync runs an initial sync and then syncs every interval.
func (s *Server) StartBackgroundSync(ctx context.Context, interval time.Duration) {
	// Initial sync
	go func() {
		log.Println("INFO: running initial market sync...")
		if err := s.syncMarkets(ctx); err != nil {
			log.Printf("WARN: initial sync failed: %v", err)
		}
	}()

	// Periodic sync
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				log.Println("INFO: running periodic market sync...")
				if err := s.syncMarkets(ctx); err != nil {
					log.Printf("WARN: periodic sync failed: %v", err)
				}
			case <-ctx.Done():
				return
			}
		}
	}()
}

// --- Web handlers ---

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	s.mu.RLock()
	data := map[string]interface{}{
		"Title":        "Dashboard",
		"TotalMarkets": len(s.markets),
		"TotalMatches": len(s.matches),
		"LastSync":     s.lastSync,
		"VenueCount":   len(s.venues),
		"Venues":       s.venues,
		"Markets":      s.markets,
		"Matches":      s.matches,
		"Arbitrages":   s.arbitrages,
		"VenueHealth":  s.venueHealth,
	}
	s.mu.RUnlock()

	s.render(w, "dashboard.html", data)
}

func (s *Server) handleMarketsPage(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	venueFilter := r.URL.Query().Get("venue")
	markets := s.markets
	if venueFilter != "" {
		var filtered []model.Market
		for _, m := range markets {
			if m.VenueSlug == venueFilter {
				filtered = append(filtered, m)
			}
		}
		markets = filtered
	}
	s.mu.RUnlock()

	s.render(w, "markets.html", map[string]interface{}{
		"Title":   "Markets",
		"Markets": markets,
		"Filter":  venueFilter,
		"Venues":  s.venues,
	})
}

func (s *Server) handleMatchesPage(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	data := map[string]interface{}{
		"Title":      "Matched Markets",
		"Matches":    s.matches,
		"Arbitrages": s.arbitrages,
		"Feedback":   s.matchFeedback,
	}
	s.mu.RUnlock()

	s.render(w, "matches.html", data)
}

func (s *Server) handleRoutingPage(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	data := map[string]interface{}{
		"Title":   "Routing Simulator",
		"Matches": s.matches,
	}
	s.mu.RUnlock()

	s.render(w, "routing.html", data)
}

func (s *Server) handleFAQPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, "faq.html", map[string]interface{}{
		"Title":   "FAQ",
		"Entries": s.faqStore.List(),
	})
}

// --- API handlers ---

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	if err := s.syncMarkets(r.Context()); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"markets_count": len(s.markets),
		"matches_count": len(s.matches),
		"synced_at":     s.lastSync,
	})
}

func (s *Server) handleAPIMarkets(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.markets)
}

func (s *Server) handleAPIMatches(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.matches)
}

func (s *Server) handleAPIRoute(w http.ResponseWriter, r *http.Request) {
	var req model.RouteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	var bestMatch model.MatchResult
	bestScore := 0.0
	for _, match := range s.matches {
		for _, mkt := range match.Markets {
			score := matcher.TextSimilarityExported(req.Question, mkt.Question)
			if score > bestScore {
				bestScore = score
				bestMatch = match
			}
		}
	}

	if bestScore < 0.2 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]string{
			"error": "no matching markets found for this question",
		})
		return
	}

	decision := s.router.Route(req, bestMatch)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(decision)
}

// --- FAQ API handlers ---

func (s *Server) handleAPIFAQList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.faqStore.List())
}

func (s *Server) handleAPIFAQCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Question string `json:"question"`
		Answer   string `json:"answer"`
		Category string `json:"category"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if body.Question == "" || body.Answer == "" {
		http.Error(w, "question and answer are required", http.StatusBadRequest)
		return
	}

	entry, err := s.faqStore.Create(body.Question, body.Answer, body.Category)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(entry)
}

func (s *Server) handleAPIFAQUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	var body struct {
		Question string `json:"question"`
		Answer   string `json:"answer"`
		Category string `json:"category"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	entry, err := s.faqStore.Update(id, body.Question, body.Answer, body.Category)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(entry)
}

func (s *Server) handleAPIFAQDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	if err := s.faqStore.Delete(id); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleArchitecturePage(w http.ResponseWriter, r *http.Request) {
	s.render(w, "architecture.html", map[string]interface{}{
		"Title": "Architecture",
	})
}

func (s *Server) handleTryMatchPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, "trymatch.html", map[string]interface{}{
		"Title": "Try Match",
	})
}

func (s *Server) handleAPITryMatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		QuestionA string `json:"question_a"`
		QuestionB string `json:"question_b"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if req.QuestionA == "" || req.QuestionB == "" {
		http.Error(w, "both question_a and question_b are required", http.StatusBadRequest)
		return
	}

	detail := matcher.CompareTwoQuestions(req.QuestionA, req.QuestionB)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(detail)
}

func (s *Server) handleStatusPage(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	data := map[string]interface{}{
		"Title":       "Venue Status",
		"VenueHealth": s.venueHealth,
		"LastSync":    s.lastSync,
		"TotalMarkets": len(s.markets),
	}
	s.mu.RUnlock()

	s.render(w, "status.html", data)
}

func (s *Server) handleAPIArbitrages(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.arbitrages)
}

func (s *Server) handleAPIVenueHealth(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.venueHealth)
}

func (s *Server) handleAPIPriceHistory(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.priceHistory)
}

func (s *Server) handleAPIMatchFeedback(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EventTitle string `json:"event_title"`
		Vote       string `json:"vote"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if req.EventTitle == "" || (req.Vote != "up" && req.Vote != "down") {
		http.Error(w, "event_title and vote (up/down) required", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.matchFeedback[req.EventTitle] = model.MatchFeedback{
		EventTitle: req.EventTitle,
		Vote:       req.Vote,
		Timestamp:  time.Now(),
	}
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *Server) render(w http.ResponseWriter, name string, data interface{}) {
	t, ok := s.pages[name]
	if !ok {
		log.Printf("ERROR: template %s not found", name)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := t.ExecuteTemplate(w, "layout", data); err != nil {
		log.Printf("ERROR: rendering template %s: %v", name, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}
