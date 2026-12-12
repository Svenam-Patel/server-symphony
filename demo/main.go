// Command demo is a fake shop API that Server Symphony can listen to.
// It serves a few endpoints, generates its own customer traffic, reports every
// request to Symphony, and has a chaos switch to break endpoints on purpose.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// event is what we report to Symphony for every request.
type event struct {
	Endpoint  string    `json:"endpoint"`
	Status    int       `json:"status"`
	LatencyMs float64   `json:"latency_ms"`
	Time      time.Time `json:"time"`
}

// shopEndpoint describes one fake endpoint and how often customers call it.
type shopEndpoint struct {
	method, path string
	baseMs       float64 // normal latency
	weight       int     // share of traffic
}

var endpoints = []shopEndpoint{
	{"GET", "/products", 20, 50},
	{"GET", "/orders", 40, 25},
	{"POST", "/cart", 60, 15},
	{"POST", "/pay", 150, 10},
}

// chaos is the damage currently injected into one endpoint.
type chaos struct {
	ErrorRate  float64   `json:"error_rate"`   // 0..1, share of requests that fail with 500
	ExtraMs    float64   `json:"extra_ms"`     // extra latency added to every request
	Until      time.Time `json:"-"`            // when it heals by itself (zero = never)
	ExpiresInS int       `json:"expires_in_s"` // seconds until it heals, for the dashboard (0 = never)
}

// active reports whether this damage is still in effect.
func (c chaos) active(now time.Time) bool {
	return (c.ErrorRate > 0 || c.ExtraMs > 0) && (c.Until.IsZero() || now.Before(c.Until))
}

type shop struct {
	mu       sync.RWMutex
	chaos    map[string]chaos // key: "POST /pay"
	chaosTTL time.Duration    // chaos heals by itself after this (0 = never)
	token    string           // sent to Symphony as "Authorization: Bearer <token>"

	events   chan event // requests waiting to be reported
	dropped  atomic.Int64
	reported atomic.Int64
	failures atomic.Int64
}

// handle serves one fake endpoint, applying any chaos.
func (s *shop) handle(ep shopEndpoint) http.HandlerFunc {
	key := ep.method + " " + ep.path
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		c := s.chaos[key]
		s.mu.RUnlock()
		if !c.active(time.Now()) {
			c = chaos{} // healed
		}

		delay := ep.baseMs*(0.7+0.6*rand.Float64()) + c.ExtraMs // normal jitter +/-30%
		time.Sleep(time.Duration(delay * float64(time.Millisecond)))
		if rand.Float64() < c.ErrorRate {
			http.Error(w, "chaos: injected failure", http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(w, `{"ok":true,"endpoint":%q}`, key)
	}
}

// statusRecorder remembers the status code a handler wrote.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// measure wraps a handler: it times the request and queues an event for Symphony.
// It never blocks: if the queue is full (Symphony too slow or down), the event is dropped.
func (s *shop) measure(key string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		e := event{key, rec.status, float64(time.Since(start).Microseconds()) / 1000, start}
		select {
		case s.events <- e:
		default:
			s.dropped.Add(1)
		}
	})
}

