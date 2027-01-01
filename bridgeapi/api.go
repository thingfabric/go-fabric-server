// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric/node"
	model "thingfabric.dev/go-fabric/schema"
	"thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-fabric-server/protocol"
)

// BridgeSchemaVersion is the schema number of the bridge half, apart from
// the controller half's. It moves on a change a client must follow: 2 since
// 0.14.0, whose declaration takes device_key in place of device_address and
// channel_address (go-fabric v0.37.0); 3 since 0.25.0, whose node opens its
// window on request and whose pairing_codes are null while none is open; 4
// since a result without ok, error or response is refused and the server checks
// a lock's PIN codes itself (hostLock); 5 since a declaration keeps what the
// node stores of the keys it leaves out and refuses a device it cannot build
// alone, and the values of one equal to the last apply.
const BridgeSchemaVersion = 5

// StatusBusy is the WebSocket close status of a second bridge client: the
// daemon's node has one author.
const StatusBusy websocket.StatusCode = 4409

// Options configures a [Server].
type Options struct {
	// Version is go-fabric-server's version, GoFabricVersion go-fabric's,
	// for server_info's sdk_version.
	Version, GoFabricVersion string
	// ResultTimeout is how long a write or command event waits for its
	// result; 0 is 5 seconds.
	ResultTimeout time.Duration
	// SubscriptionPoll is how often the node's subscription count is
	// read for the subscriptions event; 0 is 5 seconds.
	SubscriptionPoll time.Duration
	// Clock times what the server does on its own: the retention of keys
	// no longer declared, and how long the devices stay without a client. Nil is the system's clock.
	Clock node.Clock
	// Logger receives the server's logs; nil discards them.
	Logger *slog.Logger
	// Metrics receives the send path's metrics.
	Metrics protocol.Metrics
	// Conn overrides the backpressure defaults and the request budget of the
	// connection (tests).
	Conn protocol.ConnOptions
	// MaxInFlight bounds the requests the client runs at once; 0 is 64.
	MaxInFlight int
	// Surface are the surface policies of the node the server binds to:
	// the node's node.Config.Surface, the same value. Every declared
	// device is built under them (device.Options.Surface), since the
	// node's Aggregator refuses a device composed under other policies
	// (go-fabric node.ErrPolicyMismatch). Its Version, the node's Matter
	// version, is required: Start refuses a server without one, and the
	// declarations, patches and states go by that version's definitions.
	Surface surface.Policies
	// Node is the key of the device node the server binds to, as the
	// daemon names it (its registry key, "default" for the --bridge-*
	// node); server_info reports it as node, so a client sees
	// which node it feeds. Empty reports "default".
	Node string
	// Primed, when set, is called once per server: after the first
	// declare's batch was applied to the node and before that declare's
	// answer is built, or by [Server.Prime], whichever comes first. It
	// runs under the declaration lock, so no declare, remove, forget, set
	// or host runs beside it. The daemon starts a node bound before its
	// start in it: Start re-establishes the controllers' former
	// subscriptions, whose priming reports read the tree present at that
	// moment, so a host with an asynchronous device source applies its
	// first batch before node.Start (go-fabric
	// docs/guides/embed-in-a-daemon.md:170-180 at v0.38.2), and the
	// answer carries the endpoint numbers the start assigns (an endpoint
	// has none before, go-fabric device/lifecycle.go:210-214 at v0.38.2).
	Primed func()
	// Reports, when set, is the diagnostic report source of the node the
	// server binds to, built by Start from the node: get_diagnostic_reports,
	// get_diagnostic_report and diagnose answer from it, and
	// diagnostic_report follows it. Nil answers the three commands
	// InvalidCommand.
	Reports func(*node.Node) protocol.ReportSource
	// Connections hears every client connection open and end, for the
	// server's own diagnostic report (kind server); nil hears none.
	Connections protocol.ConnObserver
}

