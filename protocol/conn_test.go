// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package protocol_test

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-server/protocol"
)

// slowSocket writes only while its gate is open; it records what it wrote.
// It answers pings only while pongs is set (off by default: the peer is
// silent), and counts them.
type slowSocket struct {
	mu      sync.Mutex
	gate    chan struct{}
	written []string
	aborted chan string
	open    bool
	pongs   atomic.Bool
	pings   atomic.Int64
}

func newSlowSocket() *slowSocket {
	return &slowSocket{gate: make(chan struct{}), aborted: make(chan string, 1)}
}

func (s *slowSocket) Write(ctx context.Context, frame []byte) error {
	select {
	case <-s.gate:
	case <-ctx.Done():
		return ctx.Err()
	}
	s.mu.Lock()
	s.written = append(s.written, string(frame))
	s.mu.Unlock()
	return nil
}

func (s *slowSocket) Ping(ctx context.Context) error {
	s.pings.Add(1)
	if s.pongs.Load() {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

func (s *slowSocket) Abort(reason string) {
	select {
	case s.aborted <- reason:
	default:
	}
}

func (s *slowSocket) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.open {
		s.open = true
		close(s.gate)
	}
}

func (s *slowSocket) frames() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.written...)
}

type countMetrics struct {
	mu       sync.Mutex
	counters map[string]int64
	gauges   map[string]int64
}

func newCountMetrics() *countMetrics {
	return &countMetrics{counters: map[string]int64{}, gauges: map[string]int64{}}
}

func (m *countMetrics) Counter(_ context.Context, name string, delta int64, _ ...slog.Attr) {
	m.mu.Lock()
	m.counters[name] += delta
	m.mu.Unlock()
}

func (m *countMetrics) Gauge(_ context.Context, name string, value int64, _ ...slog.Attr) {
	m.mu.Lock()
	m.gauges[name] = value
	m.mu.Unlock()
}

func (m *countMetrics) counter(name string) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.counters[name]
}

func (m *countMetrics) gauge(name string) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gauges[name]
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestConnSignals: signals of a camera have a ceiling of their own. Past it
// SendSignal waits for room and TrySendSignal drops; the connection, its
// replies and its events go on, and the end of the connection ends the wait.
func TestConnSignals(t *testing.T) {
	sock := newSlowSocket()
	metrics := newCountMetrics()
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{ReplyCeiling: 100, Meter: protocol.NewMeter(metrics)})
	defer c.Close()
	frame := []byte(strings.Repeat("s", protocol.SignalCeiling/4))
	for range 4 {
		c.SendSignal(frame)
	}
	sent := make(chan struct{})
	go func() { c.SendSignal([]byte("waited")); close(sent) }()
	for range 100 {
		c.TrySendSignal(frame)
	}
	c.SendReliable([]byte("reply"))
	select {
	case <-sent:
		t.Fatal("a signal past the ceiling did not wait")
	default:
	}
	if reason := c.Terminated(); reason != "" || metrics.counter(protocol.MetricDropped) != 100 {
		t.Fatalf("terminated %q, %d dropped, want none and 100", reason, metrics.counter(protocol.MetricDropped))
	}
	sock.release()
	<-sent
	waitFor(t, "every frame", func() bool { return len(sock.frames()) == 6 })

	// One signal goes whatever its size; a wait ends with the connection.
	stuck := protocol.NewConn(t.Context(), newSlowSocket(), protocol.ConnOptions{})
	stuck.SendSignal([]byte(strings.Repeat("s", 2*protocol.SignalCeiling)))
	ended := make(chan struct{})
	go func() { stuck.SendSignal([]byte("x")); close(ended) }()
	stuck.Close()
	<-ended
}

