// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric-server/internal/sealfile"
	"thingfabric.dev/go-fabric-server/protocol"
)

// TestTokenFile: --token-file is read (white space trimmed), created with
// a new random token (mode 0600) when missing, and refused when readable
// by group or others, empty, or given with --token.
func TestTokenFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "api_token")
	c, err := ParseFlags([]string{"--token-file", path}, io.Discard)
	if err != nil || c.TokenFile != path {
		t.Fatalf("--token-file: %+v %v", c.TokenFile, err)
	}
	tok, created, err := apiToken(c, true, discard())
	if err != nil || !created || len(tok) != 64 {
		t.Fatalf("created %q %v %v", tok, created, err)
	}
	fi, err := os.Stat(path)
	if err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatalf("mode %v %v", fi.Mode().Perm(), err)
	}
	again, created, err := apiToken(c, true, discard())
	if err != nil || created || again != tok {
		t.Fatalf("read back %q %v %v", again, created, err)
	}
	if _, _, err := apiToken(Config{TokenFile: filepath.Join(dir, "missing")}, false, discard()); err == nil {
		t.Fatal("a probe created a token file")
	}
	if _, _, err := apiToken(Config{Token: "token-of-the-test", TokenFile: path}, true, discard()); err == nil || !strings.Contains(err.Error(), "--token and --token-file") {
		t.Fatalf("both: %v", err)
	}
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, []byte(" \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := apiToken(Config{TokenFile: empty}, true, discard()); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty: %v", err)
	}
	if runtime.GOOS != "windows" {
		open := filepath.Join(dir, "open")
		if err := os.WriteFile(open, []byte("x\n"), 0o644); err != nil { //nolint:gosec // the test's point
			t.Fatal(err)
		}
		if _, _, err := apiToken(Config{TokenFile: open}, true, discard()); err == nil || !strings.Contains(err.Error(), "readable by group or others") {
			t.Fatalf("mode 0644: %v", err)
		}
	}
	if tok, _, err := apiToken(Config{Token: " token-of-the-flag\n"}, true, discard()); err != nil || tok != "token-of-the-flag" {
		t.Fatalf("--token: %q %v", tok, err)
	}
}

