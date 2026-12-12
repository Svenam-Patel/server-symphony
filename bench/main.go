// Command bench measures Server Symphony against a running instance (with the demo shop).
//
//	go run . -url http://localhost:8080
//
// It reads INGEST_TOKEN from ../.env if -token is not given. Restart Symphony afterwards
// (docker compose restart symphony): the benchmark adds fake BENCH endpoints.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type beat struct {
	Data struct {
		Window struct {
			Endpoints map[string]json.RawMessage `json:"endpoints"`
		} `json:"window"`
		Alerts []struct {
			Endpoint string  `json:"endpoint"`
			Kind     string  `json:"kind"`
			Value    float64 `json:"value"`
			Baseline float64 `json:"baseline"`
		} `json:"alerts"`
	} `json:"data"`
}

var (
	baseURL string
	token   string
)

func main() {
	flag.StringVar(&baseURL, "url", "http://localhost:8080", "Server Symphony URL")
	flag.StringVar(&token, "token", "", "ingest token (default: INGEST_TOKEN from ../.env or .env)")
	only := flag.String("only", "all", "detect | latency | listeners | ingest | all")
	trials := flag.Int("trials", 5, "incident detection trials")
	listeners := flag.Int("listeners", 400, "streams to open in the listener test (server default cap: 500)")
	flag.Parse()
	if token == "" {
		token = tokenFromEnvFile()
	}

	run := func(name string) bool { return *only == "all" || *only == name }
	var report []string
	if run("detect") {
		report = append(report, benchDetect(*trials)...)
	}
	if run("latency") {
		report = append(report, benchLatency(30))
	}
	if run("listeners") {
		report = append(report, benchListeners(*listeners, 10*time.Second))
	}
	if run("ingest") {
		report = append(report, benchIngest(10*time.Second, 16, 200))
	}

	fmt.Println("\n================ RESULTS ================")
	for _, line := range report {
		fmt.Println(line)
	}
	fmt.Println("=========================================")
	fmt.Println("Restart Symphony to clear the BENCH endpoints: docker compose restart symphony")
}

// ---- incident detection -------------------------------------------------

// benchDetect slows GET /orders by 500 ms and times how long until Symphony raises a latency alert.
// It also counts alerts during the calm periods in between (false alarms).
func benchDetect(trials int) []string {
	fmt.Printf("[detect] %d trials: slow GET /orders by 500 ms, time until the alert (about %ds)\n", trials, trials*20)
	stream, stop := openStream()
	defer stop()

	type alertAt struct {
		endpoint string
		at       time.Time
	}
	alerts := make(chan alertAt, 1000)
	go func() {
		for b := range stream {
			for _, a := range b.Data.Alerts {
				alerts <- alertAt{a.Endpoint, time.Now()}
			}
		}
		close(alerts)
	}()

	drain := func() (falseAlarms int) {
		for {
			select {
			case a := <-alerts:
				if !strings.HasPrefix(a.endpoint, "BENCH") {
					falseAlarms++
				}
			default:
				return
			}
		}
	}

	if !chaos("/api/chaos/reset") {
		return []string{"[detect] skipped: the chaos switch is not reachable (is the demo shop running and SHOP_URL set?)"}
	}
	var times []float64
	falseAlarms, calm := 0, 0*time.Second
	for i := 1; i <= trials; i++ {
		time.Sleep(12 * time.Second) // calm traffic: lets the baseline settle, and anything raised now is a false alarm
		calm += 12 * time.Second
		falseAlarms += drain()

		start := time.Now()
		chaos("/api/chaos?endpoint=GET%20/orders&error_rate=0&extra_ms=500")
		detected := false
		timeout := time.After(15 * time.Second)
		for !detected {
			select {
			case a, ok := <-alerts:
				if !ok {
					return []string{"[detect] stream closed"}
				}
				if a.endpoint == "GET /orders" {
					d := a.at.Sub(start).Seconds()
					times = append(times, d)
					fmt.Printf("  trial %d: detected after %.2f s\n", i, d)
					detected = true
				}
			case <-timeout:
				fmt.Printf("  trial %d: NOT detected within 15 s\n", i)
				detected = true
			}
		}
		chaos("/api/chaos/reset")
		time.Sleep(3 * time.Second) // let slow requests finish before the next calm period
		drain()
	}
	if len(times) == 0 {
		return []string{"[detect] no incident was detected"}
	}
	sort.Float64s(times)
	return []string{
		fmt.Sprintf("Incident detection: %d/%d slowdowns detected; median %.2f s, worst %.2f s after the fault was injected",
			len(times), trials, times[len(times)/2], times[len(times)-1]),
		fmt.Sprintf("False alarms: %d during %.0f s of normal traffic", falseAlarms, calm.Seconds()),
	}
}