func TestConnDirectModeKeepsOrder(t *testing.T) {
	sock := newSlowSocket()
	sock.release()
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{})
	defer c.Close()
	c.SendReliable([]byte("a"))
	c.SendOrdered([]byte("b"), true)
	c.SendCoalescable("k", func() []byte { return []byte("c") })
	waitFor(t, "three frames", func() bool { return len(sock.frames()) == 3 })
	if got := sock.frames(); got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("order %v", got)
	}
	if c.Queued() {
		t.Fatal("an idle connection is in direct mode")
	}
}

// congest puts the connection in queued mode: a frame above the mark that
// the socket does not write.
func congest(t *testing.T, c *protocol.Conn) {
	t.Helper()
	c.SendReliable([]byte("0123456789-big-frame"))
	if !c.Queued() {
		t.Fatal("a frame past the high-water mark queues")
	}
}

func TestConnCoalescesAndDrops(t *testing.T) {
	sock := newSlowSocket()
	m := newCountMetrics()
	meter := protocol.NewMeter(m)
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{HighWater: 4, HighWaterCeiling: 8, CapBase: 3, Meter: meter})
	defer c.Close()
	congest(t, c)
	built := 0
	for _, v := range []string{"n1", "n2", "n3"} {
		c.SendCoalescable("node:1", func() []byte { built++; return []byte(v) })
	}
	if c.OutboxLen() != 1 {
		t.Fatalf("outbox %d: one entry per key", c.OutboxLen())
	}
	for _, v := range []string{"e1", "e2", "e3", "e4"} {
		c.SendOrdered([]byte(v), true)
	}
	// Five entries, cap three: the two oldest droppable events go.
	if c.OutboxLen() != 3 {
		t.Fatalf("outbox %d after the cap", c.OutboxLen())
	}
	if m.counter(protocol.MetricDropped) != 2 {
		t.Fatalf("dropped %d", m.counter(protocol.MetricDropped))
	}
	if m.gauge(protocol.MetricQueuedBytes) == 0 || m.gauge(protocol.MetricConnections) != 1 {
		t.Fatalf("gauges %v", m.gauges)
	}
	sock.release()
	waitFor(t, "the drain", func() bool { return !c.Queued() })
	got := sock.frames()
	want := []string{"0123456789-big-frame", "n3", "e3", "e4"}
	if len(got) != len(want) {
		t.Fatalf("frames %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("frames %v, want %v", got, want)
		}
	}
	if built != 1 {
		t.Fatalf("built %d times: a superseded frame is never built", built)
	}
}

// TestConnTellsOfADrop: whoever sent a droppable frame hears that it was given
// up, once and for that frame alone, and the log has the count after the drain.
func TestConnTellsOfADrop(t *testing.T) {
	sock := newSlowSocket()
	var log strings.Builder // written under the connection's lock, read after Close
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{
		HighWater: 4, HighWaterCeiling: 8, CapBase: 2, Logger: slog.New(slog.NewTextHandler(&log, nil)),
	})
	defer c.Close()
	var dropped []string
	send := func(v string) { c.SendDroppable([]byte(v), func() { dropped = append(dropped, v) }) }
	send("sent")
	congest(t, c)
	for _, v := range []string{"e1", "e2", "e3", "e4"} {
		send(v)
	}
	if !slices.Equal(dropped, []string{"e1", "e2"}) {
		t.Fatalf("told of %q", dropped)
	}
	sock.release()
	waitFor(t, "the drain", func() bool { return !c.Queued() })
	if got := sock.frames(); !slices.Equal(got, []string{"sent", "0123456789-big-frame", "e3", "e4"}) {
		t.Fatalf("frames %q", got)
	}
	c.Close()
	<-c.Done()
	if !strings.Contains(log.String(), "msg=fabricserver.ws.drained conn=\"\" dropped=2") {
		t.Errorf("log %s", log.String())
	}
}

