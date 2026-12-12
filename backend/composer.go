package main

import (
	"hash/fnv"
	"math"
	"sort"
	"sync/atomic"
	"time"
)

// Note is one sound for the dashboard to play.
type Note struct {
	Endpoint string  `json:"endpoint"`
	Voice    string  `json:"voice"`     // instrument: bass, pluck, bell, marimba, or glitch for errors
	Midi     int     `json:"midi"`      // pitch as a MIDI number (60 = middle C)
	Velocity float64 `json:"velocity"`  // loudness, 0..1
	OffsetMs int     `json:"offset_ms"` // when to play it, within the 250 ms beat
}

// Alert is raised when an endpoint behaves far outside its normal range.
type Alert struct {
	Endpoint string  `json:"endpoint"`
	Kind     string  `json:"kind"`     // "latency_spike" or "error_spike"
	Value    float64 `json:"value"`    // what we saw (p95 ms, or error rate)
	Baseline float64 `json:"baseline"` // what is normal for this endpoint
}

// Beat is everything the dashboard needs for one 250 ms window.
type Beat struct {
	Window Window  `json:"window"`
	Notes  []Note  `json:"notes"`
	Alerts []Alert `json:"alerts"`
}

var (
	voices      = []string{"bass", "pluck", "bell", "marimba"}
	voiceBase   = map[string]int{"bass": 36, "pluck": 60, "bell": 72, "marimba": 60} // lowest note of each instrument
	pentatonic  = []int{0, 2, 4, 7, 9}                                               // C D E G A: always sounds pleasant
	scaleLength = 2 * len(pentatonic)                                                // two octaves per instrument
)

const (
	warmupWindows  = 20              // windows of data before we trust an endpoint's baseline
	alpha          = 0.1             // how fast the baseline follows normal traffic
	alphaAnomalous = 0.01            // ...and how slowly it follows abnormal traffic
	alertCooldown  = 2 * time.Second // don't repeat the same alert more often than this
)

// baseline is what "normal" looks like for one endpoint (moving averages).
type baseline struct {
	samples    int
	p50        float64 // average median latency
	p95        float64 // average p95 latency
	p95Var     float64 // variance of p95 latency
	errorRate  float64
	lastAlerts map[string]time.Time
}

// Composer turns windows into beats. Compose is called only by the aggregator goroutine,
// so the baselines need no locks; only the Alerts counter is shared.
type Composer struct {
	baselines map[string]*baseline
	voiceOf   map[string]string // endpoint -> instrument, fixed once assigned
	voiceUse  map[string]int    // instrument -> how many endpoints use it
	Alerts    atomic.Int64      // total alerts raised (read by /health from another goroutine)
}

func NewComposer() *Composer {
	return &Composer{baselines: map[string]*baseline{}, voiceOf: map[string]string{}, voiceUse: map[string]int{}}
}

// voiceFor gives each new endpoint the least-used instrument, so endpoints sound different
// from each other. Ties are broken by a hash of the name, and the choice never changes afterwards.
func (c *Composer) voiceFor(endpoint string) string {
	if v, ok := c.voiceOf[endpoint]; ok {
		return v
	}
	h := fnv.New32a()
	h.Write([]byte(endpoint))
	start := int(h.Sum32() % uint32(len(voices)))
	best := ""
	for i := range voices {
		v := voices[(start+i)%len(voices)]
		if best == "" || c.voiceUse[v] < c.voiceUse[best] {
			best = v
		}
	}
	c.voiceOf[endpoint] = best
	c.voiceUse[best]++
	return best
}

