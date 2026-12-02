package runtime

import (
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

var nullLogger = log.New(io.Discard, "", 0)

func directTransport() *http.Transport {
	return &http.Transport{
		Proxy:           nil, // Never consult HTTP_PROXY, HTTPS_PROXY or NO_PROXY.
		DialContext:     (&net.Dialer{Timeout: time.Second, KeepAlive: 30 * time.Second}).DialContext,
		IdleConnTimeout: 45 * time.Second, MaxIdleConnsPerHost: 16,
		MaxResponseHeaderBytes: 1 << 20,
	}
}

func rewrite(upstream *url.URL, r *httputil.ProxyRequest) {
	r.SetURL(upstream)
	r.Out.Host = r.In.Host
	for header := range r.Out.Header {
		key := strings.ToLower(header)
		switch key {
		case "forwarded", "x-real-ip", "cf-connecting-ip", "true-client-ip", "tailscale-user-login":
			delete(r.Out.Header, header)
		default:
			if strings.HasPrefix(key, "x-forwarded-") {
				delete(r.Out.Header, header)
			}
		}
	}
	// Connection-nominated headers have already been removed by ReverseProxy.
	r.SetXForwarded()
	r.Out.Header.Set("X-Forwarded-Proto", "https")
}

func repairCookies(res *http.Response) error {
	cookies := res.Header.Values("Set-Cookie")
	loginCookie := false
	for i, line := range cookies {
		pair, attrs, _ := strings.Cut(line, ";")
		name, _, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if !ok || name != "magpie_web_3430" {
			continue
		}
		loginCookie = true
		secure := false
		for attr := range strings.SplitSeq(attrs, ";") {
			if strings.EqualFold(strings.TrimSpace(attr), "secure") {
				secure = true
				break
			}
		}
		if !secure {
			cookies[i] += "; Secure"
		}
	}
	r := res.Request
	if loginCookie || strings.HasPrefix(r.URL.Path, "/_magpie/") || r.URL.Query().Has("k") || res.StatusCode == http.StatusUnauthorized {
		res.Header.Set("Referrer-Policy", "no-referrer")
		res.Header.Set("Cache-Control", "no-store")
	}
	return nil
}

func application(ready *readiness, connections *connectionSet) http.Handler {
	return admitProxy(ready, connections, proxyTo(&url.URL{Scheme: "http", Host: "127.0.0.1:3430"}))
}

func admitProxy(ready *readiness, connections *connectionSet, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if healthRoute(r) {
			healthReply(w, r.Method, ready.ready())
			return
		}
		if !connections.admit(ready) {
			healthReply(w, r.Method, false)
			return
		}
		defer connections.finish()
		next.ServeHTTP(w, r)
	})
}

func proxyTo(upstream *url.URL) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite:   func(r *httputil.ProxyRequest) { rewrite(upstream, r) },
		Transport: directTransport(), FlushInterval: -1, ErrorLog: nullLogger, ModifyResponse: repairCookies,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) {
			if r.Context().Err() == nil {
				event("proxy backend failure")
			}
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "bad gateway", http.StatusBadGateway)
		},
	}
}

// Hijacked connections are outside http.Server's ownership. Wrap listener
// connections so completion of the native proxy's copy loops releases them.
type connectionSet struct {
	mu       sync.Mutex
	upgraded map[*trackedConn]struct{}
	active   int
	forced   bool
	changed  chan struct{}
}

type trackedConn struct {
	net.Conn
	owner *connectionSet
}

func (c *trackedConn) Close() error {
	err := c.Conn.Close()
	s := c.owner
	s.mu.Lock()
	if _, present := s.upgraded[c]; present {
		delete(s.upgraded, c)
		s.notify()
	}
	s.mu.Unlock()
	return err
}

func (s *connectionSet) notify() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}
func (s *connectionSet) state(c net.Conn, state http.ConnState) {
	if state != http.StateHijacked {
		return
	}
	t := c.(*trackedConn)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.forced {
		t.Conn.Close()
		return
	}
	if s.upgraded == nil {
		s.upgraded = make(map[*trackedConn]struct{})
	}
	s.upgraded[t] = struct{}{}
	s.notify()
}

// ReverseProxy stays in ServeHTTP through the upgrade copy loops. Count
// admitted work before handing it to the proxy, so net/http's removal from
// its active set cannot race the later StateHijacked callback.
func (s *connectionSet) admit(ready *readiness) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ready.ready() || s.forced {
		return false
	}
	s.active++
	return true
}

func (s *connectionSet) finish() {
	s.mu.Lock()
	s.active--
	if s.active == 0 {
		s.notify()
	}
	s.mu.Unlock()
}

func (s *connectionSet) empty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active == 0 && len(s.upgraded) == 0
}
func (s *connectionSet) force() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forced = true
	for c := range s.upgraded {
		c.Conn.Close()
	}
	clear(s.upgraded)
}

type trackedListener struct {
	net.Listener
	owner *connectionSet
}

func (l trackedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &trackedConn{Conn: c, owner: l.owner}, nil
}