func TestConnClosesOnPinnedOverflow(t *testing.T) {
	sock := newSlowSocket()
	m := newCountMetrics()
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{HighWater: 4, HighWaterCeiling: 8, CapBase: 2, Meter: protocol.NewMeter(m)})
	congest(t, c)
	for _, v := range []string{"p1", "p2", "p3"} {
		c.SendOrdered([]byte(v), false)
	}
	select {
	case <-sock.aborted:
	case <-time.After(5 * time.Second):
		t.Fatal("more undroppable frames than the cap close the connection")
	}
	<-c.Done()
	if m.counter(protocol.MetricClosedOverflow) != 1 {
		t.Fatalf("closed_overflow %d", m.counter(protocol.MetricClosedOverflow))
	}
	waitFor(t, "the gauges back to zero", func() bool {
		return m.gauge(protocol.MetricConnections) == 0 && m.gauge(protocol.MetricQueuedBytes) == 0
	})
}

// TestConnClosesOnReplyOverflow: replies bypass the outbox, so a peer that
// sends requests and reads no answer grew them without a bound until the
// watchdog. More reply bytes in flight than the ceiling close the connection
// with a logged reason; the first reply always goes, however large; events in
// flight do not count.
func TestConnClosesOnReplyOverflow(t *testing.T) {
	sock := newSlowSocket()
	m := newCountMetrics()
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{ReplyCeiling: 10, Meter: protocol.NewMeter(m)})
	c.SendOrdered([]byte(strings.Repeat("e", 100)), false) // an event: not a reply
	for range 5 {
		c.SendReliable([]byte("rr")) // 10 bytes: at the ceiling
	}
	select {
	case <-sock.aborted:
		t.Fatal("replies up to the ceiling close the connection")
	case <-time.After(50 * time.Millisecond):
	}
	c.SendReliable([]byte("rr"))
	select {
	case r := <-sock.aborted:
		if !strings.Contains(r, "bytes of replies") {
			t.Fatalf("reason %q", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("more reply bytes in flight than the ceiling close the connection")
	}
	<-c.Done()
	if m.counter(protocol.MetricClosedOverflow) != 1 {
		t.Fatalf("closed_overflow %d", m.counter(protocol.MetricClosedOverflow))
	}
}

// TestConnReplyCeilingRatchets: one reply larger than the ceiling goes,
// and the ceiling follows twice the largest reply, so a large dump and the
// answers behind it fit; replies that are written free their bytes.
func TestConnReplyCeilingRatchets(t *testing.T) {
	sock := newSlowSocket()
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{ReplyCeiling: 4})
	defer c.Close()
	c.SendReliable([]byte(strings.Repeat("d", 20))) // a dump: the bound is 40 now
	c.SendReliable([]byte(strings.Repeat("a", 19)))
	select {
	case <-sock.aborted:
		t.Fatal("a reply within twice the largest closes the connection")
	case <-time.After(50 * time.Millisecond):
	}
	sock.release()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for range 100 {
		if err := c.Flush(ctx); err != nil {
			t.Fatal(err)
		}
		c.SendReliable([]byte(strings.Repeat("x", 30)))
	}
	waitFor(t, "every reply written", func() bool { return len(sock.frames()) == 102 })
	select {
	case r := <-sock.aborted:
		t.Fatalf("a peer that reads its replies is closed: %s", r)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestConnWatchdog(t *testing.T) {
	sock := newSlowSocket()
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{Watchdog: 30 * time.Millisecond})
	c.SendReliable([]byte("stuck"))
	select {
	case r := <-sock.aborted:
		if r == "" {
			t.Fatal("a reason")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a write without progress past the watchdog closes the connection")
	}
	<-c.Done()
}

func TestConnFlushAndClose(t *testing.T) {
	sock := newSlowSocket()
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{})
	c.SendReliable([]byte("bye"))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	if err := c.Flush(ctx); err == nil {
		t.Fatal("Flush waits for the write")
	}
	cancel()
	sock.release()
	if err := c.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.Close()
	<-c.Done()
	c.SendReliable([]byte("after"))
	c.SendOrdered([]byte("after"), true)
	c.SendCoalescable("k", func() []byte { return []byte("after") })
	if got := sock.frames(); len(got) != 1 {
		t.Fatalf("frames after Close: %v", got)
	}
}

// A peer that answers neither a ping nor sends a message for
// MaxUnansweredPings keepalive intervals is terminated, with the reason
// matterjs-server logs (WebSocketConnection.ts:333).
func TestConnKeepaliveTerminatesSilentPeer(t *testing.T) {
	sock := newSlowSocket()
	sock.release()
	m := newCountMetrics()
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{Keepalive: 5 * time.Millisecond, Meter: protocol.NewMeter(m)})
	select {
	case r := <-sock.aborted:
		if !strings.Contains(r, "keepalive") {
			t.Fatalf("reason %q", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a silent peer is terminated")
	}
	<-c.Done()
	// Each tick sends its ping on a goroutine of its own, so a ping the
	// termination followed may not have reached the socket yet: wait for
	// the pings the ticks before the termination sent (none is sent
	// after it), rather than read the count at once.
	waitFor(t, "the pings before the termination", func() bool { return sock.pings.Load() >= protocol.MaxUnansweredPings })
	if m.counter(protocol.MetricClosedOverflow) != 1 {
		t.Fatal("the termination counts as a close by the send path")
	}
}

// A pong, or any message from the peer, resets the count.
func TestConnKeepaliveAnsweredPeerStays(t *testing.T) {
	t.Run("pongs", func(t *testing.T) {
		sock := newSlowSocket()
		sock.release()
		sock.pongs.Store(true)
		c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{Keepalive: 2 * time.Millisecond})
		defer c.Close()
		waitFor(t, "pings", func() bool { return sock.pings.Load() >= 3*protocol.MaxUnansweredPings })
		select {
		case r := <-sock.aborted:
			t.Fatalf("terminated: %s", r)
		default:
		}
	})
	t.Run("messages", func(t *testing.T) {
		sock := newSlowSocket()
		sock.release()
		c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{Keepalive: 20 * time.Millisecond})
		defer c.Close()
		// Until the pings are counted, not for a fixed time: a loaded runner
		// fires fewer ticks than the interval promises.
		deadline := time.After(5 * time.Second)
		for sock.pings.Load() < 2*protocol.MaxUnansweredPings {
			select {
			case <-deadline:
				t.Fatalf("the pings stopped at %d", sock.pings.Load())
			case r := <-sock.aborted:
				t.Fatalf("terminated while the peer sends: %s", r)
			case <-time.After(2 * time.Millisecond):
				c.Received()
			}
		}
	})
}

