// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package protocol_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestDefaultListenNeedsRuntimeDir: without $XDG_RUNTIME_DIR there is no
// default socket (no fallback into a directory other users can write);
// with it, the socket is fabric-server.sock there.
func TestDefaultListenNeedsRuntimeDir(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	if _, err := protocol.ParseListen(""); err == nil || !strings.Contains(err.Error(), "XDG_RUNTIME_DIR") {
		t.Fatalf("no runtime directory: %v", err)
	}
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	l, err := protocol.ParseListen("")
	if err != nil || l.Network != "unix" || l.Address != filepath.Join(dir, "fabric-server.sock") {
		t.Fatalf("%+v %v", l, err)
	}
}

// shortSock is a socket path short enough for sun_path.
func shortSock(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "fsp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "s.sock")
}

// TestOpenUnixSocket: a live socket at the path (another instance) is
// refused, not taken over; a stale one is replaced; the socket's mode is
// 0660.
func TestOpenUnixSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets")
	}
	ctx := context.Background()
	l := protocol.Listen{Network: "unix", Address: shortSock(t)}
	first, err := l.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Open(ctx); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("a live socket taken over: %v", err)
	}
	if _, err := os.Stat(l.Address); err != nil {
		t.Fatalf("the live socket was removed: %v", err)
	}
	// A stale socket: the file stays after its listener goes.
	first.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = first.Close()
	second, err := l.Open(ctx)
	if err != nil {
		t.Fatalf("a stale socket: %v", err)
	}
	defer second.Close()
	fi, err := os.Stat(l.Address)
	if err != nil || fi.Mode().Perm() != 0o660 {
		t.Fatalf("mode %v %v", fi.Mode().Perm(), err)
	}
}

// TestCheckBound: a tokenless listener whose bound address is not
// loopback (a resolver mapping localhost elsewhere) is refused.
func TestCheckBound(t *testing.T) {
	for _, c := range []struct {
		addr  net.Addr
		token string
		ok    bool
	}{
		{&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}, "", true},
		{&net.TCPAddr{IP: net.IPv6loopback, Port: 1}, "", true},
		{&net.TCPAddr{IP: net.IPv4(192, 168, 1, 2), Port: 1}, "", false},
		{&net.TCPAddr{IP: net.IPv4zero, Port: 1}, "", false},
		{&net.TCPAddr{IP: net.IPv4(192, 168, 1, 2), Port: 1}, "t", true},
		{&net.UnixAddr{Name: "/run/x.sock", Net: "unix"}, "", true},
	} {
		if err := protocol.CheckBound(c.addr, c.token); (err == nil) != c.ok {
			t.Fatalf("%v token %q: %v", c.addr, c.token, err)
		}
	}
}

// TestBearerSchemeCaseInsensitive: the Authorization scheme is matched
// without regard to case (RFC 9110 §11.1).
func TestBearerSchemeCaseInsensitive(t *testing.T) {
	h := protocol.RequireToken("tok", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for _, a := range []string{"Bearer tok", "bearer tok", "BEARER tok"} {
		r := httptest.NewRequest(http.MethodGet, "/ws", http.NoBody)
		r.Header.Set("Authorization", a)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Fatalf("%q: %d", a, w.Code)
		}
	}
}

// TestAllowHosts: on a tokenless listener only loopback names and IP
// literals, *.localhost and the extra names pass; every other Host (a
// rebinding page's name, a LAN address) is answered 403.
func TestAllowHosts(t *testing.T) {
	h, err := protocol.AllowHosts([]string{"Fabric.Lan"}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]int{
		"127.0.0.1:5580": 204, "127.0.0.2": 204, "[::1]:5580": 204, "localhost:5580": 204, "LOCALHOST": 204,
		"localhost.:5580": 204, "x.localhost:5580": 204, "fabric.lan:5580": 204, "fabric.lan": 204,
		"evil.example:5580": 403, "192.168.1.10:5580": 403, "": 403, "localhost.evil.example": 403,
		"[::ffff:127.0.0.1]:1": 204, "127.0.0.1.nip.io": 403,
	} {
		r := httptest.NewRequest(http.MethodGet, "/health", http.NoBody)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("Host %q: %d, want %d", host, w.Code, want)
		}
	}
	for _, bad := range []string{"a:1", "http://x", "*.x", "a b", ""} {
		if _, err := protocol.AllowHosts([]string{bad}, http.NotFoundHandler()); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
}
