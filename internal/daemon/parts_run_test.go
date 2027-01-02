// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/ble/esphome"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/ble"

	"thingfabric.dev/go-fabric-server/controllerapi"
)

// daemonRun is a running daemon of a test.
type daemonRun struct {
	t      *testing.T
	cfg    Config
	log    *syncBuffer
	base   string // of the API
	cancel context.CancelFunc
	done   chan error
	ended  bool
}

// quickRetries makes the pause before a retry short.
func quickRetries(t *testing.T) {
	t.Helper()
	saved := retryPause
	retryPause = func(int) time.Duration { return 20 * time.Millisecond }
	t.Cleanup(func() { retryPause = saved })
}

const testToken = "token-of-the-test"

// launchDaemon runs the daemon of c, with a token, on a free loopback port and
// a new storage directory unless c names them.
func launchDaemon(t *testing.T, c Config) *daemonRun {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the daemon's halves need mDNS: not on windows")
	}
	if c.Listen == "" {
		c.Listen = freeTCP(t)
	}
	if c.StoragePath == "" {
		c.StoragePath = t.TempDir()
	}
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	if c.Trust == "" {
		c.Trust = "production"
	}
	c.DCLOffline = true
	if c.Bridge {
		if c.BridgeListen == "" {
			c.BridgeListen = "[::1]:0"
		}
		c.BridgeDiscriminator, c.BridgeVendorID, c.BridgeProductID = 3840, 0xFFF1, 0x8001
		c.BridgeResultTimeout, c.NodeLimit = time.Second, defaultNodeLimit
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &daemonRun{t: t, cfg: c, log: &syncBuffer{}, base: "http://" + c.Listen, cancel: cancel, done: make(chan error, 1)}
	go func() { r.done <- Run(ctx, c, r.log) }()
	t.Cleanup(func() {
		if !r.ended {
			cancel()
			select {
			case <-r.done:
			case <-time.After(30 * time.Second):
				t.Error("the daemon did not stop")
			}
		}
	})
	return r
}

// startDaemon is launchDaemon, waiting for it to serve; c gets a token unless
// it is to have none ("-").
func startDaemon(t *testing.T, c Config) *daemonRun {
	t.Helper()
	switch c.Token {
	case "":
		c.Token = testToken
	case "-":
		c.Token = ""
	}
	r := launchDaemon(t, c)
	r.serving()
	return r
}

// serving waits until GET /health answers.
func (r *daemonRun) serving() {
	r.t.Helper()
	for range 600 {
		if code, _ := r.health(); code != 0 {
			return
		}
		select {
		case err := <-r.done:
			r.ended = true
			r.t.Fatalf("Run ended: %v\n%s", err, r.log.String())
		case <-time.After(50 * time.Millisecond):
		}
	}
	r.t.Fatalf("not serving:\n%s", r.log.String())
}

// get is the status and body of an API route; 0 without an answer.
func (r *daemonRun) get(path string) (code int, body string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.base+path, http.NoBody)
	if err != nil {
		r.t.Fatal(err)
	}
	if r.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+r.cfg.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, ""
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// healthAnswer is GET /health.
type healthAnswer struct {
	Healthy bool   `json:"healthy"`
	Status  string `json:"status"`
	Missing []struct {
		Part, State, Reason string
	} `json:"missing"`
}

func (r *daemonRun) health() (int, healthAnswer) {
	code, body := r.get("/health")
	var h healthAnswer
	if code != 0 {
		if err := json.Unmarshal([]byte(body), &h); err != nil {
			r.t.Fatalf("/health %d %q: %v", code, body, err)
		}
	}
	return code, h
}

// part is the part id of /health's missing ones; a zero one when it serves.
func (r *daemonRun) part(id string) (p struct {
	State  partState
	Reason string
},
) {
	_, h := r.health()
	for _, m := range h.Missing {
		if m.Part == id {
			p.State, p.Reason = partState(m.State), m.Reason
		}
	}
	return p
}

// stop ends the daemon and returns Run's error.
func (r *daemonRun) stop() error {
	r.t.Helper()
	r.cancel()
	return r.end()
}

