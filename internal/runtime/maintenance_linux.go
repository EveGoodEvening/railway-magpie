package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
)

var (
	errHookNames     = errors.New("ambiguous top-level settings name")
	errHookPrimary   = errors.New("original settings rejected")
	errHookBackup    = errors.New("live settings backup not verified hook-free")
	errHookCandidate = errors.New("replacement settings rejected")
	errHookWrite     = errors.New("settings replacement failed before commit")
	errHookSync      = errors.New("settings replacement durability uncertain; keep writer stopped")
)

// ClearUpdateHook is an explicit, offline-only settings edit. The operator
// supplies the verified backup and stops all writers before invoking it.
func ClearUpdateHook() int {
	// Docker's explicit numeric USER can repeat the primary GID in Groups.
	// It grants no additional access; every other supplementary GID fails.
	if os.Geteuid() != runtimeID || setNoNewPrivileges() != nil || verifyCredentials(true) != nil {
		event("maintenance requires uid and gid 65532")
		return 1
	}
	interfaces, err := net.Interfaces()
	if err != nil || len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 {
		event("maintenance requires a network-disabled container")
		return 1
	}
	root, err := openMount()
	if err != nil {
		event(errMount.Error())
		return 1
	}
	defer syscall.Close(root)
	if err = lockMount(root); err != nil {
		event(err.Error())
		return 1
	}
	lock, err := lockOfflineFence(root)
	if err != nil {
		event(err.Error())
		return 1
	}
	if lock >= 0 {
		defer syscall.Close(lock)
	}
	dir, err := managedAt(root, "magpie", false)
	if err != nil {
		event(errDirectory.Error())
		return 1
	}
	defer syscall.Close(dir)
	changed, err := clearSavedHook(context.Background(), dir)
	if err != nil {
		event(err.Error())
		return 1
	}
	if changed {
		event("saved update hook removed")
	} else {
		event("saved update hook already absent")
	}
	return 0
}

func sameSnapshot(a, b syscall.Stat_t) bool {
	return sameNode(a, b) && a.Uid == b.Uid && a.Gid == b.Gid && a.Mode == b.Mode && a.Nlink == b.Nlink && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

func snapshotAt(dir int, name string, want syscall.Stat_t, absent bool) bool {
	fd, st, err := inspectAt(dir, name)
	if err != nil {
		return absent && err == syscall.ENOENT
	}
	defer syscall.Close(fd)
	return !absent && sameSnapshot(st, want) && fdMount(fd) == fdMount(dir)
}

// The equivalence classes are the same Unicode simple folds that
// encoding/json uses to match a top-level name to a struct field.
func foldedName(name string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, name)
}

type skippedValue struct{}

func (*skippedValue) UnmarshalJSON([]byte) error { return nil }

type hookInspection struct {
	members, active bool
	kept            [][]byte // raw ordered members, including the original value syntax
}

func inspectHooks(data []byte, keep bool) (hookInspection, error) {
	var out hookInspection
	if !stores[0].valid(data) {
		return out, errHookPrimary
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	d := json.NewDecoder(bytes.NewReader(data))
	if _, err := d.Token(); err != nil {
		return out, errHookPrimary
	}
	seen := make(map[string]struct{})
	for d.More() {
		start := d.InputOffset()
		tok, err := d.Token()
		name, ok := tok.(string)
		if err != nil || !ok {
			return out, errHookPrimary
		}
		fold := foldedName(name)
		if _, duplicate := seen[fold]; duplicate {
			return out, errHookNames
		}
		seen[fold] = struct{}{}
		if strings.EqualFold(name, "updateHook") || strings.EqualFold(name, "updateHookToken") {
			if name != "updateHook" && name != "updateHookToken" {
				return out, errHookNames
			}
			var value string
			if d.Decode(&value) != nil {
				return out, errHookPrimary
			}
			out.members = true
			out.active = out.active || strings.TrimSpace(value) != ""
			continue
		}
		var value skippedValue
		if d.Decode(&value) != nil {
			return out, errHookPrimary
		}
		if keep {
			out.kept = append(out.kept, bytes.TrimLeft(data[start:d.InputOffset()], ", \t\r\n"))
		}
	}
	return out, nil
}

func loadOfflineSettings(ctx context.Context, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return validateNative(ctx, "/magpie", stores[0], data)
}

func clearSavedHook(ctx context.Context, dir int) (bool, error) {
	s := stores[0]
	backupName := s.name + ".bak"
	original, originalStat, err := readCoreFile(dir, s.name, s)
	if err != nil && err != syscall.ENOENT {
		return false, errHookPrimary
	}
	backup, backupStat, err := readCoreFile(dir, backupName, s)
	backupAbsent := err == syscall.ENOENT
	if !backupAbsent {
		if err != nil || original == nil {
			return false, errHookBackup
		}
		info, err := inspectHooks(backup, false)
		if err != nil || info.active {
			return false, errHookBackup
		}
	}
	if original == nil {
		return false, nil
	}
	info, err := inspectHooks(original, true)
	if err != nil {
		return false, err
	}
	if loadOfflineSettings(ctx, original) != nil {
		return false, errHookPrimary
	}
	if !info.members {
		return false, nil
	}

	candidate := make([]byte, 0, len(original))
	if bytes.HasPrefix(original, []byte("\xef\xbb\xbf")) {
		candidate = append(candidate, "\xef\xbb\xbf"...)
	}
	candidate = append(candidate, '{')
	for i, member := range info.kept {
		if i != 0 {
			candidate = append(candidate, ',')
		}
		candidate = append(candidate, member...)
	}
	candidate = append(candidate, '}')

	temp, err := os.CreateTemp(fdPath(dir), ".railway-magpie-settings-")
	if err != nil {
		return false, errHookWrite
	}
	name := filepath.Base(temp.Name())
	defer temp.Close()
	committed := false
	defer func() {
		if !committed {
			syscall.Unlinkat(dir, name)
		}
	}()
	if _, err := temp.Write(candidate); err != nil {
		return false, errHookWrite
	}
	fd := int(temp.Fd())
	staged, err := statFD(fd)
	if err != nil {
		return false, errHookWrite
	}
	checked, err := inspectHooks(candidate, false)
	if err != nil || checked.members || checked.active || loadOfflineSettings(ctx, candidate) != nil {
		return false, errHookCandidate
	}

	if !snapshotAt(dir, name, staged, false) {
		return false, errHookWrite
	}
	if metadata(fd, int(originalStat.Uid), int(originalStat.Gid), originalStat.Mode&07777) != nil || temp.Sync() != nil {
		return false, errHookWrite
	}
	tempStat, err := statFD(fd)
	if err != nil || tempStat.Uid != originalStat.Uid || tempStat.Gid != originalStat.Gid || tempStat.Mode&07777 != originalStat.Mode&07777 ||
		!snapshotAt(dir, name, tempStat, false) || !snapshotAt(dir, s.name, originalStat, false) || !snapshotAt(dir, backupName, backupStat, backupAbsent) || syscall.Fsync(dir) != nil {
		return false, errHookWrite
	}
	if syscall.Renameat(dir, name, dir, s.name) != nil {
		return false, errHookWrite
	}
	committed = true
	if syscall.Fsync(dir) != nil {
		return true, errHookSync
	}
	return true, nil
}
