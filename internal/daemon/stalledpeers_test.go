// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package daemon

// SR-P1-conc-80's fix on
// a whole daemon (Run: its listener, both halves, its teardown) with two
// stalled peers — a /ws client (Home Assistant) and a /bridge client
// (go-ha2fabric) that stop reading. The unit tests of conc-80
// (TestBackpressureDoesNotBlockTheHalf) run one half behind daemon.Mux
// over httptest; this runs Run.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	fsclient "thingfabric.dev/go-fabric-server/client"
)

// floodRequests is how many requests the stalled /bridge client sends.
const floodRequests = 20000

func answersWithin(t *testing.T, name string, d time.Duration, f func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	case <-time.After(d):
		t.Fatalf("%s did not return within %s", name, d)
	}
}

// dialStalled dials path with the token, reads the server_info, sends
// start_listening and reads its answer; from then on it reads nothing.
func dialStalled(ctx context.Context, t *testing.T, url, token string) *websocket.Conn {
	t.Helper()
	h := http.Header{}
	h.Set("Authorization", "Bearer "+token)
	ws, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: h})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial %s: %v", url, err)
	}
	ws.SetReadLimit(64 << 20)
	if _, _, err := ws.Read(ctx); err != nil {
		t.Fatal(err)
	}
	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"message_id":"listen","command":"start_listening"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ws.Read(ctx); err != nil {
		t.Fatal(err)
	}
	return ws
}