// In queued mode the pongs wait behind the backlog, so the count resets at
// every tick; once the connection drained, a silent peer is terminated.
func TestConnKeepaliveQueuedModeResets(t *testing.T) {
	sock := newSlowSocket()
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{Keepalive: 5 * time.Millisecond, HighWater: 8})
	// The mark ratchets to twice the largest frame, so three frames of ten
	// bytes pass it.
	for range 3 {
		c.SendReliable([]byte("0123456789"))
	}
	waitFor(t, "queued mode", c.Queued)
	waitFor(t, "pings", func() bool { return sock.pings.Load() >= 3*protocol.MaxUnansweredPings })
	select {
	case r := <-sock.aborted:
		t.Fatalf("terminated in queued mode: %s", r)
	default:
	}
	sock.release()
	waitFor(t, "direct mode", func() bool { return !c.Queued() })
	select {
	case r := <-sock.aborted:
		if !strings.Contains(r, "keepalive") {
			t.Fatalf("reason %q", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("after the drain a silent peer is terminated")
	}
	<-c.Done()
}

// TestConnCapScalesWithNodes: the cap is max(CapBase, nodes ×
// CapPerNode), the node count read from the half's counter at each
// enqueue — a counter, so the read takes no lock a sender may hold.
func TestConnCapScalesWithNodes(t *testing.T) {
	sock := newSlowSocket()
	var nodes atomic.Int64
	nodes.Store(2)
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{HighWater: 4, HighWaterCeiling: 8, CapBase: 1, CapPerNode: 2, Nodes: &nodes})
	defer c.Close()
	congest(t, c)
	for _, v := range []string{"e1", "e2", "e3", "e4", "e5"} {
		c.SendOrdered([]byte(v), true)
	}
	if c.OutboxLen() != 4 {
		t.Fatalf("outbox %d, want the cap of 2 nodes × 2", c.OutboxLen())
	}
	nodes.Store(3)
	for _, v := range []string{"e6", "e7", "e8"} {
		c.SendOrdered([]byte(v), true)
	}
	if c.OutboxLen() != 6 {
		t.Fatalf("outbox %d, want the cap of 3 nodes × 2", c.OutboxLen())
	}
}

