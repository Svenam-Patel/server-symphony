package main

import (
	"crypto/subtle"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ingestAuthorized checks the shared secret on POST /ingest (constant-time, so the
// comparison doesn't leak how many characters were right).
func (s *server) ingestAuthorized(r *http.Request) bool {
	if s.cfg.IngestToken == "" {
		return true
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.IngestToken)) == 1
}

// handleChaosProxy forwards /api/chaos... to the demo shop, so visitors never reach the shop directly.
// Changes (POST) are rate limited per visitor.
func (s *server) handleChaosProxy(w http.ResponseWriter, r *http.Request) {
	if s.cfg.ShopURL == "" {
		http.Error(w, "chaos switch is not configured (set SHOP_URL)", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodPost && !s.chaosLimit.allow(s.cfg.clientIP(r), time.Now()) {
		http.Error(w, "too many chaos clicks, wait a few seconds", http.StatusTooManyRequests)
		return
	}
	target := s.cfg.ShopURL + strings.TrimPrefix(r.URL.Path, "/api")
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, nil)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	resp, err := s.client.Do(req)
	if err != nil {
		http.Error(w, "demo shop unreachable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, io.LimitReader(resp.Body, 64<<10))
}

// dashboard serves the built React app; unknown paths get index.html.
func dashboard(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := filepath.Join(dir, filepath.FromSlash(filepath.Clean("/"+r.URL.Path)))
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") { // file names contain a content hash
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}
