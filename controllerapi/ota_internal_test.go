// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/controller/softwareupdate"
)

// testOTAService is an otaService without a manager, for its
// reservations and its cache.
func testOTAService(t *testing.T) (*otaService, *time.Time) {
	t.Helper()
	now := time.Unix(1_000_000, 0)
	o := &otaService{
		cfg: OTA{UploadDir: t.TempDir(), MaxUploadsInFlight: 2, MaxUploadSize: 1 << 20}, log: slog.New(slog.DiscardHandler),
		available: map[uint64]softwareupdate.SoftwareUpdateInfo{}, uploads: map[string]*otaReservation{}, storeSlot: make(chan struct{}, 1),
	}
	o.now = func() time.Time { return now }
	return o, &now
}

func TestNormalizePeer(t *testing.T) {
	for in, want := range map[string]string{
		"127.0.0.1:5000": "loopback", "[::1]:5000": "loopback", "[::ffff:127.0.0.1]:1": "loopback",
		"[::ffff:192.0.2.7]:1": "192.0.2.7", "192.0.2.7:80": "192.0.2.7", "[2001:db8::1]:80": "2001:db8::1",
		"": "unknown", "@": "unknown", "192.0.2.9": "192.0.2.9",
	} {
		if got := normalizePeer(in); got != want {
			t.Errorf("normalizePeer(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestOTAReservations: an id expires 60 s after it was issued, a sweep
// drops the expired ones that never started (their slot and file), and an
// id is the client's it was issued to.
func TestOTAReservations(t *testing.T) {
	o, now := testOTAService(t)
	a, perr := o.initiate("127.0.0.1:1")
	if perr != nil || a.ExpiresIn != 60 {
		t.Fatalf("initiate: %+v %v", a, perr)
	}
	if _, perr := o.claim(a.UploadID, "192.0.2.1:9"); perr == nil || !strings.Contains(perr.Details, "different client") {
		t.Errorf("another client: %v", perr)
	}
	*now = now.Add(otaReservationTTL)
	if _, perr := o.claim(a.UploadID, "[::1]:2"); perr == nil || !strings.Contains(perr.Details, "expired") {
		t.Errorf("expired: %v", perr)
	}
	if _, perr := o.claim(a.UploadID, "[::1]:2"); perr == nil || perr.Details != "Unknown OTA upload id" {
		t.Errorf("an expired id is gone: %v", perr)
	}

	// Two ids fill the slots; once expired, a sweep frees them and their
	// staged files, and a claimed one is kept.
	b, _ := o.initiate("127.0.0.1:1")
	c, _ := o.initiate("127.0.0.1:1")
	if _, perr := o.initiate("127.0.0.1:1"); perr == nil {
		t.Fatal("a third id past the limit")
	}
	path, perr := o.claim(c.UploadID, "127.0.0.1:1")
	if perr != nil {
		t.Fatal(perr)
	}
	for _, p := range []string{path, filepath.Join(o.cfg.UploadDir, b.UploadID+".ota")} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	*now = now.Add(otaReservationTTL)
	o.sweepExpired()
	if _, ok := o.uploads[b.UploadID]; ok {
		t.Error("the expired id survived the sweep")
	}
	if _, ok := o.uploads[c.UploadID]; !ok {
		t.Error("the claimed id was swept")
	}
	if _, err := os.Stat(filepath.Join(o.cfg.UploadDir, b.UploadID+".ota")); !os.IsNotExist(err) {
		t.Errorf("the expired id's file: %v", err)
	}
	if _, perr := o.initiate("127.0.0.1:1"); perr != nil {
		t.Errorf("a slot after the sweep: %v", perr)
	}
}

// TestOTACacheGeneration: a check's result is not cached when an upload
// invalidated the cache while the check ran, nor after close.
func TestOTACacheGeneration(t *testing.T) {
	o, _ := testOTAService(t)
	info := softwareupdate.SoftwareUpdateInfo{VendorID: 0xFFF1, ProductID: 0x8001, SoftwareVersion: 2}
	gen := o.generation()
	o.invalidate(0xFFF1, 0x8001)
	o.remember(1, info, gen)
	if _, ok := o.cached(1); ok {
		t.Error("a check that raced an upload was cached")
	}
	o.remember(1, info, o.generation())
	if _, ok := o.cached(1); !ok {
		t.Error("a check was not cached")
	}
	o.closed = true
	o.observe(softwareupdate.UpdateEvent{Kind: softwareupdate.UpdateAvailable, Peer: softwareupdate.Peer{NodeID: 2}, Info: info})
	o.remember(3, info, o.generation())
	if _, ok := o.cached(2); ok {
		t.Error("observe cached after close")
	}
	if _, ok := o.cached(3); ok {
		t.Error("remember cached after close")
	}
}
