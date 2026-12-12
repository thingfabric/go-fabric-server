// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"thingfabric.dev/go-fabric/controller"
)

// The hot backup (#134): a consistent copy of every SQLite store under
// --storage-path, written while the daemon runs, so a supervisor can copy
// the directory without stopping it. The recipe is go-fabric's
// (docs/guides/persistence.md, "Hot backup of a running node", at
// v0.38.0): the pre-backup hook asks the daemon for the snapshots
// (POST /backup/snapshot), the backup leaves the live store files out
// (*.db, *-journal, *-wal, *-shm) and keeps the snapshots, the post-backup
// hook deletes them (DELETE /backup/snapshot), and a start adopts a
// snapshot only where its live store is missing — the state a restore
// leaves. The add-on wires it (addon/config.yaml backup: hot,
// backup_pre, backup_post, backup_exclude; script/backup-hook.sh).

// storeSuffix and snapshotSuffix name a store file and its snapshot,
// the store's file name with snapshotSuffix appended: bridge.db and
// bridge.db.snapshot (the family's one rule for a hot backup's snapshot,
// <store file>.snapshot). A snapshot's name lies outside the backup's
// exclusion of the live files (*.db and its companions).
const (
	storeSuffix    = ".db"
	snapshotSuffix = ".snapshot"
)

// snapshotFileSuffix ends every snapshot of a store: *.db.snapshot.
const snapshotFileSuffix = storeSuffix + snapshotSuffix

// storeCompanions are the files SQLite keeps beside a store: a hot
// journal or a write-ahead log belongs to the file of the same name.
var storeCompanions = []string{"-journal", "-wal", "-shm"}

// controllerStore is the controller's database under --storage-path.
const controllerStore = "fabric-server.db"

// snapshotName is the snapshot of the store file name.
func snapshotName(store string) string {
	return store + snapshotSuffix
}

// snapshotTimeout bounds one backup's snapshots: each waits for a
// lifecycle in progress, and a supervisor's hook must not hang.
const snapshotTimeout = 2 * time.Minute

// hotBackup writes and removes the snapshots of the stores under dir.
// The controller and the node lifecycle are set once they run (nil: none
// runs); a store whose owner does not run is closed and copied as it is.
type hotBackup struct {
	dir string
	log *slog.Logger
	// mu serialises the backups: one snapshot per store and backup
	// (go-fabric's guide: snapshots back to back can keep a writer past
	// the busy timeout in the rollback-journal mode).
	mu   sync.Mutex
	ctl  *controller.Controller
	life *nodeLifecycle
}

// snapshot writes the snapshot of every store file in dir: the
// controller's through Controller.SnapshotStore, a running node's through
// node.Node.SnapshotStore under its half's lock (no erase meanwhile),
// any other — a node that is not running, a store no node names — copied
// as the closed file it is. It is all or nothing: on a failure the
// snapshots written are removed again, since a supervisor that sees the
// hook fail does not run the post-backup hook (supervisor apps/app.py
// begin_backup, 2026.12.1). It answers the snapshot names written.
func (b *hotBackup) snapshot(ctx context.Context) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	stores, err := storeFiles(b.dir)
	if err != nil {
		return nil, err
	}
	var written []string
	for _, store := range stores {
		if err := b.snapshotOne(ctx, store); err != nil {
			for _, name := range written {
				_ = os.Remove(filepath.Join(b.dir, name))
			}
			return nil, fmt.Errorf("%s: %w", store, err)
		}
		written = append(written, snapshotName(store))
	}
	return written, nil
}

func (b *hotBackup) snapshotOne(ctx context.Context, store string) error {
	path := filepath.Join(b.dir, snapshotName(store))
	if store == controllerStore && b.ctl != nil {
		return b.ctl.SnapshotStore(ctx, path)
	}
	if h := b.life.half(store); h != nil {
		if !lockWithin(ctx, &h.mu) {
			return ctx.Err()
		}
		defer h.mu.Unlock()
		if run := h.live(); run != nil && !h.ended && h.failed.Load() == nil {
			return run.node.SnapshotStore(ctx, path)
		}
	}
	return copyClosedStore(b.dir, store)
}

// half is the running half whose store is the file store; nil for none
// (or a nil lifecycle: no device node runs).
func (l *nodeLifecycle) half(store string) *bridgeHalf {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, h := range l.halves {
		if h.spec.Store == store {
			return h
		}
	}
	return nil
}

// copyClosedStore copies a store no running owner holds, atomically. One
// with a journal or a write-ahead log beside it is not consistent on its
// own and is refused: the backup fails rather than leave that store out.
func copyClosedStore(dir, store string) error {
	for _, c := range storeCompanions {
		if _, err := os.Lstat(filepath.Join(dir, store+c)); err == nil {
			return fmt.Errorf("no running node holds it and %s%s lies beside it: stop the daemon for a cold backup", store, c)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, store)) //nolint:gosec // a store file of --storage-path
	if err != nil {
		return err
	}
	return writeFileAtomic(dir, snapshotName(store), data)
}