// TestWholeDaemonStalledPeers: Run with both halves on a TCP listener
// with a token; a /ws client and a /bridge client stop reading while the
// /ws one is flooded with node_added (imported test nodes) and the /bridge
// one floods requests it never reads the answers of. A new /ws client, a
// /bridge refusal, GET /health and the daemon's stop stay bounded.
func TestWholeDaemonStalledPeers(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the daemon's bridge node on the host network: linux only")
	}
	if testing.Short() {
		t.Skip("about 12 s: a whole daemon, a flood and a stop with stalled peers")
	}
	const token = "stalled-peers-token"
	listen := freeTCP(t)
	base := "ws://" + listen
	cfg := Config{
		Listen: listen, Token: token, LogLevel: "info", StoragePath: t.TempDir(),
		Controller: true, Trust: "production", MatterListen: "[::1]:0",
		Bridge: true, BridgeListen: "[::1]:0", BridgePasscode: 20202021, BridgeDiscriminator: 3840,
		BridgeVendorID: 0xFFF1, BridgeProductID: 0x8001, BridgeLabel: "test", BridgeResultTimeout: time.Second,
	}
	var logged lockedBuffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, &logged) }()
	var importer *fsclient.Client
	for i := 0; ; i++ {
		dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
		c, err := fsclient.Dial(dctx, base+"/ws", fsclient.Options{Token: token, NoListen: true})
		dcancel()
		if err == nil {
			importer = c
			break
		}
		if i > 200 {
			cancel()
			t.Fatalf("dial: %v (run: %v)", err, <-done)
		}
		time.Sleep(50 * time.Millisecond)
	}
	defer func() { _ = importer.Close() }()
	rctx, rcancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer rcancel()

	stalledWS := dialStalled(rctx, t, base+"/ws", token)
	defer stalledWS.CloseNow()
	stalledBridge := dialStalled(rctx, t, base+"/bridge", token)
	defer stalledBridge.CloseNow()

	// The /bridge client declares 100 lights, then floods start_listening
	// (each answer the dump of every device) and reads none of the
	// answers.
	devs := make([]string, 0, 100)
	for i := range 100 {
		devs = append(devs, fmt.Sprintf(`{"key":"l%d","type":"OnOffLight","name":%q}`, i, strings.Repeat("n", 32)))
	}
	if err := stalledBridge.Write(rctx, websocket.MessageText, []byte(`{"message_id":"decl","command":"declare","args":{"devices":[`+strings.Join(devs, ",")+`]}}`)); err != nil {
		t.Fatal(err)
	}
	if _, b, err := stalledBridge.Read(rctx); err != nil || !strings.Contains(string(b), `"added"`) {
		t.Fatalf("declare: %.300s %v", b, err)
	}
	if err := stalledBridge.Write(rctx, websocket.MessageText, []byte(`{"message_id":"probe","command":"start_listening"}`)); err != nil {
		t.Fatal(err)
	}
	for {
		_, b, err := stalledBridge.Read(rctx)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b[:min(len(b), 64)]), `"probe"`) {
			t.Logf("one start_listening answer: %d bytes", len(b))
			break
		}
	}
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	flooded := make(chan int, 1)
	go func() {
		n := 0
		defer func() { flooded <- n }()
		for i := range floodRequests {
			msg := fmt.Sprintf(`{"message_id":"b%d","command":"start_listening"}`, i)
			wctx, wcancel := context.WithTimeout(rctx, 5*time.Second)
			err := stalledBridge.Write(wctx, websocket.MessageText, []byte(msg))
			wcancel()
			if err != nil {
				return
			}
			n++
		}
	}()
	// The /ws listener is flooded with node_added of 256 KiB test nodes
	// until its connection queues, then five more.
	dump := fmt.Sprintf(`{"data":{"node":{"node_id":1,"attributes":{"0/40/5":%q}}}}`, strings.Repeat("x", 256<<10))
	for i := range 120 {
		answersWithin(t, fmt.Sprintf("import %d", i), 10*time.Second, func() error {
			ictx, icancel := context.WithTimeout(rctx, 8*time.Second)
			defer icancel()
			return importer.Call(ictx, "import_test_node", map[string]any{"dump": dump}, nil)
		})
		if i >= 5 && strings.Contains(logged.String(), "fabricserver.ws.backpressure") && i > 40 {
			break
		}
	}
	if !strings.Contains(logged.String(), "fabricserver.ws.backpressure") {
		t.Logf("no backpressure line in the log; the /ws socket buffers took the flood")
	}

	answersWithin(t, "a new /ws client's server_info", 10*time.Second, func() error {
		cctx, ccancel := context.WithTimeout(rctx, 8*time.Second)
		defer ccancel()
		c, err := fsclient.Dial(cctx, base+"/ws", fsclient.Options{Token: token, NoListen: true})
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		var raw json.RawMessage
		// server_info, not get_nodes: the flood imported up to 120 nodes of
		// 256 KiB, and their 30 MB answer under -race on a loaded host
		// measures the encoder, not the half's liveness.
		return c.Call(cctx, "server_info", nil, &raw)
	})
	answersWithin(t, "a second /bridge client's refusal", 10*time.Second, func() error {
		cctx, ccancel := context.WithTimeout(rctx, 8*time.Second)
		defer ccancel()
		b, err := fsclient.DialBridge(cctx, base+"/bridge", fsclient.Options{Token: token})
		if err == nil {
			// The half dropped the stalled client (its cap on answers in
			// flight, SR-P2-bound-83): the slot is free again.
			t.Log("a second /bridge client was admitted: the stalled one was dropped")
			return b.Close()
		}
		if !strings.Contains(err.Error(), "one bridge client at a time") {
			return fmt.Errorf("a second /bridge client beside the stalled one: %w", err)
		}
		return nil
	})
	var metrics string
	answersWithin(t, "GET /health and /metrics", 10*time.Second, func() error {
		hc := &http.Client{Timeout: 8 * time.Second}
		for _, p := range []string{"/health", "/metrics"} {
			req, _ := http.NewRequestWithContext(rctx, http.MethodGet, "http://"+listen+p, http.NoBody)
			req.Header.Set("Authorization", "Bearer "+token)
			r, err := hc.Do(req)
			if err != nil {
				return err
			}
			b, _ := io.ReadAll(r.Body)
			_ = r.Body.Close()
			if r.StatusCode != http.StatusOK {
				return fmt.Errorf("%s: %d", p, r.StatusCode)
			}
			if p == "/metrics" {
				metrics = string(b)
			}
		}
		return nil
	})
	var sent int
	select {
	case sent = <-flooded:
	case <-time.After(60 * time.Second):
		t.Log("the /bridge flood still runs after 60 s")
	}
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	t.Logf("/bridge flood: %d start_listening sent unread; heap in use %d MiB -> %d MiB", sent, before.HeapInuse>>20, after.HeapInuse>>20)
	for _, l := range strings.Split(logged.String(), "\n") {
		if strings.Contains(l, "fabricserver.bridge.error") || strings.Contains(l, "backpressure") || strings.Contains(l, "watchdog") {
			t.Logf("log: %.300s", l)
		}
	}
	var m map[string]any
	if json.Unmarshal([]byte(metrics), &m) == nil {
		for k, v := range m {
			if strings.Contains(k, "fabricserver.") && !strings.Contains(k, "fabricserver.controller.") {
				t.Logf("metric %s = %v", k, v)
			}
		}
	}

	// The stop: the daemon's teardown with both peers still stalled
	// (SR-P1-conc-190: each half within its own 5 s, the HTTP server
	// within its own 5 s, at once).
	begin := time.Now()
	cancel()
	select {
	case err := <-done:
		t.Logf("Run returned after %v: %v", time.Since(begin).Round(time.Millisecond), err)
		if err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("Run did not return within 30 s of its stop with two stalled peers")
	}
	if d := time.Since(begin); d > 15*time.Second {
		t.Errorf("the stop took %v with two stalled peers, beyond the halves' and the HTTP server's 5 s each", d)
	}
	// The teardown's end line is the daemon's last, after
	// fabricserver.stopped and every deferred stop (the add-on's CI stop
	// step greps it).
	lines := strings.Split(strings.TrimSpace(logged.String()), "\n")
	stopped := strings.Index(logged.String(), "fabricserver.stopped")
	if last := lines[len(lines)-1]; !strings.Contains(last, "fabricserver.teardown.done") || stopped < 0 || stopped > strings.LastIndex(logged.String(), "fabricserver.teardown.done") {
		t.Errorf("the last log line is %.300q, want fabricserver.teardown.done after fabricserver.stopped", last)
	}
}
