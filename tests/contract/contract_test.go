//go:build integration

package contract

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDerivativeContract(t *testing.T) {
	h := newLab(t)
	v := h.volume(t)
	fixture := h.launchFixture(t)
	a := h.start(t, v, options{key: &webKeyInput})
	a.ready(t) // A fresh volume must work before failures are meaningful.
	t.Run("L1 runtime identity and L3 readiness", func(t *testing.T) {
		assertRuntime(t, a, fixture)
		assertHealth(t, a)
	})
	if t.Failed() {
		return
	}

	var oldCookie *http.Cookie
	t.Run("L4 native admin and gateway boundaries", func(t *testing.T) {
		oldCookie = assertAdmin(t, a)
		installProvider(t, a, "contract", providerKey)
		installProvider(t, a, "contract-wrong", wrongProvider)
		installGatewayKey(t, a, "Contract", gatewayKey, false)
		start := events(t, fixture)
		deniedChat(t, a, "sharing off", gatewayKey, nil)
		if events(t, fixture) != start {
			t.Fatal("sharing-off request reached provider")
		}
		a.fixtureCLI(t, "enable fixture sharing", "", "lan", "on")
		a.shell(t, "sharing keeps loopback binds", bindScript)
		checkJoin(t, a, "", false, 0)
		checkGatewayKeys(t, a, fixture, oldCookie)
	})
	if t.Failed() {
		return
	}

	t.Run("L5 verified provider credential streaming and WebSocket", func(t *testing.T) {
		assertProvider(t, a, "contract", gatewayKey, "plain-positive", "")
		before := events(t, fixture)
		wrong := chat(t, a, "contract-wrong", gatewayKey, "plain-wrong-credential", "", nil)
		if wrong.status < 400 || events(t, fixture).Denied <= before.Denied {
			t.Fatalf("wrong provider credential reached no native denial, HTTP %d", wrong.status)
		}
		stream, reader, cancel := openStream(t, a, "cancel-stream")
		defer stream.Body.Close()
		defer cancel()
		readUntil(t, reader, "fixture-first-chunk")
		if got := events(t, fixture); got.Started <= before.Started || got.Finished != before.Finished {
			t.Fatal("SSE first chunk did not precede fixture completion")
		}
		cancel()
		eventually(t, 4*time.Second, "upstream stream cancellation", func() bool { return events(t, fixture).Canceled > before.Canceled })
		const readOnlyKey = "fixture-gateway-readonly-28677"
		a.h.logValues = append(a.h.logValues, readOnlyKey)
		installGatewayKey(t, a, "Contract read only", readOnlyKey, true)
		a.websocket(t, readOnlyKey, 403)
		ws, input := a.websocket(t, gatewayKey, 101)
		websocketPing(t, ws, input)
		ws.Close()
	})
	if t.Failed() {
		return
	}

	var originalLock []byte
	t.Run("L6 state and L7 lock before mutation", func(t *testing.T) {
		seedFiles(t, a)
		assertProvider(t, a, "contract", gatewayKey, identified, identified)
		assertProvider(t, a, "contract", gatewayKey, unidentified, "")
		assertSessions(t, a, oldCookie)
		assertLockCompetition(t, a)
		originalLock = a.shell(t, "original lock inode", `stat -c '%d:%i' /config/.railway-magpie.lock`)
	})
	if t.Failed() {
		return
	}
	t.Run("L9 logs and malformed requests", func(t *testing.T) { assertLogs(t, a, oldCookie) })
	if t.Failed() {
		return
	}

	t.Run("L7 native SIGTERM admitted drain", func(t *testing.T) {
		res, stream, cancel := openStream(t, a, "drain-stream")
		defer cancel()
		defer res.Body.Close()
		readUntil(t, stream, "fixture-first-chunk")
		wait := make(chan error, 1)
		go func() { _, err := docker(t.Context(), "", "stop", "--time", "30", a.id); wait <- err }()
		a.notReady(t)
		requireDocker(t, "release native drain", "", "exec", fixture, "/provider", "release", "drain-stream")
		readUntil(t, stream, "fixture-final-chunk")
		readUntil(t, stream, "[DONE]")
		if <-wait != nil {
			t.Fatal("native SIGTERM stop failed")
		}
		a.expectExit(t, "0", time.Second)
		if !strings.Contains(a.logs(t), "child shutdown completed") {
			t.Fatal("native drain did not complete cleanly")
		}
	})
	if t.Failed() {
		return
	}

	original := a.id
	a.remove(t)
	if got := h.helper(t, "stopped lock inode", "0:0", configMount(v)+",readonly", "/bin/sh", "", nil, []string{"-ec", `stat -c '%d:%i' /config/.railway-magpie.lock`}); !bytes.Equal(got, originalLock) {
		t.Fatal("supervisor exit replaced the lock inode")
	}
	a = h.start(t, v, options{key: &webKeyInput, port: "9091"})
	a.ready(t)
	if a.id == original {
		t.Fatal("same container was restarted, not replaced")
	}
	t.Run("L6 authenticated replacement", func(t *testing.T) {
		assertPersistence(t, a, oldCookie, webKey)
		assertSessions(t, a, oldCookie)
		checkFiles(t, a)
	})
	if t.Failed() {
		return
	}
	a.stop(t)
	a.remove(t)

	t.Run("L7 fresh-volume and changed-key controls", func(t *testing.T) {
		fresh := h.start(t, h.volume(t), options{key: &webKeyInput})
		fresh.ready(t)
		c := login(t, fresh, webKey, "/", false)
		checkSetting(t, fresh, c, false)
		deniedChat(t, fresh, "fresh volume", gatewayKey, nil)
		fresh.stop(t)
		fresh.remove(t)

		rotated := h.start(t, v, options{key: &rotatedWebKeyInput})
		rotated.ready(t)
		status(t, "old key rejected", form(t, rotated, webKey, "/"), 401)
		status(t, "old cookie rejected", rotated.request(t, "GET", "/api/settings", "", headers("", oldCookie, "")), 401)
		assertPersistence(t, rotated, nil, newWebKey)
		checkFiles(t, rotated)
		// SIGINT is an idle, non-draining native stop (D11).
		requireDocker(t, "request idle SIGINT", "", "kill", "--signal", "INT", rotated.id)
		rotated.expectExit(t, "0", 27*time.Second)
		if !strings.Contains(rotated.logs(t), "child shutdown completed") {
			t.Fatal("idle SIGINT was not orderly")
		}
		t.Run("L8 isolated full-volume archive restore", func(t *testing.T) {
			before := volumeHash(t, h, v)
			restored := h.archive(t, rotated)
			rotated.remove(t)
			if before != volumeHash(t, h, restored) || before != volumeHash(t, h, v) {
				t.Fatal("archive changed the source or lost bytes, modes, links or owners")
			}
			h.requireHookRecovery(t, restored, "saved update hook already absent", false)
			missing := h.start(t, restored, options{})
			assertClosed(t, missing, "web key missing or invalid")
			missing.remove(t)
			r := h.start(t, restored, options{key: &webKeyInput})
			r.ready(t)
			assertPersistence(t, r, oldCookie, webKey)
			checkFiles(t, r)
			assertSessions(t, r, oldCookie)
			r.stop(t)
			r.remove(t)
			if before != volumeHash(t, h, v) {
				t.Fatal("isolated restore modified the original volume")
			}
		})
	})
	if t.Failed() {
		return
	}

	t.Run("L7 forced deadline and no orphan proxy", func(t *testing.T) { assertForced(t, h, v, fixture, oldCookie) })
	if t.Failed() {
		return
	}
	t.Run("L4 native opt-in recovery", func(t *testing.T) { assertPrivateRecovery(t, h, v, fixture, oldCookie) })
}

