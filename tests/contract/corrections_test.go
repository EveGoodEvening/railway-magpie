//go:build integration

package contract

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalFirstBootRunbook(t *testing.T) {
	h := newLab(t)
	imported := h.volume(t)
	seedHookSettings(t, h, imported, `{"updateHook":"http://fixture.local/never-called"}`)
	before := volumeHash(t, h, imported)
	const dockerProbe = `docker() {
	  case "$1:$2" in
	    volume:create)
	      test "$#" -eq 2 || return 92
	      case "$allocation" in fail) printf '%s\n' "$volume"; return 7;; empty) return 0;; esac
	      allocated=$(command docker "$@") || return
	      printf '%s\n' "$allocated" >allocated
	      printf '%s\n' "$allocated"
	      return
	      ;;
	    run:*)
	      : >run-attempt
	      test "$allocation" = success || return 99
	      shift
	      command docker run --network "$network" --pids-limit 128 -e GOMAXPROCS=2 "$@"
	      return
	      ;;
	  esac
	  command docker "$@"
	}
	`
	script := dockerProbe + runbookSnippet(t, firstBootHeading) + `
	result=$?
	printf '%s\n' "$volume" >shell-volume
	exit "$result"`
	for _, mode := range []string{"fail", "empty", "success"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			writeFixture(t, filepath.Join(dir, ".env.local"), "MAGPIE_WEB_KEY="+webKey+"\n", 0600)
			name := h.unique("first-boot")
			ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
			defer cancel()
			// A pasted shell is not required to have errexit enabled.
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "image="+h.image, "name="+name, "volume="+imported, "allocation="+mode, "network="+h.network)
			out, err := cmd.Output()
			allocated, allocationErr := os.ReadFile(filepath.Join(dir, "allocated"))
			v := strings.TrimSpace(string(allocated))
			if v != "" && v != imported {
				t.Cleanup(func() { cleanDocker(t, "volume", "rm", v) })
			}
			_, runErr := os.Stat(filepath.Join(dir, "run-attempt"))
			retained, retainedErr := os.ReadFile(filepath.Join(dir, "shell-volume"))
			if mode != "success" {
				if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 ||
					!bytes.Contains(exit.Stderr, []byte("New Docker volume allocation failed")) ||
					!os.IsNotExist(runErr) || !os.IsNotExist(allocationErr) || retainedErr != nil || len(bytes.TrimSpace(retained)) != 0 {
					t.Fatal("failed allocation did not stop the literal block before docker run")
				}
				return
			}
			if runErr == nil {
				t.Cleanup(func() { cleanDocker(t, "rm", "-fv", name) })
			}
			if err != nil || v == "" || v == imported || runErr != nil {
				t.Fatal("literal first boot did not run with a newly allocated volume")
			}
			mounted := requireDocker(t, "documented first-boot mount", "", "inspect", "--format",
				`{{range .Mounts}}{{if eq .Destination "/config"}}{{.Name}}{{end}}{{end}}`, name)
			if retainedErr != nil || strings.TrimSpace(string(retained)) != v || strings.TrimSpace(string(mounted)) != v {
				t.Fatal("the generated volume was not retained and mounted")
			}
			_, addr, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
			if !strings.HasPrefix(addr, "127.0.0.1:") {
				t.Fatal("literal first boot did not publish on loopback")
			}
			a := &app{h: h, id: name, addr: addr}
			a.ready(t)
			a.stop(t)
		})
	}
	if before != volumeHash(t, h, imported) {
		t.Fatal("literal first boot modified the existing import volume")
	}
}

const stderrFIFO = `mkdir -m 755 /tmp/stop-gate
fifo=/tmp/stop-gate/stderr
mkfifo -m 600 "$fifo"
chown 65532:65532 "$fifo"
exec 3<>"$fifo"
exec 2>"$fifo"
`

const fillStderrFIFO = `dd if=/dev/zero of=/tmp/stop-gate/stderr oflag=nonblock bs=4096 2>/dev/null || :
dd if=/dev/zero of=/tmp/stop-gate/stderr oflag=nonblock bs=1 2>/dev/null || :
`

