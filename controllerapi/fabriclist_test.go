// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

type wsWriteResult struct {
	Path struct {
		EndpointID  uint16 `json:"EndpointId"`
		ClusterID   uint32 `json:"ClusterId"`
		AttributeID uint32 `json:"AttributeId"`
	} `json:"Path"`
	Status int `json:"Status"`
}

// aclWithIndex is the node's ACL as read, every entry's FabricIndex (tag
// 254) set to idx (nil: null; "-": left out).
func aclWithIndex(t *testing.T, e *env, nodeID uint64, idx any) []any {
	t.Helper()
	vals, err := e.client.ReadAttribute(e.ctx, nodeID, "0/31/0")
	if err != nil {
		t.Fatal(err)
	}
	acl, _ := vals["0/31/0"].([]any)
	if len(acl) == 0 {
		t.Fatalf("acl %v", vals)
	}
	for _, entry := range acl {
		m, _ := entry.(map[string]any)
		if idx == "-" {
			delete(m, "254")
		} else {
			m["254"] = idx
		}
	}
	return acl
}

func ourIndex(t *testing.T, e *env, nodeID uint64) uint64 {
	t.Helper()
	vals, err := e.client.ReadAttribute(e.ctx, nodeID, "0/62/5")
	if err != nil {
		t.Fatal(err)
	}
	var idx uint64
	if _, err := fmt.Sscan(fmt.Sprint(vals["0/62/5"]), &idx); err != nil || idx == 0 {
		t.Fatalf("CurrentFabricIndex %v", vals)
	}
	return idx
}

func writeACL(t *testing.T, e *env, nodeID uint64, path string, acl []any, extra map[string]any) ([]wsWriteResult, error) {
	t.Helper()
	args := map[string]any{"node_id": nodeID, "attribute_path": path, "value": acl}
	for k, v := range extra {
		args[k] = v
	}
	var res []wsWriteResult
	err := e.client.Call(e.ctx, "write_attribute", args, &res)
	return res, err
}

// TestFabricScopedListWrite: a write of a fabric-scoped list takes only our
// fabric's entries (ourFabricEntriesOf,
// packages/ws-controller/src/controller/ControllerCommandHandler.ts:400-440 at
// 8ceddf9a; docs/websockets_api.md:608-617): an entry with 0, null, no
// FabricIndex or ours is written, one of another fabric refuses the write
// before anything is sent — 135 for a specific endpoint, InvalidArguments for
// a wildcard.
func TestFabricScopedListWrite(t *testing.T) {
	e := newEnv(t, envOptions{})
	n := e.commission()
	ours := ourIndex(t, e, n.NodeID)

	for _, idx := range []any{0, nil, "-", ours} {
		res, err := writeACL(t, e, n.NodeID, "0/31/0", aclWithIndex(t, e, n.NodeID, idx), nil)
		if err != nil || len(res) != 1 || res[0].Status != 0 {
			t.Fatalf("FabricIndex %v: %+v, %v", idx, res, err)
		}
	}
	before := aclWithIndex(t, e, n.NodeID, ours)

	foreign := aclWithIndex(t, e, n.NodeID, ours+1)
	res, err := writeACL(t, e, n.NodeID, "0/31/0", foreign, nil)
	if err != nil || len(res) != 1 || res[0].Status != 135 || res[0].Path.ClusterID != 31 || res[0].Path.EndpointID != 0 {
		t.Fatalf("an entry of another fabric: %+v, %v", res, err)
	}
	// Timed, the same refusal.
	res, err = writeACL(t, e, n.NodeID, "0/31/0", foreign, map[string]any{"timed_request_timeout_ms": 2000})
	if err != nil || len(res) != 1 || res[0].Status != 135 {
		t.Fatalf("a timed write naming another fabric: %+v, %v", res, err)
	}
	// A string index, which go-fabric's encoder would send as tag 254:
	// read as one, in decimal or 0x hex, and refused the same.
	for _, idx := range []string{fmt.Sprint(ours + 1), fmt.Sprintf("0x%02X", ours+1), "x"} {
		res, err = writeACL(t, e, n.NodeID, "0/31/0", aclWithIndex(t, e, n.NodeID, idx), nil)
		if err != nil || len(res) != 1 || res[0].Status != 135 {
			t.Fatalf("FabricIndex %q: %+v, %v", idx, res, err)
		}
	}
	_, err = writeACL(t, e, n.NodeID, "*/31/0", foreign, nil)
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.ErrorCode != protocol.InvalidArguments || !strings.Contains(pe.Details, "is not ours") {
		t.Fatalf("a wildcard write naming another fabric: %v", err)
	}
	after := aclWithIndex(t, e, n.NodeID, ours)
	if b, a := mustJSON(t, before), mustJSON(t, after); b != a {
		t.Fatalf("a refused write changed the ACL:\n%s\n%s", b, a)
	}
}