var webKeyInput, rotatedWebKeyInput = webKey, newWebKey

const bindScript = `awk '$4=="0A" && $2 ~ /:(0D61|0D66)$/ {if ($2=="0100007F:0D61") g++; else if ($2=="0100007F:0D66") w++; else bad++} END {exit !(g==1 && w==1 && !bad)}' /proc/net/tcp /proc/net/tcp6`
const childScript = `children=$(cat /proc/1/task/*/children); set -- $children; test "$#" = 1; printf '%s\n' "$1"`

func childPID(t *testing.T, a *app) string {
	t.Helper()
	pid := strings.TrimSpace(string(a.shell(t, "supervised child PID", childScript)))
	if n, err := strconv.Atoi(pid); err != nil || n <= 1 {
		t.Fatal("invalid supervised child PID")
	}
	return pid
}

func assertRuntime(t *testing.T, a *app, fixture string) {
	t.Helper()
	pid := childPID(t, a)
	if got := strings.TrimSpace(string(requireDocker(t, "PID 1 configured executable", "", "inspect", "--format", "{{.Path}} {{len .Args}}", a.id))); got != "/usr/local/bin/railway-magpie 0" {
		t.Fatal("container does not execute the wrapper directly")
	}
	a.shellUID(t, "65532:65532", "actual PID 1 command and direct child executable", `test "$(tr -d '\000' </proc/1/cmdline)" = /usr/local/bin/railway-magpie; test "$(readlink /proc/"$1"/exe)" = /magpie`, pid)
	a.shell(t, "runtime real/effective/saved credentials, capabilities and tools", `for p in 1 "$1"; do awk '
		$1=="Uid:"||$1=="Gid:" {if ($2!=65532||$3!=65532||$4!=65532||$5!=65532) exit 2; ids++}
		$1=="Groups:" {if (NF!=1) exit 3; groups++}
		$1~/^Cap(Inh|Prm|Eff|Amb):$/ {if ($2!="0000000000000000") exit 4; caps++}
		$1=="NoNewPrivs:" {if ($2!=1) exit 5; nnp++}
		END {if (ids!=2||groups!=1||caps!=4||nnp!=1) exit 6}' "/proc/$p/status"; done
		test "$(stat -c '%u:%g %a' /config)" = '0:65532 1770'
		test "$(stat -c '%u:%g %a' /config/.railway-magpie.lock)" = '0:65532 640'
		for dir in magpie home cache data state; do test "$(stat -c '%u:%g %a' /config/$dir)" = '65532:65532 700'; done
		for tool in node npm npx uv uvx python3 curl tar; do command -v "$tool" >/dev/null; done`, pid)
	if got := strings.TrimSpace(string(requireDocker(t, "private PID mode", "", "inspect", "--format", "{{.HostConfig.PidMode}}", a.id))); got != "" && got != "private" {
		t.Fatal("wrapper lacks private PID namespace")
	}
	a.shell(t, "internal loopback listeners", bindScript)
	ip := strings.TrimSpace(string(requireDocker(t, "application bridge address", "", "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", a.id)))
	if net.ParseIP(ip) == nil {
		t.Fatal("application bridge address missing")
	}
	for _, p := range []string{"3425", "3430"} {
		requireDocker(t, "peer cannot dial backend", "", "exec", fixture, "/provider", "assert-closed", net.JoinHostPort(ip, p))
	}
	raw := requireDocker(t, "direct gateway PID", "", "exec", "--user", "65532:65532", a.id, "curl", "--noproxy", "*", "-sf", "--max-time", "2", "http://127.0.0.1:3425/")
	var gateway struct {
		Name     string
		PID      int
		Draining bool
	}
	if json.Unmarshal(raw, &gateway) != nil || gateway.Name != "magpie" || strconv.Itoa(gateway.PID) != pid || gateway.Draining {
		t.Fatal("direct gateway is not the supervised child")
	}
	// Verify the baked health helper under an observed process, stalling its HTTP peer.
	assertHealthCredentials(t, a)
}

func assertHealth(t *testing.T, a *app) {
	t.Helper()
	for _, row := range []struct {
		method, target string
		want           int
	}{{"GET", "/healthz", 200}, {"HEAD", "/healthz", 200}, {"GET", "/healthz?", 401}, {"GET", "/healthz?x=1", 401}, {"GET", "/healthzz", 401}, {"GET", "/healthz/", 401}, {"GET", "/%68ealthz", 401}, {"POST", "/healthz", 401}, {"GET", "http://different.invalid/healthz", 401}} {
		r := rawHTTP(t, a.addr, row.method, row.target, "healthcheck.railway.app", "")
		status(t, "literal health target", r, row.want)
		if row.want == 200 && (r.h.Get("Cache-Control") != "no-store" || row.method == "GET" && string(r.body) != "ok\n" || row.method == "HEAD" && len(r.body) != 0 || len(r.cookies) != 0) {
			t.Fatal("health response has wrong framing or leaked upstream data")
		}
	}
}

func rawHTTP(t *testing.T, addr, method, path, host, extra string) response {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal("raw HTTP dial failed")
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(4 * time.Second))
	if _, err = fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n%s\r\n", method, path, host, extra); err != nil {
		t.Fatal("raw HTTP write failed")
	}
	r, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: method})
	if err != nil {
		t.Fatal("raw HTTP response failed")
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		t.Fatal("raw HTTP read failed")
	}
	return response{r.StatusCode, b, r.Header, r.Cookies()}
}

func form(t *testing.T, a *app, key, back string) response {
	t.Helper()
	h := headers(a.endpoint.URL, nil, "")
	h.Set("Content-Type", "application/x-www-form-urlencoded")
	return a.request(t, "POST", "/_magpie/sign-in", url.Values{"key": {key}, "back": {back}}.Encode(), h)
}