func TestStopDuringCredentialHandoff(t *testing.T) {
	h := newLab(t)
	for _, tc := range []struct {
		name    string
		signal  string
		number  string
		release bool
	}{
		{name: "TERM", signal: "TERM", number: "15", release: true},
		{name: "INT", signal: "INT", number: "2", release: true},
		{name: "TERM-blocked-output", signal: "TERM"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := h.volume(t)
			seedHookSettings(t, h, v, `{"searchCount":17}`)
			gate := worldWritableGate(t)
			fake := filepath.Join(gate, "backend")
			writeFixture(t, fake, "#!/bin/sh\n: >/gate/native-started\nexit 0\n", 0755)
			args := append([]string{"run", "-d", "--network", "none"}, normalLimits...)
			args = append(args, "--env-file", h.envFile(t, &webKeyInput), "-e", "RAILWAY_VOLUME_NAME="+v, "-e", "RAILWAY_VOLUME_MOUNT_PATH=/config",
				"--mount", configMount(v), "--mount", "type=bind,source="+gate+",target=/gate",
				"--mount", "type=bind,source="+fake+",target=/magpie,readonly", "--entrypoint", "/bin/sh", h.image, "-ec",
				stderrFIFO+fillStderrFIFO+"exec /usr/local/bin/railway-magpie")
			a := &app{h: h, id: strings.TrimSpace(string(requireDocker(t, "block actual credential handoff before native preflight", "", args...)))}
			t.Cleanup(func() { cleanDocker(t, "rm", "-fv", a.id) })
			// The real all-thread group change happened, but the UID/no-new-privs
			// steps cannot run until the phase diagnostic gets past the full FIFO.
			eventually(t, 6*time.Second, "PID 1 is inside the credential transition", func() bool {
				_, err := docker(t.Context(), "", "exec", a.id, "/bin/sh", "-ec",
					`awk '$1=="Uid:" && $2==0 && $3==0 && $4==0 && $5==0 {uid=1}
					$1=="Gid:" && $2==65532 && $3==65532 && $4==65532 && $5==65532 {gid=1}
					$1=="Groups:" && NF==1 {groups=1}
					$1=="NoNewPrivs:" && $2==0 {nnp=1}
					END {exit !(uid && gid && groups && nnp)}' /proc/1/status`)
				return err == nil
			})
			start := time.Now()
			requireDocker(t, "signal during actual bootstrap handoff", "", "kill", "--signal", tc.signal, a.id)
			if tc.release {
				eventually(t, 2*time.Second, "stop delivered while UID transition is held", func() bool {
					_, err := docker(t.Context(), "", "exec", a.id, "/bin/sh", "-ec",
						`pending=$(awk '$1=="ShdPnd:" {print $2}' /proc/1/status)
						test -n "$pending" && test "$((0x$pending & (1 << ($1 - 1))))" = 0`, "--", tc.number)
					return err == nil
				})
				requireDocker(t, "release the real credential transition", "", "exec", "-d", a.id, "/bin/sh", "-ec",
					`exec cat /tmp/stop-gate/stderr >/dev/null`)
				a.expectExit(t, "1", 4*time.Second)
			} else {
				expectStopCutoff(t, a, start)
			}
			if _, err := os.Stat(filepath.Join(gate, "native-started")); !os.IsNotExist(err) {
				t.Fatal("startup crossed into native code despite an earlier stop")
			}
		})
	}
}

func expectStopCutoff(t *testing.T, a *app, start time.Time) {
	t.Helper()
	a.expectExit(t, "1", 27*time.Second)
	if elapsed := time.Since(start); elapsed < 24*time.Second || elapsed > 27*time.Second {
		t.Fatalf("shutdown took %s, expected the 25-second cutoff", elapsed.Round(time.Millisecond))
	}
}

func writeFixture(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal("cannot create isolated fixture")
	}
}

func worldWritableGate(t *testing.T) string {
	t.Helper()
	gate := t.TempDir()
	if err := os.Chmod(gate, 0777); err != nil {
		t.Fatal("cannot open isolated fixture gate")
	}
	return gate
}

func awaitGate(t *testing.T, gate, name string) {
	t.Helper()
	eventually(t, 5*time.Second, name, func() bool {
		_, err := os.Stat(filepath.Join(gate, name))
		return err == nil
	})
}

func (h *lab) startVolumeShell(t *testing.T, v, gate, script string) *app {
	t.Helper()
	args := append([]string{"run", "-d", "--network", "none"}, normalLimits...)
	args = append(args, "--mount", configMount(v)+",readonly", "--mount", "type=bind,source="+gate+",target=/gate",
		"--entrypoint", "/bin/sh", h.image, "-ec", script)
	a := &app{h: h, id: strings.TrimSpace(string(requireDocker(t, "start independent volume lock claimant", "", args...)))}
	t.Cleanup(func() { cleanDocker(t, "rm", "-fv", a.id) })
	return a
}