func chaos(path string) bool {
	resp, err := http.Post(baseURL+path, "", nil)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// ---- request-to-beat latency ---------------------------------------------

// benchLatency sends one event at a time and times how long until it appears in a beat on the stream.
func benchLatency(n int) string {
	fmt.Printf("[latency] %d probes: time from POST /ingest until the event reaches a listener\n", n)
	stream, stop := openStream()
	defer stop()
	seen := make(chan time.Time, 100)
	go func() {
		for b := range stream {
			if _, ok := b.Data.Window.Endpoints["BENCH /probe"]; ok {
				seen <- time.Now()
			}
		}
	}()
	time.Sleep(500 * time.Millisecond)

	var ms []float64
	for i := 0; i < n; i++ {
		start := time.Now()
		if !ingest([]byte(`[{"endpoint":"BENCH /probe","status":200,"latency_ms":10}]`)) {
			return "[latency] ingest failed: check the token (-token, or INGEST_TOKEN in .env)"
		}
		select {
		case at := <-seen:
			ms = append(ms, float64(at.Sub(start).Microseconds())/1000)
		case <-time.After(2 * time.Second):
		}
		time.Sleep(time.Duration(300+rand.Intn(200)) * time.Millisecond) // random phase within the 250 ms window
	}
	if len(ms) == 0 {
		return "[latency] no probe came back"
	}
	sort.Float64s(ms)
	return fmt.Sprintf("Request-to-listener latency: p50 %.0f ms, p95 %.0f ms, max %.0f ms over %d probes (includes waiting for the 250 ms window to close)",
		ms[len(ms)/2], ms[int(float64(len(ms))*0.95)], ms[len(ms)-1], len(ms))
}

// ---- concurrent listeners -------------------------------------------------

// benchListeners opens many streams at once and checks every one receives every beat.
func benchListeners(n int, d time.Duration) string {
	fmt.Printf("[listeners] %d streams for %v\n", n, d)
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()

	counts := make([]int64, n)
	var connected atomic.Int64
	var wg sync.WaitGroup
	client := &http.Client{}
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req, _ := http.NewRequestWithContext(ctx, "GET", baseURL+"/stream", nil)
			resp, err := client.Do(req)
			if err != nil || resp.StatusCode != http.StatusOK {
				return
			}
			defer resp.Body.Close()
			connected.Add(1)
			sc := bufio.NewScanner(resp.Body)
			sc.Buffer(make([]byte, 1<<20), 1<<20)
			for sc.Scan() {
				if strings.HasPrefix(sc.Text(), "data: ") {
					atomic.AddInt64(&counts[i], 1)
				}
			}
		}(i)
	}
	time.Sleep(d - 2*time.Second)
	health := getHealth()
	wg.Wait()

	min, total := int64(1<<62), int64(0)
	for i := 0; i < n; i++ {
		if c := counts[i]; c > 0 {
			total += c
			if c < min {
				min = c
			}
		}
	}
	if connected.Load() == 0 {
		return "[listeners] no stream connected"
	}
	expected := int64(d / (250 * time.Millisecond))
	return fmt.Sprintf("Concurrent listeners: %d/%d connected; each received %d-%d of ~%d beats; server dropped %v frames; heap %.1f MB, %v goroutines",
		connected.Load(), n, min, total/connected.Load(), expected, health["frames_dropped"], health["heap_mb"], health["goroutines"])
}

// ---- ingest throughput -----------------------------------------------------

// benchIngest floods POST /ingest with batches from many workers and counts what was accepted.
func benchIngest(d time.Duration, workers, batch int) string {
	fmt.Printf("[ingest] %d workers x batches of %d events for %v\n", workers, batch, d)
	events := make([]map[string]any, batch)
	for i := range events {
		status := 200
		if rand.Float64() < 0.05 {
			status = 500
		}
		events[i] = map[string]any{"endpoint": fmt.Sprintf("BENCH /e%d", i%20), "status": status, "latency_ms": 5 + rand.Float64()*200}
	}
	payload, _ := json.Marshal(events)

	var accepted, rejected, failed atomic.Int64
	deadline := time.Now().Add(d)
	var wg sync.WaitGroup
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: workers}}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				req, _ := http.NewRequest("POST", baseURL+"/ingest", bytes.NewReader(payload))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+token)
				resp, err := client.Do(req)
				if err != nil {
					failed.Add(1)
					continue
				}
				resp.Body.Close()
				switch resp.StatusCode {
				case http.StatusAccepted:
					accepted.Add(int64(batch))
				case http.StatusServiceUnavailable:
					rejected.Add(int64(batch))
					time.Sleep(time.Millisecond)
				default:
					failed.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if accepted.Load() == 0 {
		return "[ingest] nothing accepted: check the token (-token, or INGEST_TOKEN in .env)"
	}
	return fmt.Sprintf("Ingest throughput: %.0f events/sec accepted (%d workers, batches of %d); %d events shed with 503 under overload, %d failed requests",
		float64(accepted.Load())/d.Seconds(), workers, batch, rejected.Load(), failed.Load())
}

// ---- helpers --------------------------------------------------------------

func ingest(body []byte) bool {
	req, _ := http.NewRequest("POST", baseURL+"/ingest", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusAccepted
}

// openStream returns decoded beats from /stream until stop is called.
func openStream() (<-chan beat, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan beat, 100)
	go func() {
		defer close(out)
		req, _ := http.NewRequestWithContext(ctx, "GET", baseURL+"/stream", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			fmt.Println("  cannot open /stream:", err)
			return
		}
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			line, ok := strings.CutPrefix(sc.Text(), "data: ")
			if !ok {
				continue
			}
			var b beat
			if json.Unmarshal([]byte(line), &b) == nil {
				select {
				case out <- b:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, cancel
}

func getHealth() map[string]any {
	resp, err := http.Get(baseURL + "/health")
	if err != nil {
		return map[string]any{}
	}
	defer resp.Body.Close()
	h := map[string]any{}
	json.NewDecoder(resp.Body).Decode(&h)
	return h
}

func tokenFromEnvFile() string {
	for _, path := range []string{".env", "../.env"} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "INGEST_TOKEN="); ok {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}