// remove deletes every snapshot in dir, and the temporary files a
// snapshot killed midway left: the post-backup hook's step, so no copy of
// the keys stays beside the live stores and a later reset leaves none
// behind. It answers the names removed.
func (b *hotBackup) remove() ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return removeSnapshots(b.dir)
}

// storeFiles are the store files (*.db) directly in dir, sorted.
func storeFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), storeSuffix) && e.Name() != storeSuffix {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

// isSnapshotFile reports whether name is a snapshot or a temporary file
// of one (go-fabric's <name>.tmp-<digits>, writeFileAtomic's
// <name>.tmp-*).
func isSnapshotFile(name string) bool {
	return strings.HasSuffix(name, snapshotFileSuffix) || strings.Contains(name, snapshotFileSuffix+".tmp-")
}

func removeSnapshots(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var removed []string
	var errs []error
	for _, e := range entries {
		if !e.Type().IsRegular() || !isSnapshotFile(e.Name()) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, e.Name())
	}
	return removed, errors.Join(errs...)
}

// snapshotAtStop copies every store under dir to its snapshot once the
// run ended and closed them (--snapshot-on-stop): a supervisor runs no
// pre-backup hook for a stopped daemon (supervisor apps/app.py
// begin_backup, 2026.12.1), and its backup leaves the live stores out. A
// store that does not copy is logged; the others are copied.
func snapshotAtStop(dir string, log *slog.Logger) {
	stores, err := storeFiles(dir)
	if err != nil {
		log.Warn("fabricserver.backup.stop_snapshot_failed", slog.Any("error", err))
		return
	}
	var written []string
	for _, store := range stores {
		if err := copyClosedStore(dir, store); err != nil {
			log.Warn("fabricserver.backup.stop_snapshot_failed", slog.String("store", store), slog.Any("error", err))
			continue
		}
		written = append(written, snapshotName(store))
	}
	log.Info("fabricserver.backup.stop_snapshot", slog.Any("files", written))
}

// removeSnapshotOf deletes the snapshot of store, if any: a store that is
// erased takes its snapshot with it (go-fabric's guide: the copy is
// outside the erase promise, the host deletes it).
func removeSnapshotOf(dir, store string) error {
	if err := os.Remove(filepath.Join(dir, snapshotName(store))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// adoptSnapshots runs at the start, before any store opens: a snapshot
// whose store file is missing is the state a restore leaves, and becomes
// the store (the stale companions of the missing file go first, so no
// journal of another file is played into it); a snapshot beside its live
// store is a leftover of a post-backup hook that did not run, and is
// deleted, as are the temporary files of an interrupted snapshot.
func adoptSnapshots(dir string, log *slog.Logger) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("--storage-path: %w", err)
	}
	var errs []error
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !isSnapshotFile(name) {
			continue
		}
		path := filepath.Join(dir, name)
		if !strings.HasSuffix(name, snapshotFileSuffix) || name == snapshotFileSuffix {
			if err := os.Remove(path); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		store := strings.TrimSuffix(name, snapshotSuffix)
		live := filepath.Join(dir, store)
		switch _, err := os.Lstat(live); {
		case err == nil:
			if err := os.Remove(path); err != nil {
				errs = append(errs, err)
				continue
			}
			log.Info("fabricserver.backup.snapshot_dropped", slog.String("file", name),
				slog.String("reason", "the live store "+store+" is there: a snapshot beside it (written at the last stop, or left by a backup whose post-backup hook did not run) is not adopted; removed"))
		case errors.Is(err, fs.ErrNotExist):
			for _, c := range storeCompanions {
				if err := os.Remove(live + c); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = append(errs, err)
				}
			}
			if err := os.Rename(path, live); err != nil {
				errs = append(errs, err)
				continue
			}
			log.Info("fabricserver.backup.adopted", slog.String("file", name), slog.String("store", store),
				slog.String("reason", "a snapshot without its live store is a restored backup: the store starts from it"))
		default:
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("--storage-path: the backup's snapshots: %w", err)
	}
	return syncDir(dir)
}

// backupHandler is POST /backup/snapshot (the snapshots, answered with
// their names) and DELETE /backup/snapshot (their removal), behind the
// token like every route; nil serves neither (a test's Mux).
func (b *hotBackup) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var (
			names []string
			err   error
			event string
		)
		switch r.Method {
		case http.MethodPost:
			ctx, cancel := context.WithTimeout(r.Context(), snapshotTimeout)
			defer cancel()
			names, err = b.snapshot(ctx)
			event = "fabricserver.backup.snapshot"
		case http.MethodDelete:
			names, err = b.remove()
			event = "fabricserver.backup.removed"
		default:
			w.Header().Set("Allow", "POST, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err != nil {
			b.log.Error(event+"_failed", slog.Any("error", err))
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		b.log.Info(event, slog.Any("files", names))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"files": nonNilStrings(names)})
	})
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
