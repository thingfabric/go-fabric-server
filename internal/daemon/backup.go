// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

// Structure: parallel to cmd/ha2fabric/backup.go (go-ha2fabric) — both daemons follow go-fabric's recipe of a hot backup.

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/protocol"
)

// The hot backup of a running daemon (#134), go-fabric's recipe
// (docs/guides/persistence.md, "Hot backup of a running node", at v0.38.0).
// Snapshot, adoption and removal began here (dfad23d). The Unix socket and
// the hook's client began in go-ha2fabric, which had taken those over
// (566af0f there), and came here with 84d3457. The host's pre-backup hook
// (fabric-server --backup snapshot) asks the daemon over a Unix socket
// (--backup-socket) for one consistent copy of each store, the host's backup
// leaves the live store files out and copies the snapshots, its post-backup
// hook (--backup remove) removes them, and a start adopts a snapshot that
// lies without its live store: the state a restore leaves. The socket is a
// file inside the container, beside no API surface: no token, no port.
const (
	// controllerStore is the controller's database under --storage-path.
	controllerStore = "fabric-server.db"
	// snapshotSuffix makes a store's snapshot name: fabric-server.db.snapshot,
	// bridge.db.snapshot, bridge-<key>.db.snapshot. It matches none of the
	// live files' patterns (*.db and its companions), so a backup that
	// leaves those out keeps the snapshot.
	snapshotSuffix = ".snapshot"
	// snapshotTmpInfix is the infix of a snapshot's temporary file:
	// store.Snapshot writes <snapshot>.tmp-<digits>
	// (go-fabric store/snapshot.go:86 at v0.38.0), writeFileAtomic
	// <snapshot>.tmp-<random>; SQLite may keep a journal beside the first
	// while it writes.
	snapshotTmpInfix = snapshotSuffix + ".tmp-"
	// backupPath is the route on the backup socket: POST writes the
	// snapshots, DELETE removes them.
	backupPath = "/backup/snapshot"
	// snapshotTimeout bounds one backup's snapshots: each waits for an
	// erase, a create or a delete in progress, and the host's hook must
	// not hang.
	snapshotTimeout = 2 * time.Minute
)

// The values of --backup.
const (
	backupSnapshot = "snapshot"
	backupRemove   = "remove"
)

// storeCompanions are the files SQLite keeps beside a store: a hot
// journal or a write-ahead log belongs to the file of the same name.
var storeCompanions = []string{"-journal", "-wal", "-shm"}

// isStoreName reports whether name is one of the stores the daemon
// keeps under --storage-path: the controller's database, the default
// node's bridge.db, a registry node's bridge-<key>.db.
func isStoreName(name string) bool {
	if name == controllerStore || name == primaryStore {
		return true
	}
	key, ok := strings.CutPrefix(name, "bridge-")
	if !ok {
		return false
	}
	key, ok = strings.CutSuffix(key, ".db")
	return ok && key != ""
}

// snapshotOf is the live store a snapshot name belongs to.
func snapshotOf(name string) (store string, ok bool) {
	store, ok = strings.CutSuffix(name, snapshotSuffix)
	return store, ok && isStoreName(store)
}

// isSnapshotTemp reports whether name is a temporary file of a store's
// snapshot (or its journal) that a snapshot left behind.
func isSnapshotTemp(name string) bool {
	i := strings.Index(name, snapshotTmpInfix)
	return i > 0 && isStoreName(name[:i])
}

