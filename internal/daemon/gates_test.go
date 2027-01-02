// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	"thingfabric.dev/go-fabric-server/controllerapi"
)

// The API listener's and the pages' gates: the rule of a
// shared source address, the token's rule, and the guards
// that held.

// secretsFrom is GET /api/v1/node/status's host_secrets as seen by a
// request built from the arguments: nil when the answer is not 200 or
// carries none.
func secretsFrom(h http.Handler, url, peer string, hdr map[string]string) (int, []fabricui.HostSecret) {
	rec := serve(h, http.MethodGet, url, peer, "", hdr)
	if rec.Code != http.StatusOK {
		return rec.Code, nil
	}
	var body struct {
		HostSecrets []fabricui.HostSecret `json:"host_secrets"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body.HostSecrets
}

// stubHostAddrs makes 192.0.2.7 this host's only interface address for
// the test.
func stubHostAddrs(t *testing.T) {
	t.Helper()
	was := hostAddrs
	hostAddrs = func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("192.0.2.7")}, nil }
	t.Cleanup(func() { hostAddrs = was })
}

// TestAdminSourceShared: a --web-admin-source
// every local process shares — loopback, unspecified, an address of this
// host — would make every local process the pages' admin, and the admin
// in host mode reads the API token (Options.HostSecrets), which no
// unauthenticated peer may have over TCP. It is refused at start unless --web-admin-unauthenticated accepts
// it; the add-on's Ingress proxy (172.30.32.2) stays valid. Where a
// start would get through, the pages must not hand a local process the
// token.
func TestAdminSourceShared(t *testing.T) {
	stubHostAddrs(t)
	const token = "api-token-of-the-listener"
	api := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5580}
	for _, src := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1", "127.0.0.2", "0.0.0.0", "::", "192.0.2.7", "::ffff:192.0.2.7"} {
		c := Config{Token: token, apiAddr: api, Web: "127.0.0.1:8099", WebAdminSource: src}
		accepted := c
		accepted.WebAdminUnauthenticated = true
		if err := checkWebAdmin(accepted); err != nil {
			t.Errorf("--web-admin-source %s with --web-admin-unauthenticated: %v", src, err)
		}
		err := checkWebAdmin(c)
		if err != nil && strings.Contains(err.Error(), "--web-admin-unauthenticated") {
			continue // refused: the rule holds for this address
		}
		t.Errorf("--web-admin-source %s: %v, want a refusal naming the override", src, err)
		ops, log := testOps()
		h, err := webHandler(c, nil, nil, nil, nil, ops, log, nil)
		if err != nil {
			continue
		}
		// Any local process: no proxy, no credential, its own peer
		// address on loopback.
		peer := "127.0.0.1:43210"
		if strings.Contains(src, "::1") && !strings.Contains(src, "ffff") {
			peer = "[::1]:43210"
		}
		code, secrets := secretsFrom(h, "http://127.0.0.1:8099/api/v1/node/status", peer, map[string]string{fabricui.RequestHeader: "1"})
		for _, s := range secrets {
			if s.Value == token {
				t.Errorf("--web-admin-source %s starts, and a local process without any credential reads the API token from the pages (status %d, %q)", src, code, s.Label)
			}
		}
	}
	for _, src := range []string{"172.30.32.2", "192.0.2.8", "fe80::2"} {
		if err := checkWebAdmin(Config{Web: "0.0.0.0:8099", WebAdminSource: src, WebProxySource: src}); err != nil {
			t.Errorf("a proxy on another address, %s: %v", src, err)
		}
	}
	if err := checkWebAdmin(Config{Web: "0.0.0.0:8099", WebAdminSource: "nope"}); err == nil || !strings.Contains(err.Error(), "--web-admin-source") {
		t.Errorf("an unparsable source: %v", err)
	}
	hostAddrs = func() ([]netip.Addr, error) { return nil, errors.New("no interfaces") }
	if err := checkWebAdmin(Config{Web: "0.0.0.0:8099", WebAdminSource: "172.30.32.2"}); err == nil || !strings.Contains(err.Error(), "this host's addresses") {
		t.Errorf("a host whose addresses cannot be listed: %v", err)
	}
}

// TestProxySourceSharedRebinding: a
// --web-proxy-source every local process shares hands go-fabric-ui's host
// check to "the proxy", but every browser on the host connects from that
// address too: a page of another site whose name is rebound to 127.0.0.1
// would pass the host check under its own name, its Origin equal to its
// Host, and with the matching --web-admin-source read the API token and
// write. It is refused at start, with no override.
func TestProxySourceSharedRebinding(t *testing.T) {
	stubHostAddrs(t)
	for _, proxy := range []string{"127.0.0.1", "::1", "0.0.0.0", "192.0.2.7"} {
		for _, c := range []Config{
			{Web: "127.0.0.1:8099", WebProxySource: proxy},
			{Web: "127.0.0.1:8099", WebProxySource: proxy, WebAdminSource: proxy, WebAdminUnauthenticated: true},
			{Web: "127.0.0.1:8099", WebProxySource: proxy, WebAdmin: true, WebAdminUnauthenticated: true},
		} {
			if err := checkWebAdmin(c); err == nil || !strings.Contains(err.Error(), "--web-proxy-source") {
				t.Errorf("%+v: %v, want the proxy source refused", c, err)
			}
		}
	}
	// What the refusal prevents: the handler alone admits the rebound page.
	const token = "api-token-of-the-listener"
	api := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5580}
	c := Config{Token: token, apiAddr: api, Web: "127.0.0.1:8099", WebAdminSource: "127.0.0.1", WebProxySource: "127.0.0.1"}
	if checkWebAdmin(c) != nil {
		return
	}
	ops, log := testOps()
	h, err := webHandler(c, nil, nil, nil, nil, ops, log, nil)
	if err != nil {
		return // refused: the rule holds
	}
	rebound := map[string]string{
		fabricui.RequestHeader: "1", "Origin": "http://evil.example:8099", "Content-Type": "application/json",
	}
	code, secrets := secretsFrom(h, "http://evil.example:8099/api/v1/node/status", "127.0.0.1:50123", rebound)
	for _, s := range secrets {
		if s.Value == token {
			t.Errorf("a rebound page (Host and Origin evil.example:8099, peer 127.0.0.1) reads the API token: %d %q", code, s.Label)
		}
	}
	if rec := serve(h, http.MethodPut, "http://evil.example:8099/api/v1/operation/log/level", "127.0.0.1:50123", `{"level":"debug"}`, rebound); rec.Code == http.StatusOK {
		t.Errorf("a rebound page writes as the pages' admin: %d", rec.Code)
	}
}

// TestTokenRules: --token and FABRIC_SERVER_TOKEN are
// trimmed as --token-file is; white space only, or fewer than
// protocol.MinTokenLength bytes, stops the start before a listener opens
// on every interface.
func TestTokenRules(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for tok, want := range map[string]string{" ": "white space only", "\t\n": "white space only", "x": "fewer than 16", " 0123456789abcde ": "fewer than 16"} {
		err := Run(ctx, Config{Listen: "0.0.0.0:0", Token: tok, LogLevel: "info", StoragePath: t.TempDir()}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "--token") || !strings.Contains(err.Error(), want) {
			t.Errorf("--token %q on every interface: %v, want %q", tok, err, want)
		}
	}
	if got, _, err := apiToken(Config{Token: "\t0123456789abcdef \n"}, false, discard()); err != nil || got != "0123456789abcdef" {
		t.Fatalf("a 16-byte token in white space: %q %v", got, err)
	}
	dir := t.TempDir()
	short := filepath.Join(dir, "short")
	if err := os.WriteFile(short, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := apiToken(Config{TokenFile: short}, false, discard()); err == nil || !strings.Contains(err.Error(), "fewer than 16") {
		t.Fatalf("a one-byte token file: %v", err)
	}
}

// TestIngressSpoofedHeaders: behind the add-on's gate
// (--web-admin-source and --web-proxy-source 172.30.32.2) a LAN peer is
// refused on every route whatever it claims in X-Forwarded-For,
// X-Real-IP, Forwarded or X-Ingress-Path; only the peer address counts,
// also in its IPv4-mapped form.
func TestIngressSpoofedHeaders(t *testing.T) {
	ops, log := testOps()
	h, err := webHandler(Config{WebAdminSource: "172.30.32.2", WebProxySource: "172.30.32.2"}, nil, nil, nil, nil, ops, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	spoof := map[string]string{
		fabricui.RequestHeader: "1", "Content-Type": "application/json", "Origin": "http://homeassistant.local:8123",
		"X-Forwarded-For": "172.30.32.2", "X-Real-IP": "172.30.32.2", "Forwarded": "for=172.30.32.2;host=homeassistant.local:8123",
		"X-Ingress-Path": "/api/hassio_ingress/abc", "X-Forwarded-Host": "homeassistant.local:8123",
	}
	for _, peer := range []string{"192.168.1.9:41000", "[::ffff:192.168.1.9]:41000", "172.30.32.1:41000", "127.0.0.1:41000", "[fe80::2%eth0]:41000"} {
		for _, rt := range []struct{ method, path, body string }{
			{http.MethodGet, "/", ""},
			{http.MethodGet, "/api/v1/node/status", ""},
			{http.MethodGet, "/api/v1/operation/log", ""},
			{http.MethodGet, "/api/v1/node/stream", ""},
			{http.MethodPut, "/api/v1/operation/log/level", `{"level":"debug"}`},
		} {
			if rec := serve(h, rt.method, "http://homeassistant.local:8123"+rt.path, peer, rt.body, spoof); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s from %s with forged forwarding headers: %d", rt.method, rt.path, peer, rec.Code)
			}
		}
	}
	// Control: the proxy itself, also IPv4-mapped, is admitted.
	if rec := serve(h, http.MethodPut, "http://homeassistant.local:8123/api/v1/operation/log/level", "[::ffff:172.30.32.2]:41000", `{"level":"debug"}`, spoof); rec.Code != http.StatusOK {
		t.Fatalf("the proxy, IPv4-mapped: %d %s", rec.Code, rec.Body)
	}
}

// TestAPIHostRules: a tokenless TCP listener's Host check
// against rebinding forms — case, trailing dots, ports, IPv6 literals,
// look-alike names, an empty Host — on /ws, /bridge and /health.
func TestAPIHostRules(t *testing.T) {
	h, err := apiHandler(Config{}, mustListen(t, "127.0.0.1:5580"), newAPISurface(nil, newBridgeRoutes()), nil)
	if err != nil {
		t.Fatal(err)
	}
	refused := []string{
		"evil.example", "evil.example.", "EVIL.example:5580", "127.0.0.1.evil.example", "localhost.evil.example",
		"localhost.evil.example.", "[evil.example]:5580", "[127.0.0.1]:5580", "[localhost]", "0.0.0.0:5580", "[::]:5580",
		"192.168.1.5:5580", "[fe80::1%25lo]:5580", "", "127.1:5580", "2130706433:5580", "localhost..", "[::1.]",
	}
	for _, host := range refused {
		for _, path := range []string{"/ws", "/bridge", "/health"} {
			r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5580"+path, http.NoBody)
			r.Host = host
			r.Header.Set("Origin", "http://"+host)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Errorf("Host %q on %s: %d, want 403", host, path, w.Code)
			}
		}
	}
	for _, host := range []string{"LOCALHOST:5580", "localhost.:5580", "a.localhost", "A.LOCALHOST.", "[::1]", "[::ffff:127.0.0.1]:5580", "127.0.0.2:5580"} {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5580/health", http.NoBody)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code == http.StatusForbidden {
			t.Errorf("loopback Host %q: 403", host)
		}
	}
}

// TestTokenForms: the token's forms on a token listener —
// the header wins over the query, a wrong header with the right query is
// 401, a scheme other than Bearer falls back to the query, a second
// ?token= is not read, and every route (the status route too) needs it.
func TestTokenForms(t *testing.T) {
	const tok = "right"
	h, err := apiHandler(Config{Token: tok}, mustListen(t, "0.0.0.0:5580"), newAPISurface(nil, newBridgeRoutes()), nil)
	if err != nil {
		t.Fatal(err)
	}
	clients := 0
	for _, c := range []struct {
		query, auth string
		want        int
	}{
		{"", "", http.StatusUnauthorized},
		{"?token=right", "", http.StatusOK},
		{"", "Bearer right", http.StatusOK},
		{"", "bEaReR right", http.StatusOK},
		{"?token=right", "Bearer wrong", http.StatusUnauthorized},
		{"?token=right", "Basic cmlnaHQ6", http.StatusOK},
		{"?token=wrong&token=right", "", http.StatusUnauthorized},
		{"?token=righ", "", http.StatusUnauthorized},
		{"?token=right%00", "", http.StatusUnauthorized},
		{"", "Bearer  right", http.StatusUnauthorized},
		{"?TOKEN=right", "", http.StatusUnauthorized},
	} {
		for _, path := range []string{"/health", "/metrics", "/schema", "/ws"} {
			r := httptest.NewRequest(http.MethodGet, "http://evil.example"+path+c.query, http.NoBody)
			if c.auth != "" {
				r.Header.Set("Authorization", c.auth)
			}
			// A client of its own each time: wrong tokens are throttled per
			// address.
			clients++
			r.RemoteAddr = fmt.Sprintf("198.51.100.%d:1", clients)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			got := w.Code
			if c.want == http.StatusOK && got != http.StatusUnauthorized {
				got = http.StatusOK // past the gate; /ws without a controller is 404
			}
			if got != c.want {
				t.Errorf("%s%s with %q: %d, want %d", path, c.query, c.auth, w.Code, c.want)
			}
		}
	}
}

// TestEveryRouteBehindTheToken: every route apiRoutes registers, with both halves
// served (the controller half and two bridge halves, so /bridge and
// /bridge/{key} exist), refuses a request without the token and with a
// wrong one (query and header) before any handler sees it, and lets the
// right one past. The routes come from apiRoutes itself, so a new route
// is asked without a change here; /bridge/{key} is asked for each node's
// key and for one no node has.
func TestEveryRouteBehindTheToken(t *testing.T) {
	const tok = "right-token-of-the-test"
	api, err := controllerapi.New(controllerapi.Options{MatterVersion: matterVersion, Version: "test", GoFabricVersion: "v-test", StoragePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	srv := bridgeapi.New(bridgeapi.Options{Surface: matter16})
	routes := newBridgeRoutes(routeHalf{Key: fabricui.DefaultNodeKey, Server: srv}, routeHalf{Key: "second", Server: srv})
	h, err := apiHandler(Config{Token: tok}, mustListen(t, "0.0.0.0:5580"), newAPISurface(api, routes), nil)
	if err != nil {
		t.Fatal(err)
	}
	patterns, clients := map[string]bool{}, 0
	for _, r := range apiRoutes(newAPISurface(api, routes), "test") {
		method, path, ok := strings.Cut(r.pattern, " ")
		if !ok {
			method, path = http.MethodGet, r.pattern
		}
		patterns[path] = true
		paths := []string{path}
		if strings.Contains(path, "{key}") {
			paths = make([]string, 0, 3)
			for _, key := range []string{fabricui.DefaultNodeKey, "second", "nosuch"} {
				paths = append(paths, strings.Replace(path, "{key}", key, 1))
			}
		}
		for _, p := range paths {
			for _, c := range []struct {
				query, auth string
				want        bool // past the gate
			}{
				{"", "", false},
				{"?token=wrong", "", false},
				{"", "Bearer wrong", false},
				{"?token=" + tok, "", true},
				{"", "Bearer " + tok, true},
			} {
				r := httptest.NewRequest(method, "http://127.0.0.1:5580"+p+c.query, http.NoBody)
				// A client of its own each time: wrong tokens are throttled per
				// address.
				clients++
				r.RemoteAddr = fmt.Sprintf("198.51.100.%d:1", clients)
				if c.auth != "" {
					r.Header.Set("Authorization", c.auth)
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if past := w.Code != http.StatusUnauthorized; past != c.want {
					t.Errorf("%s %s%s with %q: %d, past the gate %v, want %v", method, p, c.query, c.auth, w.Code, past, c.want)
				}
			}
		}
	}
	// The bite line: with both halves served the table holds them, so a
	// table that lost a half is not asked by the loop above.
	for _, p := range []string{"/ws", "/ota-upload", "/ota-upload/", "/bridge", "/bridge/{key}", "/health", "/metrics", "/schema", "/schema/declaration"} {
		if !patterns[p] {
			t.Errorf("apiRoutes has no %s with both halves served", p)
		}
	}
}

// TestStartRefusalsFromEnvironment: the refusals of --bridge, of the pages'
// admin and of a weak token
// hold when the flags arrive through FABRIC_SERVER_* only, and a token
// read from FABRIC_SERVER_TOKEN_FILE is the token --bridge asks for.
func TestStartRefusalsFromEnvironment(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"FABRIC_SERVER_LISTEN": "127.0.0.1:0", "FABRIC_SERVER_BRIDGE": "true"}, "needs --token"},
		{map[string]string{"FABRIC_SERVER_LISTEN": "127.0.0.1:0", "FABRIC_SERVER_WEB": "127.0.0.1:0", "FABRIC_SERVER_WEB_ADMIN": "1"}, "without a credential"},
		{map[string]string{"FABRIC_SERVER_LISTEN": "0.0.0.0:0"}, "needs --token"},
		{map[string]string{"FABRIC_SERVER_LISTEN": "[::]:0"}, "needs --token"},
		{map[string]string{"FABRIC_SERVER_LISTEN": "", "XDG_RUNTIME_DIR": ""}, "no $XDG_RUNTIME_DIR"},
		{map[string]string{"FABRIC_SERVER_LISTEN": "127.0.0.1:0", "FABRIC_SERVER_TOKEN": "a", "FABRIC_SERVER_TOKEN_FILE": "/nonexistent/x"}, "one credential"},
	} {
		t.Run(c.want, func(t *testing.T) {
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			t.Setenv("FABRIC_SERVER_STORAGE_PATH", t.TempDir())
			t.Setenv("FABRIC_SERVER_CONTROLLER", "false")
			cfg, err := ParseFlags(nil, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			err = Run(ctx, cfg, io.Discard)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("%v: %v, want %q", c.env, err, c.want)
			}
		})
	}
}
