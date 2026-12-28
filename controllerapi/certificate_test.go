// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	gencomm "thingfabric.dev/go-fabric/cluster/spec/generalcommissioning"
	"thingfabric.dev/go-fabric/contract"

	"thingfabric.dev/go-fabric-server/protocol"
)

// nocs reads the device's NOCs attribute, as JSON.
func (e *env) nocs(nodeID uint64) string {
	e.t.Helper()
	got, err := e.client.ReadAttribute(e.ctx, nodeID, "0/62/0")
	if err != nil {
		e.t.Fatal(err)
	}
	b, err := json.Marshal(got["0/62/0"])
	if err != nil || len(b) < 40 {
		e.t.Fatalf("NOCs %s (%v)", b, err)
	}
	return string(b)
}

// TestUpdateOperationalCertificate: the node gets a new certificate and stays
// the node it was: same id, one fabric, commands and reads go on.
func TestUpdateOperationalCertificate(t *testing.T) {
	e := newEnv(t, envOptions{})
	if !slices.Contains(e.client.ServerInfo().Capabilities, "update_operational_certificate") {
		t.Error("capabilities lack update_operational_certificate")
	}
	n := e.commission()
	light := e.lightEndpoint()
	before, err := e.dev.Node().FabricInfos(e.ctx)
	if err != nil || len(before) != 1 {
		t.Fatalf("fabrics %+v (%v)", before, err)
	}
	old := e.nocs(n.NodeID)
	raw, err := e.client.CallRaw(e.ctx, "update_operational_certificate", map[string]any{"node_id": n.NodeID})
	if err != nil || string(raw) != "null" {
		t.Fatalf("answer %s (%v), want null", raw, err)
	}
	if e.nocs(n.NodeID) == old {
		t.Fatal("the node still has the previous certificate")
	}
	after, err := e.dev.Node().FabricInfos(e.ctx)
	if err != nil || len(after) != 1 || after[0].NodeID != before[0].NodeID || after[0].FabricIndex != before[0].FabricIndex {
		t.Fatalf("fabrics %+v (%v), were %+v", after, err, before)
	}
	// Commands and reads go on. The server's subscription starts anew too, but
	// one lost this soon after its start pauses first (16 seconds in a
	// measured run), so its reports are not waited for here.
	if _, err := e.client.DeviceCommand(e.ctx, n.NodeID, light, 6, "On", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	onOff := fmt.Sprintf("%d/6/0", light)
	if got, err := e.client.ReadAttribute(e.ctx, n.NodeID, onOff); err != nil || got[onOff] != true {
		t.Fatalf("OnOff after On: %v (%v)", got, err)
	}
	if got, err := e.client.GetNode(e.ctx, n.NodeID); err != nil || !got.Available {
		t.Fatalf("the node after the update: available %t (%v)", got.Available, err)
	}
}

// TestUpdateOperationalCertificateRefused: a node whose fail-safe is in use is
// left as it was, and the error says that it keeps its certificate; a node the
// server does not have and a missing node_id are refused.
func TestUpdateOperationalCertificateRefused(t *testing.T) {
	e := newEnv(t, envOptions{})
	n := e.commission()
	old := e.nocs(n.NodeID)
	// A Breadcrumb other than 0 is what go-fabric reads as a fail-safe in use.
	if _, err := e.dev.Node().Root().GeneralCommissioning.MatterWrite(contract.WithSubject(e.ctx, contract.InternalSubject()), gencomm.AttrBreadcrumb, uint64(7)); err != nil {
		t.Fatal(err)
	}
	pe := wantCode(t, e.client.UpdateOperationalCertificate(e.ctx, n.NodeID), protocol.UnknownError, "fail-safe is in use")
	if pe.Certificate != protocol.CertificatePreviousKept {
		t.Fatalf("certificate %q, want %s", pe.Certificate, protocol.CertificatePreviousKept)
	}
	if e.nocs(n.NodeID) != old {
		t.Fatal("the refused update changed the certificate")
	}
	wantCode(t, e.client.UpdateOperationalCertificate(e.ctx, 4242), protocol.NodeNotExists, "")
	wantCode(t, e.client.Call(e.ctx, "update_operational_certificate", nil, nil), protocol.InvalidArguments, "")
}