// report sends queued events to Symphony in batches (every 100 ms or 500 events).
func (s *shop) report(symphonyURL string) {
	client := &http.Client{Timeout: 2 * time.Second}
	ticker := time.NewTicker(100 * time.Millisecond)
	batch := make([]event, 0, 500)
	send := func() {
		if len(batch) == 0 {
			return
		}
		body, _ := json.Marshal(batch)
		req, _ := http.NewRequest(http.MethodPost, symphonyURL+"/ingest", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if s.token != "" {
			req.Header.Set("Authorization", "Bearer "+s.token)
		}
		resp, err := client.Do(req)
		if err != nil || resp.StatusCode != http.StatusAccepted {
			s.failures.Add(1) // Symphony down or busy: lose this batch, keep the shop running
		} else {
			s.reported.Add(int64(len(batch)))
		}
		if resp != nil {
			resp.Body.Close()
		}
		batch = batch[:0]
	}
	for {
		select {
		case e := <-s.events:
			batch = append(batch, e)
			if len(batch) == cap(batch) {
				send()
			}
		case <-ticker.C:
			send()
		}
	}
}

// customers generates traffic against the shop at the given requests per second.
func customers(shopURL string, rps int) {
	client := &http.Client{Timeout: 10 * time.Second}
	total := 0
	for _, ep := range endpoints {
		total += ep.weight
	}
	inFlight := make(chan struct{}, 200) // at most 200 requests at once, even when chaos makes things slow
	ticker := time.NewTicker(time.Second / time.Duration(rps))
	for range ticker.C {
		pick := rand.Intn(total)
		ep := endpoints[0]
		for _, e := range endpoints {
			if pick < e.weight {
				ep = e
				break
			}
			pick -= e.weight
		}
		select {
		case inFlight <- struct{}{}:
		default:
			continue // too many slow requests already: skip this one
		}
		go func(ep shopEndpoint) {
			defer func() { <-inFlight }()
			req, _ := http.NewRequest(ep.method, shopURL+ep.path, nil)
			if resp, err := client.Do(req); err == nil {
				resp.Body.Close()
			}
		}(ep)
	}
}

// allowLocal lets only pages on this machine (the dashboard) call the chaos API from a browser.
func allowLocal(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1") {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	return true
}

// handleChaos: GET /chaos shows the damage; POST /chaos?endpoint=POST%20/pay&error_rate=0.5&extra_ms=400 sets it.
func (s *shop) handleChaos(w http.ResponseWriter, r *http.Request) {
	if !allowLocal(w, r) {
		return
	}
	if r.Method == http.MethodPost {
		q := r.URL.Query()
		key := q.Get("endpoint")
		valid := false
		for _, ep := range endpoints {
			if ep.method+" "+ep.path == key {
				valid = true
			}
		}
		rate, err1 := strconv.ParseFloat(q.Get("error_rate"), 64)
		extra, err2 := strconv.ParseFloat(q.Get("extra_ms"), 64)
		if !valid || err1 != nil || err2 != nil || rate < 0 || rate > 1 || extra < 0 || extra > 5000 {
			http.Error(w, "need endpoint (e.g. POST /pay), error_rate 0-1, extra_ms 0-5000", http.StatusBadRequest)
			return
		}
		c := chaos{ErrorRate: rate, ExtraMs: extra}
		if s.chaosTTL > 0 {
			c.Until = time.Now().Add(s.chaosTTL)
		}
		s.mu.Lock()
		s.chaos[key] = c
		s.mu.Unlock()
		log.Printf("chaos: %s error_rate=%.2f extra_ms=%.0f (heals in %v)", key, rate, extra, s.chaosTTL)
	}
	writeChaos(w, s.activeChaos())
}

// activeChaos returns the damage still in effect, with seconds left until it heals.
func (s *shop) activeChaos() map[string]chaos {
	now := time.Now()
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]chaos{}
	for k, c := range s.chaos {
		if c.active(now) {
			if !c.Until.IsZero() {
				c.ExpiresInS = int(c.Until.Sub(now).Seconds() + 0.999)
			}
			out[k] = c
		}
	}
	return out
}

func writeChaos(w http.ResponseWriter, state map[string]chaos) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(state)
}

// handleReset: POST /chaos/reset removes all damage.
func (s *shop) handleReset(w http.ResponseWriter, r *http.Request) {
	if !allowLocal(w, r) {
		return
	}
	s.mu.Lock()
	s.chaos = map[string]chaos{}
	s.mu.Unlock()
	log.Printf("chaos: reset")
	writeChaos(w, map[string]chaos{})
}

func main() {
	addr := flag.String("addr", ":9090", "address for the shop API")
	symphony := flag.String("symphony", "http://localhost:8080", "Server Symphony URL")
	rps := flag.Int("rps", 40, "customer requests per second (0 = no generated traffic)")
	chaosTTL := flag.Duration("chaos-ttl", 30*time.Second, "chaos heals by itself after this (0 = never)")
	token := flag.String("token", os.Getenv("INGEST_TOKEN"), "token for Symphony's /ingest (default: $INGEST_TOKEN)")
	flag.Parse()

	s := &shop{chaos: map[string]chaos{}, chaosTTL: *chaosTTL, token: *token, events: make(chan event, 10_000)}
	mux := http.NewServeMux()
	for _, ep := range endpoints {
		key := ep.method + " " + ep.path
		mux.Handle(key, s.measure(key, s.handle(ep)))
	}
	mux.HandleFunc("GET /chaos", s.handleChaos)
	mux.HandleFunc("POST /chaos", s.handleChaos)
	mux.HandleFunc("OPTIONS /chaos", func(w http.ResponseWriter, r *http.Request) { allowLocal(w, r) })
	mux.HandleFunc("POST /chaos/reset", s.handleReset)
	mux.HandleFunc("OPTIONS /chaos/reset", func(w http.ResponseWriter, r *http.Request) { allowLocal(w, r) })
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]int64{
			"reported": s.reported.Load(), "dropped": s.dropped.Load(), "failed_batches": s.failures.Load(),
		})
	})

	go s.report(*symphony)
	if *rps > 0 {
		go customers("http://localhost"+*addr, *rps)
	}
	log.Printf("demo shop on http://localhost%s, %d customers/sec, reporting to %s", *addr, *rps, *symphony)
	log.Fatal(http.ListenAndServe(*addr, mux))
}
