package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

const (
	sendBuffer     = 16               // frames queued per listener (16 x 250 ms = 4 s of music)
	maxMissed      = 40               // disconnect a listener that missed 40 frames in a row (10 s)
	writeTimeout   = 5 * time.Second  // give up on a write that takes longer than this
	heartbeatEvery = 15 * time.Second // comment line that keeps idle connections alive
)

// Frame is one message sent to listeners.
type Frame struct {
	Type string `json:"type"` // "beat": one 250 ms window with its notes and alerts
	Data any    `json:"data"`
}

// listener is one connected browser.
type listener struct {
	send   chan []byte // frames waiting to be written to this browser
	missed int         // frames skipped in a row because send was full (guarded by Hub.mu)
}

// Hub fans out frames to every connected listener over Server-Sent Events (SSE).
// Rule: a slow listener never slows down the aggregator or the other listeners.
type Hub struct {
	allowOrigin  func(origin string) bool
	maxListeners int

	mu        sync.Mutex
	listeners map[*listener]struct{}
	dropped   atomic.Int64 // frames skipped for slow listeners
	kicked    atomic.Int64 // listeners disconnected for being too slow
}

func NewHub(allowOrigin func(string) bool, maxListeners int) *Hub {
	return &Hub{allowOrigin: allowOrigin, maxListeners: maxListeners, listeners: map[*listener]struct{}{}}
}

func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.listeners)
}

// Broadcast encodes the frame once and offers it to every listener, never waiting on any of them.
func (h *Hub) Broadcast(f Frame) {
	data, err := json.Marshal(f)
	if err != nil {
		log.Printf("broadcast: %v", err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for l := range h.listeners {
		select {
		case l.send <- data:
			l.missed = 0
		default: // this listener's queue is full: skip this frame for it
			h.dropped.Add(1)
			l.missed++
			if l.missed >= maxMissed {
				delete(h.listeners, l)
				close(l.send) // tells its stream loop to end the connection
				h.kicked.Add(1)
			}
		}
	}
}

// add registers a listener, unless the hub is full.
func (h *Hub) add(l *listener) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.listeners) >= h.maxListeners {
		return false
	}
	h.listeners[l] = struct{}{}
	return true
}

func (h *Hub) remove(l *listener) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.listeners[l]; ok { // may already be gone if it was kicked
		delete(h.listeners, l)
		close(l.send)
	}
}

// ServeSSE streams frames to one browser: GET /stream
func (h *Hub) ServeSSE(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if !h.allowOrigin(origin) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin) // lets an allowed page on another port connect
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no") // ask proxies not to buffer the stream

	l := &listener{send: make(chan []byte, sendBuffer)}
	if !h.add(l) {
		http.Error(w, "too many listeners, try again later", http.StatusServiceUnavailable)
		return
	}
	defer h.remove(l)
	rc := http.NewResponseController(w)

	heartbeat := time.NewTicker(heartbeatEvery)
	defer heartbeat.Stop()

	write := func(text string) error {
		if err := rc.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		if _, err := fmt.Fprint(w, text); err != nil {
			return err
		}
		return rc.Flush() // push it to the browser now instead of buffering
	}

	if write(": connected\n\n") != nil {
		return
	}
	for {
		select {
		case <-r.Context().Done(): // browser closed the page
			return
		case data, ok := <-l.send:
			if !ok { // kicked for being too slow
				return
			}
			if write("data: "+string(data)+"\n\n") != nil {
				return
			}
		case <-heartbeat.C:
			if write(": ping\n\n") != nil {
				return
			}
		}
	}
}