// Compose turns one window into notes and alerts.
func (c *Composer) Compose(w Window) Beat {
	beat := Beat{Window: w, Notes: []Note{}, Alerts: []Alert{}}

	endpoints := make([]string, 0, len(w.Endpoints))
	for e := range w.Endpoints {
		endpoints = append(endpoints, e)
	}
	sort.Strings(endpoints) // same input -> same output, every time

	for _, endpoint := range endpoints {
		s := w.Endpoints[endpoint]
		b := c.baselines[endpoint]
		if b == nil {
			b = &baseline{p50: s.P50Ms, p95: s.P95Ms, errorRate: s.ErrorRate, lastAlerts: map[string]time.Time{}}
			c.baselines[endpoint] = b
		}

		alerts := c.detect(endpoint, s, b, w.End)
		beat.Alerts = append(beat.Alerts, alerts...)
		beat.Notes = append(beat.Notes, notesFor(endpoint, c.voiceFor(endpoint), s, b)...)
		b.update(s, len(alerts) > 0)
	}
	return beat
}

// detect compares this window with the endpoint's normal behaviour.
func (c *Composer) detect(endpoint string, s EndpointStats, b *baseline, now time.Time) []Alert {
	if b.samples < warmupWindows {
		return nil
	}
	var alerts []Alert
	std := math.Sqrt(b.p95Var)
	// Latency spike: far above normal (3 standard deviations), and big enough to matter.
	if s.P95Ms > b.p95+3*std && s.P95Ms > 1.5*b.p95 && s.P95Ms-b.p95 > 20 {
		alerts = append(alerts, Alert{endpoint, "latency_spike", s.P95Ms, b.p95})
	}
	// Error spike: a sudden jump in the share of failing requests.
	if s.ErrorRate >= 0.2 && s.ErrorRate > b.errorRate+0.15 {
		alerts = append(alerts, Alert{endpoint, "error_spike", s.ErrorRate, b.errorRate})
	}

	out := alerts[:0]
	for _, a := range alerts {
		if now.Sub(b.lastAlerts[a.Kind]) >= alertCooldown {
			b.lastAlerts[a.Kind] = now
			c.Alerts.Add(1)
			out = append(out, a)
		}
	}
	return out
}

// update moves the baseline toward this window (slowly if the window looked abnormal).
func (b *baseline) update(s EndpointStats, anomalous bool) {
	a := alpha
	if anomalous {
		a = alphaAnomalous
	}
	diff := s.P95Ms - b.p95
	b.p95 += a * diff
	b.p95Var = (1 - a) * (b.p95Var + a*diff*diff) // exponentially weighted variance
	b.p50 += a * (s.P50Ms - b.p50)
	b.errorRate += a * (s.ErrorRate - b.errorRate)
	b.samples++
}

// notesFor maps one endpoint's traffic to notes.
func notesFor(endpoint, voice string, s EndpointStats, b *baseline) []Note {
	// Pitch: faster than usual -> higher, slower -> lower (each doubling of latency = 3 steps down).
	step := scaleLength / 2
	if b.p50 > 0 && s.P50Ms > 0 {
		step -= int(math.Round(3 * math.Log2(s.P50Ms/b.p50)))
	}
	step = max(0, min(scaleLength-1, step))
	midi := voiceBase[voice] + 12*(step/len(pentatonic)) + pentatonic[step%len(pentatonic)]

	// Density and loudness: more requests -> more, louder notes (1 to 4 per beat).
	count := min(4, 1+int(math.Log2(float64(s.Count))))
	velocity := math.Min(1, 0.3+0.15*math.Log2(float64(s.Count)+1))

	notes := make([]Note, 0, count+2)
	for i := 0; i < count; i++ {
		notes = append(notes, Note{endpoint, voice, midi, velocity, i * int(windowSize/time.Millisecond) / count})
	}

	// Errors: out-of-tune notes. A semitone above sounds wrong; add a tritone when it gets bad.
	if s.Errors > 0 {
		v := math.Min(1, 0.4+s.ErrorRate)
		notes = append(notes, Note{endpoint, "glitch", midi + 1, v, 0})
		if s.ErrorRate >= 0.5 {
			notes = append(notes, Note{endpoint, "glitch", midi + 6, v, int(windowSize/time.Millisecond) / 2})
		}
	}
	return notes
}