// storeFiles are the daemon's store files (isStoreName) directly in
// dir, sorted.
func storeFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && isStoreName(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

// hotBackup writes and removes the snapshots of the stores under dir:
// the controller's database (nil ctrl, or one that is not up: copied as a
// closed file) and the device nodes'
// stores (life; reg, whose lock keeps a create or a delete out while a
// backup runs).
type hotBackup struct {
	dir  string
	ctrl *controllerPart
	life *nodeLifecycle
	reg  *nodeRegistry
	log  *slog.Logger
	// mu serialises the backups: one snapshot per store and backup
	// (go-fabric docs/guides/persistence.md, "No writer fails", at
	// v0.38.0: in the rollback-journal mode, snapshots back to back can
	// keep a writer past the busy timeout).
	mu sync.Mutex
}

// snapshot writes the snapshot of every store under dir, one after the
// other: the running controller's through controller.SnapshotStore, a
// running node's through node.Node.SnapshotStore under its half's lock
// (no erase, no stop meanwhile), any other — a node stopped by a failed
// erase, a store no node names — copied as the closed file it is
// (copyClosedStore). The registry's lock is held throughout, so no node
// is created or deleted meanwhile. Snapshots an earlier backup left go
// first. It is all or nothing: on a failure the snapshots written are
// removed again, since the Supervisor runs no post-backup hook after a
// failed pre-backup hook (supervisor supervisor/apps/app.py at fdf6e2b0:
// lines 1760-1771, _backup_command raises for an exit code other than 0,
// and line 1915, backup calls begin_backup before the try that ends with
// the post-backup hook). It answers the snapshot names written.
func (b *hotBackup) snapshot(ctx context.Context) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reg != nil {
		if !lockWithin(ctx, &b.reg.mu) {
			return nil, fmt.Errorf("a create, rename or delete of a node still runs: %w", ctx.Err())
		}
		defer b.reg.mu.Unlock()
	}
	if _, err := removeSnapshots(b.dir); err != nil {
		return nil, err
	}
	stores, err := storeFiles(b.dir)
	if err != nil {
		return nil, err
	}
	halves := map[string]*bridgeHalf{}
	if b.life != nil {
		b.life.mu.Lock()
		for _, h := range b.life.halves {
			halves[h.spec.Store] = h
		}
		b.life.mu.Unlock()
	}
	var written []string
	for _, store := range stores {
		if err := b.snapshotOne(ctx, halves[store], store); err != nil {
			_, rmErr := removeSnapshots(b.dir)
			return nil, errors.Join(fmt.Errorf("%s: %w", store, err), rmErr)
		}
		written = append(written, store+snapshotSuffix)
	}
	return written, nil
}

// snapshotOne writes the snapshot of store, whose node half is h (nil:
// no running node holds it).
func (b *hotBackup) snapshotOne(ctx context.Context, h *bridgeHalf, store string) error {
	path := filepath.Join(b.dir, store+snapshotSuffix)
	if store == controllerStore && b.ctrl != nil {
		// No start of the controller opens the store meanwhile.
		if !lockWithin(ctx, &b.ctrl.mu) {
			return fmt.Errorf("the controller's start still runs: %w", ctx.Err())
		}
		defer b.ctrl.mu.Unlock()
		if h := b.ctrl.half.Load(); h != nil {
			return h.ctrl.SnapshotStore(ctx, path)
		}
	}
	if h != nil {
		if !lockWithin(ctx, &h.mu) {
			return fmt.Errorf("an erase still runs: %w", ctx.Err())
		}
		defer h.mu.Unlock()
		if !h.ended && h.live() != nil {
			err := h.live().node.SnapshotStore(ctx, path)
			if !errors.Is(err, node.ErrStopped) {
				return err
			}
			// A node an erase stopped (node_erase_failed): its store is
			// closed, and copied as such below.
		}
	}
	return copyClosedStore(b.dir, store)
}

// copyClosedStore copies a store no running node or controller holds,
// atomically. One with a journal or a write-ahead log beside it is not
// consistent on its own and is refused: the backup fails rather than
// leave that store out.
func copyClosedStore(dir, store string) error {
	for _, c := range storeCompanions {
		if _, err := os.Lstat(filepath.Join(dir, store+c)); err == nil {
			return fmt.Errorf("no running node or controller holds it and %s%s lies beside it", store, c)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, store)) //nolint:gosec // a store file of --storage-path
	if err != nil {
		return err
	}
	return writeFileAtomic(dir, store+snapshotSuffix, data)
}

// remove deletes every snapshot under dir, and the temporary files of
// one a killed snapshot left: the post-backup hook's step, so no copy of
// the keys stays beside the live stores. It answers the names removed.
func (b *hotBackup) remove() ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return removeSnapshots(b.dir)
}

// snapshotAtStop copies every store under dir to its snapshot once the
// controller and the nodes stopped (--snapshot-on-stop): the Supervisor
// runs no pre-backup hook for a stopped add-on and its backup still
// leaves the live stores out (supervisor supervisor/apps/app.py at fdf6e2b0:
// lines 1787-1788, begin_backup returns before the hook when the add-on is
// not running; lines 1829-1833, the exclusion applies to every backup). A store that does not
// copy is logged; the others are copied. The next start removes them
// (adoptSnapshots).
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
		written = append(written, store+snapshotSuffix)
	}
	log.Info("fabricserver.backup.stop_snapshot", slog.Any("files", written))
}