func (r *daemonRun) end() error {
	r.t.Helper()
	select {
	case err := <-r.done:
		r.ended = true
		return err
	case <-time.After(70 * time.Second):
		r.t.Fatalf("the daemon did not end:\n%s", r.log.String())
		return nil
	}
}

// TestProxyOffAtStart: a Bluetooth proxy that does not answer costs the
// pairing over Bluetooth and nothing else, and is taken once it answers.
func TestProxyOffAtStart(t *testing.T) {
	quickRetries(t)
	var on atomic.Bool
	fake := &fakeCentral{}
	saved := newProxyCentral
	t.Cleanup(func() { newProxyCentral = saved })
	newProxyCentral = func(context.Context, []esphome.Proxy, esphome.Options) (ble.Central, error) {
		if !on.Load() {
			return nil, errors.New("esphome: 127.0.0.1:6053: no answer")
		}
		return fake, nil
	}
	web := freeTCP(t)
	r := startDaemon(t, Config{Controller: true, BluetoothProxies: []esphome.Proxy{{Addr: "127.0.0.1:6053"}}, Web: web})
	code, h := r.health()
	if code != http.StatusOK || !h.Healthy || h.Status != healthDegraded {
		t.Fatalf("/health with the proxy off: %d %+v", code, h)
	}
	if p := r.part(partBluetooth); p.State != partRetrying || !strings.Contains(p.Reason, "commissioning over Bluetooth is off") {
		t.Fatalf("the part: %+v", p)
	}
	on.Store(true)
	eventually(t, "the proxy taken", func() bool { _, h := r.health(); return h.Status == healthOK })
	if n := strings.Count(r.log.String(), "fabricserver.part.retrying"); n != 1 {
		t.Errorf("the same reason was logged %d times", n)
	}
	if !strings.Contains(r.log.String(), "fabricserver.part.recovered") {
		t.Error("the recovery is not in the log")
	}
}

// TestBusyPortAtStart: the API's port is waited for.
func TestBusyPortAtStart(t *testing.T) {
	quickRetries(t)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := launchDaemon(t, Config{Controller: true, Token: testToken, Listen: ln.Addr().String()})
	eventually(t, "the wait in the log", func() bool { return strings.Contains(r.log.String(), "fabricserver.start.waiting") })
	_ = ln.Close()
	r.serving()
}

// TestStopWhileWaiting: a daemon that waits for its port ends at once.
func TestStopWhileWaiting(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	r := launchDaemon(t, Config{Token: testToken, Listen: ln.Addr().String()})
	eventually(t, "the wait in the log", func() bool { return strings.Contains(r.log.String(), "fabricserver.start.waiting") })
	begin := time.Now()
	if err := r.stop(); err != nil || time.Since(begin) > 5*time.Second {
		t.Fatalf("the stop: %v after %v", err, time.Since(begin))
	}
}

// TestInterfaceAbsentAtStart: a --primary-interface the host does not have yet
// keeps the controller waiting, and /health says that nothing serves.
func TestInterfaceAbsentAtStart(t *testing.T) {
	quickRetries(t)
	r := startDaemon(t, Config{Controller: true, PrimaryInterface: "no-such-if0"})
	if code, h := r.health(); code != http.StatusServiceUnavailable || h.Status != healthUnavailable {
		t.Fatalf("/health: %d %+v", code, h)
	}
	if p := r.part(partController); p.State != partRetrying || !strings.Contains(p.Reason, `no interface "no-such-if0"`) {
		t.Fatalf("the controller: %+v", p)
	}
	if code, _ := r.get("/ws"); code != http.StatusServiceUnavailable {
		t.Fatalf("/ws: %d", code)
	}
	if err := r.stop(); err != nil {
		t.Fatal(err)
	}
}

// TestBridgeWithoutTokenLeavesTheController: --bridge on a TCP listener
// without a token keeps /bridge closed, and the controller serves.
func TestBridgeWithoutTokenLeavesTheController(t *testing.T) {
	r := startDaemon(t, Config{Controller: true, Bridge: true, Token: "-"})
	code, h := r.health()
	if code != http.StatusOK || h.Status != healthDegraded {
		t.Fatalf("/health: %d %+v", code, h)
	}
	if p := r.part(partBridge); p.State != partFailed || !strings.Contains(p.Reason, "needs --token") {
		t.Fatalf("the bridge: %+v", p)
	}
	if code, _ := r.get("/bridge"); code != http.StatusServiceUnavailable {
		t.Fatalf("/bridge without a token: %d", code)
	}
	if !strings.Contains(r.log.String(), "level=ERROR msg=fabricserver.part.failed") {
		t.Fatalf("no error in the log:\n%s", r.log.String())
	}
}

