// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/server/WebSocketConnection.ts (matterjs-server) — the order of its steps is the behaviour, held by TestConnCoalescesAndDrops, TestConnWatchdog and TestConnKeepaliveQueuedModeResets.

package protocol

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Backpressure and keepalive defaults — matterjs-server's
// WebSocketConnection (packages/ws-controller/src/server/WebSocketConnection.ts:64-71
// at 8e5c5ea4): DEFAULT_HIGH_WATER 1 MiB, DEFAULT_HIGH_WATER_CEILING 50 MiB,
// DEFAULT_CAP_BASE 1000, DEFAULT_CAP_PER_NODE 20, DEFAULT_WATCHDOG 5 min,
// DEFAULT_KEEPALIVE 30 s, MAX_UNANSWERED_PINGS 3.
const (
	DefaultHighWater        = 1 << 20
	DefaultHighWaterCeiling = 50 << 20
	DefaultCapBase          = 1000
	DefaultCapPerNode       = 20
	DefaultWatchdog         = 5 * time.Minute
	DefaultKeepalive        = 30 * time.Second
	// MaxUnansweredPings is the number of keepalive pings in a row a peer
	// may leave without a pong or a message before it is terminated.
	MaxUnansweredPings = 3
	// DefaultReplyCeiling bounds the replies in flight (SendReliable), this
	// server's own: matterjs-server sends them without a bound
	// (WebSocketConnection.ts:155-158 sendReliable → #directSend), so a
	// peer that sends requests and reads no answer grows them until the
	// watchdog. A client that reads its answers holds about one in flight;
	// the bound ratchets up to twice the largest reply sent, so a large
	// start_listening dump and the answers behind it always fit.
	DefaultReplyCeiling = 16 << 20
	// SignalCeiling bounds the camera signals in flight (SendSignal,
	// TrySendSignal), apart from the replies: a camera sends them when it
	// likes, so they are no sign of a client that asks and does not read. The
	// number is this server's judgement: what go-fabric keeps of one
	// session's unread signals (controller/camera/session.go:263 at
	// v0.51.0).
	SignalCeiling = 1 << 20
)

// Socket is the outgoing half of one WebSocket. Write blocks until the
// frame is written or ctx ends; Ping sends a ping and blocks until the pong
// arrived or ctx ends; Abort tears the connection down without a closing
// handshake (a half-open peer may never complete one).
type Socket interface {
	Write(ctx context.Context, frame []byte) error
	Ping(ctx context.Context) error
	Abort(reason string)
}

// Metrics is the counter/gauge sink of the send path; go-fabric's
// contract.Metrics satisfies it. The names are the Metric* constants; the
// send path's names carry no attributes (go-fabric v0.45.0 added attrs to
// the port's shape). ctx is the connection's lifetime context, without
// its cancellation.
type Metrics interface {
	Counter(ctx context.Context, name string, delta int64, attrs ...slog.Attr)
	Gauge(ctx context.Context, name string, value int64, attrs ...slog.Attr)
}

// The metric names of the send path.
const (
	// MetricConnections is the gauge of open connections.
	MetricConnections = "ws.connections"
	// MetricQueuedBytes is the gauge of bytes handed to the sockets and not
	// yet written, over every connection.
	MetricQueuedBytes = "ws.queued_bytes"
	// MetricDropped counts frames dropped under backpressure: droppable
	// events above the cap, signals above SignalCeiling (TrySendSignal).
	MetricDropped = "ws.dropped"
	// MetricClosedOverflow counts connections closed by the send path:
	// pinned frames above the cap, reply bytes in flight above the reply
	// ceiling, a stalled send, or MaxUnansweredPings keepalive pings
	// without a pong or a message.
	MetricClosedOverflow = "ws.closed_overflow"
)

// Meter aggregates the gauges of every [Conn] of a server; nil Metrics
// discards.
type Meter struct {
	metrics Metrics
	mu      sync.Mutex
	conns   int64
	queued  int64
}

// NewMeter returns a meter reporting to m (nil discards).
func NewMeter(m Metrics) *Meter { return &Meter{metrics: m} }

