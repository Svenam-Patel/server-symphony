package main

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// config comes from environment variables, so the same binary runs on a laptop and on a server.
type config struct {
	Addr           string   // ADDR: where to listen (default :8080)
	IngestToken    string   // INGEST_TOKEN: if set, POST /ingest needs "Authorization: Bearer <token>"
	DashboardDir   string   // DASHBOARD_DIR: if set, serve the built dashboard from this folder
	ShopURL        string   // SHOP_URL: if set, forward /api/chaos to the demo shop (rate limited)
	AllowedOrigins []string // ALLOWED_ORIGINS: extra sites allowed to open /stream (comma separated)
	TrustProxy     bool     // TRUST_PROXY=1: take the visitor's IP from X-Forwarded-For (behind a reverse proxy)
	MaxListeners   int      // MAX_LISTENERS: refuse new streams above this (default 500)
}

func loadConfig() config {
	c := config{
		Addr:         env("ADDR", ":8080"),
		IngestToken:  os.Getenv("INGEST_TOKEN"),
		DashboardDir: os.Getenv("DASHBOARD_DIR"),
		ShopURL:      strings.TrimRight(os.Getenv("SHOP_URL"), "/"),
		TrustProxy:   os.Getenv("TRUST_PROXY") == "1",
		MaxListeners: 500,
	}
	if v, err := strconv.Atoi(os.Getenv("MAX_LISTENERS")); err == nil && v > 0 {
		c.MaxListeners = v
	}
	for _, o := range strings.Split(os.Getenv("ALLOWED_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			c.AllowedOrigins = append(c.AllowedOrigins, strings.TrimRight(o, "/"))
		}
	}
	return c
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// originAllowed: no Origin header (same site, curl), this machine, or a configured site.
func (c config) originAllowed(origin string) bool {
	if origin == "" {
		return true
	}
	for _, o := range c.AllowedOrigins {
		if o == origin {
			return true
		}
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := u.Hostname()
	return host == "localhost" || host == "127.0.0.1"
}

// clientIP identifies a visitor for rate limiting.
func (c config) clientIP(r *http.Request) string {
	if c.TrustProxy {
		if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
			return strings.TrimSpace(strings.Split(fwd, ",")[0])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