// TestDamagedBridgeFilesLeaveTheController: a damaged file of the bridge half
// costs what hangs on it, stays as it is, and the controller serves.
func TestDamagedBridgeFilesLeaveTheController(t *testing.T) {
	for _, c := range []struct{ file, content, part string }{
		{primaryStore, strings.Repeat("no database ", 400), partBridge},
		{registryFile, `{"nodes":[{"key":"ki`, partRegistry},
		{registryFile, ``, partRegistry},
		{bridgeCredentialsFile, ``, partBridge},
	} {
		t.Run(c.file+"/"+c.part, func(t *testing.T) {
			if c.part == partRegistry && runtime.GOOS != "linux" {
				t.Skip("the daemon's bridge node on the host network: linux only")
			}
			dir := t.TempDir()
			path := filepath.Join(dir, c.file)
			if err := os.WriteFile(path, []byte(c.content), 0o600); err != nil {
				t.Fatal(err)
			}
			r := startDaemon(t, Config{Controller: true, Bridge: true, StoragePath: dir})
			if code, h := r.health(); code != http.StatusOK || h.Status != healthDegraded {
				t.Fatalf("/health: %d %+v", code, h)
			}
			if p := r.part(c.part); p.State != partFailed || p.Reason == "" {
				t.Fatalf("%s: %+v", c.part, p)
			}
			if strings.Contains(strings.ToLower(r.log.String()), "erase the node") {
				t.Error("the log advises an erase")
			}
			if err := r.stop(); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != c.content {
				t.Fatalf("the file was changed: %q %v", b, err)
			}
		})
	}
}

// TestDamagedControllerLeavesTheBridge is the other direction.
func TestDamagedControllerLeavesTheBridge(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the daemon's bridge node on the host network: linux only")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, controllerStore), []byte(strings.Repeat("no database ", 400)), 0o600); err != nil {
		t.Fatal(err)
	}
	r := startDaemon(t, Config{Controller: true, Bridge: true, StoragePath: dir})
	if p := r.part(partController); p.State != partFailed {
		t.Fatalf("the controller: %+v", p)
	}
	if p := r.part(partBridge); p.State != "" {
		t.Fatalf("the bridge: %+v", p)
	}
	if code, h := r.health(); code != http.StatusOK || h.Status != healthDegraded {
		t.Fatalf("/health: %d %+v", code, h)
	}
}

// TestNothingCanStart: when no half that was asked for can start, the daemon
// ends with every reason.
func TestNothingCanStart(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{controllerStore, primaryStore} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Repeat("no database ", 400)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := launchDaemon(t, Config{Controller: true, Bridge: true, Token: testToken, StoragePath: dir})
	if err := r.end(); err == nil || !strings.Contains(err.Error(), "controller: ") || !strings.Contains(err.Error(), "bridge node: ") {
		t.Fatalf("Run: %q", err)
	}
}

// TestImageStoreThatDoesNotOpen: the controller serves without the updates.
func TestImageStoreThatDoesNotOpen(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, otaDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := startDaemon(t, Config{Controller: true, StoragePath: dir})
	if code, h := r.health(); code != http.StatusOK || h.Status != healthDegraded {
		t.Fatalf("/health: %d %+v", code, h)
	}
	if p := r.part(partOTA); p.State != partFailed || !strings.Contains(p.Reason, "without updates") {
		t.Fatalf("the image store: %+v", p)
	}
}

