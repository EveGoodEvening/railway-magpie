//go:build integration

package contract

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	webKey         = "fixture-web-75467f543fe23bf9c87a24bfb4215a95971d44e281433d2b25184377fcac90c0"
	newWebKey      = "fixture-rotated-288bce524829004f647d2cc197af9d3abb3df312c2d4d7ea1dd7"
	gatewayKey     = "fixture-gateway-credential-106143"
	providerKey    = "fixture-provider-credential-9931"
	wrongProvider  = "fixture-provider-wrong-credential-9810"
	wrongGateway   = "fixture-gateway-wrong-credential-1172"
	joinPassword   = "fixture-imported-join-password-79018"
	requestSecret  = "fixture-private-request-body-047714"
	callbackSecret = "fixture-oauth-callback-113287"
	settingsCount  = 17
	identified     = "contract-session-13bf992"
	unidentified   = "contract-without-id-5db9910"
)

var cliEnv = []string{"-e", "HOME=/config/home", "-e", "XDG_CONFIG_HOME=/config", "-e", "XDG_CACHE_HOME=/config/cache", "-e", "XDG_DATA_HOME=/config/data", "-e", "XDG_STATE_HOME=/config/state", "-e", "MAGPIE_ADDR=127.0.0.1:3425", "-e", "MAGPIE_DRAIN=20"}
var normalLimits = []string{"--memory", "768m", "--memory-swap", "768m", "--pids-limit", "128", "-e", "GOMAXPROCS=2"}

func configMount(v string) string { return "type=volume,source=" + v + ",target=/config" }

func docker(ctx context.Context, input string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = strings.NewReader(input)
	// Never print command arguments, captured stderr or stdout: inspect,
	// logs and private native commands can return credentials.
	return cmd.Output()
}

func requireDocker(t *testing.T, label, input string, args ...string) []byte {
	t.Helper()
	b, err := docker(t.Context(), input, args...)
	if err != nil {
		t.Fatalf("Docker %s failed: %T, %v", label, err, err)
	}
	return b
}

func cleanDocker(t *testing.T, args ...string) {
	t.Helper()
	if _, err := docker(context.Background(), "", args...); err != nil {
		t.Errorf("owned Docker cleanup %s failed: %v", args[0], err)
	}
}

type lab struct {
	prefix, image, fixture, network string
	dir                             string
	next                            int
	logValues                       []string
}

func newLab(t *testing.T) *lab {
	t.Helper()
	prefix := fmt.Sprintf("magpie-contract-%x", time.Now().UnixNano())
	h := &lab{prefix: prefix, dir: t.TempDir(), image: os.Getenv("APP_IMAGE"), fixture: os.Getenv("FIXTURE_IMAGE"), network: prefix}
	if h.image == "" {
		h.image = "railway-magpie:local"
	}
	if h.fixture == "" {
		h.fixture = "railway-magpie-fixture:local"
	}
	// Internal bridges disable Docker port publication. A unique bridge
	// without egress masquerading keeps the provider local and still lets
	// Docker publish the application exclusively to host loopback.
	requireDocker(t, "isolated bridge create", "", "network", "create", "--opt", "com.docker.network.bridge.enable_ip_masquerade=false", h.network)
	t.Cleanup(func() { cleanDocker(t, "network", "rm", h.network) })
	return h
}

func (h *lab) unique(label string) string {
	h.next++
	return h.prefix + "-" + label + "-" + strconv.Itoa(h.next)
}

func (h *lab) volume(t *testing.T) string {
	t.Helper()
	v := h.unique("volume")
	requireDocker(t, "volume create", "", "volume", "create", v)
	t.Cleanup(func() { cleanDocker(t, "volume", "rm", v) })
	if got := requireDocker(t, "volume inspect", "", "volume", "inspect", "--format", "{{.Name}}", v); strings.TrimSpace(string(got)) != v {
		t.Fatal("incorrect named volume")
	}
	return v
}

func (h *lab) envFile(t *testing.T, key *string) string {
	t.Helper()
	path := filepath.Join(h.dir, h.unique("env"))
	var content string
	if key != nil {
		content = "MAGPIE_WEB_KEY=" + *key + "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal("environment-file creation failed")
	}
	return path
}

type app struct {
	h                            *lab
	id, name, addr, port, volume string
	removed                      bool
	endpoint                     *httptest.Server
	client                       *http.Client
}

type options struct {
	port        string
	key         *string
	extra       []string
	customMount bool
	network     string
	noPublish   bool
}

