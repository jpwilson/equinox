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
	mu       sync.RWMutex
	markets  []model.Market
	matches  []model.MatchResult
	lastSync time.Time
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
	pageNames := []string{"dashboard.html", "markets.html", "matches.html", "routing.html", "faq.html", "trymatch.html", "architecture.html"}
	pages := make(map[string]*template.Template)

	for _, page := range pageNames {
		t, err := template.New("").Funcs(funcMap).ParseFS(templateFS, "templates/layout.html", "templates/"+page)
		if err != nil {
			return nil, fmt.Errorf("parsing template %s: %w", page, err)
		}
		pages[page] = t
	}

	return &Server{
		venues:  venues,
		matcher: m,
		router:  r,
		faqStore: fs,
		pages:   pages,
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

	// API endpoints
	mux.HandleFunc("POST /api/sync", s.handleSync)
	mux.HandleFunc("GET /api/markets", s.handleAPIMarkets)
	mux.HandleFunc("GET /api/matches", s.handleAPIMatches)
	mux.HandleFunc("POST /api/route", s.handleAPIRoute)
	mux.HandleFunc("POST /api/try-match", s.handleAPITryMatch)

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

	for _, v := range s.venues {
		wg.Add(1)
		go func(v venue.Venue) {
			defer wg.Done()
			markets, err := v.FetchMarkets(ctx, 100)
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %v", v.Name(), err))
				mu.Unlock()
				log.Printf("WARN: failed to fetch from %s: %v", v.Name(), err)
				return
			}
			mu.Lock()
			allMarkets = append(allMarkets, markets...)
			mu.Unlock()
			log.Printf("INFO: fetched %d markets from %s", len(markets), v.Name())
		}(v)
	}

	wg.Wait()

	if len(allMarkets) == 0 && len(errs) > 0 {
		return fmt.Errorf("all venues failed: %s", strings.Join(errs, "; "))
	}

	matches := s.matcher.FindMatches(allMarkets)

	s.mu.Lock()
	s.markets = allMarkets
	s.matches = matches
	s.lastSync = time.Now()
	s.mu.Unlock()

	log.Printf("INFO: synced %d markets, found %d matches", len(allMarkets), len(matches))
	return nil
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
		"Title":   "Matched Markets",
		"Matches": s.matches,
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
