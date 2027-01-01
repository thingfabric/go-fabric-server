// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
)

// stopCounter replaces stopNode for one test: it counts the stops per
// node and fails them while failing is set.
type stopCounter struct {
	mu      sync.Mutex
	stops   map[*node.Node]int
	order   []*node.Node
	failing bool
}

func countStops(t *testing.T) *stopCounter {
	t.Helper()
	c := &stopCounter{stops: map[*node.Node]int{}}
	saved := stopNode
	t.Cleanup(func() { stopNode = saved })
	stopNode = func(n *node.Node, ctx context.Context) error {
		c.mu.Lock()
		c.stops[n]++
		c.order = append(c.order, n)
		failing := c.failing
		c.mu.Unlock()
		if failing {
			return errors.New("stop: the peer does not let go")
		}
		return saved(n, ctx)
	}
	return c
}

func (c *stopCounter) count(n *node.Node) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stops[n]
}

func lifeRegistry(t *testing.T) (*nodeRegistry, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	log := slog.New(slog.DiscardHandler)
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: log})
	start := func(_ context.Context, s nodeSpec, _ func()) (liveNode, error) {
		return liveNode{node: site.AddDevice(fabrictest.Topology{}).Node(), srv: bridgeapi.New(bridgeapi.Options{Surface: matter16, Logger: log, Node: s.Key})}, nil
	}
	life := newNodeLifecycle(ctx, start, newBridgeRoutes(), log)
	r, err := openRegistry(registryOptions{dir: t.TempDir(), limit: 4, primary: nodeSpec{Listen: "[::1]:0", Discriminator: 3840}, life: life})
	if err != nil {
		t.Fatal(err)
	}
	return r, ctx
}

// onMessage calls f for each record with the message msg.
type onMessage struct {
	slog.Handler
	msg string
	f   func()
}

func (o onMessage) Enabled(context.Context, slog.Level) bool { return true }
func (o onMessage) WithAttrs([]slog.Attr) slog.Handler       { return o }
func (o onMessage) Handle(_ context.Context, r slog.Record) error {
	if r.Message == o.msg {
		o.f()
	}
	return nil
}

// TestReadyNodeHasItsRoute: a node that is told as ready answers at its route,
// so a client that waited for it is not turned away.
func TestReadyNodeHasItsRoute(t *testing.T) {
	r, ctx := lifeRegistry(t)
	ready := 0
	r.log = slog.New(onMessage{Handler: slog.DiscardHandler, msg: "fabricserver.bridge.ready", f: func() {
		ready++
		if r.routes.get("kitchen") == nil {
			t.Error("ready without its route")
		}
	}})
	if _, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"}); err != nil {
		t.Fatal(err)
	}
	if ready != 1 {
		t.Fatalf("told as ready %d times", ready)
	}
}

// TestCreateRollbackThatCannotStop: a Create whose save fails and whose
// rollback cannot stop the node keeps that node held — the next Create of
// the label gets another key, and the daemon's stop stops it.
func TestCreateRollbackThatCannotStop(t *testing.T) {
	r, ctx := lifeRegistry(t)
	stops := countStops(t)
	nodesJSON := filepath.Join(r.dir, registryFile)
	_ = os.Remove(nodesJSON)
	if err := os.Mkdir(nodesJSON, 0o700); err != nil { // the save's rename fails
		t.Fatal(err)
	}
	stops.failing = true
	if _, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"}); err == nil {
		t.Fatal("Create with a failing save succeeded")
	}
	stops.failing = false
	stops.mu.Lock()
	held := stops.order[0] // the rollback's stop, which failed
	stops.mu.Unlock()
	if err := os.Remove(nodesJSON); err != nil {
		t.Fatal(err)
	}
	e, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	if e.Key == "kitchen" {
		t.Fatal("the next Create took the key (and store) of the node still running")
	}
	r.stopAll(ctx)
	if n := stops.count(held); n < 2 {
		t.Fatalf("the held node was stopped %d times; want the rollback's and the daemon's", n)
	}
}

