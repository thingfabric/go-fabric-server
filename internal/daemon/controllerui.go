// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric-ui/fabricui/gofabric"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/softwareupdate"
	"thingfabric.dev/go-fabric/controller/topology"

	"thingfabric.dev/go-fabric-server/controllerapi"
)

// controllerSource is the controller pages' source (go-fabric-ui 0.13.0,
// docs/embedding.md "The controller family"): go-fabric-ui's adapter over
// the daemon's controller, with the controller half's credential store,
// pairing template and fabric label, so the pages and /ws see one list,
// one policy and one label. hooks are the adapter's, which ControllerOf
// registers on the controller's registry before its nodes start; topo is the graph
// /ws's get_network_topology answers from too, so GET
// /controller/topology and the pages' topology_changed show the same one
// (hooks.Close releases the adapter's subscription to it). codes serves
// the onboarding inventory (--controller-keep-onboarding-codes): the
// codes controller.Config.KeepOnboardingCodes keeps, to an admin only.
// images is the OTA image store the daemon hands to
// controller.OTAConfig.Images (otaWiring.images), so the Updates tab lists
// the images uploaded over /ota-upload (go-fabric-ui 0.19.0,
// capabilities.update_images); nil without OTA (--disable-ota), where the
// tab hides its images section.
//
// reports is the controller's diagnostic report source /ws serves too
// (controllerReports): the pages list and cut the same reports, the
// server's own kind among them.
func controllerSource(ctrl *controller.Controller, topo *topology.Service, api *controllerapi.Server, hooks *gofabric.Hooks, images *softwareupdate.Images, codes bool, reports fabricui.DiagnosticReportSource, log *slog.Logger) fabricui.ControllerSource {
	src := gofabric.ControllerOf(ctrl, gofabric.ControllerOptions{
		Hooks:           hooks,
		Credentials:     credentialStore{api},
		Pair:            api.PairOptions(),
		Logger:          log,
		Topology:        topo,
		OnboardingCodes: codes,
		Images:          images,
	})
	return labelled{ControllerSource: src, api: api, reports: reports}
}

// labelled is the adapter with the controller half's fabric label (every
// other method, the onboarding inventory's included, is the adapter's): a
// label set on the pages is stored in server.json as set_default_fabric_label
// stores it, so the next start does not push the old one back, and a
// pinned --default-fabric-label refuses it (409).
type labelled struct {
	fabricui.ControllerSource
	api     *controllerapi.Server
	reports fabricui.DiagnosticReportSource
}

// DiagnosticReports is the daemon's controller report source, in place of
// the adapter's: the one /ws answers from, with the server's own kind.
func (l labelled) DiagnosticReports() fabricui.DiagnosticReportSource {
	if l.reports == nil {
		return l.ControllerSource.DiagnosticReports()
	}
	return l.reports
}

func (l labelled) SetFabricLabel(ctx context.Context, label string) error {
	if err := l.api.SetFabricLabel(ctx, label); err != nil {
		if errors.Is(err, controllerapi.ErrLabelPinned) {
			return fmt.Errorf("%w: --default-fabric-label pins the label", fabricui.ErrConflict)
		}
		return err
	}
	return nil
}

// credentialStore is the controller half's settings store (server.json:
// set_wifi_credentials, set_thread_dataset, get_all_credentials) as
// go-fabric-ui's credential store: one list for the pages and /ws.
type credentialStore struct{ api *controllerapi.Server }

var _ gofabric.Credentials = credentialStore{}

func (c credentialStore) List(context.Context) ([]fabricui.Credential, error) {
	cs := c.api.Credentials()
	out := make([]fabricui.Credential, 0, len(cs))
	for _, e := range cs {
		out = append(out, fabricui.Credential{Kind: fabricui.CredentialKind(e.Kind), ID: e.ID, Name: e.Name, Default: e.Default, Dataset: threadIdentity(e.Dataset)})
	}
	return out, nil
}

// threadIdentity is a stored dataset's identity for the pages, nil for a Wi-Fi
// entry. They have one word for bytes that cannot be trusted, whether they
// decode or not.
func threadIdentity(d *controllerapi.DatasetIdentity) *fabricui.ThreadDatasetIdentity {
	switch {
	case d == nil:
		return nil
	case d.Unreadable || d.Damaged:
		return &fabricui.ThreadDatasetIdentity{Damaged: true}
	}
	out := &fabricui.ThreadDatasetIdentity{Channel: d.Channel, PANID: d.PANID, ExtPANID: d.ExtPANID}
	if _, valid := d.ActiveSeconds(); valid {
		out.ActiveTimestamp = d.ActiveTimestamp
	}
	return out
}

func (c credentialStore) SetWiFi(_ context.Context, id, ssid, passphrase string) error {
	return credentialError(c.api.SetWiFiCredential(id, ssid, passphrase))
}

func (c credentialStore) SetThread(ctx context.Context, id string, dataset []byte) (warning string, err error) {
	warning, err = c.api.SetThreadDataset(ctx, id, dataset)
	return warning, credentialError(err)
}

func (c credentialStore) Remove(_ context.Context, kind fabricui.CredentialKind, id string) error {
	return credentialError(c.api.RemoveCredential(string(kind), id))
}

func (c credentialStore) WiFi(_ context.Context, id string) (ssid, passphrase string, ok bool) {
	return c.api.WiFiCredential(id)
}

// Thread is asked for once per commissioning that names the entry.
func (c credentialStore) Thread(ctx context.Context, id string) ([]byte, bool) {
	return c.api.CommissioningDataset(ctx, id)
}

// credentialError maps the store's errors to the port's kinds.
func credentialError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, controllerapi.ErrInvalidCredential):
		return fmt.Errorf("%w: %w", fabricui.ErrInvalidCredential, err)
	case errors.Is(err, controllerapi.ErrUnknownCredential):
		return fmt.Errorf("%w: %w", fabricui.ErrUnknownCredential, err)
	}
	return err
}