func (m *Meter) add(ctx context.Context, conns, queued int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.conns += conns
	m.queued += queued
	c, q := m.conns, m.queued
	m.mu.Unlock()
	if m.metrics != nil {
		ctx = context.WithoutCancel(ctx)
		if conns != 0 {
			m.metrics.Gauge(ctx, MetricConnections, c)
		}
		if queued != 0 {
			m.metrics.Gauge(ctx, MetricQueuedBytes, q)
		}
	}
}

func (m *Meter) count(ctx context.Context, name string, delta int64) {
	if m != nil && m.metrics != nil {
		m.metrics.Counter(context.WithoutCancel(ctx), name, delta)
	}
}

// ConnOptions configures a [Conn]; zero values are the defaults.
type ConnOptions struct {
	// ID tags the connection's log lines.
	ID string
	// HighWater is the in-flight byte count above which the connection
	// queues; it ratchets up to twice the largest frame sent, at most
	// HighWaterCeiling.
	HighWater, HighWaterCeiling int
	// CapBase and CapPerNode bound the outbox: max(CapBase, nodes ×
	// CapPerNode) entries.
	CapBase, CapPerNode int
	// ReplyCeiling bounds the bytes of replies (SendReliable) handed to the
	// socket and not yet written: one more past max(ReplyCeiling, twice
	// the largest reply sent) closes the connection. A single reply always
	// goes.
	ReplyCeiling int
	// RequestBudget bounds the bytes the calls of the connection hold at
	// once, their frames counted decoded ([Conn.Serve]); 0 is DefaultRequestBudget.
	RequestBudget int
	// Nodes is the node count the cap scales with, a counter the half
	// keeps current; nil counts none. It is a counter, not a callback: the
	// cap reads it under the connection's lock while the sender may hold
	// its own locks around the send, and a callback that took one of them
	// (both halves' did, their server lock) deadlocked the half on the
	// first queued send.
	Nodes *atomic.Int64
	// Watchdog closes the connection when an in-flight write makes no
	// progress for this long.
	Watchdog time.Duration
	// Keepalive is the interval between pings, which hold an idle connection
	// open through an ingress or a relay that drops silent ones; a browser
	// client sends none itself. A pong or a message ([Conn.Received]) is a
	// sign of life: after MaxUnansweredPings pings without one the peer is
	// given up. The count starts anew with each ping of a connection that
	// queues, whose pongs arrive behind the queue
	// (WebSocketConnection.ts:44-50), and with each ping sent while
	// [Conn.Serve]'s reader is parked, since only that reader sees pongs.
	Keepalive time.Duration
	// Meter receives the gauges and counters.
	Meter *Meter
	// Logger receives the mode changes; nil discards.
	Logger *slog.Logger
}

type policy uint8

const (
	droppable policy = iota
	pinned
	coalescable
)

// share is which ceiling the bytes of a frame in flight count to.
type share uint8

const (
	eventShare share = iota
	replyShare
	signalShare
)

type inflightFrame struct {
	frame []byte
	share share
}

type outEntry struct {
	key    string
	build  func() []byte
	policy policy
	// dropped hears that a droppable entry was given up; nil for nobody.
	dropped func()
	// part is the key of the whole a coalescable entry is a part of
	// (SendPart), "" for none; stamp orders the values of keyed entries.
	part  string
	stamp uint64
}

// partGroup is the parts of one whole that wait, and the whole as the newest
// of them knows it.
type partGroup struct {
	n     int
	whole func() []byte
	stamp uint64
}