func login(t *testing.T, a *app, key, location string, query bool) *http.Cookie {
	t.Helper()
	var r response
	if query {
		r = a.request(t, "GET", "/?k="+url.QueryEscape(key), "", nil)
	} else {
		r = form(t, a, key, location)
	}
	status(t, "native sign-in exchange", r, 303)
	if r.h.Get("Location") != location || r.h.Get("Cache-Control") != "no-store" || r.h.Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("sign-in metadata is incorrect")
	}
	for _, c := range r.cookies {
		if c.Name != "magpie_web_3430" {
			continue
		}
		if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge <= 0 || c.Value == "" {
			t.Fatal("native login cookie attributes not preserved/secured")
		}
		requireContains(t, "native cookie unknown attribute", []byte(strings.Join(r.h.Values("Set-Cookie"), "\n")), "Priority=High")
		a.h.logValues = append(a.h.logValues, c.Value)
		return c
	}
	t.Fatal("native login cookie missing")
	return nil
}

func setJSON(a *app, t *testing.T, path, body string, c *http.Cookie) response {
	t.Helper()
	h := headers(a.endpoint.URL, c, "")
	h.Set("Content-Type", "application/json")
	return a.request(t, "POST", path, body, h)
}

func assertAdmin(t *testing.T, a *app) *http.Cookie {
	t.Helper()
	h := make(http.Header)
	h.Set("Accept", "text/html")
	r := a.request(t, "GET", "/", "", h)
	status(t, "native browser challenge", r, 401)
	for _, part := range []string{`method="post"`, `action="/_magpie/sign-in"`, `type="password"`, `name="key"`, `type="hidden"`, `name="back"`} {
		requireContains(t, "native sign-in HTML", r.body, part)
	}
	if len(r.cookies) != 0 || bytes.Contains(r.body, []byte(webKey)) {
		t.Fatal("anonymous sign-in leaked credentials")
	}
	status(t, "wrong form key", form(t, a, wrongGateway, "/"), 401)
	for _, back := range []string{"https://outside.invalid/", "//outside.invalid/"} {
		r := form(t, a, webKey, back)
		status(t, "unsafe return path", r, 303)
		if r.h.Get("Location") != "/" {
			t.Fatal("unsafe sign-in return path accepted")
		}
	}
	queryCookie := login(t, a, webKey, "/", true)
	checkSetting(t, a, queryCookie, false)
	c := login(t, a, webKey, "/", false)
	status(t, "wrong cookie", a.request(t, "GET", "/api/settings", "", headers("", &http.Cookie{Name: c.Name, Value: wrongGateway}, "")), 401)
	cross := headers("https://outside.invalid", c, "")
	cross.Set("Content-Type", "application/json")
	cross.Set("Sec-Fetch-Site", "cross-site")
	status(t, "cross-origin settings mutation", a.request(t, "POST", "/api/settings/search-count", `{"n":17}`, cross), 403)
	checkSetting(t, a, c, false)
	spoof := rawHTTP(t, a.addr, "GET", "/api/settings", "outside.invalid", "Forwarded: for=127.0.0.1;host=localhost\r\nX-Forwarded-For: 127.0.0.1\r\nX-Forwarded-Host: localhost\r\nTailscale-User-Login: owner@example.invalid\r\n")
	status(t, "forged forwarding or Host no admin bypass", spoof, 401)
	status(t, "authenticated saved mutation", setJSON(a, t, "/api/settings/search-count", `{"n":17}`, c), 200)
	checkSetting(t, a, c, true)
	return c
}

func checkSetting(t *testing.T, a *app, c *http.Cookie, saved bool) {
	t.Helper()
	r := a.request(t, "GET", "/api/settings", "", headers("", c, ""))
	status(t, "authenticated settings read", r, 200)
	var data struct {
		SearchCount int `json:"searchCount"`
	}
	if json.Unmarshal(r.body, &data) != nil || (data.SearchCount == settingsCount) != saved {
		t.Fatal("saved settings read did not match expected value")
	}
}

func installProvider(t *testing.T, a *app, id, key string) {
	t.Helper()
	a.fixtureCLI(t, "native provider add", "", "provider", "add", "Fixture-"+id, "id="+id, "url=http://provider.local:8081/v1", "models=contract-model", "list=off", "errors=pass", "patience=off")
	a.fixtureCLI(t, "native provider credential add", key+"\n", "provider", "keys", id, "add", "-")
}

func installGatewayKey(t *testing.T, a *app, name, key string, readOnly bool) {
	t.Helper()
	args := []string{"gateway-key", "add", name, "--key", "-"}
	if readOnly {
		args = append(args, "--read-only")
	}
	a.fixtureCLI(t, "native gateway key add", key+"\n", args...)
}

func chatBody(provider, message string, stream bool) string {
	return fmt.Sprintf(`{"model":%q,"stream":%t,"messages":[{"role":"user","content":%q}]}`, provider+"/contract-model", stream, message)
}

func chat(t *testing.T, a *app, provider, key, message, session string, c *http.Cookie) response {
	t.Helper()
	h := headers("", c, key)
	h.Set("Content-Type", "application/json")
	if message == identified || message == unidentified {
		h.Set("User-Agent", "opencode/0.0.0")
	}
	if session != "" {
		h.Set("X-Magpie-Session", session)
	}
	return a.request(t, "POST", "/v1/chat/completions", chatBody(provider, message, false), h)
}

func deniedChat(t *testing.T, a *app, label, key string, c *http.Cookie) {
	t.Helper()
	r := chat(t, a, "contract", key, requestSecret, "", c)
	if r.status != 401 && r.status != 403 {
		t.Fatalf("%s: gateway denial HTTP %d", label, r.status)
	}
}

func assertProvider(t *testing.T, a *app, provider, key, marker, session string) {
	t.Helper()
	r := chat(t, a, provider, key, marker, session, nil)
	status(t, "credential-checking provider", r, 200)
	var data struct {
		Choices []struct{ Message struct{ Content string } }
		Usage   struct {
			Input  int `json:"prompt_tokens"`
			Output int `json:"completion_tokens"`
			Total  int `json:"total_tokens"`
		}
	}
	if json.Unmarshal(r.body, &data) != nil || len(data.Choices) != 1 || data.Choices[0].Message.Content != "fixture-authenticated-answer" || data.Usage.Input != 17 || data.Usage.Output != 9 || data.Usage.Total != 26 {
		t.Fatal("upstream response or usage did not match the live fixture")
	}
}

func gatewayID(t *testing.T, a *app, c *http.Cookie, name string) string {
	t.Helper()
	r := a.request(t, "GET", "/api/caller-keys", "", headers("", c, ""))
	status(t, "native gateway keys list", r, 200)
	var data struct{ Keys []struct{ ID, Name string } }
	if json.Unmarshal(r.body, &data) != nil {
		t.Fatal("native gateway keys list invalid")
	}
	for _, k := range data.Keys {
		if k.Name == name && k.ID != "" {
			return k.ID
		}
	}
	t.Fatal("gateway key not found")
	return ""
}

