// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
)

// testOps is the Operation page over a fresh log ring.
func testOps() (operations, *slog.Logger) {
	log, ring := newLogger(io.Discard, new(slog.LevelVar))
	return operations{ring: ring, started: time.Now()}, log
}

// serve answers one request built by the arguments; peer is its
// RemoteAddr, hdr its headers.
func serve(h http.Handler, method, url, peer, body string, hdr map[string]string) *httptest.ResponseRecorder {
	var rd io.Reader = http.NoBody
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, url, rd)
	if peer != "" {
		req.RemoteAddr = peer
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestWebHosts: a DNS name in the Host is refused 403 host_not_allowed
// unless --web-allowed-hosts lists it; an entry with a port stops the
// start, naming the flag.
func TestWebHosts(t *testing.T) {
	const url = "http://fabric.example/api/v1/node/status"
	h, err := webHandler(Config{}, nil, nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec := serve(h, http.MethodGet, url, "", "", nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "host_not_allowed") {
		t.Fatalf("an unlisted name: %d %s", rec.Code, rec.Body)
	}
	listed, err := webHandler(Config{WebAllowedHosts: " fabric.example , other.example"}, nil, nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec := serve(listed, http.MethodGet, url, "", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("a listed name: %d %s", rec.Code, rec.Body)
	}
	if _, err := webHandler(Config{WebAllowedHosts: "fabric.example:8080"}, nil, nil, nil, nil, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "--web-allowed-hosts") {
		t.Fatalf("an entry with a port: %v", err)
	}
	// The API serves without the pages, which say why nowhere but there.
	r := startDaemon(t, Config{Web: freeTCP(t), WebAllowedHosts: "fabric.example:8080"})
	if p := r.part(partPages); p.State != partFailed || !strings.Contains(p.Reason, "--web-allowed-hosts") {
		t.Fatalf("Run with an entry with a port: %+v", p)
	}
}

// TestWebRights: without --web-admin and --web-admin-source the pages
// show the status (an open route) and refuse an admin-only read 403
// forbidden. The admin source alone keeps the host check: a DNS Host is
// 403 host_not_allowed. Behind the Ingress — the peer the admin source
// and the proxy source, the browser's Host and Origin forwarded
// unchanged, the client's header — an admin write passes; another peer
// is refused.
func TestWebRights(t *testing.T) {
	ops, log := testOps()
	h, err := webHandler(Config{}, nil, nil, nil, nil, ops, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	ui := map[string]string{fabricui.RequestHeader: "1"}
	if rec := serve(h, http.MethodGet, "http://127.0.0.1/api/v1/node/status", "", "", ui); rec.Code != http.StatusOK {
		t.Fatalf("status without admin flags: %d %s", rec.Code, rec.Body)
	}
	if rec := serve(h, http.MethodGet, "http://127.0.0.1/api/v1/operation/log", "", "", ui); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"forbidden"`) {
		t.Fatalf("an admin-only read without admin flags: %d %s", rec.Code, rec.Body)
	}

	ingress := map[string]string{
		fabricui.RequestHeader: "1", "Content-Type": "application/json", "Origin": "https://homeassistant.local:8123",
	}
	const write = "http://homeassistant.local:8123/api/v1/operation/log/level"
	// The admin source alone keeps go-fabric-ui's host check.
	src, err := webHandler(Config{WebAdminSource: "172.30.32.2"}, nil, nil, nil, nil, ops, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec := serve(src, http.MethodPut, write, "172.30.32.2:41000", `{"level":"debug"}`, ingress); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "host_not_allowed") {
		t.Fatalf("the admin source without --web-proxy-source: %d %s", rec.Code, rec.Body)
	}
	if _, err := webHandler(Config{WebProxySource: "nope"}, nil, nil, nil, nil, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "--web-proxy-source") {
		t.Fatalf("a malformed proxy source: %v", err)
	}
	// The add-on's shape: the proxy is the admin source and the proxy.
	ing, err := webHandler(Config{WebAdminSource: "172.30.32.2", WebProxySource: "172.30.32.2"}, nil, nil, nil, nil, ops, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec := serve(ing, http.MethodPut, write, "172.30.32.2:41000", `{"level":"debug"}`, ingress); rec.Code != http.StatusOK {
		t.Fatalf("the Ingress's admin write: %d %s", rec.Code, rec.Body)
	}
	if ops.LogLevel() != slog.LevelDebug {
		t.Fatalf("the write did not apply: %v", ops.LogLevel())
	}
	if rec := serve(ing, http.MethodPut, write, "192.168.1.9:41000", `{"level":"info"}`, ingress); rec.Code != http.StatusForbidden {
		t.Fatalf("another peer: %d %s", rec.Code, rec.Body)
	}
}

// testPages are the pages of c alone, with a starter that ends with the test.
func testPages(t *testing.T, c Config, ops operations, log *slog.Logger) *pages {
	t.Helper()
	starts := newStarter(context.Background(), newPartLedger(log))
	t.Cleanup(func() { _ = starts.stop(context.Background()) })
	p := &pages{web: c.Web, limits: webLimits(c), starts: starts, log: log, build: func(done <-chan struct{}) (http.Handler, error) {
		return webHandler(c, nil, nil, nil, nil, ops, log, done)
	}}
	t.Cleanup(func() { _ = p.stop(context.Background()) })
	return p
}

// TestWebStreamEndsAtStop: an open event stream ends when the pages'
// stop runs, and stop does not wait out its shutdown budget for it.
func TestWebStreamEndsAtStop(t *testing.T) {
	ops, log := testOps()
	addr := freeTCP(t)
	web := testPages(t, Config{Web: addr, WebAdminSource: "127.0.0.1"}, ops, log)
	if err := web.open(t.Context()); err != nil {
		t.Fatal(err)
	}
	var resp *http.Response
	for i := 0; ; i++ {
		req, err := http.NewRequest(http.MethodGet, "http://"+addr+fabricui.DefaultPrefix+"/operation/log/stream", http.NoBody) //nolint:noctx // closed by stop
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(fabricui.RequestHeader, "1")
		if resp, err = http.DefaultClient.Do(req); err == nil {
			break
		}
		if i > 50 {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream: %d", resp.StatusCode)
	}
	ended := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, bufio.NewReader(resp.Body))
		close(ended)
	}()
	start := time.Now()
	if err := web.stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("stop took %v", d)
	}
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("the stream did not end")
	}
}

// TestWebAdminSecret (#97): in token mode with an
// API token the pages' admin credential is that token
// (fabricui.Options.AdminSecret): an admin route answers 403 without it
// and with a wrong one, and works with it; the status asks for the secret
// (admin_secret, no drawn csrf_token), and the request that carries it
// reads the host secrets (the /ws URL with the token).
func TestWebAdminSecret(t *testing.T) {
	const token = "t0k3nt0k3nt0k3nt0k3nt0k3nt0k3nt0"
	ops, log := testOps()
	h, err := webHandler(Config{Token: token, WebAdmin: true, apiAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5580}}, nil, nil, nil, nil, ops, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	const read = "http://127.0.0.1/api/v1/operation/log"
	with := func(secret string) map[string]string {
		hdr := map[string]string{fabricui.RequestHeader: "1"}
		if secret != "" {
			hdr["X-Fabric-UI-Token"] = secret
		}
		return hdr
	}
	for name, secret := range map[string]string{"no secret": "", "a wrong secret": "wr0ngwr0ngwr0ngwr0ngwr0ngwr0ngwr"} {
		if rec := serve(h, http.MethodGet, read, "127.0.0.1:41000", "", with(secret)); rec.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := serve(h, http.MethodGet, read, "127.0.0.1:41001", "", with(token)); rec.Code != http.StatusOK {
		t.Fatalf("the API token: %d %s", rec.Code, rec.Body)
	}
	rec := serve(h, http.MethodGet, "http://127.0.0.1/api/v1/node/status", "127.0.0.1:41002", "", with(token))
	var st struct {
		CSRFToken   string                `json:"csrf_token"`
		AdminSecret bool                  `json:"admin_secret"`
		HostSecrets []fabricui.HostSecret `json:"host_secrets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.AdminSecret || st.CSRFToken != "" || len(st.HostSecrets) == 0 || !strings.Contains(st.HostSecrets[0].Value, "token="+token) {
		t.Fatalf("the status with the secret: %s", rec.Body)
	}
	rec = serve(h, http.MethodGet, "http://127.0.0.1/api/v1/node/status", "127.0.0.1:41003", "", with(""))
	if strings.Contains(rec.Body.String(), token) {
		t.Fatalf("the status without the secret carries the token: %s", rec.Body)
	}
}

// TestWebLivez: in the add-on's shape GET /livez answers 200 "ok" to the
// admin source whose Host is the listener's own address — the
// Supervisor's watchdog asking http://172.30.32.1:8099/livez — with no
// controller, node or API behind the pages; the same request from another
// client is refused 403, and under a name or another address as the Host,
// or without a known local address, it gets the pages' answer. Without
// --web-admin-source the daemon serves no /livez.
func TestWebLivez(t *testing.T) {
	ops, log := testOps()
	probe := func(h http.Handler, method, peer, host string, local net.Addr) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, LivePath, http.NoBody)
		req.RemoteAddr, req.Host = peer, host
		if local != nil {
			req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, local))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	gateway := &net.TCPAddr{IP: net.ParseIP("172.30.32.1"), Port: 8099}
	ing, err := webHandler(Config{WebAdminSource: "172.30.32.2", WebProxySource: "172.30.32.2"}, nil, nil, nil, nil, ops, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"172.30.32.1:8099", "172.30.32.1"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rec := probe(ing, method, "172.30.32.2:41000", host, gateway)
			if rec.Code != http.StatusOK || method == http.MethodGet && rec.Body.String() != "ok\n" {
				t.Fatalf("the watchdog's %s, Host %s: %d %q", method, host, rec.Code, rec.Body)
			}
		}
	}
	if rec := probe(ing, http.MethodGet, "192.168.1.9:41000", "172.30.32.1:8099", gateway); rec.Code != http.StatusForbidden {
		t.Fatalf("another client: %d %q", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		host  string
		local net.Addr
	}{
		{"homeassistant.local:8123", gateway},
		{"192.0.2.1:8099", gateway},
		{"172.30.32.1:8099", nil},
	} {
		if rec := probe(ing, http.MethodGet, "172.30.32.2:41000", c.host, c.local); rec.Body.String() == "ok\n" {
			t.Fatalf("Host %s, local %v got the live answer: %d", c.host, c.local, rec.Code)
		}
	}
	if rec := probe(ing, http.MethodPost, "172.30.32.2:41000", "172.30.32.1:8099", gateway); rec.Body.String() == "ok\n" {
		t.Fatalf("a POST got the live answer: %d", rec.Code)
	}
	// An IPv6 listener, its address in brackets as the Host.
	v6, err := webHandler(Config{WebAdminSource: "fd00::2", WebProxySource: "fd00::2"}, nil, nil, nil, nil, ops, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"[fd00::1]:8099", "[fd00::1]"} {
		if rec := probe(v6, http.MethodGet, "[fd00::2]:41000", host, &net.TCPAddr{IP: net.ParseIP("fd00::1"), Port: 8099}); rec.Code != http.StatusOK {
			t.Fatalf("IPv6, Host %s: %d %q", host, rec.Code, rec.Body)
		}
	}
	plain, err := webHandler(Config{}, nil, nil, nil, nil, ops, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec := probe(plain, http.MethodGet, "127.0.0.1:41000", "127.0.0.1:8099", &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8099}); rec.Body.String() == "ok\n" {
		t.Fatalf("without --web-admin-source the daemon served /livez: %d", rec.Code)
	}
}