// Conn is the send path of one connection, a port of matterjs-server's
// WebSocketConnection (WebSocketConnection.ts:88-349). It has two modes.
// Direct: each frame is handed to the socket when it is sent. Queued, from the
// moment the bytes in flight (handed over and not yet written, what
// ws.bufferedAmount counts there) exceed the high-water mark: events wait in
// the outbox, which refills the socket up to the mark, and the connection is
// direct again once both are empty.
//
// What waits is of one of three kinds. A droppable frame may be given up, the
// oldest first, when the outbox is above its cap. A pinned one never is; if
// they alone exceed the cap, the connection ends. Of a coalescable one there
// is a single entry per key, holding the newest value, which is built when its
// turn comes; those that are parts of a whole (SendPart) give way to one entry
// of the whole when they are many, and more of the others than the cap end the
// connection too, since a device can choose their keys.
//
// Replies (SendReliable: responses, server_info, server_shutdown) do not wait
// in either mode; this server bounds them by a ceiling of its own
// (DefaultReplyCeiling). A camera's signals (SendSignal) do not wait in the
// outbox either and have a ceiling of theirs (SignalCeiling). Two timers end a connection that is dead: the
// watchdog when a write stands still, the keepalive when the peer gives no
// sign of life.
type Conn struct {
	sock Socket
	opts ConnOptions
	log  *slog.Logger

	mu        sync.Mutex
	queued    bool // mode
	highWater int
	// inflight is the socket's buffer: frames handed over, not yet written.
	inflight      []inflightFrame
	inflightBytes int
	// replyBytes are the bytes of inflight sent by SendReliable;
	// largestReply ratchets the reply ceiling.
	replyBytes, largestReply int
	// signalBytes are the bytes of inflight sent as signals; room is closed
	// and renewed when some of them are written.
	signalBytes   int
	room          chan struct{}
	signalsWarned bool
	outbox        []*outEntry
	byKey         map[string]*outEntry
	parts         map[string]*partGroup
	pinned        int
	seq           uint64
	disposed      bool
	capWarned     bool
	dropped       int  // events given up since the connection queues
	unanswered    int  // keepalive pings since the last pong or message
	parked        bool // Serve's reader is not reading (setParked)
	watchdog      *time.Timer
	wake          chan struct{}
	done          chan struct{}
	cancel        context.CancelFunc
	ctx           context.Context

	// terminated is why the server ended the connection
	// (terminateLocked); "" while it did not.
	terminated string
}

// NewConn starts the send path over sock. Close (or a fatal condition)
// ends it; [Conn.Done] is closed then. ctx is the connection's (its
// request's): the connection's lifetime context keeps its values, not its
// cancellation, and is what [Metrics] receives.
func NewConn(ctx context.Context, sock Socket, opts ConnOptions) *Conn {
	if opts.HighWaterCeiling <= 0 {
		opts.HighWaterCeiling = DefaultHighWaterCeiling
	}
	if opts.HighWater <= 0 {
		opts.HighWater = DefaultHighWater
	}
	if opts.CapBase <= 0 {
		opts.CapBase = DefaultCapBase
	}
	if opts.CapPerNode <= 0 {
		opts.CapPerNode = DefaultCapPerNode
	}
	if opts.Watchdog <= 0 {
		opts.Watchdog = DefaultWatchdog
	}
	if opts.Keepalive <= 0 {
		opts.Keepalive = DefaultKeepalive
	}
	if opts.ReplyCeiling <= 0 {
		opts.ReplyCeiling = DefaultReplyCeiling
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	c := &Conn{
		sock: sock, opts: opts, log: log.With(slog.String("conn", opts.ID)),
		highWater: min(opts.HighWater, opts.HighWaterCeiling),
		byKey:     map[string]*outEntry{},
		parts:     map[string]*partGroup{},
		wake:      make(chan struct{}, 1),
		room:      make(chan struct{}),
		done:      make(chan struct{}),
		ctx:       ctx, cancel: cancel,
	}
	opts.Meter.add(ctx, 1, 0)
	go c.writer()
	go c.keepaliver()
	return c
}

// Done is closed once the send path ended.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Terminated is why the server ended the connection — a client that read
// too slowly, answered no ping, or held too many replies — and "" while
// it did not.
func (c *Conn) Terminated() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.terminated
}

// Queued reports whether the connection is in backpressure mode.
func (c *Conn) Queued() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.queued
}

// OutboxLen is the number of frames waiting in the outbox.
func (c *Conn) OutboxLen() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.outbox)
}

// Received marks the peer alive: the reader calls it for every message, as
// a pong does (WebSocketConnection.ts:134-136, ws.on("message")).
func (c *Conn) Received() {
	c.mu.Lock()
	c.unanswered = 0
	c.mu.Unlock()
}

