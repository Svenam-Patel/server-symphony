package main

import (
	"math"
	"sort"
	"sync"
	"time"
)

// windowSize is the length of one "beat": traffic is summarized this often.
const windowSize = 250 * time.Millisecond

// EndpointStats summarizes one endpoint during one window.
type EndpointStats struct {
	Count     int     `json:"count"`
	Errors    int     `json:"errors"` // responses with status >= 500
	ErrorRate float64 `json:"error_rate"`
	P50Ms     float64 `json:"p50_ms"`
	P95Ms     float64 `json:"p95_ms"`
	MaxMs     float64 `json:"max_ms"`
}

// Window is a summary of all traffic in one 250 ms slice of time.
type Window struct {
	Start     time.Time                `json:"start"`
	End       time.Time                `json:"end"`
	Total     int                      `json:"total"`
	Endpoints map[string]EndpointStats `json:"endpoints"`
}

// Aggregator turns a stream of events into windows.
// Events come in through a buffered channel; one goroutine (Run) does all the math.
type Aggregator struct {
	in chan Event

	// OnWindow, if set, is called with every window, including empty ones (silence).
	// It runs on the aggregator goroutine, so it must return quickly.
	OnWindow func(Window)

	mu      sync.RWMutex // protects history: Run writes it, HTTP handlers read it
	history []Window     // recent non-empty windows, oldest first
	maxHist int
}

func NewAggregator(buffer, maxHistory int) *Aggregator {
	return &Aggregator{in: make(chan Event, buffer), maxHist: maxHistory}
}

// Submit queues events for aggregation. It returns false, without queueing anything,
// when the buffer is too full: the caller should then answer "503 busy" (backpressure).
func (a *Aggregator) Submit(events []Event) bool {
	if len(a.in)+len(events) > cap(a.in) {
		return false
	}
	for _, e := range events {
		a.in <- e
	}
	return true
}

// Run is the aggregator's main loop. Start it once with `go agg.Run()`.
func (a *Aggregator) Run() {
	ticker := time.NewTicker(windowSize)
	defer ticker.Stop()

	start := time.Now()
	latencies := map[string][]float64{} // endpoint -> latencies seen in this window
	errors := map[string]int{}          // endpoint -> 5xx count in this window

	for {
		select {
		case e := <-a.in: // a new event arrived
			latencies[e.Endpoint] = append(latencies[e.Endpoint], e.LatencyMs)
			if e.Status >= 500 {
				errors[e.Endpoint]++
			}
		case now := <-ticker.C: // 250 ms passed: close this window, start the next
			w := summarize(start, now, latencies, errors)
			if w.Total > 0 {
				a.store(w)
			}
			if a.OnWindow != nil {
				a.OnWindow(w)
			}
			start = now
			latencies = map[string][]float64{}
			errors = map[string]int{}
		}
	}
}

func summarize(start, end time.Time, latencies map[string][]float64, errors map[string]int) Window {
	w := Window{Start: start, End: end, Endpoints: map[string]EndpointStats{}}
	for endpoint, lats := range latencies {
		sort.Float64s(lats)
		n := len(lats)
		w.Endpoints[endpoint] = EndpointStats{
			Count:     n,
			Errors:    errors[endpoint],
			ErrorRate: float64(errors[endpoint]) / float64(n),
			P50Ms:     percentile(lats, 0.50),
			P95Ms:     percentile(lats, 0.95),
			MaxMs:     lats[n-1],
		}
		w.Total += n
	}
	return w
}

// percentile uses the nearest-rank method on an already sorted slice.
func percentile(sorted []float64, p float64) float64 {
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	return sorted[idx]
}

func (a *Aggregator) store(w Window) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.history = append(a.history, w)
	if len(a.history) > a.maxHist {
		a.history = a.history[len(a.history)-a.maxHist:]
	}
}

// Recent returns a copy of the last n windows (oldest first).
func (a *Aggregator) Recent(n int) []Window {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if n > len(a.history) {
		n = len(a.history)
	}
	out := make([]Window, n)
	copy(out, a.history[len(a.history)-n:])
	return out
}
