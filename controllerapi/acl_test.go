// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"

	"thingfabric.dev/go-fabric/datatype"
)

type listResult struct {
	Path struct {
		EndpointID  uint16 `json:"endpoint_id"`
		ClusterID   uint32 `json:"cluster_id"`
		AttributeID uint32 `json:"attribute_id"`
	} `json:"path"`
	Status int `json:"status"`
}

func TestSetACLEntryAndBinding(t *testing.T) {
	e := newEnv(t, envOptions{})
	n := e.commission()
	ctrlID := *e.client.ServerInfo().ControllerNodeID
	var res []listResult
	err := e.client.Call(e.ctx, "set_acl_entry", map[string]any{"node_id": n.NodeID, "entry": []any{
		map[string]any{"privilege": 5, "auth_mode": 2, "subjects": []uint64{ctrlID}, "targets": nil},
		// A self-ACL: dropped, the call still succeeds.
		map[string]any{"privilege": 3, "auth_mode": 2, "subjects": []uint64{n.NodeID}, "targets": nil},
		map[string]any{"privilege": 1, "auth_mode": 2, "subjects": []uint64{ctrlID, n.NodeID}, "targets": []any{map[string]any{"cluster": 6, "endpoint": nil, "device_type": nil}}},
	}}, &res)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Path.EndpointID != 0 || res[0].Path.ClusterID != 31 || res[0].Path.AttributeID != 0 || res[0].Status != 0 {
		t.Fatalf("set_acl_entry %+v", res)
	}
	vals, err := e.client.ReadAttribute(e.ctx, n.NodeID, "0/31/0")
	if err != nil {
		t.Fatal(err)
	}
	acl, _ := vals["0/31/0"].([]any)
	if len(acl) != 2 {
		t.Fatalf("acl %v", vals)
	}
	if first, _ := acl[0].(map[string]any); fmt.Sprint(first["1"]) != "5" {
		t.Fatalf("acl entry %v", acl[0])
	}
	if second, _ := acl[1].(map[string]any); fmt.Sprint(second["3"]) != fmt.Sprintf("[%d]", ctrlID) {
		t.Fatalf("self subject kept: %v", acl[1])
	}

	ep := e.lightEndpoint()
	err = e.client.Call(e.ctx, "set_node_binding", map[string]any{"node_id": n.NodeID, "endpoint": ep, "bindings": []any{
		map[string]any{"node": ctrlID, "group": nil, "endpoint": 1, "cluster": 6},
	}}, &res)
	if err != nil {
		t.Fatal(err)
	}
	// The light serves no Binding: the node's status is the answer.
	if len(res) != 1 || res[0].Path.EndpointID != ep || res[0].Path.ClusterID != 30 || res[0].Status == 0 {
		t.Fatalf("set_node_binding %+v", res)
	}

	for _, c := range []struct {
		command string
		args    map[string]any
		want    string
	}{
		{"set_acl_entry", map[string]any{"node_id": n.NodeID}, "entry is required"},
		{"set_acl_entry", map[string]any{"node_id": n.NodeID, "entry": []any{map[string]any{"privilege": 5}}}, "entry[0] needs privilege and auth_mode"},
		{"set_acl_entry", map[string]any{"node_id": n.NodeID, "entry": []any{map[string]any{"privilege": 5, "auth_mode": 2, "subjects": []any{"x"}}}}, ""},
		{"set_acl_entry", map[string]any{"entry": []any{}}, "node_id is required"},
		{"set_node_binding", map[string]any{"node_id": n.NodeID, "bindings": []any{}}, "endpoint is required"},
		{"set_node_binding", map[string]any{"node_id": n.NodeID, "endpoint": 1}, "bindings is required"},
		{"set_node_binding", map[string]any{"node_id": 4242, "endpoint": 1, "bindings": []any{}}, ""},
	} {
		err := e.client.Call(e.ctx, c.command, c.args, nil)
		var pe *protocol.Error
		if !errors.As(err, &pe) || pe.ErrorCode == 0 && c.want != "" || c.want != "" && !strings.Contains(pe.Details, c.want) {
			t.Errorf("%s %v: %v, want %q", c.command, c.args, err, c.want)
		}
	}
}

