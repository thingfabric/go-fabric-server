// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/softwareupdate"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/otastore"
	"thingfabric.dev/go-fabric-server/protocol"
)

// restartApplier applies an update as a product does: it restarts the
// device into the new version (go-fabric cluster/core OtaApplier: "A
// product restarts into the new version, after which Start reports it
// applied").
type restartApplier struct {
	version *atomic.Uint32
	dev     atomic.Pointer[fabrictest.Device]
	ctx     context.Context
	applied atomic.Uint32
}

func (a *restartApplier) RequestUserConsent(context.Context, uint32, string) (bool, error) {
	return true, nil
}

func (a *restartApplier) ApplyUpdate(_ context.Context, version uint32, _ string) error {
	a.applied.Store(version)
	a.version.Store(version)
	go func() { _ = a.dev.Load().Restart(a.ctx) }()
	return nil
}

// TestOTAEndToEnd (brief S17 §7): a commissioned device with an OTA
// requestor; a local image uploaded through initiate_ota_upload and POST
// /ota-upload/<id> is found by check_node_update (a second upload of the
// product drops the cached answer), update_node pushes it,
// the device restarts into it and reports the new SoftwareVersion; the
// image store keeps the image for a second start. The server runs as the
// daemon without --enable-test-net-dcl: an upload needs no test images
// (decision 77).
func TestOTAEndToEnd(t *testing.T) {
	var version atomic.Uint32
	version.Store(1)
	applier := &restartApplier{version: &version}
	devDir := t.TempDir()
	otaDir := filepath.Join(t.TempDir(), "ota")
	e := newEnv(t, envOptions{ota: true, otaDir: otaDir, otaProductionOnly: true, device: func(cfg *node.Config) {
		v := version.Load()
		cfg.BasicInformation.SoftwareVersion = v
		cfg.BasicInformation.SoftwareVersionString = "v" + strconv.FormatUint(uint64(v), 10) + ".0"
		delay := 10 * time.Millisecond
		cfg.OTA = &node.OTAConfig{Dir: devDir, Applier: applier, AnnouncedUpdateQueryDelay: &delay}
	}})
	applier.dev.Store(e.dev)
	applier.ctx = e.ctx
	if !slices.Contains(e.client.ServerInfo().Capabilities, "update_node") {
		t.Fatal("the OTA commands are not in capabilities with the OTA push")
	}
	n := e.commission()
	args := map[string]any{"node_id": n.NodeID}

	// Nothing stored yet: no update, and none to push.
	var none json.RawMessage
	if err := e.client.Call(e.ctx, "check_node_update", args, &none); err != nil || string(none) != "null" {
		t.Fatalf("check_node_update before the upload = %s, %v; want null", none, err)
	}
	wantCode(t, e.client.Call(e.ctx, "update_node", map[string]any{"node_id": n.NodeID, "software_version": 2}, nil), protocol.UpdateError, "No update available for this node")

	tk := e.initiateUpload()
	if len(tk.UploadID) != 32 || tk.ExpiresIn != 60 || tk.MaxSize != controllerapi.DefaultOTAUploadSize {
		t.Fatalf("ticket %+v", tk)
	}
	status, body := e.post(http.MethodPost, "/ota-upload/"+tk.UploadID, otaImage(t, 2), map[string]string{"Content-Type": "application/octet-stream"})
	if status != http.StatusOK || body["update_source"] != "local" || body["software_version"] != float64(2) ||
		body["min_applicable_software_version"] != float64(0) || body["max_applicable_software_version"] != float64(1) {
		t.Fatalf("upload: %d %v", status, body)
	}
	// The id is spent.
	if status, body := e.post(http.MethodPost, "/ota-upload/"+tk.UploadID, otaImage(t, 2), nil); status != http.StatusBadRequest || body["error_code"] != float64(protocol.OtaUploadError) {
		t.Fatalf("a spent id: %d %v", status, body)
	}

	var found softwareVersion
	if err := e.client.Call(e.ctx, "check_node_update", args, &found); err != nil {
		t.Fatalf("check_node_update: %v", err)
	}
	if found.SoftwareVersion != 2 || found.SoftwareVersionString != "v2.0" || found.UpdateSource != "local" ||
		found.VID != 0xFFF1 || found.PID != 0x8001 || found.MaxApplicableSoftwareVersion != 1 || found.ReleaseNotesURL != nil {
		t.Fatalf("check_node_update = %+v", found)
	}
	// An upload of the product drops the cached update: the next check
	// finds the newer image (invalidateAvailableUpdates).
	tk = e.initiateUpload()
	if status, body := e.post(http.MethodPost, "/ota-upload/"+tk.UploadID, otaImage(t, 3), nil); status != http.StatusOK {
		t.Fatalf("second upload: %d %v", status, body)
	}
	if err := e.client.Call(e.ctx, "check_node_update", args, &found); err != nil || found.SoftwareVersion != 3 || found.MaxApplicableSoftwareVersion != 2 {
		t.Fatalf("check_node_update after the second upload = %+v, %v", found, err)
	}

	// The version as a string of digits, as Home Assistant may send it;
	// another string is refused (decision D1).
	wantCode(t, e.client.Call(e.ctx, "update_node", map[string]any{"node_id": n.NodeID, "software_version": "2.0"}, nil), protocol.InvalidArguments, `"2.0"`)
	var pushed softwareVersion
	if err := e.client.Call(e.ctx, "update_node", map[string]any{"node_id": n.NodeID, "software_version": "3"}, &pushed); err != nil {
		t.Fatalf("update_node: %v", err)
	}
	if pushed != found {
		t.Fatalf("update_node = %+v, want %+v", pushed, found)
	}
	// The device applies and restarts into version 3. The server learns
	// the new SoftwareVersion when go-fabric's default subscription is
	// established again: the restart's CloseSession ends it at once
	// (fabrictest/device.go:459-465 at v0.34.0), its first re-subscribe
	// may find the device still building its node — longer than a second
	// under -race on a loaded runner (fabrictest/device.go:211-217) — and the
	// following attempts wait on the sustained schedule: 15 s, doubling,
	// a quarter of jitter (client/interaction/sustained.go:44-56), so
	// after the loss at most 18.75 s, then 56.25 s, then 131.25 s. A
	// bound under that schedule makes the test depend on the runner's
	// speed (CI run 47557478270, windows, 90 s); the bound covers three
	// retries after the device is back. Nothing of the server is on this
	// path: its node cache follows the controller's.
	upBy := time.Now().Add(60 * time.Second)
	for applier.applied.Load() != 3 || !e.dev.Running() {
		if time.Now().After(upBy) {
			t.Fatalf("the device did not restart into version 3 (applied %d, running %v)", applier.applied.Load(), e.dev.Running())
		}
		time.Sleep(50 * time.Millisecond)
	}
	up := time.Now()
	deadline := up.Add(150 * time.Second)
	for {
		got, err := e.client.GetNode(e.ctx, n.NodeID)
		if err == nil && fmt.Sprint(got.Attributes["0/40/9"]) == "3" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the node does not report SoftwareVersion 3 %v after the device's restart (available %v): %v",
				time.Since(up).Round(time.Second), got.Available, got.Attributes["0/40/9"])
		}
		time.Sleep(100 * time.Millisecond)
	}
	if applier.applied.Load() != 3 {
		t.Fatalf("applied %d, want 3", applier.applied.Load())
	}

	// A second start keeps the image.
	store, err := otastore.Open(otaDir)
	if err != nil {
		t.Fatal(err)
	}
	images := softwareupdate.NewImages(softwareupdate.ImagesConfig{Blobs: store})
	if got := images.Find(e.ctx, softwareupdate.FindOptions{}); len(got) != 2 || got[0].Mode != softwareupdate.ModeLocal {
		t.Fatalf("the store after a restart holds %+v", got)
	}
}

