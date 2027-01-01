// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/controller/OtaUploadRegistry.ts (matterjs-server) — pin lifts are followed function by function.

package controllerapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"thingfabric.dev/go-fabric/controller/softwareupdate"
	"thingfabric.dev/go-fabric/dcl"

	"thingfabric.dev/go-fabric-server/internal/otastore"
	"thingfabric.dev/go-fabric-server/protocol"
)

// The upload of an OTA image, as matterjs-server's
// OtaUploadRegistry (packages/ws-controller/src/controller/OtaUploadRegistry.ts
// at 8e5c5ea4) runs it: initiate_ota_upload issues a single-use id bound
// to the client that asked, the POST of /ota-upload/<id> (OTAUploadHandler)
// streams the body into a staging file named after the id, the file is
// stored as a local image, and the staged file is removed either way.

// otaReservationTTL is how long an id waits for its POST to start —
// RESERVATION_TTL_MS
// (packages/ws-controller/src/controller/OtaUploadRegistry.ts:22).
const otaReservationTTL = 60 * time.Second

// otaReservation is one issued id — Reservation (OtaUploadRegistry.ts:82-87).
type otaReservation struct {
	expires  time.Time
	path     string
	consumed bool
	peer     string
}

// otaTicket is OtaUploadTicket (packages/ws-client/src/models/model.ts:1845-1849).
type otaTicket struct {
	UploadID  string `json:"upload_id"`
	ExpiresIn int    `json:"expires_in"`
	MaxSize   int64  `json:"max_size"`
}

// normalizePeer is the client an id is bound to: the address without its port,
// every loopback address one client — normalizePeer (OtaUploadRegistry.ts:93-99),
// as the WebSocket may reach localhost over IPv4 and its POST over IPv6. A Unix
// socket's clients have no address and are one client.
func normalizePeer(remote string) string {
	host := remote
	if h, _, err := net.SplitHostPort(remote); err == nil {
		host = h
	}
	host = strings.TrimPrefix(host, "::ffff:")
	switch host {
	case "", "@":
		return "unknown"
	case "127.0.0.1", "::1":
		return "loopback"
	}
	return host
}

// errOTAUpload is an upload refused — matterjs-server's OtaUploadError (101).
func errOTAUpload(format string, args ...any) *protocol.Error {
	return protocol.Errorf(protocol.OtaUploadError, format, args...)
}

// initiate is initiateOtaUpload (OtaUploadRegistry.ts:140-175): the expired
// ids are dropped, the staging directory checked, a slot taken.
func (o *otaService) initiate(peer string) (otaTicket, *protocol.Error) {
	o.sweepExpired()
	if o.cfg.UploadDir == "" || otastore.PrepareDir(o.cfg.UploadDir) != nil {
		o.log.Warn("fabricserver.ota.staging_unusable", slog.String("dir", o.cfg.UploadDir))
		return otaTicket{}, errOTAUpload("OTA upload staging directory is not usable")
	}
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	id := hex.EncodeToString(raw[:])
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return otaTicket{}, errOTAUpload("OTA is disabled")
	}
	if len(o.uploads) >= o.cfg.MaxUploadsInFlight {
		return otaTicket{}, errOTAUpload("Too many OTA uploads in flight (limit %d); retry once one completes", o.cfg.MaxUploadsInFlight)
	}
	o.uploads[id] = &otaReservation{
		expires: o.now().Add(otaReservationTTL), path: filepath.Join(o.cfg.UploadDir, id+".ota"), peer: normalizePeer(peer),
	}
	return otaTicket{UploadID: id, ExpiresIn: int(otaReservationTTL / time.Second), MaxSize: o.cfg.MaxUploadSize}, nil
}

// claim binds a POST to its id and returns the file to stream into — claim
// (OtaUploadRegistry.ts:182-199): an id is spent once, before its expiry,
// by the client it was issued to.
func (o *otaService) claim(id, peer string) (string, *protocol.Error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := o.uploads[id]
	switch {
	case r == nil:
		return "", errOTAUpload("Unknown OTA upload id")
	case r.consumed:
		return "", errOTAUpload("OTA upload id has already been used")
	case !o.now().Before(r.expires):
		delete(o.uploads, id)
		return "", errOTAUpload("OTA upload id expired before the upload started")
	case r.peer != normalizePeer(peer):
		return "", errOTAUpload("OTA upload id was issued to a different client")
	}
	r.consumed = true
	return r.path, nil
}

