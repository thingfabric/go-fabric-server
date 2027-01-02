// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"fmt"
	"log/slog"
	"path/filepath"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/softwareupdate"
	"thingfabric.dev/go-fabric/dcl"

	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/otastore"
)

// otaDir is the image store's directory under --storage-path.
const otaDir = "ota"

// dclClient is the production ledger's client the daemon shares between
// get_vendor_names and the OTA push's ledger lookups; nil with
// --dcl-offline, which asks no ledger.
func dclClient(c Config, log *slog.Logger) *dcl.Client {
	if c.DCLOffline {
		return nil
	}
	l := dcl.NewClient(dcl.ProductionURL)
	l.Logger = log
	return l
}

// checkOTAFlags refuses negative upload bounds; 0 is the default.
func checkOTAFlags(c Config) error {
	if c.OTAUploadMaxInFlight < 0 {
		return fmt.Errorf("--ota-upload-max-in-flight %d is negative", c.OTAUploadMaxInFlight)
	}
	if c.OTAUploadMaxSizeMB < 0 {
		return fmt.Errorf("--ota-upload-max-size-mb %d is negative", c.OTAUploadMaxSizeMB)
	}
	return nil
}

// otaWiring is the OTA push the daemon composes: the image
// store under --storage-path/ota, go-fabric's store over it
// with the ledgers, and the controller's OTA configuration.
type otaWiring struct {
	config *controller.OTAConfig
	store  *otastore.Store
	images *softwareupdate.Images
	c      Config
}

// openOTA opens the image store and builds the controller's OTA
// configuration; nil with --disable-ota. The ledgers are
// the production one through ledger and, with --enable-test-net-dcl, the
// test net, whose images are then offered (AllowTestImages); none with
// --dcl-offline. The uploaded (local) images are offered whenever OTA is
// on (AllowLocalImages): the upload is the user's own act.
// With --disable-auto-subscription the manager checks on request only
// (check_node_update, update_node), as matterjs-server's
// ServerSoftwareUpdateManager with checkOnRequestOnly
// (packages/ws-controller/src/controller/ServerSoftwareUpdateManager.ts:9-25
// at 8e5c5ea4): go-fabric's softwareupdate.CheckOnRequestOnly schedules no
// check (controller/softwareupdate/check_policy.go:45-56 at v0.35.0).
func openOTA(c Config, ledger *dcl.Client, log *slog.Logger) (*otaWiring, error) {
	if c.DisableOTA {
		return nil, nil
	}
	store, err := otastore.Open(filepath.Join(c.StoragePath, otaDir))
	if err != nil {
		return nil, fmt.Errorf("OTA image store: %w", err)
	}
	if err := store.Orphans(); err != nil {
		log.Warn("fabricserver.ota.leftover_kept", slog.Any("error", err), slog.String("reason", "files of an earlier run take up space there: remove them"))
	}
	icfg := softwareupdate.ImagesConfig{Blobs: store, Logger: log}
	if !c.DCLOffline {
		v := &dcl.OTAVersions{Client: ledger, Logger: log}
		if c.EnableTestNetDCL {
			test := dcl.NewClient(dcl.TestNetURL)
			test.Logger = log
			v.TestClient = test
		}
		icfg.Ledger = v
	}
	images := softwareupdate.NewImages(icfg)
	cfg := &controller.OTAConfig{Images: images, AllowTestImages: c.EnableTestNetDCL, AllowLocalImages: true}
	if c.DisableAutoSubscription {
		cfg.UpdateCheck = softwareupdate.CheckOnRequestOnly()
	}
	return &otaWiring{config: cfg, store: store, images: images, c: c}, nil
}

// imageStore is the image store the controller's OTA configuration
// offers from, for the controller pages' Updates tab; nil without OTA.
func (w *otaWiring) imageStore() *softwareupdate.Images {
	if w == nil {
		return nil
	}
	return w.images
}

// services is the OTA push the controller half answers from; nil without
// one.
func (w *otaWiring) services(ctrl *controller.Controller) *controllerapi.OTA {
	if w == nil {
		return nil
	}
	return &controllerapi.OTA{
		Manager: ctrl.SoftwareUpdates(), Images: w.images, UploadDir: w.store.UploadDir(),
		MaxUploadsInFlight: w.c.OTAUploadMaxInFlight, MaxUploadSize: int64(w.c.OTAUploadMaxSizeMB) << 20,
	}
}
