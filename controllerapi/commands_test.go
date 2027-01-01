// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric/client/handshake"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/commissioner"
	"thingfabric.dev/go-fabric/diagreport"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

// wantCode fails unless err is a protocol error with code (and, when
// details is not empty, details containing it).
func wantCode(t *testing.T, err error, code protocol.ErrorCode, details string) *protocol.Error {
	t.Helper()
	var pe *protocol.Error
	if !errors.As(err, &pe) {
		t.Fatalf("want error %d, got %v", code, err)
	}
	if pe.ErrorCode != code || !strings.Contains(pe.Details, details) {
		t.Fatalf("want error %d (%q), got %d %q", code, details, pe.ErrorCode, pe.Details)
	}
	return pe
}

// TestNodeCommands runs the node-targeted commands against a commissioned
// light, one subtest each.
func TestNodeCommands(t *testing.T) {
	e := newEnv(t, envOptions{})
	n := e.commission()
	id := n.NodeID
	ep := e.lightEndpoint()
	ctx := e.ctx

	t.Run("get_nodes", func(t *testing.T) {
		nodes, err := e.client.GetNodes(ctx, false)
		if err != nil || len(nodes) != 1 || nodes[0].NodeID != id {
			t.Fatalf("%+v %v", nodes, err)
		}
		if _, err := e.client.GetNodes(ctx, true); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("read", func(t *testing.T) {
		rep, err := e.client.Read(ctx, id, []string{fmt.Sprintf("%d/6/0", ep), fmt.Sprintf("%d/6/9999", ep)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Attributes[fmt.Sprintf("%d/6/0", ep)] != false {
			t.Fatalf("attributes %v", rep.Attributes)
		}
		if _, ok := rep.AttributeStatus[fmt.Sprintf("%d/6/9999", ep)]; !ok {
			t.Fatalf("attribute_status %v: an unsupported attribute answers a status", rep.AttributeStatus)
		}
		if len(rep.DataVersions) == 0 {
			t.Fatal("data_versions missing")
		}
		_, err = e.client.Read(ctx, id, []string{"1/x/0"}, nil)
		wantCode(t, err, protocol.InvalidArguments, "neither a number")
		_, err = e.client.Read(ctx, id, nil, nil)
		wantCode(t, err, protocol.InvalidArguments, "at least one")
	})
	t.Run("write_attribute", func(t *testing.T) {
		res, err := e.client.WriteAttribute(ctx, id, fmt.Sprintf("%d/6/16385", ep), 10)
		if err != nil || len(res) != 1 || res[0].Status != 0 || res[0].Path.AttributeID != 16385 {
			t.Fatalf("%+v %v", res, err)
		}
		raw, err := e.client.CallRaw(ctx, "write_attribute", map[string]any{"node_id": id, "attribute_path": fmt.Sprintf("%d/6/16385", ep), "value": 3})
		if err != nil || !strings.Contains(string(raw), `"Path":{"EndpointId":`) || !strings.Contains(string(raw), `"AttributeId":16385}`) || !strings.Contains(string(raw), `"Status":0`) {
			t.Fatalf("raw %s %v", raw, err)
		}
		_, err = e.client.WriteAttribute(ctx, id, fmt.Sprintf("%d/*/0", ep), true)
		wantCode(t, err, protocol.InvalidArguments, "wildcard")
		res, err = e.client.WriteAttribute(ctx, id, fmt.Sprintf("%d/6/0", ep), true)
		if err != nil || len(res) != 1 || res[0].Status == 0 {
			t.Fatalf("a write of the read-only OnOff: %+v %v", res, err)
		}
	})
	t.Run("device_command", func(t *testing.T) {
		if _, err := e.client.DeviceCommand(ctx, id, ep, uint32(onoffdef.ClusterID), "Toggle", nil); err != nil {
			t.Fatal(err)
		}
		_, err := e.client.DeviceCommand(ctx, id, ep, uint32(onoffdef.ClusterID), "explode", nil)
		wantCode(t, err, protocol.InvalidArguments, "no command")
		_, err = e.client.DeviceCommand(ctx, id, ep, uint32(onoffdef.ClusterID), "OffWithEffect", map[string]any{"bogus": 1})
		wantCode(t, err, protocol.InvalidArguments, "")
		// A command the endpoint does not serve answers the device's status.
		_, err = e.client.DeviceCommand(ctx, id, ep, 8, "MoveToLevel", map[string]any{"level": 1, "transitionTime": 0, "optionsMask": 0, "optionsOverride": 0})
		pe := wantCode(t, err, protocol.UnknownError, "")
		if pe.Status == nil {
			t.Fatalf("a device status carries status: %+v", pe)
		}
	})
	t.Run("interview_node", func(t *testing.T) {
		if err := e.client.InterviewNode(ctx, id); err != nil {
			t.Fatal(err)
		}
		e.waitEvent(e.client, "node_updated", nil)
	})
	t.Run("ping_node", func(t *testing.T) {
		res, err := e.client.PingNode(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for ip, ok := range res {
			if !ok {
				t.Fatalf("%s unreachable: %v", ip, res)
			}
		}
	})
	t.Run("ping_node details", func(t *testing.T) {
		res, err := e.client.PingNodeAddresses(ctx, id, 2)
		if err != nil || len(res) == 0 {
			t.Fatalf("%+v %v", res, err)
		}
		for _, r := range res {
			if !r.Reachable || r.RoundTripMS == nil || *r.RoundTripMS < 0 || r.Port == 0 || r.Error != "" {
				t.Fatalf("%+v: want reachable with a round trip and a port", r)
			}
		}
	})
	t.Run("get_node_ip_addresses", func(t *testing.T) {
		if _, err := e.client.GetNodeIPAddresses(ctx, id); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("get_matter_fabrics", func(t *testing.T) {
		fabrics, err := e.client.GetMatterFabrics(ctx, id)
		if err != nil || len(fabrics) != 1 {
			t.Fatalf("%v %v", fabrics, err)
		}
		if fmt.Sprint(fabrics[0]["fabric_id"]) != fmt.Sprint(e.client.ServerInfo().FabricID) {
			t.Fatalf("fabric %v, server_info %d", fabrics[0], e.client.ServerInfo().FabricID)
		}
	})
	t.Run("remove_matter_fabric", func(t *testing.T) {
		// A fabric index the node does not have: the node refuses it in
		// its NOCResponse, and so does the command.
		err := e.client.RemoveMatterFabric(ctx, id, 9)
		wantCode(t, err, protocol.UnknownError, "InvalidFabricIndex")
		err = e.client.Call(ctx, "remove_matter_fabric", map[string]any{"node_id": id}, nil)
		wantCode(t, err, protocol.InvalidArguments, "fabric_index")
	})
	t.Run("open_commissioning_window", func(t *testing.T) {
		w, err := e.client.OpenCommissioningWindow(ctx, id, 300)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"setup_pin_code", "setup_manual_code", "setup_qr_code", "discriminator", "vendor_id", "product_id", "commissioning_timeout"} {
			if _, ok := w[k]; !ok {
				t.Fatalf("the window lacks %s: %v", k, w)
			}
		}
		if fmt.Sprint(w["commissioning_timeout"]) != "300" || !strings.HasPrefix(fmt.Sprint(w["setup_qr_code"]), "MT:") {
			t.Fatalf("window %v", w)
		}
		// The window's QR code decodes to the passcode it names.
		var p struct {
			Payloads []struct {
				SetupPinCode  uint32 `json:"setup_pin_code"`
				Discriminator uint16 `json:"discriminator"`
			} `json:"payloads"`
		}
		if err := e.client.Call(ctx, "parse_onboarding_payload", map[string]any{"code": w["setup_qr_code"]}, &p); err != nil || len(p.Payloads) != 1 ||
			fmt.Sprint(p.Payloads[0].SetupPinCode) != fmt.Sprint(w["setup_pin_code"]) || fmt.Sprint(p.Payloads[0].Discriminator) != fmt.Sprint(w["discriminator"]) {
			t.Fatalf("the window's QR code %+v %v", p, err)
		}
		err = e.client.Call(ctx, "open_commissioning_window", map[string]any{"node_id": id, "timeout": 0}, nil)
		wantCode(t, err, protocol.InvalidArguments, "positive number of seconds")
		_, err = e.client.OpenCommissioningWindow(ctx, 4242, 300)
		wantCode(t, err, protocol.NodeNotExists, "")
	})
	t.Run("batched_device_commands", func(t *testing.T) {
		// Off first, so the batched On changes the attribute and a report
		// follows: device_command's Toggle left the light on, and its
		// attribute_updated may have been passed over while interview_node
		// waited for node_updated — an On of a light already on reports
		// nothing.
		if _, err := e.client.DeviceCommand(ctx, id, ep, uint32(onoffdef.ClusterID), "Off", nil); err != nil {
			t.Fatal(err)
		}
		var res []map[string]any
		err := e.client.Call(ctx, "batched_device_commands", map[string]any{"node_id": id, "commands": []any{
			map[string]any{"endpoint_id": ep, "cluster_id": 6, "command_name": "On", "payload": map[string]any{}},
		}}, &res)
		if err != nil || len(res) != 1 || fmt.Sprint(res[0]["status"]) != "0" {
			t.Fatalf("%v %v", res, err)
		}
		e.waitEvent(e.client, "attribute_updated", func(raw json.RawMessage) bool { return strings.Contains(string(raw), fmt.Sprintf(`"%d/6/0",true`, ep)) })
		many := make([]any, 300)
		for i := range many {
			many[i] = map[string]any{"endpoint_id": ep, "cluster_id": 6, "command_name": "Toggle"}
		}
		err = e.client.Call(ctx, "batched_device_commands", map[string]any{"node_id": id, "commands": many}, nil)
		wantCode(t, err, protocol.InvalidArguments, "per invoke")
		for _, bad := range []struct {
			cmds any
			want string
		}{
			{[]any{}, "non-empty commands list"},
			{[]any{1}, "command 0 must be an object"},
			{[]any{map[string]any{"cluster_id": 6, "command_name": "On"}}, "needs endpoint_id"},
			{[]any{map[string]any{"endpoint_id": ep, "cluster_id": 6, "command_name": "Fly"}}, `Command "Fly" does not exist`},
			{[]any{map[string]any{"endpoint_id": ep, "cluster_id": uint32(0xFFF1FC01), "command_name": "On"}}, "unknown"},
			{[]any{map[string]any{"endpoint_id": ep, "cluster_id": 8, "command_name": "MoveToLevel", "payload": map[string]any{"level": "x"}}}, "Invalid command fields"},
		} {
			err := e.client.Call(ctx, "batched_device_commands", map[string]any{"node_id": id, "commands": bad.cmds}, nil)
			wantCode(t, err, protocol.InvalidArguments, bad.want)
		}
	})
	t.Run("subscribe outside the mode", func(t *testing.T) {
		_, err := e.client.Subscribe(ctx, id, []string{"1/6/0"}, 0, 10)
		wantCode(t, err, protocol.InvalidArguments, "--disable-auto-subscription")
		wantCode(t, e.client.Unsubscribe(ctx, id, 1), protocol.InvalidArguments, "--disable-auto-subscription")
		for _, cmd := range []string{"enable_auto_subscription", "disable_auto_subscription"} {
			wantCode(t, e.client.Call(ctx, cmd, map[string]any{"node_id": id}, nil), protocol.InvalidArguments, "--disable-auto-subscription")
		}
	})
	t.Run("diagnostics", func(t *testing.T) {
		d, err := e.client.Diagnostics(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"info", "nodes", "events"} {
			if _, ok := d[k]; !ok {
				t.Fatalf("diagnostics lacks %s", k)
			}
		}
	})
	t.Run("remove_node", func(t *testing.T) {
		if err := e.client.RemoveNode(ctx, id); err != nil {
			t.Fatal(err)
		}
		e.waitEvent(e.client, "node_removed", func(raw json.RawMessage) bool { return string(raw) == fmt.Sprint(id) })
		_, err := e.client.GetNode(ctx, id)
		wantCode(t, err, protocol.NodeNotExists, "")
	})
}

func TestServerCommands(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := e.ctx
	t.Run("credentials", func(t *testing.T) {
		if err := e.client.SetWifiCredentials(ctx, "home", "secret"); err != nil {
			t.Fatal(err)
		}
		var info fsclient.ServerInfo
		decode(t, e.waitEvent(e.client, "server_info_updated", nil), &info)
		if !info.WifiCredentialsSet || info.WifiSSID == nil || *info.WifiSSID != "home" {
			t.Fatalf("server_info_updated %+v", info)
		}
		if err := e.client.SetThreadDataset(ctx, "0e080000000000010000"); err != nil {
			t.Fatal(err)
		}
		wantCode(t, e.client.SetThreadDataset(ctx, "zz"), protocol.InvalidArguments, "hex")
		wantCode(t, e.client.Call(ctx, "set_wifi_credentials", map[string]any{"ssid": "other"}, nil), protocol.InvalidArguments, "")
		all, err := e.client.GetAllCredentials(ctx)
		if err != nil || strings.Contains(fmt.Sprint(all), "secret") {
			t.Fatalf("get_all_credentials %v %v (no secret may leave)", all, err)
		}
		if err := e.client.Call(ctx, "remove_wifi_credentials", nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := e.client.Call(ctx, "remove_thread_dataset", map[string]any{"id": "default"}, nil); err != nil {
			t.Fatal(err)
		}
		if e.api.FabricLabel() != "HomeAssistant" {
			t.Fatal("the default label is matterjs-server's")
		}
	})
	t.Run("fabric label", func(t *testing.T) {
		if err := e.client.SetDefaultFabricLabel(ctx, "Home"); err != nil {
			t.Fatal(err)
		}
		if l, err := e.client.GetFabricLabel(ctx); err != nil || l != "Home" {
			t.Fatalf("%q %v", l, err)
		}
		// The label the store and the fabric hold is not pushed again
		// (Home Assistant sets it on every connect); a new one is.
		pushes := e.api.LabelPushes()
		if err := e.client.SetDefaultFabricLabel(ctx, "Home"); err != nil {
			t.Fatal(err)
		}
		if n := e.api.LabelPushes(); n != pushes {
			t.Fatalf("an unchanged label started %d pushes", n-pushes)
		}
		if err := e.client.SetDefaultFabricLabel(ctx, " Home "); err != nil {
			t.Fatal(err)
		}
		if n := e.api.LabelPushes(); n != pushes {
			t.Fatalf("the normalized unchanged label started %d pushes", n-pushes)
		}
		if err := e.client.SetDefaultFabricLabel(ctx, "Home2"); err != nil {
			t.Fatal(err)
		}
		if n := e.api.LabelPushes(); n != pushes+1 {
			t.Fatalf("a new label started %d pushes", n-pushes)
		}
		if err := e.client.SetDefaultFabricLabel(ctx, "Home"); err != nil {
			t.Fatal(err)
		}
		// A second connection does not own the label.
		c2 := e.dial(fsclient.Options{NoListen: true})
		if err := c2.SetDefaultFabricLabel(ctx, "Other"); err != nil {
			t.Fatal(err)
		}
		if l, _ := e.client.GetFabricLabel(ctx); l != "Home" {
			t.Fatalf("label %q: the owner's label stays", l)
		}
		wantCode(t, e.client.Call(ctx, "set_default_fabric_label", map[string]any{}, nil), protocol.InvalidArguments, "label")
	})
	t.Run("log level", func(t *testing.T) {
		l, err := e.client.GetLogLevel(ctx)
		if err != nil || l.Console != "info" || l.File != nil {
			t.Fatalf("%+v %v", l, err)
		}
		if l, err = e.client.SetLogLevel(ctx, "warn"); err != nil || l.Console != "info" {
			// No LevelVar in the test server: the level stays.
			t.Fatalf("%+v %v", l, err)
		}
		_, err = e.client.SetLogLevel(ctx, "loud")
		wantCode(t, err, protocol.InvalidArguments, "console_loglevel")
	})
	t.Run("parse_onboarding_payload", func(t *testing.T) {
		// matterjs-server's documented examples (the compat fixtures).
		for _, c := range []struct{ code, fixture string }{
			{"MT:Y.K90AFN00KA0648G00", "parse_onboarding_payload.value.json"},
			{"34970112332", "parse_onboarding_payload.value.2.json"},
		} {
			raw, err := e.client.CallRaw(ctx, "parse_onboarding_payload", map[string]any{"code": c.code})
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile("../protocol/testdata/compat/" + c.fixture)
			if err != nil {
				t.Fatal(err)
			}
			if !sameJSON(t, want, raw) {
				t.Fatalf("%s:\nwant %s\ngot  %s", c.code, want, raw)
			}
		}
		for _, bad := range []string{"MT:invalid", "1234", "34970112333"} {
			err := e.client.Call(ctx, "parse_onboarding_payload", map[string]any{"code": bad}, nil)
			pe := wantCode(t, err, protocol.InvalidArguments, "Invalid pairing code")
			if pe.Reason == nil || *pe.Reason != protocol.ReasonInvalidPayload {
				t.Fatalf("%s: reason %v", bad, pe.Reason)
			}
		}
		wantCode(t, e.client.Call(ctx, "parse_onboarding_payload", nil, nil), protocol.InvalidArguments, "code")
	})
	t.Run("discover", func(t *testing.T) {
		found, err := e.client.Discover(ctx)
		if err != nil || len(found) != 1 {
			t.Fatalf("%v %v", found, err)
		}
		if fmt.Sprint(found[0]["long_discriminator"]) != fmt.Sprint(e.dev.Discriminator()) {
			t.Fatalf("discovered %v", found[0])
		}
		if _, err := e.client.CallRaw(ctx, "discover", nil); err != nil {
			t.Fatal(err)
		}
	})
}

func TestCommissionOnNetwork(t *testing.T) {
	e := newEnv(t, envOptions{})
	n, err := e.client.CommissionOnNetwork(e.ctx, e.dev.Passcode(), 2, uint64(e.dev.Discriminator()), "")
	if err != nil || n.NodeID == 0 {
		t.Fatalf("%+v %v", n, err)
	}
	err = e.client.Call(e.ctx, "commission_on_network", map[string]any{"setup_pin_code": 1, "filter_type": 4}, nil)
	wantCode(t, err, protocol.InvalidArguments, "needs a filter")
	err = e.client.Call(e.ctx, "commission_on_network", map[string]any{"filter_type": 0}, nil)
	wantCode(t, err, protocol.InvalidArguments, "setup_pin_code")
}

func TestCommissionFailures(t *testing.T) {
	e := newEnv(t, envOptions{})
	_, err := e.client.CommissionWithCode(e.ctx, "1234", false)
	pe := wantCode(t, err, protocol.InvalidArguments, "")
	if pe.Reason == nil || *pe.Reason != protocol.ReasonInvalidPayload {
		t.Fatalf("reason %v", pe.Reason)
	}
	_, err = e.client.CommissionWithCode(e.ctx, "34970112333", false)
	pe = wantCode(t, err, protocol.InvalidArguments, "Invalid pairing code")
	if pe.Reason == nil || *pe.Reason != protocol.ReasonInvalidPayload {
		t.Fatalf("reason %v", pe.Reason)
	}
	// A valid code no device answers: the QR code of vendor 0xFFF1,
	// product 0x8000, on-network discovery, discriminator 1234, passcode
	// 20202021 (a literal, so the test needs no setup-payload encoder).
	// The site device takes fabrictest's default discriminator 3840; were
	// it 1234, the device would answer, so that is a failure, not a skip,
	// which would leave both refusals below unasserted.
	const notDiscovered, itsDiscriminator = "MT:Y.K90Q1212-10648G00", 1234
	if e.dev.Discriminator() == itsDiscriminator {
		t.Fatalf("the site device takes discriminator %d, the one of the code no device may answer", itsDiscriminator)
	}
	err = e.client.Call(e.ctx, "commission_with_code", map[string]any{"code": notDiscovered, "network_only": true, "discovery_timeout_s": 2}, nil)
	pe = wantCode(t, err, protocol.NodeCommissionFailed, "")
	if pe.Reason == nil || *pe.Reason != protocol.ReasonNotDiscovered {
		t.Fatalf("reason %v (%s)", pe.Reason, pe.Details)
	}
	err = e.client.Call(e.ctx, "commission_on_network", map[string]any{"setup_pin_code": e.dev.Passcode(), "filter_type": 2, "filter": itsDiscriminator, "discovery_timeout_s": 2}, nil)
	pe = wantCode(t, err, protocol.NodeCommissionFailed, "")
	if pe.Reason == nil || *pe.Reason != protocol.ReasonNotDiscovered {
		t.Fatalf("reason %v (%s)", pe.Reason, pe.Details)
	}
	if pe.ReportID == "" {
		t.Error("a search that found no device names no report_id")
	}
	err = e.client.Call(e.ctx, "commission_on_network", map[string]any{"setup_pin_code": e.dev.Passcode() + 1, "filter_type": 2, "filter": e.dev.Discriminator(), "discovery_timeout_s": 2}, nil)
	pe = wantCode(t, err, protocol.NodeCommissionFailed, "")
	if pe.Reason == nil || *pe.Reason != protocol.ReasonPasscodeMismatch {
		t.Fatalf("reason %v (%s)", pe.Reason, pe.Details)
	}
	// A passcode the setup codes refuse (all digits the same) is the
	// caller's argument, not a failed handshake.
	_, err = e.client.CommissionOnNetwork(e.ctx, 11111111, 2, uint64(e.dev.Discriminator()), "")
	pe = wantCode(t, err, protocol.InvalidArguments, "Invalid passcode")
	if pe.Reason == nil || *pe.Reason != protocol.ReasonInvalidPayload {
		t.Fatalf("reason %v (%s)", pe.Reason, pe.Details)
	}
}

// pairRecorder records the PairOptions every commissioning hands to the
// backend. A target is opaque, so the test says with failing which calls fail
// (no device); the others commission.
type pairRecorder struct {
	controllerapi.Backend
	mu   sync.Mutex
	pair []controller.PairOptions
	// failing gives the error of the n-th call, from 0; nil commissions.
	failing func(n int) error
}

func (r *pairRecorder) Pair(ctx context.Context, target controller.PairTarget, opts controller.PairOptions) (*client.Node, error) {
	r.mu.Lock()
	n := len(r.pair)
	r.pair = append(r.pair, opts)
	r.mu.Unlock()
	if r.failing != nil {
		if err := r.failing(n); err != nil {
			return nil, err
		}
	}
	return r.Backend.Pair(ctx, target, opts)
}

func (r *pairRecorder) calls() []controller.PairOptions {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.pair)
}

// TestCommissionOptionsReachTheBackend: the bounds and the policy of a
// commissioning reach go-fabric on every surface — commission_with_code
// (the search bound from discovery_timeout_s, given and absent, and the
// backstop), commission_on_network (the same, and no time of its own for
// PASE) and the pages' template (PairOptions) — not only a constant.
func TestCommissionOptionsReachTheBackend(t *testing.T) {
	rec := &pairRecorder{failing: func(n int) error {
		if n < 2 {
			return controller.ErrNoDevice
		}
		return nil
	}}
	e := newEnv(t, envOptions{backend: func(b controllerapi.Backend) controllerapi.Backend {
		rec.Backend = b
		return rec
	}})
	const code = "MT:Y.K90Q1212-10648G00"
	_ = e.client.Call(e.ctx, "commission_with_code", map[string]any{"code": code, "network_only": true, "discovery_timeout_s": 2}, nil)
	_ = e.client.Call(e.ctx, "commission_with_code", map[string]any{"code": code, "network_only": true}, nil)
	if _, err := e.client.CommissionOnNetwork(e.ctx, e.dev.Passcode(), 2, uint64(e.dev.Discriminator()), ""); err != nil {
		t.Fatalf("commission_on_network: %v", err)
	}
	pair := rec.calls()
	if len(pair) != 3 {
		t.Fatalf("the commands reached Pair %d times, want 3", len(pair))
	}
	if got := pair[0].SearchTimeout; got != 2*time.Second {
		t.Errorf("commission_with_code discovery_timeout_s 2: SearchTimeout %v", got)
	}
	if got := pair[1].SearchTimeout; got != controller.DefaultPairTimeout {
		t.Errorf("commission_with_code without discovery_timeout_s: SearchTimeout %v, want %v", got, controller.DefaultPairTimeout)
	}
	for i, o := range pair {
		if o.CommissionTimeout != controllerapi.CommissionBackstop {
			t.Errorf("commissioning %d: CommissionTimeout %v, want the backstop %v", i, o.CommissionTimeout, controllerapi.CommissionBackstop)
		}
	}
	if o := pair[2]; o.SearchTimeout != controller.DefaultPairTimeout || o.PASETimeout != 0 || o.Address != nil {
		t.Errorf("commission_on_network: SearchTimeout %v, PASETimeout %v, Address %v", o.SearchTimeout, o.PASETimeout, o.Address)
	}
	if got := e.api.PairOptions().CommissionTimeout; got != controllerapi.CommissionBackstop {
		t.Errorf("the pages' template: CommissionTimeout %v, want the backstop %v", got, controllerapi.CommissionBackstop)
	}
}

func TestErrors(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := e.ctx
	wantCode(t, e.client.Call(ctx, "no_such_command", nil, nil), protocol.InvalidCommand, "Unknown command: no_such_command")
	// Without the OTA push (Services.OTA nil, --disable-ota) the OTA
	// commands answer as matterjs-server with OTA disabled
	// (UpdateCheckError, UpdateError, OtaUploadError),
	// with or without arguments, and are not in capabilities.
	for cmd, code := range map[string]protocol.ErrorCode{"check_node_update": protocol.UpdateCheckError, "update_node": protocol.UpdateError, "initiate_ota_upload": protocol.OtaUploadError} {
		for _, args := range []any{nil, map[string]any{"node_id": 1, "software_version": 2}} {
			wantCode(t, e.client.Call(ctx, cmd, args, nil), code, "OTA is disabled")
		}
		if slices.Contains(e.client.ServerInfo().Capabilities, cmd) {
			t.Errorf("%s is in capabilities", cmd)
		}
	}
	wantCode(t, e.client.Call(ctx, "camera_snapshot", nil, nil), protocol.InvalidArguments, "node_id is required")
	wantCode(t, e.client.Call(ctx, "send_webrtc_provider_command", nil, nil), protocol.InvalidArguments, "requires command_name")
	wantCode(t, e.client.Call(ctx, "get_node", nil, nil), protocol.InvalidArguments, "node_id is required")
	wantCode(t, e.client.Call(ctx, "get_node", map[string]any{"node_id": 4242}, nil), protocol.NodeNotExists, "4242")
	wantCode(t, e.client.Call(ctx, "get_node", map[string]any{"node_id": "x"}, nil), protocol.InvalidArguments, "")
	wantCode(t, e.client.Call(ctx, "get_node", map[string]any{"node_id": 1.5}, nil), protocol.InvalidArguments, "")
	_, err := e.client.SendRaw(ctx, "7", []byte(`{"message_id":"7","command":"get_nodes","args":[1]}`))
	wantCode(t, err, protocol.InvalidArguments, "get_nodes: args must be a JSON object")
	_, err = e.client.SendRaw(ctx, "8", []byte(`{"message_id":"8","command":"get_nodes","args":null}`))
	if err != nil {
		t.Fatalf("null args are the empty set: %v", err)
	}
	_, err = e.client.SendRaw(ctx, "", []byte(`not json`))
	wantCode(t, err, protocol.InvalidArguments, "not a JSON object")
	// A large node id travels exactly.
	wantCode(t, e.client.Call(ctx, "get_node", map[string]any{"node_id": uint64(18446744069414584320)}, nil), protocol.NodeNotExists, "18446744069414584320")
}

func TestToken(t *testing.T) {
	e := newEnv(t, envOptions{token: "s3cret", noDial: true})
	if _, err := fsclient.Dial(e.ctx, e.url, fsclient.Options{}); err == nil {
		t.Fatal("a connection without the token is refused")
	}
	if _, err := fsclient.Dial(e.ctx, e.url, fsclient.Options{Token: "wrong"}); err == nil {
		t.Fatal("a connection with a wrong token is refused")
	}
	c := e.dial(fsclient.Options{Token: "s3cret"})
	if c.ServerInfo().SchemaVersion != protocol.SchemaVersion {
		t.Fatal("server_info")
	}
	// A browser page of another origin is refused even with the token.
	h := http.Header{"Origin": []string{"http://evil.example"}, "Authorization": []string{"Bearer s3cret"}}
	if ws, resp, err := websocket.Dial(e.ctx, e.url, &websocket.DialOptions{HTTPHeader: h}); err == nil {
		_ = ws.CloseNow()
		t.Fatal("a cross-origin handshake is refused")
	} else if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	// The query form.
	c2, err := fsclient.Dial(e.ctx, e.url+"?token=s3cret", fsclient.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_ = c2.Close()
}

func TestSubscribeMode(t *testing.T) {
	e := newEnv(t, envOptions{server: controllerapi.Options{DisableAutoSubscription: true}})
	n := e.commission()
	ep := e.lightEndpoint()
	key := fmt.Sprintf("%d/6/0", ep)
	sub, err := e.client.Subscribe(e.ctx, n.NodeID, []string{key}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if sub.SubscriptionID == 0 || sub.Attributes[key] != false {
		t.Fatalf("priming %+v", sub)
	}
	if err := e.dev.Act(func(*node.Node) error { return e.light.OnOff().Set(t.Context(), onoffdef.Patch{OnOff: new(true)}) }); err != nil {
		t.Fatal(err)
	}
	raw := e.waitEvent(e.client, "subscription_report", nil)
	var rep fsclient.Report
	decode(t, raw, &rep)
	if rep.SubscriptionID != sub.SubscriptionID || rep.NodeID != n.NodeID || rep.Attributes[key] != true {
		t.Fatalf("report %s", raw)
	}
	if err := e.client.Unsubscribe(e.ctx, n.NodeID, sub.SubscriptionID); err != nil {
		t.Fatal(err)
	}
	wantCode(t, e.client.Unsubscribe(e.ctx, n.NodeID, sub.SubscriptionID), protocol.InvalidArguments, "holds no subscription")
	// enable_auto_subscription: the server's own subscription; a client
	// subscription is refused while it is on and ended by it.
	sub2, err := e.client.Subscribe(e.ctx, n.NodeID, []string{key}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.client.Call(e.ctx, "enable_auto_subscription", map[string]any{"node_id": n.NodeID}, nil); err != nil {
		t.Fatal(err)
	}
	if held := e.ctrl.Registry().Nodes(); len(held) != 1 || !held[0].SubscriptionActive() {
		t.Fatal("enable_auto_subscription answered before the subscription was active")
	}
	e.waitEvent(e.client, "subscription_ended", func(raw json.RawMessage) bool {
		return strings.Contains(string(raw), fmt.Sprintf(`"subscription_id":%d`, sub2.SubscriptionID))
	})
	_, err = e.client.Subscribe(e.ctx, n.NodeID, []string{key}, 0, 10)
	wantCode(t, err, protocol.InvalidArguments, "enable_auto_subscription")
	if err := e.client.Call(e.ctx, "disable_auto_subscription", map[string]any{"node_id": n.NodeID}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.client.Subscribe(e.ctx, n.NodeID, []string{key}, 0, 10); err != nil {
		t.Fatalf("subscribe after disable_auto_subscription: %v", err)
	}
	wantCode(t, e.client.Call(e.ctx, "enable_auto_subscription", map[string]any{"node_id": 4242}, nil), protocol.NodeNotExists, "")
}

// TestSubscribeEndsWhileAnswered: a subscription that ends before subscribe
// returned is no answer but an error, and leaves another subscription under
// the same id alone; one that ends before the answer is out is announced
// after it.
func TestSubscribeEndsWhileAnswered(t *testing.T) {
	// The seam is the package's: no t.Parallel.
	e := newEnv(t, envOptions{server: controllerapi.Options{DisableAutoSubscription: true}})
	n := e.commission()
	key := fmt.Sprintf("%d/6/0", e.lightEndpoint())
	args := map[string]any{"node_id": n.NodeID, "attribute_paths": []string{key}, "min_interval": 0, "max_interval": 10, "keep_subscriptions": true}

	var live, hooked *client.Subscription
	restore := controllerapi.SetSubscribeNode(func(n *client.Node, ctx context.Context, req client.SubscribeRequest) (*client.Subscription, error) {
		sub, err := n.Subscribe(ctx, req)
		live = sub
		return sub, err
	})
	defer func() { restore() }() //nolint:gocritic // restore is set anew below
	c := e.raw()
	first := c.call("subscribe", args)
	if first.ErrorCode != nil {
		t.Fatal(first.Details)
	}

	// The device gives the second subscription the first one's id, and it
	// is over when Subscribe returns.
	restore()
	restore = controllerapi.SetSubscribeNode(func(_ *client.Node, ctx context.Context, req client.SubscribeRequest) (*client.Subscription, error) {
		req.Closed(ctx)
		return live, nil
	})
	if f := c.call("subscribe", args); f.ErrorCode == nil || !strings.Contains(f.Details, "ended") {
		t.Fatalf("subscribe answered %s, %q", f.Result, f.Details)
	}
	c.quiet(eventOf("subscription_ended"))
	var id struct {
		SubscriptionID uint32 `json:"subscription_id"`
	}
	decode(t, first.Result, &id)
	if f := c.call("unsubscribe", map[string]any{"node_id": n.NodeID, "subscription_id": id.SubscriptionID}); f.ErrorCode != nil {
		t.Fatalf("the first subscription is gone: %s", f.Details)
	}

	// Ended between Subscribe's return and the answer.
	restore()
	restore = controllerapi.SetSubscribeNode((*client.Node).Subscribe)
	restoreAnswer := controllerapi.SetSubscribed(func(sub *client.Subscription) { hooked = sub; sub.Close() })
	defer restoreAnswer()
	mid := c.send("subscribe", args)
	ended, before := c.next(eventOf("subscription_ended"))
	if len(before) == 0 || before[len(before)-1].MessageID != mid || before[len(before)-1].ErrorCode != nil || hooked == nil {
		t.Fatalf("subscription_ended %s came after %+v, want the answer first", ended.Data, before)
	}
}

// TestLostReportEndsTheSubscription: a subscription whose report was dropped for
// a client that reads too slowly ends, and the client hears of it once it reads
// again; its other subscription, which lost nothing, goes on.
func TestLostReportEndsTheSubscription(t *testing.T) {
	// The seam is the package's: no t.Parallel.
	e := newEnv(t, envOptions{server: controllerapi.Options{DisableAutoSubscription: true}})
	n := e.commission()
	var report func(context.Context, *client.Report) error
	closed := make(chan struct{})
	restore := controllerapi.SetSubscribeNode(func(n *client.Node, ctx context.Context, req client.SubscribeRequest) (*client.Subscription, error) {
		report = req.Updated
		over := req.Closed
		req.Closed = func(ctx context.Context) { over(ctx); close(closed) }
		return n.Subscribe(ctx, req)
	})
	c := e.raw()
	subscribe := func(key string) (id uint32) {
		t.Helper()
		f := c.call("subscribe", map[string]any{"node_id": n.NodeID, "attribute_paths": []string{key}, "min_interval": 0, "max_interval": 10, "keep_subscriptions": true})
		if f.ErrorCode != nil {
			t.Fatal(f.Details)
		}
		var res fsclient.Report
		decode(t, f.Result, &res)
		return res.SubscriptionID
	}
	lossy := subscribe(fmt.Sprintf("%d/6/0", e.lightEndpoint()))
	restore()
	other := subscribe("0/40/5")

	// Nobody takes the client's frames meanwhile.
	late := time.After(30 * time.Second)
	for over := false; !over; {
		_ = report(e.ctx, &client.Report{})
		select {
		case <-closed:
			over = true
		case <-late:
			t.Fatal("reports without end, and the subscription goes on")
		default:
		}
	}
	ended, _ := c.next(eventOf("subscription_ended"))
	var which fsclient.Report
	decode(t, ended.Data, &which)
	if which.SubscriptionID != lossy {
		t.Errorf("subscription %d ended, want %d", which.SubscriptionID, lossy)
	}
	c.quiet(eventOf("subscription_ended"))
	if f := c.call("unsubscribe", map[string]any{"node_id": n.NodeID, "subscription_id": other}); f.ErrorCode != nil {
		t.Errorf("the other subscription: %s", f.Details)
	}
}

// sameJSON compares two JSON documents as values, numbers by their text.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var va, vb any
	for _, x := range []struct {
		b []byte
		v *any
	}{{a, &va}, {b, &vb}} {
		dec := json.NewDecoder(bytes.NewReader(x.b))
		dec.UseNumber()
		if err := dec.Decode(x.v); err != nil {
			t.Fatalf("%s: %v", x.b, err)
		}
	}
	return reflect.DeepEqual(va, vb)
}

// configRefuser is a backend whose pairing fails with err, a
// controller.ErrConfiguration go-fabric gives for what is not the
// caller's passcode.
type configRefuser struct {
	controllerapi.Backend
	err error
}

func (r *configRefuser) Pair(context.Context, controller.PairTarget, controller.PairOptions) (*client.Node, error) {
	return nil, r.err
}

// TestCommissionConfigurationErrors: only the invalid passcode is error 8 with
// invalid-payload; a closed controller (controller.ErrClosed) and go-fabric's
// other ErrConfiguration refusals of a pairing — BLE without a network — are
// NodeCommissionFailed with reason other, as matterjs-server's
// commissionFailureOf answers a failure it does not classify
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:447-471 at
// 8e5c5ea4).
func TestCommissionConfigurationErrors(t *testing.T) {
	rec := &configRefuser{}
	e := newEnv(t, envOptions{backend: func(b controllerapi.Backend) controllerapi.Backend {
		rec.Backend = b
		return rec
	}})
	for _, refusalErr := range []error{
		controller.ErrClosed,
		fmt.Errorf("%w: pairing over BLE needs PairOptions.WiFi or Thread: a device on BLE has no network yet", controller.ErrConfiguration),
	} {
		rec.err = refusalErr
		refusal := refusalErr.Error()
		_, err := e.client.CommissionOnNetwork(e.ctx, e.dev.Passcode(), 2, uint64(e.dev.Discriminator()), "")
		pe := wantCode(t, err, protocol.NodeCommissionFailed, refusal)
		if pe.Reason == nil || *pe.Reason != protocol.ReasonOther {
			t.Errorf("commission_on_network, %s: reason %v", refusal, pe.Reason)
		}
		_, err = e.client.CommissionWithCode(e.ctx, "MT:Y.K90Q1212-10648G00", true)
		pe = wantCode(t, err, protocol.NodeCommissionFailed, refusal)
		if pe.Reason == nil || *pe.Reason != protocol.ReasonOther {
			t.Errorf("commission_with_code, %s: reason %v", refusal, pe.Reason)
		}
	}
	// A pairing go-fabric kept a report of names it in report_id, on both
	// commissioning commands.
	rec.err = &diagreport.Error{ReportID: "pr-7", Err: fmt.Errorf("%w: refused", controller.ErrConfiguration)}
	_, err := e.client.CommissionOnNetwork(e.ctx, e.dev.Passcode(), 2, uint64(e.dev.Discriminator()), "")
	if pe := wantCode(t, err, protocol.NodeCommissionFailed, "refused"); pe.ReportID != "pr-7" {
		t.Errorf("commission_on_network: report_id %q", pe.ReportID)
	}
	_, err = e.client.CommissionWithCode(e.ctx, "MT:Y.K90Q1212-10648G00", true)
	if pe := wantCode(t, err, protocol.NodeCommissionFailed, "refused"); pe.ReportID != "pr-7" {
		t.Errorf("commission_with_code: report_id %q", pe.ReportID)
	}
	// A passcode the setup codes refuse is the caller's argument
	// (before the search, TestCommissionOnNetworkPasscodeFirst).
	rec.err = fmt.Errorf("%w: invalid passcode", controller.ErrConfiguration)
	_, err = e.client.CommissionOnNetwork(e.ctx, 11111111, 2, uint64(e.dev.Discriminator()), "")
	pe := wantCode(t, err, protocol.InvalidArguments, "Invalid passcode")
	if pe.Reason == nil || *pe.Reason != protocol.ReasonInvalidPayload {
		t.Fatalf("reason %v (%s)", pe.Reason, pe.Details)
	}
}

// TestCommissionOnNetworkPasscodeFirst: a passcode the
// setup codes refuse (controller.ValidatePasscode) is InvalidArguments with
// invalid-payload, as an undecodable pairing code, before the search —
// nothing reaches the backend.
func TestCommissionOnNetworkPasscodeFirst(t *testing.T) {
	rec := &pairRecorder{}
	e := newEnv(t, envOptions{backend: func(b controllerapi.Backend) controllerapi.Backend {
		rec.Backend = b
		return rec
	}})
	for _, pin := range []uint32{0, 11111111, 12345678, 99999999} {
		_, err := e.client.CommissionOnNetwork(e.ctx, pin, 2, uint64(e.dev.Discriminator()), "")
		pe := wantCode(t, err, protocol.InvalidArguments, "Invalid passcode")
		if pe.Reason == nil || *pe.Reason != protocol.ReasonInvalidPayload {
			t.Fatalf("passcode %d: reason %v (%s)", pin, pe.Reason, pe.Details)
		}
		if strings.Contains(pe.Details, strconv.FormatUint(uint64(pin), 10)) && pin != 0 {
			t.Fatalf("passcode %d in the answer: %s", pin, pe.Details)
		}
	}
	if n := len(rec.calls()); n != 0 {
		t.Fatalf("an invalid passcode reached the backend: %d pairings", n)
	}
}

// TestCommissionOnNetworkAddress: ip_addr is dialled first, at port 5540,
// and the search follows only when that attempt commissioned nothing and a
// search can still help; an IPv6 link-local address is ignored.
func TestCommissionOnNetworkAddress(t *testing.T) {
	refused := fmt.Errorf("pairing: %w", commissioner.ErrAttestationRejected)
	for _, c := range []struct {
		name, ip string
		first    error
		// address is what each call dials; "" is a search.
		address []string
		reason  string
	}{
		{"nobody at the address", "192.0.2.7", context.DeadlineExceeded, []string{"192.0.2.7:5540", ""}, ""},
		{"another passcode at the address", "192.0.2.7", handshake.ErrPasscodeMismatch, []string{"192.0.2.7:5540", ""}, ""},
		{"the attestation refused", "192.0.2.7", refused, []string{"192.0.2.7:5540"}, protocol.ReasonAttestationRejected},
		{"terms required", "192.0.2.7", fmt.Errorf("pairing: %w", &commissioner.TermsRequiredError{Version: 2}), []string{"192.0.2.7:5540"}, protocol.ReasonTermsRequired},
		{"a closed controller", "192.0.2.7", controller.ErrClosed, []string{"192.0.2.7:5540"}, protocol.ReasonOther},
		{"a link-local address", "fe80::99", nil, []string{""}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := &pairRecorder{failing: func(n int) error {
				if n == 0 {
					return c.first
				}
				return nil
			}}
			e := newEnv(t, envOptions{backend: func(b controllerapi.Backend) controllerapi.Backend {
				rec.Backend = b
				return rec
			}})
			var n struct {
				NodeID uint64 `json:"node_id"`
			}
			err := e.client.Call(e.ctx, "commission_on_network", map[string]any{
				"setup_pin_code": e.dev.Passcode(), "filter_type": 2, "filter": e.dev.Discriminator(),
				"ip_addr": c.ip, "discovery_timeout_s": 60,
			}, &n)
			if c.reason == "" {
				if err != nil || n.NodeID == 0 {
					t.Fatalf("node %d, %v", n.NodeID, err)
				}
			} else if pe := wantCode(t, err, protocol.NodeCommissionFailed, ""); pe.Reason == nil || *pe.Reason != c.reason {
				t.Fatalf("reason %v, want %s", pe.Reason, c.reason)
			}
			pair := rec.calls()
			var got []string
			for _, o := range pair {
				if o.Address == nil {
					got = append(got, "")
					if o.SearchTimeout != time.Minute {
						t.Errorf("SearchTimeout %v, want discovery_timeout_s", o.SearchTimeout)
					}
					continue
				}
				got = append(got, o.Address.String())
			}
			if !slices.Equal(got, c.address) {
				t.Fatalf("Pair was given the addresses %q, want %q", got, c.address)
			}
		})
	}
}

// TestCommissionOnNetworkSharedDiscriminator: of two devices that announce
// one discriminator, the one that takes the passcode is commissioned,
// whichever the search finds first (go-fabric#866).
func TestCommissionOnNetworkSharedDiscriminator(t *testing.T) {
	for _, which := range []string{"the first device", "the second device"} {
		t.Run(which, func(t *testing.T) {
			e := newEnv(t, envOptions{})
			other := e.site.AddDevice(fabrictest.Topology{Configure: func(cfg *node.Config) {
				cfg.Commissioning.Passcode = e.dev.Passcode() + 1
			}})
			if other.Discriminator() != e.dev.Discriminator() {
				t.Fatalf("the devices announce %d and %d, want one discriminator", e.dev.Discriminator(), other.Discriminator())
			}
			want := e.dev
			if which == "the second device" {
				want = other
			}
			if _, err := e.client.CommissionOnNetwork(e.ctx, want.Passcode(), 2, uint64(want.Discriminator()), ""); err != nil {
				t.Fatalf("commission_on_network: %v", err)
			}
		})
	}
}
