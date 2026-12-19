// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/protocol"
)

// counterSink adds each named counter to its own total.
type counterSink map[string]*atomic.Int64

func (s counterSink) Counter(_ context.Context, name string, delta int64, _ ...slog.Attr) {
	if c := s[name]; c != nil {
		c.Add(delta)
	}
}

func (counterSink) Gauge(context.Context, string, int64, ...slog.Attr) {}

// waitUntil fails the test when cond is not true within d.
func waitUntil(t *testing.T, d time.Duration, cond func() bool, what string) {
	t.Helper()
	for end := time.Now().Add(d); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// TestDeclareDeepDocumentRefused (SR-P2-bound-43, end to end): one
// declare frame of about 200 KiB — objects nested 3 000 deep, member
// names of 64 bytes — is refused at the nesting cap within a bounded
// allocation. Before the cap and the linear walk it cost the process
// about 300 MB (1 488x the frame).
func TestDeclareDeepDocumentRefused(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	const depth, keyLen = 3000, 64
	key := `"` + strings.Repeat("k", keyLen) + `":`
	var b strings.Builder
	b.WriteString(`{"devices":[],"x":`)
	for range depth {
		b.WriteString("{" + key)
	}
	b.WriteString("{}" + strings.Repeat("}", depth) + "}")
	// TotalAlloc counts the whole process: goroutines of this test's
	// site and of earlier tests still winding down add to it, so one
	// reading on a loaded machine can pass the bound by noise alone.
	// Noise only adds bytes, so the least of a few readings is the
	// declare's own cost; the test fails only when every reading is over.
	const tries = 5
	limit := 64 * uint64(b.Len())
	var costs []uint64
	for range tries {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		_, err := e.host.Declare(e.ctx, json.RawMessage(b.String()))
		runtime.ReadMemStats(&after)
		if err == nil || !strings.Contains(err.Error(), "nested deeper than 32 levels") {
			t.Fatalf("a declaration nested %d deep: %v", depth, err)
		}
		alloc := after.TotalAlloc - before.TotalAlloc
		if alloc <= limit {
			return
		}
		costs = append(costs, alloc)
	}
	t.Fatalf("a declare frame of %d bytes cost more than %d bytes in each of %d readings: %v", b.Len(), limit, tries, costs)
}

// sizeLog records the length of the longest log line and the bytes
// written at all.
type sizeLog struct {
	mu      sync.Mutex
	longest int
	total   int
}

func (l *sizeLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.total += len(p)
	l.longest = max(l.longest, len(p))
	return len(p), nil
}

// TestRefusedRequestLogBounded (SR-P2-bound-42): a refused /bridge
// request logs fabricserver.bridge.error at Info with its command and
// details, which quote the client's input ("Unknown command: <command>",
// "no device type %q"); both are cut (protocol.Clip), so a frame of 1 MiB
// of control characters is a line of a few KiB. Before, the line held the
// input whole, escaped: 8 MiB.
func TestRefusedRequestLogBounded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: logger()})
	var sink sizeLog
	br := bridgeapi.New(bridgeapi.Options{
		Version: "test", GoFabricVersion: "v-test",
		Logger: slog.New(slog.NewTextHandler(&sink, &slog.HandlerOptions{Level: slog.LevelInfo})),
	})
	dev := site.AddDevice(fabrictest.Topology{Configure: func(cfg *node.Config) { cfg.Observers = br.Observers() }})
	if err := br.Start(ctx, dev.Node()); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(br)
	t.Cleanup(func() { br.Shutdown(ctx); srv.Close() })
	b, err := fsclient.DialBridge(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), fsclient.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	const n = 1 << 20 // 1 MiB of input
	cmd := strings.Repeat("\x01", n)
	if err := b.Call(ctx, cmd, nil, nil); err == nil {
		t.Fatal("an unknown command was answered")
	}
	// And through a member of a declaration.
	if _, err := b.Declare(ctx, map[string]any{"devices": []any{map[string]any{"key": "k", "type": strings.Repeat("\x02", n)}}}); err == nil {
		t.Fatal("an unknown device type was declared")
	}
	sink.mu.Lock()
	longest, total := sink.longest, sink.total
	sink.mu.Unlock()
	t.Logf("input %d bytes per request; longest log line %d bytes, %d bytes logged in all", n, longest, total)
	if longest > 4096 {
		t.Fatalf("one refused request of %d bytes logged a line of %d bytes (%.1fx) at Info: the log quotes the client's input without a bound", n, longest, float64(longest)/float64(n))
	}
}