// TestRunRefusesExposure: the start rules of the listeners and the pages.
func TestRunRefusesExposure(t *testing.T) {
	// A rule that no longer refuses starts the daemon: the deadline ends
	// it, and the case fails instead of hanging.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	store := t.TempDir()
	for _, c := range []struct {
		cfg  Config
		want string
	}{
		// /bridge on a tokenless TCP listener.
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Bridge: true, StoragePath: t.TempDir()}, "--bridge on the TCP listener 127.0.0.1:0 needs --token"},
		// The pages' token mode beyond loopback.
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Web: "0.0.0.0:0", WebAdmin: true, StoragePath: t.TempDir()}, "--web-admin on --web 0.0.0.0:0 without a credential"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Web: ":0", WebAdmin: true, StoragePath: t.TempDir()}, "every client that reaches the pages"},
		// Both admin modes.
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Web: "127.0.0.1:0", WebAdmin: true, WebAdminSource: "172.30.32.2", StoragePath: t.TempDir()}, "--web-admin and --web-admin-source"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Web: "127.0.0.1:0", WebAdminUnauthenticated: true, StoragePath: t.TempDir()}, "--web-admin-unauthenticated needs --web-admin"},
		// The pages' token mode on loopback too: every local process would be their admin.
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Web: "127.0.0.1:0", WebAdmin: true, StoragePath: t.TempDir()}, "--web-admin on --web 127.0.0.1:0 without a credential"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Web: "localhost:0", WebAdmin: true, StoragePath: t.TempDir()}, "every local process"},
		// The API token as the pages' admin secret: a
		// byte go-fabric-ui's header cannot carry stops the start, the
		// token in no message — by the daemon's own check, before a store
		// opens, not by go-fabric-ui's later in serveWeb.
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Web: "127.0.0.1:0", WebAdmin: true, Token: "secret with spaces inside", StoragePath: t.TempDir()}, "--web-admin: the API token has a byte outside visible ASCII at offset 6"},
		// The seal key inside the storage directory.
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", SealKeyFile: filepath.Join(store, "seal.key"), StoragePath: store}, "inside --storage-path"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", ListenAllowedHosts: "a:1", StoragePath: t.TempDir()}, "--listen-allowed-hosts"},
	} {
		err := Run(ctx, c.cfg, io.Discard)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%+v: %v, want %q", c.cfg, err, c.want)
		}
		if c.cfg.Token != "" && strings.Contains(err.Error(), c.cfg.Token) {
			t.Fatalf("the token in the refusal: %v", err)
		}
	}
	// The override and the admitted proxy pass the rule.
	for _, c := range []Config{
		{Web: "0.0.0.0:0", WebAdmin: true, WebAdminUnauthenticated: true},
		{Web: "127.0.0.1:0", WebAdmin: true, WebAdminUnauthenticated: true},
		{Web: "[::1]:8080", WebAdmin: true, WebAdminUnauthenticated: true},
		// With an API token the pages ask for it: no
		// acceptance needed, loopback or not.
		{Web: "127.0.0.1:0", WebAdmin: true, Token: "t0k3nt0k3nt0k3nt0k3n"},
		{Web: "0.0.0.0:0", WebAdmin: true, TokenFile: "/run/secrets/api_token"},
		{Web: "0.0.0.0:0", WebAdminSource: "172.30.32.2"},
		{Web: "0.0.0.0:0"},
	} {
		if err := checkWebAdmin(c); err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	if err := checkBridgeListen(Config{Bridge: true}, mustListen(t, "unix:/run/x.sock")); err != nil {
		t.Fatalf("a Unix socket needs no token: %v", err)
	}
	if err := checkBridgeListen(Config{Bridge: true, Token: "t"}, mustListen(t, "0.0.0.0:1")); err != nil {
		t.Fatalf("a token: %v", err)
	}
}

func mustListen(t *testing.T, s string) protocol.Listen {
	t.Helper()
	l, err := protocol.ParseListen(s)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// TestAPIHostCheck: a tokenless TCP listener answers loopback names only,
// on every route, before the WebSocket upgrade; --listen-allowed-hosts adds
// names; a token or a Unix socket needs no Host check.
func TestAPIHostCheck(t *testing.T) {
	tcp := mustListen(t, "127.0.0.1:5580")
	h, err := apiHandler(Config{}, tcp, newAPISurface(nil, newBridgeRoutes()), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/ws", "/bridge", "/health", "/metrics", "/schema"} {
		r := httptest.NewRequest(http.MethodGet, "http://evil.example:5580"+path, http.NoBody)
		r.Header.Set("Origin", "http://evil.example:5580")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("rebound Host on %s: %d", path, w.Code)
		}
	}
	for _, host := range []string{"127.0.0.1:5580", "localhost:5580", "[::1]:5580"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://"+host+"/metrics", http.NoBody))
		if w.Code != http.StatusOK {
			t.Errorf("loopback Host %s: %d", host, w.Code)
		}
	}
	named, err := apiHandler(Config{ListenAllowedHosts: "ha.lan"}, tcp, newAPISurface(nil, newBridgeRoutes()), nil)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	named.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://ha.lan:5580/metrics", http.NoBody))
	if w.Code != http.StatusOK {
		t.Fatalf("listed name: %d", w.Code)
	}
	for _, c := range []struct {
		cfg    Config
		listen string
		want   int
	}{
		{Config{Token: "token-of-the-test"}, "0.0.0.0:5580", http.StatusUnauthorized},
		{Config{}, "unix:/run/x.sock", http.StatusOK},
	} {
		h, err := apiHandler(c.cfg, mustListen(t, c.listen), newAPISurface(nil, newBridgeRoutes()), nil)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://evil.example/metrics", http.NoBody))
		if w.Code != c.want {
			t.Fatalf("%s: %d, want %d", c.listen, w.Code, c.want)
		}
	}
}