// setParked marks whether Serve's reader is parked: it reads no frame,
// and so no pong, until a call returns.
func (c *Conn) setParked(p bool) {
	c.mu.Lock()
	c.parked = p
	c.mu.Unlock()
}

// SendReliable sends a frame that is never queued or dropped: a response,
// server_info, server_shutdown. A response may overtake the events that wait,
// since a client finds it by its id (WebSocketConnection.ts sendReliable). A
// peer that leaves more replies unread than the reply ceiling is terminated
// instead: it sends requests and reads no answer. A nil frame is nothing to
// send, here and in SendOrdered.
func (c *Conn) SendReliable(frame []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.disposed || frame == nil {
		return
	}
	c.largestReply = max(c.largestReply, len(frame))
	if limit := max(c.opts.ReplyCeiling, 2*c.largestReply); c.replyBytes > 0 && c.replyBytes+len(frame) > limit {
		c.terminateLocked("more than " + strconv.Itoa(limit) + " bytes of replies waiting for the peer to read")
		return
	}
	c.replyBytes += len(frame)
	c.directLocked(frame, replyShare)
}

// SendSignal sends a camera's signal, neither queued nor dropped, once fewer
// than SignalCeiling bytes of signals are in flight with it — one always goes.
// It waits until then, or until the connection ends: whoever reads the signals
// from their source stops reading, so what bounds a session's unread signals
// there holds, and a camera that sends without end costs its session, not the
// connection.
func (c *Conn) SendSignal(frame []byte) {
	for {
		c.mu.Lock()
		if c.trySignalLocked(frame) {
			c.mu.Unlock()
			return
		}
		room := c.room
		c.mu.Unlock()
		select {
		case <-room:
		case <-c.ctx.Done():
			return
		}
	}
}

// TrySendSignal is SendSignal for a signal with no source to hold back: where
// SendSignal waits it is dropped.
func (c *Conn) TrySendSignal(frame []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.trySignalLocked(frame) {
		return
	}
	c.opts.Meter.count(c.ctx, MetricDropped, 1)
	if !c.signalsWarned {
		c.signalsWarned = true
		c.log.Warn("fabricserver.ws.dropping_signals", slog.Int("ceiling", SignalCeiling))
	}
}

// trySignalLocked reports whether frame is dealt with: sent, or the connection
// is over.
func (c *Conn) trySignalLocked(frame []byte) bool {
	if c.disposed || frame == nil {
		return true
	}
	if c.signalBytes > 0 && c.signalBytes+len(frame) > SignalCeiling {
		return false
	}
	c.signalBytes += len(frame)
	c.directLocked(frame, signalShare)
	return true
}

// SendOrdered sends an event frame in order. Under backpressure a
// droppable frame (node_event) may be dropped oldest-first; an undroppable
// one (node_added, node_removed, endpoint_added, endpoint_removed,
// subscription_ended) never is.
func (c *Conn) SendOrdered(frame []byte, isDroppable bool) {
	p := pinned
	if isDroppable {
		p = droppable
	}
	c.sendOrdered(frame, p, nil)
}

// SendDroppable is SendOrdered of a droppable frame whose loss somebody has to
// hear of (subscription_report): dropped runs when the frame is given up, not
// when the connection ends. It runs with the connection's lock held: it must
// not block or call back into the connection.
func (c *Conn) SendDroppable(frame []byte, dropped func()) {
	c.sendOrdered(frame, droppable, dropped)
}

func (c *Conn) sendOrdered(frame []byte, p policy, dropped func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.disposed || frame == nil {
		return
	}
	if !c.queued {
		c.directLocked(frame, eventShare)
		return
	}
	c.seq++
	c.enqueueLocked(&outEntry{key: "seq:" + strconv.FormatUint(c.seq, 10), build: func() []byte { return frame }, policy: p, dropped: dropped})
}

// SendCoalescable sends the frame build returns. While the connection queues,
// a key has one entry: a later call replaces its build, not its place, and the
// build that is left runs once, when its turn comes. build may return nil to
// send nothing. It runs with the connection's lock held: it must not call back
// into the connection.
func (c *Conn) SendCoalescable(key string, build func() []byte) {
	c.sendKeyed(key, build, "", nil)
}

