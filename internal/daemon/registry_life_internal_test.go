// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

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
	start := func(_ context.Context, s nodeSpec) (liveNode, error) {
		return liveNode{node: site.AddDevice(fabrictest.Topology{}).Node(), srv: bridgeapi.New(bridgeapi.Options{Logger: log, Node: s.Key})}, nil
	}
	life := newNodeLifecycle(ctx, start, newBridgeRoutes(), log)
	r, err := openRegistry(registryOptions{dir: t.TempDir(), limit: 4, primary: nodeSpec{Listen: "[::1]:0", Discriminator: 3840}, life: life})
	if err != nil {
		t.Fatal(err)
	}
	return r, ctx
}

// TestCreateRollbackThatCannotStop: a Create whose save fails and whose
// rollback cannot stop the node keeps that node held — the next Create of
// the label gets another key, and the daemon's stop stops it
// (SR-P1-life-195 a).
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
// in Delete still runs; the daemon's stop stops it (SR-P1-life-195 b).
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

// TestRegistryRefusesAfterStopping (SR-P4-conc-313): once the daemon's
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

// TestStopBoundedWhileADeleteRuns (SR-P4-test-311, the Delete half of
// SR-P4-conc-110): a Delete in flight runs under the daemon's stop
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

// TestRunMarksTheLifecycleStopping (SR-P4-test-311, Run's part of
// SR-P4-conc-110): Run's stop marks the device nodes' lifecycle stopping
// also when the listener failed and the context did not end
// (SR-P4-err-111), so an erase or a Delete in flight is cancelled.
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

// TestStoresKeptWithoutNodesJSON (SR-P4-seal-365, decision 72): with no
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

// TestUnnamedStoreNamedInTheReason (decision 72): a store no entry and no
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

// TestTombstoneFinishedAtStart (decision 72): a removal nodes.json
// records is finished at the next start — the store files go, and so
// does the tombstone.
func TestTombstoneFinishedAtStart(t *testing.T) {
	sock := tombstoneRun(t)
	dir := t.TempDir()
	touch(t, dir, "bridge-ghost.db", "bridge-ghost.db-wal")
	if err := os.WriteFile(filepath.Join(dir, registryFile), []byte(`{"nodes":[],"removing":["ghost"]}`), 0o600); err != nil {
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

// TestDeleteLeavesTombstoneWhenRemovalFails (decision 72): a Delete whose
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
	if d := readRegistry(t, r.dir); len(d.Nodes) != 0 || !slices.Contains(d.Removing, e.Key) {
		t.Fatalf("nodes.json after the failed removal: %+v; want no entry and the tombstone %q", d, e.Key)
	}
	if err := os.Remove(filepath.Join(store, "x")); err != nil {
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

// TestRegistryLoadsWithoutTombstones (decision 72): a nodes.json written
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
	for _, bad := range []string{`["../x"]`, `["kitchen"]`, `[""]`} {
		if err := os.WriteFile(filepath.Join(dir, registryFile), []byte(old[:len(old)-1]+`,"removing":`+bad+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := openRegistry(registryOptions{dir: dir, limit: 4, primary: nodeSpec{Listen: "[::1]:5540", Discriminator: 3840}}); err == nil || !strings.Contains(err.Error(), registryFile) {
			t.Fatalf("removing %s: %v; want refused naming the file", bad, err)
		}
	}
}
