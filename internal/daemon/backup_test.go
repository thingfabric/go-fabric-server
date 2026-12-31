// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"context"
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
	"testing"
	"time"

	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
)

// backupSocketPath is go-ha2fabric's backupSocket
// (cmd/ha2fabric/backup_test.go, 566af0f): a socket path short enough for a Unix socket (104
// bytes on darwin), which t.TempDir's is not everywhere.
func backupSocketPath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets")
	}
	dir, err := os.MkdirTemp("", "fsb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "b", "backup.sock")
}

// testLifecycle is a node lifecycle whose nodes are built and not
// started (no socket, no mDNS): a snapshot runs on a built node. The
// lifecycle's start of a node without a fabric does nothing here.
func testLifecycle(t *testing.T, dir string) *nodeLifecycle {
	t.Helper()
	saved := startNode
	startNode = func(*node.Node, context.Context) error { return nil }
	t.Cleanup(func() { startNode = saved })
	start := func(ctx context.Context, s nodeSpec, _ func()) (liveNode, error) {
		cfg, err := bridgeConfig(Config{StoragePath: dir}, s, nil, nil, discard())
		if err != nil {
			return liveNode{}, err
		}
		n, err := node.New(ctx, cfg)
		if err != nil {
			return liveNode{}, err
		}
		t.Cleanup(func() { _ = n.Stop(context.WithoutCancel(ctx)) })
		return liveNode{node: n, srv: bridgeapi.New(bridgeapi.Options{Surface: matter16})}, nil
	}
	life := newNodeLifecycle(t.Context(), start, newBridgeRoutes(), discard())
	life.dir = dir
	return life
}

func testSpec(key, store string) nodeSpec {
	s := primaryNode(Config{BridgePasscode: 20202021, BridgeDiscriminator: 3840, BridgeVendorID: 0xFFF1, BridgeProductID: 0x8001, BridgeLabel: "test"})
	s.Key, s.Store = key, store
	return s
}

func snapshotFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.Contains(e.Name(), snapshotSuffix) {
			out = append(out, e.Name())
		}
	}
	return out
}

// TestHotBackupNodes: snapshot writes one snapshot per store, named
// outside the live files' exclude patterns — a running node's through
// the node, a node stopped by a failed erase and a store no node names
// copied closed — and removes one a deleted store left; each snapshot is
// a store that opens; an erase takes the node's snapshot with its store;
// remove removes the rest.
func TestHotBackupNodes(t *testing.T) {
	dir := t.TempDir()
	life := testLifecycle(t, dir)
	def, err := life.startHalf(testSpec("default", primaryStore))
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := life.startHalf(testSpec("second", registryStore("second")))
	if err != nil {
		t.Fatal(err)
	}
	if err := stopped.live().node.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	// A store no node names: a copy of the stopped node's closed file.
	b, err := os.ReadFile(filepath.Join(dir, registryStore("second")))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, registryStore("orphan")), b, 0o600); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, registryStore("gone")+snapshotSuffix)
	if err := os.WriteFile(stale, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	hb := &hotBackup{dir: dir, life: life, log: discard()}
	got, err := hb.snapshot(t.Context())
	want := []string{"bridge-orphan.db.snapshot", "bridge-second.db.snapshot", "bridge.db.snapshot"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("snapshot: %v %v, want %v", got, err, want)
	}
	if _, err := os.Stat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the snapshot of a deleted store stayed: %v", err)
	}
	for _, name := range want {
		if n := rowCount(t, filepath.Join(dir, name)); n == 0 {
			t.Fatalf("%s holds no row", name)
		}
		for _, pattern := range []string{"*.db", "*.db-journal", "*.db-wal", "*.db-shm"} {
			if ok, _ := filepath.Match(pattern, name); ok {
				t.Fatalf("%s matches the live files' exclude %s", name, pattern)
			}
		}
	}
	if err := life.erase(t.Context(), def); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bridge.db.snapshot")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the erased node's snapshot stayed: %v", err)
	}
	removed, err := hb.remove()
	if err != nil || !slices.Equal(removed, want[:2]) {
		t.Fatalf("remove: %v %v, want %v", removed, err, want[:2])
	}
	if left := snapshotFiles(t, dir); len(left) != 0 {
		t.Fatalf("after remove: %v", left)
	}
}