func checkGatewayKeys(t *testing.T, a *app, fixture string, c *http.Cookie) {
	t.Helper()
	before := events(t, fixture)
	deniedChat(t, a, "missing gateway key", "", nil)
	deniedChat(t, a, "wrong gateway key", wrongGateway, nil)
	deniedChat(t, a, "web cookie cannot authenticate gateway", "", c)
	const disabled = "fixture-gateway-disabled-2104"
	a.h.logValues = append(a.h.logValues, disabled)
	installGatewayKey(t, a, "Disposable disabled key", disabled, false)
	id := gatewayID(t, a, c, "Disposable disabled key")
	body := fmt.Sprintf(`{"key":%q}`, id)
	status(t, "disable disposable key", setJSON(a, t, "/api/caller-keys/off-key", body, c), 200)
	deniedChat(t, a, "disabled key", disabled, nil)
	status(t, "remove disposable key", setJSON(a, t, "/api/caller-keys/remove-key", body, c), 200)
	deniedChat(t, a, "removed key", disabled, nil)
	if events(t, fixture) != before {
		t.Fatal("denied gateway request reached provider")
	}
	assertProvider(t, a, "contract", gatewayKey, "sharing-on-positive", "")
	if events(t, fixture).Accepted <= before.Accepted {
		t.Fatal("authenticated gateway traffic did not reach provider")
	}
}

func checkJoin(t *testing.T, a *app, password string, open bool, want int) string {
	t.Helper()
	status(t, "native public join page", a.request(t, "GET", "/join", "", nil), 200)
	r := a.request(t, "GET", "/v1/magpie/join", "", nil)
	status(t, "native join policy read", r, 200)
	var policy struct{ Open bool }
	if json.Unmarshal(r.body, &policy) != nil || policy.Open != open {
		t.Fatal("join policy not expected")
	}
	if !open {
		want = 404
	}
	j := setJSON(a, t, "/v1/magpie/join", fmt.Sprintf(`{"name":"Imported test join","password":%q}`, password), nil)
	status(t, "native password issuance", j, want)
	var key struct{ Key string }
	if json.Unmarshal(j.body, &key) != nil || (key.Key != "") != (want == 201) {
		t.Fatal("native password issuance returned the wrong credential state")
	}
	if key.Key != "" {
		a.h.logValues = append(a.h.logValues, key.Key)
	}
	return key.Key
}

func openStream(t *testing.T, a *app, marker string) (*http.Response, *bufio.Reader, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 33*time.Second)
	h := headers("", nil, gatewayKey)
	h.Set("Content-Type", "application/json")
	r, err := a.raw(t, ctx, "POST", "/v1/chat/completions", chatBody("contract", marker, true), h)
	if err != nil {
		cancel()
		t.Fatal("SSE request failed")
	}
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/event-stream") {
		r.Body.Close()
		cancel()
		t.Fatalf("SSE upstream status %d", r.StatusCode)
	}
	return r, bufio.NewReader(r.Body), cancel
}

func readUntil(t *testing.T, r *bufio.Reader, value string) {
	t.Helper()
	for range 50 {
		line, err := r.ReadString('\n')
		if strings.Contains(line, value) {
			return
		}
		if err != nil {
			t.Fatal("SSE ended before the expected event")
		}
	}
	t.Fatal("expected SSE event missing")
}

func seedFiles(t *testing.T, a *app) {
	t.Helper()
	// Synthetic files only; this foreground fixture exits before any stop.
	a.shell(t, "representative mounted HOME/project/session/XDG state", `umask 077
	mkdir -p /config/home/project /config/home/.claude/projects/contract
	printf 'synthetic-home\n' >/config/home/.agent-contract
	printf '#!/bin/sh\nexit 0\n' >/config/home/project/run.sh
	chmod 751 /config/home/project/run.sh
	ln -s ./run.sh /config/home/project/link
	printf 'synthetic-native-session\n' >/config/home/.claude/projects/contract/contract.jsonl
	for dir in cache data state; do printf 'synthetic-%s\n' "$dir" >"/config/$dir/contract"; done
	chown -R 65532:65532 /config/home/project /config/home/.claude
	chown 65532:65532 /config/home/.agent-contract /config/cache/contract /config/data/contract /config/state/contract
	printf 'unmanaged-root-owned\n' >/config/home/external-project-inode
	chmod 651 /config/home/external-project-inode`)
}

func checkFiles(t *testing.T, a *app) {
	t.Helper()
	a.shell(t, "durable mounted content, ownership, modes and links", `test "$(cat /config/home/.agent-contract)" = synthetic-home
	test "$(stat -c '%u:%g %a' /config/home/project/run.sh)" = '65532:65532 751'
	test "$(cat /config/home/project/run.sh)" = "$(printf '#!/bin/sh\nexit 0')"
	test "$(readlink /config/home/project/link)" = ./run.sh
	test "$(cat /config/home/.claude/projects/contract/contract.jsonl)" = synthetic-native-session
	for dir in cache data state; do test "$(cat /config/$dir/contract)" = "synthetic-$dir"; done
	test "$(stat -c '%u:%g %a' /config/home/external-project-inode)" = '0:0 651'
	test "$(cat /config/home/external-project-inode)" = unmanaged-root-owned`)
}

func assertSessions(t *testing.T, a *app, c *http.Cookie) {
	t.Helper()
	eventually(t, 5*time.Second, "persistent usage and identified session", func() bool {
		h := headers("", c, "")
		usage := a.request(t, "GET", "/api/usage/requests?period=7d&limit=100", "", h)
		status(t, "usage ledger", usage, 200)
		session := a.request(t, "GET", "/api/sessions", "", h)
		status(t, "session projection", session, 200)
		var ledger struct {
			Rows []struct {
				Agent, Provider, Model, Session string
				Status                          int
				Input                           int `json:"in"`
				Output                          int `json:"out"`
			}
		}
		var projection struct {
			Sessions []struct {
				Agent, ID string
				Gateway   bool
			}
		}
		if json.Unmarshal(usage.body, &ledger) != nil || json.Unmarshal(session.body, &projection) != nil {
			t.Fatal("invalid usage or session projection")
		}
		seenID, seenPlain, gatewaySessions := 0, 0, 0
		for _, row := range ledger.Rows {
			if row.Agent != "opencode" || row.Provider != "contract" || row.Model != "contract-model" || row.Status != 200 || row.Input != 17 || row.Output != 9 {
				continue
			}
			switch {
			case strings.HasSuffix(row.Session, identified):
				seenID++
			case row.Session == "":
				seenPlain++
			default:
				t.Fatal("unidentified usage acquired a synthetic session")
			}
		}
		for _, row := range projection.Sessions {
			if row.Agent != "opencode" || !row.Gateway {
				continue
			}
			if !strings.HasSuffix(row.ID, identified) {
				t.Fatal("unidentified call created a projected session")
			}
			gatewaySessions++
		}
		return seenID == 1 && seenPlain == 1 && gatewaySessions == 1
	})
}