// TestStopAllStopsAnUnresetNode: a node whose reset and stop both failed
// in Delete still runs; the daemon's stop stops it.
func TestStopAllStopsAnUnresetNode(t *testing.T) {
	r, ctx := lifeRegistry(t)
	stops := countStops(t)
	e, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	n := r.running[e.Key].live().node
	saved := resetNode
	t.Cleanup(func() { resetNode = saved })
	resetNode = func(*node.Node, context.Context) error { return errors.New("remove fabric 1: no answer") }
	stops.failing = true
	if err := r.Delete(ctx, e.Key); err == nil {
		t.Fatal("Delete with a failing reset succeeded")
	}
	stops.failing = false
	before := stops.count(n)
	r.stopAll(ctx)
	if stops.count(n) <= before {
		t.Fatal("stopAll left the unreset node running")
	}
}

// TestRegistryRefusesAfterStopping: once the daemon's
// stop began, a page's Delete or Create is refused — the stop would not
// end a node they start, and a Delete would reset a node under it.
func TestRegistryRefusesAfterStopping(t *testing.T) {
	r, ctx := lifeRegistry(t)
	e, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	saved := resetNode
	t.Cleanup(func() { resetNode = saved })
	resets := 0
	resetNode = func(n *node.Node, ctx context.Context) error { resets++; return saved(n, ctx) }
	r.stopping()
	if err := r.Delete(context.Background(), e.Key); err == nil || !strings.Contains(err.Error(), "stopping") || resets != 0 {
		t.Fatalf("Delete after the stop began: %v, %d resets; want refused, none", err, resets)
	}
	if e2, err := r.Create(context.Background(), fabricui.NodeSpec{Label: "hall"}); err == nil || !strings.Contains(err.Error(), "stopping") {
		t.Fatalf("Create after the stop began: %q %v; want refused", e2.Key, err)
	}
	r.stopAll(ctx)
}

// TestStopBoundedWhileADeleteRuns: a Delete in flight runs under the daemon's stop
// (bounded), so the stop cancels a reset that honours its context; and
// stopAll waits for a Delete that does not end only within its budget
// (lockWithin).
func TestStopBoundedWhileADeleteRuns(t *testing.T) {
	for _, c := range []struct {
		name    string
		honours bool
	}{
		{"a reset that honours its context", true},
		{"a reset that hangs", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, ctx := lifeRegistry(t)
			e, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
			if err != nil {
				t.Fatal(err)
			}
			savedR, savedS := resetNode, stopNode
			t.Cleanup(func() { resetNode, stopNode = savedR, savedS })
			entered := make(chan struct{})
			resetNode = func(_ *node.Node, ctx context.Context) error {
				close(entered)
				if !c.honours {
					time.Sleep(3 * time.Second)
					return nil
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(3 * time.Second):
					return nil
				}
			}
			stopNode = func(*node.Node, context.Context) error { return nil }
			deleted := make(chan error, 1)
			go func() { deleted <- r.Delete(context.Background(), e.Key) }()
			<-entered
			r.stopping()
			td := newTeardown(context.Background(), 200*time.Millisecond, slog.New(slog.DiscardHandler))
			begin := time.Now()
			r.stopAll(td.context())
			if took := time.Since(begin); took > time.Second {
				t.Fatalf("stopAll under a 200ms teardown budget took %v", took.Round(10*time.Millisecond))
			}
			if err := <-deleted; c.honours && err == nil {
				t.Fatal("the Delete the daemon's stop cancelled reset the node to its end")
			}
		})
	}
}