// TestFabricScopedListWriteIndexUnknown: while our fabric index on the
// node is not known, any FabricIndex but 0 or null refuses the write, and
// a write to a specific endpoint without timed_request_timeout_ms answers
// 135 even without one — set_acl_entry and set_node_binding too
// (docs/websockets_api.md:615-617 at 8ceddf9a); a timed or wildcard write
// without a FabricIndex is sent.
func TestFabricScopedListWriteIndexUnknown(t *testing.T) {
	e := newEnv(t, envOptions{})
	n := e.commission()
	ours := ourIndex(t, e, n.NodeID)
	t.Cleanup(controllerapi.SetFabricIndexOnPeer(func(*client.Node) datatype.FabricIndex { return 0 }))

	res, err := writeACL(t, e, n.NodeID, "0/31/0", aclWithIndex(t, e, n.NodeID, ours), nil)
	if err != nil || len(res) != 1 || res[0].Status != 135 {
		t.Fatalf("an unchecked FabricIndex: %+v, %v", res, err)
	}
	_, err = writeACL(t, e, n.NodeID, "*/31/0", aclWithIndex(t, e, n.NodeID, ours), nil)
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.ErrorCode != protocol.InvalidArguments || !strings.Contains(pe.Details, "not known yet") {
		t.Fatalf("a wildcard write with an unchecked FabricIndex: %v", err)
	}
	res, err = writeACL(t, e, n.NodeID, "0/31/0", aclWithIndex(t, e, n.NodeID, 0), nil)
	if err != nil || len(res) != 1 || res[0].Status != 135 {
		t.Fatalf("an untimed write without a FabricIndex: %+v, %v", res, err)
	}
	res, err = writeACL(t, e, n.NodeID, "0/31/0", aclWithIndex(t, e, n.NodeID, 0), map[string]any{"timed_request_timeout_ms": 2000})
	if err != nil || len(res) != 1 || res[0].Status != 0 {
		t.Fatalf("a timed write without a FabricIndex: %+v, %v", res, err)
	}
	res, err = writeACL(t, e, n.NodeID, "*/31/0", aclWithIndex(t, e, n.NodeID, nil), nil)
	if err != nil || len(res) != 1 || res[0].Status != 0 {
		t.Fatalf("a wildcard write without a FabricIndex: %+v, %v", res, err)
	}

	ctrlID := *e.client.ServerInfo().ControllerNodeID
	var lres []listResult
	if err := e.client.Call(e.ctx, "set_acl_entry", map[string]any{"node_id": n.NodeID, "entry": []any{
		map[string]any{"privilege": 5, "auth_mode": 2, "subjects": []uint64{ctrlID}, "targets": nil},
	}}, &lres); err != nil || len(lres) != 1 || lres[0].Status != 135 {
		t.Fatalf("set_acl_entry: %+v, %v", lres, err)
	}
	if err := e.client.Call(e.ctx, "set_node_binding", map[string]any{"node_id": n.NodeID, "endpoint": e.lightEndpoint(), "bindings": []any{
		map[string]any{"node": ctrlID, "group": nil, "endpoint": 1, "cluster": 6},
	}}, &lres); err != nil || len(lres) != 1 || lres[0].Status != 135 || lres[0].Path.ClusterID != 30 {
		t.Fatalf("set_node_binding: %+v, %v", lres, err)
	}
}