// TestOTATestImagesNeedTheFlag: a stored test-net image is offered only
// with test images (the daemon with --enable-test-net-dcl); an uploaded
// (local) image needs no flag (TestOTAEndToEnd, decision 77).
func TestOTATestImagesNeedTheFlag(t *testing.T) {
	for _, flag := range []bool{false, true} {
		t.Run(fmt.Sprintf("test-net=%v", flag), func(t *testing.T) {
			devDir := t.TempDir()
			e := newEnv(t, envOptions{ota: true, otaProductionOnly: !flag, device: func(cfg *node.Config) {
				// go-fabric v0.36.0 requires an applier; the test only checks.
				cfg.OTA = &node.OTAConfig{Dir: devDir, Applier: checkOnlyApplier{}}
			}})
			n := e.commission()
			img := otaImage(t, 2)
			info, err := softwareupdate.UpdateInfoFromImage(bytes.NewReader(img), softwareupdate.LocalImageOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.otaImages.Store(e.ctx, img, softwareupdate.ModeTest, &info); err != nil {
				t.Fatal(err)
			}
			var got json.RawMessage
			if err := e.client.Call(e.ctx, "check_node_update", map[string]any{"node_id": n.NodeID}, &got); err != nil {
				t.Fatalf("check_node_update: %v", err)
			}
			if !flag {
				if string(got) != "null" {
					t.Fatalf("check_node_update without the flag = %s; want null", got)
				}
				// The positive control: the same check finds a stored local
				// image (version 3), so the null above is the test image's.
				img := otaImage(t, 3)
				info, err := softwareupdate.UpdateInfoFromImage(bytes.NewReader(img), softwareupdate.LocalImageOptions{})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := e.otaImages.Store(e.ctx, img, softwareupdate.ModeLocal, &info); err != nil {
					t.Fatal(err)
				}
				var local softwareVersion
				if err := e.client.Call(e.ctx, "check_node_update", map[string]any{"node_id": n.NodeID}, &local); err != nil ||
					local.SoftwareVersion != 3 || local.UpdateSource != "local" {
					t.Fatalf("check_node_update of a local image without the flag = %+v, %v", local, err)
				}
				return
			}
			var found softwareVersion
			if err := json.Unmarshal(got, &found); err != nil || found.SoftwareVersion != 2 || found.UpdateSource != "test-net-dcl" {
				t.Fatalf("check_node_update with the flag = %s, %v", got, err)
			}
		})
	}
}

// checkOnlyApplier is the applier of a device whose updates are only
// checked for: it consents to none and applies none.
type checkOnlyApplier struct{}

func (checkOnlyApplier) RequestUserConsent(context.Context, uint32, string) (bool, error) {
	return false, nil
}

func (checkOnlyApplier) ApplyUpdate(context.Context, uint32, string) error {
	return errors.New("checkOnlyApplier applies no update")
}

// blockingApplier holds a device in ApplyUpdate until the test ends, so
// an update it consented to stays under way across a controller restart.
type blockingApplier struct {
	applying chan uint32
	release  chan struct{}
}

func (a *blockingApplier) RequestUserConsent(context.Context, uint32, string) (bool, error) {
	return true, nil
}

func (a *blockingApplier) ApplyUpdate(ctx context.Context, version uint32, _ string) error {
	select {
	case a.applying <- version:
	default:
	}
	select {
	case <-a.release:
	case <-ctx.Done():
	}
	return nil
}

// TestOTAConsentSurvivesRestart (brief S18 §6, decision 73): the consent
// update_node gives is kept in the controller's database (go-fabric
// v0.35.0, settings key controller.ota.consents) and is the manager's
// again after a restart of the controller half on the same database and
// image store.
func TestOTAConsentSurvivesRestart(t *testing.T) {
	applier := &blockingApplier{applying: make(chan uint32, 1), release: make(chan struct{})}
	t.Cleanup(func() { close(applier.release) })
	delay := 10 * time.Millisecond
	devDir := t.TempDir()
	r := newLifeRigWith(t, fabrictest.Topology{Configure: func(cfg *node.Config) {
		cfg.BasicInformation.SoftwareVersion = 1
		cfg.BasicInformation.SoftwareVersionString = "v1.0"
		cfg.OTA = &node.OTAConfig{Dir: devDir, Applier: applier, AnnouncedUpdateQueryDelay: &delay}
	}})
	dev := r.dev
	otaDir := filepath.Join(t.TempDir(), "ota")
	start := func() (*lifeRun, *softwareupdate.Images) {
		t.Helper()
		store, err := otastore.Open(otaDir)
		if err != nil {
			t.Fatal(err)
		}
		images := softwareupdate.NewImages(softwareupdate.ImagesConfig{Blobs: store, Logger: logger()})
		run := r.startWith(func(cfg *controller.Config) {
			cfg.OTA = &controller.OTAConfig{Images: images, AllowLocalImages: true}
		}, func(ctrl *controller.Controller, s *controllerapi.Services) {
			s.OTA = &controllerapi.OTA{Manager: ctrl.SoftwareUpdates(), Images: images, UploadDir: store.UploadDir()}
		})
		return run, images
	}
	first, images := start()
	payload, err := dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	n, err := first.client.CommissionWithCode(r.ctx, payload.QR, true)
	if err != nil {
		t.Fatalf("commission_with_code: %v", err)
	}
	img := otaImage(t, 2)
	info, err := softwareupdate.UpdateInfoFromImage(bytes.NewReader(img), softwareupdate.LocalImageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := images.Store(r.ctx, img, softwareupdate.ModeLocal, &info); err != nil {
		t.Fatal(err)
	}
	// The manager offers an update once the controller's cache holds the
	// node's requestor cluster, subscribed (go-fabric
	// controller/softwareupdate/announcements.go:251-272 at v0.35.0): the
	// check is asked until it finds the update.
	deadline := time.Now().Add(30 * time.Second)
	for {
		var got json.RawMessage
		if err := first.client.Call(r.ctx, "check_node_update", map[string]any{"node_id": n.NodeID}, &got); err != nil {
			t.Fatalf("check_node_update: %v", err)
		}
		if string(got) != "null" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("check_node_update finds no update for the node")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := first.client.Call(r.ctx, "update_node", map[string]any{"node_id": n.NodeID, "software_version": 2}, nil); err != nil {
		t.Fatalf("update_node: %v", err)
	}
	peer, ok := first.ctrl.Registry().GetByAddress(first.ctrl.Fabric().AddressOf(datatype.NodeID(n.NodeID))).PeerAddress()
	if !ok || !first.ctrl.SoftwareUpdates().HasConsent(peer, 2) {
		t.Fatalf("no consent after update_node (%v)", ok)
	}
	// The device holds the image and applies it, never finishing.
	select {
	case v := <-applier.applying:
		if v != 2 {
			t.Fatalf("applying %d, want 2", v)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the device did not reach ApplyUpdate")
	}
	first.stop()

	again, _ := start()
	m := again.ctrl.SoftwareUpdates()
	if !m.HasConsent(peer, 2) {
		t.Fatal("the consent is gone after the restart")
	}
	// A consent removed is removed on disk too: the next start has none.
	m.RemoveConsent(peer, 2)
	again.stop()
	if third, _ := start(); third.ctrl.SoftwareUpdates().HasConsent(peer, 0) {
		t.Error("a removed consent is back after a restart")
	}
}