func assertPersistence(t *testing.T, a *app, c *http.Cookie, key string) {
	t.Helper()
	if c != nil {
		checkSetting(t, a, c, true)
	}
	checkSetting(t, a, login(t, a, key, "/", false), true)
	assertProvider(t, a, "contract", gatewayKey, "persisted-provider", "")
}

func assertLockCompetition(t *testing.T, a *app) {
	t.Helper()
	const snap = `stat -c '%d:%i %u:%g %a' /config/.railway-magpie.lock /config/home; sha256sum /config/home/.agent-contract`
	a.shell(t, "make potential loser metadata mutation observable", `chmod 710 /config/home`)
	before := a.shell(t, "lock inode, directory metadata and bytes before competitor", snap)
	other := a.h.start(t, a.volume, options{key: &webKeyInput})
	assertClosed(t, other, "volume lock unavailable")
	other.remove(t)
	if !bytes.Equal(before, a.shell(t, "lock inode, directory metadata and bytes after competitor", snap)) {
		t.Fatal("losing writer mutated the volume")
	}
	a.shell(t, "restore managed directory mode", `chmod 700 /config/home`)
	pid := childPID(t, a)
	a.shellUID(t, "65532:65532", "retain both locks without passing their descriptors to Magpie", `exec 3</config 4</config/.railway-magpie.lock
	for fd in 3 4; do
	  status=0; flock -E 42 -xn "$fd" || status=$?; test "$status" = 42
	  id=$(stat -Lc '%d:%i' "/proc/self/fd/$fd")
	  test -r /proc/"$1"/fd && test -x /proc/"$1"/fd
	  for f in /proc/"$1"/fd/*; do test "$(stat -Lc '%d:%i' "$f" 2>/dev/null || :)" != "$id"; done
	done`, pid)
	assertProvider(t, a, "contract", gatewayKey, "lock-winner-usable", "")
}

func volumeHash(t *testing.T, h *lab, v string) string {
	t.Helper()
	b := h.helper(t, "read-only volume digest", "0:0", configMount(v)+",readonly", "/bin/sh", "", nil, []string{"-ec", `tar --sort=name --numeric-owner -cpf - -C /config . | sha256sum`})
	if len(strings.Fields(string(b))) != 2 {
		t.Fatal("volume digest failed")
	}
	return string(b)
}

func assertLogs(t *testing.T, a *app, c *http.Cookie) {
	t.Helper()
	status(t, "malformed sign-in body", a.request(t, "POST", "/_magpie/sign-in", strings.Repeat(requestSecret, 300), http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}), 401)
	status(t, "malformed HTTP header", rawHTTP(t, a.addr, "GET", "/api/settings", "localhost", "Malformed Header: "+requestSecret+"\r\n"), 400)
	status(t, "oversized HTTP header", rawHTTP(t, a.addr, "GET", "/", "localhost", "X-Too-Large: "+strings.Repeat(requestSecret, 1600)+"\r\n"), 431)
	status(t, "backend-error path", rawHTTP(t, a.addr, "GET", "/", "localhost", "Connection: Upgrade\r\nUpgrade: web\tsocket\r\nX-Sentinel: "+requestSecret+"\r\n"), 502)
	a.request(t, "GET", "/?code="+url.QueryEscape(callbackSecret), "", nil)
	deniedChat(t, a, "wrong gateway sentinel", wrongGateway, c)
	a.logs(t)
}

func assertPrivateRecovery(t *testing.T, h *lab, v, fixture string, c *http.Cookie) {
	t.Helper()
	a := h.start(t, v, options{key: &webKeyInput})
	a.ready(t)
	status(t, "private join opt-in", setJSON(a, t, "/api/settings/join", fmt.Sprintf(`{"password":%q}`, joinPassword), c), 200)
	a.stop(t)
	a.remove(t)
	b := h.start(t, v, options{key: &webKeyInput})
	b.ready(t)
	checkJoin(t, b, "", true, 401)
	issued := checkJoin(t, b, joinPassword, true, 201)
	status(t, "private join opt-out", setJSON(b, t, "/api/settings/join", `{"password":""}`, c), 200)
	checkJoin(t, b, joinPassword, false, 0)
	assertProvider(t, b, "contract", issued, "join-issued-key-retained", "")
	b.stop(t)
	b.remove(t)

	h.offline(t, v, "seed native client certificate opt-in", "", "mtls", "on")
	locked := h.start(t, v, options{key: &webKeyInput})
	locked.ready(t)
	h.offline(t, v, "a live competing writer", "Volume lock unavailable.", "mtls", "off")
	for _, r := range []response{locked.request(t, "GET", "/api/settings", "", headers("", c, "")), chat(t, locked, "contract", gatewayKey, "mtls-denial", "", nil)} {
		if r.status < 400 {
			t.Fatal("client certificate opt-in did not deny HTTP backhaul")
		}
	}
	locked.stop(t)
	h.offline(t, v, "private native mtls recovery", "", "mtls", "off")
	const hook = "http://provider.local:8081/contract-hook"
	const hookToken = "fixture-update-hook-token-47439"
	const wide = `"wallpaper" : 9007199254740993`
	const nested = `"contractUnrelated": {"updateHook" : "nested", "n" : 9007199254740993}`
	h.logValues = append(h.logValues, hook, hookToken)
	saved := bytes.TrimSpace(h.seed(t, v, "read stopped native settings privately", `cat /config/magpie/settings.json`, ""))
	var native map[string]json.RawMessage
	if json.Unmarshal(saved, &native) != nil || len(native) == 0 {
		t.Fatal("no saved settings for imported hook fixture")
	}
	for _, k := range []string{"wallpaper", "updateHook", "updateHookToken", "contractUnrelated"} {
		if _, ok := native[k]; ok {
			t.Fatal("existing settings conflict with injected synthetic import fixture")
		}
	}
	// Seed a fixture import only. The offline helper is the only writer during recovery.
	imported := string(saved[:len(saved)-1]) + `,` + wide + `,` + nested + `,"update\u0048ook":` + strconv.Quote(hook) + `,"updateHookToken":` + strconv.Quote(hookToken) + `}`
	h.seed(t, v, "seed hooked settings privately", `umask 077; cat >/config/magpie/settings.json; chmod 640 /config/magpie/settings.json`, imported)
	h.archive(t, locked)
	locked.remove(t)
	readBackup := func() []byte {
		return h.seed(t, v, "preserved hook-free fallback", `stat -c '%d:%i %u:%g %a' /config/magpie/settings.json.bak; sha256sum /config/magpie/settings.json.bak`, "")
	}
	backup := readBackup()
	h.requireHookRecovery(t, v, "saved update hook removed", false)
	if !bytes.Equal(backup, readBackup()) {
		t.Fatal("offline recovery modified the safe fallback")
	}
	check := h.seed(t, v, "verify primary metadata and exact unaffected raw values",
		`test "$(stat -c '%u:%g %a' /config/magpie/settings.json)" = '65532:65532 640'; cat /config/magpie/settings.json`, "")
	for _, marker := range []string{wide, nested} {
		requireContains(t, "unrelated raw member preserved", check, marker)
	}
	if bytes.Contains(check, []byte(hook)) || bytes.Contains(check, []byte(hookToken)) {
		t.Fatal("offline recovery retained an effective hook")
	}
	unchanged := hookVolumeStamp(t, h, v)
	h.requireHookRecovery(t, v, "saved update hook already absent", false)
	if !bytes.Equal(unchanged, hookVolumeStamp(t, h, v)) {
		t.Fatal("already-clean primary or fallback was rewritten")
	}
	base := events(t, fixture)
	recovered := h.start(t, v, options{key: &webKeyInput, extra: []string{"-e", "MAGPIE_UPDATE_HOOK=" + hook, "-e", "MAGPIE_UPDATE_HOOK_TOKEN=" + hookToken}})
	recovered.ready(t)
	assertPersistence(t, recovered, c, webKey)
	r := recovered.request(t, "GET", "/api/settings", "", headers("", c, ""))
	var settings struct {
		UpdateHookHost                    string
		UpdateHookTokenSet, UpdateHookEnv bool
	}
	if r.status != 200 || json.Unmarshal(r.body, &settings) != nil || settings.UpdateHookHost != "" || settings.UpdateHookTokenSet || settings.UpdateHookEnv {
		t.Fatal("restart exposed a saved or environment hook indicator")
	}
	if after := events(t, fixture); after.Accepted <= base.Accepted || after.HookCalls != base.HookCalls || after.HookCalls != 0 {
		t.Fatal("private recovery failed or sent a hook request")
	}
	recovered.stop(t)
	recovered.remove(t)
}

