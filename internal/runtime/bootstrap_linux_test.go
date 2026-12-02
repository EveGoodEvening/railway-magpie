package runtime

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestInputs(t *testing.T) {
	for _, key := range []string{"", "123456789012345", "0123456789abcdef\n", "0123456789abc def", "0123456789abcdefé"} {
		if validKey(key) {
			t.Fatal("invalid key accepted")
		}
	}
	if !validKey("AZaz0123456-._~9") {
		t.Fatal("valid key rejected")
	}
	for _, port := range []string{"", "1023", "3425", "3430", "65536", "-8080", "+8080", " 8080", "8080\n"} {
		t.Setenv("PORT", port)
		if _, ok := publicPort(); ok {
			t.Fatal("invalid port accepted")
		}
	}
	t.Setenv("PORT", "49152")
	if got, ok := publicPort(); !ok || got != "49152" {
		t.Fatal("valid port rejected")
	}
	for _, value := range []string{"https://${{RAILWAY_PUBLIC_DOMAIN}}", "http://magpie.example/", "https://someone@magpie.example", "https://magpie.example/?", "https://magpie.example/#", "https://magpie.example/sub", "https://magpie.example:", "https://magpie.example:65536", "https://bad+host"} {
		if canonicalURL(value) {
			t.Fatal("invalid public URL accepted")
		}
	}
	for _, value := range []string{"https://magpie.example", "https://magpie.example:443/", "https://[::1]:443/"} {
		if !canonicalURL(value) {
			t.Fatal("valid public URL rejected")
		}
	}
}

func TestMountInfo(t *testing.T) {
	for _, tc := range []struct {
		row  string
		pass bool
	}{
		{"9 8 8:1 /some/root /config rw,nosuid - ext4 /dev/x rw", true},
		{"9 8 8:1 / /config ro - ext4 /dev/x rw", false},
		{"9 8 8:1 / /config rw - ext4 /dev/x ro", false},
		{"9 8 8:1 / /config rw - tmpfs tmpfs rw", false},
		{"9 8 8:1 / /config rw - ramfs ramfs rw", false},
		{"8 7 8:1 / /config rw - ext4 /dev/x rw", false},
		{"9 8 8:1 / /configish rw - ext4 /dev/x rw", false},
		{"9 8 8:1 / /config rw ext4 /dev/x rw", false},
	} {
		if mountWritable(tc.row, "9", "/config") != tc.pass {
			t.Errorf("wrong result for %q", tc.row)
		}
	}
}

func testDir(t *testing.T, name string) (string, int) {
	t.Helper()
	path := t.TempDir()
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_DIRECTORY, 0)
	if err != nil {
		t.Fatalf("open %s test directory: %v", name, err)
	}
	t.Cleanup(func() { syscall.Close(fd) })
	return path, fd
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestStableLock(t *testing.T) {
	path, root := testDir(t, "lock")
	first, err := acquireLock(root)
	must(t, err)
	defer syscall.Close(first)
	if fd, err := acquireLock(root); err == nil {
		syscall.Close(fd)
		t.Fatal("competing description acquired lock")
	}
	must(t, os.Rename(filepath.Join(path, lockName), filepath.Join(path, "moved")))
	must(t, os.WriteFile(filepath.Join(path, lockName), nil, 0600))
	if linkedAt(root, lockName, first, false) {
		t.Fatal("replacement inode matched locked descriptor")
	}
}

func TestUntrustedNodes(t *testing.T) {
	for _, kind := range []string{"symlink", "directory", "fifo", "hardlink", "device"} {
		t.Run(kind, func(t *testing.T) {
			path, fd := testDir(t, kind)
			for _, name := range []string{lockName, stores[0].name} {
				at := filepath.Join(path, name)
				switch kind {
				case "symlink":
					must(t, os.Symlink("outside", at))
				case "directory":
					must(t, os.Mkdir(at, 0700))
				case "fifo":
					must(t, syscall.Mkfifo(at, 0600))
				case "device":
					if err := syscall.Mknod(at, syscall.S_IFCHR|0600, 0x103); err == syscall.EPERM {
						t.Skip("device creation prohibited by host")
					} else {
						must(t, err)
					}
				case "hardlink":
					outside := filepath.Join(path, "other-"+name)
					must(t, os.WriteFile(outside, []byte("{}"), 0600))
					must(t, os.Link(outside, at))
				}
			}
			if got, err := acquireLock(fd); err == nil {
				syscall.Close(got)
				t.Fatal("unsafe lock accepted")
			}
			if _, err := readStoreAt(fd, stores[0]); !errors.Is(err, errStore) {
				t.Fatal("unsafe store accepted")
			}
		})
	}
}

func TestManagedDirectoryUsesOpenedDescriptor(t *testing.T) {
	path, root := testDir(t, "managed")
	d, err := managedAt(root, "managed", true)
	must(t, err)
	defer syscall.Close(d)
	must(t, os.Rename(filepath.Join(path, "managed"), filepath.Join(path, "moved")))
	must(t, os.Mkdir(filepath.Join(path, "outside"), 0755))
	must(t, os.Symlink("outside", filepath.Join(path, "managed")))
	if fd, err := managedAt(root, "managed", false); err == nil {
		syscall.Close(fd)
		t.Fatal("managed symlink was followed")
	}
	must(t, writeProbe(d))
	for _, sub := range []string{"outside", "moved"} {
		entries, err := os.ReadDir(filepath.Join(path, sub))
		must(t, err)
		if len(entries) != 0 {
			t.Fatal("probe left durable bytes")
		}
	}
}

