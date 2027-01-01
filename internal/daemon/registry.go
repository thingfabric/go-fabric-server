// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

// Structure: parallel to internal/nodes/nodes.go (go-ha2fabric) — both daemons keep go-fabric-ui's node registry.

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/internal/sealfile"
)

// registryFile is the node registry's file under --storage-path.
const registryFile = "nodes.json"

// defaultNodeLimit is --node-limit's default: the registry nodes the
// pages may create beside the default node.
const defaultNodeLimit = 8

// The registry began in go-ha2fabric (internal/nodes/nodes.go, 18c5757) and
// came here with 2784372: the entry, the slug of a label and its free key,
// the next port that binds, the discriminator and the passcode, and Rename.
// The tombstones, the sealing and the nodes' lifecycle are this daemon's.

// registryEntry is one node of the registry, as nodes.json holds it — the
// fields go-ha2fabric's registry holds (go-fabric-ui
// fabricui.NodeRegistry): the key, the operator's label, and what
// the daemon allocated at its creation.
type registryEntry struct {
	Key           string    `json:"key"`
	Label         string    `json:"label"`
	Listen        string    `json:"listen"`
	Discriminator uint16    `json:"discriminator"`
	Passcode      uint32    `json:"passcode"`
	CreatedAt     time.Time `json:"created_at"`
	// Deleting: a Delete of the node began and did not end (finishDeletions).
	Deleting bool `json:"deleting,omitempty"`
}

// registryData is nodes.json. Removing holds the tombstones: the
// registry nodes whose store files the registry decided to remove (a
// Delete, a rolled-back Create), saved before the removal and cleared
// once the files are gone, so a start finishes a removal an earlier run
// could not. A file without it (before
// v0.11) loads as one without tombstones.
type registryData struct {
	Nodes    []registryEntry `json:"nodes"`
	Removing []removal       `json:"removing,omitempty"`
}

// removal is one tombstone: the node key whose store is to be removed and
// the time the tombstone was saved, after the node had stopped. It binds
// the tombstone to that removal, not to the key alone: a store file
// modified after At belongs to a later node of the same key (an older
// nodes.json copy restored after the key was reused) and is kept.
// A zero At is a tombstone without a time — the plain
// key string an earlier nodes.json holds — whose files are kept too.
//
// The modification time is the identity because it is the one every
// platform keeps and that needs nothing in the store: the node is stopped
// before the tombstone is saved, so its files are not modified after At,
// and a later node of the key writes its store after At. A file's
// identity (inode, Windows file index) is reused once the file is gone
// and is not in os.FileInfo portably; a creation time is not portable
// either (no birth time in os.FileInfo on Linux, not kept by most
// copies); a mark inside the store is go-fabric's to write. A clock or a
// timestamp granularity that errs makes a file look newer and keeps it.
type removal struct {
	Key string    `json:"key"`
	At  time.Time `json:"at,omitzero"`
}

// UnmarshalJSON takes a tombstone as {"key", "at"} or as the plain key
// string of an earlier file (At unknown).
func (m *removal) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		*m = removal{}
		return json.Unmarshal(b, &m.Key)
	}
	type plain removal
	return json.Unmarshal(b, (*plain)(m))
}

// removalKeyed reports whether removing holds a tombstone of key.
func removalKeyed(removing []removal, key string) bool {
	return slices.ContainsFunc(removing, func(m removal) bool { return m.Key == key })
}

// startFunc builds one device node with its bridge half bound to it
// (startBridge in the daemon; a test's site device in multinode_test.go),
// primed the half's Options.Primed. The lifecycle starts the node
// (nodeLifecycle.launch): Start on a node a test's site started already
// does nothing (go-fabric node/node.go:1477-1497 at v0.38.2).
type startFunc func(ctx context.Context, s nodeSpec, primed func()) (liveNode, error)

