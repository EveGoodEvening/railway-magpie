package runtime

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHealthLiteral(t *testing.T) {
	r := new(readiness)
	h := application(r, new(connectionSet))
	for _, tc := range []struct {
		method, target string
		health         bool
	}{
		{"GET", "/healthz", true}, {"HEAD", "/healthz", true}, {"POST", "/healthz", false},
		{"GET", "/healthz?", false}, {"GET", "/healthz?a=1", false}, {"GET", "/healthz/", false},
		{"GET", "/healthzz", false}, {"GET", "/%68ealthz", false}, {"GET", "http://healthcheck.railway.app/healthz", false},
	} {
		req := httptest.NewRequest(tc.method, tc.target, nil)
		req.Host = "healthcheck.railway.app"
		if healthRoute(req) != tc.health {
			t.Errorf("wrong health match %s %s", tc.method, tc.target)
		}
		if !tc.health {
			continue
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("not ready response was not isolated")
		}
		r.pass()
		w = httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 || tc.method == "HEAD" && w.Body.Len() != 0 || tc.method == "GET" && w.Body.String() != "ok\n" {
			t.Fatal("wrong readiness wire response")
		}
		r.fail()
	}
}

func TestProbePair(t *testing.T) {
	const challenge = "the key is provisioned. it sent no sign-in cookie"
	const healthy = `{"name":"magpie","pid":42}`
	for _, tc := range []struct {
		name, web, gateway, want string
		webStatus, gateStatus    int
		slow                     bool
	}{
		{"positive", challenge, healthy, "", 401, 200, false},
		{"web code", challenge, healthy, "web readiness probe failed", 200, 200, false},
		{"web challenge", "different auth", healthy, "web readiness probe failed", 401, 200, false},
		{"web redirect", challenge, healthy, "web readiness probe failed", 307, 200, false},
		{"web deadline", challenge, healthy, "web readiness probe failed", 401, 200, true},
		{"wrong name", challenge, `{"name":"other","pid":42}`, "gateway readiness probe failed", 401, 200, false},
		{"wrong pid", challenge, `{"name":"magpie","pid":99}`, "gateway readiness probe failed", 401, 200, false},
		{"missing pid", challenge, `{"name":"magpie"}`, "gateway readiness probe failed", 401, 200, false},
		{"float pid", challenge, `{"name":"magpie","pid":42.0}`, "gateway readiness probe failed", 401, 200, false},
		{"draining flag", challenge, `{"name":"magpie","pid":42,"draining":true}`, "gateway readiness probe failed", 401, 200, false},
		{"draining code", challenge, healthy, "gateway readiness probe failed", 401, 503, false},
		{"oversized", challenge, healthy + strings.Repeat(" ", maxProbeBody), "gateway readiness probe failed", 401, 200, false},
		{"dead gateway", challenge, "", "gateway readiness probe failed", 401, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Error("probe took proxy or redirect")
				w.WriteHeader(500)
			}))
			defer trap.Close()
			for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
				t.Setenv(key, trap.URL)
			}
			check := func(r *http.Request) {
				if r.Method != "GET" || r.URL.RequestURI() != "/" || r.Header.Get("Accept") != "text/plain" || !strings.HasPrefix(r.Host, "127.0.0.1:") {
					t.Error("unexpected probe request")
				}
				for k := range r.Header {
					if k == "Authorization" || k == "Cookie" || strings.Contains(k, "Forwarded") || strings.Contains(k, "Magpie") {
						t.Error("polluted probe")
					}
				}
			}
			w := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				check(r)
				if tc.slow {
					<-r.Context().Done()
					return
				}
				w.Header().Set("Location", trap.URL)
				w.WriteHeader(tc.webStatus)
				io.WriteString(w, tc.web)
			}))
			defer w.Close()
			g := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				check(r)
				w.WriteHeader(tc.gateStatus)
				io.WriteString(w, tc.gateway)
			}))
			defer g.Close()
			if tc.name == "dead gateway" {
				g.Close()
			}
			client := probeClient()
			defer client.CloseIdleConnections()
			if got := probePair(t.Context(), client, w.URL, g.URL, 42); got != tc.want {
				t.Fatalf("probe class %q; want %q", got, tc.want)
			}
		})
	}
}

func TestReadinessExpiresAndStopLatches(t *testing.T) {
	r := new(readiness)
	r.pass()
	if !r.ready() {
		t.Fatal("passing pair not ready")
	}
	if r.readyAt(time.Now().Add(3 * time.Second)) {
		t.Fatal("stale probe kept admission open")
	}
	r.stop()
	r.pass()
	if r.ready() {
		t.Fatal("sample reopened admission after shutdown")
	}
}

func TestLateFirstSampleCannotSatisfyStartup(t *testing.T) {
	r := &readiness{startupDeadline: time.Now().Add(-time.Millisecond)}
	if r.pass() || r.ever.Load() || r.ready() {
		t.Fatal("late first sample turned an expired startup green")
	}
}
