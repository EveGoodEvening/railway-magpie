package runtime

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestDirectProxyPreservesIdentityBoundary(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("proxy dialed an untrusted target")
		w.WriteHeader(500)
	}))
	defer bad.Close()
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		t.Setenv(k, bad.URL)
	}
	identity := []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Forwarded-Port", "X-Forwarded-Unknown", "X-Real-IP", "Cf-Connecting-IP", "True-Client-IP", "Tailscale-User-Login"}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "panel.example" || r.Header.Get("Origin") != "https://panel.example" || r.URL.RequestURI() != "/route%2Fname?x=y" || r.Method != "POST" {
			t.Error("proxy changed application request semantics")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "payload" || r.Header.Get("Cookie") != "test=value" || r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Error("proxy changed application data")
		}
		for _, key := range identity {
			want := map[string]string{"X-Forwarded-For": "192.0.2.10", "X-Forwarded-Proto": "https", "X-Forwarded-Host": "panel.example"}[key]
			if r.Header.Get(key) != want {
				t.Errorf("untrusted or missing %s", key)
			}
		}
		w.WriteHeader(204)
	}))
	defer backend.Close()
	u, err := url.Parse(backend.URL)
	must(t, err)
	req := httptest.NewRequest("POST", bad.URL+"/route%2Fname?x=y", strings.NewReader("payload"))
	req.Host, req.RemoteAddr = "panel.example", "192.0.2.10:12345"
	for _, k := range identity {
		req.Header.Set(k, "forged")
	}
	req.Header.Set("Origin", "https://panel.example")
	req.Header.Set("Cookie", "test=value")
	req.Header.Set("Authorization", "Bearer synthetic")
	w := httptest.NewRecorder()
	proxyTo(u).ServeHTTP(w, req)
	if w.Code != 204 {
		t.Fatalf("proxy response code = %d", w.Code)
	}
}

func TestCookieRepair(t *testing.T) {
	for _, target := range []string{"/_magpie/sign-in", "/?k=secret"} {
		res := &http.Response{StatusCode: 303, Request: httptest.NewRequest("GET", target, nil), Header: make(http.Header)}
		base := "magpie_web_3430=value; Path=/; Max-Age=1234; HttpOnly; SameSite=Lax; Priority=High"
		before := []string{"other=z; HttpOnly", base, base + "; sEcUrE", "magpie_web_34301=untouched"}
		for _, cookie := range before {
			res.Header.Add("Set-Cookie", cookie)
		}
		must(t, repairCookies(res))
		must(t, repairCookies(res))
		before[1] += "; Secure"
		if !slices.Equal(res.Header.Values("Set-Cookie"), before) || res.Header.Get("Referrer-Policy") != "no-referrer" || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("cookie repair changed native attributes or missed privacy headers")
		}
	}
}

func TestProxyBackendTransportError(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	target, err := url.Parse(server.URL)
	must(t, err)
	req := httptest.NewRequest("GET", "/?code=private-transport-sentinel", nil)
	w := httptest.NewRecorder()
	proxyTo(target).ServeHTTP(w, req)
	if w.Code != 502 || w.Body.String() != "bad gateway\n" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("proxy forwarded a backend transport diagnostic")
	}
}