func (h *lab) start(t *testing.T, v string, o options) *app {
	t.Helper()
	a := &app{h: h, name: h.unique("app"), port: o.port, volume: v}
	if a.port == "" {
		a.port = "8080"
	}
	network := h.network
	if o.network != "" {
		network = o.network
	}
	args := append([]string{"create", "--name", a.name, "--network", network}, normalLimits...)
	args = append(args, "--env-file", h.envFile(t, o.key))
	if !o.noPublish {
		args = append(args, "-p", "127.0.0.1::"+a.port)
	}
	if o.port != "" {
		args = append(args, "-e", "PORT="+o.port)
	}
	if v != "" {
		args = append(args, "-e", "RAILWAY_VOLUME_NAME="+v, "-e", "RAILWAY_VOLUME_MOUNT_PATH=/config")
		if !o.customMount {
			args = append(args, "--mount", configMount(v))
		}
	}
	args = append(args, o.extra...)
	args = append(args, h.image)
	a.id = strings.TrimSpace(string(requireDocker(t, "application create", "", args...)))
	t.Cleanup(func() {
		if !a.removed {
			cleanDocker(t, "rm", "-fv", a.id)
		}
	})
	requireDocker(t, "application start", "", "start", a.id)
	if !o.noPublish {
		// Fast fail-closed startup may already have removed the host mapping.
		b, err := docker(t.Context(), "", "port", a.id, a.port+"/tcp")
		if err == nil {
			a.addr = strings.TrimSpace(string(b))
			if !strings.HasPrefix(a.addr, "127.0.0.1:") {
				t.Fatal("application was not published to loopback")
			}
		}
	}
	return a
}

func (a *app) tls(t *testing.T) {
	t.Helper()
	if a.addr == "" {
		t.Fatal("application has no loopback publication")
	}
	up := &url.URL{Scheme: "http", Host: a.addr}
	quiet := log.New(io.Discard, "", 0)
	proxy := &httputil.ReverseProxy{Rewrite: func(req *httputil.ProxyRequest) {
		req.SetURL(up)
		req.Out.Host = req.In.Host
		req.SetXForwarded()
	}, Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: time.Second}).DialContext}, FlushInterval: -1,
		ErrorLog:     quiet,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(502) },
	}
	a.endpoint = httptest.NewUnstartedServer(proxy)
	a.endpoint.Config.ErrorLog = quiet
	a.endpoint.StartTLS()
	t.Cleanup(a.endpoint.Close)
	a.client = a.endpoint.Client()
	a.client.Timeout = 35 * time.Second
	a.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
}

func (a *app) raw(t *testing.T, ctx context.Context, method, path, body string, headers http.Header) (*http.Response, error) {
	t.Helper()
	r, err := http.NewRequestWithContext(ctx, method, a.endpoint.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal("cannot create contract request")
	}
	for k, value := range headers {
		r.Header[k] = slices.Clone(value)
	}
	return a.client.Do(r)
}

func headers(origin string, cookie *http.Cookie, bearer string) http.Header {
	h := make(http.Header)
	if origin != "" {
		h.Set("Origin", origin)
	}
	if cookie != nil {
		h.Set("Cookie", cookie.Name+"="+cookie.Value)
	}
	if bearer != "" {
		h.Set("Authorization", "Bearer "+bearer)
	}
	return h
}

type response struct {
	status  int
	body    []byte
	h       http.Header
	cookies []*http.Cookie
}

func (a *app) request(t *testing.T, method, path, body string, h http.Header) response {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r, err := a.raw(t, ctx, method, path, body, h)
	if err != nil {
		t.Fatal("contract HTTP transport failed")
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		t.Fatal("contract response read failed")
	}
	return response{r.StatusCode, b, r.Header, r.Cookies()}
}

func status(t *testing.T, label string, got response, want int) {
	t.Helper()
	if got.status != want {
		t.Fatalf("%s: HTTP %d, want %d", label, got.status, want)
	}
}

func requireContains(t *testing.T, label string, b []byte, want string) {
	t.Helper()
	if !bytes.Contains(b, []byte(want)) {
		t.Fatalf("%s: missing expected response marker", label)
	}
}

func eventually(t *testing.T, limit time.Duration, label string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		if condition() {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("timed out waiting for %s", label)
		}
		time.Sleep(65 * time.Millisecond)
	}
}

func (a *app) state(t *testing.T) string {
	t.Helper()
	return strings.TrimSpace(string(requireDocker(t, "application state", "", "inspect", "--format", "{{.State.Running}} {{.State.ExitCode}}", a.id)))
}