// TestRunMarksTheLifecycleStopping: Run's stop marks the device nodes' lifecycle stopping
// also when the listener failed and the context did not end,
// so an erase or a Delete in flight is cancelled.
func TestRunMarksTheLifecycleStopping(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the daemon's bridge node on the host network: linux only")
	}
	sockDir, err := os.MkdirTemp("", "fsm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	failed := errors.New("accept: the listener failed")
	savedServe, savedLife := serveAPI, lifecycleCreated
	t.Cleanup(func() { serveAPI, lifecycleCreated = savedServe, savedLife })
	var life *nodeLifecycle
	lifecycleCreated = func(l *nodeLifecycle) { life = l }
	serveAPI = func(*http.Server, net.Listener) error { return failed }
	err = Run(context.Background(), bridgeRunConfig(t.TempDir(), filepath.Join(sockDir, "fs.sock")), io.Discard)
	if !errors.Is(err, failed) {
		t.Fatalf("Run: %v, want the listener's error", err)
	}
	if life == nil || !life.stopped() {
		t.Fatal("Run's stop after a failed listener left the nodes' lifecycle running")
	}
}

// tombstoneRun is a sock for runUntilServing in a short directory.
func tombstoneRun(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the daemon's bridge node on the host network: linux only")
	}
	sockDir, err := os.MkdirTemp("", "fst")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	return filepath.Join(sockDir, "fs.sock")
}

func touch(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func readRegistry(t *testing.T, dir string) registryData {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, registryFile))
	if err != nil {
		t.Fatal(err)
	}
	var d registryData
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// TestStoresKeptWithoutNodesJSON: with no
// nodes.json — an empty registry — no bridge-<key>.db is removed; each is
// named in an unnamed_store warning.
func TestStoresKeptWithoutNodesJSON(t *testing.T) {
	sock := tombstoneRun(t)
	dir := t.TempDir()
	touch(t, dir, "bridge-a.db", "bridge-b.db", "bridge-b.db-wal")
	log := runUntilServing(t, bridgeRunConfig(dir, sock), sock)
	for _, name := range []string{"bridge-a.db", "bridge-b.db", "bridge-b.db-wal"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s without nodes.json: %v; want kept", name, err)
		}
	}
	for _, name := range []string{"bridge-a.db", "bridge-b.db"} {
		if !strings.Contains(log, "msg=fabricserver.registry.unnamed_store file="+name) {
			t.Fatalf("no unnamed_store warning for %s: %s", name, log)
		}
	}
}

// TestUnnamedStoreNamedInTheReason: a store no entry and no
// tombstone names keeps the previous seal key, and previous_kept's reason
// says why, naming the file.
func TestUnnamedStoreNamedInTheReason(t *testing.T) {
	sock := tombstoneRun(t)
	dir := t.TempDir()
	touch(t, dir, "bridge-ghost.db")
	c := bridgeRunConfig(dir, sock)
	c.SealKeyFile, c.SealKeyPreviousFile, c.SealKeyPreviousRemove = writeKeyFile(t, 1), writeKeyFile(t, 2), true
	log := runUntilServing(t, c, sock)
	if _, err := os.Stat(c.SealKeyPreviousFile); err != nil {
		t.Fatalf("the previous key file with an unnamed store: %v; want kept", err)
	}
	if !strings.Contains(log, "fabricserver.seal.previous_kept") || !strings.Contains(log, "bridge-ghost.db is named by no node and no removal in nodes.json") {
		t.Fatalf("previous_kept does not name the unnamed store: %s", log)
	}
}