const assertBothFlocksHeld = `exec 3</config 4</config/.railway-magpie.lock
for fd in 3 4; do
  status=0; flock -E 42 -xn "$fd" || status=$?; test "$status" = 42
done`

func (h *lab) assertBothFlocksHeld(t *testing.T, v, label string) {
	t.Helper()
	h.helper(t, label, "65532:65532", configMount(v)+",readonly", "/bin/sh", "", nil, []string{"-ec", assertBothFlocksHeld})
}

func TestArchiveHoldsBothLocksThroughComparison(t *testing.T) {
	h := newLab(t)
	v := h.volume(t)
	seedHookSettings(t, h, v, `{"searchCount":17}`)
	a := h.start(t, v, options{key: &webKeyInput})
	a.ready(t)
	a.stop(t)
	h.seed(t, v, "make a potential writer mutation visible", `chmod 710 /config/home`, "")
	before := volumeHash(t, h, v)
	gate := t.TempDir()
	writeFixture(t, filepath.Join(gate, "tar"), `#!/bin/sh
set -eu
if [ "$2" = -df ]; then
  : >/gate/comparing
  while [ ! -e /gate/compare-release ]; do sleep 0.02; done
fi
exec /usr/bin/tar "$@"
`, 0755)
	realDocker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal("Docker not found")
	}
	writeFixture(t, filepath.Join(gate, "docker"), `#!/bin/sh
set -eu
if [ "$1" = run ]; then
  shift
  set -- run --mount "type=bind,source=$gate,target=/gate" -e PATH=/gate:/usr/bin:/bin "$@"
fi
exec "$real_docker" "$@"
`, 0755)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", runbookSnippet(t, archiveHeading))
	cmd.Env = append(os.Environ(), "PATH="+gate+":"+os.Getenv("PATH"), "gate="+gate, "real_docker="+realDocker,
		"name="+a.id, "volume="+v, "image="+h.image, "TMPDIR="+h.dir)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal("cannot launch archive runbook")
	}
	release := filepath.Join(gate, "compare-release")
	waited := false
	defer func() {
		if !waited {
			// Finish the archive helper before Docker volume cleanup, even
			// when a contention assertion fails.
			_ = os.WriteFile(release, nil, 0600)
			_ = cmd.Wait()
		}
	}()
	awaitGate(t, gate, "comparing")
	h.assertBothFlocksHeld(t, v, "capture still excludes independent claimants at tar comparison")
	assertClosed(t, h.start(t, v, options{key: &webKeyInput}), "volume lock unavailable")
	h.requireHookRecovery(t, v, "volume lock unavailable", true)
	writeFixture(t, release, "", 0600)
	err = cmd.Wait()
	waited = true
	if err != nil || !strings.HasPrefix(out.String(), "Verified archive: ") {
		t.Fatal("released archive did not complete verification")
	}
	if before != volumeHash(t, h, v) {
		t.Fatal("writer contention mutated the archived source")
	}
}