// Server is the bridge half. Its methods are safe for concurrent use.
type Server struct {
	opts  Options
	log   *slog.Logger
	meter *protocol.Meter
	// matter is the profile of Options.Surface.Version and kits its clusters;
	// noVersion is why there are none, and what Start answers then.
	matter    *model.VersionProfile
	kits      kitSet
	noVersion error

	node atomic.Pointer[node.Node]

	// declMu serialises declare, remove and forget (write-locked): the
	// topology has one author, and a batch reassembles while it holds the
	// lock. set and host read-lock it, so they act on the device a
	// replacing declare leaves served, never on the outgoing one, and run
	// beside each other.
	declMu sync.RWMutex

	// mu guards the devices, the connection and its listening flag and
	// the pending results; every event is emitted under it.
	mu      sync.Mutex
	devices map[string]*bridged
	order   []string // the device keys in declaration order
	conn    *bconn
	pending map[uint64]*pending
	// count is len(devices), kept by recountLocked: the connection's cap
	// reads it under its own lock, which a sender takes while it holds mu
	// (protocol.ConnOptions.Nodes).
	count atomic.Int64
	// stateBytes is the counted size of the devices' state
	// (MaxNodeStateBytes).
	stateBytes int
	closing    bool
	subs       int

	seq     atomic.Uint64
	connSeq atomic.Uint64
	// refusing counts the second clients being refused (refuse); one
	// beyond MaxRefusing is answered 503 before the upgrade.
	refusing atomic.Int64
	// refusedLogged is when the last 503 refusal was logged (Unix
	// nanoseconds), refusedQuiet the ones not logged since.
	refusedLogged atomic.Int64
	refusedQuiet  atomic.Int64
	started       atomic.Bool
	// primed is set once Options.Primed ran or was due; declMu
	// (write-locked) guards it.
	primed bool
	// retention is what the node keeps of the keys no longer declared.
	retention retention
	stop      chan struct{}
	done      chan struct{}
	// away is set while no client speaks for the devices (leave); leaving is
	// the run that will set it. mu guards both.
	away    bool
	leaving *timer
	// timers are the pending runs of afterLocked, guarded by mu; timed counts the
	// ones in progress.
	timers map[*timer]struct{}
	timed  sync.WaitGroup

	// reports is Options.Reports of the bound node, set by Start before
	// started; unreport ends its subscription at Shutdown.
	reports  protocol.ReportSource
	unreport func()
}

// New returns a server.
func New(opts Options) *Server {
	if opts.ResultTimeout <= 0 {
		opts.ResultTimeout = 5 * time.Second
	}
	if opts.SubscriptionPoll <= 0 {
		opts.SubscriptionPoll = 5 * time.Second
	}
	if opts.MaxInFlight <= 0 {
		opts.MaxInFlight = 64
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &Server{
		opts: opts, log: log, meter: protocol.NewMeter(opts.Metrics),
		devices: map[string]*bridged{}, pending: map[uint64]*pending{}, timers: map[*timer]struct{}{},
		stop: make(chan struct{}), done: make(chan struct{}),
	}
	if s.matter, s.noVersion = opts.Surface.Version.Profile(); s.noVersion == nil {
		s.kits = kitsAt(opts.Surface.Version, s.matter)
	}
	return s
}

// Observers are the node observers the server needs for its
// fabric_added, fabric_removed and commissioning_window events: wire
// them as node.Config.Observers before node.New.
func (s *Server) Observers() node.Observers {
	return node.Observers{
		OnFabricAdded:      func(_ context.Context, f node.FabricInfo) { s.emit("fabric_added", fabricData(f)) },
		OnFabricRemoved:    func(_ context.Context, f node.FabricInfo) { s.emit("fabric_removed", fabricData(f)) },
		OnWindowTransition: func(_ context.Context, w node.WindowSnapshot) { s.emit("commissioning_window", s.windowData(w)) },
	}
}

// Start binds the server to its node, which must have an Aggregator (no
// node.Config.Topology of the host's own); the node may be started before
// or after.
func (s *Server) Start(ctx context.Context, n *node.Node) error {
	if n == nil || n.Aggregator() == nil {
		return errors.New("bridgeapi: Start needs a node with an Aggregator")
	}
	if s.noVersion != nil {
		return fmt.Errorf("bridgeapi: Options.Surface: %w", s.noVersion)
	}
	// The node before the flag: ServeHTTP admits a client on started,
	// and its commands use the node.
	if !s.node.CompareAndSwap(nil, n) {
		return errors.New("bridgeapi: already started")
	}
	if s.opts.Reports != nil {
		if src := s.opts.Reports(n); src != nil {
			s.mu.Lock()
			s.reports = src
			s.unreport = src.OnReport(s.reportKept)
			s.mu.Unlock()
		}
	}
	s.started.Store(true)
	go s.poll()
	s.every(ctx, retainStep, s.age)
	s.mu.Lock()
	s.expectLocked(ctx)
	s.mu.Unlock()
	return nil
}

// every runs f each d until Shutdown, which waits for a run in progress.
func (s *Server) every(ctx context.Context, d time.Duration, f func(context.Context)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.afterLocked(ctx, d, func(ctx context.Context) {
		f(ctx)
		s.every(ctx, d, f)
	})
}

// timer is one pending run of afterLocked.
type timer struct{ stop func() bool }

// afterLocked runs f once d has passed, unless Shutdown begins before, which waits
// for a run in progress. d is time that passed, not a date: a clock that is set
// does not move it. f gets ctx without its end.
// s.mu is held.
func (s *Server) afterLocked(ctx context.Context, d time.Duration, f func(context.Context)) *timer {
	t := &timer{stop: func() bool { return false }}
	if s.closing {
		return t
	}
	run := func() {
		s.mu.Lock()
		_, due := s.timers[t]
		delete(s.timers, t)
		if due {
			s.timed.Add(1)
		}
		s.mu.Unlock()
		if !due {
			return
		}
		defer s.timed.Done()
		f(context.WithoutCancel(ctx))
	}
	if c := s.opts.Clock; c != nil {
		t.stop = c.AfterFunc(d, run).Stop
	} else {
		t.stop = time.AfterFunc(d, run).Stop
	}
	s.timers[t] = struct{}{}
	return t
}

// cancelLocked ends t before its run; s.mu is held.
func (s *Server) cancelLocked(t *timer) {
	if t == nil {
		return
	}
	t.stop()
	delete(s.timers, t)
}

// Prime calls Options.Primed now unless it ran: the node starts without
// the client's first declaration. It waits for a declaration in flight,
// which primes the node itself; a later declare no longer calls Primed.
func (s *Server) Prime() {
	s.declMu.Lock()
	defer s.declMu.Unlock()
	s.primeLocked()
}

// primeLocked calls Options.Primed once; declMu is write-locked.
func (s *Server) primeLocked() {
	if s.primed {
		return
	}
	s.primed = true
	if s.opts.Primed != nil {
		s.opts.Primed()
	}
}

// poll reads the node's subscription count and sends the subscriptions
// event when it moved: the node has no hook for a subscription's start or
// end the host may take.
func (s *Server) poll() {
	defer close(s.done)
	t := time.NewTicker(s.opts.SubscriptionPoll)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
		}
		n := s.node.Load()
		if n == nil || n.Subscriptions() == nil {
			continue
		}
		count := n.Subscriptions().Active()
		s.mu.Lock()
		if count != s.subs {
			s.subs = count
			s.emitLocked("subscriptions", map[string]any{"count": count})
		}
		s.mu.Unlock()
	}
}