// TestTombstoneFinishedAtStart: a removal nodes.json
// records is finished at the next start — the store files go, and so
// does the tombstone.
func TestTombstoneFinishedAtStart(t *testing.T) {
	sock := tombstoneRun(t)
	dir := t.TempDir()
	touch(t, dir, "bridge-ghost.db", "bridge-ghost.db-wal")
	at := time.Now().UTC()
	for _, name := range []string{"bridge-ghost.db", "bridge-ghost.db-wal"} {
		if err := os.Chtimes(filepath.Join(dir, name), at.Add(-time.Hour), at.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, registryFile), []byte(`{"nodes":[],"removing":[{"key":"ghost","at":"`+at.Format(time.RFC3339Nano)+`"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	log := runUntilServing(t, bridgeRunConfig(dir, sock), sock)
	for _, name := range []string{"bridge-ghost.db", "bridge-ghost.db-wal"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s with a tombstone after a start: %v; want removed (log: %s)", name, err, log)
		}
	}
	if d := readRegistry(t, dir); len(d.Removing) != 0 {
		t.Fatalf("tombstones after the removal finished: %q", d.Removing)
	}
}

// TestDeleteLeavesTombstoneWhenRemovalFails: a Delete whose
// store removal fails has saved the tombstone with the entry's removal,
// and the next start (a registry opened again) finishes it.
func TestDeleteLeavesTombstoneWhenRemovalFails(t *testing.T) {
	r, ctx := lifeRegistry(t)
	e, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	// A store path os.Remove cannot remove: a directory that is not empty.
	store := filepath.Join(r.dir, registryStore(e.Key))
	if err := os.Mkdir(store, 0o700); err != nil {
		t.Fatal(err)
	}
	touch(t, store, "x")
	if err := r.Delete(ctx, e.Key); err == nil {
		t.Fatal("a Delete whose store removal failed succeeded")
	}
	d := readRegistry(t, r.dir)
	if len(d.Nodes) != 0 || len(d.Removing) != 1 || d.Removing[0].Key != e.Key || d.Removing[0].At.IsZero() {
		t.Fatalf("nodes.json after the failed removal: %+v; want no entry and the tombstone %q with its time", d, e.Key)
	}
	if err := os.Remove(filepath.Join(store, "x")); err != nil {
		t.Fatal(err)
	}
	// Emptying the directory modified it; the store as the stopped node
	// left it is older than the tombstone.
	before := d.Removing[0].At.Add(-time.Second)
	if err := os.Chtimes(store, before, before); err != nil {
		t.Fatal(err)
	}
	again, err := openRegistry(registryOptions{dir: r.dir, limit: 4, primary: r.primary, life: r.nodeLifecycle})
	if err != nil {
		t.Fatal(err)
	}
	again.finishRemovals()
	if _, err := os.Stat(store); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the store after the next start: %v; want removed", err)
	}
	if d := readRegistry(t, r.dir); len(d.Removing) != 0 {
		t.Fatalf("tombstones after the next start: %q", d.Removing)
	}
}

// TestRegistryLoadsWithoutTombstones: a nodes.json written
// before the tombstones (no "removing") loads, and one without any
// tombstone is written without the field; a malformed tombstone is
// refused naming the file.
func TestRegistryLoadsWithoutTombstones(t *testing.T) {
	dir := t.TempDir()
	old := `{"nodes":[{"key":"kitchen","label":"Kitchen","listen":"[::1]:5541","discriminator":1234,"passcode":20202022,"created_at":"2026-11-01T00:00:00Z"}]}`
	if err := os.WriteFile(filepath.Join(dir, registryFile), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := openRegistry(registryOptions{dir: dir, limit: 4, primary: nodeSpec{Listen: "[::1]:5540", Discriminator: 3840}})
	if err != nil {
		t.Fatalf("an old nodes.json: %v", err)
	}
	if len(r.entries) != 1 || r.removing != nil {
		t.Fatalf("an old nodes.json: %d entries, removing %q", len(r.entries), r.removing)
	}
	if err := r.save(r.entries, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, registryFile)); strings.Contains(string(b), "removing") {
		t.Fatalf("a registry without tombstones written with the field: %s", b)
	}
	plain := old[:len(old)-1] + `,"removing":["ghost"]}`
	if err := os.WriteFile(filepath.Join(dir, registryFile), []byte(plain), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err = openRegistry(registryOptions{dir: dir, limit: 4, primary: nodeSpec{Listen: "[::1]:5540", Discriminator: 3840}}); err != nil {
		t.Fatalf("plain tombstone: %v", err)
	}
	if len(r.removing) != 1 || r.removing[0].Key != "ghost" || !r.removing[0].At.IsZero() {
		t.Fatalf("plain tombstone loaded as %+v; want ghost without a time", r.removing)
	}
	for _, bad := range []string{`["../x"]`, `["kitchen"]`, `[""]`, `[{"key":"../x","at":"2026-12-04T00:00:00Z"}]`, `[{"at":"2026-12-04T00:00:00Z"}]`, `["ghost",{"key":"ghost"}]`} {
		if err := os.WriteFile(filepath.Join(dir, registryFile), []byte(old[:len(old)-1]+`,"removing":`+bad+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := openRegistry(registryOptions{dir: dir, limit: 4, primary: nodeSpec{Listen: "[::1]:5540", Discriminator: 3840}}); err == nil || !strings.Contains(err.Error(), registryFile) {
			t.Fatalf("removing %s: %v; want refused naming the file", bad, err)
		}
	}
}

// storeWriting gives r a lifecycle whose nodes write their store file at
// the start, as a real node does (the site's nodes write none), and that
// logs to the buffer returned; failing makes the start fail after the
// file is written.
func storeWriting(ctx context.Context, r *nodeRegistry, failing bool) *syncBuffer {
	var log syncBuffer
	start := r.start
	r.nodeLifecycle = newNodeLifecycle(ctx, func(c context.Context, s nodeSpec, primed func()) (liveNode, error) {
		if err := os.WriteFile(filepath.Join(r.dir, registryStore(s.Key)), []byte("fabric"), 0o600); err != nil {
			return liveNode{}, err
		}
		if failing {
			return liveNode{}, errors.New("start: the port is taken")
		}
		return start(c, s, primed)
	}, newBridgeRoutes(), slog.New(slog.NewTextHandler(&log, nil)))
	return &log
}

// TestStaleTombstoneKeepsTheReusedStore: an older
// nodes.json copy holding a tombstone, restored alone after the key was
// reused, does not remove the new node's store: it was modified after the
// tombstone, so the start keeps it, clears the tombstone and names the
// file.
func TestStaleTombstoneKeepsTheReusedStore(t *testing.T) {
	r, ctx := lifeRegistry(t)
	e, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(r.dir, registryStore(e.Key))
	if err := os.Mkdir(store, 0o700); err != nil { // the removal fails
		t.Fatal(err)
	}
	touch(t, store, "x")
	if err := r.Delete(ctx, e.Key); err == nil {
		t.Fatal("a Delete whose store removal failed succeeded")
	}
	old, err := os.ReadFile(filepath.Join(r.dir, registryFile))
	if err != nil {
		t.Fatal(err)
	}
	at := readRegistry(t, r.dir).Removing[0].At
	if err := os.RemoveAll(store); err != nil {
		t.Fatal(err)
	}
	again, err := openRegistry(registryOptions{dir: r.dir, limit: 4, primary: r.primary, life: r.nodeLifecycle})
	if err != nil {
		t.Fatal(err)
	}
	again.finishRemovals()
	e2, err := again.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	if e2.Key != e.Key {
		t.Fatalf("the key after the removal finished: %s; want %s again", e2.Key, e.Key)
	}
	// The new node's store, written after the tombstone.
	if err := os.WriteFile(store, []byte("the new node's fabric"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(store, at.Add(time.Second), at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, registryFile), old, 0o600); err != nil {
		t.Fatal(err)
	}
	third, err := openRegistry(registryOptions{dir: r.dir, limit: 4, primary: r.primary, life: r.nodeLifecycle})
	if err != nil {
		t.Fatal(err)
	}
	log := storeWriting(ctx, third, false)
	third.finishRemovals()
	if _, err := os.Stat(store); err != nil {
		t.Fatalf("the reused key's store after restoring the older nodes.json alone: %v; want kept", err)
	}
	if d := readRegistry(t, r.dir); len(d.Removing) != 0 {
		t.Fatalf("the stale tombstone after the start: %+v; want cleared", d.Removing)
	}
	if !strings.Contains(log.String(), "msg=fabricserver.registry.tombstone_stale node="+e.Key+" file="+registryStore(e.Key)) {
		t.Fatalf("no tombstone_stale naming the file: %s", log)
	}
	if got := third.unnamedStores(); !slices.Equal(got, []string{registryStore(e.Key)}) {
		t.Fatalf("unnamed stores: %q; want the kept store", got)
	}
}

// TestTombstoneWithoutTimeKeepsTheStore: a plain key as the
// tombstone has no time, so the start cannot tell its store from a later
// node's: the files are kept, the tombstone is cleared and the start
// says so; without files it is cleared quietly.
func TestTombstoneWithoutTimeKeepsTheStore(t *testing.T) {
	r, ctx := lifeRegistry(t)
	log := storeWriting(ctx, r, false)
	touch(t, r.dir, "bridge-ghost.db-wal")
	if err := os.WriteFile(filepath.Join(r.dir, registryFile), []byte(`{"nodes":[],"removing":["ghost","gone"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := openRegistry(registryOptions{dir: r.dir, limit: 4, primary: r.primary, life: r.nodeLifecycle})
	if err != nil {
		t.Fatal(err)
	}
	again.finishRemovals()
	if _, err := os.Stat(filepath.Join(r.dir, "bridge-ghost.db-wal")); err != nil {
		t.Fatalf("a plain tombstone's file after the start: %v; want kept", err)
	}
	if d := readRegistry(t, r.dir); len(d.Removing) != 0 {
		t.Fatalf("tombstones after the start: %+v; want cleared", d.Removing)
	}
	if !strings.Contains(log.String(), "msg=fabricserver.registry.tombstone_stale node=ghost file=bridge-ghost.db-wal") ||
		!strings.Contains(log.String(), "has no time") || strings.Contains(log.String(), "tombstone_stale node=gone") {
		t.Fatalf("tombstone_stale: %s; want it for ghost alone, saying the time is unknown", log)
	}
}

// TestTombstonedKeyNotReused: a partly failed removal
// (its -wal left) keeps the tombstone; the next Create of the label gets
// another key, else nodes.json names the key as entry and tombstone and
// the next start is refused.
func TestTombstonedKeyNotReused(t *testing.T) {
	r, ctx := lifeRegistry(t)
	e, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	wal := filepath.Join(r.dir, registryStore(e.Key)+"-wal")
	if err := os.Mkdir(wal, 0o700); err != nil {
		t.Fatal(err)
	}
	touch(t, wal, "x")
	if err := r.Delete(ctx, e.Key); err == nil {
		t.Fatal("a Delete whose -wal removal failed succeeded")
	}
	e2, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	if e2.Key == e.Key {
		t.Fatalf("the tombstoned key %s was given again", e.Key)
	}
	if _, err := openRegistry(registryOptions{dir: r.dir, limit: 4, primary: r.primary}); err != nil {
		t.Fatalf("the next start: %v", err)
	}
}

// TestCreateRollbackRemovesTheStore: a Create whose start
// fails after the node wrote its store removes that store, also while
// nothing can be saved (a full disk), so the label keeps its key.
func TestCreateRollbackRemovesTheStore(t *testing.T) {
	r, ctx := lifeRegistry(t)
	starting := r.nodeLifecycle
	storeWriting(ctx, r, true)
	if _, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"}); err == nil {
		t.Fatal("a Create whose start failed succeeded")
	}
	if _, err := os.Stat(filepath.Join(r.dir, registryStore("kitchen"))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the failed start's store: %v; want removed", err)
	}
	if _, err := os.Stat(filepath.Join(r.dir, registryFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nodes.json after a Create that made no node: %v; want none", err)
	}

	nodesJSON := filepath.Join(r.dir, registryFile)
	if err := os.Mkdir(nodesJSON, 0o700); err != nil { // every save fails
		t.Fatal(err)
	}
	if _, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"}); err == nil {
		t.Fatal("a Create whose start failed succeeded")
	}
	if left := r.unnamedStores(); len(left) != 0 {
		t.Fatalf("stores left by a failed Create without a save: %v", left)
	}
	if err := os.Remove(nodesJSON); err != nil {
		t.Fatal(err)
	}
	r.nodeLifecycle = starting
	if e, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"}); err != nil || e.Key != "kitchen" {
		t.Fatalf("the next Create: key %q, %v", e.Key, err)
	}
}

// TestFailedCreateStoreThatStays: a failed Create's store that cannot be
// removed is named, and recorded for the next start.
func TestFailedCreateStoreThatStays(t *testing.T) {
	r, ctx := lifeRegistry(t)
	log := storeWriting(ctx, r, true)
	wal := filepath.Join(r.dir, registryStore("kitchen")+"-wal")
	if err := os.Mkdir(wal, 0o700); err != nil {
		t.Fatal(err)
	}
	touch(t, wal, "x")
	if _, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"}); err == nil {
		t.Fatal("a Create whose start failed succeeded")
	}
	if !strings.Contains(log.String(), "fabricserver.registry.removal_failed node=kitchen") {
		t.Errorf("the log:\n%s", log)
	}
	if d := readRegistry(t, r.dir); len(d.Removing) != 1 || d.Removing[0].Key != "kitchen" {
		t.Errorf("nodes.json: %+v; want the tombstone of kitchen", d)
	}
}