func (a *app) ready(t *testing.T) {
	t.Helper()
	a.tls(t)
	eventually(t, 12*time.Second, "dual readiness", func() bool {
		if a.state(t) != "true 0" {
			a.logs(t)
			t.Fatal("application exited before readiness")
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		r, err := a.raw(t, ctx, "GET", "/healthz", "", nil)
		if err != nil {
			return false
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(r.Body, 32))
		return r.StatusCode == 200 && string(b) == "ok\n"
	})
}

func (a *app) notReady(t *testing.T) {
	t.Helper()
	eventually(t, 5*time.Second, "clear readiness", func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		r, err := a.raw(t, ctx, "GET", "/healthz", "", nil)
		if err != nil {
			return true
		}
		defer r.Body.Close()
		return r.StatusCode == 503 || r.StatusCode == 502
	})
}

func (a *app) logs(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "logs", a.id)
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal("application logs unavailable")
	}
	for _, secret := range append([]string{webKey, newWebKey, providerKey, wrongProvider, gatewayKey, wrongGateway, joinPassword, callbackSecret, requestSecret}, a.h.logValues...) {
		if len(secret) > 0 && bytes.Contains(b, []byte(secret)) {
			t.Fatal("application output contained a protected value")
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		event, ok := strings.CutPrefix(line, "railway-magpie: ")
		switch event {
		case "", "private container PID 1 required", "web key missing or invalid", "public port invalid",
			"required writable /config volume unavailable", "volume lock unavailable", "invalid managed directory",
			"managed directory not writable", "credential verification failed", "invalid core store",
			"native core store validation failed", "bootstrap group credentials applied", "bootstrap credentials verified",
			"stopped during state preflight",
			"state preflight passed", "invalid public URL ignored", "child start failed", "child started",
			"public listener failed", "public server failed", "public server failed during shutdown",
			"web readiness probe failed", "gateway readiness probe failed", "ready", "proxy backend failure",
			"readiness failure limit reached", "startup readiness deadline exceeded",
			"requested shutdown", "child shutdown completed", "child exited unexpectedly", "child shutdown failed",
			"shutdown drain budget exhausted", "HTTP shutdown failed", "namespace force signal failed", "previous writer teardown not verified; keep volume offline":
			if ok || line == "" {
				continue
			}
		}
		t.Fatal("non-wrapper data appeared in Docker output")
	}
	return string(b)
}

func (a *app) expectExit(t *testing.T, expected string, limit time.Duration) {
	t.Helper()
	eventually(t, limit, "container exit", func() bool { return strings.HasPrefix(a.state(t), "false ") })
	if got := a.state(t); got != "false "+expected {
		t.Fatalf("unexpected container status: %s (%s)", got, a.logs(t))
	}
}

func (a *app) stop(t *testing.T) {
	t.Helper()
	requireDocker(t, "30-second stop", "", "stop", "--time", "30", a.id)
	a.expectExit(t, "0", time.Second)
	a.logs(t)
}

func (a *app) remove(t *testing.T) {
	t.Helper()
	requireDocker(t, "remove original container", "", "rm", a.id)
	a.removed = true
}

// fixtureCLI seeds synthetic credentials synchronously. Each call exits before
// any stop or replacement in the test. It is not a supported live writer path.
func (a *app) fixtureCLI(t *testing.T, label, input string, args ...string) []byte {
	t.Helper()
	d := append([]string{"exec", "-i", "--user", "65532:65532"}, cliEnv...)
	d = append(d, a.id, "/magpie")
	return requireDocker(t, label, input, append(d, args...)...)
}

func (a *app) shell(t *testing.T, label, script string, args ...string) []byte {
	t.Helper()
	return a.shellUID(t, "0:0", label, script, args...)
}

func (a *app) shellUID(t *testing.T, user, label, script string, args ...string) []byte {
	t.Helper()
	d := []string{"exec", "--user", user, a.id, "/bin/sh", "-ec", script, "--"}
	return requireDocker(t, label, "", append(d, args...)...)
}

func (a *app) assertAdoptedWriter(t *testing.T, pid string) {
	t.Helper()
	a.shell(t, "separate-session writer is waitable by PID 1",
		`awk '$1 == "PPid:" && $2 == 1 { found=1 } END { exit !found }' "/proc/$1/status"`, pid)
}

func (h *lab) helper(t *testing.T, label, user, mount, entry, input string, extra, args []string) []byte {
	t.Helper()
	d := append([]string{"run", "--rm", "-i", "--network", "none", "--user", user, "--entrypoint", entry, "--mount", mount}, normalLimits...)
	d = append(d, extra...)
	d = append(d, h.image)
	return requireDocker(t, label, input, append(d, args...)...)
}