func hookVolumeStamp(t *testing.T, h *lab, v string) []byte {
	t.Helper()
	return h.helper(t, "checked immutable settings/backup witness", "0:0", configMount(v)+",readonly", "/bin/sh", "", nil,
		[]string{"-ec", `cd /config/magpie
		set -- .railway-magpie-settings-*
		test ! -e "$1"
		for f in settings.json settings.json.bak; do
			if test -e "$f"; then stat -c '%i %u:%g %a' "$f"; sha256sum "$f"; fi
		done`})
}

func TestOfflineHookRecoveryRejections(t *testing.T) {
	h := newLab(t)
	fault := filepath.Join(h.dir, "candidate-load-fault")
	// The pinned decoder accepts losslessly copied unrelated values. Force
	// candidate-only native-load failure at the exec boundary, never on a
	// normal application path or in the production validator.
	script := `#!/bin/sh
set -eu
test "$#" = 3
test "$1 $2 $3" = "settings list --json"
test "$HOME" = "$XDG_CONFIG_HOME/home"
fn="$XDG_CONFIG_HOME/magpie/settings.json"
test ! -e "$fn.bak"
grep -qF '"updateHook"' "$fn"
`
	if os.WriteFile(fault, []byte(script), 0600) != nil || os.Chmod(fault, 0755) != nil {
		t.Fatal("cannot create isolated candidate fault fixture")
	}
	for _, tc := range []struct {
		name, primary, backup, event string
		fault                        bool
	}{
		{"Go Unicode-fold alias", `{"updateHoo\u212a":"http://alias.local"}`, `{}`, "ambiguous top-level settings name", false},
		{"escaped duplicate hook", `{"updateHook":"http://first.local","update\u0048ook":"http://second.local"}`, `{}`, "ambiguous top-level settings name", false},
		{"duplicate unrelated Go field", `{"wallpaper":42,"Wallpaper":43,"updateHook":"http://fixture.local"}`, `{}`, "ambiguous top-level settings name", false},
		{"unsafe live fallback", `{"updateHook":"http://fixture.local"}`, `{"updateHookToken":"synthetic-fallback-token"}`, "live settings backup not verified hook-free", false},
		{"typed-invalid original without fallback", `{"searchCount":"invalid","updateHook":"http://fixture.local"}`, `{"searchCount":17}`, "original settings rejected", false},
		{"isolated candidate loader rejection", `{"searchCount":17,"updateHook":"http://fixture.local"}`, `{}`, "replacement settings rejected", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := h.volume(t)
			h.seed(t, v, "prepare owned stopped settings fixture", `umask 077
				chown 0:65532 /config; chmod 1770 /config
				mkdir /config/magpie; chown 65532:65532 /config/magpie
				cat >/config/magpie/settings.json; chown 65532:65532 /config/magpie/settings.json`, tc.primary)
			h.seed(t, v, "prepare unchanged backup fixture", `umask 077
				cat >/config/magpie/settings.json.bak; chown 65532:65532 /config/magpie/settings.json.bak`, tc.backup)
			before := hookVolumeStamp(t, h, v)
			var extra []string
			if tc.fault {
				extra = []string{"--mount", "type=bind,source=" + fault + ",target=/magpie,readonly"}
			}
			h.requireHookRecovery(t, v, tc.event, true, extra...)
			if !bytes.Equal(before, hookVolumeStamp(t, h, v)) {
				t.Fatal("rejected hook edit changed the live settings or backup")
			}
		})
	}
}

func assertClosed(t *testing.T, a *app, reason string) {
	t.Helper()
	if a.addr != "" {
		client := &http.Client{Timeout: 180 * time.Millisecond, Transport: &http.Transport{}}
		defer client.CloseIdleConnections()
		r, err := client.Get("http://" + a.addr + "/healthz")
		if err == nil {
			r.Body.Close()
			t.Fatalf("preflight exposed HTTP status %d", r.StatusCode)
		}
	}
	a.expectExit(t, "1", 4*time.Second)
	logs := a.logs(t)
	if !strings.Contains(logs, reason) || strings.Contains(logs, "child started") || strings.Contains(logs, "railway-magpie: ready") {
		t.Fatalf("unexpected fixed startup events: %s", logs)
	}
}

