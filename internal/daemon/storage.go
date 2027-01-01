// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

// storageLock is the lock file of --storage-path (lockStorage).
const storageLock = "storage.lock"

// lockStorage takes the instance lock of the storage directory: one daemon at
// a time works on it. go-fabric locks each store at its open; this one comes
// before anything else in the directory is touched, the snapshots of a backup
// that runs and the settings files' leftovers. The kernel frees it when the
// process ends, however it ends. The file stays: removing one another start is
// about to lock would let two of them hold a lock each.
func lockStorage(dir string) (release func(), err error) {
	path := filepath.Join(dir, storageLock)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // G304: the operator's --storage-path
	if errors.Is(err, syscall.EROFS) {
		// A file system mounted read-only after an error still takes the lock.
		if ro, oerr := os.Open(path); oerr == nil { //nolint:gosec // as above
			f, err = ro, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("--storage-path: %w", err)
	}
	held, err := lockFD(f)
	if held {
		err = fmt.Errorf("--storage-path %s is in use by another fabric-server", dir)
	} else if err != nil {
		err = fmt.Errorf("--storage-path: lock %s: %w", path, err)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// tidySettings makes the settings files of --storage-path (settingsFiles) the
// daemon's alone, once lockStorage holds the directory: a temporary file a
// write left when the process or the host ended (settingsLeftover) is removed,
// since it may hold a clear copy of what was deleted or sealed since; and one group or
// others may read (a restored or copied file) is tightened to 0600. A file
// that does not go or does not tighten is kept with a warning.
func tidySettings(dir string, log *slog.Logger) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("--storage-path: %w", err)
	}
	removed := false
	for _, e := range entries {
		name := e.Name()
		path := filepath.Join(dir, name)
		if e.Type().IsRegular() && settingsLeftover(name) {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				log.Warn("fabricserver.storage.leftover_kept", slog.String("file", name), slog.Any("error", err),
					slog.String("reason", "a write of the settings file did not end, and its temporary file, which may hold secrets in clear, cannot be removed: remove it"))
				continue
			}
			removed = true
			log.Info("fabricserver.storage.leftover_removed", slog.String("file", name),
				slog.String("reason", "a write of the settings file did not end"))
			continue
		}
		if runtime.GOOS == "windows" || !slices.Contains(settingsFiles, name) {
			continue
		}
		fi, err := os.Stat(path)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 == 0 {
			continue // the file's own reader reports what is wrong with it
		}
		if err := os.Chmod(path, 0o600); err != nil {
			log.Warn("fabricserver.storage.open_file", slog.String("file", name), slog.String("mode", fi.Mode().Perm().String()), slog.Any("error", err))
			continue
		}
		log.Info("fabricserver.storage.tightened", slog.String("path", path), slog.String("was", fi.Mode().Perm().String()), slog.String("now", "-rw-------"))
	}
	if removed {
		return syncDir(dir)
	}
	return nil
}

// settingsLeftover reports whether name is a settings file's temporary one:
// <file>.tmp-<random> of writeFileAtomic, or <file>.tmp, as releases before
// 0.11.0 named server.json's and nodes.json's.
func settingsLeftover(name string) bool {
	return slices.ContainsFunc(settingsFiles, func(f string) bool {
		rest, ok := strings.CutPrefix(name, f+".tmp")
		return ok && (rest == "" || rest[0] == '-')
	})
}

// maxSecretFile bounds what is read of a file the operator names as a secret;
// a token or a key is far below it (this module's judgement).
const maxSecretFile = 64 << 10

// readSecretFile reads a file only its owner may read, through one handle: the
// file whose mode and owner fi states is the file read. A symbolic link is
// followed, as mounted secrets are links.
func readSecretFile(path string) (b []byte, fi fs.FileInfo, err error) {
	f, err := os.Open(path) //nolint:gosec // G304: the operator names the file
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	if fi, err = f.Stat(); err != nil {
		return nil, nil, err
	}
	// Windows has no group or other bits: Go reports 0666 or 0444 from the
	// read-only attribute (os.FileMode), so the check runs elsewhere only.
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		return nil, nil, fmt.Errorf("%s is readable by group or others (mode %v): chmod 600 it", path, fi.Mode().Perm())
	}
	if b, err = io.ReadAll(io.LimitReader(f, maxSecretFile+1)); err != nil {
		return nil, nil, err
	}
	if len(b) > maxSecretFile {
		return nil, nil, fmt.Errorf("%s is larger than %d bytes", path, maxSecretFile)
	}
	return b, fi, nil
}

// daemonUID is the daemon's user; a variable so a test can be another one.
var daemonUID = os.Getuid

// warnForeignOwner logs event when the secret file fi, read at path, belongs
// to another user than the daemon's: that user can read or replace it.
func warnForeignOwner(path string, fi fs.FileInfo, event string, log *slog.Logger) {
	if uid, ok := fileOwner(fi); ok && uid != daemonUID() {
		log.Warn(event, slog.String("path", path), slog.Int("owner", uid),
			slog.String("reason", "the file belongs to another user, who can read or replace it"))
	}
}
