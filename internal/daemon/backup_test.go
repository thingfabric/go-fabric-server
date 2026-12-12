// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/fabrictest"
)

// sqliteHeader opens every SQLite database file.
var sqliteHeader = []byte("SQLite format 3\x00")

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func exists(dir, name string) bool {
	_, err := os.Lstat(filepath.Join(dir, name))
	return err == nil
}

// TestAdoptSnapshots (#134): at the start a snapshot without its live
// store becomes the store, the missing store's stale companions removed
// first; a snapshot beside its live store is a leftover and goes; a
// temporary file of an interrupted snapshot goes; nothing else is touched.
func TestAdoptSnapshots(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "bridge.db.snapshot", "restored")
	writeFile(t, dir, "bridge.db-journal", "stale journal")
	writeFile(t, dir, "fabric-server.db", "live")
	writeFile(t, dir, "fabric-server.db.snapshot", "leftover")
	writeFile(t, dir, "bridge-x.db.snapshot.tmp-123", "interrupted")
	writeFile(t, dir, "server.json", "{}")
	// Not a store's snapshot (<store file>.snapshot): untouched.
	writeFile(t, dir, "bridge.snapshot", "other")
	if err := adoptSnapshots(dir, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "bridge.db")); err != nil || string(b) != "restored" {
		t.Fatalf("bridge.db %q %v, want the adopted snapshot", b, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "fabric-server.db")); string(b) != "live" {
		t.Fatalf("fabric-server.db %q, want the live store kept", b)
	}
	for _, gone := range []string{"bridge.db.snapshot", "bridge.db-journal", "fabric-server.db.snapshot", "bridge-x.db.snapshot.tmp-123"} {
		if exists(dir, gone) {
			t.Errorf("%s is still there", gone)
		}
	}
	for _, kept := range []string{"server.json", "bridge.snapshot"} {
		if !exists(dir, kept) {
			t.Errorf("%s was removed", kept)
		}
	}
}

// TestHotBackupSnapshot (#134): a backup's snapshots — the controller's
// database through Controller.SnapshotStore, a running node's store
// through node.Node.SnapshotStore, a store no running node holds copied as
// it is — and their removal; a store whose journal lies beside it without
// a running owner fails the backup, which then leaves no snapshot behind.
func TestHotBackupSnapshot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	log := slog.New(slog.DiscardHandler)
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: log, StoreOnDisk: true})
	dev := site.AddDevice(fabrictest.Topology{})
	life := newNodeLifecycle(ctx, func(context.Context, nodeSpec) (liveNode, error) {
		return liveNode{node: dev.Node()}, nil
	}, newBridgeRoutes(), log)
	if _, err := life.startHalf(nodeSpec{Key: "default", Store: "bridge.db"}); err != nil {
		t.Fatal(err)
	}
	ctrl, err := controller.New(ctx, site.ControllerConfig(fabrictest.ControllerOptions{Logger: log}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctrl.Close(context.Background()) })

	dir := t.TempDir()
	// The node's and the controller's stores live in the site's
	// directory; the names here stand for them in --storage-path.
	writeFile(t, dir, "bridge.db", "")
	writeFile(t, dir, controllerStore, "")
	writeFile(t, dir, "bridge-off.db", "a stopped node's store")
	b := &hotBackup{dir: dir, log: log, ctl: ctrl, life: life}
	srv := httptest.NewServer(b.handler())
	t.Cleanup(srv.Close)
	call := func(method string) (int, []string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, srv.URL, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		var body struct {
			Files []string `json:"files"`
		}
		_ = json.NewDecoder(res.Body).Decode(&body)
		return res.StatusCode, body.Files
	}

	code, files := call(http.MethodPost)
	if want := []string{"bridge-off.db.snapshot", "bridge.db.snapshot", "fabric-server.db.snapshot"}; code != http.StatusOK || !slices.Equal(files, want) {
		t.Fatalf("POST: %d %v, want %v", code, files, want)
	}
	for _, name := range []string{"bridge.db.snapshot", "fabric-server.db.snapshot"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.HasPrefix(b, sqliteHeader) {
			t.Errorf("%s: not a SQLite database (%v)", name, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "bridge-off.db.snapshot")); string(b) != "a stopped node's store" {
		t.Errorf("bridge-off.db.snapshot %q", b)
	}
	if code, files := call(http.MethodDelete); code != http.StatusOK || len(files) != 3 {
		t.Fatalf("DELETE: %d %v", code, files)
	}
	for _, name := range []string{"bridge.db.snapshot", "fabric-server.db.snapshot", "bridge-off.db.snapshot"} {
		if exists(dir, name) {
			t.Errorf("%s after DELETE", name)
		}
	}
	if code, _ := call(http.MethodGet); code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", code)
	}

	// All or nothing: a closed store with its journal beside it fails the
	// backup, and the snapshots written before it are removed.
	writeFile(t, dir, "bridge-z.db", "x")
	writeFile(t, dir, "bridge-z.db-journal", "y")
	if code, _ := call(http.MethodPost); code != http.StatusInternalServerError {
		t.Fatalf("POST with a journal: %d", code)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if isSnapshotFile(e.Name()) {
			t.Errorf("%s left after a failed backup", e.Name())
		}
	}
}

