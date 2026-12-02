package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

const (
	webURL         = "http://127.0.0.1:3430"
	gatewayURL     = "http://127.0.0.1:3425"
	maxProbeBody   = 4096
	probeInterval  = time.Second
	startupTimeout = 60 * time.Second
)

var clockStart = time.Now()

type readiness struct {
	last            atomic.Int64  // monotonic nanos since clockStart; zero means failed/unprobed
	ending          atomic.Uint32 // zero, requested stop, or fatal probe
	ever            atomic.Bool
	startupDeadline time.Time
}

const (
	stopRequested = iota + 1
	probeFatal
)

// pass returns true only for the first successful sample before the startup cutoff.
func (r *readiness) pass() bool {
	now := time.Now()
	if r.ending.Load() != 0 || !r.ever.Load() && !r.startupDeadline.IsZero() && !now.Before(r.startupDeadline) {
		return false
	}
	first := !r.ever.Swap(true)
	r.last.Store(int64(now.Sub(clockStart)))
	return first
}
func (r *readiness) fail()       { r.last.Store(0) }
func (r *readiness) stop()       { r.ending.CompareAndSwap(0, stopRequested); r.fail() }
func (r *readiness) ready() bool { return r.readyAt(time.Now()) }
func (r *readiness) readyAt(now time.Time) bool {
	last := r.last.Load()
	return r.ending.Load() == 0 && last > 0 && now.Sub(clockStart)-time.Duration(last) <= 2*probeInterval
}

func probeClient() *http.Client {
	return &http.Client{Transport: directTransport(), Timeout: time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func probe(ctx context.Context, client *http.Client, target string) (int, []byte, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, nil, false
	}
	req.Header.Set("Accept", "text/plain")
	res, err := client.Do(req)
	if err != nil {
		return 0, nil, false
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxProbeBody+1))
	return res.StatusCode, body, err == nil && len(body) <= maxProbeBody
}

func probePair(ctx context.Context, client *http.Client, web, gateway string, pid int) string {
	status, body, ok := probe(ctx, client, web+"/")
	if !ok || status != http.StatusUnauthorized || !bytes.HasPrefix(body, []byte("the key is ")) || !bytes.Contains(body, []byte("it sent no sign-in cookie")) {
		return "web readiness probe failed"
	}
	status, body, ok = probe(ctx, client, gateway+"/")
	var info struct {
		Name     string
		PID      int
		Draining bool
	}
	if !ok || status != http.StatusOK || json.Unmarshal(body, &info) != nil || info.Name != "magpie" || info.PID != pid || info.Draining {
		return "gateway readiness probe failed"
	}
	return ""
}

// Probe state has one writer. Stop/death latches readiness off independently of this loop.
func monitor(ctx context.Context, ready *readiness, pid int, fatal chan<- struct{}) {
	client := probeClient()
	defer client.CloseIdleConnections()
	ticker := time.NewTicker(probeInterval)
	defer ticker.Stop()
	failures := 0
	lastFailure := ""
	for {
		reason := probePair(ctx, client, webURL, gatewayURL, pid)
		if ctx.Err() != nil {
			return
		}
		if reason == "" {
			if ready.pass() {
				event("ready")
			}
			failures = 0
		} else {
			ready.fail()
			failures++
			fatalNow := ready.ever.Load() && failures >= 3
			if fatalNow && ready.ending.CompareAndSwap(0, probeFatal) {
				close(fatal)
			}
			if reason != lastFailure {
				event(reason)
			}
			if fatalNow {
				return
			}
		}
		lastFailure = reason
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func healthRoute(r *http.Request) bool {
	return r.RequestURI == "/healthz" && r.URL.EscapedPath() == "/healthz" && r.URL.RawQuery == "" && !r.URL.ForceQuery && (r.Method == http.MethodGet || r.Method == http.MethodHead)
}

func healthReply(w http.ResponseWriter, method string, ready bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	status, text := http.StatusServiceUnavailable, "not ready\n"
	if ready {
		status, text = http.StatusOK, "ok\n"
	}
	w.WriteHeader(status)
	if method != http.MethodHead {
		io.WriteString(w, text)
	}
}

func event(message string) { os.Stderr.WriteString("railway-magpie: " + message + "\n") }

func Healthcheck() int {
	if dropGroupCredentials() != nil || dropUserCredentials() != nil {
		event("healthcheck credential failure")
		return 1
	}
	port, ok := publicPort()
	if !ok {
		event("healthcheck port invalid")
		return 1
	}
	client := probeClient()
	defer client.CloseIdleConnections()
	status, body, ok := probe(context.Background(), client, "http://127.0.0.1:"+port+"/healthz")
	if !ok || status != http.StatusOK || string(body) != "ok\n" {
		return 1
	}
	return 0
}