func (h *lab) offline(t *testing.T, v, label, reject string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-ec",
		runbookSnippet(t, offlineCLIHeading)+`magpie_offline "$@"`, "--")
	cmd.Args = append(cmd.Args, args...)
	cmd.Env = append(os.Environ(), "image="+h.image, "volume="+v)
	out, err := cmd.CombinedOutput()
	if reject != "" {
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 || strings.TrimSpace(string(out)) != reject {
			t.Fatalf("documented offline CLI did not reject %s", label)
		}
	} else if err != nil {
		t.Fatalf("documented offline CLI failed: %s (%v)", label, err)
	}
}

func (h *lab) requireHookRecovery(t *testing.T, v, event string, failed bool, extra ...string) {
	t.Helper()
	args := []string{"run", "--rm", "--network", "none", "--memory", "768m", "--memory-swap", "768m",
		"--user", "65532:65532", "-e", "RAILWAY_VOLUME_NAME=" + v, "-e", "RAILWAY_VOLUME_MOUNT_PATH=/config",
		"--mount", configMount(v)}
	args = append(append(args, extra...), h.image, "clear-update-hook")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	out, err := cmd.CombinedOutput()
	if (err != nil) != failed || strings.TrimSpace(string(out)) != "railway-magpie: "+event {
		actual := strings.TrimPrefix(strings.TrimSpace(string(out)), "railway-magpie: ")
		switch actual {
		case "maintenance requires uid and gid 65532", "maintenance requires a network-disabled container",
			"required writable /config volume unavailable", "invalid managed directory",
			"volume lock unavailable", "previous writer teardown not verified; keep volume offline",
			"original settings rejected", "replacement settings rejected", "live settings backup not verified hook-free",
			"ambiguous top-level settings name", "settings replacement failed before commit",
			"settings replacement durability uncertain; keep writer stopped", "saved update hook already absent", "saved update hook removed":
		default:
			actual = "unrecognized diagnostic omitted"
		}
		t.Fatalf("documented offline hook command: got %q; expected %q (wanted failure: %t)", actual, event, failed)
	}
	if failed {
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
			t.Fatal("offline hook command did not return a checked rejection")
		}
	}
}

func (h *lab) seed(t *testing.T, v, label, script, input string) []byte {
	t.Helper()
	return h.helper(t, label, "0:0", configMount(v), "/bin/sh", input, nil, []string{"-ec", script})
}

const firstBootHeading = "### Local first boot (fresh volume only)\n"
const offlineCLIHeading = "### Local offline native CLI\n"
const archiveHeading = "### Local stopped-volume archive\n"
const restoreHeading = "### Local restore from a retained clean archive\n"

func runbookSnippet(t *testing.T, heading string) string {
	t.Helper()
	doc, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal("cannot read the local runbook")
	}
	_, section, ok := strings.Cut(string(doc), heading)
	_, code, start := strings.Cut(section, "```sh\n")
	script, _, end := strings.Cut(code, "```")
	if !ok || !start || !end || script == "" {
		t.Fatal("missing local runbook block")
	}
	return script
}

func (h *lab) archive(t *testing.T, source *app) string {
	t.Helper()
	return h.restore(t, h.capture(t, source))
}

func (h *lab) capture(t *testing.T, source *app) string {
	t.Helper()
	out := runbook(t, archiveHeading, "name="+source.id, "volume="+source.volume, "image="+h.image, "TMPDIR="+h.dir)
	archive, ok := strings.CutPrefix(out, "Verified archive: ")
	if !ok || filepath.Base(archive) != "config.tar" {
		t.Fatal("capture did not verify an archive")
	}
	for _, path := range []string{archive, archive + ".sha256"} {
		info, err := os.Stat(path)
		if err != nil || info.Size() == 0 || info.Mode().Perm() != 0600 {
			t.Fatal("backup or checksum is empty or not private")
		}
	}
	return filepath.Dir(archive)
}

func (h *lab) restore(t *testing.T, dir string) string {
	t.Helper()
	out := runbook(t, restoreHeading, "backup_dir="+dir, "image="+h.image)
	restored, valid := strings.CutPrefix(out, "Verified restore volume: ")
	if !valid || len(strings.Fields(restored)) != 1 {
		t.Fatal("restore did not verify a volume")
	}
	t.Cleanup(func() { cleanDocker(t, "volume", "rm", restored) })
	return restored
}

