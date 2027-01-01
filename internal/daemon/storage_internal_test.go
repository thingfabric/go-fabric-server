// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-server/controllerapi"
)

// startStop runs a daemon on dir until it serves, and returns its log.
func startStop(t *testing.T, c Config) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	c.Listen, c.LogLevel, c.Trust = "127.0.0.1:0", "info", "production"
	c.Ready = func(net.Addr) { cancel() }
	var logs lockedBuffer
	err := Run(ctx, c, &logs)
	return logs.String(), err
}

// TestStartTidiesSettings: the start removes the temporary files a write of
// the settings files left, with either half off, and nothing else; and a
// settings file others may read becomes the owner's alone.
func TestStartTidiesSettings(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string, mode fs.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	gone := []string{"server.json.tmp-1", "nodes.json.tmp-22", "bridge-credentials.json.tmp-333", "server.json.tmp", "nodes.json.tmp"}
	for _, n := range gone {
		write(n, "secret", 0o600)
	}
	kept := []string{"other.json.tmp-1", "other.json.tmp"}
	for _, n := range kept {
		write(n, "the operator's", 0o600)
	}
	write(controllerapi.SettingsFile, `{}`, 0o644)
	write(registryFile, `{"nodes":[]}`, 0o644)
	write(bridgeCredentialsFile, `{"passcode":20202022}`, 0o640)
	logs, err := startStop(t, Config{StoragePath: dir})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range gone {
		if _, err := os.Lstat(filepath.Join(dir, n)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is still there: %v", n, err)
		}
		if !strings.Contains(logs, "file="+n) {
			t.Errorf("no log line on %s", n)
		}
	}
	for _, n := range kept {
		if _, err := os.Lstat(filepath.Join(dir, n)); err != nil {
			t.Error(err)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	for _, n := range settingsFiles {
		if fi, err := os.Stat(filepath.Join(dir, n)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", n, fi.Mode(), err)
		}
	}
	if strings.Count(logs, "fabricserver.storage.tightened") < 3 {
		t.Errorf("the log:\n%s", logs)
	}
}

// TestSecondDaemonTouchesNothing: a start on a directory another daemon holds
// ends with that reason, and the snapshots of its backup stay.
func TestSecondDaemonTouchesNothing(t *testing.T) {
	dir := t.TempDir()
	release, err := lockStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := lockStorage(dir); err == nil {
		again()
		release()
		t.Skip("no directory lock on this system")
	}
	snapshot := filepath.Join(dir, controllerStore+snapshotSuffix)
	for _, p := range []string{filepath.Join(dir, controllerStore), snapshot} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := startStop(t, Config{StoragePath: dir}); err == nil || !strings.Contains(err.Error(), "in use by another fabric-server") {
		t.Fatalf("a second daemon: %v", err)
	}
	if _, err := os.Lstat(snapshot); err != nil {
		t.Fatalf("the running backup's snapshot: %v", err)
	}
	release()
	if _, err := startStop(t, Config{StoragePath: dir}); err != nil {
		t.Fatalf("after the first ended: %v", err)
	}
}

// TestSecretFileOwnerAndSize: a token file of another user is logged, and one
// too large to be a token is refused.
func TestSecretFileOwnerAndSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("token-of-another-user\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		daemonUID = func() int { return os.Getuid() + 1 }
		defer func() { daemonUID = os.Getuid }()
		var logs bytes.Buffer
		if _, _, err := apiToken(Config{TokenFile: path}, false, slog.New(slog.NewTextHandler(&logs, nil))); err != nil || !strings.Contains(logs.String(), "fabricserver.token.foreign_owner") {
			t.Errorf("%v, the log: %s", err, logs.String())
		}
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("a"), maxSecretFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := apiToken(Config{TokenFile: path}, false, discard()); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Errorf("a file of %d bytes: %v", maxSecretFile+1, err)
	}
}

// TestLeftoverThatStays: a temporary file that cannot be removed is told and
// does not stop the start.
func TestLeftoverThatStays(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs directory permissions that bind")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.json.tmp-1"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // a directory needs its x bit
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // as above
	var logs lockedBuffer
	if err := tidySettings(dir, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatal(err)
	}
	if got := logs.String(); !strings.Contains(got, "level=WARN msg=fabricserver.storage.leftover_kept file=server.json.tmp-1") || strings.Contains(got, "secret ") {
		t.Fatalf("the log: %s", got)
	}
}