// nodeRegistry is fabricui.NodeRegistry over nodes.json (go-fabric-ui
// contract 0.6.0): the device nodes beside the default node, which the
// operator creates, renames and deletes in the pages. The first node is
// the --bridge-* configuration; every further node is registry state.
// Each registry node is a Matter node of its own — its port, its
// discriminator, its passcode, its store bridge-<key>.db — and its bridge
// half is served at /bridge/<key> from its creation to its deletion.
type nodeRegistry struct {
	// The lifecycle starts, erases and ends the registry's nodes, as it
	// does the default node's.
	*nodeLifecycle
	dir     string
	limit   int
	primary nodeSpec
	// probe reports whether a UDP address can be bound, for the port
	// allocation; a variable for the tests.
	probe func(ctx context.Context, addr string) bool

	// mu serialises the writes (Create, Rename, Delete, Close); list is
	// the entries as List answers them, swapped after each write.
	mu      sync.Mutex
	entries []registryEntry
	// removing is nodes.json's tombstones (registryData.Removing).
	removing []removal
	running  map[string]*bridgeHalf
	// unreset holds the ended halves whose reset in Delete failed: the
	// entry stays listed (without a source) and a Delete again resets the
	// stopped node, which erases its store again.
	unreset map[string]*bridgeHalf
	// stranded holds the halves of a Create whose rollback could not stop
	// the node: it runs on, in no entry, holding its key, port and store;
	// allocKey skips its key, and stopAll stops it.
	stranded map[string]*bridgeHalf
	list     atomic.Pointer[[]fabricui.NodeEntry]

	// closed is why nodes.json was not taken (closeRegistry): the registry is
	// empty then and writes nothing.
	closed error
	// unproved: nodes.json is to be written under a key that no store has
	// opened under yet (Run), so it is not written.
	unproved bool

	// keys seal nodes.json at rest (--seal-key-file);
	// sealed is the file as read while it waits for them (unseal);
	// reseal: the file is in clear or under the previous key, written
	// again under the current one by sealAtRest.
	keys   sealfile.Keys
	sealed []byte
	reseal bool
}

// registryOptions configure openRegistry.
type registryOptions struct {
	dir     string
	limit   int
	primary nodeSpec
	life    *nodeLifecycle
}

// openRegistry reads nodes.json under dir (none is an empty registry);
// an entry that is malformed — an invalid or duplicated key, a
// discriminator or port another entry holds — is an error that names the
// file. One that takes the default node's is the entry's alone (clash).
// A sealed file waits for the key (unseal), which the start reads
// later.
func openRegistry(o registryOptions) (*nodeRegistry, error) {
	r := &nodeRegistry{
		nodeLifecycle: o.life, dir: o.dir, limit: o.limit, primary: o.primary,
		probe: udpFree, running: map[string]*bridgeHalf{}, unreset: map[string]*bridgeHalf{}, stranded: map[string]*bridgeHalf{},
	}
	path := filepath.Join(o.dir, registryFile)
	b, err := registryBytes(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("node registry: %w", err)
	case sealfile.IsSealed(b):
		r.sealed = b
	default:
		if err := r.load(path, b); err != nil {
			return nil, err
		}
		r.reseal = true // in clear: sealed once a key is set (unseal)
	}
	r.publish()
	return r, nil
}

// registryBytes reads nodes.json, a few times when the reason of a failure can
// pass (no free descriptor, a disk that answers again): its nodes are down for
// the whole run otherwise.
func registryBytes(path string) (b []byte, err error) {
	for n := range 4 {
		if n > 0 {
			time.Sleep(retryPause(n - 1))
		}
		if b, err = registryRead(path); err == nil || !passing(err) {
			break
		}
	}
	return b, err
}

// registryRead is os.ReadFile; a variable so a test can make it fail.
var registryRead = os.ReadFile

// closeRegistry is the registry over a nodes.json that cannot be taken, for
// err: it has no node, and nothing writes the file, which still names them.
func closeRegistry(o registryOptions, err error) *nodeRegistry {
	r := &nodeRegistry{nodeLifecycle: o.life, dir: o.dir, limit: o.limit, primary: o.primary, probe: udpFree, closed: err, running: map[string]*bridgeHalf{}}
	r.publish()
	return r
}

// writable is why nodes.json cannot be written now; nil when it can. r.mu is
// held.
func (r *nodeRegistry) writable() error {
	switch {
	case r.closed != nil:
		return fmt.Errorf("the node registry was not read, and is not written over: %w", r.closed)
	case r.unproved:
		return errors.New("node registry: the first device node's store has not opened under --seal-key-file's key yet, so nothing is sealed with it: try again once that node runs")
	}
	return nil
}

