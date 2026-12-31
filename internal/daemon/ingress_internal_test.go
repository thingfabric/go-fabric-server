// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
)

func openGate(t *testing.T, version string) *supervisorGate {
	t.Helper()
	g := &supervisorGate{log: slog.New(slog.DiscardHandler)}
	if version != "" {
		g.record(version, nil)
	}
	return g
}

// TestIngressAdministrator: in the add-on's shape only a Home Assistant
// administrator's request through the Ingress proxy, on a Supervisor that
// states the user's groups, is an admin's: it reads the API token and the
// admin routes. Every other user of the proxy sees the status without them,
// and the page says why when the Supervisor is the reason.
func TestIngressAdministrator(t *testing.T) {
	const token = "t0k3nt0k3nt0k3nt0k3nt0k3nt0k3nt0"
	ops, log := testOps()
	const host = "http://homeassistant.local:8123"
	for _, c := range []struct {
		name, version, peer, groups string
		admin                       bool
		warning                     string
	}{
		{"an administrator", "2026.10.4", "172.30.32.2:4000", "system-users, system-admin", true, ""},
		{"a user", "2026.10.4", "172.30.32.2:4000", "system-users", false, ""},
		{"no groups", "2026.10.4", "172.30.32.2:4000", "", false, ""},
		{"a group named alike", "2026.10.4", "172.30.32.2:4000", "system-admins", false, ""},
		{"an older Supervisor", "2026.10.3", "172.30.32.2:4000", "system-admin", false, warningSupervisorTooOld},
		{"a Supervisor not read", "", "172.30.32.2:4000", "system-admin", false, warningSupervisorUnknown},
	} {
		h, err := webHandler(Config{
			Token: token, WebAdminSource: "172.30.32.2", WebProxySource: "172.30.32.2", WebAdminHomeAssistant: true,
			supervisor: openGate(t, c.version), apiAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5580},
		}, nil, nil, nil, nil, ops, log, nil)
		if err != nil {
			t.Fatal(err)
		}
		hdr := map[string]string{fabricui.RequestHeader: "1"}
		if c.groups != "" {
			hdr[userGroupsHeader] = c.groups
		}
		code, secrets := secretsFrom(h, host+"/api/v1/node/status", c.peer, hdr)
		if code != http.StatusOK || (len(secrets) > 0) != c.admin {
			t.Errorf("%s: status %d with %d secrets, admin %v", c.name, code, len(secrets), c.admin)
		}
		rec := serve(h, http.MethodGet, host+"/api/v1/operation/log", c.peer, "", hdr)
		if (rec.Code == http.StatusOK) != c.admin || !c.admin && rec.Code != http.StatusForbidden {
			t.Errorf("%s: an admin route answered %d", c.name, rec.Code)
		}
		if rec := serve(h, http.MethodGet, host+"/api/v1/node/status", c.peer, "", hdr); c.warning != "" && !strings.Contains(rec.Body.String(), c.warning) {
			t.Errorf("%s: no %s on the status: %s", c.name, c.warning, rec.Body)
		}
		// Another peer that names the group is not answered at all.
		hdr[userGroupsHeader] = adminGroup
		if rec := serve(h, http.MethodGet, host+"/api/v1/node/status", "192.168.1.9:4000", "", hdr); rec.Code != http.StatusForbidden {
			t.Errorf("%s: another peer: %d", c.name, rec.Code)
		}
	}
	if homeAssistantAdmin(netip.MustParseAddr("172.30.32.2"), nil)(httptest.NewRequest(http.MethodGet, "/", http.NoBody)) {
		t.Error("an admin without a gate")
	}
	if err := checkWebAdmin(Config{Web: "127.0.0.1:0", WebAdminHomeAssistant: true}); err == nil || !strings.Contains(err.Error(), "--web-admin-source") {
		t.Errorf("--web-admin-homeassistant alone: %v", err)
	}
}

