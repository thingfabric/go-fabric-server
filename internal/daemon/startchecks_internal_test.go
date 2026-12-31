// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestEmptyTokenIsRefused: --token or --token-file named without a value, as
// a flag or by its variable, is an error: whoever names one wants the API
// behind a token.
func TestEmptyTokenIsRefused(t *testing.T) {
	for _, name := range []string{"token", "token-file"} {
		if _, err := ParseFlags([]string{"--" + name + "="}, io.Discard); err == nil || !strings.Contains(err.Error(), "--"+name) {
			t.Errorf("--%s=: %v", name, err)
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv(env(name), "")
			if _, err := ParseFlags(nil, io.Discard); err == nil || !strings.Contains(err.Error(), env(name)) {
				t.Errorf("%s=: %v", env(name), err)
			}
			if _, err := ParseFlags([]string{"--" + name, "given-on-the-command-line"}, io.Discard); err != nil {
				t.Errorf("a flag beside the empty variable: %v", err)
			}
		})
	}
	if _, err := ParseFlags(nil, io.Discard); err != nil {
		t.Errorf("neither named: %v", err)
	}
}

// TestStartNamesWhatItDoesNotUse: the log names a FABRIC_SERVER_ variable no
// flag reads, without its value, and says when a TCP listener takes no token.
func TestStartNamesWhatItDoesNotUse(t *testing.T) {
	t.Setenv("FABRIC_SERVER_TOKN", "a-secret-in-a-mistyped-name")
	t.Setenv("FABRIC_SERVER_VERSION", "1")
	args := []string{"--listen", "127.0.0.1:0", "--storage-path", filepath.Join(t.TempDir(), "s"), "--controller=false"}
	c, err := ParseFlags(args, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var logs lockedBuffer
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c.Ready = func(net.Addr) { cancel() }
	if err := Run(ctx, c, &logs); err != nil {
		t.Fatal(err)
	}
	s := logs.String()
	if !strings.Contains(s, "fabricserver.env.unknown") || !strings.Contains(s, "FABRIC_SERVER_TOKN") || strings.Contains(s, "FABRIC_SERVER_VERSION") || strings.Contains(s, "a-secret") {
		t.Errorf("the unknown variable:\n%s", s)
	}
	if !strings.Contains(s, "fabricserver.api.no_token") {
		t.Errorf("no word of the missing token:\n%s", s)
	}
}

// TestProbeSendsTheTokenToItsURLOnly: --health-check follows no redirect and
// uses no proxy of the environment.
func TestProbeSendsTheTokenToItsURLOnly(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	redirect := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer redirect.Close()
	if err := probe(t.Context(), redirect.URL, "tok"); err == nil || elsewhere.Load() != 0 {
		t.Fatalf("a redirect: %v, %d requests at its target", err, elsewhere.Load())
	}
	if tr, ok := probeClient.Transport.(*http.Transport); !ok || tr.Proxy != nil {
		t.Fatal("the probe takes a proxy of the environment")
	}
}

// TestSealedPublicPasscodeIsChecked: the public test passcode kept in a sealed
// bridge-credentials.json meets the same checks as a given one: it is logged,
// and refused beside a Bluetooth adapter.
func TestSealedPublicPasscodeIsChecked(t *testing.T) {
	dir, key := t.TempDir(), filepath.Join(t.TempDir(), "seal.key")
	writeKey(t, key, 1)
	seal, err := openSealing(Config{SealKeyFile: key, StoragePath: dir}, discard())
	if err != nil {
		t.Fatal(err)
	}
	if err := writeBridgeCredentials(dir, publicTestPasscode, seal.files()); err != nil {
		t.Fatal(err)
	}
	c := bridgeRunConfig(dir, "")
	c.SealKeyFile, c.BridgeBluetoothAdapter, c.Token = key, "hci0", "token-of-the-test"
	logs, err := startStop(t, c)
	if err == nil || !strings.Contains(err.Error(), "public test passcode") {
		t.Errorf("with a Bluetooth adapter: %v", err)
	}
	if !strings.Contains(logs, "fabricserver.bridge.public_passcode") {
		t.Errorf("not logged:\n%s", logs)
	}
}

// TestStartNamesWhatTheKeyDoesNotCover: with a seal key and the bridge half
// off, the start names the bridge's store and the settings files in clear.
func TestStartNamesWhatTheKeyDoesNotCover(t *testing.T) {
	dir, key := t.TempDir(), filepath.Join(t.TempDir(), "seal.key")
	writeKey(t, key, 1)
	for name, content := range map[string]string{"bridge.db": "", registryFile: `{"nodes":[]}`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	logs, err := startStop(t, Config{StoragePath: dir, SealKeyFile: key})
	if err != nil {
		t.Fatal(err)
	}
	_, line, ok := strings.Cut(logs, "fabricserver.seal.incomplete")
	line, _, _ = strings.Cut(line, "\n")
	if !ok || !strings.Contains(line, "bridge.db") || !strings.Contains(line, "nodes.json is in clear") {
		t.Fatalf("not named:\n%s", logs)
	}
	if logs, err = startStop(t, Config{StoragePath: t.TempDir(), SealKeyFile: key}); err != nil || strings.Contains(logs, "seal.incomplete") {
		t.Fatalf("with nothing left out: %v\n%s", err, logs)
	}
}
