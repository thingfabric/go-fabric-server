// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/bdx/otaimage"
	"thingfabric.dev/go-fabric/client/exchange"
	"thingfabric.dev/go-fabric/controller/softwareupdate"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/internal/otastore"
)

// testOTAService is an otaService without a manager, for its
// reservations and its cache.
func testOTAService(t *testing.T) (*otaService, *time.Time) {
	t.Helper()
	now := time.Unix(1_000_000, 0)
	o := &otaService{
		cfg: OTA{UploadDir: t.TempDir(), MaxUploadsInFlight: 2, MaxUploadSize: 1 << 20, MaxStoredUploads: DefaultOTAStoredUploads}, log: slog.New(slog.DiscardHandler),
		available: map[datatype.NodeID]softwareupdate.SoftwareUpdateInfo{}, uploads: map[string]*otaReservation{},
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
	o.observe(t.Context(), softwareupdate.UpdateEvent{Kind: softwareupdate.UpdateAvailable, Peer: exchange.PeerAddress{NodeID: 2}, Info: info})
	o.remember(3, info, o.generation())
	if _, ok := o.cached(2); ok {
		t.Error("observe cached after close")
	}
	if _, ok := o.cached(3); ok {
		t.Error("remember cached after close")
	}
}

// TestOTACacheDroppedOnFailure: a failed or cancelled update drops the node's
// cached update, as updateFailed does in matterjs-server
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:848-851 at
// 8e5c5ea4), and so does a done one (:843-846); another node's stays.
func TestOTACacheDroppedOnFailure(t *testing.T) {
	o, _ := testOTAService(t)
	info := softwareupdate.SoftwareUpdateInfo{VendorID: 0xFFF1, ProductID: 0x8001, SoftwareVersion: 2}
	for _, kind := range []softwareupdate.UpdateEventKind{softwareupdate.UpdateFailed, softwareupdate.UpdateDone} {
		o.observe(t.Context(), softwareupdate.UpdateEvent{Kind: softwareupdate.UpdateAvailable, Peer: exchange.PeerAddress{NodeID: 1}, Info: info})
		o.observe(t.Context(), softwareupdate.UpdateEvent{Kind: softwareupdate.UpdateAvailable, Peer: exchange.PeerAddress{NodeID: 2}, Info: info})
		o.observe(t.Context(), softwareupdate.UpdateEvent{Kind: kind, Peer: exchange.PeerAddress{NodeID: 1}, Err: softwareupdate.ErrNotApplied})
		if _, ok := o.cached(1); ok {
			t.Errorf("%v kept the node's cached update", kind)
		}
		if _, ok := o.cached(2); !ok {
			t.Errorf("%v dropped another node's cached update", kind)
		}
	}
}

// TestOTAStoreStreams: an upload's store never reads the image whole — a
// 64 MiB staged image is stored through Images.StoreFrom into the file
// store (a BlobStreamer) with far less allocated than its size, and the
// stored file is the staged one.
func TestOTAStoreStreams(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 64 MiB twice")
	}
	const payload = 64 << 20
	fill := func() io.Reader { return io.LimitReader(repeatReader{}, payload) }
	digest := sha256.New()
	if _, err := io.Copy(digest, fill()); err != nil {
		t.Fatal(err)
	}
	h := otaimage.Header{
		VendorID: 0xFFF1, ProductID: 0x8001, SoftwareVersion: 7, SoftwareVersionString: "v7.0",
		PayloadSize: payload, ImageDigestType: otaimage.DigestSHA256, ImageDigest: digest.Sum(nil),
	}
	tlv, err := h.EncodeTLV()
	if err != nil {
		t.Fatal(err)
	}
	prefix := binary.LittleEndian.AppendUint32(nil, otaimage.FileIdentifier)
	prefix = binary.LittleEndian.AppendUint64(prefix, uint64(16+len(tlv)+payload))
	prefix = binary.LittleEndian.AppendUint32(prefix, uint32(len(tlv))) //nolint:gosec // a test header
	store, err := otastore.Open(filepath.Join(t.TempDir(), "ota"))
	if err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(store.UploadDir(), "staged")
	f, err := os.Create(staged) //nolint:gosec // the test's own directory
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(f, io.MultiReader(bytes.NewReader(prefix), bytes.NewReader(tlv), fill())); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	o, _ := testOTAService(t)
	o.cfg.Images = softwareupdate.NewImages(softwareupdate.ImagesConfig{Blobs: store, Logger: o.log})
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	info, err := o.store(context.Background(), staged)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if info.SoftwareVersion != 7 || info.VendorID != 0xFFF1 {
		t.Errorf("info %+v", info)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > payload/4 {
		t.Errorf("the store allocated %d bytes for a %d-byte image", alloc, payload)
	}
	imgs := o.cfg.Images.Find(context.Background(), softwareupdate.FindOptions{})
	if len(imgs) != 1 || imgs[0].Size != 16+len(tlv)+payload || imgs[0].Mode != softwareupdate.ModeLocal {
		t.Errorf("stored %+v", imgs)
	}
}

// repeatReader reads 0x5A forever, so an image's payload is never held.
type repeatReader struct{}

func (repeatReader) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = 0x5A
	}
	return len(b), nil
}

// TestStoredUploadsAreBounded: an upload that takes the uploaded images
// together beyond the bound is refused; one that replaces its own version is
// not, and neither is one after an image was removed.
func TestStoredUploadsAreBounded(t *testing.T) {
	store, err := otastore.Open(filepath.Join(t.TempDir(), "ota"))
	if err != nil {
		t.Fatal(err)
	}
	o, _ := testOTAService(t)
	o.cfg.Images = softwareupdate.NewImages(softwareupdate.ImagesConfig{Blobs: store, Logger: o.log})
	upload := func(version uint32) error {
		t.Helper()
		img, err := otaimage.Create(otaimage.CreateOptions{
			VendorID: 0xFFF1, ProductID: 0x8001, SoftwareVersion: version, SoftwareVersionString: "v", Payload: make([]byte, 1000),
		})
		if err != nil {
			t.Fatal(err)
		}
		o.cfg.MaxStoredUploads = int64(2*len(img)) + 10
		staged := filepath.Join(store.UploadDir(), "staged")
		if err := os.WriteFile(staged, img, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err = o.store(t.Context(), staged)
		return err
	}
	for _, v := range []uint32{1, 2, 2} {
		if err := upload(v); err != nil {
			t.Fatalf("version %d: %v", v, err)
		}
	}
	if err := upload(3); err == nil || !strings.Contains(err.Error(), "together") {
		t.Fatalf("beyond the bound: %v", err)
	}
	if n := len(o.cfg.Images.Find(t.Context(), softwareupdate.FindOptions{})); n != 2 {
		t.Fatalf("%d images stored", n)
	}
	if _, err := o.cfg.Images.Delete(t.Context(), softwareupdate.DeleteOptions{Filename: "fff1.8001.local.1"}); err != nil {
		t.Fatal(err)
	}
	if err := upload(3); err != nil {
		t.Fatalf("after a removal: %v", err)
	}
}