// partOf sends part i of the group whole: a value of its own, and the whole at
// the time it was sent.
func partOf(c *protocol.Conn, whole string, i int) {
	c.SendPart(fmt.Sprintf("%s/%d", whole, i), func() []byte { return fmt.Appendf(nil, "%s/%d", whole, i) },
		whole, func() []byte { return fmt.Appendf(nil, "%s@%d", whole, i) })
}

// TestConnCollapsesParts: parts past a whole's share of a full outbox give way
// to one frame of the whole, as it was with the last of them, where the first
// stood; a small group and the droppable events stay.
func TestConnCollapsesParts(t *testing.T) {
	sock := newSlowSocket()
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{HighWater: 4, HighWaterCeiling: 8, CapBase: 10, CapPerNode: 3})
	defer c.Close()
	congest(t, c)
	c.SendOrdered([]byte("added"), false)
	partOf(c, "B", 1)
	c.SendOrdered([]byte("event"), true)
	partOf(c, "B", 2)
	for i := range 100 {
		partOf(c, "A", i)
		if n := c.OutboxLen(); n > 10 {
			t.Fatalf("outbox %d after %d parts, the cap is 10", n, i+1)
		}
	}
	c.SendOrdered([]byte("removed"), false)
	sock.release()
	waitFor(t, "the drain", func() bool { return !c.Queued() })
	got := strings.Join(sock.frames()[1:], " ")
	if !strings.HasPrefix(got, "added B/1 event B/2 A@") || !strings.HasSuffix(got, " removed") {
		t.Fatalf("frames %q", got)
	}
	// What the client knows last of A is its newest state.
	if !strings.Contains(got, "A@99 ") && !strings.Contains(got, "A/99 ") {
		t.Fatalf("the newest value is missing: %q", got)
	}
}

// TestConnCollapseKeepsTheNewerWhole: a whole that waits already, newer than
// the parts, is not replaced by what they knew.
func TestConnCollapseKeepsTheNewerWhole(t *testing.T) {
	sock := newSlowSocket()
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{HighWater: 4, HighWaterCeiling: 8, CapBase: 5, CapPerNode: 2})
	defer c.Close()
	congest(t, c)
	for i := range 4 {
		partOf(c, "A", i)
	}
	c.SendCoalescable("A", func() []byte { return []byte("A@new") })
	c.SendOrdered([]byte("e"), true)
	sock.release()
	waitFor(t, "the drain", func() bool { return !c.Queued() })
	if got := strings.Join(sock.frames()[1:], " "); got != "A@new e" {
		t.Fatalf("frames %q", got)
	}
}

// TestConnKeyedOverflow: keyed entries with no whole to stand for them end the
// connection above the cap, as pinned ones do.
func TestConnKeyedOverflow(t *testing.T) {
	sock := newSlowSocket()
	c := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{HighWater: 4, HighWaterCeiling: 8, CapBase: 5})
	defer c.Close()
	congest(t, c)
	for i := range 6 {
		if c.Terminated() != "" {
			t.Fatalf("ended with %d entries: %s", i, c.Terminated())
		}
		c.SendCoalescable(fmt.Sprintf("thread:%d", i), func() []byte { return []byte("x") })
	}
	if c.Terminated() == "" {
		t.Fatal("six keyed entries under a cap of five")
	}
}