func TestFailClosedContainers(t *testing.T) {
	h := newLab(t)
	for _, tc := range []struct {
		name, key, port, seed, input, reason string
		extra                                []string
		missingKey, missingVolume, custom    bool
	}{
		{name: "missing key", missingKey: true, reason: "web key missing or invalid"},
		{name: "empty key", reason: "web key missing or invalid"},
		{name: "short key", key: "short", reason: "web key missing or invalid"},
		{name: "invalid key", key: "fixture-key-invalid whitespace", reason: "web key missing or invalid"},
		{name: "empty port", key: webKey, extra: []string{"-e", "PORT="}, reason: "public port invalid"},
		{name: "malformed port", key: webKey, extra: []string{"-e", "PORT=not-a-port"}, reason: "public port invalid"},
		{name: "gateway port", key: webKey, port: "3425", reason: "public port invalid"},
		{name: "web port", key: webKey, port: "3430", reason: "public port invalid"},
		{name: "missing metadata anonymous volume", key: webKey, missingVolume: true, reason: "required writable /config volume unavailable"},
		{name: "wrong path metadata", key: webKey, extra: []string{"-e", "RAILWAY_VOLUME_MOUNT_PATH=/wrong"}, reason: "required writable /config volume unavailable"},
		{name: "empty name metadata", key: webKey, extra: []string{"-e", "RAILWAY_VOLUME_NAME="}, reason: "required writable /config volume unavailable"},
		{name: "read only volume", key: webKey, custom: true, reason: "required writable /config volume unavailable"},
		{name: "tmpfs volume", key: webKey, custom: true, extra: []string{"--tmpfs", "/config:rw"}, reason: "required writable /config volume unavailable"},
		{name: "symlink managed root", key: webKey, seed: `rmdir /config/home; ln -s /tmp /config/home`, reason: "invalid managed directory"},
		{name: "non-directory managed root", key: webKey, seed: `rmdir /config/state; touch /config/state`, reason: "invalid managed directory"},
		{name: "symlink lock", key: webKey, seed: `ln -s /tmp/nope /config/.railway-magpie.lock`, reason: "volume lock unavailable"},
		{name: "fifo lock", key: webKey, seed: `mkfifo /config/.railway-magpie.lock`, reason: "volume lock unavailable"},
		{name: "symlink primary", key: webKey, seed: `mkdir /config/magpie; ln -s /etc/passwd /config/magpie/settings.json`, reason: "invalid core store"},
		{name: "fifo primary", key: webKey, seed: `mkdir /config/magpie; mkfifo /config/magpie/providers.json`, reason: "invalid core store"},
		{name: "final uid write fails", key: webKey, extra: []string{"--ulimit", "fsize=0:0"}, reason: "managed directory not writable"},
		{name: "credential drop denied", key: webKey, extra: []string{"--cap-drop", "SETGID"}, seed: `chown 0:65532 /config; chmod 1770 /config; for dir in magpie home cache data state; do mkdir -p "/config/$dir"; chown 65532:65532 "/config/$dir"; chmod 700 "/config/$dir"; done`, reason: "credential verification failed"},
		{name: "unprivileged bootstrap cannot adopt lock descriptors", key: webKey, extra: []string{"--user", "65532:65532", "-e", "_RAILWAY_MAGPIE_LOCK_FD=3"}, reason: "credential verification failed"},
		{name: "missing primary with backup", key: webKey, seed: `mkdir /config/magpie; printf '{}' >/config/magpie/settings.json.bak`, reason: "invalid core store"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := ""
			if !tc.missingVolume {
				v = h.volume(t)
			}
			if tc.seed != "" {
				h.seed(t, v, "negative state seed", tc.seed, tc.input)
			}
			if tc.name == "read only volume" {
				tc.extra = append(tc.extra, "--mount", configMount(v)+",readonly")
			}
			o := options{port: tc.port, extra: tc.extra, customMount: tc.custom}
			if !tc.missingKey {
				o.key = &tc.key
			}
			a := h.start(t, v, o)
			assertClosed(t, a, tc.reason)
		})
	}
	for _, tc := range []struct{ name, store, contents, backup, mode, reason string }{
		{"malformed settings", "settings.json", "{broken-" + requestSecret, "{}", "600", "invalid core store"},
		{"unreadable provider", "providers.json", "{}", "{}", "000", "invalid core store"},
		{"malformed caller keys", "caller-keys.json", "null", "[]", "600", "invalid core store"},
		{"typed invalid settings", "settings.json", `{"searchCount":"` + requestSecret + `"}`, "{}", "600", "native core store validation failed"},
		{"typed invalid providers", "providers.json", `{"providers":"` + providerKey + `"}`, "{}", "600", "native core store validation failed"},
		{"typed invalid caller keys", "caller-keys.json", `[{"id":99,"secret":"` + gatewayKey + `"}]`, "[]", "600", "native core store validation failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := h.volume(t)
			script := fmt.Sprintf(`umask 077; mkdir /config/magpie; cd /config/magpie; cat >%s; chown 65532:65532 %s; chmod %s %s; printf '%%s' '%s' >%s.bak`, tc.store, tc.store, tc.mode, tc.store, tc.backup, tc.store)
			h.seed(t, v, "seed exact invalid primary and valid backup", script, tc.contents)
			snapshot := fmt.Sprintf(`cd /config/magpie; stat -c '%%i %%u %%g %%a' %s %s.bak; sha256sum %s %s.bak`, tc.store, tc.store, tc.store, tc.store)
			before := h.seed(t, v, "read intended invalid data without repair", snapshot, "")
			a := h.start(t, v, options{key: &webKeyInput})
			assertClosed(t, a, tc.reason)
			if !bytes.Equal(before, h.seed(t, v, "compare bytes and primary/backup metadata", snapshot, "")) {
				t.Fatal("invalid primary or backup was modified")
			}
		})
	}
}

func TestLifecycleFailures(t *testing.T) {
	h := newLab(t)
	t.Run("unexpected crash", func(t *testing.T) {
		a := h.start(t, h.volume(t), options{key: &webKeyInput})
		a.ready(t)
		a.shell(t, "kill direct Magpie child", `kill -KILL "$1"`, childPID(t, a))
		a.expectExit(t, "1", 5*time.Second)
		a.notReady(t)
		if !strings.Contains(a.logs(t), "child exited unexpectedly") {
			t.Fatal("unexpected child crash not classified")
		}
	})
	t.Run("three consecutive failed probes", func(t *testing.T) {
		a := h.start(t, h.volume(t), options{key: &webKeyInput})
		a.ready(t)
		a.shell(t, "stall the live direct child", `kill -STOP "$1"`, childPID(t, a))
		a.notReady(t)
		a.expectExit(t, "1", 6*time.Second)
		if !strings.Contains(a.logs(t), "readiness failure limit reached") {
			t.Fatal("probe failure did not terminate the deployment")
		}
	})
	t.Run("unexpected zero", func(t *testing.T) {
		fake := filepath.Join(h.dir, "exit-zero-fault")
		if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
			t.Fatal("fault helper creation failed")
		}
		if err := os.Chmod(fake, 0755); err != nil {
			t.Fatal("fault helper executable mode could not be set")
		}
		a := h.start(t, h.volume(t), options{key: &webKeyInput, extra: []string{"--mount", "type=bind,source=" + fake + ",target=/magpie,readonly"}})
		a.expectExit(t, "1", 5*time.Second)
		if log := a.logs(t); !strings.Contains(log, "child exited unexpectedly") || strings.Contains(log, "railway-magpie: ready") {
			t.Fatalf("unexpected exit 0 not classified: %s", log)
		}
	})
	fixture := h.launchFixture(t)
	t.Run("public bind failure", func(t *testing.T) {
		a := h.start(t, h.volume(t), options{key: &webKeyInput, port: "8081", network: "container:" + fixture, noPublish: true})
		assertClosed(t, a, "public listener failed")
	})
}

