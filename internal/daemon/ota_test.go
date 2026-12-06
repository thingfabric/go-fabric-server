// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package daemon

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller/softwareupdate"
	"thingfabric.dev/go-fabric/dcl"
)

// TestOTAFlags: the OTA flags' defaults (decisions 75, 76) and their
// values.
func TestOTAFlags(t *testing.T) {
	c, err := ParseFlags(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.DisableOTA || c.DCLOffline || c.OTAUploadMaxInFlight != 5 || c.OTAUploadMaxSizeMB != 64 {
		t.Errorf("defaults %+v", c)
	}
	c, err = ParseFlags([]string{"--disable-ota", "--dcl-offline", "--ota-upload-max-in-flight", "2", "--ota-upload-max-size-mb", "8"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !c.DisableOTA || !c.DCLOffline || c.OTAUploadMaxInFlight != 2 || c.OTAUploadMaxSizeMB != 8 {
		t.Errorf("parsed %+v", c)
	}
	for _, bad := range []Config{{OTAUploadMaxInFlight: -1}, {OTAUploadMaxSizeMB: -1}} {
		if err := checkOTAFlags(bad); err == nil || !strings.Contains(err.Error(), "negative") {
			t.Errorf("checkOTAFlags(%+v) = %v", bad, err)
		}
	}
	if err := checkOTAFlags(Config{}); err != nil {
		t.Errorf("zero bounds (the defaults): %v", err)
	}
}

// TestOpenOTA: the composition of decision 75 — off with --disable-ota,
// the store under --storage-path/ota, the ledgers per --dcl-offline and
// --enable-test-net-dcl, test images with the test net, local images
// always (decision 77), the check on request only with
// --disable-auto-subscription.
func TestOpenOTA(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	if w, err := openOTA(Config{DisableOTA: true, StoragePath: t.TempDir()}, nil, log); err != nil || w != nil {
		t.Fatalf("--disable-ota: %v %v", w, err)
	}
	if (*otaWiring)(nil).services(nil) != nil {
		t.Error("no wiring, but services")
	}
	if dclClient(Config{DCLOffline: true}, log) != nil {
		t.Error("--dcl-offline has a ledger client")
	}
	ledger := dclClient(Config{}, log)
	if ledger == nil || ledger.BaseURL != dcl.ProductionURL {
		t.Fatalf("ledger %+v", ledger)
	}
	dir := t.TempDir()
	w, err := openOTA(Config{StoragePath: dir, EnableTestNetDCL: true, OTAUploadMaxInFlight: 3, OTAUploadMaxSizeMB: 2}, ledger, log)
	if err != nil {
		t.Fatal(err)
	}
	if !w.config.AllowTestImages || !w.config.AllowLocalImages || w.config.Images == nil {
		t.Errorf("config %+v", w.config)
	}
	if w.config.UpdateCheck != (softwareupdate.CheckPolicy{}) {
		t.Errorf("the periodic check is %v, want the default", w.config.UpdateCheck)
	}
	w3, err := openOTA(Config{StoragePath: dir, DCLOffline: true, DisableAutoSubscription: true}, nil, log)
	if err != nil || w3.config.UpdateCheck != softwareupdate.CheckOnRequestOnly() {
		t.Errorf("--disable-auto-subscription: %v %v", err, w3.config.UpdateCheck)
	}
	if fi, err := os.Stat(filepath.Join(dir, otaDir, "uploads")); err != nil || !fi.IsDir() {
		t.Errorf("staging directory: %v", err)
	}
	w2, err := openOTA(Config{StoragePath: dir, DCLOffline: true}, nil, log)
	if err != nil || w2.config.AllowTestImages || !w2.config.AllowLocalImages {
		t.Errorf("offline: %v %+v", err, w2)
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openOTA(Config{StoragePath: file}, nil, log); err == nil {
		t.Error("a store under a file")
	}
}