// TestRegistryRemoveStoreTakesTheSnapshot (#134): deleting a registry
// node's store deletes its backup snapshot, which a start would otherwise
// adopt and bring the deleted node back.
func TestRegistryRemoveStoreTakesTheSnapshot(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, registryStore("k"), "store")
	writeFile(t, dir, snapshotName(registryStore("k")), "snapshot")
	r := &nodeRegistry{dir: dir}
	if err := r.removeStore("k"); err != nil {
		t.Fatal(err)
	}
	if exists(dir, registryStore("k")) || exists(dir, "bridge-k.db.snapshot") {
		t.Fatal("the store or its snapshot is still there")
	}
}

// TestSnapshotAtStop (#134): --snapshot-on-stop copies every closed store
// to its snapshot, so a backup of the stopped daemon, which leaves the
// live stores out, holds them; a store with a journal beside it is left
// out and logged, the others are copied.
func TestSnapshotAtStop(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "bridge.db", "node")
	writeFile(t, dir, controllerStore, "controller")
	writeFile(t, dir, "bridge-j.db", "torn")
	writeFile(t, dir, "bridge-j.db-journal", "journal")
	snapshotAtStop(dir, slog.New(slog.DiscardHandler))
	for name, want := range map[string]string{"bridge.db.snapshot": "node", "fabric-server.db.snapshot": "controller"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want {
			t.Errorf("%s %q %v, want %q", name, b, err, want)
		}
	}
	if exists(dir, "bridge-j.db.snapshot") {
		t.Error("a store with its journal beside it was copied")
	}
	// The next start keeps the live stores and drops the snapshots.
	if err := adoptSnapshots(dir, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if exists(dir, "bridge.db.snapshot") || exists(dir, "fabric-server.db.snapshot") {
		t.Error("a snapshot beside its live store survived the start")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "bridge.db")); string(b) != "node" {
		t.Errorf("bridge.db %q", b)
	}
}

// TestHotBackupMissingDir: without its directory every step reports the
// error rather than succeeding with nothing.
func TestHotBackupMissingDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gone")
	log := slog.New(slog.DiscardHandler)
	if err := adoptSnapshots(dir, log); err == nil {
		t.Error("adoptSnapshots: no error")
	}
	b := &hotBackup{dir: dir, log: log}
	if _, err := b.snapshot(context.Background()); err == nil {
		t.Error("snapshot: no error")
	}
	if _, err := b.remove(); err == nil {
		t.Error("remove: no error")
	}
	if err := removeSnapshotOf(dir, "bridge.db"); err != nil {
		t.Errorf("removeSnapshotOf of nothing: %v", err)
	}
	snapshotAtStop(dir, log) // logs, does not panic
}