// TestListWriteStatus: a list goes to one endpoint in chunks, each with its own
// status, and the answer is one entry, the first failure if there is one
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:1899-1913 at
// 8ceddf9a); to every endpoint it goes whole.
func TestListWriteStatus(t *testing.T) {
	e := newEnv(t, envOptions{})
	n := e.commission()
	// GroupKeyMap: a mapping to the IPK, key set 0, is refused.
	good := map[string]any{"groupId": 1, "groupKeySetId": 42}
	bad := map[string]any{"groupId": 2, "groupKeySetId": 0}
	for name, c := range map[string]struct {
		path   string
		value  []any
		failed bool
	}{
		"accepted":           {"0/63/0", []any{good}, false},
		"empty":              {"0/63/0", []any{}, false},
		"an element refused": {"0/63/0", []any{good, bad}, true},
		"wildcard":           {"*/63/0", []any{good}, false},
		"wildcard refused":   {"*/63/0", []any{good, bad}, true},
	} {
		res, err := writeACL(t, e, n.NodeID, c.path, c.value, nil)
		if err != nil || len(res) != 1 || (res[0].Status != 0) != c.failed {
			t.Errorf("%s: %+v, %v", name, res, err)
		}
	}
}

// TestWriteRefusedAsAWhole: a device that answers a write with a status alone
// gives one endpoint that status in the result, set_acl_entry and
// set_node_binding too, and is an error for a wildcard endpoint
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:1688-1689,
// :1914-1922 at 8ceddf9a). Any other failure is an error.
func TestWriteRefusedAsAWhole(t *testing.T) {
	e := newEnv(t, envOptions{})
	n := e.commission()
	var fail error
	t.Cleanup(controllerapi.SetWriteToNode(func(*client.Node, context.Context, []client.WriteRequest, client.WriteOptions) (client.WriteStatuses, error) {
		return nil, fail
	}))
	ctrlID := *e.client.ServerInfo().ControllerNodeID
	acl := map[string]any{"node_id": n.NodeID, "entry": []any{map[string]any{"privilege": 5, "auth_mode": 2, "subjects": []uint64{ctrlID}, "targets": nil}}}
	binding := map[string]any{"node_id": n.NodeID, "endpoint": 1, "bindings": []any{map[string]any{"node": ctrlID, "group": nil, "endpoint": 1, "cluster": 6}}}

	fail = &client.StatusError{Status: contract.StatusResourceExhausted}
	res, err := writeACL(t, e, n.NodeID, "0/63/0", []any{}, nil)
	if err != nil || len(res) != 1 || res[0].Status != 0x89 || res[0].Path.ClusterID != 63 {
		t.Errorf("one endpoint: %+v, %v", res, err)
	}
	if res, err = writeACL(t, e, n.NodeID, "*/63/0", []any{}, nil); err == nil {
		t.Errorf("wildcard: %+v", res)
	}
	for command, args := range map[string]map[string]any{"set_acl_entry": acl, "set_node_binding": binding} {
		var lres []listResult
		if err := e.client.Call(e.ctx, command, args, &lres); err != nil || len(lres) != 1 || lres[0].Status != 0x89 {
			t.Errorf("%s: %+v, %v", command, lres, err)
		}
	}

	fail = client.ErrClosed
	if res, err = writeACL(t, e, n.NodeID, "0/63/0", []any{}, nil); err == nil {
		t.Errorf("a write not sent: %+v", res)
	}
	var lres []listResult
	if err := e.client.Call(e.ctx, "set_node_binding", binding, &lres); err == nil {
		t.Errorf("a binding not sent: %+v", lres)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