// TestHotBackupAllOrNothing: a store that cannot be copied — closed, with
// a journal beside it — fails the backup with its name, and the
// snapshots written before it are removed.
func TestHotBackupAllOrNothing(t *testing.T) {
	dir := t.TempDir()
	life := testLifecycle(t, dir)
	if _, err := life.startHalf(testSpec("default", primaryStore)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bridge-z.db", "bridge-z.db-journal"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hb := &hotBackup{dir: dir, life: life, log: discard()}
	_, err := hb.snapshot(t.Context())
	if err == nil || !strings.Contains(err.Error(), "bridge-z.db-journal lies beside it") {
		t.Fatalf("a closed store with a journal: %v", err)
	}
	if left := snapshotFiles(t, dir); len(left) != 0 {
		t.Fatalf("a failed backup left %v", left)
	}
}

// TestAdoptSnapshots: at start a snapshot without its live store becomes
// the store (the live store's orphaned companions removed first), a
// snapshot beside its live store is removed, a snapshot's temporary
// files are removed, and nothing else is touched.
func TestAdoptSnapshots(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// Restored: the controller's snapshot alone, beside an orphaned log.
	write("fabric-server.db.snapshot", "restored controller")
	write("fabric-server.db-wal", "orphan wal")
	write("fabric-server.db-shm", "orphan shm")
	// Beside its live store: the default node's.
	write("bridge.db", "live node")
	write("bridge.db.snapshot", "old node")
	// Restored: a registry node's snapshot alone.
	write("bridge-kitchen.db.snapshot", "restored kitchen")
	// Temporary files of a snapshot that did not finish.
	write("bridge.db.snapshot.tmp-123", "partial")
	write("bridge-kitchen.db.snapshot.tmp-456-journal", "partial journal")
	// Not a store's: left alone.
	write("notes.db.snapshot", "unrelated")
	write("server.json", "{}")

	var logged bytes.Buffer
	if err := adoptSnapshots(dir, slog.New(slog.NewTextHandler(&logged, nil))); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"fabric-server.db":  "restored controller",
		"bridge.db":         "live node",
		"bridge-kitchen.db": "restored kitchen",
		"notes.db.snapshot": "unrelated",
		"server.json":       "{}",
	} {
		if got := read(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	for _, gone := range []string{"fabric-server.db.snapshot", "fabric-server.db-wal", "fabric-server.db-shm", "bridge.db.snapshot", "bridge-kitchen.db.snapshot", "bridge.db.snapshot.tmp-123", "bridge-kitchen.db.snapshot.tmp-456-journal"} {
		if slices.Contains(names, gone) {
			t.Errorf("%s is still there: %v", gone, names)
		}
	}
	if len(names) != 5 {
		t.Errorf("files after the adoption: %v", names)
	}
	for _, event := range []string{"fabricserver.backup.adopted", "fabricserver.backup.snapshot_dropped", "fabricserver.backup.leftover_removed", "fabricserver.backup.orphan_removed"} {
		if !strings.Contains(logged.String(), event) {
			t.Errorf("no %s in the log:\n%s", event, logged.String())
		}
	}

	// A snapshot that is not a regular file is not adopted.
	odd := t.TempDir()
	if err := os.Mkdir(filepath.Join(odd, "bridge.db.snapshot"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := adoptSnapshots(odd, discard()); err == nil {
		t.Fatal("a directory as a snapshot was taken")
	}
}

// TestListenBackup: the socket's directory is 0700 and the socket 0600;
// a socket a former run left is replaced, any other file at the path is
// refused.
func TestListenBackup(t *testing.T) {
	sock := backupSocketPath(t)
	stale, err := listenBackup(t.Context(), sock)
	if err != nil {
		t.Fatal(err)
	}
	// A run that ended without removing its socket.
	if ul, ok := stale.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = stale.Close()
	if st, err := os.Lstat(sock); err != nil || st.Mode()&fs.ModeSocket == 0 {
		t.Fatalf("the stale socket: %v %v", st, err)
	}
	l, err := listenBackup(t.Context(), sock)
	if err != nil {
		t.Fatalf("a stale socket was not replaced: %v", err)
	}
	defer l.Close()
	for path, want := range map[string]fs.FileMode{filepath.Dir(sock): 0o700, sock: 0o600} {
		st, err := os.Stat(path)
		if err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %v", path, st.Mode().Perm(), err, want)
		}
	}
	file := filepath.Join(filepath.Dir(sock), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := listenBackup(t.Context(), file); err == nil || !strings.Contains(err.Error(), "not a socket") {
		t.Fatalf("a file at the path: %v", err)
	}
}

// TestRunHotBackup drives the hot backup through the daemon and the hook
// a host runs. The snapshot of the running controller holds what only
// the write-ahead log holds yet: a plain copy of the live file lacks it
// (the control, measured on the same directory). --snapshot-on-stop
// leaves the stores' snapshots after the stop. A restore — the backup's
// files without the live ones — is adopted at the next start, and a
// snapshot beside its live store is dropped.
func TestRunHotBackup(t *testing.T) {
	dir := t.TempDir()
	sock := backupSocketPath(t)
	cfg := Config{Listen: "unix:" + filepath.Join(filepath.Dir(filepath.Dir(sock)), "api.sock"), LogLevel: "info", StoragePath: dir, Controller: true, Trust: "production", MatterListen: "[::1]:0", BackupSocket: sock}
	hook := func(what string) error {
		return Run(t.Context(), Config{Backup: what, BackupSocket: sock}, io.Discard)
	}
	stop, _ := runDaemon(t, cfg)

	live := filepath.Join(dir, controllerStore)
	if wal, err := os.Stat(live + "-wal"); err != nil || wal.Size() == 0 {
		t.Fatalf("the controller's write-ahead log: %v, %v", wal, err)
	}
	b, err := os.ReadFile(live)
	if err != nil {
		t.Fatal(err)
	}
	bare := filepath.Join(t.TempDir(), "bare.db")
	if err := os.WriteFile(bare, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := hook(backupSnapshot); err != nil {
		t.Fatalf("--backup snapshot: %v", err)
	}
	snap := filepath.Join(dir, controllerStore+snapshotSuffix)
	inSnap, inBare := rowCount(t, snap), rowCount(t, bare)
	t.Logf("rows: the snapshot %d, a copy of the live file %d", inSnap, inBare)
	if inSnap == 0 || inSnap <= inBare {
		t.Fatalf("rows: the snapshot %d, a copy of the live file %d", inSnap, inBare)
	}
	if err := hook(backupRemove); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(snap); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("--backup remove left the snapshot: %v", err)
	}
	if err := hook(backupSnapshot); err != nil {
		t.Fatal(err)
	}
	backedUp := rowCount(t, snap)
	stop()
	if _, err := os.Lstat(sock); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the socket outlived the daemon: %v", err)
	}

	// The restore: the backup holds the snapshot and not the live files.
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := os.Remove(live + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	cfg.SnapshotOnStop = true
	stop, logged := runDaemon(t, cfg)
	if !strings.Contains(logged.String(), "fabricserver.backup.adopted") {
		t.Fatalf("no adoption at the start after the restore:\n%s", logged.String())
	}
	if _, err := os.Stat(snap); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the adopted snapshot is still there: %v", err)
	}
	stop()
	if got := rowCount(t, live); got < backedUp {
		t.Fatalf("the restored store has %d rows, the backup %d", got, backedUp)
	}
	if got := rowCount(t, snap); got == 0 {
		t.Fatalf("--snapshot-on-stop: the snapshot holds %d rows", got)
	}
	_, logged = runDaemon(t, cfg)
	if !strings.Contains(logged.String(), "fabricserver.backup.snapshot_dropped") {
		t.Fatalf("the stop's snapshot beside the live store was not dropped:\n%s", logged.String())
	}
}

// TestBackupHook: without a daemon, snapshot fails after its wait and
// remove succeeds (the next start removes what is left); a daemon that
// answers an error fails snapshot with it and not remove; an unknown
// --backup or a missing socket is refused.
func TestBackupHook(t *testing.T) {
	saved := backupWait
	backupWait = 0
	t.Cleanup(func() { backupWait = saved })
	sock := backupSocketPath(t)
	hook := func(what string) error {
		return Run(t.Context(), Config{Backup: what, BackupSocket: sock}, io.Discard)
	}
	if err := hook(backupSnapshot); err == nil || err.Error() != hookUnreached {
		t.Fatalf("snapshot without a daemon: %v", err)
	}
	if err := hook(backupRemove); err != nil {
		t.Fatalf("remove without a daemon: %v", err)
	}
	if err := hook("copy"); err == nil {
		t.Fatal("--backup copy was taken")
	}
	if err := Run(t.Context(), Config{Backup: backupSnapshot}, io.Discard); err == nil || !strings.Contains(err.Error(), "--backup-socket") {
		t.Fatalf("no socket: %v", err)
	}

	// A daemon whose store cannot be copied (a closed store with a
	// journal): snapshot fails with the daemon's answer, remove does not.
	dir := t.TempDir()
	for _, name := range []string{"bridge-z.db", "bridge-z.db-journal"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l, err := listenBackup(t.Context(), sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serveBackup(ctx, l, sock, &hotBackup{dir: dir, log: discard()}) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	if err := hook(backupSnapshot); err == nil || !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "bridge-z.db-journal") {
		t.Fatalf("a refused snapshot: %v", err)
	}
	if err := hook(backupRemove); err != nil {
		t.Fatalf("remove: %v", err)
	}
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://fabric-server"+backupPath, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	cl := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}}}
	res, err := cl.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", res.StatusCode)
	}
}

// rowCount is the rows of every table of the SQLite file at path.
func rowCount(t *testing.T, path string) int {
	t.Helper()
	db := openNodeDB(t, path)
	defer db.Close()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	_ = rows.Close()
	total := 0
	for _, name := range tables {
		var n int
		if err := db.QueryRow(fmt.Sprintf(`SELECT count(*) FROM %q`, name)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		total += n
	}
	return total
}

// runDaemon runs the daemon with cfg until it serves; stop ends it, and
// log is its log.
func runDaemon(t *testing.T, cfg Config) (stop func(), log *syncBuffer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	log = &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, log) }()
	deadline := time.Now().Add(30 * time.Second)
	for !strings.Contains(log.String(), "fabricserver.listening") {
		select {
		case err := <-done:
			cancel()
			t.Fatalf("the daemon ended: %v\n%s", err, log.String())
		default:
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("the daemon did not listen:\n%s", log.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		if err := <-done; err != nil {
			t.Errorf("the daemon: %v", err)
		}
	}
	t.Cleanup(stop)
	return stop, log
}

// TestBackupSocketIsOneDaemons: a second daemon on the socket of a running one
// is refused and the first goes on answering; a directory others may write is
// refused; and a daemon's end leaves a socket that is not its own.
func TestBackupSocketIsOneDaemons(t *testing.T) {
	sock := backupSocketPath(t)
	first, err := listenBackup(t.Context(), sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() {
		served <- serveBackup(ctx, first, sock, &hotBackup{dir: t.TempDir(), log: slog.New(slog.DiscardHandler)})
	}()
	if l, err := listenBackup(t.Context(), sock); err == nil {
		_ = l.Close()
		t.Error("a second daemon took a live socket")
	}
	if err := Run(t.Context(), Config{Backup: backupSnapshot, BackupSocket: sock}, io.Discard); err != nil {
		t.Errorf("the first daemon's hook: %v", err)
	}
	// Another socket at the path when the first ends.
	if err := os.Remove(sock); err != nil {
		t.Fatal(err)
	}
	other, err := listenBackup(t.Context(), sock)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	cancel()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(sock); err != nil {
		t.Errorf("the first daemon's end removed the other's socket: %v", err)
	}
	if err := os.Chmod(filepath.Dir(sock), 0o770); err != nil { //nolint:gosec // the test's point
		t.Fatal(err)
	}
	if l, err := listenBackup(t.Context(), filepath.Join(filepath.Dir(sock), "n.sock")); err == nil {
		_ = l.Close()
		t.Error("a socket in a directory the group may write")
	}
}
