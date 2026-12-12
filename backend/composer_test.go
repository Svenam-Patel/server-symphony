package main

import (
	"testing"
	"time"
)

func window(t time.Time, stats map[string]EndpointStats) Window {
	total := 0
	for _, s := range stats {
		total += s.Count
	}
	return Window{Start: t.Add(-windowSize), End: t, Total: total, Endpoints: stats}
}

func pitchOf(beat Beat, voiceNot string) int {
	for _, n := range beat.Notes {
		if n.Voice != voiceNot {
			return n.Midi
		}
	}
	return -1
}

func TestVoices(t *testing.T) {
	c := NewComposer()
	seen := map[string]bool{}
	for _, e := range []string{"GET /products", "GET /orders", "POST /cart", "POST /pay"} {
		v := c.voiceFor(e)
		if seen[v] {
			t.Fatalf("%s got %s, which another endpoint already uses", e, v)
		}
		seen[v] = true
	}
	if c.voiceFor("GET /orders") != c.voiceFor("GET /orders") {
		t.Fatal("an endpoint's voice must never change")
	}
}

func TestSlowerMeansLowerPitch(t *testing.T) {
	c := NewComposer()
	now := time.Now()
	normal := EndpointStats{Count: 4, P50Ms: 50, P95Ms: 60, MaxMs: 60}
	for i := 0; i < 5; i++ {
		c.Compose(window(now, map[string]EndpointStats{"GET /a": normal}))
	}
	fast := pitchOf(c.Compose(window(now, map[string]EndpointStats{"GET /a": {Count: 4, P50Ms: 12, P95Ms: 15, MaxMs: 15}})), "glitch")
	slow := pitchOf(c.Compose(window(now, map[string]EndpointStats{"GET /a": {Count: 4, P50Ms: 400, P95Ms: 500, MaxMs: 500}})), "glitch")
	if !(fast > slow) {
		t.Fatalf("fast pitch %d should be higher than slow pitch %d", fast, slow)
	}
}

func TestErrorsAddGlitchNotes(t *testing.T) {
	c := NewComposer()
	beat := c.Compose(window(time.Now(), map[string]EndpointStats{
		"POST /pay": {Count: 4, Errors: 3, ErrorRate: 0.75, P50Ms: 100, P95Ms: 120, MaxMs: 120},
	}))
	glitches := 0
	for _, n := range beat.Notes {
		if n.Voice == "glitch" {
			glitches++
		}
	}
	if glitches != 2 {
		t.Fatalf("want 2 glitch notes for a 75%% error rate, got %d", glitches)
	}
}

func TestSpikeDetection(t *testing.T) {
	c := NewComposer()
	now := time.Now()
	// 40 windows of normal, slightly noisy traffic: no alerts expected.
	for i := 0; i < 40; i++ {
		now = now.Add(windowSize)
		p95 := 60 + float64(i%5)*3
		beat := c.Compose(window(now, map[string]EndpointStats{"GET /a": {Count: 5, P50Ms: 50, P95Ms: p95, MaxMs: p95}}))
		if len(beat.Alerts) > 0 {
			t.Fatalf("false alarm on normal traffic at window %d: %+v", i, beat.Alerts)
		}
	}
	// Latency jumps to 400 ms and half the requests fail: both alerts expected.
	now = now.Add(windowSize)
	beat := c.Compose(window(now, map[string]EndpointStats{"GET /a": {Count: 5, Errors: 3, ErrorRate: 0.6, P50Ms: 300, P95Ms: 400, MaxMs: 400}}))
	kinds := map[string]bool{}
	for _, a := range beat.Alerts {
		kinds[a.Kind] = true
	}
	if !kinds["latency_spike"] || !kinds["error_spike"] {
		t.Fatalf("expected latency and error spikes, got %+v", beat.Alerts)
	}
	// Same problem 250 ms later: cooldown, so no repeated alert.
	now = now.Add(windowSize)
	beat = c.Compose(window(now, map[string]EndpointStats{"GET /a": {Count: 5, Errors: 3, ErrorRate: 0.6, P50Ms: 300, P95Ms: 400, MaxMs: 400}}))
	if len(beat.Alerts) != 0 {
		t.Fatalf("alert repeated during cooldown: %+v", beat.Alerts)
	}
}
