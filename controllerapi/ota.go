// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from python-matter-server, Copyright 2022 Stefan Agner, Apache-2.0.

package controllerapi

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/softwareupdate"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/dcl"
)

// OTA is the controller's OTA push the update commands answer from
// — go-fabric's update manager (controller.Controller.SoftwareUpdates,
// built with controller.Config.OTA), its image store, and the uploads'
// staging directory and bounds. A backend started without one does not
// offer OTA: check_node_update, update_node and initiate_ota_upload
// answer as matterjs-server with OTA disabled (UpdateCheckError,
// UpdateError, OtaUploadError).
type OTA struct {
	// Manager is the update manager (required).
	Manager *controller.SoftwareUpdates
	// Images is the manager's image store: an upload is stored into it
	// (required).
	Images *softwareupdate.Images
	// UploadDir is the uploads' staging directory (required for
	// initiate_ota_upload; empty refuses every upload).
	UploadDir string
	// MaxUploadsInFlight bounds the upload ids issued and not yet released;
	// 0 is DefaultOTAUploadsInFlight.
	MaxUploadsInFlight int
	// MaxUploadSize bounds an upload's body in bytes; 0 is
	// DefaultOTAUploadSize.
	MaxUploadSize int64
	// MaxStoredUploads bounds the bytes all stored uploads may have together:
	// one that would pass it is refused. 0 is DefaultOTAStoredUploads; at
	// least MaxUploadSize.
	MaxStoredUploads int64
	// UploadIdleTimeout is how long an upload's body may send nothing
	// before it is answered 408; it replaces the HTTP server's
	// ReadTimeout for the body, so a slow but moving upload completes.
	// 0 is DefaultOTAUploadIdleTimeout.
	UploadIdleTimeout time.Duration
}

// The upload bounds' defaults, matterjs-server's --ota-upload-max-in-flight
// and --ota-upload-max-size-mb (packages/ws-controller/src/controller/OtaUploadRegistry.ts:24,
// :37).
const (
	DefaultOTAUploadsInFlight = 5
	DefaultOTAUploadSize      = 64 << 20
	// DefaultOTAStoredUploads is this module's judgement: uploads are
	// removed by hand only, and lie on the disk of the databases.
	DefaultOTAStoredUploads = 1 << 30
	// DefaultOTAUploadIdleTimeout is the daemon's ReadTimeout
	// (internal/daemon serverTimeouts), applied per stall instead of to
	// the whole body.
	DefaultOTAUploadIdleTimeout = 30 * time.Second
)

// otaService is the server's side of the OTA push: the updates the manager
// found per node (the cache check_node_update answers from first) and the
// upload reservations.
type otaService struct {
	cfg OTA
	log *slog.Logger

	// storing is held while an upload is stored, so two at once cannot pass
	// MaxStoredUploads together. Taken before mu.
	storing sync.Mutex

	mu sync.Mutex
	// available is the update found for a node, by node id: filled from
	// the manager's UpdateAvailable and by a check, dropped on UpdateDone
	// and UpdateFailed and by an upload of the same product.
	available map[datatype.NodeID]softwareupdate.SoftwareUpdateInfo
	// uploads are the reservations of initiate_ota_upload (ota_upload.go).
	uploads map[string]*otaReservation
	// gen counts the invalidations: a check remembers its result only
	// when no upload invalidated the cache while it ran.
	gen    uint64
	closed bool
	stop   func()
	// now is the reservations' clock; time.Now unless a test sets it.
	now func() time.Time
}

func newOTAService(cfg OTA, log *slog.Logger) *otaService {
	if cfg.MaxUploadsInFlight <= 0 {
		cfg.MaxUploadsInFlight = DefaultOTAUploadsInFlight
	}
	if cfg.MaxUploadSize <= 0 {
		cfg.MaxUploadSize = DefaultOTAUploadSize
	}
	if cfg.MaxStoredUploads <= 0 {
		cfg.MaxStoredUploads = DefaultOTAStoredUploads
	}
	cfg.MaxStoredUploads = max(cfg.MaxStoredUploads, cfg.MaxUploadSize)
	if cfg.UploadIdleTimeout <= 0 {
		cfg.UploadIdleTimeout = DefaultOTAUploadIdleTimeout
	}
	o := &otaService{
		cfg: cfg, log: log, now: time.Now, available: map[datatype.NodeID]softwareupdate.SoftwareUpdateInfo{}, uploads: map[string]*otaReservation{},
	}
	o.stop = cfg.Manager.Observe(o.observe)
	return o
}

