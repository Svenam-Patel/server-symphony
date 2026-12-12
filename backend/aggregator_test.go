package main

import (
	"testing"
	"time"
)

func TestWindowStats(t *testing.T) {
	agg := NewAggregator(100, 10)
	go agg.Run()

	events := []Event{}
	for i := 1; i <= 20; i++ { // GET /orders: latencies 1..20 ms, all OK
		events = append(events, Event{Endpoint: "GET /orders", Status: 200, LatencyMs: float64(i)})
	}
	events = append(events,
		Event{Endpoint: "POST /pay", Status: 500, LatencyMs: 300},
		Event{Endpoint: "POST /pay", Status: 200, LatencyMs: 100},
	)
	if !agg.Submit(events) {
		t.Fatal("submit was refused")
	}
	time.Sleep(3 * windowSize) // let at least one window close

	recent := agg.Recent(10)
	if len(recent) == 0 {
		t.Fatal("no window was produced")
	}
	total, orders, pay := 0, EndpointStats{}, EndpointStats{}
	for _, w := range recent { // events may be split across two windows; check the window that has them
		total += w.Total
		if s, ok := w.Endpoints["GET /orders"]; ok && s.Count == 20 {
			orders = s
		}
		if s, ok := w.Endpoints["POST /pay"]; ok && s.Count == 2 {
			pay = s
		}
	}
	if total != 22 {
		t.Fatalf("total = %d, want 22", total)
	}
	if orders.Count == 20 && (orders.P50Ms != 10 || orders.P95Ms != 19 || orders.MaxMs != 20) {
		t.Errorf("orders stats wrong: %+v", orders)
	}
	if pay.Count == 2 && (pay.Errors != 1 || pay.ErrorRate != 0.5) {
		t.Errorf("pay stats wrong: %+v", pay)
	}
}

func TestBackpressure(t *testing.T) {
	agg := NewAggregator(5, 10) // tiny buffer, and Run is NOT started, so nothing drains it
	if !agg.Submit(make([]Event, 5)) {
		t.Fatal("first 5 events should fit")
	}
	if agg.Submit(make([]Event, 1)) {
		t.Fatal("6th event should be refused when the buffer is full")
	}
}