func TestForcedTeardownWithoutProofAllowsOnlyCleanArchiveRecovery(t *testing.T) {
	h := newLab(t)
	v := h.volume(t)
	fixture := h.launchFixture(t)
	a := h.start(t, v, options{key: &webKeyInput})
	a.ready(t)
	cookie := assertAdmin(t, a)
	installProvider(t, a, "contract", providerKey)
	installGatewayKey(t, a, "Contract", gatewayKey, false)
	a.fixtureCLI(t, "enable fixture sharing on loopback", "", "lan", "on")
	assertPersistence(t, a, cookie, webKey)
	seedFiles(t, a)
	backupDir := h.capture(t, a)
	a.remove(t)

	// Test-only Docker seccomp fault: allow the direct-child signals, but
	// make the actual namespace-wide force syscall return EPERM.
	gate := worldWritableGate(t)
	profile := filepath.Join(gate, "seccomp.json")
	writeFixture(t, profile, `{"defaultAction":"SCMP_ACT_ALLOW","syscalls":[{"names":["kill"],"action":"SCMP_ACT_ERRNO","errnoRet":1,"args":[{"index":0,"value":4294967295,"valueTwo":4294967295,"op":"SCMP_CMP_MASKED_EQ"},{"index":1,"value":9,"op":"SCMP_CMP_EQ"}]}]}`, 0600)
	a = h.start(t, v, options{key: &webKeyInput, extra: []string{"--security-opt", "seccomp=" + profile,
		"--mount", "type=bind,source=" + gate + ",target=/gate"}})
	a.ready(t)
	pid := childPID(t, a)
	// The launch shell exits synchronously. Only the adopted child is kept
	// alive to model a writer in the supervisor's wait tree.
	a.shellUID(t, "65532:65532", "start a gated separate-session adopted writer", `setsid /bin/sh -ec '
	  printf "%s\n" "$$" >/gate/writer-alive
	  for step in first second; do
	    while [ ! -e "/gate/write-$step" ]; do sleep 0.02; done
	    printf "%s\n" "$step" >>/config/state/forced-witness
	    : >"/gate/wrote-$step"
	  done
	  exec sleep 45' </dev/null >/dev/null 2>&1 &`)
	awaitGate(t, gate, "writer-alive")
	writer, err := os.ReadFile(filepath.Join(gate, "writer-alive"))
	if err != nil {
		t.Fatal("cannot read adopted writer identity")
	}
	a.assertAdoptedWriter(t, strings.TrimSpace(string(writer)))
	a.shell(t, "hold native child before the stop", `chmod 710 /config/home; kill -STOP "$1"`, pid)
	start := time.Now()
	requireDocker(t, "request stop", "", "kill", "--signal", "TERM", a.id)
	eventually(t, 4*time.Second, "direct child accepted requested stop", func() bool {
		return strings.Contains(a.logs(t), "requested shutdown")
	})
	a.shell(t, "force mismatched direct child exit while the stop deadline is still armed", `kill -KILL "$1"`, pid)
	eventually(t, 4*time.Second, "namespace force issued without quiescence", func() bool {
		return strings.Contains(a.logs(t), "namespace force signal failed")
	})
	writeFixture(t, filepath.Join(gate, "write-first"), "", 0600)
	awaitGate(t, gate, "wrote-first")

	probe := h.startVolumeShell(t, v, gate, assertBothFlocksHeld+`
: >/gate/contending
flock -w 32 -x 3
flock -w 3 -x 4
test "$(cat /config/.railway-magpie.lock)" = 1
: >/gate/fenced-at-acquisition`)
	awaitGate(t, gate, "contending")
	whileWriterLives := volumeHash(t, h, v)
	contender := h.start(t, v, options{key: &webKeyInput})
	assertClosed(t, contender, "volume lock unavailable")
	contender.remove(t)
	h.requireHookRecovery(t, v, "volume lock unavailable", true)
	if whileWriterLives != volumeHash(t, h, v) {
		t.Fatal("a contender modified the volume while the old writer could still write")
	}
	writeFixture(t, filepath.Join(gate, "write-second"), "", 0600)
	awaitGate(t, gate, "wrote-second")
	expectStopCutoff(t, a, start)
	probe.expectExit(t, "0", 3*time.Second)
	awaitGate(t, gate, "fenced-at-acquisition")
	a.remove(t)

	const fenced = "previous writer teardown not verified; keep volume offline"
	before := volumeHash(t, h, v)
	assertClosed(t, h.start(t, v, options{key: &webKeyInput}), fenced)
	h.requireHookRecovery(t, v, fenced, true)
	h.offline(t, v, "a fenced crashed writer", "Writer fence is not clean.", "mtls", "on")
	restored := h.restore(t, backupDir) // The crashed container no longer exists.
	if restored == v {
		t.Fatal("standalone restore reused the affected volume")
	}
	h.requireHookRecovery(t, restored, "saved update hook already absent", false)
	missing := h.start(t, restored, options{})
	assertClosed(t, missing, "web key missing or invalid")
	missing.remove(t)
	r := h.start(t, restored, options{key: &webKeyInput})
	r.ready(t)
	accepted := events(t, fixture).Accepted
	assertPersistence(t, r, cookie, webKey)
	checkFiles(t, r)
	r.shell(t, "post-archive witness writes are absent on the clean restore", `test ! -e /config/state/forced-witness`)
	r.stop(t)
	if before != volumeHash(t, h, v) {
		t.Fatal("standalone recovery changed the fenced source")
	}
	if events(t, fixture).Accepted <= accepted {
		t.Fatal("restored gateway did not exercise the isolated fixture")
	}
}