// observe follows the manager: the cache as matterjs-server keeps it
// (filled on updateAvailable, cleared on updateDone and on updateFailed,
// packages/ws-controller/src/controller/ControllerCommandHandler.ts:834-851
// at 8ceddf9a), so the next check_node_update or update_node asks the
// manager again after a failed or cancelled update;
// and one log line per state change of an update (progress
// reaches clients as the requestor's attributes, not as an event).
func (o *otaService) observe(ctx context.Context, ev softwareupdate.UpdateEvent) {
	switch ev.Kind {
	case softwareupdate.UpdateAvailable:
		o.mu.Lock()
		if !o.closed {
			o.available[ev.Peer.NodeID] = ev.Info
		}
		o.mu.Unlock()
	case softwareupdate.UpdateDone, softwareupdate.UpdateFailed:
		o.mu.Lock()
		delete(o.available, ev.Peer.NodeID)
		o.mu.Unlock()
	default:
	}
	attrs := []slog.Attr{slog.String("kind", ev.Kind.String())}
	if ev.Peer.NodeID != 0 {
		attrs = append(attrs, slog.Uint64("node_id", uint64(ev.Peer.NodeID)))
	}
	if ev.Target.TargetSoftwareVersion != 0 {
		attrs = append(attrs, slog.Uint64("vendor_id", uint64(ev.Target.VendorID)), slog.Uint64("product_id", uint64(ev.Target.ProductID)),
			slog.Uint64("version", uint64(ev.Target.TargetSoftwareVersion)))
	}
	switch ev.Kind {
	case softwareupdate.UpdateConsentChanged:
		attrs = append(attrs, slog.Bool("consented", ev.Consented))
	case softwareupdate.UpdateCheckFinished:
		attrs = append(attrs, slog.Int("updates", len(ev.Updates)))
	case softwareupdate.UpdateStatus:
		attrs = append(attrs, slog.Any("status", ev.Status), slog.Uint64("reported_version", uint64(ev.Version)))
	case softwareupdate.UpdateTransferProgress:
		attrs = append(attrs, slog.Uint64("transferred", ev.Transferred))
		if ev.Length != nil {
			attrs = append(attrs, slog.Uint64("length", *ev.Length))
		}
	default:
	}
	level := slog.LevelInfo
	// The BDX download's progress (go-fabric v0.36.0, up to one event a
	// second per update) is a trace, not an operator's event.
	if ev.Kind == softwareupdate.UpdateTransferProgress {
		level = slog.LevelDebug
	}
	if ev.Err != nil {
		attrs = append(attrs, slog.Any("error", ev.Err))
		// A consent store that fails may give a withdrawn consent again after
		// a restart (softwareupdate.UpdateConsentStoreFailed).
		if ev.Kind == softwareupdate.UpdateFailed || ev.Kind == softwareupdate.UpdateConsentStoreFailed {
			level = slog.LevelWarn
		}
	}
	o.log.LogAttrs(ctx, level, "fabricserver.ota.update", attrs...)
}

// cached is the update the cache holds for the node.
func (o *otaService) cached(nodeID datatype.NodeID) (softwareupdate.SoftwareUpdateInfo, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	info, ok := o.available[nodeID]
	return info, ok
}

// generation is the cache's invalidation count; a check reads it before
// it asks the manager and hands it to remember.
func (o *otaService) generation() uint64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.gen
}

// remember caches a check's result, unless the cache was invalidated
// since gen (an upload raced the check: its result may miss the new
// image) or the service closed.
func (o *otaService) remember(nodeID datatype.NodeID, info softwareupdate.SoftwareUpdateInfo, gen uint64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.closed && o.gen == gen {
		o.available[nodeID] = info
	}
}

// invalidate drops the cached updates of a product when an image of it was
// stored: the next check asks the manager again — invalidateAvailableUpdates
// (ControllerCommandHandler.ts:3293-3299).
func (o *otaService) invalidate(vid datatype.VendorID, pid uint16) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.gen++
	for id, info := range o.available {
		if info.VendorID == vid && info.ProductID == pid {
			delete(o.available, id)
		}
	}
}

// close stops following the manager and releases every upload
// reservation, its staged file removed.
func (o *otaService) close() {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.closed = true
	ids := make([]string, 0, len(o.uploads))
	for id := range o.uploads {
		ids = append(ids, id)
	}
	o.mu.Unlock()
	o.stop()
	for _, id := range ids {
		o.release(id)
	}
}

// otaService is the OTA push Start bound; nil before, and for a backend
// without one.
func (s *Server) otaService() *otaService {
	if r := s.backend.Load(); r != nil {
		return r.ota
	}
	return nil
}

// softwareVersion is matterjs-server's MatterSoftwareVersion
// (packages/ws-client/src/models/model.ts:1829-1839): firmware_information
// is never sent, release_notes_url only when known.
type softwareVersion struct {
	VID                          uint16 `json:"vid"`
	PID                          uint16 `json:"pid"`
	SoftwareVersion              uint32 `json:"software_version"`
	SoftwareVersionString        string `json:"software_version_string"`
	MinApplicableSoftwareVersion uint32 `json:"min_applicable_software_version"`
	MaxApplicableSoftwareVersion uint32 `json:"max_applicable_software_version"`
	ReleaseNotesURL              string `json:"release_notes_url,omitempty"`
	UpdateSource                 string `json:"update_source"`
}

// wireUpdate is #convertToMatterSoftwareVersion
// (ControllerCommandHandler.ts:3304-3320): the minimum applicable version
// 0, the maximum the version below the update's, the source main-net-dcl,
// test-net-dcl or local.
func wireUpdate(info softwareupdate.SoftwareUpdateInfo) softwareVersion {
	return softwareVersion{
		VID: uint16(info.VendorID), PID: info.ProductID, SoftwareVersion: info.SoftwareVersion,
		SoftwareVersionString: info.SoftwareVersionString, MaxApplicableSoftwareVersion: info.SoftwareVersion - 1,
		ReleaseNotesURL: info.ReleaseNotesURL, UpdateSource: updateSource(info.Source),
	}
}

// updateSource is UpdateSource (packages/ws-client/src/models/model.ts:1823-1827)
// of a go-fabric source.
func updateSource(source dcl.Source) string {
	switch source {
	case dcl.SourceProduction:
		return "main-net-dcl"
	case dcl.SourceTest:
		return "test-net-dcl"
	case dcl.SourceLocal:
	}
	return "local"
}