// TestACLKeepsThisController: a list that takes this controller's administration
// away is refused before it is sent, by set_acl_entry and by write_attribute.
func TestACLKeepsThisController(t *testing.T) {
	e := newEnv(t, envOptions{})
	n := e.commission()
	us := *e.client.ServerInfo().ControllerNodeID
	light := []any{map[string]any{"cluster": 6, "endpoint": nil, "device_type": nil}}
	entry := func(privilege, mode int, subjects, targets any) map[string]any {
		return map[string]any{"privilege": privilege, "auth_mode": mode, "subjects": subjects, "targets": targets}
	}
	ours := entry(5, 2, []uint64{us}, nil)
	for name, c := range map[string]struct {
		list []any
		kept bool
	}{
		"ours":                      {[]any{ours}, true},
		"ours among others":         {[]any{entry(3, 2, []uint64{4711}, light), entry(5, 2, []uint64{4711, us}, []any{})}, true},
		"every node of the fabric":  {[]any{entry(5, 2, nil, nil)}, true},
		"empty":                     {[]any{}, false},
		"another administrator":     {[]any{entry(5, 2, []uint64{4711}, nil)}, false},
		"only Manage":               {[]any{entry(4, 2, []uint64{us}, nil)}, false},
		"on a target":               {[]any{entry(5, 2, []uint64{us}, light)}, false},
		"through a group, not CASE": {[]any{entry(5, 3, []uint64{us}, nil)}, false},
	} {
		t.Run(name, func(t *testing.T) {
			check := func(command string, err error) {
				t.Helper()
				if c.kept && err != nil {
					t.Errorf("%s: %v", command, err)
				}
				if !c.kept {
					wantCode(t, err, protocol.InvalidArguments, "Administer")
				}
			}
			check("set_acl_entry", e.client.Call(e.ctx, "set_acl_entry", map[string]any{"node_id": n.NodeID, "entry": c.list}, nil))
			raw := make([]any, 0, len(c.list))
			for _, m := range c.list {
				m := m.(map[string]any)
				targets := m["targets"]
				if l, ok := targets.([]any); ok && len(l) > 0 {
					targets = []any{map[string]any{"0": 6, "1": nil, "2": nil}}
				}
				raw = append(raw, map[string]any{"1": m["privilege"], "2": m["auth_mode"], "3": m["subjects"], "4": targets})
			}
			for _, path := range []string{"0/31/0", "*/31/0"} {
				_, err := writeACL(t, e, n.NodeID, path, raw, nil)
				check("write_attribute "+path, err)
			}
			if _, err := e.client.ReadAttribute(e.ctx, n.NodeID, "0/31/0"); err != nil {
				t.Errorf("the device refuses this controller: %v", err)
			}
		})
	}
}

func TestGetVendorNames(t *testing.T) {
	fail := errors.New("offline")
	var down atomic.Bool
	src := func(context.Context) (map[datatype.VendorID]string, error) {
		if down.Load() {
			return nil, fail
		}
		return map[datatype.VendorID]string{4874: "Vendor A", 65521: "Test Vendor", 1: ""}, nil
	}
	e := newEnv(t, envOptions{server: controllerapi.Options{Vendors: src}})
	var all map[string]string
	if err := e.client.Call(e.ctx, "get_vendor_names", nil, &all); err != nil || len(all) != 3 || all["4874"] != "Vendor A" {
		t.Fatalf("all %v %v", all, err)
	}
	var some map[string]string
	if err := e.client.Call(e.ctx, "get_vendor_names", map[string]any{"filter_vendors": []int{65521, 1, 9}}, &some); err != nil || len(some) != 1 || some["65521"] != "Test Vendor" {
		t.Fatalf("filtered %v %v", some, err)
	}
	wantCode(t, e.client.Call(e.ctx, "get_vendor_names", map[string]any{"filter_vendors": []int{70000}}, nil), protocol.InvalidArguments, "70000")
	down.Store(true)
	wantCode(t, e.client.Call(e.ctx, "get_vendor_names", nil, nil), protocol.UnknownError, "offline")
	info := e.client.ServerInfo()
	for _, c := range []string{"set_acl_entry", "set_node_binding", "get_vendor_names"} {
		found := false
		for _, have := range info.Capabilities {
			found = found || have == c
		}
		if !found {
			t.Errorf("capabilities lack %s", c)
		}
	}
}
