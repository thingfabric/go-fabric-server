// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/sealfile"
)

// TestStartSealsSettings is the guard of the server.json migration at
// Start: a server.json in clear stays in
// clear through New and is sealed by Start, once the controller's
// database opened under the same key.
func TestStartSealsSettings(t *testing.T) {
	dir := t.TempDir()
	plain, err := controllerapi.New(controllerapi.Options{MatterVersion: surface.Matter16, StoragePath: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := plain.SetWiFiCredential("home", "HomeNet", "secret-password"); err != nil {
		t.Fatal(err)
	}
	key, err := controller.NewAESGCMSealer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, controllerapi.SettingsFile)
	beforeStart := ""
	newEnv(t, envOptions{
		server: controllerapi.Options{StoragePath: dir, Sealer: key},
		noDial: true,
		backend: func(b controllerapi.Backend) controllerapi.Backend {
			// Called after New, before Start.
			if raw, err := os.ReadFile(path); err != nil || sealfile.IsSealed(raw) {
				beforeStart = "sealed before Start"
			}
			return b
		},
	})
	if beforeStart != "" {
		t.Fatal(beforeStart)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !sealfile.IsSealed(raw) || bytes.Contains(raw, []byte("secret-password")) {
		t.Fatalf("server.json after Start: %s %v", raw, err)
	}
}

// TestStartAgainAfterAFailedStart: a Start
// that fails past its once-only check (here server.json cannot be sealed:
// the directory is read-only) leaves the server startable, and the next
// Start, with the cause gone, seals it and serves.
func TestStartAgainAfterAFailedStart(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory: not on windows, not as root")
	}
	dir := t.TempDir()
	plain, err := controllerapi.New(controllerapi.Options{MatterVersion: surface.Matter16, StoragePath: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := plain.SetWiFiCredential("home", "HomeNet", "secret-password"); err != nil {
		t.Fatal(err)
	}
	key, err := controller.NewAESGCMSealer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	var failed error
	e := newEnv(t, envOptions{
		server: controllerapi.Options{StoragePath: dir, Sealer: key},
		beforeStart: func(api *controllerapi.Server, b controllerapi.Backend, svc controllerapi.Services) {
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			failed = api.Start(context.Background(), b, svc)
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		},
	})
	if failed == nil {
		t.Fatal("the first Start sealed server.json in a read-only directory")
	}
	if e.client.ServerInfo().SchemaVersion == 0 {
		t.Fatal("no server_info after the second Start")
	}
	if raw, err := os.ReadFile(filepath.Join(dir, controllerapi.SettingsFile)); err != nil || !sealfile.IsSealed(raw) {
		t.Fatalf("server.json after the second Start: %s %v", raw, err)
	}
}