// recountLocked updates count after devices changed; the caller holds
// s.mu.
func (s *Server) recountLocked() { s.count.Store(int64(len(s.devices))) }

// Health is the bridge half's state for GET /health: healthy once
// started and until shut down; devices is the declared device count.
func (s *Server) Health() (healthy bool, devices int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started.Load() && !s.closing, len(s.devices)
}

// shutdownFlush is how long Shutdown waits for a client to take what was sent
// to it, this module's judgement: one that reads takes server_shutdown at once,
// and one that does not must leave the caller's time to the node's own stop. A
// variable so a test can shorten it.
var shutdownFlush = 2 * time.Second

// Shutdown sends server_shutdown to the client, waits until it is written (at
// most shutdownFlush, or until ctx ends) and closes it; pending results are
// answered. The node is the caller's to stop. It is a barrier: no client is
// admitted after it began, and the client's calls in flight have ended when it
// returns (within ctx).
func (s *Server) Shutdown(ctx context.Context) {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	s.closing = true
	for t := range s.timers {
		s.cancelLocked(t)
	}
	c := s.conn
	if c != nil {
		c.send.SendReliable(protocol.MustEncode(protocol.Event{Event: "server_shutdown", Data: struct{}{}}))
	}
	s.failPendingLocked()
	unreport := s.unreport
	s.unreport = nil
	s.mu.Unlock()
	if unreport != nil {
		unreport()
	}
	if c != nil {
		flush, cancel := context.WithTimeout(ctx, shutdownFlush)
		_ = c.send.Flush(flush)
		cancel()
		c.close(ctx, websocket.StatusGoingAway, "server shutting down")
		select {
		case <-c.done:
		case <-ctx.Done():
		}
	}
	timed := make(chan struct{})
	go func() { s.timed.Wait(); close(timed) }()
	select {
	case <-timed:
	case <-ctx.Done():
	}
	if s.started.Load() {
		close(s.stop)
		<-s.done
	}
}

// MaxRefusing bounds the second clients being refused at once: each
// costs a WebSocket, an error frame and a closing handshake of up to
// about 10 s. Beyond it a second client is answered 503 before the
// upgrade, as /ws answers one beyond its connection cap.
const MaxRefusing = 4

// beforeAdmit runs between the upgrade and admit; a variable so a test
// can free the half in that window.
var beforeAdmit = func() {}

// refusedLogEvery is how often a 503 refusal of a second client is
// logged at most; the ones in between are counted into the next line.
const refusedLogEvery = 10 * time.Second