// SendPart is SendCoalescable for a value that is a part of something that has
// a frame of its own: wholeKey is that frame's key and whole builds it, as it
// is now. When the outbox is above its cap and holds many parts of one whole,
// one entry of the whole takes their place, so nothing is lost and their
// number is bounded, whatever keys there are.
func (c *Conn) SendPart(key string, build func() []byte, wholeKey string, whole func() []byte) {
	c.sendKeyed(key, build, wholeKey, whole)
}

func (c *Conn) sendKeyed(key string, build func() []byte, part string, whole func() []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.disposed {
		return
	}
	if !c.queued {
		if f := build(); f != nil {
			c.directLocked(f, eventShare)
		}
		return
	}
	c.seq++
	e, waiting := c.byKey[key]
	if waiting {
		e.build, e.stamp = build, c.seq
	}
	if part != "" {
		g := c.parts[part]
		if g == nil {
			g = &partGroup{}
			c.parts[part] = g
		}
		g.whole, g.stamp = whole, c.seq
		if !waiting {
			g.n++
		}
	}
	if !waiting {
		c.enqueueLocked(&outEntry{key: key, build: build, policy: coalescable, part: part, stamp: c.seq})
	}
}

// Flush waits until every frame sent so far is written, or ctx ends.
func (c *Conn) Flush(ctx context.Context) error {
	t := time.NewTicker(5 * time.Millisecond)
	defer t.Stop()
	for {
		c.mu.Lock()
		idle := c.disposed || (c.inflightBytes == 0 && len(c.outbox) == 0)
		c.mu.Unlock()
		if idle {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.done:
			return nil
		case <-t.C:
		}
	}
}

// Close ends the send path; frames not yet written are discarded.
func (c *Conn) Close() {
	c.mu.Lock()
	c.disposeLocked()
	c.mu.Unlock()
}

// directLocked hands a frame to the socket and enters queued mode when the
// bytes in flight pass the mark (WebSocketConnection.ts #directSend).
func (c *Conn) directLocked(frame []byte, s share) {
	c.raiseHighWaterLocked(frame)
	c.handLocked(frame, s)
	if !c.queued && c.inflightBytes > c.highWater {
		c.queued = true
		c.log.Warn("fabricserver.ws.backpressure", slog.Int("in_flight_bytes", c.inflightBytes), slog.Int("high_water", c.highWater))
	}
}

func (c *Conn) raiseHighWaterLocked(frame []byte) {
	if need := min(c.opts.HighWaterCeiling, 2*len(frame)); need > c.highWater {
		c.highWater = need
	}
}

func (c *Conn) handLocked(frame []byte, s share) {
	if c.inflightBytes == 0 {
		c.armWatchdogLocked()
	}
	c.inflight = append(c.inflight, inflightFrame{frame: frame, share: s})
	c.inflightBytes += len(frame)
	c.opts.Meter.add(c.ctx, 0, int64(len(frame)))
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Conn) enqueueLocked(e *outEntry) {
	c.outbox = append(c.outbox, e)
	if e.policy == coalescable {
		c.byKey[e.key] = e
	}
	if e.policy == pinned {
		c.pinned++
	}
	c.enforceCapLocked()
	c.drainLocked()
}