func TestStopCutoffWhileContainerStartupStderrIsBlocked(t *testing.T) {
	h := newLab(t)
	v := h.volume(t)
	seedHookSettings(t, h, v, `{"searchCount":17}`)
	gate := t.TempDir()
	if err := os.Chmod(gate, 0777); err != nil {
		t.Fatal("cannot create isolated startup witness")
	}
	validator := filepath.Join(h.dir, "hold-startup")
	if err := os.WriteFile(validator, []byte("#!/bin/sh\n"+fillStderrFIFO+": >/gate/validating\nexec sleep 15\n"), 0755); err != nil {
		t.Fatal("cannot create isolated startup validator")
	}
	args := append([]string{"run", "-d", "--name", h.unique("blocked-stderr"), "--network", "none"}, normalLimits...)
	args = append(args, "--env-file", h.envFile(t, &webKeyInput), "-e", "RAILWAY_VOLUME_NAME="+v, "-e", "RAILWAY_VOLUME_MOUNT_PATH=/config",
		"--mount", configMount(v), "--mount", "type=bind,source="+gate+",target=/gate",
		"--mount", "type=bind,source="+validator+",target=/magpie,readonly", "--entrypoint", "/bin/sh", h.image, "-ec", stderrFIFO+"exec /usr/local/bin/railway-magpie")
	a := &app{h: h, id: strings.TrimSpace(string(requireDocker(t, "start with a full stderr pipe", "", args...)))}
	t.Cleanup(func() { cleanDocker(t, "rm", "-fv", a.id) })
	eventually(t, 6*time.Second, "startup reached native validation with its stderr pipe already full", func() bool {
		_, err := os.Stat(filepath.Join(gate, "validating"))
		return err == nil
	})
	start := time.Now()
	requireDocker(t, "request stop before startup finishes with stderr still full", "", "kill", "--signal", "TERM", a.id)
	expectStopCutoff(t, a, start)
}

func TestUnprovedWriterTeardownFencesBootAndRecovery(t *testing.T) {
	h := newLab(t)
	v := h.volume(t)
	a := h.start(t, v, options{key: &webKeyInput})
	a.ready(t)
	a.shell(t, "make premature bootstrap mutation visible", `chmod 710 /config/home`)
	requireDocker(t, "crash PID 1 without a chance to prove namespace teardown", "", "kill", "--signal", "KILL", a.id)
	a.expectExit(t, "137", 5*time.Second)
	stamp := func() []byte {
		return h.helper(t, "read fenced volume metadata", "0:0", configMount(v)+",readonly", "/bin/sh", "", nil,
			[]string{"-ec", `stat -c '%i %u:%g %a' /config/.railway-magpie.lock /config/home; sha256sum /config/.railway-magpie.lock`})
	}
	before := stamp()
	const fenced = "previous writer teardown not verified; keep volume offline"
	assertClosed(t, h.start(t, v, options{key: &webKeyInput}), fenced)
	h.requireHookRecovery(t, v, fenced, true)
	if !bytes.Equal(before, stamp()) {
		t.Fatal("an unproved previous writer allowed a replacement to change the volume")
	}
}