// TestStalledClientClosed (SR-P2-bound-83, decision 33): a client that
// sends requests and reads none of the answers is closed once more reply
// bytes are in flight than the reply ceiling (1 MiB here, so the test is
// quick; protocol's tests cover the default), and the half holds no more
// than about that: the bytes the half has handed to the client's socket
// and not yet written (protocol.MetricQueuedBytes) never pass twice the
// ceiling, and fall to none once the client is closed. The bound is the
// half's own count, not the process heap, which earlier tests' cleanups
// move (SR-P3-test-07: TestBridgeWrites before it failed a HeapInuse
// bound 3 runs in 12 at GOMAXPROCS=1). Before the ceiling the answers bypassed every cap
// until the 5-minute watchdog: 91 MiB held after 10 s for 100 devices'
// start_listening dumps of about 17 KiB.
func TestStalledClientClosed(t *testing.T) {
	var closedOverflow atomic.Int64
	queued := &gaugeSink{counterSink: counterSink{protocol.MetricClosedOverflow: &closedOverflow}, name: protocol.MetricQueuedBytes}
	const ceiling = 1 << 20
	e := newEnv(t, bridgeapi.Options{
		Metrics: queued,
		Conn:    protocol.ConnOptions{ReplyCeiling: ceiling},
	})
	_ = e.host.Close()
	waitUntil(t, 5*time.Second, func() bool { return !e.br.HasClient() }, "the closed host dropped")
	ctx, cancel := context.WithTimeout(e.ctx, time.Minute)
	defer cancel()
	ws, resp, err := websocket.Dial(ctx, e.base+"/bridge", nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(64 << 20)
	if _, _, err := ws.Read(ctx); err != nil {
		t.Fatal(err)
	}
	devs := make([]string, 0, 100)
	for i := range 100 {
		devs = append(devs, fmt.Sprintf(`{"key":"l%d","type":"OnOffLight","name":%q}`, i, strings.Repeat("n", 32)))
	}
	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"message_id":"decl","command":"declare","args":{"devices":[`+strings.Join(devs, ",")+`]}}`)); err != nil {
		t.Fatal(err)
	}
	if _, b, err := ws.Read(ctx); err != nil || !strings.Contains(string(b), `"added"`) {
		t.Fatalf("declare: %.200s %v", b, err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for i := 0; closedOverflow.Load() == 0 && time.Now().Before(deadline); i++ {
		wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
		err := ws.Write(wctx, websocket.MessageText, fmt.Appendf(nil, `{"message_id":"s%d","command":"start_listening"}`, i))
		wcancel()
		if err != nil {
			break
		}
	}
	waitUntil(t, 5*time.Second, func() bool { return closedOverflow.Load() > 0 }, "a client that reads no answer closed by the send path")
	if peak := queued.peak.Load(); peak > 2*ceiling {
		t.Errorf("the half held %d KiB for one client that reads nothing, past twice the ceiling", peak>>10)
	}
	waitUntil(t, 5*time.Second, func() bool { return queued.last.Load() == 0 }, "the closed client's bytes released")
}

// gaugeSink is a counterSink that also keeps the last and the largest
// value of the gauge name.
type gaugeSink struct {
	counterSink
	name       string
	last, peak atomic.Int64
}

func (s *gaugeSink) Gauge(_ context.Context, name string, v int64, _ ...slog.Attr) {
	if name != s.name {
		return
	}
	s.last.Store(v)
	for p := s.peak.Load(); v > p && !s.peak.CompareAndSwap(p, v); p = s.peak.Load() {
	}
}

// TestRefusalsInProgressCapped (SR-P2-bound-140): while a client holds
// the half, at most MaxRefusing second clients are refused at once with
// the documented error frame and StatusBusy; one more is answered 503
// before the upgrade, and a slot freed is served again. Before the cap,
// every second client held a WebSocket for up to about 15 s (300 at once:
// 300 goroutines more, 9 MiB of heap).
func TestRefusalsInProgressCapped(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	ctx, cancel := context.WithTimeout(e.ctx, time.Minute)
	defer cancel()
	dial := func() (*websocket.Conn, int, error) {
		c, resp, err := websocket.Dial(ctx, e.base+"/bridge", nil)
		code := 0
		if resp != nil {
			code = resp.StatusCode
			if resp.Body != nil {
				_ = resp.Body.Close()
			}
		}
		return c, code, err
	}
	// e.host holds the half; these read nothing, so each refusal waits
	// for its closing handshake.
	refused := make([]*websocket.Conn, 0, bridgeapi.MaxRefusing)
	for i := range bridgeapi.MaxRefusing {
		c, _, err := dial()
		if err != nil {
			t.Fatalf("second client %d: %v", i, err)
		}
		refused = append(refused, c)
	}
	if c, code, err := dial(); err == nil || code != http.StatusServiceUnavailable {
		if c != nil {
			c.CloseNow()
		}
		t.Fatalf("a second client beyond %d refusals in progress: %d %v, want 503 before the upgrade", bridgeapi.MaxRefusing, code, err)
	}
	for _, c := range refused {
		c.CloseNow()
	}
	waitUntil(t, 10*time.Second, func() bool {
		c, _, err := dial()
		if err != nil {
			return false
		}
		_, b, rerr := c.Read(ctx)
		c.CloseNow()
		return rerr == nil && strings.Contains(string(b), "one bridge client at a time")
	}, "a freed refusal slot to answer with the error frame again")
}

// TestQueuedRequestsWithinBudget (SR-P4-bound-83, decision 54): requests
// that wait for a slot of work (here set behind a declare's lock) hold
// their frames until they return; the connection's request budget stops
// the reader, so the server holds the frames of the budget's share and
// the one frame the reader holds parked, and reads no further frame off
// the connection. Before the budget 16 frames of 3 MiB held 48 MiB (one
// frame each).
//
// The bound is on the bytes the server read, not on the heap: every frame
// read is held (by its call or by the parked reader) until the release,
// and the count does not depend on what else the process allocates or
// collects meanwhile, which made a heap bound flaky under -race. The frame
// size does not divide the budget, so one frame more than the share and
// the parked one is past the bound.
func TestQueuedRequestsWithinBudget(t *testing.T) {
	const (
		frame  = 3 << 20
		budget = 8 << 20
		n      = 16
		// The HTTP and WebSocket readers read ahead of the frame they
		// parse by at most their buffers (4 KiB each).
		readAhead = 2 * 4 << 10
	)
	e := newEnv(t, bridgeapi.Options{Conn: protocol.ConnOptions{RequestBudget: budget}})
	if _, err := e.host.Declare(e.ctx, doc(`{"devices":[{"key":"x","type":"OnOffLight"}]}`)); err != nil {
		t.Fatal(err)
	}
	pad := strings.Repeat("A", frame)
	frames := make([][]byte, n)
	for i := range frames {
		frames[i] = fmt.Appendf(nil, `{"message_id":"q%d","command":"set","args":{"device":"x","cluster":"OnOff","patch":{"onOff":true},"pad":"%s"}}`, i, pad)
	}
	size := int64(len(frames[0]))
	// The share admits frames while they fit the budget (one at least);
	// the reader holds the next one parked.
	share := max(int64(budget)/size, 1)
	want := (share + 1) * size
	base := e.received.Load()
	release := e.br.HoldDeclarations()
	ctx, cancel := context.WithTimeout(e.ctx, time.Minute)
	defer cancel()
	var wg sync.WaitGroup
	for i := range frames {
		wg.Go(func() { _, _ = e.host.SendRaw(ctx, fmt.Sprintf("q%d", i), frames[i]) })
	}
	read := func() int64 { return e.received.Load() - base }
	waitUntil(t, 30*time.Second, func() bool { return read() >= want }, "the share and the parked frame read")
	// A reader the budget does not stop reads on: give it the time to.
	time.Sleep(500 * time.Millisecond)
	got := read()
	release()
	wg.Wait()
	if limit := int64(budget) + size + readAhead; got > limit {
		t.Fatalf("%d set requests of %d MiB waiting: the server read %d bytes, want at most %d (budget %d MiB + the parked frame + read-ahead)", n, frame>>20, got, limit, budget>>20)
	}
	t.Logf("%d set requests of %d MiB waiting: the server read %d bytes (%d frames)", n, frame>>20, got, got/size)
}

// TestResultAnsweredBehindFullShare is the bridgeapi form of
// SR-P4-conc-280's guard (decision 67): a host's result is read and
// answered while sets that wait for a running declare hold every call
// slot, or the request budget — it goes into the reader's small-frame
// lane. Before the lane it waited until a set returned, and the
// controller's command behind it timed out. (A result read after a large
// frame the reader holds parked waits behind that frame: the lane keeps
// arrival order.)
func TestResultAnsweredBehindFullShare(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts bridgeapi.Options
		pad  int
		sets int
	}{
		{"slots full", bridgeapi.Options{MaxInFlight: 2}, 0, 2},
		{"budget full", bridgeapi.Options{Conn: protocol.ConnOptions{RequestBudget: 600 << 10}}, 600 << 10, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, tc.opts)
			if _, err := e.host.Declare(e.ctx, doc(`{"devices":[{"key":"x","type":"OnOffLight"}]}`)); err != nil {
				t.Fatal(err)
			}
			release := sync.OnceFunc(e.br.HoldDeclarations())
			pad := strings.Repeat("A", tc.pad)
			ctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			defer wg.Wait()
			defer release()
			for i := range tc.sets {
				wg.Go(func() {
					_, _ = e.host.SendRaw(ctx, fmt.Sprintf("p%d", i), fmt.Appendf(nil, `{"message_id":"p%d","command":"set","args":{"device":"x","cluster":"OnOff","patch":{"onOff":true},"pad":"%s"}}`, i, pad))
				})
			}
			time.Sleep(300 * time.Millisecond)
			rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
			defer rcancel()
			_, err := e.host.SendRaw(rctx, "r", []byte(`{"message_id":"r","command":"result","args":{"correlation":12345,"ok":true}}`))
			if err == nil || !strings.Contains(err.Error(), "not pending") {
				t.Fatalf("a result behind waiting sets: %v; want its answer (not pending) at once", err)
			}
		})
	}
}