// removeSnapshot removes the snapshot of store under dir, if one is
// there: an erase of the store also erases its copy, whose fabrics and
// keys would otherwise survive the erase (go-fabric
// docs/guides/persistence.md, "The copy is outside the erase promise",
// at v0.38.0). An empty dir removes nothing.
func removeSnapshot(dir, store string) error {
	if dir == "" {
		return nil
	}
	if err := os.Remove(filepath.Join(dir, store+snapshotSuffix)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// removeSnapshots removes every store snapshot under dir and the
// temporary files a snapshot left, and returns their names.
func removeSnapshots(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var removed []string
	var errs []error
	for _, e := range entries {
		name := e.Name()
		if _, ok := snapshotOf(name); !ok && !isSnapshotTemp(name) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, name)
	}
	if len(removed) > 0 {
		errs = append(errs, syncDir(dir))
	}
	return removed, errors.Join(errs...)
}

// adoptSnapshots runs at start, before any store opens. A snapshot
// without its live store is what a restore of a hot backup leaves (the
// backup holds the snapshot and not the live files; the Supervisor
// removes the data directory before it copies the backup back,
// supervisor supervisor/apps/app.py lines 2049 and 2055 at fdf6e2b0): it is renamed onto the
// store, which then opens with the fabrics, keys and endpoint numbers of
// the snapshot's moment. A snapshot beside its live store — written at
// the last stop (--snapshot-on-stop), or left by a backup whose
// post-backup hook did not run — is removed, as a copy of the keys the
// erase of the store would not reach. A companion
// of the missing store (-wal, -shm, -journal) belongs to no database the
// snapshot could be, and SQLite would apply such a log to the adopted
// file: it is removed first, as a log without its database is of no use
// (renamed, it would ride along in every later backup). The temporary
// files of a snapshot that did not finish are removed.
func adoptSnapshots(dir string, log *slog.Logger) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("backup snapshot: %w", err)
	}
	changed := false
	for _, e := range entries {
		name := e.Name()
		path := filepath.Join(dir, name)
		if isSnapshotTemp(name) {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("backup snapshot: %w", err)
			}
			changed = true
			log.Info("fabricserver.backup.leftover_removed", slog.String("file", name))
			continue
		}
		store, ok := snapshotOf(name)
		if !ok {
			continue
		}
		if !e.Type().IsRegular() {
			return fmt.Errorf("backup snapshot: %s is not a regular file", path)
		}
		live := filepath.Join(dir, store)
		_, err := os.Lstat(live)
		switch {
		case err == nil:
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("backup snapshot: %w", err)
			}
			changed = true
			log.Info("fabricserver.backup.snapshot_dropped", slog.String("file", name),
				slog.String("reason", "the live store is there: a snapshot beside it (written at the last stop, or left by a backup whose post-backup hook did not run) is not adopted"))
			continue
		case !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("backup snapshot: %w", err)
		}
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			orphan := live + suffix
			if _, err := os.Lstat(orphan); errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return fmt.Errorf("backup snapshot: %w", err)
			}
			if err := os.Remove(orphan); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("backup snapshot: %w", err)
			}
			log.Warn("fabricserver.backup.orphan_removed", slog.String("file", filepath.Base(orphan)),
				slog.String("reason", "a companion of a store that is not there, beside the store's snapshot"))
		}
		if err := os.Rename(path, live); err != nil {
			return fmt.Errorf("backup snapshot: adopt %s: %w", name, err)
		}
		changed = true
		log.Info("fabricserver.backup.adopted", slog.String("file", name), slog.String("store", store))
	}
	if changed {
		if err := syncDir(dir); err != nil {
			return fmt.Errorf("backup snapshot: %w", err)
		}
	}
	return nil
}

// handler is POST and DELETE on backupPath.
func (b *hotBackup) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(backupPath, func(w http.ResponseWriter, r *http.Request) {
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
		if names == nil {
			names = []string{}
		}
		b.log.Info(event, slog.Any("files", names))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(backupReply{Files: names})
	})
	return mux
}

// backupReply is the route's answer.
type backupReply struct {
	Files []string `json:"files"`
}

// listenBackup binds the hot backup's socket at path: its directory
// created 0700, a socket a former run left removed (a live one, another
// daemon's, and any other file there is an error), the socket 0600. Only a
// process of the daemon's user on this host — in the add-on, inside the
// container — reaches it, so a directory another user may write is refused.
// The listener does not remove the path when it closes (serveBackup does).
func listenBackup(ctx context.Context, path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	// Windows has no group or other bits (readSecretFile).
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("the socket's directory %s may be written by group or others (mode %v): name one of the daemon's own", dir, fi.Mode().Perm())
	}
	if st, err := os.Lstat(path); err == nil && st.Mode()&fs.ModeSocket == 0 {
		return nil, fmt.Errorf("%s is there and is not a socket", path)
	}
	l, err := protocol.Listen{Network: "unix", Address: path, Mode: 0o600}.Open(ctx)
	if err != nil {
		return nil, err
	}
	if ul, ok := l.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	return l, nil
}