func TestCoreStoreFramingAndBounds(t *testing.T) {
	for _, s := range stores {
		t.Run(s.name, func(t *testing.T) {
			good := "{}"
			if s.shape == '[' {
				good = `[{"nested":["escaped\\\"[",true]},{},{}]`
			}
			for _, row := range []string{"", " \t\r\n", "null", "{", "[", good + "\x00", good + "oops", good + " {}", `{"bad":"` + string([]byte{0xff}) + `"}`, "\ufeff\ufeff" + good} {
				if s.valid([]byte(row)) {
					t.Fatal("invalid JSON framing accepted")
				}
			}
			if !s.valid([]byte(" \t"+good+"\r\n")) || s.valid([]byte("\ufeff"+good)) != (s.shape == '{') {
				t.Fatal("valid framing/BOM policy mismatch")
			}
			if s.shape == '[' {
				for _, val := range []string{"[null]", "[3]", `[{} , []]`, "{}"} {
					if s.valid([]byte(val)) {
						t.Fatal("non-object caller item accepted")
					}
				}
				good = "[]"
			} else if s.valid([]byte("[]")) {
				t.Fatal("wrong top-level shape accepted")
			}
			path, fd := testDir(t, s.name)
			primary := filepath.Join(path, s.name)
			bak := primary + ".bak"
			if got, err := readStoreAt(fd, s); got != nil || err != nil {
				t.Fatal("missing new store rejected")
			}
			must(t, os.WriteFile(bak, []byte(good), 0600))
			if _, err := readStoreAt(fd, s); err == nil {
				t.Fatal("backup-only store accepted")
			}
			data := append([]byte(good), bytes.Repeat([]byte(" "), maxStore-len(good))...)
			must(t, os.WriteFile(primary, data, 0600))
			if got, err := readStoreAt(fd, s); err != nil || !bytes.Equal(got, data) {
				t.Fatal("exact size boundary rejected")
			}
			must(t, os.WriteFile(primary, append(data, ' '), 0600))
			if _, err := readStoreAt(fd, s); err == nil {
				t.Fatal("oversized primary accepted")
			}
			must(t, os.WriteFile(primary, []byte("\x00"), 0600))
			if _, err := readStoreAt(fd, s); err == nil {
				t.Fatal("backup rescued invalid primary")
			}
			must(t, os.WriteFile(primary, []byte(good), 0600))
			must(t, os.Remove(bak))
			must(t, os.Symlink(s.name, bak))
			if _, err := readStoreAt(fd, s); err == nil {
				t.Fatal("linked backup accepted")
			}
		})
	}
}

func TestNativeValidationIsolationAndDeadline(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "validator")
	s := store{"isolated.json", '{', nil}
	for _, tc := range []struct {
		script  string
		failure bool
		budget  time.Duration
	}{
		{`test "$PWD" = "$XDG_CONFIG_HOME" && test "$HOME" = "$PWD/home" && test -f magpie/isolated.json && test "$(stat -c %a magpie/isolated.json)" = 600 && test ! -e magpie/isolated.json.bak && test ! -e magpie/settings.json`, false, time.Second},
		{`exit 7`, true, time.Second},
		{`exec /bin/sleep 10`, true, 30 * time.Millisecond},
	} {
		must(t, os.WriteFile(bin, []byte("#!/bin/sh\n"+tc.script+"\n"), 0700))
		ctx, cancel := context.WithTimeout(t.Context(), tc.budget)
		start := time.Now()
		err := validateNative(ctx, bin, s, []byte("{}"))
		cancel()
		if (err != nil) != tc.failure || time.Since(start) > 2*time.Second {
			t.Fatal("native validation result/deadline mismatch")
		}
	}
}

func TestBackendEnvironment(t *testing.T) {
	for _, k := range []string{"MAGPIE_WEB_SIGN_IN", "MAGPIE_WEB_RUNKEY", "MAGPIE_TRUST_PROXY", "MAGPIE_TLS_CERT", "MAGPIE_TLS_KEY", "MAGPIE_WEB_URL", "LAZYCAT_APP_DOMAIN", "MAGPIE_UPDATE_HOOK", "MAGPIE_UPDATE_HOOK_TOKEN", "MAGPIE_PUBLIC_URL", "MAGPIE_ADDR", "MAGPIE_DRAIN", "HOME"} {
		t.Setenv(k, "untrusted-sentinel")
	}
	env := strings.Join(backendEnv(), "\n")
	if strings.Contains(env, "untrusted-sentinel") || !strings.Contains(env, "HOME=/config/home\n") || !strings.Contains(env, "MAGPIE_ADDR=127.0.0.1:3425\n") || !strings.HasSuffix(env, "MAGPIE_DRAIN=20") {
		t.Fatal("unsafe child environment")
	}
}