// TestMissingDatabase: a database missing or empty beside other data of the
// installation is told, in the log, on the status page and in the server's
// report; with --require-existing-store it ends the start, with nothing
// created.
func TestMissingDatabase(t *testing.T) {
	for name, empty := range map[string]bool{"missing": false, "empty": true} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, controllerapi.SettingsFile), []byte(`{"fabric_label":"Haus"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if empty {
				if err := os.WriteFile(filepath.Join(dir, controllerStore), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := launchDaemon(t, Config{Controller: true, Token: testToken, StoragePath: dir, RequireExistingStore: true})
			if err := r.end(); err == nil || !strings.Contains(err.Error(), "--require-existing-store") || !strings.Contains(err.Error(), controllerStore) {
				t.Fatalf("with --require-existing-store: %v", err)
			}
			if fi, err := os.Stat(filepath.Join(dir, controllerStore)); empty != (err == nil) || empty && fi.Size() != 0 {
				t.Fatalf("the refused start left %v %v", fi, err)
			}
			r = startDaemon(t, Config{Controller: true, StoragePath: dir})
			if !strings.Contains(r.log.String(), "level=WARN msg=fabricserver.store.missing") {
				t.Fatalf("no warning:\n%s", r.log.String())
			}
			if !strings.Contains(r.log.String(), "code="+serverCodeStore) {
				t.Fatalf("no report cut:\n%s", r.log.String())
			}
			if err := r.stop(); err != nil {
				t.Fatal(err)
			}
			// The database it made is there from now on.
			r = startDaemon(t, Config{Controller: true, StoragePath: dir, RequireExistingStore: true})
			if strings.Contains(r.log.String(), "fabricserver.store.missing") {
				t.Fatal("a warning with the database there")
			}
		})
	}
	// A first start has nothing to compare with.
	r := startDaemon(t, Config{Controller: true})
	if strings.Contains(r.log.String(), "fabricserver.store.missing") {
		t.Fatal("a warning on a first start")
	}
}

// TestPagesFollow: the pages' listener that ends while it serves is opened
// again, and one whose port is busy at the start is opened once it is free.
func TestPagesFollow(t *testing.T) {
	quickRetries(t)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	web := ln.Addr().String()
	var first atomic.Bool
	saved := servePages
	t.Cleanup(func() { servePages = saved })
	servePages = func(srv *http.Server, l net.Listener) error {
		if first.CompareAndSwap(false, true) {
			return errors.New("accept: the listener failed")
		}
		return saved(srv, l)
	}
	r := startDaemon(t, Config{Web: web})
	if p := r.part(partPages); p.State != partRetrying {
		t.Fatalf("the pages with their port taken: %+v", p)
	}
	_ = ln.Close()
	eventually(t, "the pages served", func() bool {
		resp, err := http.Get("http://" + web + "/") //nolint:noctx // a test
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return r.part(partPages).State == ""
	})
	if !first.Load() || !strings.Contains(r.log.String(), "the listener ended") {
		t.Fatalf("the failed listener is not in the log:\n%s", r.log.String())
	}
	if err := r.stop(); err != nil {
		t.Fatal(err)
	}
}

// TestBackupSocketFollows: a backup socket whose path is taken at the start is
// opened once the path is free.
func TestBackupSocketFollows(t *testing.T) {
	quickRetries(t)
	dir, err := os.MkdirTemp("", "fsb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "backup.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := startDaemon(t, Config{Controller: true, BackupSocket: sock})
	if p := r.part(partBackup); p.State != partRetrying {
		t.Fatalf("the socket with its path taken: %+v", p)
	}
	if err := os.Remove(sock); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the socket open", func() bool { return r.part(partBackup).State == "" })
	if err := Run(t.Context(), Config{Backup: backupSnapshot, BackupSocket: sock}, io.Discard); err != nil {
		t.Fatal(err)
	}
}

// hangingCentral is a central whose Close does not return.
type hangingCentral struct {
	fakeCentral
	hang chan struct{}
}

func (c *hangingCentral) Close() error { <-c.hang; return nil }

// TestStopHasOneDeadline: a close that never returns is left behind at the
// stop's deadline, and the stores still close and have their snapshots' turn.
func TestStopHasOneDeadline(t *testing.T) {
	savedStop, savedLast := stopBudget, lastReserve
	t.Cleanup(func() { stopBudget, lastReserve = savedStop, savedLast })
	stopBudget, lastReserve = 11*time.Second, 3*time.Second
	c := &hangingCentral{hang: make(chan struct{})}
	t.Cleanup(func() { close(c.hang) })
	stubCentral(t, c, nil)
	dir := t.TempDir()
	r := startDaemon(t, Config{Controller: true, BluetoothAdapter: "0", StoragePath: dir, SnapshotOnStop: true})
	begin := time.Now()
	if err := r.stop(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(begin); took > stopBudget-time.Second {
		t.Fatalf("the stop took %v", took)
	}
	// The database closed, so its lock is free, and the snapshots had their
	// turn. Whether one was written is not this test's: a write the stop cut
	// off can leave the write-ahead log beside the closed database, and such a
	// store is not copied (copyClosedStore).
	db, err := controller.OpenDB(filepath.Join(dir, controllerStore))
	if err != nil {
		t.Fatalf("the database is still held: %v\n%s", err, r.log.String())
	}
	_ = db.Close()
	if !strings.Contains(r.log.String(), "fabricserver.backup.stop_snapshot") {
		t.Fatalf("the snapshots had no turn:\n%s", r.log.String())
	}
	lines := strings.Split(strings.TrimSpace(r.log.String()), "\n")
	if last := lines[len(lines)-1]; !strings.Contains(last, "fabricserver.teardown.done") {
		t.Fatalf("the last line: %s", last)
	}
	if !strings.Contains(r.log.String(), "left behind") {
		t.Fatalf("the close left behind is not in the log:\n%s", r.log.String())
	}
}

// TestHealthCheckFollowsTheListener: --health-check listen asks the address of
// --listen, whatever it is.
func TestHealthCheckFollowsTheListener(t *testing.T) {
	dir, err := os.MkdirTemp("", "fsh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	_, port, err := net.SplitHostPort(freeTCP(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, listen := range []string{freeTCP(t), "0.0.0.0:" + port, "unix:" + filepath.Join(dir, "api.sock")} {
		ctx, cancel := context.WithCancel(context.Background())
		cfg := Config{Listen: listen, Token: testToken, LogLevel: "info", Trust: "production", Controller: true, DCLOffline: true, StoragePath: t.TempDir()}
		ready, done := make(chan struct{}), make(chan error, 1)
		cfg.Ready = func(net.Addr) { close(ready) }
		probe := Config{HealthCheck: "listen", Listen: listen, Token: testToken}
		if err := Run(ctx, probe, io.Discard); err == nil {
			t.Errorf("%s: healthy before the daemon runs", listen)
		}
		go func() { done <- Run(ctx, cfg, io.Discard) }()
		select {
		case <-ready:
		case err := <-done:
			t.Fatalf("%s: %v", listen, err)
		}
		if err := Run(ctx, probe, io.Discard); err != nil {
			t.Errorf("%s: %v", listen, err)
		}
		probe.Token = "another"
		if err := Run(ctx, probe, io.Discard); err == nil {
			t.Errorf("%s: healthy with a wrong token", listen)
		}
		cancel()
		<-done
	}
}

// TestRegistryNodesFollow: a registry node whose port the default node takes,
// or whose port is busy, costs that node alone; the busy one starts once the
// port is free.
func TestRegistryNodesFollow(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the daemon's bridge node on the host network: linux only")
	}
	quickRetries(t)
	busy, err := (&net.ListenConfig{}).ListenPacket(t.Context(), "udp", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	nodes := registryData{Nodes: []registryEntry{
		{Key: "same", Label: "Same", Listen: "[::1]:0", Discriminator: 3840, Passcode: 20202022},
		{Key: "busy", Label: "Busy", Listen: busy.LocalAddr().String(), Discriminator: 11, Passcode: 20202023},
	}}
	b, err := json.Marshal(nodes)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, registryFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	r := startDaemon(t, Config{Bridge: true, StoragePath: dir})
	if p := r.part(partBridge); p.State != "" {
		t.Fatalf("the default node: %+v", p)
	}
	if p := r.part(nodePart("same")); p.State != partFailed || !strings.Contains(p.Reason, "default node's") {
		t.Fatalf("the clash: %+v", p)
	}
	if p := r.part(nodePart("busy")); p.State != partRetrying {
		t.Fatalf("the busy port: %+v", p)
	}
	if code, _ := r.get("/bridge/busy"); code != http.StatusServiceUnavailable {
		t.Fatalf("/bridge/busy: %d", code)
	}
	_ = busy.Close()
	eventually(t, "the node with the busy port", func() bool { return r.part(nodePart("busy")).State == "" })
	if code, _ := r.get("/bridge/busy"); code == http.StatusServiceUnavailable {
		t.Fatalf("/bridge/busy once it runs: %d", code)
	}
}

// TestRotationOverAnUpdate: a database an older release sealed, without the
// schema the reseal needs, is rotated in the same start that updates it, and one
// that was rotated before, with the previous key still given, starts.
func TestRotationOverAnUpdate(t *testing.T) {
	for _, rotated := range []bool{false, true} {
		t.Run(fmt.Sprintf("rotated before %v", rotated), func(t *testing.T) {
			dir := t.TempDir()
			oldKey, newKey := writeKeyFile(t, 1), writeKeyFile(t, 2)
			c := Config{Controller: true, StoragePath: dir, SealKeyFile: oldKey}
			if rotated {
				c.SealKeyFile = newKey
			}
			if err := startDaemon(t, c).stop(); err != nil {
				t.Fatal(err)
			}
			dropSchemaV4(t, filepath.Join(dir, controllerStore))
			c.SealKeyFile, c.SealKeyPreviousFile, c.SealKeyPreviousRemove = newKey, oldKey, true
			r := startDaemon(t, c)
			if code, h := r.health(); code != http.StatusOK || h.Status != healthOK {
				t.Fatalf("/health: %d %+v\n%s", code, h, r.log.String())
			}
			if err := r.stop(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(oldKey); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the previous key after the rotation: %v", err)
			}
			c.SealKeyPreviousFile, c.SealKeyPreviousRemove = "", false
			if code, _ := startDaemon(t, c).health(); code != http.StatusOK {
				t.Fatalf("under the new key alone: %d", code)
			}
		})
	}
}

// dropSchemaV4 takes away again what go-fabric's registry schema v4 added
// (controller/client/sqlstore/migrations/v4.up.sql at v0.52.0).
func dropSchemaV4(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DROP TABLE matter_client_entries`, `DELETE FROM matter_client_metadata WHERE key = 'sqlstore.entries_moved'`} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestInterruptedDeletionFinished: a node whose deletion the daemon did not
// survive does not come back.
func TestInterruptedDeletionFinished(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the daemon's bridge node on the host network: linux only")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, registryFile), []byte(`{"nodes":[{"key":"old","label":"Old","listen":"[::1]:0","discriminator":11,"passcode":20202022,"deleting":true},{"key":"kept","label":"Kept","listen":"[::1]:0","discriminator":12,"passcode":20202022}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, registryStore("old")), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := startDaemon(t, Config{Bridge: true, StoragePath: dir})
	if code, _ := r.get("/bridge/old"); code != http.StatusNotFound {
		t.Fatalf("/bridge/old: %d", code)
	}
	if code, _ := r.get("/bridge/kept"); code == http.StatusNotFound {
		t.Fatal("the other node is gone")
	}
	if err := r.stop(); err != nil {
		t.Fatal(err)
	}
	if stores, err := storeFiles(dir); err != nil || slices.Contains(stores, registryStore("old")) {
		t.Fatalf("the stores: %v %v", stores, err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, registryFile)); err != nil || strings.Contains(string(b), `"old"`) {
		t.Fatalf("nodes.json: %s %v", b, err)
	}
}

// TestLabelSurvivesTheSettingsFile: server.json gone beside the controller's
// database, the fabric keeps its label and the file gets it back.
func TestLabelSurvivesTheSettingsFile(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, controllerapi.SettingsFile)
	if err := os.WriteFile(settings, []byte(`{"fabric_label":"Haus"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := Config{Controller: true, StoragePath: dir}
	if err := startDaemon(t, c).stop(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	r := startDaemon(t, c)
	if err := r.stop(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(settings); err != nil || !strings.Contains(string(b), `"Haus"`) {
		t.Fatalf("server.json: %s %v\n%s", b, err, r.log.String())
	}
}
