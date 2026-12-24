// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
)

// uiSecretsFixture is go-fabric-ui's fixture node-status.200-secrets
// (contract 0.17.0): its host_secrets, read from the module in use. It
// asks the go tool for the module's directory; a test binary run on its
// own, without the go tool or the module cache, skips — but never in CI
// (the CI variable set), where the leak guard must run.
func uiSecretsFixture(t *testing.T) []fabricui.HostSecret {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "thingfabric.dev/go-fabric-ui").Output()
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("go list -m go-fabric-ui: %v", err)
		}
		t.Skipf("go list -m go-fabric-ui: %v (outside CI)", err)
	}
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(out)), "contract", "fixtures", "node-status.200-secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Response struct {
			Body struct {
				HostSecrets []fabricui.HostSecret `json:"host_secrets"`
			} `json:"body"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	return fx.Response.Body.HostSecrets
}

// statusSecrets is GET /node/status's host_secrets from peer, and whether
// the field is present.
func statusSecrets(t *testing.T, h http.Handler, peer string) ([]fabricui.HostSecret, bool) {
	t.Helper()
	rec := serve(h, http.MethodGet, "http://127.0.0.1/api/v1/node/status", peer, "", map[string]string{fabricui.RequestHeader: "1"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status from %s: %d %s", peer, rec.Code, rec.Body)
	}
	var body struct {
		HostSecrets *[]fabricui.HostSecret `json:"host_secrets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.HostSecrets == nil {
		return nil, false
	}
	return *body.HostSecrets, true
}

// TestWebHostSecrets: the pages' admin in host mode (--web-admin-source,
// the add-on) reads the integration URL with the token and the token
// (go-fabric-ui's fixture node-status.200-secrets, labels and values);
// each carries a hint. Read-only pages and a daemon without a token
// answer no host_secrets, and the token is in no log line. Token mode
// with the API token answers them to the request that carries it
// (TestWebAdminSecret).
func TestWebHostSecrets(t *testing.T) {
	const token = "example-token"
	api := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5580}
	var logged bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ops, _ := testOps()

	admin := Config{Token: token, apiAddr: api, WebAdminSource: "172.30.32.2"}
	h, err := webHandler(admin, nil, nil, nil, nil, ops, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := statusSecrets(t, h, "172.30.32.2:41000")
	if !ok {
		t.Fatal("no host_secrets for the admin in host mode")
	}
	want := uiSecretsFixture(t)
	if len(got) != len(want) {
		t.Fatalf("host_secrets %+v, fixture %+v", got, want)
	}
	for i := range want {
		if got[i].Label != want[i].Label || got[i].Value != want[i].Value || got[i].Hint == "" {
			t.Fatalf("host_secrets[%d] %+v, fixture %+v (and a hint)", i, got[i], want[i])
		}
	}
	if strings.Contains(logged.String(), token) {
		t.Fatalf("the token in the log: %s", logged.String())
	}

	for name, c := range map[string]Config{
		"read-only": {Token: token, apiAddr: api},
		"no token":  {apiAddr: api, WebAdminSource: "127.0.0.1"},
	} {
		h, err := webHandler(c, nil, nil, nil, nil, ops, log, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := statusSecrets(t, h, "127.0.0.1:41000"); ok {
			t.Fatalf("%s: host_secrets %+v", name, got)
		}
	}
}

// TestAPISecrets: the URL's host for each listener shape, the Unix
// socket's path, and nothing without a token or listener.
func TestAPISecrets(t *testing.T) {
	for _, tc := range []struct {
		addr       net.Addr
		label, url string
	}{
		{&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5580}, "API URL", "ws://localhost:5580/ws?token=t%2Bk"},
		{&net.TCPAddr{IP: net.IPv6loopback, Port: 5580}, "API URL", "ws://localhost:5580/ws?token=t%2Bk"},
		{&net.TCPAddr{IP: net.IPv6unspecified, Port: 6000}, "API URL", "ws://localhost:6000/ws?token=t%2Bk"},
		{&net.TCPAddr{IP: net.IPv4(192, 168, 1, 5), Port: 5580}, "API URL", "ws://192.168.1.5:5580/ws?token=t%2Bk"},
		{&net.TCPAddr{IP: net.ParseIP("fd00::5"), Port: 5580}, "API URL", "ws://[fd00::5]:5580/ws?token=t%2Bk"},
		{&net.UnixAddr{Name: "/run/fabric-server.sock", Net: "unix"}, "API socket", "/run/fabric-server.sock"},
	} {
		f := apiSecrets("t+k", tc.addr)
		if f == nil {
			t.Fatalf("%v: no secrets", tc.addr)
		}
		s := f(t.Context())
		if len(s) != 2 || s[0].Label != tc.label || s[0].Value != tc.url || s[1].Label != "API token" || s[1].Value != "t+k" || s[0].Hint == "" || s[1].Hint == "" {
			t.Fatalf("%v: %+v", tc.addr, s)
		}
	}
	if apiSecrets("", &net.TCPAddr{Port: 1}) != nil || apiSecrets("t", nil) != nil {
		t.Fatal("secrets without a token or a listener")
	}
}

// TestRunHostSecrets: a running daemon's pages give its admin the URL of
// the listener Run bound (an ephemeral port, not ":0"), with the token,
// and the log never carries the token.
func TestRunHostSecrets(t *testing.T) {
	const token = "run-secret-token"
	web := freeTCP(t)
	ctx, cancel := context.WithCancel(context.Background())
	var logged lockedBuffer
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{Listen: "127.0.0.1:0", Token: token, LogLevel: "debug", StoragePath: t.TempDir(), Web: web, WebAdminSource: "127.0.0.1", WebAdminUnauthenticated: true}, &logged)
	}()
	var body struct {
		HostSecrets []fabricui.HostSecret `json:"host_secrets"`
	}
	for i := 0; ; i++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+web+"/api/v1/node/status", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(fabricui.RequestHeader, "1")
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			err = json.NewDecoder(resp.Body).Decode(&body)
			_ = resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		if i > 100 {
			cancel()
			t.Fatalf("pages: %v (run: %v)", err, <-done)
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(body.HostSecrets) != 2 || !regexp.MustCompile(`^ws://localhost:[1-9]\d*/ws\?token=`+token+`$`).MatchString(body.HostSecrets[0].Value) || body.HostSecrets[1].Value != token {
		t.Fatalf("host_secrets %+v", body.HostSecrets)
	}
	if strings.Contains(logged.String(), token) {
		t.Fatalf("the token in the log: %s", logged.String())
	}
}