// complete stores the staged file as a local image — completeOtaUpload
// (OtaUploadRegistry.ts:205-237): its header read
// (softwareupdate.UpdateInfoFromImage), the file checked and kept by the
// image store, the cached updates of its product dropped; the answer is
// the image's MatterSoftwareVersion with its own applicable range.
func (o *otaService) complete(ctx context.Context, id string) (softwareVersion, *protocol.Error) {
	o.mu.Lock()
	r := o.uploads[id]
	o.mu.Unlock()
	if r == nil {
		return softwareVersion{}, errOTAUpload("Unknown OTA upload id")
	}
	info, err := o.store(ctx, r.path)
	if err != nil {
		o.log.Warn("fabricserver.ota.upload_store_failed", slog.String("upload_id", id), slog.Any("error", err))
		return softwareVersion{}, errOTAUpload("Failed to store OTA image: %s", o.sanitize(err.Error()))
	}
	o.invalidate(info.VendorID, info.ProductID)
	o.log.Info("fabricserver.ota.uploaded", slog.Uint64("vendor_id", uint64(info.VendorID)), slog.Uint64("product_id", uint64(info.ProductID)),
		slog.Uint64("version", uint64(info.SoftwareVersion)))
	return softwareVersion{
		VID: uint16(info.VendorID), PID: info.ProductID, SoftwareVersion: info.SoftwareVersion, SoftwareVersionString: info.SoftwareVersionString,
		MinApplicableSoftwareVersion: info.MinApplicable, MaxApplicableSoftwareVersion: info.MaxApplicable,
		ReleaseNotesURL: info.ReleaseNotesURL, UpdateSource: updateSource(dcl.SourceLocal),
	}, nil
}

// store stores the staged image with mode local, streamed from its file:
// its header read (softwareupdate.UpdateInfoFromImage), then the whole
// file through go-fabric's Images.StoreFrom, which writes it into the
// image store's BlobStreamer as it reads and checks it, never holding it
// in memory (go-fabric controller/softwareupdate/images.go:595-613 at
// v0.35.0). The upload's size is bounded before
// (MaxUploadSize), as StoreFrom leaves to its caller (:605-606). An image that
// takes the uploads together beyond MaxStoredUploads is refused; one it
// replaces does not count.
func (o *otaService) store(ctx context.Context, path string) (softwareupdate.UpdateInfo, error) {
	f, err := os.Open(path) //nolint:gosec // the staging file this server named after the id
	if err != nil {
		return softwareupdate.UpdateInfo{}, err
	}
	defer func() { _ = f.Close() }()
	info, err := softwareupdate.UpdateInfoFromImage(f, softwareupdate.LocalImageOptions{})
	if err != nil {
		return softwareupdate.UpdateInfo{}, err
	}
	fi, err := f.Stat()
	if err != nil {
		return softwareupdate.UpdateInfo{}, err
	}
	o.storing.Lock()
	defer o.storing.Unlock()
	total := fi.Size()
	for _, img := range o.cfg.Images.Find(ctx, softwareupdate.FindOptions{Modes: softwareupdate.ModesOf(softwareupdate.ModeLocal)}) {
		if img.VendorID != info.VendorID || img.ProductID != info.ProductID || img.SoftwareVersion != info.SoftwareVersion {
			total += int64(img.Size)
		}
	}
	if total > o.cfg.MaxStoredUploads {
		return softwareupdate.UpdateInfo{}, fmt.Errorf("the uploaded images would take %d bytes together, at most %d: remove ones no longer needed from the server's image store", total, o.cfg.MaxStoredUploads)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return softwareupdate.UpdateInfo{}, err
	}
	if _, err := o.cfg.Images.StoreFrom(ctx, f, softwareupdate.ModeLocal, &info); err != nil {
		return softwareupdate.UpdateInfo{}, err
	}
	return info, nil
}

// release frees the id's slot and removes its staged file, partial or
// stored — release (OtaUploadRegistry.ts:240-251).
func (o *otaService) release(id string) {
	o.mu.Lock()
	r := o.uploads[id]
	delete(o.uploads, id)
	o.mu.Unlock()
	if r == nil {
		return
	}
	if err := os.Remove(r.path); err != nil && !errors.Is(err, fs.ErrNotExist) { //nolint:gosec // the staging file this server named after the id
		o.log.Warn("fabricserver.ota.staged_remove_failed", slog.String("upload_id", id), slog.Any("error", err))
	}
}

// sweepExpired drops the ids whose POST never started — sweepExpired
// (OtaUploadRegistry.ts:254-261).
func (o *otaService) sweepExpired() {
	now := o.now()
	o.mu.Lock()
	var expired []string
	for id, r := range o.uploads {
		if !r.consumed && !now.Before(r.expires) {
			expired = append(expired, id)
		}
	}
	o.mu.Unlock()
	for _, id := range expired {
		o.release(id)
	}
}

// absolutePath matches a path with a directory in it — ABSOLUTE_PATH
// (OtaUploadRegistry.ts:30).
var absolutePath = regexp.MustCompile(`(?:[A-Za-z]:)?[\\/][^\s'"]*[\\/][^\s'"]*`)

// sanitize keeps the file system's layout out of an answer — #sanitize
// (OtaUploadRegistry.ts:311-314).
func (o *otaService) sanitize(msg string) string {
	if o.cfg.UploadDir != "" {
		msg = strings.ReplaceAll(msg, o.cfg.UploadDir, "<staged upload>")
	}
	return absolutePath.ReplaceAllString(msg, "<path>")
}
