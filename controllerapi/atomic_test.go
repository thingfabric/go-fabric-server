// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package controllerapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/cluster/spec"
	thermostatdef "thingfabric.dev/go-fabric/cluster/spec/thermostat"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/protocol"
)

// presetThermostat is a thermostat with Presets (PRES), as go-fabric's
// reference bridge declares one (examples/reference-bridge
// fleet_climate.go at v0.41.1), with the presets of matter.js's
// support/chip-testing/src/AllClustersTestInstance.ts:1087-1131 at
// effbe2151: three preset types of one preset each, two presets shipped,
// five at most.
func presetThermostat(ctx context.Context, t *testing.T) *device.Thermostat {
	t.Helper()
	names := thermostatdef.PresetTypeFeaturesAutomatic | thermostatdef.PresetTypeFeaturesSupportsNames
	presetTypes := []thermostatdef.PresetTypeStruct{
		{PresetScenario: thermostatdef.PresetScenarioUserDefined, NumberOfPresets: 1, PresetTypeFeatures: names},
		{PresetScenario: thermostatdef.PresetScenarioOccupied, NumberOfPresets: 1, PresetTypeFeatures: names},
		{PresetScenario: thermostatdef.PresetScenarioUnoccupied, NumberOfPresets: 1, PresetTypeFeatures: names},
	}
	cool, heat := int16(2600), int16(2000)
	presets := []thermostatdef.PresetStruct{
		{
			PresetHandle: spec.ValueOf([]byte("UserDef")), PresetScenario: thermostatdef.PresetScenarioUserDefined,
			Name: &spec.Nullable[string]{Value: "UD"}, CoolingSetpoint: &cool, HeatingSetpoint: &heat, BuiltIn: spec.ValueOf(false),
		},
		{
			PresetHandle: spec.ValueOf([]byte("TestOcc")), PresetScenario: thermostatdef.PresetScenarioOccupied,
			Name: &spec.Nullable[string]{Value: "Occ"}, CoolingSetpoint: &cool, HeatingSetpoint: &heat, BuiltIn: spec.ValueOf(true),
		},
	}
	count, room := uint8(5), int16(2150)
	d, err := device.NewThermostat(ctx, device.Options{Surface: matter16, StableKey: device.StringKey("thermostat:1"), Name: "thermostat"}, thermostatdef.Declare{
		Features: thermostatdef.FeatureHeating | thermostatdef.FeatureCooling | thermostatdef.FeaturePresets,
		Initial: thermostatdef.Patch{
			NumberOfPresets: &count, PresetTypes: &presetTypes, Presets: &presets, LocalTemperature: new(spec.ValueOf(room)),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestWriteAtomicAttribute runs write_atomic_attribute (schema 15)
// against go-fabric's thermostat, which takes Presets only inside an
// atomic write (cluster/thermo atomic.go at v0.41.1).
func TestWriteAtomicAttribute(t *testing.T) {
	e := newEnv(t, envOptions{thermostat: true})
	n := e.commission()
	id := n.NodeID
	ep := e.thermostatEndpoint()
	ctx := e.ctx
	presets := fmt.Sprintf("%d/513/80", ep)
	cluster := fmt.Sprintf("%d/513", ep)

	if e.client.ServerInfo().SchemaVersion != 15 {
		t.Fatalf("schema_version %d", e.client.ServerInfo().SchemaVersion)
	}

	// read is the current Presets list in the tag form and the
	// cluster's data version.
	read := func(t *testing.T) ([]map[string]any, uint32) {
		t.Helper()
		rep, err := e.client.Read(ctx, id, []string{presets}, nil)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(rep.Attributes[presets])
		var list []map[string]any
		if err := json.Unmarshal(b, &list); err != nil || len(list) == 0 {
			t.Fatalf("presets %s: %v", b, err)
		}
		v, ok := rep.DataVersions[cluster]
		if !ok {
			t.Fatalf("data_versions %v", rep.DataVersions)
		}
		return list, v
	}
	// renamed is the list with the user preset's name (field 2) set.
	renamed := func(list []map[string]any, name string) []map[string]any {
		for _, p := range list {
			if p["5"] == false {
				p["2"] = name
			}
		}
		return list
	}
	nameOf := func(t *testing.T) string {
		t.Helper()
		list, _ := read(t)
		for _, p := range list {
			if p["5"] == false {
				s, _ := p["2"].(string)
				return s
			}
		}
		t.Fatalf("no user preset in %v", list)
		return ""
	}
	wantStatus := func(t *testing.T, res []fsclient.WriteResult, err error, status int) {
		t.Helper()
		if err != nil || len(res) != 1 || res[0].Status != status || int(res[0].Path.EndpointID) != int(ep) || res[0].Path.ClusterID != 513 || res[0].Path.AttributeID != 80 {
			t.Fatalf("want status %d: %+v %v", status, res, err)
		}
	}

	t.Run("committed with the data version", func(t *testing.T) {
		list, v := read(t)
		res, err := e.client.WriteAtomicAttribute(ctx, id, presets, renamed(list, "Home"), fsclient.WriteAtomicOptions{DataVersion: &v})
		wantStatus(t, res, err, 0)
		if got := nameOf(t); got != "Home" {
			t.Fatalf("name %q after the commit", got)
		}
	})
	t.Run("a stale data version is refused and rolled back", func(t *testing.T) {
		list, v := read(t)
		stale := v - 1
		res, err := e.client.WriteAtomicAttribute(ctx, id, presets, renamed(list, "Stale"), fsclient.WriteAtomicOptions{DataVersion: &stale})
		wantStatus(t, res, err, 146)
		if got := nameOf(t); got != "Home" {
			t.Fatalf("name %q after a refused write", got)
		}
		// The rollback closed the device's atomic write: the next one opens.
		res, err = e.client.WriteAtomicAttribute(ctx, id, presets, renamed(list, "Again"), fsclient.WriteAtomicOptions{DataVersion: &stale, IgnoreDataVersionMismatch: true})
		wantStatus(t, res, err, 0)
		if got := nameOf(t); got != "Again" {
			t.Fatalf("name %q after ignore_data_version_mismatch", got)
		}
	})
	t.Run("skip_data_version_check", func(t *testing.T) {
		list, _ := read(t)
		res, err := e.client.WriteAtomicAttribute(ctx, id, presets, renamed(list, "Skip"), fsclient.WriteAtomicOptions{SkipDataVersionCheck: true, AtomicTimeout: 5 * time.Second})
		wantStatus(t, res, err, 0)
		if got := nameOf(t); got != "Skip" {
			t.Fatalf("name %q", got)
		}
	})
	t.Run("a value the device refuses is rolled back", func(t *testing.T) {
		list, _ := read(t)
		// The built-in preset cannot be removed: the commit or the write
		// fails (Application Clusters §4.3.11.50), and the list stays.
		var user []map[string]any
		for _, p := range list {
			if p["5"] == false {
				user = append(user, p)
			}
		}
		res, err := e.client.WriteAtomicAttribute(ctx, id, presets, user, fsclient.WriteAtomicOptions{SkipDataVersionCheck: true})
		if err != nil || len(res) != 1 || res[0].Status == 0 {
			t.Fatalf("removing a built-in preset: %+v %v", res, err)
		}
		if after, _ := read(t); len(after) != len(list) {
			t.Fatalf("presets %v after a refused write, want %d", after, len(list))
		}
		// The rollback closed the device's atomic write and the server's
		// lock: the next atomic write opens and commits.
		res, err = e.client.WriteAtomicAttribute(ctx, id, presets, list, fsclient.WriteAtomicOptions{SkipDataVersionCheck: true})
		wantStatus(t, res, err, 0)
	})
	t.Run("an atomic write the client holds itself", func(t *testing.T) {
		// The client opens an atomic write through device_command: the
		// device knows the server's clients as one writer, so the
		// server's BeginWrite is refused with INVALID_IN_STATE.
		begin := map[string]any{"requestType": 0, "attributeRequests": []int{80}, "timeout": 5000}
		if _, err := e.client.DeviceCommand(ctx, id, ep, 513, "AtomicRequest", begin); err != nil {
			t.Fatal(err)
		}
		list, _ := read(t)
		res, err := e.client.WriteAtomicAttribute(ctx, id, presets, list, fsclient.WriteAtomicOptions{SkipDataVersionCheck: true})
		wantStatus(t, res, err, 203)
		// The server's refused BeginWrite rolled nothing back: the
		// client's atomic write is still open for its own rollback.
		rollback := map[string]any{"requestType": 2, "attributeRequests": []int{80}}
		raw, err := e.client.DeviceCommand(ctx, id, ep, 513, "AtomicRequest", rollback)
		if err != nil {
			t.Fatal(err)
		}
		var answer map[string]any
		if json.Unmarshal(raw, &answer) != nil || fmt.Sprint(answer["statusCode"]) != "0" {
			t.Fatalf("the client's rollback: %s", raw)
		}
		res, err = e.client.WriteAtomicAttribute(ctx, id, presets, list, fsclient.WriteAtomicOptions{SkipDataVersionCheck: true})
		wantStatus(t, res, err, 0)
	})
	t.Run("busy while the server holds an atomic write", func(t *testing.T) {
		release := e.api.OpenAtomicWrite(datatype.NodeID(id), 513, datatype.EndpointNumber(ep))
		defer release()
		list, v := read(t)
		res, err := e.client.WriteAtomicAttribute(ctx, id, presets, list, fsclient.WriteAtomicOptions{DataVersion: &v})
		wantStatus(t, res, err, 156)
		// write_attribute to an Atomic attribute is not sent: BUSY for
		// the endpoint, and for each one that has the cluster.
		res, err = e.client.WriteAttribute(ctx, id, presets, list)
		wantStatus(t, res, err, 156)
		res, err = e.client.WriteAttribute(ctx, id, "*/513/80", list)
		wantStatus(t, res, err, 156)
		// Another attribute of the cluster goes out.
		res, err = e.client.WriteAttribute(ctx, id, fmt.Sprintf("%d/513/18", ep), 2100)
		if err != nil || len(res) != 1 || res[0].Status != 0 {
			t.Fatalf("OccupiedHeatingSetpoint: %+v %v", res, err)
		}
	})
	t.Run("refusals", func(t *testing.T) {
		v := uint32(1)
		call := func(args map[string]any) error {
			full := map[string]any{"node_id": id, "attribute_path": presets, "value": []any{}, "data_version": 1}
			for k, a := range args {
				if a == nil {
					delete(full, k)
				} else {
					full[k] = a
				}
			}
			return e.client.Call(ctx, "write_atomic_attribute", full, nil)
		}
		wantCode(t, call(map[string]any{"attribute_path": "*/513/80"}), protocol.InvalidArguments, "each a number: an atomic write covers one attribute")
		wantCode(t, call(map[string]any{"attribute_path": fmt.Sprintf("%d/513", ep)}), protocol.InvalidArguments, "each a number")
		wantCode(t, call(map[string]any{"attribute_path": fmt.Sprintf("%d/513/65000", ep)}), protocol.InvalidArguments, "Attribute 65000 on cluster 513 unknown")
		wantCode(t, call(map[string]any{"attribute_path": fmt.Sprintf("%d/513/18", ep)}), protocol.InvalidArguments, "Thermostat.OccupiedHeatingSetpoint does not require atomic writes; use write_attribute")
		wantCode(t, call(map[string]any{"skip_data_version_check": "yes"}), protocol.InvalidArguments, "skip_data_version_check must be true or false")
		wantCode(t, call(map[string]any{"ignore_data_version_mismatch": 1}), protocol.InvalidArguments, "ignore_data_version_mismatch must be true or false")
		wantCode(t, call(map[string]any{"skip_data_version_check": true}), protocol.InvalidArguments, "either data_version or skip_data_version_check, not both")
		wantCode(t, call(map[string]any{"data_version": nil}), protocol.InvalidArguments, "needs data_version")
		wantCode(t, call(map[string]any{"data_version": -1}), protocol.InvalidArguments, "needs data_version")
		wantCode(t, call(map[string]any{"data_version": uint64(4294967296)}), protocol.InvalidArguments, "needs data_version")
		wantCode(t, call(map[string]any{"atomic_timeout_ms": 0}), protocol.InvalidArguments, "atomic_timeout_ms must be an integer from 1 to 65535")
		wantCode(t, call(map[string]any{"atomic_timeout_ms": 65536}), protocol.InvalidArguments, "atomic_timeout_ms must be an integer from 1 to 65535")
		wantCode(t, call(map[string]any{"timed_request_timeout_ms": 1000}), protocol.InvalidArguments, "needs skip_data_version_check instead of data_version")
		wantCode(t, call(map[string]any{"value": nil}), protocol.InvalidArguments, "value is required")
		wantCode(t, call(map[string]any{"attribute_path": "200/513/80"}), protocol.InvalidArguments, "Endpoint 200 does not exist")
		wantCode(t, call(map[string]any{"attribute_path": fmt.Sprintf("%d/513/80", e.lightEndpoint())}), protocol.InvalidArguments, `Cluster "Thermostat" does not exist on endpoint`)
		_, err := e.client.WriteAtomicAttribute(ctx, 4242, presets, []any{}, fsclient.WriteAtomicOptions{DataVersion: &v})
		wantCode(t, err, protocol.NodeNotExists, "")
	})
}
