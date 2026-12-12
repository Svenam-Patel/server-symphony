package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIngestNeedsToken(t *testing.T) {
	s := newServer(config{IngestToken: "s3cret", MaxListeners: 10})
	srv := httptest.NewServer(s.routes())
	defer srv.Close()
	body := `[{"endpoint":"GET /a","status":200,"latency_ms":5}]`

	for _, tc := range []struct {
		auth string
		want int
	}{
		{"", http.StatusUnauthorized},
		{"Bearer wrong", http.StatusUnauthorized},
		{"s3cret", http.StatusUnauthorized}, // missing "Bearer "
		{"Bearer s3cret", http.StatusAccepted},
	} {
		req, _ := http.NewRequest("POST", srv.URL+"/ingest", strings.NewReader(body))
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("auth %q: got %d, want %d", tc.auth, resp.StatusCode, tc.want)
		}
	}
}

func TestRateLimiter(t *testing.T) {
	l := newLimiter(0.5, 3)
	now := time.Now()
	for i := 0; i < 3; i++ {
		if !l.allow("1.2.3.4", now) {
			t.Fatalf("click %d should be allowed", i+1)
		}
	}
	if l.allow("1.2.3.4", now) {
		t.Fatal("4th click at once should be refused")
	}
	if !l.allow("5.6.7.8", now) {
		t.Fatal("another visitor has their own bucket")
	}
	if !l.allow("1.2.3.4", now.Add(2*time.Second)) {
		t.Fatal("one click should be allowed again after 2 s")
	}
}

func TestChaosProxyIsRateLimited(t *testing.T) {
	shop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"path":"` + r.URL.Path + `","q":"` + r.URL.RawQuery + `"}`))
	}))
	defer shop.Close()
	s := newServer(config{ShopURL: shop.URL, MaxListeners: 10})
	srv := httptest.NewServer(s.routes())
	defer srv.Close()

	codes := []int{}
	for i := 0; i < 7; i++ {
		resp, err := http.Post(srv.URL+"/api/chaos?endpoint=POST%20/pay&error_rate=0.5&extra_ms=0", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		codes = append(codes, resp.StatusCode)
	}
	if codes[0] != 200 || codes[4] != 200 || codes[5] != 429 || codes[6] != 429 {
		t.Fatalf("want 5 allowed then 429s, got %v", codes)
	}
	resp, err := http.Get(srv.URL + "/api/chaos") // reading is not limited
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /api/chaos failed: %v %v", err, resp)
	}
	resp.Body.Close()
}

func TestDashboardServing(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>app</html>"), 0o644)
	os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	os.WriteFile(filepath.Join(dir, "assets", "a.js"), []byte("js"), 0o644)
	s := newServer(config{DashboardDir: dir, MaxListeners: 10})
	srv := httptest.NewServer(s.routes())
	defer srv.Close()

	for path, want := range map[string]string{
		"/":                    "app",
		"/assets/a.js":         "js",
		"/some/page":           "app",
		"/../../../etc/passwd": "app", // path traversal falls back to the app, never escapes the folder
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 100)
		n, _ := resp.Body.Read(buf)
		resp.Body.Close()
		if !strings.Contains(string(buf[:n]), want) {
			t.Errorf("%s: got %q, want %q", path, buf[:n], want)
		}
	}
	resp, _ := http.Get(srv.URL + "/health") // API routes still win over the dashboard
	if resp.Header.Get("Content-Type") != "application/json" {
		t.Errorf("/health was swallowed by the dashboard")
	}
	resp.Body.Close()
}