// load takes the entries of nodes.json's clear content b.
func (r *nodeRegistry) load(path string, b []byte) error {
	var d registryData
	if err := json.Unmarshal(b, &d); err != nil {
		return fmt.Errorf("node registry %s: %w", path, err)
	}
	for i := range d.Nodes {
		if err := r.check(&d.Nodes[i], d.Nodes[:i]); err != nil {
			return fmt.Errorf("node registry %s: %w", path, err)
		}
	}
	for i, m := range d.Removing {
		k := m.Key
		if k == "" || k == "." || k == ".." || strings.ContainsAny(k, `/\`) || removalKeyed(d.Removing[:i], k) ||
			slices.ContainsFunc(d.Nodes, func(e registryEntry) bool { return e.Key == k }) {
			return fmt.Errorf("node registry %s: removing %q is no removable node key", path, k)
		}
	}
	r.entries, r.removing = d.Nodes, d.Removing
	return nil
}

// unseal sets the keys nodes.json is sealed with and opens
// a sealed file under them: one sealed under another key, or without a
// key, is refused (sealfile.ErrWrongKey, ErrNoKey). A file in clear, or
// one under the previous key, is written again under the current key by
// sealAtRest.
func (r *nodeRegistry) unseal(keys sealfile.Keys) error {
	r.keys = keys
	if r.sealed == nil {
		r.reseal = r.reseal && keys.Current != nil
		return nil
	}
	path := filepath.Join(r.dir, registryFile)
	plain, rewrite, err := sealfile.Open(path, r.sealed, keys)
	if err != nil {
		return fmt.Errorf("node registry: %w", err)
	}
	if err := r.load(path, plain); err != nil {
		return err
	}
	r.sealed, r.reseal = nil, rewrite
	r.publish()
	return nil
}

// sealAtRest writes a nodes.json read in clear, or under the previous
// key, again under the current key; it is called once the default node's
// store opened under that key, which makes the registry writable under it.
func (r *nodeRegistry) sealAtRest() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unproved = false
	if !r.reseal {
		return nil
	}
	if err := r.save(r.entries, r.removing); err != nil {
		return err
	}
	r.reseal = false
	r.log.Info("fabricserver.seal.sealed", slog.String("file", filepath.Join(r.dir, registryFile)))
	return nil
}

// clash is why e cannot run beside the default node, whose port and
// discriminator are flags an operator may move onto an entry's.
func (r *nodeRegistry) clash(e *registryEntry) error {
	switch {
	case uint(e.Discriminator) == r.primary.Discriminator:
		return fmt.Errorf("node %q: discriminator %d is the default node's (--bridge-discriminator): give that node another one", e.Key, e.Discriminator)
	case samePort(e.Listen, r.primary.Listen):
		return fmt.Errorf("node %q: listen %q takes the default node's port (--bridge-listen): give that node another one", e.Key, e.Listen)
	}
	return nil
}

// check validates e against the entries before it.
func (r *nodeRegistry) check(e *registryEntry, before []registryEntry) error {
	switch {
	case !nodeKey.MatchString(e.Key) || e.Key == fabricui.DefaultNodeKey || slices.Contains(pageNames, e.Key):
		return fmt.Errorf("node %q: the key must match %s and be neither %q nor a page name", e.Key, nodeKey, fabricui.DefaultNodeKey)
	case strings.TrimSpace(e.Label) == "":
		return fmt.Errorf("node %q: the label is empty", e.Key)
	}
	for _, o := range before {
		switch {
		case o.Key == e.Key:
			return fmt.Errorf("node %q is listed twice", e.Key)
		case o.Discriminator == e.Discriminator:
			return fmt.Errorf("node %q: discriminator %d is node %q's as well", e.Key, e.Discriminator, o.Key)
		case samePort(o.Listen, e.Listen):
			return fmt.Errorf("node %q: listen %q takes node %q's port", e.Key, e.Listen, o.Key)
		}
	}
	return nil
}

// samePort reports whether two listen addresses name one fixed UDP port
// ("" is node.Network's :5540; port 0 is an ephemeral one and never
// collides).
func samePort(a, b string) bool {
	_, pa, errA := splitListen(a)
	_, pb, errB := splitListen(b)
	return errA == nil && errB == nil && pa != 0 && pa == pb
}

// startAll starts every node of the registry, in its order. One that does not
// start stays listed with the reason — the pages reach it, to delete it — and
// is tried again while the reason can pass; the daemon runs on, as a start
// error of one node must not lock the operator out of the pages that fix it.
//
// It returns the keys of the nodes that did not start.
func (r *nodeRegistry) startAll(store storeCheck) (failed []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.entries {
		e := &r.entries[i]
		h := r.newHalf(registrySpec(r.primary, e))
		r.running[e.Key] = h
		err := r.clash(e)
		if e.Deleting {
			err = errDeleting
		}
		if err == nil {
			err = store.named(registryStore(e.Key))
		}
		if err != nil {
			r.refuse(h, err)
		} else {
			err = r.bring(h, nil)
		}
		if err != nil {
			failed = append(failed, e.Key)
		}
	}
	r.publish()
	return failed
}

// stopAll stops every running registry node, the last first: each
// half's current node, the one an erase brought back if any; then the
// nodes a failed stop left running — a Delete's whose reset failed
// (unreset), a Create's whose rollback failed (stranded) — so none
// outlives the daemon's stop.
//
// A Delete in flight holds r.mu: the daemon's stop cancelled it, and
// stopAll waits for it only within ctx.
func (r *nodeRegistry) stopAll(ctx context.Context) {
	if !lockWithin(ctx, &r.mu) {
		r.log.Warn("fabricserver.registry.stop_failed", slog.Any("error", fmt.Errorf("a Delete still holds the registry: %w", ctx.Err())))
		return
	}
	defer r.mu.Unlock()
	for i := len(r.entries) - 1; i >= 0; i-- {
		if h := r.running[r.entries[i].Key]; h != nil {
			_ = h.stop(ctx, r.log)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(r.unreset)) {
		_ = r.unreset[key].stop(ctx, r.log)
	}
	for _, key := range slices.Sorted(maps.Keys(r.stranded)) {
		// A stranded node wrote its store after its tombstone; stopped
		// now, the tombstone takes this time, so the next start removes
		// the store rather than keep it as stale.
		if r.stranded[key].stop(ctx, r.log) && removalKeyed(r.removing, key) {
			if err := r.tombstone(key); err != nil {
				r.log.Warn("fabricserver.registry.tombstone_kept", slog.String("node", key), slog.Any("error", err))
			}
		}
	}
	clear(r.running)
	clear(r.stranded)
}

// List is the registry's nodes, in their order of creation, from memory.
func (r *nodeRegistry) List() []fabricui.NodeEntry {
	return slices.Clone(*r.list.Load())
}

// publish rebuilds List's answer; r.mu is held, or r is not shared yet.
func (r *nodeRegistry) publish() {
	out := make([]fabricui.NodeEntry, 0, len(r.entries))
	for i := range r.entries {
		e := &r.entries[i]
		ne := fabricui.NodeEntry{Key: e.Key, Label: e.Label, Kind: "bridge", Config: r.config(e)}
		// The source is the half's switch, the same value across an erase
		// and a start that is tried again, so the pages keep its handler
		// (fabricui.NodeSwitch); a node whose reset in a Delete failed is
		// listed without one, to be deleted.
		if h := r.running[e.Key]; h != nil {
			ne.Source, ne.Erase, ne.Reports = h.sw, r.eraser(h), r.pageReports(h)
		}
		out = append(out, ne)
	}
	r.list.Store(&out)
}

// config is a registry node's configuration block on its status page.
func (r *nodeRegistry) config(e *registryEntry) *fabricui.NodeConfigView {
	return &fabricui.NodeConfigView{
		Source: fabricui.NodeConfigSourceRegistry, Label: e.Label, Listen: e.Listen,
		Discriminator: e.Discriminator,
		VendorID:      datatype.VendorID(r.primary.VendorID), VendorName: bridgeVendorName, //nolint:gosec // checked by bridgeConfig before the registry opens
		ProductID: uint16(r.primary.ProductID), ProductName: bridgeProductName, //nolint:gosec // as above
		Store: registryStore(e.Key),
	}
}

// Create allocates a node — its key from the label, the next free port
// after the default node's, a random discriminator no other node holds,
// a random valid passcode —, starts it with its bridge half, persists it
// and serves /bridge/<key>. Above --node-limit it wraps
// fabricui.ErrNodeLimit.
func (r *nodeRegistry) Create(ctx context.Context, spec fabricui.NodeSpec) (fabricui.NodeEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// A page's Create after the daemon's stop began would start a node
	// the stop does not end.
	if r.stopped() {
		return fabricui.NodeEntry{}, errors.New("node registry: the daemon is stopping")
	}
	if err := r.writable(); err != nil {
		return fabricui.NodeEntry{}, err
	}
	if len(r.entries) >= r.limit {
		return fabricui.NodeEntry{}, fmt.Errorf("%w: %d nodes beside the default node (--node-limit)", fabricui.ErrNodeLimit, r.limit)
	}
	key, err := r.allocKey(spec.Label)
	if err != nil {
		return fabricui.NodeEntry{}, err
	}
	e := registryEntry{Key: key, Label: strings.TrimSpace(spec.Label), CreatedAt: time.Now().UTC().Truncate(time.Second)}
	if e.Listen, err = r.allocListen(ctx); err != nil {
		return fabricui.NodeEntry{}, err
	}
	if e.Discriminator, e.Passcode, err = r.allocCredentials(); err != nil {
		return fabricui.NodeEntry{}, err
	}
	// The node lives as long as the daemon, not as the request that
	// created it (startHalf starts it on the daemon's context).
	h, err := r.startHalf(registrySpec(r.primary, &e)) //nolint:contextcheck // the node lives as long as the daemon
	if err != nil {
		r.dropNewStore(e.Key)
		return fabricui.NodeEntry{}, err
	}
	entries := append(slices.Clone(r.entries), e)
	if err := r.save(entries, r.removing); err != nil {
		if stopErr := r.end(context.WithoutCancel(ctx), h, false); stopErr != nil {
			// The node did not stop and keeps its store: it is not
			// removed under it.
			r.log.Warn("fabricserver.registry.rollback_stop_failed", slog.String("node", e.Key), slog.Any("error", stopErr))
			r.stranded[e.Key] = h
			// Its store is removed at the next start, if the
			// tombstone can be saved (a save just failed).
			_ = r.tombstone(e.Key)
			return fabricui.NodeEntry{}, err
		}
		_ = r.removeRecorded(e.Key, true)
		return fabricui.NodeEntry{}, err
	}
	r.entries = entries
	r.running[e.Key] = h
	r.publish()
	r.log.Info("fabricserver.registry.created", slog.String("node", e.Key), slog.String("listen", e.Listen))
	return (*r.list.Load())[len(r.entries)-1], nil
}

// Rename sets the label of the node key: the pages and the registry show
// it at once (up to go-fabric-ui's 64 characters), and the running node
// takes it, cut to 32 bytes on a rune boundary, as its NodeLabel (go-fabric
// Node.SetNodeLabel: persisted, reported to its subscribers;
// bridgeHalf.rename), so a controller sees the rename without a restart.
// A node that refuses it — a store that fails — is logged and keeps the
// registry's rename.
func (r *nodeRegistry) Rename(ctx context.Context, key, label string) error {
	if key == fabricui.DefaultNodeKey {
		return fmt.Errorf("%w: the default node's label is --bridge-label", fabricui.ErrDefaultNode)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.index(key)
	if i < 0 {
		return fmt.Errorf("node registry: no node %q", key)
	}
	if err := r.writable(); err != nil {
		return err
	}
	entries := slices.Clone(r.entries)
	entries[i].Label = strings.TrimSpace(label)
	if err := r.save(entries, r.removing); err != nil {
		return err
	}
	r.entries = entries
	r.publish()
	if h := r.running[key]; h != nil {
		if err := h.rename(context.WithoutCancel(ctx), entries[i].Label); err != nil {
			r.log.Warn("fabricserver.registry.rename_label", slog.String("node", key), slog.Any("error", err))
		}
	}
	return nil
}

// Delete ends the node key for good: /bridge/<key> is gone, its client
// receives server_shutdown, the node removes every fabric it holds (each
// controller's Leave event: they lose the node) and stops
// (node.FactoryReset), its store files are deleted, and so is its entry.
func (r *nodeRegistry) Delete(ctx context.Context, key string) error {
	if key == fabricui.DefaultNodeKey {
		return fmt.Errorf("%w: the default node is --bridge's", fabricui.ErrDefaultNode)
	}
	// A page that goes away does not leave a node half deleted; the
	// daemon's stop ends it.
	ctx, cancel := r.bounded(ctx, 30*time.Second)
	defer cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped() {
		return fmt.Errorf("%s: the daemon is stopping", nodeName(key))
	}
	i := r.index(key)
	if i < 0 {
		return fmt.Errorf("node registry: no node %q", key)
	}
	if err := r.writable(); err != nil {
		return err
	}
	if h := r.running[key]; h != nil && h.pending() {
		return fmt.Errorf("node registry: %s: %w", key, errNodePending)
	}
	// The decision is durable before the reset: a deletion the process did not
	// survive is finished by the next start (finishRemovals).
	if err := r.mark(i, true); err != nil {
		return err
	}
	if err := r.deleteMarked(ctx, i); err != nil {
		// Told to the user, who decides again. A deletion the daemon's stop
		// cut short keeps its mark.
		if i = r.index(key); i >= 0 && !r.stopped() {
			if merr := r.mark(i, false); merr != nil {
				r.log.Warn("fabricserver.registry.mark_kept", slog.String("node", key), slog.Any("error", merr),
					slog.String("reason", "the deletion failed and could not be taken back in nodes.json: the next start finishes it"))
			}
		}
		return err
	}
	return nil
}

// mark records in nodes.json whether the entry i is being deleted; r.mu held.
func (r *nodeRegistry) mark(i int, deleting bool) error {
	entries := slices.Clone(r.entries)
	entries[i].Deleting = deleting
	if err := r.save(entries, r.removing); err != nil {
		return err
	}
	r.entries = entries
	return nil
}

// deleteMarked is Delete of the entry i, marked; r.mu held.
func (r *nodeRegistry) deleteMarked(ctx context.Context, i int) error {
	key := r.entries[i].Key
	// closed: the node's store is known closed, so its instance lock is
	// free and its files go with it. A FactoryReset that returns nil has
	// stopped the node and closed the store it opened (go-fabric v0.41.0
	// node/factory_reset.go:91-92, closeOwnedDB); end returns nil only
	// then. A node that never came up keeps its .lock and .pid (removeStore).
	closed := false
	if h := r.running[key]; h != nil {
		ran := h.live() != nil
		err := r.end(ctx, h, true)
		delete(r.running, key)
		if err != nil {
			r.unreset[key] = h
			r.publish()
			return fmt.Errorf("node registry: %s: reset: %w", key, err)
		}
		closed = ran
	} else if h := r.unreset[key]; h != nil {
		if _, err := resetNodeFor(ctx, h); err != nil {
			return fmt.Errorf("node registry: %s: reset: %w", key, err)
		}
		closed = true
	}
	delete(r.unreset, key)
	// The entry goes and the tombstone comes in one save: the store is
	// removed only on that durable record, and a removal that fails here
	// is finished by the next start.
	entries := slices.Delete(slices.Clone(r.entries), i, i+1)
	removing := withRemoval(r.removing, key)
	if err := r.save(entries, removing); err != nil {
		r.publish()
		return err
	}
	r.entries, r.removing = entries, removing
	if err := r.removeStore(key, closed); err != nil {
		r.publish()
		return err
	}
	r.clearTombstone(key)
	r.publish()
	r.log.Info("fabricserver.registry.deleted", slog.String("node", key))
	return nil
}

// withRemoval is removing with key's tombstone at the current time, in
// place of one key already had: the files are not to be modified after
// it.
func withRemoval(removing []removal, key string) []removal {
	m := removal{Key: key, At: time.Now().UTC()}
	if i := slices.IndexFunc(removing, func(o removal) bool { return o.Key == key }); i >= 0 {
		out := slices.Clone(removing)
		out[i] = m
		return out
	}
	return append(slices.Clone(removing), m)
}

// tombstone records in nodes.json that the store of key is to be
// removed, the node being stopped; r.mu held.
func (r *nodeRegistry) tombstone(key string) error {
	removing := withRemoval(r.removing, key)
	if err := r.save(r.entries, removing); err != nil {
		return err
	}
	r.removing = removing
	return nil
}

// clearTombstone drops key's tombstone once its store files are gone; a
// save that fails leaves it, and the next start clears it (the files are
// gone, removeStore finds nothing). r.mu held.
func (r *nodeRegistry) clearTombstone(key string) {
	removing := slices.DeleteFunc(slices.Clone(r.removing), func(m removal) bool { return m.Key == key })
	if err := r.save(r.entries, removing); err != nil {
		r.log.Warn("fabricserver.registry.tombstone_kept", slog.String("node", key), slog.Any("error", err))
		return
	}
	r.removing = removing
}

// removeRecorded removes the store of key on a durable record: the
// tombstone first, then the files, then the tombstone again. Without the
// record nothing is removed (the file stays, named by no entry). r.mu
// held. Where no store file is there (a node that did not start far
// enough to make one), nothing is recorded. closed is removeStore's.
func (r *nodeRegistry) removeRecorded(key string, closed bool) error {
	if files, err := r.storeFiles(key); err == nil && len(files) == 0 {
		return nil
	}
	if err := r.tombstone(key); err != nil {
		return err
	}
	if err := r.removeStore(key, closed); err != nil {
		return err
	}
	r.clearTombstone(key)
	return nil
}

// dropNewStore removes the store of a Create whose node did not start. The
// key had no store before (allocKey) and no entry names it, so its files are
// this Create's and need no tombstone: on a full disk none could be saved.
// What cannot be removed is logged and, if that can be saved, left to the next
// start. r.mu held.
func (r *nodeRegistry) dropNewStore(key string) {
	err := r.removeStore(key, false)
	if err == nil {
		return
	}
	r.log.Warn("fabricserver.registry.removal_failed", slog.String("node", key), slog.Any("error", err))
	if err := r.tombstone(key); err != nil {
		r.log.Warn("fabricserver.registry.tombstone_failed", slog.String("node", key), slog.Any("error", err))
	}
}

// finishRemovals removes the stores nodes.json's tombstones name — the
// removals an earlier run decided and could not finish — and clears each
// tombstone once its files are gone. It is called once the default node's
// store proved the key nodes.json is written under: before any registry node
// starts, or later when that store opened late. No entry has a tombstoned
// key; a node a Create of this run left behind (stranded) keeps its files
// until the next start. It removes nothing else: a store file no entry and no tombstone names stays
// (unnamedStores). Nor does it remove the files of a tombstone that is
// stale — one of them modified after the tombstone's time, or the time
// unknown: they are kept, the tombstone is cleared and
// tombstone_stale names the file; a file whose state cannot be read keeps
// the files and the tombstone.
func (r *nodeRegistry) finishRemovals() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.finishDeletions()
	for _, m := range slices.Clone(r.removing) {
		key := m.Key
		if r.stranded[key] != nil {
			continue
		}
		files, err := r.storeFiles(key)
		if err != nil {
			r.log.Warn("fabricserver.registry.removal_failed", slog.String("node", key), slog.Any("error", err))
			continue
		}
		// Every file is modified after a zero At (a time unknown).
		if i := slices.IndexFunc(files, func(f storeFile) bool { return f.mod.After(m.At) }); i >= 0 {
			reason := "modified after the tombstone (" + m.At.Format(time.RFC3339Nano) + "): a later node of the key wrote it, the store is kept"
			if m.At.IsZero() {
				reason = "the tombstone has no time (written by an earlier version): the store is kept"
			}
			r.log.Warn("fabricserver.registry.tombstone_stale", slog.String("node", key), slog.String("file", files[i].name), slog.String("reason", reason))
			r.clearTombstone(key)
			continue
		}
		// No node of this process holds the store, and the storage
		// directory's lock refuses a second daemon on it.
		if err := r.removeStore(key, true); err != nil {
			r.log.Warn("fabricserver.registry.removal_failed", slog.String("node", key), slog.Any("error", err))
			continue
		}
		r.clearTombstone(key)
		r.log.Info("fabricserver.registry.removal_finished", slog.String("node", key), slog.String("file", registryStore(key)))
	}
}

// errDeleting is why an entry marked Deleting does not start.
var errDeleting = errors.New("its deletion was cut short: it is finished once the first device node runs, or by deleting the node again")

// finishDeletions turns the entries whose deletion an earlier run began into
// tombstones, whose stores finishRemovals removes: the node held its fabrics
// when the run ended, or its reset was under way, so a controller that did not
// get the Leave event keeps it until the user removes it there. r.mu held.
func (r *nodeRegistry) finishDeletions() {
	entries, removing := []registryEntry{}, r.removing
	var gone []string
	for i := range r.entries {
		e := &r.entries[i]
		// A Delete of this run that failed is the user's to repeat.
		if h := r.running[e.Key]; !e.Deleting || h != nil && h.live() != nil || r.unreset[e.Key] != nil {
			entries = append(entries, *e)
			continue
		}
		gone = append(gone, e.Key)
		removing = withRemoval(removing, e.Key)
	}
	if len(gone) == 0 {
		return
	}
	if err := r.save(entries, removing); err != nil {
		r.log.Warn("fabricserver.registry.deletion_unfinished", slog.Any("nodes", gone), slog.Any("error", err))
		return
	}
	r.entries, r.removing = entries, removing
	for _, key := range gone {
		if h := r.running[key]; h != nil {
			_ = r.end(context.Background(), h, false) // without a run there is nothing to fail
			delete(r.running, key)
		}
		r.log.Warn("fabricserver.registry.deletion_finished", slog.String("node", key),
			slog.String("reason", "the daemon ended while the node was being deleted: a controller that still shows it was not told, remove it there"))
	}
	r.publish()
}

// storeFile is one store file of a node that exists, by name, with its
// modification time.
type storeFile struct {
	name string
	mod  time.Time
}

// storeFiles lists the store files of key that exist; a file whose state
// cannot be read is an error.
func (r *nodeRegistry) storeFiles(key string) ([]storeFile, error) {
	var out []storeFile
	for _, suffix := range storeFileSuffixes {
		name := registryStore(key) + suffix
		fi, err := os.Lstat(filepath.Join(r.dir, name))
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return nil, err
		default:
			out = append(out, storeFile{name: name, mod: fi.ModTime()})
		}
	}
	return out, nil
}

// unnamedStores lists the bridge-<key>.db files of --storage-path that no
// entry and no tombstone names. The daemon never removes one: a missing
// or older nodes.json would name none, and the store may hold a node's
// fabric.
func (r *nodeRegistry) unnamedStores() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed != nil {
		return nil // nodes.json may name them
	}
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		key, ok := strings.CutPrefix(e.Name(), "bridge-")
		if !ok || e.IsDir() {
			continue
		}
		if key, ok = strings.CutSuffix(key, ".db"); ok && key != "" && r.index(key) < 0 && !removalKeyed(r.removing, key) {
			out = append(out, e.Name())
		}
	}
	return out
}

func (r *nodeRegistry) index(key string) int {
	return slices.IndexFunc(r.entries, func(e registryEntry) bool { return e.Key == key })
}

// save writes nodes.json atomically and durably (writeFileAtomic),
// readable by the owner only: it holds the nodes' passcodes; sealed under
// the current key when one is set.
func (r *nodeRegistry) save(entries []registryEntry, removing []removal) error {
	b, err := json.MarshalIndent(registryData{Nodes: entries, Removing: removing}, "", "  ")
	if err != nil {
		return err
	}
	if b, err = sealfile.Seal(filepath.Join(r.dir, registryFile), b, r.keys.Current); err != nil {
		return fmt.Errorf("node registry: %w", err)
	}
	if err := writeFileAtomic(r.dir, registryFile, b); err != nil {
		return fmt.Errorf("node registry: %w", err)
	}
	return nil
}

// storeFileSuffixes are the files of a node's store beside its name: the
// SQLite database, its journal files, and go-fabric's instance lock
// (<store>.lock) with the pid file naming its holder (<store>.pid;
// store.OpenSQLite since go-fabric v0.40.0), which stay after the store
// closed.
var storeFileSuffixes = []string{"", "-wal", "-shm", "-journal", lockSuffix, pidSuffix}

// lockSuffix and pidSuffix name go-fabric's instance lock files of a
// store (go-fabric v0.41.0 store/lock.go:38-41).
const (
	lockSuffix = ".lock"
	pidSuffix  = ".pid"
)

// removeStore deletes the store files of the node key: the SQLite
// database, its journal files, and a backup's snapshot of it, whose
// fabrics and keys would otherwise survive the deletion — and, when the
// store is known closed, its instance lock and pid file. Without closed
// they stay: removing a lock file a store still holds would let a second
// opener lock a new file beside it (go-fabric v0.41.0
// store/lock.go:121-124, why the lock file stays after close).
func (r *nodeRegistry) removeStore(key string, closed bool) error {
	var errs []error
	base := filepath.Join(r.dir, registryStore(key))
	for _, suffix := range append(slices.Clone(storeFileSuffixes), snapshotSuffix) {
		if !closed && (suffix == lockSuffix || suffix == pidSuffix) {
			continue
		}
		if err := os.Remove(base + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// keyFold transliterates the letters a German or Nordic label carries
// before the slug drops what is not ASCII.
var keyFold = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "å", "aa", "æ", "ae", "ø", "oe")

// slugMax leaves room for a "-NNN" suffix within nodeKey's 28 bytes.
const slugMax = 24

// allocKey is a key from label: lower-case ASCII letters and digits,
// every other run one "-", at most slugMax bytes ("node" when nothing
// remains); a key the registry, the default node or a page name holds,
// or whose store file is on disk (a store this registry does not own:
// it is never adopted), takes the first free suffix "-2", "-3", …, "-999"
// (what slugMax leaves room for). A storage directory that does not say
// whether a store is there is an error.
func (r *nodeRegistry) allocKey(label string) (string, error) {
	var b strings.Builder
	dash := false
	for _, c := range keyFold.Replace(strings.ToLower(label)) {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			b.WriteRune(c)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.TrimRight(b.String(), "-")
	if len(slug) > slugMax {
		slug = strings.TrimRight(slug[:slugMax], "-")
	}
	if slug == "" {
		slug = "node"
	}
	taken := func(k string) (bool, error) {
		if k == fabricui.DefaultNodeKey || slices.Contains(pageNames, k) || r.index(k) >= 0 ||
			r.stranded[k] != nil || r.unreset[k] != nil || removalKeyed(r.removing, k) {
			return true, nil
		}
		_, err := os.Stat(filepath.Join(r.dir, registryStore(k)))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return true, err
	}
	key := slug
	for n := 2; n <= 1000; n++ {
		held, err := taken(key)
		if err != nil {
			return "", fmt.Errorf("node registry: a key for %q: %w", label, err)
		}
		if !held {
			return key, nil
		}
		key = slug + "-" + strconv.Itoa(n)
	}
	return "", fmt.Errorf("node registry: every key for %q is taken: use another label", label)
}

// allocListen is the next free UDP port after the default node's, on its
// host: one no registry node holds and the host can bind. A default node
// on an ephemeral port (0) gives every registry node one too.
func (r *nodeRegistry) allocListen(ctx context.Context) (string, error) {
	host, base, err := splitListen(r.primary.Listen)
	if err != nil {
		return "", fmt.Errorf("--bridge-listen %q: %w", r.primary.Listen, err)
	}
	if base == 0 {
		return net.JoinHostPort(host, "0"), nil
	}
	held := map[int]bool{base: true}
	for _, e := range r.entries {
		if _, p, err := splitListen(e.Listen); err == nil {
			held[p] = true
		}
	}
	for p := base + 1; p <= 65535; p++ {
		addr := net.JoinHostPort(host, strconv.Itoa(p))
		if !held[p] && r.probe(ctx, addr) {
			return addr, nil
		}
	}
	return "", fmt.Errorf("node registry: no free UDP port after %d", base)
}

// udpFree reports whether addr can be bound for UDP now.
func udpFree(ctx context.Context, addr string) bool {
	pc, err := (&net.ListenConfig{}).ListenPacket(ctx, "udp", addr)
	if err != nil {
		return false
	}
	_ = pc.Close()
	return true
}

// allocCredentials draws a node's discriminator and passcode with
// go-fabric's node.NewCommissioningCredentials (a random 12-bit
// discriminator, a random passcode node.Config.Validate accepts), drawing
// again while the discriminator is another node's: a commissioner tells
// the nodes apart by it.
func (r *nodeRegistry) allocCredentials() (discriminator uint16, passcode uint32, err error) {
	for range 64 {
		c, err := node.NewCommissioningCredentials()
		if err != nil {
			return 0, 0, err
		}
		if uint(c.Discriminator) == r.primary.Discriminator || slices.ContainsFunc(r.entries, func(e registryEntry) bool { return e.Discriminator == c.Discriminator }) {
			continue
		}
		return c.Discriminator, c.Passcode, nil
	}
	return 0, 0, errors.New("node registry: no free discriminator drawn")
}