// TestBridgePasscodeDrawn: without --bridge-passcode the default node's
// passcode is drawn in memory (Run writes it once the node's store
// opened), kept beside the store (0600) once written, never the public
// test passcode; the flag overrides it.
func TestBridgePasscodeDrawn(t *testing.T) {
	dir := t.TempDir()
	p, drawn, _, err := bridgePasscode(Config{StoragePath: dir}, sealfile.Keys{})
	if err != nil || !drawn || p == 0 || p == publicTestPasscode {
		t.Fatalf("drawn %d %v %v", p, drawn, err)
	}
	if _, err := os.Stat(filepath.Join(dir, bridgeCredentialsFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a drawn passcode written by the draw: %v", err)
	}
	if err := writeBridgeCredentials(dir, p, sealfile.Keys{}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, bridgeCredentialsFile))
	if err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatalf("file %v %v", fi, err)
	}
	again, drawn, _, err := bridgePasscode(Config{StoragePath: dir}, sealfile.Keys{})
	if err != nil || drawn || again != p {
		t.Fatalf("kept %d %v %v", again, drawn, err)
	}
	if over, _, _, err := bridgePasscode(Config{StoragePath: dir, BridgePasscode: 20202022}, sealfile.Keys{}); err != nil || over != 20202022 {
		t.Fatalf("override %d %v", over, err)
	}
	c, err := ParseFlags(nil, io.Discard)
	if err != nil || c.BridgePasscode != 0 {
		t.Fatalf("--bridge-passcode default %d %v", c.BridgePasscode, err)
	}
	if err := os.WriteFile(filepath.Join(dir, bridgeCredentialsFile), []byte(`{"passcode":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := bridgePasscode(Config{StoragePath: dir}, sealfile.Keys{}); err == nil {
		t.Fatal("an invalid kept passcode accepted")
	}
}

// TestStorageDir: a new storage directory is 0700; an existing one of the
// daemon's own is tightened to 0700.
func TestStorageDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix modes")
	}
	base := t.TempDir()
	fresh := filepath.Join(base, "fresh")
	if err := prepareStorage(fresh, discard()); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(fresh); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("new: %v %v", fi.Mode().Perm(), err)
	}
	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o777); err != nil { //nolint:gosec // the test's point
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o777); err != nil { //nolint:gosec // the test's point
		t.Fatal(err)
	}
	if err := prepareStorage(open, discard()); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(open); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("tightened: %v %v", fi.Mode().Perm(), err)
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareStorage(file, discard()); err == nil {
		t.Fatal("a file as storage directory")
	}
}

// TestWriteFileAtomic: the write goes through a new temporary file, so a
// symlink planted at the old fixed temporary name is not followed; the
// result is 0600.
func TestWriteFileAtomic(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, registryFile+".tmp")); err != nil {
		t.Fatal(err)
	}
	r := &nodeRegistry{dir: dir}
	if err := r.save([]registryEntry{{Key: "k", Passcode: 20202022}}, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("the planted symlink was followed: %q", b)
	}
	fi, err := os.Stat(filepath.Join(dir, registryFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi.Mode().Perm(), err)
	}
	var back registryData
	b, _ := os.ReadFile(filepath.Join(dir, registryFile))
	if err := json.Unmarshal(b, &back); err != nil || len(back.Nodes) != 1 {
		t.Fatalf("%s %v", b, err)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*.tmp-*"))
	if len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

// TestSealKeyInsideStorage: a seal key file inside the storage directory is
// refused (it would be in the same backup).
func TestSealKeyInsideStorage(t *testing.T) {
	store := t.TempDir()
	if err := checkSealKeyPlace(Config{SealKeyFile: filepath.Join(store, "sub", "k"), StoragePath: store}); err == nil {
		t.Fatal("a key inside the storage directory")
	}
	if err := checkSealKeyPlace(Config{SealKeyFile: filepath.Join(t.TempDir(), "k"), StoragePath: store}); err != nil {
		t.Fatal(err)
	}
	if err := checkSealKeyPlace(Config{SealKeyFile: store + "-keys/k", StoragePath: store}); err != nil {
		t.Fatalf("a sibling with the same prefix: %v", err)
	}
}

// TestBluetoothProxyEnvList: FABRIC_SERVER_BLUETOOTH_PROXY carries the
// list, one entry per line, so the add-on passes the keys
// outside the command line.
func TestBluetoothProxyEnvList(t *testing.T) {
	t.Setenv("FABRIC_SERVER_BLUETOOTH_PROXY", "proxy-a.local\nproxy-b.local:6054\r\n\n")
	c, err := ParseFlags(nil, io.Discard)
	if err != nil || len(c.BluetoothProxies) != 2 || c.BluetoothProxies[1].Addr != "proxy-b.local:6054" {
		t.Fatalf("%+v %v", c.BluetoothProxies, err)
	}
	// An entry with a space after the comma is one proxy with its key, as
	// one argument of --bluetooth-proxy was (esphome.ParseProxy trims).
	t.Setenv("FABRIC_SERVER_BLUETOOTH_PROXY", "proxy.local, KEY==")
	c, err = ParseFlags(nil, io.Discard)
	if err != nil || len(c.BluetoothProxies) != 1 || c.BluetoothProxies[0].Addr != "proxy.local" || c.BluetoothProxies[0].Key != "KEY==" {
		t.Fatalf("a space in an entry: %+v %v", c.BluetoothProxies, err)
	}
}

// TestTrustWarning: development trust and the test DCL each log what
// they admit, and which of the flags wins.
func TestTrustWarning(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	warnTrust(Config{Trust: "production"}, log)
	if buf.Len() != 0 {
		t.Fatalf("production warns: %s", buf.String())
	}
	warnTrust(Config{Trust: "production", EnableTestNetDCL: true}, log)
	if !strings.Contains(buf.String(), "fabricserver.trust.development") || !strings.Contains(buf.String(), "--enable-test-net-dcl wins over --trust production") {
		t.Fatalf("%s", buf.String())
	}
}

// TestServerTimeouts: an idle keep-alive connection is closed after
// IdleTimeout, and a WebSocket connection outlives ReadTimeout (the
// upgrade hijacks the connection and clears its deadlines).
func TestServerTimeouts(t *testing.T) {
	saved := serverTimeouts
	serverTimeouts = timeouts{header: time.Second, read: 200 * time.Millisecond, idle: 300 * time.Millisecond}
	t.Cleanup(func() { serverTimeouts = saved })
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			typ, b, err := c.Read(r.Context())
			if err != nil {
				return
			}
			if err := c.Write(r.Context(), typ, b); err != nil {
				return
			}
		}
	})
	srv := newHTTPServer(mux)
	if srv.IdleTimeout == 0 || srv.ReadTimeout == 0 || srv.ReadHeaderTimeout == 0 {
		t.Fatalf("%+v", srv)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET /ok HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := br.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("the idle keep-alive connection stayed open: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, wsResp, err := websocket.Dial(ctx, "ws://"+ln.Addr().String()+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	if wsResp.Body != nil {
		_ = wsResp.Body.Close()
	}
	defer ws.CloseNow()
	time.Sleep(3 * serverTimeouts.read)
	if err := ws.Write(ctx, websocket.MessageText, []byte("still")); err != nil {
		t.Fatal(err)
	}
	if _, b, err := ws.Read(ctx); err != nil || string(b) != "still" {
		t.Fatalf("the WebSocket after ReadTimeout: %q %v", b, err)
	}
}

// TestRunRefusesLiveSocketFirst: a second instance on a live socket
// refuses before it opens the controller's database (no
// fabric-server.db in a fresh storage directory).
func TestRunRefusesLiveSocketFirst(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets")
	}
	dir, err := os.MkdirTemp("", "fsl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	live, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	store := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = Run(ctx, Config{Listen: "unix:" + sock, LogLevel: "info", Controller: true, Trust: "production", StoragePath: store}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("a live socket: %v", err)
	}
	if _, err := os.Stat(filepath.Join(store, "fabric-server.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the database was opened before the refusal: %v", err)
	}
}

// TestTokenFileRace: a token file another start created between the
// read and the exclusive create is read, not an error.
func TestTokenFileRace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api_token")
	saved := createSecret
	t.Cleanup(func() { createSecret = saved })
	createSecret = func(p string, b []byte) error {
		if err := saved(p, []byte("token-of-the-other-start\n")); err != nil {
			return err
		}
		return saved(p, b)
	}
	tok, created, err := apiToken(Config{TokenFile: path}, true, discard())
	if err != nil || created || tok != "token-of-the-other-start" {
		t.Fatalf("%q %v %v", tok, created, err)
	}
}

// TestCreateSecretFileWhole: a secret file appears under its name only once it
// is whole and synced, so a power cut leaves no empty one; an existing file is
// not replaced, and no temporary file stays.
func TestCreateSecretFileWhole(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "api_token")
	saved := linkSecret
	t.Cleanup(func() { linkSecret = saved })
	linkSecret = func(from, to string) error {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the name is taken before the content is written: %v", err)
		}
		if b, err := os.ReadFile(from); err != nil || string(b) != "secret\n" {
			t.Errorf("linked %q %v", b, err)
		}
		return saved(from, to)
	}
	if err := createSecretFile(path, []byte("secret\n")); err != nil {
		t.Fatal(err)
	}
	linkSecret = saved
	if err := createSecretFile(path, []byte("other\n")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("an existing file: %v", err)
	}
	// A file system without hard links.
	linkSecret = func(from, to string) error {
		return &os.LinkError{Op: "link", Old: from, New: to, Err: errors.ErrUnsupported}
	}
	second := filepath.Join(dir, "second")
	if err := createSecretFile(second, []byte("secret\n")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, second} {
		if b, err := os.ReadFile(p); err != nil || string(b) != "secret\n" {
			t.Errorf("%s: %q %v", p, b, err)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("left in the directory: %v", entries)
	}
}

// TestBlankTokenFileDrawnAgain: a token file without a byte of content, which
// a power cut during its creation leaves, held no token anybody has: a new one
// is drawn. A probe draws none, and neither does a start through a link.
func TestBlankTokenFileDrawnAgain(t *testing.T) {
	for name, content := range map[string][]byte{"empty": nil, "zeros": make([]byte, 65)} {
		path := filepath.Join(t.TempDir(), "api_token")
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := apiToken(Config{TokenFile: path}, false, discard()); err == nil {
			t.Errorf("%s: a probe took it", name)
		}
		var logs bytes.Buffer
		tok, created, err := apiToken(Config{TokenFile: path}, true, slog.New(slog.NewTextHandler(&logs, nil)))
		if err != nil || !created || len(tok) != 64 || !strings.Contains(logs.String(), "fabricserver.token.blank") {
			t.Errorf("%s: %d characters, created %v, %v, the log: %s", name, len(tok), created, err, logs.String())
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	dir := t.TempDir()
	target, link := filepath.Join(dir, "target"), filepath.Join(dir, "api_token")
	if err := errors.Join(os.WriteFile(target, nil, 0o600), os.Symlink(target, link)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := apiToken(Config{TokenFile: link}, true, discard()); err == nil || !strings.Contains(err.Error(), "is empty") {
		t.Errorf("through a link: %v", err)
	}
}

// TestGuardErrors: the refusals of the start rules' error paths.
func TestGuardErrors(t *testing.T) {
	dir := t.TempDir()
	// A token file that is a directory cannot be read.
	if _, _, err := apiToken(Config{TokenFile: dir}, true, discard()); err == nil {
		t.Fatal("a directory as token file")
	}
	// A token file in a missing directory cannot be created.
	if _, _, err := apiToken(Config{TokenFile: filepath.Join(dir, "none", "t")}, true, discard()); err == nil || !strings.Contains(err.Error(), "--token-file") {
		t.Fatalf("missing directory: %v", err)
	}
	// A kept passcode file that is not JSON, or readable by others.
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, bridgeCredentialsFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := bridgePasscode(Config{StoragePath: bad}, sealfile.Keys{}); err == nil {
		t.Fatal("malformed kept passcode")
	}
	if runtime.GOOS != "windows" {
		open := t.TempDir()
		if err := os.WriteFile(filepath.Join(open, bridgeCredentialsFile), []byte(`{"passcode":20202022}`), 0o644); err != nil { //nolint:gosec // the test's point
			t.Fatal(err)
		}
		if _, _, _, err := bridgePasscode(Config{StoragePath: open}, sealfile.Keys{}); err == nil || !strings.Contains(err.Error(), "readable by group or others") {
			t.Fatalf("open kept passcode: %v", err)
		}
	}
	// A storage path in a missing directory that cannot be created, and
	// an atomic write into a missing directory.
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareStorage(filepath.Join(file, "sub"), discard()); err == nil {
		t.Fatal("storage under a file")
	}
	if err := writeFileAtomic(filepath.Join(dir, "none"), "x", nil); err == nil {
		t.Fatal("atomic write into a missing directory")
	}
	if err := writeBridgeCredentials(filepath.Join(dir, "none"), 20202021, sealfile.Keys{}); err == nil {
		t.Fatal("a drawn passcode written without its directory")
	}
	// A seal key path that cannot be made absolute is not reachable here;
	// a key beside the store (a sibling directory) passes.
	if inside, err := within(dir, filepath.Join(dir, "..", filepath.Base(dir)+"x", "k")); err != nil || inside {
		t.Fatalf("sibling: %v %v", inside, err)
	}
	if inside, err := within(dir, dir); err != nil || !inside {
		t.Fatalf("the directory itself: %v %v", inside, err)
	}
	// A bad --listen-allowed-hosts entry through apiHandler.
	if _, err := apiHandler(Config{ListenAllowedHosts: "a b"}, mustListen(t, "127.0.0.1:1"), newAPISurface(nil, newBridgeRoutes()), nil); err == nil {
		t.Fatal("a bad allowed host")
	}
	// The foreign-owner warning is silent for the daemon's own file.
	var buf bytes.Buffer
	if _, fi, err := readSecretFile(file); err != nil {
		t.Fatal(err)
	} else {
		warnForeignOwner(file, fi, "x", slog.New(slog.NewTextHandler(&buf, nil)))
	}
	if buf.Len() != 0 {
		t.Fatalf("own file warned: %s", buf.String())
	}
}

// TestRunRefusesStartFiles: the start's file rules reach Run's caller:
// a storage path under a file, a token file that cannot be created or
// read, a probe whose token file is missing, a kept passcode that is
// malformed.
func TestRunRefusesStartFiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	badStore := t.TempDir()
	if err := os.WriteFile(filepath.Join(badStore, bridgeCredentialsFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		cfg  Config
		want string
	}{
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", StoragePath: filepath.Join(file, "sub")}, "--storage-path"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", StoragePath: t.TempDir(), TokenFile: filepath.Join(file, "t")}, "--token-file"},
		{Config{HealthCheck: "http://127.0.0.1:1/health", TokenFile: filepath.Join(t.TempDir(), "missing")}, "--token-file"},
		{Config{Listen: "127.0.0.1:0", Token: "token-of-the-test", LogLevel: "info", Bridge: true, StoragePath: badStore}, bridgeCredentialsFile},
	} {
		if err := Run(ctx, c.cfg, io.Discard); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%+v: %v, want %q", c.cfg, err, c.want)
		}
	}
}

// TestDefaultStorageOrder: $STATE_DIRECTORY (its first entry), then
// $XDG_STATE_HOME/fabric-server, then ./data.
func TestDefaultStorageOrder(t *testing.T) {
	t.Setenv("STATE_DIRECTORY", "/var/lib/a:/var/lib/b")
	if d := defaultStorage(); d != "/var/lib/a" {
		t.Fatalf("STATE_DIRECTORY: %q", d)
	}
	t.Setenv("STATE_DIRECTORY", "")
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	if d := defaultStorage(); d != filepath.Join(state, "fabric-server") {
		t.Fatalf("XDG_STATE_HOME: %q", d)
	}
	t.Setenv("XDG_STATE_HOME", "")
	if d := defaultStorage(); d != "data" {
		t.Fatalf("fallback: %q", d)
	}
}