func TestBootAndOfflineRecoveryExcludeEachOther(t *testing.T) {
	h := newLab(t)
	v := h.volume(t)
	seedHookSettings(t, h, v, `{"searchCount":17,"updateHook":"http://fixture.local/never-called"}`)
	h.seed(t, v, "create a current clean stable lock", `printf 0 >/config/.railway-magpie.lock
		chown 0:65532 /config/.railway-magpie.lock; chmod 640 /config/.railway-magpie.lock`, "")
	before := hookVolumeStamp(t, h, v)
	claimGate := t.TempDir()
	claimant := h.startVolumeShell(t, v, claimGate, `exec 4</config/.railway-magpie.lock
		flock -xn 4; : >/gate/file-only
		while [ ! -e /gate/release ]; do sleep 0.02; done`)
	awaitGate(t, claimGate, "file-only")
	h.helper(t, "the independent claimant does not hold the mount lock", "65532:65532",
		configMount(v)+",readonly", "/bin/sh", "", nil, []string{"-ec", `exec 3</config; flock -xn 3`})
	h.requireHookRecovery(t, v, "volume lock unavailable", true)
	if !bytes.Equal(before, hookVolumeStamp(t, h, v)) {
		t.Fatal("maintenance rewrote live files despite the stable-file-only claimant")
	}
	writeFixture(t, filepath.Join(claimGate, "release"), "", 0600)
	claimant.expectExit(t, "0", 3*time.Second)

	// Hold the helper inside the candidate load, after it has opened and
	// checked both live files. It fails deliberately without committing.
	gate := worldWritableGate(t)
	validator := filepath.Join(h.dir, "hold-candidate-loader")
	if err := os.WriteFile(validator, []byte(`#!/bin/sh
set -eu
if grep -q 'updateHook' "$XDG_CONFIG_HOME/magpie/settings.json"; then exit 0; fi
: >/gate/entered
while [ ! -e /gate/release ]; do sleep 0.02; done
exit 1
`), 0755); err != nil {
		t.Fatal("cannot create isolated loader fixture")
	}
	args := append([]string{"run", "-d", "--name", h.unique("maintenance"), "--network", "none", "--user", "65532:65532"}, normalLimits...)
	args = append(args, "-e", "RAILWAY_VOLUME_NAME="+v, "-e", "RAILWAY_VOLUME_MOUNT_PATH=/config", "--mount", configMount(v),
		"--mount", "type=bind,source="+gate+",target=/gate",
		"--mount", "type=bind,source="+validator+",target=/magpie,readonly", h.image, "clear-update-hook")
	helper := strings.TrimSpace(string(requireDocker(t, "start held offline helper", "", args...)))
	t.Cleanup(func() { cleanDocker(t, "rm", "-fv", helper) })
	eventually(t, 3*time.Second, "maintenance reached its held candidate load", func() bool {
		_, err := os.Stat(filepath.Join(gate, "entered"))
		return err == nil
	})
	h.assertBothFlocksHeld(t, v, "offline candidate loading retains mount and stable-file exclusions")
	loser := h.start(t, v, options{key: &webKeyInput})
	assertClosed(t, loser, "volume lock unavailable")
	loser.remove(t)
	if err := os.WriteFile(filepath.Join(gate, "release"), nil, 0600); err != nil {
		t.Fatal("cannot release native loader fault fixture")
	}
	if got := strings.TrimSpace(string(requireDocker(t, "wait for held helper", "", "wait", helper))); got != "1" {
		t.Fatal("held helper unexpectedly committed its staged candidate")
	}
	logs, logErr := exec.CommandContext(t.Context(), "docker", "logs", helper).CombinedOutput()
	if logErr != nil || strings.TrimSpace(string(logs)) != "railway-magpie: replacement settings rejected" {
		t.Fatal("candidate load did not remain under helper exclusion")
	}
	if !bytes.Equal(before, hookVolumeStamp(t, h, v)) {
		t.Fatal("boot or the rejected helper rewrote the two live files")
	}

	h.requireHookRecovery(t, v, "saved update hook removed", false)
	a := h.start(t, v, options{key: &webKeyInput})
	a.ready(t)
	before = hookVolumeStamp(t, h, v)
	h.requireHookRecovery(t, v, "volume lock unavailable", true)
	if !bytes.Equal(before, hookVolumeStamp(t, h, v)) {
		t.Fatal("competing offline helper changed the live writer's settings or fallback")
	}
	a.stop(t)
}

func seedHookSettings(t *testing.T, h *lab, v, settings string) {
	t.Helper()
	h.seed(t, v, "create offline settings and safe fallback", `umask 077
		chown 0:65532 /config; chmod 1770 /config
		mkdir /config/magpie; chown 65532:65532 /config/magpie
		cd /config/magpie
		cat >settings.json; printf '{}' >settings.json.bak
		chown 65532:65532 settings.json settings.json.bak`, settings)
}

func TestOfflineHookRecoveryRejectsSetgidLoss(t *testing.T) {
	h := newLab(t)
	v := h.volume(t)
	seedHookSettings(t, h, v, `{"updateHook":"http://fixture.local/never-called"}`)
	h.seed(t, v, "setgid parent with GID outside maintenance credentials", `cd /config/magpie
		chown 65532:772 . settings.json
		chmod 2700 .; chmod 2600 settings.json
		test "$(stat -c '%u:%g %a' settings.json)" = '65532:772 2600'`, "")
	before := hookVolumeStamp(t, h, v)
	h.requireHookRecovery(t, v, "settings replacement failed before commit", true)
	if !bytes.Equal(before, hookVolumeStamp(t, h, v)) {
		t.Fatal("recovery silently lost setgid or altered the live fallback")
	}
}