func TestSupervisorVersion(t *testing.T) {
	for v, want := range map[string]bool{
		"2026.10.4": true, "2026.10.10": true, "2026.11.0": true, "2027.1.0": true, "2026.11.0.dev1201": true, "2026.10.5b1": true,
		"2026.10.4.post1": false, "2026.10.4b1": false, "2026.10.4.dev1": false,
		"2026.10.3": false, "2026.9.9": false, "2025.12.0": false, "": false, "2026.10": false, "x.y.z": false, "2027.x.1": false, "dev": false,
	} {
		if got := atLeast(v, minSupervisor); got != want {
			t.Errorf("%q: %v, want %v", v, got, want)
		}
	}
}

// TestSupervisorGateFollows: the gate opens once a version is read, keeps its
// state over a read that fails, shuts after a downgrade, and logs each change
// once, the token never.
func TestSupervisorGateFollows(t *testing.T) {
	var answer atomic.Value
	answer.Store("fail")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := answer.Load().(string)
		if v == "fail" || r.URL.Path != "/info" || r.Header.Get("Authorization") != "Bearer sup-token" {
			http.Error(w, "no", http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": "ok", "data": map[string]string{"supervisor": v}})
	}))
	t.Cleanup(srv.Close)
	t.Setenv("SUPERVISOR_TOKEN", "sup-token")
	t.Setenv("SUPERVISOR_SOCKET", filepath.Join(t.TempDir(), "none.sock"))
	var logs lockedBuffer
	g := newSupervisorGate(slog.New(slog.NewTextHandler(&logs, nil)))
	g.url, g.retry, g.recheck = srv.URL+"/info", 5*time.Millisecond, 5*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); g.run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	code := func() string {
		if w := g.warnings(); len(w) > 0 {
			return w[0].Code
		}
		return ""
	}
	eventually(t, "a failed read", func() bool { return strings.Contains(logs.String(), "supervisor.unreadable") })
	if g.isOpen() || code() != warningSupervisorUnknown {
		t.Fatalf("before a read: open %v, %s", g.isOpen(), code())
	}
	answer.Store("2026.10.4")
	eventually(t, "the gate opens", g.isOpen)
	answer.Store("fail")
	eventually(t, "a second failed read", func() bool { return strings.Count(logs.String(), "supervisor.unreadable") == 2 })
	if !g.isOpen() || code() != "" {
		t.Fatal("a failed read shut the gate")
	}
	answer.Store("2026.10.3")
	eventually(t, "the gate shuts", func() bool { return !g.isOpen() })
	if code() != warningSupervisorTooOld {
		t.Fatalf("after the downgrade: %s", code())
	}
	if l := logs.String(); strings.Contains(l, "sup-token") || strings.Count(l, "version=2026.10.4 admin=true") != 1 {
		t.Fatalf("the log:\n%s", l)
	}
}

// TestSupervisorClient: the token goes to the Supervisor only: no redirect is
// followed, no proxy is taken, and a socket is used when there is one.
func TestSupervisorClient(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
		_, _ = fmt.Fprint(w, `{"data":{"supervisor":"2026.10.4"}}`)
	}))
	defer other.Close()
	redirect := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer redirect.Close()
	g := &supervisorGate{url: redirect.URL, token: "x", client: supervisorClient("")}
	if _, err := g.read(context.Background()); err == nil || elsewhere.Load() != 0 {
		t.Fatalf("a redirect: %v, %d requests elsewhere", err, elsewhere.Load())
	}
	if tr, ok := g.client.Transport.(*http.Transport); !ok || tr.Proxy != nil {
		t.Fatal("the client takes a proxy")
	}
	sock := shortSock(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("no Unix sockets here")
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":{"supervisor":"2026.11.0"}}`)
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	t.Setenv("SUPERVISOR_SOCKET", sock)
	if v, err := newSupervisorGate(slog.New(slog.DiscardHandler)).read(context.Background()); err != nil || v != "2026.11.0" {
		t.Fatalf("over the socket: %q %v", v, err)
	}
}

// shortSock is a socket path short enough for every platform.
func shortSock(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "fsk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "s.sock")
}