func assertHealthCredentials(t *testing.T, a *app) {
	t.Helper()
	const binary = "/usr/local/bin/railway-magpie"
	baked := strings.TrimSpace(string(requireDocker(t, "image healthcheck", "", "image", "inspect", "--format", "{{join .Config.Healthcheck.Test \" \"}}", a.h.image)))
	if baked != "CMD "+binary+" healthcheck" {
		t.Fatal("baked healthcheck does not query wrapper")
	}
	requireDocker(t, "unprivileged health succeeds", "", "exec", a.id, binary, "healthcheck")
	requireDocker(t, "pause public readiness listener", "", "kill", "--signal", "STOP", a.id)
	defer requireDocker(t, "resume public readiness listener", "", "kill", "--signal", "CONT", a.id)
	a.shell(t, "health helper credentials before its bounded HTTP timeout", binary+` healthcheck &
	pid=$!
	ok=
	for i in $(seq 1 50); do
	  if awk '
	    $1=="Uid:"||$1=="Gid:" {if ($2!=65532||$3!=65532||$4!=65532||$5!=65532) exit 2; ids++}
	    $1=="Groups:" {if (NF!=1) exit 3; groups++}
	    $1~/^Cap(Inh|Prm|Eff|Amb):$/ {if ($2!="0000000000000000") exit 4; caps++}
	    $1=="NoNewPrivs:" {if ($2!=1) exit 5; nnp++}
	    END {if (ids!=2||groups!=1||caps!=4||nnp!=1) exit 6}' "/proc/$pid/status" 2>/dev/null; then ok=1; break; fi
	  sleep 0.01
	done
	test "$ok" = 1
	! wait "$pid"`)
}

func assertForced(t *testing.T, h *lab, v, fixture string, oldCookie *http.Cookie) {
	t.Helper()
	a := h.start(t, v, options{key: &webKeyInput})
	a.ready(t)
	assertPersistence(t, a, oldCookie, webKey)
	before := events(t, fixture)
	ws, wsRead := a.websocket(t, gatewayKey, 101)
	defer ws.Close()
	websocketPing(t, ws, wsRead)
	r, stream, cancel := openStream(t, a, "forced-stream")
	defer cancel()
	defer r.Body.Close()
	readUntil(t, stream, "fixture-first-chunk")
	pid := childPID(t, a)
	// The exec shell exits here. The running witness is deliberately adopted by
	// PID 1, not a foreground container exec process outside its wait tree.
	writer := a.shellUID(t, "65532:65532", "start separate-session adopted writer",
		`setsid /bin/sh -c 'while :; do printf "%s\n" alive >/config/state/f12-heartbeat; sleep 0.1; done' f12-separate-writer </dev/null >/dev/null 2>&1 &
		printf '%s\n' "$!"`)
	a.assertAdoptedWriter(t, strings.TrimSpace(string(writer)))
	var hostPID string
	eventually(t, 2*time.Second, "separate-session descendant", func() bool {
		rows := requireDocker(t, "owned descendant process identity", "", "top", a.id, "-eo", "pid,args")
		for _, row := range strings.Split(string(rows), "\n") {
			parts := strings.Fields(row)
			if len(parts) != 0 && strings.HasSuffix(strings.TrimSpace(row), " f12-separate-writer") {
				hostPID = parts[0]
				return true
			}
		}
		return false
	})
	a.shell(t, "stall native shutdown", `kill -STOP "$1"`, pid)
	start := time.Now()
	requireDocker(t, "request shutdown with stalled child", "", "kill", "--signal", "TERM", a.id)
	a.notReady(t)
	a.shell(t, "old separate-session writer is still active during stop", `test -s /config/state/f12-heartbeat`)
	contender := h.start(t, v, options{key: &webKeyInput})
	assertClosed(t, contender, "volume lock unavailable")
	contender.remove(t)
	a.expectExit(t, "1", 26*time.Second)
	if elapsed := time.Since(start); elapsed < 24*time.Second || elapsed > 27*time.Second {
		t.Fatalf("forced shutdown wall time %s outside 25-second oracle", elapsed.Round(time.Millisecond))
	}
	// Both readers should see transport closure, not our own test deadline.
	if _, err := io.Copy(io.Discard, stream); errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("stream outlived forced shutdown")
	}
	ws.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := wsRead.ReadByte(); err == nil {
		t.Fatal("upgrade outlived forced shutdown")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("upgrade closed only at client deadline")
	}
	eventually(t, 2*time.Second, "forced stop closes provider stream", func() bool {
		return events(t, fixture).Canceled > before.Canceled
	})
	eventually(t, 2*time.Second, "PID namespace teardown", func() bool {
		b, err := os.ReadFile("/proc/" + hostPID + "/cmdline")
		return os.IsNotExist(err) || err == nil && !bytes.Contains(b, []byte("f12-separate-writer"))
	})
	if !strings.Contains(a.logs(t), "shutdown drain budget exhausted") {
		t.Fatal("forced stop did not report budget expiration")
	}
	a.remove(t)
	b := h.start(t, v, options{key: &webKeyInput})
	b.ready(t)
	assertPersistence(t, b, oldCookie, webKey)
	checkFiles(t, b)
	b.stop(t)
}

func TestPreoccupiedGatewayCannotPassReadiness(t *testing.T) {
	h := newLab(t)
	holder := strings.TrimSpace(string(requireDocker(t, "start gateway holder", "", "run", "-d", "--name", h.unique("occupied"), "--network", h.network, "--memory", "48m", "--memory-swap", "48m", "--pids-limit", "32", "-p", "127.0.0.1::8080", h.fixture, "occupied")))
	t.Cleanup(func() { cleanDocker(t, "rm", "-fv", holder) })
	eventually(t, 4*time.Second, "occupied gateway fixture", func() bool {
		_, err := docker(t.Context(), "", "exec", holder, "/provider", "events")
		return err == nil
	})
	a := h.start(t, h.volume(t), options{key: &webKeyInput, network: "container:" + holder, noPublish: true})
	a.addr = strings.TrimSpace(string(requireDocker(t, "occupied namespace published loopback", "", "port", holder, "8080/tcp")))
	if !strings.HasPrefix(a.addr, "127.0.0.1:") {
		t.Fatal("occupied gateway test port not loopback-only")
	}
	a.tls(t)
	eventually(t, 6*time.Second, "gateway PID probe rejects occupied listener", func() bool { return strings.Contains(a.logs(t), "gateway readiness probe failed") })
	status(t, "occupied gateway not ready", a.request(t, "GET", "/healthz", "", nil), 503)
	status(t, "occupied gateway has no fallback proxy", a.request(t, "GET", "/", "", nil), 503)
	if strings.Contains(a.logs(t), "railway-magpie: ready") {
		t.Fatal("gateway owned elsewhere became ready")
	}
	a.stop(t)
}
