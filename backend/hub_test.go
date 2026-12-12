package main

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A listener that never reads must not stop a fast listener from getting frames,
// and must eventually be disconnected.
func TestSlowListenerIsDroppedNotWaitedOn(t *testing.T) {
	hub := NewHub(config{}.originAllowed, 100)
	srv := httptest.NewServer(http.HandlerFunc(hub.ServeSSE))
	defer srv.Close()

	fast, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer fast.Body.Close()
	slow, err := http.Get(srv.URL) // we never read this body
	if err != nil {
		t.Fatal(err)
	}
	defer slow.Body.Close()

	got := make(chan int)
	go func() {
		n := 0
		sc := bufio.NewScanner(fast.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "data: ") {
				n++
				if n == 200 {
					break
				}
			}
		}
		got <- n
	}()

	for hub.Count() < 2 {
		time.Sleep(10 * time.Millisecond)
	}
	big := strings.Repeat("x", 64*1024) // big frames fill the slow socket's buffers quickly
	start := time.Now()
	for i := 0; i < 200; i++ {
		hub.Broadcast(Frame{Type: "window", Data: big})
		time.Sleep(2 * time.Millisecond)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("broadcasting was slowed down by the slow listener: %v", elapsed)
	}
	select {
	case n := <-got:
		if n < 150 {
			t.Errorf("fast listener got only %d of 200 frames", n)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("fast listener stalled")
	}
	if hub.kicked.Load() != 1 {
		t.Errorf("slow listener was not disconnected (kicked=%d, dropped=%d)", hub.kicked.Load(), hub.dropped.Load())
	}
}

func TestForeignOriginRejected(t *testing.T) {
	hub := NewHub(config{}.originAllowed, 100)
	srv := httptest.NewServer(http.HandlerFunc(hub.ServeSSE))
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.StatusCode)
	}
}

func TestListenerLimit(t *testing.T) {
	hub := NewHub(config{}.originAllowed, 1)
	srv := httptest.NewServer(http.HandlerFunc(hub.ServeSSE))
	defer srv.Close()
	first, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Body.Close()
	for hub.Count() < 1 {
		time.Sleep(10 * time.Millisecond)
	}
	second, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	second.Body.Close()
	if second.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("second listener got %d, want 503", second.StatusCode)
	}
}
