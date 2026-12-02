package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	stateRoot       = "/config"
	lockName        = ".railway-magpie.lock"
	runtimeID       = 65532
	pathOnly        = 0x200000 // Linux O_PATH: inspect arbitrary nodes without opening devices/FIFOs.
	prSetNoNewPrivs = 38
	maxStore        = 8 << 20
)

var managed = [...]string{"magpie", "home", "cache", "data", "state"}
var stateEnv = [...]string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"}

func validKey(key string) bool {
	if len(key) < 16 {
		return false
	}
	for _, c := range []byte(key) {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0) {
			return false
		}
	}
	return true
}

func publicPort() (string, bool) {
	p, present := os.LookupEnv("PORT")
	if !present {
		return "8080", true
	}
	if len(p) == 0 || len(p) > 5 {
		return "", false
	}
	for _, c := range []byte(p) {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	n, _ := strconv.Atoi(p)
	return strconv.Itoa(n), n >= 1024 && n <= 65535 && n != 3425 && n != 3430
}

func canonicalURL(value string) bool {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || u.ForceQuery || strings.ContainsAny(value, "?#") || (u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return false
	}
	host := u.Hostname()
	if host == "" || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	for label := range strings.SplitSeq(strings.TrimSuffix(host, "."), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range []byte(label) {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return !strings.HasPrefix(u.Host, "[")
}

func viewEnv(root string) []string {
	env := make([]string, 0, len(stateEnv))
	for i, sub := range [...]string{"home", "", "cache", "data", "state"} {
		env = append(env, stateEnv[i]+"="+filepath.Join(root, sub))
	}
	return env
}

func backendEnv() []string {
	blocked := map[string]bool{
		"MAGPIE_ADDR": true, "MAGPIE_DRAIN": true,
		"MAGPIE_WEB_SIGN_IN": true, "MAGPIE_WEB_RUNKEY": true, "MAGPIE_TRUST_PROXY": true,
		"MAGPIE_TLS_CERT": true, "MAGPIE_TLS_KEY": true, "MAGPIE_WEB_URL": true,
		"LAZYCAT_APP_DOMAIN": true, "MAGPIE_UPDATE_HOOK": true, "MAGPIE_UPDATE_HOOK_TOKEN": true,
		"MAGPIE_PUBLIC_URL": true,
	}
	for _, key := range stateEnv {
		blocked[key] = true
	}
	env := os.Environ()
	out := env[:0]
	for _, entry := range env {
		k, _, _ := strings.Cut(entry, "=")
		if !blocked[k] {
			out = append(out, entry)
		}
	}
	out = append(out, viewEnv(stateRoot)...)
	out = append(out, "MAGPIE_ADDR=127.0.0.1:3425", "MAGPIE_DRAIN=20")
	if value, set := os.LookupEnv("MAGPIE_PUBLIC_URL"); set {
		if canonicalURL(value) {
			out = append(out, "MAGPIE_PUBLIC_URL="+value)
		} else {
			event("invalid public URL ignored")
		}
	}
	return out
}

func mountWritable(info, mountID, target string) bool {
	for line := range strings.SplitSeq(info, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		f, g := strings.Fields(left), strings.Fields(right)
		if len(f) < 6 || len(g) < 3 || f[0] != mountID {
			continue
		}
		return f[4] == target && hasOption(f[5], "rw") && hasOption(g[2], "rw") && g[0] != "tmpfs" && g[0] != "ramfs"
	}
	return false
}

func hasOption(options, key string) bool {
	for value := range strings.SplitSeq(options, ",") {
		if value == key {
			return true
		}
	}
	return false
}

func fdPath(fd int) string { return "/proc/self/fd/" + strconv.Itoa(fd) }

func fdMount(fd int) string {
	b, err := os.ReadFile("/proc/self/fdinfo/" + strconv.Itoa(fd))
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		if value, ok := strings.CutPrefix(line, "mnt_id:"); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func openMount() (int, error) {
	if os.Getenv("RAILWAY_VOLUME_NAME") == "" || os.Getenv("RAILWAY_VOLUME_MOUNT_PATH") != stateRoot {
		return -1, errMount
	}
	fd, err := syscall.Open(stateRoot, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, errMount
	}
	data, err := os.ReadFile("/proc/self/mountinfo")
	var fs syscall.Statfs_t
	if err != nil || syscall.Fstatfs(fd, &fs) != nil || fs.Type == 0x01021994 || fs.Type == 0x858458f6 || !mountWritable(string(data), fdMount(fd), stateRoot) {
		syscall.Close(fd)
		return -1, errMount
	}
	return fd, nil
}

var (
	errMount       = errors.New("required writable /config volume unavailable")
	errLock        = errors.New("volume lock unavailable")
	errWriterFence = errors.New("previous writer teardown not verified; keep volume offline")
	errDirectory   = errors.New("invalid managed directory")
	errWrite       = errors.New("managed directory not writable")
	errCredentials = errors.New("credential verification failed")
	errStore       = errors.New("invalid core store")
	errNative      = errors.New("native core store validation failed")
)

func statFD(fd int) (syscall.Stat_t, error) {
	var st syscall.Stat_t
	err := syscall.Fstat(fd, &st)
	return st, err
}

func sameNode(a, b syscall.Stat_t) bool { return a.Ino == b.Ino && a.Dev == b.Dev }
func singleRegular(st syscall.Stat_t) bool {
	return st.Mode&syscall.S_IFMT == syscall.S_IFREG && st.Nlink == 1
}

func inspectAt(parent int, name string) (int, syscall.Stat_t, error) {
	fd, err := syscall.Openat(parent, name, pathOnly|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, syscall.Stat_t{}, err
	}
	st, err := statFD(fd)
	if err != nil {
		syscall.Close(fd)
		return -1, st, err
	}
	return fd, st, nil
}

func linkedAt(parent int, name string, fd int, typical bool) bool {
	cur, entry, err := inspectAt(parent, name)
	if err != nil {
		return false
	}
	defer syscall.Close(cur)
	st, err := statFD(fd)
	if err != nil || !singleRegular(st) || !singleRegular(entry) || !sameNode(st, entry) {
		return false
	}
	id := fdMount(parent)
	return id != "" && id == fdMount(cur) && id == fdMount(fd) && (!typical || lockMetadata(st))
}

func lockMetadata(st syscall.Stat_t) bool {
	return st.Uid == 0 && st.Gid == runtimeID && st.Mode&07777 == 0640
}

func lockMount(root int) error {
	if syscall.Flock(root, syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errLock
	}
	return nil
}

// The stable lock's first byte is a crash fence. Empty is the legacy clean
// state. Sync '1' before fork, and write '0' only after all old writers are
// gone. PID 1 can lose its fds before the kernel kills its other processes.
func checkWriterFence(fd int) error {
	var b [2]byte
	n, err := syscall.Pread(fd, b[:], 0)
	if err != nil || n != 0 && !(n == 1 && b[0] == '0') {
		return errWriterFence
	}
	return nil
}

func setWriterFence(fd int, state byte) error {
	n, err := syscall.Pwrite(fd, []byte{state}, 0)
	if err != nil || n != 1 || syscall.Fsync(fd) != nil {
		return errWriterFence
	}
	return nil
}

// The mount flock covers volumes with no lock or a legacy unreadable lock.
// If the current stable inode exists, hold both locks through maintenance.
// Older and out-of-band writers still must be stopped.
func lockOfflineFence(root int) (int, error) {
	ref, st, err := inspectAt(root, lockName)
	if err == syscall.ENOENT {
		return -1, nil
	}
	if err != nil {
		return -1, errLock
	}
	defer syscall.Close(ref)
	if !singleRegular(st) || st.Uid != 0 || fdMount(root) != fdMount(ref) {
		return -1, errLock
	}
	if st.Gid == 0 && st.Mode&07777 == 0600 && st.Size == 0 {
		return -1, nil
	}
	if !lockMetadata(st) {
		return -1, errLock
	}
	fd, err := syscall.Open(fdPath(ref), syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, errLock
	}
	if err := flockStable(root, fd, true); err != nil {
		syscall.Close(fd)
		return -1, err
	}
	if err := checkWriterFence(fd); err != nil {
		syscall.Close(fd)
		return -1, err
	}
	return fd, nil
}

func flockStable(root, fd int, typical bool) error {
	if !linkedAt(root, lockName, fd, typical) || syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB) != nil || !linkedAt(root, lockName, fd, typical) {
		return errLock
	}
	return nil
}

func acquireLock(root int) (int, error) {
	fd, err := syscall.Openat(root, lockName, syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC|syscall.O_CREAT|syscall.O_EXCL, 0600)
	if err == syscall.EEXIST {
		ref, st, openErr := inspectAt(root, lockName)
		if openErr != nil {
			return -1, errLock
		}
		defer syscall.Close(ref)
		if !singleRegular(st) || st.Uid != 0 || !lockMetadata(st) && !(st.Gid == 0 && st.Mode&07777 == 0600) || fdMount(root) != fdMount(ref) {
			return -1, errLock
		}
		fd, err = syscall.Open(fdPath(ref), syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	}
	if err != nil {
		return -1, errLock
	}
	if flockStable(root, fd, false) != nil {
		syscall.Close(fd)
		return -1, errLock
	}
	return fd, nil
}

func metadata(fd int, uid, gid int, mode uint32) error {
	st, err := statFD(fd)
	if err != nil {
		return err
	}
	if st.Uid != uint32(uid) || st.Gid != uint32(gid) {
		if err := syscall.Fchown(fd, uid, gid); err != nil {
			return err
		}
	}
	if st.Mode&07777 != mode {
		return syscall.Fchmod(fd, mode)
	}
	return nil
}

func managedAt(root int, name string, create bool) (int, error) {
	const flags = syscall.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_DIRECTORY | syscall.O_CLOEXEC
	fd, err := syscall.Openat(root, name, flags, 0)
	if err == syscall.ENOENT && create {
		if err = syscall.Mkdirat(root, name, 0700); err == nil || err == syscall.EEXIST {
			fd, err = syscall.Openat(root, name, flags, 0)
		}
	}
	if err != nil {
		return -1, errDirectory
	}
	if id := fdMount(fd); id == "" || id != fdMount(root) {
		syscall.Close(fd)
		return -1, errDirectory
	}
	return fd, nil
}

func prepare(root, lock int) error {
	if metadata(lock, 0, runtimeID, 0640) != nil || !linkedAt(root, lockName, lock, true) {
		return errLock
	}
	if metadata(root, 0, runtimeID, 01770) != nil {
		return errDirectory
	}
	for _, name := range managed {
		fd, err := managedAt(root, name, true)
		if err != nil {
			return err
		}
		err = metadata(fd, runtimeID, runtimeID, 0700)
		syscall.Close(fd)
		if err != nil {
			return errDirectory
		}
	}
	return nil
}

func writeProbe(fd int) error {
	f, err := os.CreateTemp(fdPath(fd), ".railway-magpie-probe-")
	if err != nil {
		return errWrite
	}
	name := filepath.Base(f.Name())
	defer syscall.Unlinkat(fd, name)
	_, err = f.WriteString("probe\n")
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errWrite
	}
	if syscall.Renameat(fd, name, fd, name+".renamed") != nil {
		return errWrite
	}
	if syscall.Unlinkat(fd, name+".renamed") != nil {
		return errWrite
	}
	return nil
}

func dropGroupCredentials() error {
	if os.Geteuid() == 0 && (syscall.Setgroups(nil) != nil || syscall.Setresgid(runtimeID, runtimeID, runtimeID) != nil) {
		return errCredentials
	}
	return nil
}

func dropUserCredentials() error {
	if os.Geteuid() == 0 && syscall.Setresuid(runtimeID, runtimeID, runtimeID) != nil {
		return errCredentials
	}
	if err := setNoNewPrivileges(); err != nil {
		return err
	}
	return verifyCredentials(false)
}

func setNoNewPrivileges() error {
	if _, _, errno := syscall.AllThreadsSyscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); errno != 0 {
		return errCredentials
	}
	return nil
}

func verifyCredentials(allowPrimaryGroup bool) error {
	b, err := os.ReadFile("/proc/thread-self/status")
	if err != nil {
		return errCredentials
	}
	seen := 0
	for line := range strings.SplitSeq(string(b), "\n") {
		field, value, _ := strings.Cut(line, ":")
		switch field {
		case "Uid", "Gid":
			if strings.Join(strings.Fields(value), " ") != "65532 65532 65532 65532" {
				return errCredentials
			}
			seen++
		case "Groups":
			groups := strings.TrimSpace(value)
			if groups != "" && !(allowPrimaryGroup && groups == "65532") {
				return errCredentials
			}
			seen++
		case "CapInh", "CapPrm", "CapEff", "CapAmb":
			if strings.TrimSpace(value) != "0000000000000000" {
				return errCredentials
			}
			seen++
		case "NoNewPrivs":
			if strings.TrimSpace(value) != "1" {
				return errCredentials
			}
			seen++
		}
	}
	if seen != 8 {
		return errCredentials
	}
	return nil
}

func verifyWriterVolume(root, lock int) error {
	current, err := openMount()
	if err != nil {
		return err
	}
	defer syscall.Close(current)
	want, rootErr := statFD(root)
	got, currentErr := statFD(current)
	if rootErr != nil || currentErr != nil || !sameNode(want, got) || fdMount(root) != fdMount(current) {
		return errMount
	}
	if !linkedAt(current, lockName, lock, true) {
		return errLock
	}
	return nil
}

type store struct {
	name  string
	shape byte
	args  []string
}

var stores = [...]store{
	{"settings.json", '{', []string{"settings", "list", "--json"}},
	{"providers.json", '{', []string{"providers"}},
	{"caller-keys.json", '[', []string{"gateway-key", "list"}},
}

func (s store) valid(data []byte) bool {
	if s.shape == '{' {
		data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	}
	data = bytes.Trim(data, " \t\r\n")
	if len(data) == 0 || data[0] != s.shape || !utf8.Valid(data) || !json.Valid(data) {
		return false
	}
	if s.shape == '[' {
		// With framing validated, check only the first byte of each top-level element.
		depth, quoted, escaped, expect := 0, false, false, true
		for _, c := range data[1:] {
			if quoted {
				if c == '"' && !escaped {
					quoted = false
				}
				escaped = c == '\\' && !escaped
				continue
			}
			if depth == 0 && expect {
				switch c {
				case ' ', '\t', '\r', '\n':
					continue
				case ']':
					return true
				case '{':
					expect = false
				default:
					return false
				}
			}
			switch c {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			case '"':
				quoted = true
			case ',':
				expect = depth == 0
			}
		}
	}
	return true
}

func readStoreAt(dir int, s store) ([]byte, error) {
	bak, bst, berr := inspectAt(dir, s.name+".bak")
	if berr == nil {
		syscall.Close(bak)
		if bst.Mode&syscall.S_IFMT != syscall.S_IFREG {
			return nil, errStore
		}
	} else if berr != syscall.ENOENT {
		return nil, errStore
	}
	data, _, err := readCoreFile(dir, s.name, s)
	if err == syscall.ENOENT && berr == syscall.ENOENT {
		return nil, nil
	}
	if err != nil {
		return nil, errStore
	}
	return data, nil
}

func readCoreFile(dir int, name string, s store) ([]byte, syscall.Stat_t, error) {
	ref, st, err := inspectAt(dir, name)
	if err != nil {
		return nil, st, err
	}
	defer syscall.Close(ref)
	if !singleRegular(st) || st.Size > maxStore || fdMount(dir) != fdMount(ref) {
		return nil, st, errStore
	}
	fd, err := syscall.Open(fdPath(ref), syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, st, errStore
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxStore+1))
	after, statErr := statFD(fd)
	if err != nil || len(data) > maxStore || statErr != nil || !sameSnapshot(st, after) || !linkedAt(dir, name, fd, false) || !s.valid(data) {
		return nil, st, errStore
	}
	return data, st, nil
}

func validateNative(ctx context.Context, binary string, s store, data []byte) (result error) {
	root, err := os.MkdirTemp("/tmp", "railway-magpie-validation-")
	if err != nil {
		return errNative
	}
	defer func() {
		if os.RemoveAll(root) != nil {
			result = errNative
		}
	}()
	for _, sub := range managed {
		if os.Mkdir(filepath.Join(root, sub), 0700) != nil {
			return errNative
		}
	}
	if os.WriteFile(filepath.Join(root, "magpie", s.name), data, 0600) != nil {
		return errNative
	}
	cmd := exec.CommandContext(ctx, binary, s.args...)
	cmd.Dir = root
	cmd.Env = append(viewEnv(root), "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	// Nil output streams are connected directly to /dev/null by os/exec.
	if cmd.Run() != nil {
		return errNative
	}
	return nil
}

func preflight(ctx context.Context, root int) error {
	if err := writeProbe(root); err != nil {
		return err
	}
	for _, name := range managed {
		fd, err := managedAt(root, name, false)
		if err != nil {
			return err
		}
		err = writeProbe(fd)
		if err == nil && name == "magpie" {
			err = validateStores(ctx, fd)
		}
		syscall.Close(fd)
		if err != nil {
			return err
		}
	}
	return nil
}

func validateStores(ctx context.Context, fd int) error {
	for _, s := range stores {
		data, err := readStoreAt(fd, s)
		if err != nil {
			return err
		}
		if data == nil {
			continue
		}
		deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = validateNative(deadline, "/magpie", s, data)
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}