// ServeHTTP serves the bridge client's WebSocket. A second client while
// one is connected receives an error frame stating that the half has a
// client (the holder goes to the log only) and the close status [StatusBusy];
// beyond MaxRefusing such refusals in progress, a 503 before the upgrade.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	closing, held := s.closing, s.conn != nil
	s.mu.Unlock()
	if closing || !s.started.Load() {
		http.Error(w, "the bridge half is not running", http.StatusServiceUnavailable)
		return
	}
	// A refusal slot is taken before the upgrade while a client holds the
	// half; a client that takes the half between this check and admit is
	// refused without one. The slot is held until the refusal ends, or
	// given back at once when the holder left before admit and this
	// client is admitted.
	slot := false
	if held {
		if s.refusing.Add(1) > MaxRefusing {
			s.refusing.Add(-1)
			s.logRefusedBusy(r.RemoteAddr)
			http.Error(w, "the bridge half has a client; one bridge client at a time", http.StatusServiceUnavailable)
			return
		}
		slot = true
	}
	release := func() {
		if slot {
			slot = false
			s.refusing.Add(-1)
		}
	}
	defer release()
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(16 << 20)
	id := "bridge" + strconv.FormatUint(s.connSeq.Add(1), 10)
	opts := s.opts.Conn
	opts.ID, opts.Meter, opts.Logger = id, s.meter, s.log
	opts.Nodes = &s.count
	c := &bconn{s: s, id: id, remote: r.RemoteAddr, since: time.Now(), ws: ws, done: make(chan struct{})}
	beforeAdmit()
	holder, ok := s.admit(r.Context(), c, opts)
	if !ok {
		// Shutdown began after the check above: no client is admitted
		// after it.
		_ = ws.Close(websocket.StatusGoingAway, "server shutting down")
		return
	}
	if holder != nil {
		s.refuse(r.Context(), c, holder)
		return
	}
	release()
	s.log.Info("fabricserver.bridge.connected", slog.String("conn", id), slog.String("remote", r.RemoteAddr))
	defer c.close(r.Context(), websocket.StatusNormalClosure, "")
	rec := protocol.ConnRecord{Half: "/bridge/" + s.nodeKey(), ID: id, Remote: r.RemoteAddr, UserAgent: protocol.UserAgentOf(r.Header.Get("User-Agent")), Opened: c.since}
	if obs := s.opts.Connections; obs != nil {
		obs.ConnOpened(r.Context(), rec)
		defer func(ctx context.Context) {
			s.mu.Lock()
			closing := s.closing
			s.mu.Unlock()
			obs.ConnClosed(ctx, rec, protocol.EndOf(time.Now(), c.readErr(), c.send.Terminated(), closing || c.closed.Load()))
		}(context.WithoutCancel(r.Context()))
	}
	c.run(r.Context())
}

// admit starts c's send path and makes c the client unless one holds
// the half (holder, which c is refused for); false once Shutdown began,
// which closes only the client admitted before it.
func (s *Server) admit(ctx context.Context, c *bconn, opts protocol.ConnOptions) (holder *bconn, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil, false
	}
	c.send = protocol.NewConn(ctx, protocol.WebSocket(c.ws), opts)
	if s.conn == nil {
		s.conn = c
	}
	if s.conn != c {
		return s.conn, true
	}
	return nil, true
}

// logRefusedBusy logs a 503 refusal of a second client at most once per
// refusedLogEvery, with the count of those not logged since.
func (s *Server) logRefusedBusy(remote string) {
	now := time.Now().UnixNano()
	last := s.refusedLogged.Load()
	if now-last < int64(refusedLogEvery) || !s.refusedLogged.CompareAndSwap(last, now) {
		s.refusedQuiet.Add(1)
		return
	}
	s.log.Warn("fabricserver.bridge.refused", slog.String("remote", remote), slog.Int("max_refusing", MaxRefusing),
		slog.Int64("not_logged", s.refusedQuiet.Swap(0)))
}

// refuse answers a second client: one error frame stating the fact, then
// the close. The holder's connection id, address and connect time go to
// the log only: the refused peer may be unauthenticated.
func (s *Server) refuse(ctx context.Context, c, holder *bconn) {
	s.log.Info("fabricserver.bridge.refused", slog.String("conn", c.id), slog.String("remote", c.remote),
		slog.String("holder", holder.id), slog.String("holder_remote", holder.remote), slog.Time("holder_since", holder.since))
	c.send.SendReliable(protocol.MustEncode(&protocol.Error{ErrorCode: protocol.BridgeClientConnected, Details: "the bridge half has a client; one bridge client at a time"}))
	flush, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = c.send.Flush(flush)
	c.send.Close()
	_ = c.ws.Close(StatusBusy, "bridge client connected")
}