func TestArchiveRunbookStopsAtEveryFailedGate(t *testing.T) {
	const dockerShim = `#!/bin/sh
set -eu
case "$1" in
stop)
  printf '%s\n' stop >>"$trace"; test "$fault" != stop ;;
inspect)
  case "$3" in
  *State.Status*)
    if ! test -e "$trace"; then
      printf '%s\n' state >>"$trace"; echo 'running 0'
    else
      printf '%s\n' state >>"$trace"
      case "$fault" in live) echo 'running 0';; nonclean) echo 'exited 1';; *) echo 'exited 0';; esac
    fi ;;
  *) printf '%s\n' mount >>"$trace"; echo "$volume" ;;
  esac ;;
volume)
  case "$2" in
  inspect) test "$3" = "$volume" ;;
  create) printf '%s\n' create >>"$trace"; echo restored ;;
  rm) printf '%s\n' rm >>"$trace" ;;
  esac ;;
run)
  for script; do
    case "$script" in
    type=bind,source=*,target=/backup*) backup=${script#type=bind,source=}; backup=${backup%%,target=*} ;;
    esac
  done
  case "$script" in
  *'-cpf /backup/config.tar.part'*) export phase=archive ;;
  *) export phase=restore ;;
  esac
  # Run the actual helper shell and inject faults at its tar boundary.
  script=$(printf '%s\n' "$script" | sed -e "s@/config\\([ /)]\\|$\\)@$config\\1@g" -e "s@/backup@$backup@g")
  /bin/sh -ec "$script" ;;
*) exit 12 ;;
esac
`
	const tarShim = `#!/bin/sh
set -eu
case "$2" in
-cpf) step=create-archive; printf 'partial' >"$3" ;;
-xpf)
  step=extract
  lock="$config/.railway-magpie.lock"
  case "$fault" in
    dirty-fence) printf 1 >"$lock" ;;
    replaced-fence) mv "$lock" "$config/real-lock"; ln -s real-lock "$lock" ;;
  esac ;;
-df) step=verify-$phase ;;
*) exit 13 ;;
esac
printf '%s\n' "$step" >>"$trace"
test "$step" != "$fault"
`
	for _, tc := range []struct{ heading, fault, want string }{
		{archiveHeading, "stop", "state stop"},
		{archiveHeading, "live", "state stop state"},
		{archiveHeading, "nonclean", "state stop state"},
		{archiveHeading, "create-archive", "state stop state mount create-archive"},
		{archiveHeading, "verify-archive", "state stop state mount create-archive verify-archive"},
		{restoreHeading, "checksum", "create rm"},
		{restoreHeading, "extract", "create extract rm"},
		{restoreHeading, "verify-restore", "create extract verify-restore rm"},
		{restoreHeading, "dirty-fence", "create extract verify-restore rm"},
		{restoreHeading, "replaced-fence", "create extract verify-restore rm"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			dir := t.TempDir()
			for name, script := range map[string]string{
				"docker": dockerShim, "tar": tarShim, "find": "#!/bin/sh\nexit 0\n", "stat": "#!/bin/sh\necho '0:65532 640 1 1'\n",
			} {
				writeFixture(t, filepath.Join(dir, name), script, 0755)
			}
			config := filepath.Join(dir, "config")
			if err := os.Mkdir(config, 0700); err != nil {
				t.Fatal("cannot create runbook mount fixture")
			}
			writeFixture(t, filepath.Join(config, ".railway-magpie.lock"), "0", 0640)
			writeFixture(t, filepath.Join(dir, "config.tar"), "", 0600)
			checksum := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855  config.tar\n"
			if tc.fault == "checksum" {
				checksum = "wrong checksum\n"
			}
			writeFixture(t, filepath.Join(dir, "config.tar.sha256"), checksum, 0600)
			trace := filepath.Join(dir, "trace")
			// No -e on the caller: the pasted block must own its fail-fast behavior.
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", runbookSnippet(t, tc.heading))
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "name=writer", "volume=source", "image=derivative",
				"config="+config, "backup_dir="+dir, "TMPDIR="+dir, "fault="+tc.fault, "trace="+trace)
			out, err := cmd.Output()
			if err == nil || bytes.Contains(out, []byte("Verified")) {
				t.Fatal("failed runbook announced a verified recovery result")
			}
			steps, err := os.ReadFile(trace)
			parts, globErr := filepath.Glob(filepath.Join(dir, "tmp.*", "config.tar.part"))
			if globErr != nil || len(parts) != 0 {
				t.Fatal("runbook left a partial archive behind")
			}
			if err != nil || strings.Join(strings.Fields(string(steps)), " ") != tc.want {
				t.Fatalf("runbook traversed the wrong recovery gates: %q", steps)
			}
		})
	}
}