// enforceCapLocked holds the outbox to its cap, as WebSocketConnection.ts
// #enforceCap does: it gives up droppable entries, the oldest first, and
// ends the connection when the pinned ones alone are too many. There the
// coalescable ones have no bound, a key having one entry; a device chooses the
// keys, though, by the attributes it says it has. So parts of a whole beyond a
// node's share of the cap (CapPerNode) give way to the whole before any event
// is dropped, the remaining parts after, and keyed entries that alone are
// still too many end the connection.
func (c *Conn) enforceCapLocked() {
	if c.disposed {
		return
	}
	nodes := 0
	if c.opts.Nodes != nil {
		nodes = int(c.opts.Nodes.Load())
	}
	limit := max(c.opts.CapBase, nodes*c.opts.CapPerNode)
	if len(c.outbox) <= limit {
		return
	}
	if c.pinned > limit {
		c.terminateLocked("more than " + strconv.Itoa(limit) + " node and endpoint changes waiting")
		return
	}
	c.collapseLocked(limit, c.opts.CapPerNode)
	dropped := 0
	kept := c.outbox[:0]
	for _, e := range c.outbox {
		if len(c.outbox)-dropped > limit && e.policy == droppable {
			dropped++
			if e.dropped != nil {
				e.dropped()
			}
			continue
		}
		kept = append(kept, e)
	}
	clear(c.outbox[len(kept):])
	c.outbox = kept
	if dropped > 0 {
		c.dropped += dropped
		c.opts.Meter.count(c.ctx, MetricDropped, int64(dropped))
		if !c.capWarned {
			c.capWarned = true
			c.log.Warn("fabricserver.ws.dropping", slog.Int("cap", limit))
		}
	}
	c.collapseLocked(limit, 1)
	if len(c.byKey) > limit {
		c.terminateLocked("more than " + strconv.Itoa(limit) + " changed values waiting")
	}
}

// collapseLocked puts one entry of the whole in the place of the first of its
// parts and takes the others out, the largest group first, while the outbox is
// above limit and a group has more than share entries.
func (c *Conn) collapseLocked(limit, share int) {
	for len(c.outbox) > limit {
		key, largest := "", share
		for k, g := range c.parts {
			if g.n > largest || g.n == largest && key != "" && k < key {
				key, largest = k, g.n
			}
		}
		if key == "" {
			return
		}
		g := c.parts[key]
		delete(c.parts, key)
		if e := c.byKey[key]; e != nil {
			// It waits already: the parts add what is newer.
			if e.stamp < g.stamp {
				e.build, e.stamp = g.whole, g.stamp
			}
			g = nil
		}
		kept := c.outbox[:0]
		for _, e := range c.outbox {
			if e.part != key {
				kept = append(kept, e)
				continue
			}
			delete(c.byKey, e.key)
			if g != nil {
				w := &outEntry{key: key, build: g.whole, policy: coalescable, stamp: g.stamp}
				c.byKey[key] = w
				kept = append(kept, w)
				g = nil
			}
		}
		clear(c.outbox[len(kept):])
		c.outbox = kept
	}
}

// drainLocked hands outbox entries to the socket until the bytes in flight
// reach the mark. An empty socket always takes one, whatever its size, so an
// oversized frame gets out too (WebSocketConnection.ts #drain).
func (c *Conn) drainLocked() {
	if !c.queued || c.disposed {
		return
	}
	for len(c.outbox) > 0 && c.inflightBytes < c.highWater {
		e := c.outbox[0]
		c.outbox[0] = nil
		c.outbox = c.outbox[1:]
		switch e.policy {
		case pinned:
			c.pinned--
		case coalescable:
			delete(c.byKey, e.key)
			if g := c.parts[e.part]; g != nil {
				g.n--
				if g.n == 0 {
					delete(c.parts, e.part)
				}
			}
		case droppable:
		}
		frame := e.build()
		if frame == nil {
			continue
		}
		c.raiseHighWaterLocked(frame)
		c.handLocked(frame, eventShare)
	}
	if len(c.outbox) == 0 && c.inflightBytes == 0 {
		c.queued = false
		c.log.Info("fabricserver.ws.drained", slog.Int("dropped", c.dropped))
		c.capWarned, c.dropped = false, 0
	}
}

func (c *Conn) armWatchdogLocked() {
	if c.watchdog == nil {
		c.watchdog = time.AfterFunc(c.opts.Watchdog, c.onWatchdog)
		return
	}
	c.watchdog.Reset(c.opts.Watchdog)
}

func (c *Conn) onWatchdog() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.disposed || c.inflightBytes == 0 {
		return
	}
	c.terminateLocked("outbound send stalled beyond watchdog")
}

