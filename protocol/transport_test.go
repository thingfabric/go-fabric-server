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

// TestDefaultListenRefusesSharedRuntimeDir (SR-P2-auth-04): the default
// socket goes into $XDG_RUNTIME_DIR only when that directory is the
// daemon user's own: one every local user may write (an inherited or
// misset variable, /tmp) is refused as auth-33 refused /tmp, and so is a
// symlink to a directory.
func TestDefaultListenRefusesSharedRuntimeDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no modes")
	}
	base := t.TempDir()
	shared := filepath.Join(base, "shared")
	if err := os.Mkdir(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o1777); err != nil { //nolint:gosec // the shared directory under test
		t.Fatal(err)
	}
	private := filepath.Join(base, "private")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(private, link); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{shared: "every local user may write it", link: "not a directory", filepath.Join(base, "missing"): "no such file"} {
		t.Setenv("XDG_RUNTIME_DIR", dir)
		if l, err := protocol.DefaultListen(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("$XDG_RUNTIME_DIR %s: %v %v, want %q", dir, l, err, want)
		}
	}
	t.Setenv("XDG_RUNTIME_DIR", private)
	if l, err := protocol.DefaultListen(); err != nil || l.Address != filepath.Join(private, "fabric-server.sock") {
		t.Fatalf("the daemon user's own directory: %v %v", l, err)
	}
}

// TestCheckToken (SR-P2-auth-03): a token has no surrounding white space
// and at least MinTokenLength bytes; the daemon trims --token and
// --token-file before the rule (internal/daemon TestTokenRules).
func TestCheckToken(t *testing.T) {
	for _, tok := range []string{"", " ", "\t", "x", "0123456789abcde", " 0123456789abcdef", "0123456789abcdef\n"} {
		if protocol.CheckToken(tok) == nil {
			t.Errorf("token %q passes", tok)
		}
	}
	if err := protocol.CheckToken("0123456789abcdef"); err != nil {
		t.Fatalf("16 bytes: %v", err)
	}
	// The one rule at the one place: CheckListen applies it to a token on
	// every listener (the red TestP2X1TokenAsGiven: " ", "\t", "x" on every
	// interface).
	for _, addr := range []string{"0.0.0.0:5580", "127.0.0.1:5580", "unix:/run/x.sock"} {
		l, err := protocol.ParseListen(addr)
		if err != nil {
			t.Fatal(err)
		}
		for _, tok := range []string{" ", "\t", "x"} {
			if protocol.CheckListen(l, tok) == nil {
				t.Errorf("CheckListen %s with the token %q passes", addr, tok)
			}
		}
		if err := protocol.CheckListen(l, "0123456789abcdef"); err != nil {
			t.Errorf("CheckListen %s with a 16-byte token: %v", addr, err)
		}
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
		"[::ffff:127.0.0.1]:1": 204, "127.0.0.1.nip.io": 403, "[::1]": 204,
		"[::1": 403, "::1]": 403, "[[::1]]:1": 403, "[localhost]:80": 403, "[fabric.lan]": 403,
		"[127.0.0.1]:5580": 403, "[::1%25lo]:5580": 204, "[::1.]": 403,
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

// FuzzAllowHosts holds the Host check of a tokenless listener against an
// attacker-chosen Host header (SR-P1-test-13, decision 14): a Host that is
// served names, once its port, brackets and one trailing dot are gone and
// its case folded, a loopback IP literal, "localhost", a name under
// ".localhost" or the one listed name — never a rebinding page's name or a
// LAN address.
func FuzzAllowHosts(f *testing.F) {
	for _, s := range []string{
		"127.0.0.1:5580", "[::1]:5580", "localhost", "x.localhost:1", "fabric.lan", "FABRIC.LAN.:80",
		"evil.example", "localhost.evil.example", "127.0.0.1.nip.io", "192.168.1.10", "[::ffff:127.0.0.1]:1",
		"", ":", "[]", "[localhost]", "localhost:", "fabric.lan:abc", "%31%32%37.0.0.1", "0x7f.0.0.1", "127.1",
		// The first hit: an unbalanced bracket was trimmed into ::1.
		"[::1", "::1]", "[[::1]]", "[localhost]:80",
		// The second: a zoned loopback literal is loopback.
		"[::1%00000]", "[fe80::1%eth0]:80",
		// The third: brackets around an IPv4 literal.
		"[127.0.0.0]:", "[127.0.0.1]",
		// The fourth: a trailing dot inside the brackets.
		"[::1.]", "[::1.]:5580",
	} {
		f.Add(s)
	}
	h, err := protocol.AllowHosts([]string{"fabric.lan"}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, host string) {
		r := httptest.NewRequest(http.MethodGet, "/health", http.NoBody)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			return
		}
		name := host
		if strings.HasPrefix(name, "[") {
			j := strings.LastIndex(name, "]")
			if j < 0 {
				t.Fatalf("Host %q served: an unbalanced bracket", host)
			}
			// The port is not judged (net.SplitHostPort takes any text):
			// only what names the host is.
			if port := name[j+1:]; port != "" && port[0] != ':' {
				t.Fatalf("Host %q served: %q after the bracket", host, port)
			}
			name = name[1:j]
			if ip := net.ParseIP(strings.SplitN(name, "%", 2)[0]); ip == nil || ip.To4() != nil && !strings.Contains(name, ":") {
				t.Fatalf("Host %q served: brackets around %q, no IPv6 literal", host, name)
			}
		} else if i := strings.LastIndexByte(name, ':'); i >= 0 && strings.Count(name, ":") == 1 {
			name = name[:i]
		}
		name = strings.TrimSuffix(strings.ToLower(name), ".")
		// An IPv6 zone ("::1%eth0", RFC 6874's form) names the same address.
		if i := strings.IndexByte(name, '%'); i >= 0 && strings.Contains(name[:i], ":") {
			name = name[:i]
		}
		if ip := net.ParseIP(name); ip != nil {
			if !ip.IsLoopback() {
				t.Fatalf("Host %q served: %s is no loopback address", host, ip)
			}
			return
		}
		if name != "localhost" && !strings.HasSuffix(name, ".localhost") && name != "fabric.lan" {
			t.Fatalf("Host %q served as %q: neither loopback, localhost nor the listed name", host, name)
		}
	})
}