// backupPart is the hot backup's socket (--backup-socket): one that does not
// open, or ends while it serves, is opened again.
type backupPart struct {
	c      Config
	hot    *hotBackup
	starts *starter
	log    *slog.Logger

	wg sync.WaitGroup
}

// open opens the socket and serves until the daemon's stop: the part's attempt.
func (p *backupPart) open(ctx context.Context) error {
	l, err := listenBackup(ctx, p.c.BackupSocket)
	if err != nil {
		// Whatever is in the way can be taken out of it while the daemon runs.
		return passingError{fmt.Errorf("--backup-socket %s: %w; a backup hook fails until it opens", p.c.BackupSocket, err)}
	}
	p.wg.Go(func() {
		if err := serveBackup(ctx, l, p.c.BackupSocket, p.hot); err != nil {
			p.starts.settle(partBackup, passingError{fmt.Errorf("--backup-socket %s: %w", p.c.BackupSocket, err)}, p.open)
		}
	})
	return nil
}

// stop waits for the socket's server, which the end of the starts' context
// stopped.
func (p *backupPart) stop(ctx context.Context) error {
	done := make(chan struct{})
	go func() { p.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// serveBackup serves b on l until ctx ends, then removes the socket at path,
// unless another daemon has put its own there meanwhile.
func serveBackup(ctx context.Context, l net.Listener, path string, b *hotBackup) error {
	own, statErr := os.Lstat(path)
	srv := &http.Server{
		Handler:           b.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	stop := context.AfterFunc(ctx, func() {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	})
	defer stop()
	err := srv.Serve(l)
	if now, err := os.Lstat(path); err == nil && statErr == nil && os.SameFile(own, now) {
		_ = os.Remove(path)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// backupWait is how long --backup snapshot waits for the daemon's
// socket: a backup during the start, before the stores opened and the
// socket with them. The test shortens it.
var backupWait = 90 * time.Second

// The hook's lines on stderr.
const (
	hookUnreached = "fabric-server: backup: the daemon does not answer on --backup-socket"
	hookLeft      = "fabric-server: backup: the daemon does not answer; the snapshots stay for its next start, which removes them"
)

// backupHook is --backup snapshot and --backup remove, a host's
// pre- and post-backup hook (addon/config.yaml backup_pre, backup_post):
// it asks the running daemon on c.BackupSocket and returns nil when it
// answered. snapshot waits up to backupWait for the socket and fails on
// anything else, so the Supervisor fails the add-on's part of the
// backup rather than store one without its stores. remove returns nil
// also when the daemon does not answer or could not remove a snapshot:
// the backup is complete, and the next start removes what is left.
func backupHook(ctx context.Context, c Config, out io.Writer) error {
	method, wait := http.MethodDelete, time.Duration(0)
	switch c.Backup {
	case backupSnapshot:
		method, wait = http.MethodPost, backupWait
	case backupRemove:
	default:
		return fmt.Errorf("--backup %q, want %s or %s", c.Backup, backupSnapshot, backupRemove)
	}
	if c.BackupSocket == "" {
		return errors.New("--backup needs --backup-socket (FABRIC_SERVER_BACKUP_SOCKET)")
	}
	ctx, cancel := context.WithTimeout(ctx, wait+snapshotTimeout+10*time.Second)
	defer cancel()
	cl := &http.Client{Transport: &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", c.BackupSocket)
		},
	}}
	deadline := time.Now().Add(wait)
	for {
		code, body, err := backupCall(ctx, cl, method)
		switch {
		case err == nil && code == http.StatusOK:
			_, _ = fmt.Fprintln(out, strings.TrimSpace(body))
			return nil
		case err == nil, !unreached(err):
			if err == nil {
				err = fmt.Errorf("%d: %s", code, strings.TrimSpace(body))
			}
			if method == http.MethodDelete {
				_, _ = fmt.Fprintf(out, "fabric-server: backup: %v\n", err)
				return nil
			}
			return fmt.Errorf("backup: %w", err)
		case method == http.MethodDelete:
			_, _ = fmt.Fprintln(out, hookLeft)
			return nil
		case time.Now().After(deadline):
			return errors.New(hookUnreached)
		}
		select {
		case <-ctx.Done():
			return errors.New(hookUnreached)
		case <-time.After(time.Second):
		}
	}
}

// backupCall sends one request on the socket.
func backupCall(ctx context.Context, cl *http.Client, method string) (code int, body string, err error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://fabric-server"+backupPath, http.NoBody)
	if err != nil {
		return 0, "", err
	}
	res, err := cl.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return 0, "", err
	}
	return res.StatusCode, string(b), nil
}

// unreached reports whether err is a socket that is not there or not
// listening: a daemon not started yet, or stopped.
func unreached(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT)
}