// keepaliver pings the peer every Keepalive interval until the send path
// ends (WebSocketConnection.ts:127-136; #onKeepalive :328-339).
func (c *Conn) keepaliver() {
	t := time.NewTicker(c.opts.Keepalive)
	defer t.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-t.C:
			c.onKeepalive(c.ctx)
		}
	}
}

// onKeepalive is one tick: the count is reset while the connection queues and
// while Serve's reader is parked, when a pong can only come late (a parked
// reader is backpressure on the client and closes nothing); else
// MaxUnansweredPings unanswered pings terminate the connection, and otherwise
// the count grows. A ping goes out in every other case; its pong resets the
// count. The wait for the pong is bounded, so a pong that never comes leaves
// no goroutine behind.
func (c *Conn) onKeepalive(ctx context.Context) {
	c.mu.Lock()
	if c.disposed {
		c.mu.Unlock()
		return
	}
	switch {
	case c.queued, c.parked:
		c.unanswered = 0
	case c.unanswered >= MaxUnansweredPings:
		c.terminateLocked("no pong or message for " + strconv.Itoa(MaxUnansweredPings) + " keepalive pings")
		c.mu.Unlock()
		return
	default:
		c.unanswered++
	}
	c.mu.Unlock()
	go c.ping(ctx)
}

// ping sends one ping and marks the peer alive when the pong arrives
// within MaxUnansweredPings intervals.
func (c *Conn) ping(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(MaxUnansweredPings)*c.opts.Keepalive)
	defer cancel()
	if c.sock.Ping(ctx) == nil {
		c.Received()
	}
}

func (c *Conn) terminateLocked(reason string) {
	c.log.Warn("fabricserver.ws.terminate", slog.String("reason", reason))
	if c.terminated == "" {
		c.terminated = reason
	}
	c.opts.Meter.count(c.ctx, MetricClosedOverflow, 1)
	c.disposeLocked()
	go c.sock.Abort(reason)
}

func (c *Conn) disposeLocked() {
	if c.disposed {
		return
	}
	c.disposed = true
	if c.watchdog != nil {
		c.watchdog.Stop()
	}
	c.outbox, c.byKey, c.parts, c.pinned = nil, map[string]*outEntry{}, map[string]*partGroup{}, 0
	c.cancel()
}

// writer writes the socket's buffer, one frame after the other; each
// written frame frees window space and drains the outbox
// (WebSocketConnection.ts #onFlushed).
func (c *Conn) writer() {
	defer func() {
		c.mu.Lock()
		c.opts.Meter.add(c.ctx, -1, -int64(c.inflightBytes))
		c.inflight, c.inflightBytes, c.replyBytes, c.signalBytes = nil, 0, 0, 0
		c.mu.Unlock()
		close(c.done)
	}()
	for {
		c.mu.Lock()
		if c.disposed && len(c.inflight) == 0 {
			c.mu.Unlock()
			return
		}
		if len(c.inflight) == 0 {
			c.mu.Unlock()
			select {
			case <-c.wake:
			case <-c.ctx.Done():
			}
			continue
		}
		f := c.inflight[0]
		frame := f.frame
		c.inflight[0] = inflightFrame{}
		c.inflight = c.inflight[1:]
		disposed := c.disposed
		c.mu.Unlock()
		var err error
		if !disposed {
			err = c.sock.Write(c.ctx, frame)
		}
		c.mu.Lock()
		c.inflightBytes -= len(frame)
		switch f.share {
		case replyShare:
			c.replyBytes -= len(frame)
		case signalShare:
			c.signalBytes -= len(frame)
			c.signalsWarned = c.signalsWarned && c.signalBytes > 0
			close(c.room)
			c.room = make(chan struct{})
		case eventShare:
		}
		c.opts.Meter.add(c.ctx, 0, -int64(len(frame)))
		if err != nil || disposed {
			if !c.disposed {
				c.disposeLocked()
				go c.sock.Abort("write failed")
			}
			c.mu.Unlock()
			continue
		}
		if c.inflightBytes > 0 {
			c.armWatchdogLocked()
		} else if c.watchdog != nil {
			c.watchdog.Stop()
		}
		c.drainLocked()
		c.mu.Unlock()
	}
}
