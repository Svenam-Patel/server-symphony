package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"runtime"
	"strconv"
	"sync/atomic"
	"time"
)

// Event is one HTTP request observed in the app we are listening to.
type Event struct {
	Endpoint  string    `json:"endpoint"`   // e.g. "GET /orders"
	Status    int       `json:"status"`     // HTTP status code, e.g. 200 or 500
	LatencyMs float64   `json:"latency_ms"` // how long the request took
	Time      time.Time `json:"time"`       // when it happened (optional; defaults to now)
}

// server holds everything the HTTP handlers need.
type server struct {
	cfg        config
	agg        *Aggregator
	hub        *Hub
	composer   *Composer
	chaosLimit *limiter
	client     *http.Client
	received   atomic.Int64 // events accepted since start
	rejected   atomic.Int64 // events refused because the buffer was full
}

// handleIngest accepts a JSON array of events: POST /ingest
func (s *server) handleIngest(w http.ResponseWriter, r *http.Request) {
	if !s.ingestAuthorized(r) {
		http.Error(w, "missing or wrong ingest token", http.StatusUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // refuse bodies bigger than 1 MB

	var events []Event
	if err := json.NewDecoder(r.Body).Decode(&events); err != nil {
		http.Error(w, "body must be a JSON array of events: "+err.Error(), http.StatusBadRequest)
		return
	}
	for i := range events {
		e := &events[i]
		if e.Endpoint == "" || len(e.Endpoint) > 100 || e.Status < 100 || e.Status > 599 || e.LatencyMs < 0 {
			http.Error(w, fmt.Sprintf("event %d is invalid: need endpoint (max 100 chars), status 100-599, latency_ms >= 0", i), http.StatusBadRequest)
			return
		}
		if e.Time.IsZero() {
			e.Time = time.Now()
		}
	}

	if !s.agg.Submit(events) {
		s.rejected.Add(int64(len(events)))
		http.Error(w, "busy: event buffer is full, retry shortly", http.StatusServiceUnavailable)
		return
	}
	total := s.received.Add(int64(len(events)))
	writeJSON(w, http.StatusAccepted, map[string]int64{"accepted": int64(len(events)), "total": total})
}

// handleWindows returns the most recent windows: GET /windows?last=20
func (s *server) handleWindows(w http.ResponseWriter, r *http.Request) {
	last := 20
	if v := r.URL.Query().Get("last"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			http.Error(w, "last must be a number from 1 to 1000", http.StatusBadRequest)
			return
		}
		last = n
	}
	writeJSON(w, http.StatusOK, s.agg.Recent(last))
}

// handleHealth reports that the server is up: GET /health
func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	writeJSON(w, http.StatusOK, map[string]any{
		"heap_mb":          float64(mem.HeapAlloc) / (1 << 20),
		"goroutines":       runtime.NumGoroutine(),
		"status":           "ok",
		"events_received":  s.received.Load(),
		"events_rejected":  s.rejected.Load(),
		"buffer_used":      len(s.agg.in),
		"buffer_size":      cap(s.agg.in),
		"listeners":        s.hub.Count(),
		"frames_dropped":   s.hub.dropped.Load(),
		"listeners_kicked": s.hub.kicked.Load(),
		"alerts_raised":    s.composer.Alerts.Load(),
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func newServer(cfg config) *server {
	s := &server{
		cfg:        cfg,
		agg:        NewAggregator(10_000, 2_400), // 10k-event buffer; keep last 2400 windows (10 min of activity)
		hub:        NewHub(cfg.originAllowed, cfg.MaxListeners),
		composer:   NewComposer(),
		chaosLimit: newLimiter(0.5, 5), // 5 quick chaos clicks, then one every 2 seconds
		client:     &http.Client{Timeout: 5 * time.Second},
	}
	// Every 250 ms: window -> notes and alerts -> every listener.
	s.agg.OnWindow = func(w Window) { s.hub.Broadcast(Frame{Type: "beat", Data: s.composer.Compose(w)}) }
	return s
}

func (s *server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /ingest", s.handleIngest)
	mux.HandleFunc("GET /windows", s.handleWindows)
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /stream", s.hub.ServeSSE)
	mux.HandleFunc("GET /api/chaos", s.handleChaosProxy)
	mux.HandleFunc("POST /api/chaos", s.handleChaosProxy)
	mux.HandleFunc("POST /api/chaos/reset", s.handleChaosProxy)
	if s.cfg.DashboardDir != "" {
		mux.Handle("GET /", dashboard(s.cfg.DashboardDir))
	}
	return mux
}

func main() {
	cfg := loadConfig()
	s := newServer(cfg)
	go s.agg.Run() // start the aggregator goroutine (after OnWindow is set)

	if cfg.IngestToken == "" {
		log.Printf("WARNING: INGEST_TOKEN is not set, so anyone who can reach this server can send events. Fine on your laptop, not on the internet.")
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           s.routes(),
		ReadHeaderTimeout: 5 * time.Second,   // drop clients that send headers too slowly (slowloris)
		IdleTimeout:       120 * time.Second, // no WriteTimeout: /stream stays open on purpose
	}
	log.Printf("server-symphony listening on %s (dashboard: %q, chaos proxy: %q)", cfg.Addr, cfg.DashboardDir, cfg.ShopURL)
	log.Fatal(srv.ListenAndServe())
}