// TestCreateRollbackAfterAFailedSave: a Create whose save
// fails stops the node and removes its store on a tombstone (the saves
// work again by then).
func TestCreateRollbackAfterAFailedSave(t *testing.T) {
	r, ctx := lifeRegistry(t)
	storeWriting(ctx, r, false)
	nodesJSON := failingSave(t, r, false)
	if _, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"}); err == nil {
		t.Fatal("a Create whose save failed succeeded")
	}
	if _, err := os.Stat(filepath.Join(r.dir, registryStore("kitchen"))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the rolled-back node's store: %v; want removed", err)
	}
	if d := readRegistry(t, filepath.Dir(nodesJSON)); len(d.Nodes) != 0 || len(d.Removing) != 0 {
		t.Fatalf("nodes.json after the rollback: %+v; want empty", d)
	}
}

// TestStrandedCreateTombstoned: a Create
// whose save fails and whose node does not stop records the store's
// removal; the daemon's stop, once it stopped the node, gives the
// tombstone its time, so the next start removes the store the node wrote
// after the first one.
func TestStrandedCreateTombstoned(t *testing.T) {
	r, ctx := lifeRegistry(t)
	storeWriting(ctx, r, false)
	failingSave(t, r, true)
	if _, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"}); err == nil {
		t.Fatal("a Create whose save failed succeeded")
	}
	d := readRegistry(t, r.dir)
	if len(d.Nodes) != 0 || len(d.Removing) != 1 || d.Removing[0].Key != "kitchen" {
		t.Fatalf("nodes.json after the stranded Create: %+v; want the tombstone of kitchen", d)
	}
	// The stranded node runs on and writes its store after the tombstone.
	store := filepath.Join(r.dir, registryStore("kitchen"))
	later := d.Removing[0].At.Add(time.Millisecond)
	if err := os.Chtimes(store, later, later); err != nil {
		t.Fatal(err)
	}
	for time.Now().Before(later.Add(time.Millisecond)) {
		time.Sleep(time.Millisecond)
	}
	r.stopAll(ctx)
	again, err := openRegistry(registryOptions{dir: r.dir, limit: 4, primary: r.primary, life: r.nodeLifecycle})
	if err != nil {
		t.Fatal(err)
	}
	again.finishRemovals()
	if _, err := os.Stat(store); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the stranded node's store at the next start: %v; want removed", err)
	}
}

// failingSave makes r's next save fail (nodes.json is a directory, the
// rename fails) and the saves work again once the rollback stops the node;
// stuck makes that stop fail. It returns nodes.json's path.
func failingSave(t *testing.T, r *nodeRegistry, stuck bool) string {
	t.Helper()
	nodesJSON := filepath.Join(r.dir, registryFile)
	_ = os.Remove(nodesJSON)
	if err := os.Mkdir(nodesJSON, 0o700); err != nil {
		t.Fatal(err)
	}
	saved := stopNode
	t.Cleanup(func() { stopNode = saved })
	var once sync.Once
	stopNode = func(n *node.Node, ctx context.Context) error {
		first := false
		once.Do(func() { first = true; _ = os.Remove(nodesJSON) })
		if first && stuck {
			return errors.New("stop: the peer does not let go")
		}
		return saved(n, ctx)
	}
	return nodesJSON
}