func TestNativeUpdateHookBeforeAndAfterOfflineRecovery(t *testing.T) {
	const hook = "http://127.0.0.1:8081/contract-hook"
	const token = "fixture-native-update-token-2026"
	h := newLab(t)
	h.logValues = append(h.logValues, hook, token)
	fixture := h.launchFixture(t, "--network", "none")
	o := options{key: &webKeyInput, network: "container:" + fixture, noPublish: true,
		extra: []string{"-e", "MAGPIE_UPDATE_FEED=http://127.0.0.1:8081/contract-update-feed"}}
	type nativeUpdate struct {
		State, Latest, Stuck string
		Hook                 *struct{ Host, State string }
	}
	call := func(a *app, method, path, body string) nativeUpdate {
		t.Helper()
		out := nativeLoopbackAdmin(t, a, method, path, body)
		var state nativeUpdate
		if json.Unmarshal(out, &state) != nil {
			t.Fatal("native updater returned invalid JSON")
		}
		return state
	}
	trigger := func(a *app, hooked bool) {
		t.Helper()
		const release = "0.1.999999"
		before := events(t, fixture)
		call(a, "POST", "/api/update/check", `{}`)
		var found nativeUpdate
		eventually(t, 4*time.Second, "native updater accepted the synthetic release", func() bool {
			found = call(a, "GET", "/api/update", "")
			return found.State == "available" && found.Latest == release
		})
		if events(t, fixture).FeedCalls <= before.FeedCalls || (found.Hook != nil) != hooked {
			t.Fatal("latest release did not come from the isolated feed or had the wrong hook state")
		}
		afterInstall := call(a, "POST", "/api/update/install", `{}`)
		if hooked {
			eventually(t, 4*time.Second, "native hook delivered verified credentials and release", func() bool {
				got := call(a, "GET", "/api/update", "")
				return got.Hook != nil && got.Hook.State == "sent" && events(t, fixture).VerifiedHookCalls == before.VerifiedHookCalls+1
			})
			if events(t, fixture).HookCalls != before.HookCalls+1 {
				t.Fatal("native update did not send exactly one hook")
			}
		} else if afterInstall.State != "available" || afterInstall.Latest != release || afterInstall.Stuck != "container" || afterInstall.Hook != nil || events(t, fixture).HookCalls != before.HookCalls {
			t.Fatal("recovered updater did not take the native no-hook container branch")
		}
	}
	ready := func(a *app) {
		eventually(t, 7*time.Second, "readiness inside loopback-only namespace", func() bool {
			_, err := docker(t.Context(), "", "exec", a.id, "/usr/local/bin/railway-magpie", "healthcheck")
			return err == nil
		})
	}
	controlVolume := h.volume(t)
	seedHookSettings(t, h, controlVolume, `{"noAutoUpdate":true,"searchCount":17}`)
	control := h.start(t, controlVolume, o)
	ready(control)
	nativeLoopbackAdmin(t, control, "POST", "/api/settings/update-hook", fmt.Sprintf(`{"hook":%q,"token":%q}`, hook, token))
	trigger(control, true)
	imported := h.archive(t, control)
	control.remove(t)
	// Only the disposable control was ever launched with the hook present.
	h.requireHookRecovery(t, imported, "saved update hook removed", false)
	o.extra = append(o.extra, "-e", "MAGPIE_UPDATE_HOOK="+hook, "-e", "MAGPIE_UPDATE_HOOK_TOKEN="+token)
	recovered := h.start(t, imported, o)
	ready(recovered)
	before := events(t, fixture)
	trigger(recovered, false)
	recovered.stop(t)
	if events(t, fixture).HookCalls != before.HookCalls {
		t.Fatal("a delayed hook call escaped the recovered native updater")
	}
}

func nativeLoopbackAdmin(t *testing.T, a *app, method, path, body string) []byte {
	t.Helper()
	const script = `umask 077
	jar=$(mktemp); trap 'rm -f "$jar"' EXIT
	base=http://localhost:8080
	code=$(curl -4fsS --noproxy '*' --max-time 2 -o /dev/null -w '%{http_code}' -c "$jar" --data-urlencode 'key@-' -d 'back=/' "$base/_magpie/sign-in")
	test "$code" = 303
	if [ "$1" = POST ]; then
		curl -4fsS --noproxy '*' --max-time 2 -b "$jar" -H "Origin: $base" -H 'Content-Type: application/json' --data "$3" "$base$2"
	else
		curl -4fsS --noproxy '*' --max-time 2 -b "$jar" "$base$2"
	fi`
	return requireDocker(t, "authenticated native loopback update API", webKey, "exec", "-i", "--user", "65532:65532",
		a.id, "/bin/sh", "-ec", script, "--", method, path, body)
}