func runbook(t *testing.T, heading string, env ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-ec", runbookSnippet(t, heading))
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			for line := range strings.SplitSeq(string(exit.Stderr), "\n") {
				switch line {
				case "Writer did not stop cleanly.", "Writer volume did not match.", "Volume contains Unix sockets that tar cannot preserve.",
					"Archive creation failed.", "Archive comparison failed.", "Archive checksum mismatch.", "Archive extraction failed.", "Restore comparison failed.",
					"Volume lock unavailable.", "Writer fence is not clean.", "Restored writer fence is not clean.", "Restore failed; do not start or recover the target.":
					t.Log(line)
				}
			}
		}
		t.Fatalf("documented stopped-volume backup/restore failed: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func (h *lab) launchFixture(t *testing.T, networking ...string) string {
	t.Helper()
	args := []string{"run", "-d", "--name", h.unique("provider"), "--memory", "48m", "--memory-swap", "48m", "--pids-limit", "32"}
	if len(networking) == 0 {
		networking = []string{"--network", h.network, "--network-alias", "provider.local"}
	}
	args = append(append(args, networking...), h.fixture)
	id := strings.TrimSpace(string(requireDocker(t, "synthetic provider start", "", args...)))
	t.Cleanup(func() { cleanDocker(t, "rm", "-fv", id) })
	eventually(t, 4*time.Second, "provider fixture", func() bool { _, err := docker(t.Context(), "", "exec", id, "/provider", "events"); return err == nil })
	return id
}

type fixtureEvents struct{ Accepted, Denied, Started, Finished, Canceled, FeedCalls, HookCalls, VerifiedHookCalls int }

func events(t *testing.T, id string) (out fixtureEvents) {
	t.Helper()
	if json.Unmarshal(requireDocker(t, "provider fixture events", "", "exec", id, "/provider", "events"), &out) != nil {
		t.Fatal("fixture events invalid")
	}
	return out
}

func (a *app) websocket(t *testing.T, key string, want int) (net.Conn, *bufio.Reader) {
	t.Helper()
	u, err := url.Parse(a.endpoint.URL)
	if err != nil {
		t.Fatal("test TLS origin invalid")
	}
	cfg := a.client.Transport.(*http.Transport).TLSClientConfig.Clone()
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", u.Host, cfg)
	if err != nil {
		t.Fatal("TLS WebSocket dial failed")
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, err = fmt.Fprintf(conn, "GET /v1/magpie/browser/extension HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nOrigin: chrome-extension://dmlhojidlfnkgamkekjhacgkpanbkeko\r\nAuthorization: Bearer %s\r\n\r\n", u.Host, key)
	if err != nil {
		t.Fatal("WebSocket upgrade write failed")
	}
	r := bufio.NewReader(conn)
	res, err := http.ReadResponse(r, &http.Request{Method: "GET"})
	if err != nil {
		t.Fatal("WebSocket upgrade response failed")
	}
	if res.StatusCode != want {
		t.Fatalf("WebSocket upgrade HTTP %d, want %d", res.StatusCode, want)
	}
	if want != 101 {
		res.Body.Close()
		conn.Close()
		return nil, nil
	}
	if res.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatal("WebSocket handshake accept mismatch")
	}
	conn.SetDeadline(time.Time{})
	return conn, r
}

func websocketPing(t *testing.T, conn net.Conn, reader *bufio.Reader) {
	t.Helper()
	conn.SetDeadline(time.Now().Add(4 * time.Second))
	defer conn.SetDeadline(time.Time{})
	payload := []byte(`{"type":"ping"}`)
	frame := make([]byte, 6+len(payload))
	frame[0], frame[1] = 0x81, 0x80|byte(len(payload))
	rand.Read(frame[2:6])
	for i, b := range payload {
		frame[6+i] = b ^ frame[2+i%4]
	}
	if _, err := conn.Write(frame); err != nil {
		t.Fatal("WebSocket ping failed")
	}
	for range 8 {
		var h [2]byte
		if _, err := io.ReadFull(reader, h[:]); err != nil {
			t.Fatal("WebSocket frame unavailable")
		}
		n := int(h[1] & 127)
		if n == 126 {
			var ext [2]byte
			if _, err := io.ReadFull(reader, ext[:]); err != nil {
				t.Fatal("WebSocket length unavailable")
			}
			n = int(binary.BigEndian.Uint16(ext[:]))
		} else if n == 127 {
			t.Fatal("WebSocket frame exceeds bounded test input")
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(reader, data); err != nil {
			t.Fatal("WebSocket payload unavailable")
		}
		var message struct{ Type string }
		if h[0]&15 == 1 && json.Unmarshal(data, &message) == nil && message.Type == "pong" {
			return
		}
	}
	t.Fatal("text WebSocket ping had no pong")
}
