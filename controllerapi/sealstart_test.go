// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"thingfabric.dev/go-fabric/controller"

	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/sealfile"
)

// TestStartSealsSettings is the guard of the server.json migration at
// Start (decision 50, SR-P4-test-193): a server.json in clear stays in
// clear through New and is sealed by Start, once the controller's
// database opened under the same key.
func TestStartSealsSettings(t *testing.T) {
	dir := t.TempDir()
	plain, err := controllerapi.New(controllerapi.Options{StoragePath: dir})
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
