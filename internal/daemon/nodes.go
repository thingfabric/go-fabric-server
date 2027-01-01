// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
)

// nodeSpec is one device node of the bridge half: the node of the
// --bridge-* flags under the key "default", or a node of the registry
// (nodes.json, registry.go). The key is the node's identity
// (docs/by_design.md B23): it names the node in the pages' selector, in
// /bridge/<key> and in its store file.
type nodeSpec struct {
	Key, Listen, Label                           string
	Passcode, Discriminator, VendorID, ProductID uint
	// Store is the node's store file under --storage-path, Serial its
	// SerialNumber (an input of the UniqueID the facade derives, so it
	// differs per node).
	Store, Serial string
}

// nodeKey is a registry node's key: go-fabric-ui's NodeEntry.Key pattern
// (^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$), narrowed to 28 bytes so the
// SerialNumber "FSB-<key>" stays within BasicInformation's "max 32"
// (go-fabric parity/schema.json, BasicInformation SerialNumber, id 15).
var nodeKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,27}$`)

// pageNames are the node family's page names, which go-fabric-ui's
// NodeEntry.Key must not be (its doc at v0.6.0).
var pageNames = []string{"status", "pair", "fabrics", "selection", "endpoints", "endpoint", "surface", "diagnostics", "topology"}

// primaryNode is the node of the --bridge-* flags, the default node:
// key "default", store bridge.db, serial FABRIC-SERVER-BRIDGE.
func primaryNode(c Config) nodeSpec {
	return nodeSpec{
		Key: fabricui.DefaultNodeKey, Listen: c.BridgeListen, Label: c.BridgeLabel,
		Passcode: c.BridgePasscode, Discriminator: c.BridgeDiscriminator,
		VendorID: c.BridgeVendorID, ProductID: c.BridgeProductID,
		Store: primaryStore, Serial: "FABRIC-SERVER-BRIDGE",
	}
}

// registrySpec is the spec of a registry node: its own key, label,
// listen address, discriminator and passcode; the vendor and product of
// the --bridge-* node; the store bridge-<key>.db and the serial FSB-<key>.
func registrySpec(primary nodeSpec, e *registryEntry) nodeSpec {
	return nodeSpec{
		Key: e.Key, Listen: e.Listen, Label: e.Label,
		Passcode: uint(e.Passcode), Discriminator: uint(e.Discriminator),
		VendorID: primary.VendorID, ProductID: primary.ProductID,
		Store: registryStore(e.Key), Serial: "FSB-" + e.Key,
	}
}

// primaryStore is the default node's store file under --storage-path.
const primaryStore = "bridge.db"

// registryStore is a registry node's store file under --storage-path.
func registryStore(key string) string { return "bridge-" + key + ".db" }

// splitListen is a listen address's host and UDP port ("" is
// node.Network's :5540).
func splitListen(addr string) (host string, port int, err error) {
	if addr == "" {
		return "", 5540, nil
	}
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0, err
	}
	port, err = strconv.Atoi(p)
	if err != nil || port < 0 || port > 65535 {
		return "", 0, fmt.Errorf("port %q", p)
	}
	return host, port, nil
}

// removedFlag is a flag this release no longer has: setting it, on the
// command line or through its environment variable, stops the start with
// the flag's migration instead of flag's "flag provided but not defined".
type removedFlag string

func (removedFlag) String() string     { return "" }
func (f removedFlag) Set(string) error { return fmt.Errorf("removed: %s", string(f)) }

// liveNode is one run of a device node: the node and the bridge half
// bound to it. Both are single-use — a stopped node.Node does not start
// again (go-fabric node/factory_reset.go:30-33 at v0.18.0), nor does a
// bridgeapi.Server (Server.Start) — so an erase replaces the pair.
type liveNode struct {
	node *node.Node
	srv  *bridgeapi.Server
}

// bridgeHalf is one device node under its key, across its starts and erases:
// its spec, the run that serves it now — none while no start brought one up —
// and the pages' source, a fabricui.NodeSwitch over the current run's node
// (go-fabric-ui 0.7.1), pending with the reason while there is none, so the
// pages keep one source. The nodeLifecycle drives it; nothing else starts,
// erases or stops its node.
type bridgeHalf struct {
	spec nodeSpec
	sw   *fabricui.NodeSwitch
	// mu serialises the half's lifecycle: an erase, the end of a
	// registry node, the daemon's stop.
	mu  sync.Mutex
	cur atomic.Pointer[liveNode]
	// failed is the half's warning: a start or an erase that failed, or one
	// that left something out; nil without one.
	failed atomic.Pointer[nodeFailure]
	// ended (under mu): the half is stopped or deleted for good, and an
	// erase no longer brings it back.
	ended bool

	// ph guards phase, where the run cur points at stands, and unwait,
	// which ends that run's wait for its first declaration. It is a lock
	// of its own: an erase and a stop hold mu while they wait on the
	// node, and primed, which takes ph, runs under the half's declaration
	// lock.
	ph     sync.Mutex
	phase  runPhase
	unwait context.CancelFunc
}

// runPhase is where a run of a device node stands (nodeLifecycle.launch).
// The phases, and a start that waits for the first batch, are those of
// go-ha2fabric's cmd/ha2fabric/nodes.go (918f58b), where they came first.
type runPhase uint8

const (
	// phaseRunning: the node started; the zero phase, a half around a
	// node started by its maker.
	phaseRunning runPhase = iota
	// phasePending: the node is built, its half bound and serving its
	// client, the node not started; it waits for the client's first
	// declaration, at most primeBound.
	phasePending
	// phaseFailed: the node's start after its pending failed; the node is
	// stopped (node_start_failed).
	phaseFailed
	// phaseEnded: the half stopped, ended or erased the run.
	phaseEnded
)

// enter moves the current run to p and ends its wait once it left
// pending; h.ph is held.
func (h *bridgeHalf) enter(p runPhase) {
	h.phase = p
	if p != phasePending && h.unwait != nil {
		h.unwait()
		h.unwait = nil
	}
}

// pending reports whether the current run waits for its first
// declaration, its start under way included.
func (h *bridgeHalf) pending() bool {
	h.ph.Lock()
	defer h.ph.Unlock()
	return h.cur.Load() != nil && h.phase == phasePending
}

// errNodePending is an erase's and a Delete's answer while the node is
// pending: both act on a node that ran (or whose start failed), and a
// pending node starts within primeBound.
var errNodePending = errors.New("the node has not started yet: it waits for its bridge client's first declaration; try again once it runs")

// errNodeDown is an erase's answer while no start brought the node up: its
// store is not open, and what keeps the node down is not in the fabrics an
// erase removes.
var errNodeDown = errors.New("the node did not start, so nothing of it can be erased: the status page and the log name the reason")

// nodeFailure is a half's warning: its code (eraseFailedCode and the others
// there), the error, and when the host first saw that code
// (fabricui.Warning.Since).
type nodeFailure struct {
	code  string
	err   error
	since time.Time
}

// rename sets the half's label: the spec an erase restarts the node with
// (the full label), and the running node's NodeLabel (Node.SetNodeLabel),
// the label cut to 32 bytes on a rune boundary (device.ComposeNodeLabel,
// as bridgeConfig cuts it). An ended half changes its spec only.
func (h *bridgeHalf) rename(ctx context.Context, label string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.spec.Label = label
	if run := h.live(); run != nil && !h.ended {
		return run.node.SetNodeLabel(ctx, device.ComposeNodeLabel(matterProfile(), label, ""))
	}
	return nil
}

// fail records the half's warning; a failure of the same kind again keeps its
// first sighting. h.mu is held, or h.ph while the run is pending (an erase
// refuses a pending node).
func (h *bridgeHalf) fail(code string, err error, now time.Time) {
	if prev := h.failed.Load(); prev != nil && prev.code == code {
		now = prev.since
	}
	h.failed.Store(&nodeFailure{code: code, err: err, since: now})
}

// down records a start of h that failed, as the half's warning and, while no
// run stands behind the pages, as the reason the switch gives: with retry it
// is tried again. A restart after an erase keeps its own code.
func (h *bridgeHalf) down(err error, retry bool) {
	h.ph.Lock()
	defer h.ph.Unlock()
	code := startFailedCode
	if f := h.failed.Load(); f != nil && f.code == restartFailedCode {
		code = restartFailedCode
	}
	h.fail(code, err, time.Now())
	if h.cur.Load() != nil {
		return
	}
	hint := wayOut(err)
	if retry {
		hint = retryHint
	}
	h.sw.SetPending(fabricui.NodePending{Reason: "the node did not start: " + err.Error() + " (" + hint + ")", Since: h.failed.Load().since})
}

// up reports whether the current run serves its client, its node running or
// waiting for the first declaration.
func (h *bridgeHalf) up() bool {
	h.ph.Lock()
	defer h.ph.Unlock()
	return h.cur.Load() != nil && (h.phase == phaseRunning || h.phase == phasePending)
}

// live is the run that serves the half now; nil before a start brought one up.
func (h *bridgeHalf) live() *liveNode { return h.cur.Load() }

// stop stops the half's current node at the daemon's shutdown — the one
// an erase brought back, if any. Run shuts the halves' servers down with
// their routes.
// A stop that fails (its context, the daemon's teardown budget, ended
// first) is logged and answered false: the node may still hold its
// ports and store.
//
// An erase in flight holds h.mu: the daemon's stop cancelled it
// (nodeLifecycle.stopping), and the stop waits for it only within ctx,
// so the teardown budget bounds it.
func (h *bridgeHalf) stop(ctx context.Context, log *slog.Logger) bool {
	if !lockWithin(ctx, &h.mu) {
		log.Warn("fabricserver.node.stop_failed", slog.String("node", h.spec.Key), slog.Any("error", fmt.Errorf("an erase still holds the node: %w", ctx.Err())))
		return false
	}
	defer h.mu.Unlock()
	h.ended = true
	h.leave()
	run := h.live()
	if run == nil {
		return true
	}
	if err := stopNode(run.node, ctx); err != nil {
		log.Warn("fabricserver.node.stop_failed", slog.String("node", h.spec.Key), slog.Any("error", err))
		return false
	}
	return true
}

// leave ends the current run's phase: a pending one stops waiting, and a
// start under way finds it ended (primed), so its node is the caller's to
// stop.
func (h *bridgeHalf) leave() {
	h.ph.Lock()
	defer h.ph.Unlock()
	h.enter(phaseEnded)
}

// resetNode, stopNode and startNode are node.FactoryReset, node.Stop and
// node.Start; variables so a test can make them fail or hang.
var (
	resetNode = (*node.Node).FactoryReset
	stopNode  = (*node.Node).Stop
	startNode = (*node.Node).Start
)

// primeBound bounds how long a device node with fabrics stays pending for
// its bridge client's first declaration before it starts without it
// (nodeLifecycle.launch). A variable so a test can shorten it.
var primeBound = 2 * time.Minute

// eraseTimeout bounds an erase, as the registry's Delete: a page that goes
// away does not leave a node half erased.
const eraseTimeout = 30 * time.Second

// The pages' warning codes of a node an erase did not bring back
// (fabricui.Warning.Code): the erase failed (node.FactoryReset; the node
// is not restarted), or the new node did not start; and of a node whose
// start after its pending failed.
const (
	eraseFailedCode   = "node_erase_failed"
	restartFailedCode = "node_restart_failed"
	startFailedCode   = "node_start_failed"
	// eraseIncompleteCode: the node is erased and runs again, and the erase
	// left something undone (resetOwed).
	eraseIncompleteCode = "node_erase_incomplete"
	// startIncompleteCode: the node runs, and a step of its start failed
	// closed (node.ErrStartIncomplete).
	startIncompleteCode = "node_start_incomplete"
)

// nodeLifecycle starts, erases and ends the device nodes — the default
// node and the registry's — in one place: each node through startFunc on
// the daemon's context, its bridge half at its route, its source the
// half's NodeSwitch.
type nodeLifecycle struct {
	ctx context.Context // the daemon's: the nodes' lifetime
	// done ends when the daemon's stop begins (stopping), or with ctx: an
	// erase or a Delete in flight is cancelled then, so the teardown does
	// not wait for its own 30 s.
	done   context.Context
	halt   context.CancelFunc
	start  startFunc
	routes *bridgeRoutes
	log    *slog.Logger
	// dir is --storage-path, where an erase removes the store's backup
	// snapshot (removeSnapshot); empty removes none.
	dir string
	// starts tries a node again whose start failed for a reason that can
	// pass; nil tries none again.
	starts *starter
	// reports is the server's own report kind, which a node's pages list
	// beside the node's reports (pageReports); nil serves the node's alone.
	reports *serverReports

	mu     sync.Mutex
	halves []*bridgeHalf // started and not ended, the default first
}

// pageReports is the report source h's node pages serve: the node's
// reports through its switch, so they follow an erase, with the server's
// kind — the source its /bridge path serves. Nil without a lifecycle or
// the server's kind: the pages serve fabricui.NodeReports.
func (l *nodeLifecycle) pageReports(h *bridgeHalf) fabricui.DiagnosticReportSource {
	if l == nil || l.reports == nil || h == nil || h.sw == nil {
		return nil
	}
	return nodeReports(h.sw, l.reports)
}

func newNodeLifecycle(ctx context.Context, start startFunc, routes *bridgeRoutes, log *slog.Logger) *nodeLifecycle {
	done, halt := context.WithCancel(ctx)
	return &nodeLifecycle{ctx: ctx, done: done, halt: halt, start: start, routes: routes, log: log}
}

// stopping marks the daemon's stop: an erase or a Delete in flight is
// cancelled, and no erase, Delete or Create starts any more (stopped).
func (l *nodeLifecycle) stopping() { l.halt() }

// stopped reports whether the daemon's stop began; a nil lifecycle (a
// registry without nodes) never stops.
func (l *nodeLifecycle) stopped() bool { return l != nil && l.done.Err() != nil }

// bounded is ctx without its cancellation (a page that goes away does
// not leave a node half erased or deleted), ending after timeout or when
// the daemon's stop begins.
func (l *nodeLifecycle) bounded(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	if l == nil {
		// A registry without nodes (a test's): nothing to stop.
		return bctx, cancel
	}
	stop := context.AfterFunc(l.done, cancel)
	return bctx, func() { stop(); cancel() }
}

// lockWithin takes mu, or gives up when ctx ends first; true when it
// holds mu.
func lockWithin(ctx context.Context, mu *sync.Mutex) bool {
	if mu.TryLock() {
		return true
	}
	got, abandoned := make(chan struct{}), make(chan struct{})
	go func() {
		mu.Lock()
		select {
		case got <- struct{}{}:
		case <-abandoned:
			mu.Unlock()
		}
	}()
	select {
	case <-got:
		return true
	case <-ctx.Done():
		close(abandoned)
		return false
	}
}

// nodePart is the part (partLedger) of the device node key, named as its path:
// "bridge" for the default node, "bridge/<key>" for another.
func nodePart(key string) string {
	if key == fabricui.DefaultNodeKey {
		return partBridge
	}
	return partBridge + "/" + key
}

// newHalf is the half of s without a run, in the lifecycle and at
// /bridge/<key> (and /bridge for the first), which answers 503 until a start
// brings one up.
func (l *nodeLifecycle) newHalf(s nodeSpec) *bridgeHalf {
	h := &bridgeHalf{spec: s, sw: fabricui.NewPendingNodeSwitch(fabricui.NodePending{Reason: "the node starts", Since: time.Now()})}
	l.routes.add(routeHalf{Key: s.Key})
	l.mu.Lock()
	l.halves = append(l.halves, h)
	l.mu.Unlock()
	return h
}

// forget takes h out of the lifecycle, its route and its part.
func (l *nodeLifecycle) forget(h *bridgeHalf) {
	l.mu.Lock()
	l.halves = slices.DeleteFunc(l.halves, func(o *bridgeHalf) bool { return o == h })
	l.mu.Unlock()
	l.routes.remove(h.spec.Key)
	l.starts.end(nodePart(h.spec.Key))
}

// startHalf starts the node of s once; one that fails leaves no half behind.
func (l *nodeLifecycle) startHalf(s nodeSpec) (*bridgeHalf, error) {
	h := l.newHalf(s)
	if err := l.attempt(h); err != nil {
		l.forget(h)
		return nil, err
	}
	if l.starts != nil {
		l.starts.parts.waits(nodePart(s.Key))
	}
	return h, nil
}

// bring starts h's node, and again in the background while it fails for a
// reason that can pass. opened, when not nil, is called after the start that
// brought it up. The error is the first attempt's; the half stays either way.
func (l *nodeLifecycle) bring(h *bridgeHalf, opened func()) error {
	return l.starts.start(nodePart(h.spec.Key), l.trying(h, opened))
}

// trying is bring's attempt.
func (l *nodeLifecycle) trying(h *bridgeHalf, opened func()) func(context.Context) error {
	return func(context.Context) error {
		err := l.attempt(h) //nolint:contextcheck // the node lives as long as the daemon
		if err == nil && opened != nil {
			opened()
		}
		switch {
		case err == nil && h.pending():
			return errPartWaits
		case err != nil && !errors.Is(err, errPartGone):
			h.down(err, passing(err))
		}
		return err
	}
}

// refuse records that h's node cannot start, for err.
func (l *nodeLifecycle) refuse(h *bridgeHalf, err error) {
	h.down(err, false)
	l.starts.settle(nodePart(h.spec.Key), err, nil)
}

// attempt gives h a run unless it has one that serves: a stopped one of a start
// that failed after its pending goes first, with its client, which dials the
// same route back.
func (l *nodeLifecycle) attempt(h *bridgeHalf) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.ended || l.stopped():
		return errPartGone
	case h.up():
		return nil
	}
	if old := h.live(); old != nil {
		ctx, cancel := l.bounded(l.ctx, eraseTimeout)
		defer cancel()
		shutdownHalf(ctx, old.srv)
		if err := stopNode(old.node, ctx); err != nil {
			return fmt.Errorf("%s: stopping the run that failed: %w", nodeName(h.spec.Key), err)
		}
	}
	return l.run(h)
}

// run builds a node for h, launches it and serves its half at h's route; h.mu
// is held. The node lives as long as the daemon, not as the request that asked
// for it.
func (l *nodeLifecycle) run(h *bridgeHalf) error {
	run, err := l.start(l.ctx, h.spec, func() { l.primed(l.ctx, h) })
	if err != nil {
		return err
	}
	before := h.failed.Swap(nil)
	if err := l.launch(l.ctx, h, &run); err != nil {
		h.failed.Store(before)
		return err
	}
	return nil
}

// launch makes run h's current run and starts its node, or makes it
// pending. Start re-establishes the controllers' former subscriptions
// (go-fabric node/node.go:1477, :1613 at v0.38.2), and each priming
// report reads the tree present at that moment, so a host whose devices
// arrive asynchronously applies its first batch before node.Start
// (go-fabric docs/guides/embed-in-a-daemon.md:170-180 at v0.38.2). A
// bridge client connects only after the daemon serves, so:
//
//   - a node without a fabric starts at once, as before: no controller
//     holds anything of it to prime, and a start that fails is the
//     caller's error;
//   - a node with fabrics is pending: its half serves its client, the
//     pages show the node pending (fabricui.NodeSwitch), and it starts
//     when the client's first declaration is applied (the half's
//     Options.Primed, primed), or after primeBound without one
//     (awaitPrime). A start that fails then is the node's state
//     (node_start_failed), not the daemon's.
//
// A node whose fabrics cannot be read starts at once too: its start
// reads the same store and reports what fails. ctx is the node's
// lifetime, the daemon's.
func (l *nodeLifecycle) launch(ctx context.Context, h *bridgeHalf, run *liveNode) error {
	fabrics, err := run.node.FabricInfos(ctx)
	if err != nil || len(fabrics) == 0 {
		err := startNode(run.node, ctx)
		if err != nil && !errors.Is(err, node.ErrStartIncomplete) {
			sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), halfShutdownBudget)
			run.srv.Shutdown(sctx)
			_ = stopNode(run.node, sctx)
			cancel()
			return fmt.Errorf("%s: %w", nodeName(h.spec.Key), err)
		}
		h.ph.Lock()
		h.cur.Store(run)
		h.enter(phaseRunning)
		h.show(run.node)
		h.ph.Unlock()
		l.routes.replace(h.spec.Key, run.srv) // before it is told as ready
		l.ready(h, err)
		return nil
	}
	l.routes.replace(h.spec.Key, run.srv)
	l.pend(h, run, len(fabrics)) //nolint:contextcheck // the wait ends with the daemon's stop (l.done), which ends before ctx
	return nil
}

// pend makes run h's current run, pending: the pages' switch pending with
// the reason, and awaitPrime armed. fabrics is the count it waits for.
func (l *nodeLifecycle) pend(h *bridgeHalf, run *liveNode, fabrics int) {
	wait, unwait := context.WithCancel(l.done)
	bound := primeBound
	p := fabricui.NodePending{
		Reason: "waiting for the bridge client's first declaration, which the node starts with; without one it starts after " + bound.String(),
		Since:  time.Now(),
	}
	h.ph.Lock()
	h.cur.Store(run)
	h.enter(phasePending)
	h.unwait = unwait
	if h.sw == nil {
		h.sw = fabricui.NewPendingNodeSwitch(p)
	} else {
		h.sw.SetPending(p)
	}
	h.ph.Unlock()
	l.log.Info("fabricserver.node.pending", slog.String("node", h.spec.Key), slog.Int("fabrics", fabrics), slog.Duration("bound", bound))
	go l.awaitPrime(wait, h, run, bound)
}

// show points the pages' switch at n; h.ph is held.
func (h *bridgeHalf) show(n *node.Node) {
	if h.sw == nil {
		h.sw = fabricui.NewNodeSwitch(n)
		return
	}
	h.sw.Set(n)
}

// ready logs a started node. The pairing codes carry the passcode: never
// in the log. A client reads them with
// pairing_codes on /bridge, an admin on the node pages. incomplete is the
// node.ErrStartIncomplete of its start, if any: the node runs and is its
// warning.
func (l *nodeLifecycle) ready(h *bridgeHalf, incomplete error) {
	log := l.log
	if h.spec.Key != fabricui.DefaultNodeKey {
		log = log.With(slog.String("node", h.spec.Key))
	}
	if incomplete != nil {
		h.fail(startIncompleteCode, incomplete, time.Now())
		log.Error("fabricserver.node.start_incomplete", slog.Any("error", incomplete),
			slog.String("hint", "the node runs without what failed; a restart of the daemon tries it again"))
	}
	l.starts.settle(nodePart(h.spec.Key), nil, nil)
	log.Info("fabricserver.bridge.ready")
}

// awaitPrime starts a pending run's node without its first declaration
// once bound (primeBound when it was armed) ran out: through the half's Prime, so the start runs
// under its declaration lock, as a declaration's does (primed). It ends
// with wait: the run left pending, the half stopped, or the daemon's
// stop began.
func (l *nodeLifecycle) awaitPrime(wait context.Context, h *bridgeHalf, run *liveNode, bound time.Duration) {
	t := time.NewTimer(bound)
	defer t.Stop()
	select {
	case <-wait.Done():
		return
	case <-t.C:
	}
	h.ph.Lock()
	pending := h.cur.Load() == run && h.phase == phasePending
	h.ph.Unlock()
	if !pending {
		return
	}
	l.log.Warn("fabricserver.node.start_undeclared", slog.String("node", h.spec.Key), slog.Duration("waited", bound),
		slog.String("hint", "no bridge client declared a device the node can serve in time (fabricserver.bridge.device_refused names one it cannot), so the node starts without them: each controller's re-established subscription is primed with an Aggregator PartsList without the bridged devices, which reach it as a PartsList change once the client declares them, and a controller such as Apple Home may take that as the devices removed and added again"))
	run.srv.Prime()
}

// primed is the half's Options.Primed: the client's first declaration is
// applied, or awaitPrime's bound ran out. It runs under the half's
// declaration lock, so no batch runs beside the start. It starts the
// current run's node while that run is pending; a run the half's stop,
// end or erase ended meanwhile is left to them, which stop its node. ctx
// is the node's lifetime, the daemon's.
func (l *nodeLifecycle) primed(ctx context.Context, h *bridgeHalf) {
	h.ph.Lock()
	run := h.cur.Load()
	pending := run != nil && h.phase == phasePending
	h.ph.Unlock()
	if !pending {
		return
	}
	err := startNode(run.node, ctx)
	if err != nil && (ctx.Err() != nil || errors.Is(err, node.ErrStopped)) {
		// The daemon's stop, or a stop of the half, overtook the start:
		// the stopper stops the node.
		return
	}
	h.ph.Lock()
	if h.cur.Load() != run || h.phase != phasePending {
		h.ph.Unlock()
		return
	}
	if err == nil || errors.Is(err, node.ErrStartIncomplete) {
		h.enter(phaseRunning)
		h.show(run.node)
		h.ph.Unlock()
		l.ready(h, err)
		return
	}
	// The pages read what the stopped node answers, beside the warning;
	// the half keeps its client, whose calls the stopped node refuses, until
	// the next attempt (attempt) gives the half a run again.
	h.enter(phaseFailed)
	h.fail(startFailedCode, err, time.Now())
	h.show(run.node)
	h.ph.Unlock()
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), halfShutdownBudget)
	serr := stopNode(run.node, sctx)
	cancel()
	if serr != nil {
		l.log.Warn("fabricserver.node.stop_failed", slog.String("node", h.spec.Key), slog.Any("error", serr))
	}
	hint := wayOut(err)
	if l.starts.settle(nodePart(h.spec.Key), err, l.trying(h, nil)) {
		hint = retryHint
	}
	l.log.Error("fabricserver.node.start_failed", slog.String("node", h.spec.Key), slog.Any("error", err), slog.String("hint", hint))
}

// resetNodeFor is the factory reset of h's current node. owed is what a
// completed reset left undone (resetOwed): the fabrics and the store are gone,
// and nothing is to be retried for them.
func resetNodeFor(ctx context.Context, h *bridgeHalf) (owed, err error) {
	if err = resetNode(h.live().node, ctx); err != nil && resetOwed(err) {
		return err, nil
	}
	return nil, err
}

// resetOwed reports whether every error a FactoryReset joined is one that
// undoes nothing: the Wi-Fi driver did not leave its network, or the erased
// bytes may remain in the file (node.ErrWiFiNotLeft, node.ErrScrubIncomplete;
// go-fabric node/factory_reset.go:32-44 at v0.52.0).
func resetOwed(err error) bool {
	sentinel := func(err error) bool { return err == node.ErrWiFiNotLeft || err == node.ErrScrubIncomplete } //nolint:errorlint // the error itself, not one that wraps it beside others
	if sentinel(err) {
		return true
	}
	switch e := err.(type) { //nolint:errorlint // the walk looks at each level
	case interface{ Unwrap() error }:
		return e.Unwrap() != nil && resetOwed(e.Unwrap())
	case interface{ Unwrap() []error }:
		errs := e.Unwrap()
		// A sentinel wrapped beside its cause says what the cause did.
		return slices.ContainsFunc(errs, sentinel) || !slices.ContainsFunc(errs, func(err error) bool { return !resetOwed(err) })
	}
	return false
}

// shutdownHalf ends a node's bridge half within halfShutdownBudget of ctx: a
// client that reads nothing holds it that long, and what follows, the reset's
// Leave events to the controllers, keeps the rest of ctx.
func shutdownHalf(ctx context.Context, srv *bridgeapi.Server) {
	ctx, cancel := context.WithTimeout(ctx, halfShutdownBudget)
	defer cancel()
	srv.Shutdown(ctx)
}

// end ends h for good: its route is gone, its client receives
// server_shutdown, and its node stops — with reset, after removing every
// fabric (node.FactoryReset: each controller's Leave event) and erasing
// its store. A half no start brought a run up for holds nothing to end. The
// error is the reset's joined with the stop's: a node whose
// reset failed may still be on a controller's fabric, and a node whose
// stop failed keeps its store (go-fabric node.Stop), so neither is the
// caller's to delete.
func (l *nodeLifecycle) end(ctx context.Context, h *bridgeHalf, reset bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ended = true
	h.leave()
	l.forget(h)
	run := h.live()
	if run == nil {
		return nil
	}
	shutdownHalf(ctx, run.srv)
	var resetErr error
	if reset {
		var owed error
		if owed, resetErr = resetNodeFor(ctx, h); resetErr == nil {
			if owed != nil {
				l.log.Warn("fabricserver.registry.reset_incomplete", slog.String("node", h.spec.Key), slog.Any("error", owed))
			}
			return nil
		}
		l.log.Warn("fabricserver.registry.reset_failed", slog.String("node", h.spec.Key), slog.Any("error", resetErr))
	}
	return errors.Join(resetErr, stopNode(run.node, ctx))
}

// eraser is the pages' Erase of h (fabricui.Options.Erase,
// NodeEntry.Erase).
func (l *nodeLifecycle) eraser(h *bridgeHalf) func(context.Context) error {
	return func(ctx context.Context) error { return l.erase(ctx, h) }
}

// erase is node.FactoryReset of h's node, then a new node on the erased
// store, served again (go-fabric node/factory_reset.go:30-33 at v0.18.0:
// the host builds a new node on the same store, as after a restart;
// fabrictest/device.go:396-416 the pattern): the bridge client receives
// server_shutdown and dials the same route back, the pages follow the
// switch. Either failure keeps the daemon up and is h's warning on every
// status page: a failed erase restarts nothing (node_erase_failed); a new
// node that does not start leaves the switch on the stopped node
// (node_restart_failed) and is tried again while the reason can pass. An erase again — FactoryReset of a stopped node
// erases its store again — retries both.
func (l *nodeLifecycle) erase(ctx context.Context, h *bridgeHalf) error {
	ctx, cancel := l.bounded(ctx, eraseTimeout)
	defer cancel()
	h.mu.Lock()
	defer h.mu.Unlock()
	key := h.spec.Key
	if h.ended {
		return fmt.Errorf("%s is ended", nodeName(key))
	}
	if l.stopped() {
		return fmt.Errorf("%s: the daemon is stopping", nodeName(key))
	}
	if h.pending() {
		return fmt.Errorf("%s: %w", nodeName(key), errNodePending)
	}
	if h.live() == nil {
		return fmt.Errorf("%s: %w", nodeName(key), errNodeDown)
	}
	log := l.log.With(slog.String("node", key))
	old := h.live()
	shutdownHalf(ctx, old.srv)
	owed, err := resetNodeFor(ctx, h)
	if err == nil {
		// The store's snapshot, if a backup left one, goes with the
		// erase: its fabrics and keys would survive it.
		err = removeSnapshot(l.dir, h.spec.Store)
	}
	if err == nil {
		// A stop that outlived the erase's budget may still hold the
		// node's host ports: go-fabric's StopBLE waits only until ctx ends
		// and Stop then returns nil (bridge/ble.go stopBLEForShutdown), so
		// a replacement built now could meet the old Serve on the same
		// peripheral and stay off the radio. The budget's end is the
		// erase's failure, as a FactoryReset that returns it; an erase
		// again retries both.
		err = ctx.Err()
	}
	if err != nil {
		h.fail(eraseFailedCode, err, time.Now())
		log.Error("fabricserver.node.erase_failed", slog.Any("error", err))
		return fmt.Errorf("%s: erase: %w", nodeName(key), err)
	}
	h.leave()
	// On the erased store the new node holds no fabric, so it starts at once
	// (launch).
	if err := l.run(h); err != nil { //nolint:contextcheck // the node lives as long as the daemon
		h.fail(restartFailedCode, err, time.Now())
		log.Error("fabricserver.node.restart_failed", slog.Any("error", err))
		l.starts.settle(nodePart(key), err, l.trying(h, nil))
		return fmt.Errorf("%s: erased, not restarted: %w", nodeName(key), err)
	}
	l.starts.settle(nodePart(key), nil, nil)
	if owed != nil {
		h.fail(eraseIncompleteCode, owed, time.Now())
		log.Warn("fabricserver.node.erase_incomplete", slog.Any("error", owed))
	}
	log.Info("fabricserver.node.erased")
	return nil
}

// has reports whether id is the part of one of the lifecycle's nodes.
func (l *nodeLifecycle) has(id string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.halves, func(h *bridgeHalf) bool { return nodePart(h.spec.Key) == id })
}

// warnings are the nodes' part of the pages' Options.Warnings: one per node
// with a failure (bridgeHalf.failed), naming its key (the sibling handlers
// answer the host's one hook, so the message names the node).
func (l *nodeLifecycle) warnings(context.Context) []fabricui.Warning {
	l.mu.Lock()
	hs := slices.Clone(l.halves)
	l.mu.Unlock()
	var out []fabricui.Warning
	for _, h := range hs {
		if f := h.failed.Load(); f != nil {
			out = append(out, fabricui.Warning{Code: f.code, Message: h.spec.Key + ": " + f.err.Error(), Since: f.since})
		}
	}
	return out
}

// routeHalf is one bridge half under its node's key, as bridgeRoutes
// serve it; its Server is nil while no start brought the node up.
type routeHalf struct {
	Key    string
	Server *bridgeapi.Server
}

// bridgeRoutes are the bridge halves /bridge and /bridge/<key> serve, the
// default node's first: a registry node's half is added when the node is
// created and removed when it is deleted, while the daemon runs.
type bridgeRoutes struct {
	mu     sync.RWMutex
	halves []routeHalf
}

func newBridgeRoutes(halves ...routeHalf) *bridgeRoutes {
	return &bridgeRoutes{halves: append([]routeHalf(nil), halves...)}
}

// all is a copy of the halves, the default first.
func (b *bridgeRoutes) all() []routeHalf {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return append([]routeHalf(nil), b.halves...)
}

// servers are the halves' servers that stand.
func (b *bridgeRoutes) servers() []*bridgeapi.Server {
	var out []*bridgeapi.Server
	for _, h := range b.all() {
		if h.Server != nil {
			out = append(out, h.Server)
		}
	}
	return out
}

// get is the half's server of key, or the default node's for "" (/bridge).
func (b *bridgeRoutes) get(key string) *bridgeapi.Server {
	srv, _ := b.find(key)
	return srv
}

// find is get, and whether there is such a half: one may stand without a
// server.
func (b *bridgeRoutes) find(key string) (srv *bridgeapi.Server, known bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for i, h := range b.halves {
		if h.Key == key || (key == "" && i == 0) {
			return h.Server, true
		}
	}
	return nil, false
}

func (b *bridgeRoutes) add(h routeHalf) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.halves = append(b.halves, h)
}

// replace serves srv as key's half in its place: the default stays first.
func (b *bridgeRoutes) replace(key string, srv *bridgeapi.Server) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.halves {
		if b.halves[i].Key == key {
			b.halves[i].Server = srv
			return
		}
	}
}

func (b *bridgeRoutes) remove(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, h := range b.halves {
		if h.Key == key {
			b.halves = append(b.halves[:i:i], b.halves[i+1:]...)
			return
		}
	}
}
