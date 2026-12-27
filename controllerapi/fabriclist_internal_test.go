// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"encoding/json"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// TestOurFabricEntries is ourFabricEntriesOf's table
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:400-440
// at 8ceddf9a) over the JSON value, the FabricIndex named by its id or its
// name, as go-fabric's encoder reads a member.
func TestOurFabricEntries(t *testing.T) {
	acl := schema.ClusterByName("AccessControl").AttributeByName("acl")
	binding := schema.ClusterByName("Binding").AttributeByName("binding")
	label := schema.ClusterByName("BasicInformation").AttributeByName("nodeLabel")
	if acl == nil || !acl.FabricScopedList || binding == nil || !binding.FabricScopedList || label == nil || label.FabricScopedList {
		t.Fatalf("FabricScopedList: acl %v, binding %v, nodeLabel %v", acl, binding, label)
	}
	for _, c := range []struct {
		attr    *schema.Attribute
		in      string
		ours    uint8
		want    string // the value sent; "" for unchanged
		refusal string
	}{
		{acl, `[{"1":5,"254":0},{"1":3,"254":null}]`, 2, `[{"1":5},{"1":3}]`, ""},
		{acl, `[{"1":5,"FabricIndex":0},{"1":3,"fabricIndex":null}]`, 2, `[{"1":5},{"1":3}]`, ""},
		{acl, `[{"1":5,"254":2},{"1":3}]`, 2, "", ""},
		{acl, `[{"1":5,"254":2},{"1":3,"254":3}]`, 2, "", "an entry of fabric 3 is not ours"},
		{acl, `[{"1":5,"fabricIndex":3}]`, 2, "", "an entry of fabric 3 is not ours"},
		{acl, `[{"1":5,"254":2}]`, 0, "", "an entry names fabric 2, and our fabric index on the node is not known yet"},
		{acl, `[{"1":5,"254":0}]`, 0, `[{"1":5}]`, ""},
		{binding, `[{"1":7,"254":0,"2":1}]`, 1, `[{"1":7,"2":1}]`, ""},
		// go-fabric's encoder reads a string index in decimal or 0x hex,
		// and an object key in any base: read the same, or refused.
		{acl, `[{"1":5,"254":"2"}]`, 2, "", ""},
		{acl, `[{"1":5,"fabricIndex":"0x02"}]`, 2, "", ""},
		{acl, `[{"1":5,"254":"0X02"}]`, 2, "", ""},
		{acl, `[{"1":5,"254":"0"}]`, 2, `[{"1":5}]`, ""},
		{acl, `[{"1":5,"254":"3"}]`, 2, "", "an entry of fabric 3 is not ours"},
		{acl, `[{"1":5,"254":"0x03"}]`, 2, "", "an entry of fabric 3 is not ours"},
		{acl, `[{"1":5,"254":"0X03"}]`, 2, "", "an entry of fabric 3 is not ours"},
		{acl, `[{"1":5,"0xFE":3}]`, 2, "", "an entry of fabric 3 is not ours"},
		{acl, `[{"1":5,"0xfe":0}]`, 2, `[{"1":5}]`, ""},
		{acl, `[{"1":5,"254":"x"}]`, 2, "", "is not a fabric index"},
		{acl, `[{"1":5,"254":{"1":2}}]`, 2, "", "is not a fabric index"},
		{acl, `[{"1":5,"254":true}]`, 2, "", "is not a fabric index"},
		{acl, `[{"1":5,"254":-1}]`, 2, "", "is not a fabric index"},
		{acl, `[{"1":5,"254":2.5}]`, 2, "", "is not a fabric index"},
		{acl, `"not a list"`, 2, "", "is not a list of entries"},
		{acl, `{"1":5,"254":3}`, 2, "", "is not a list of entries"},
		{acl, `[1,null]`, 2, "", "is not an object"},
		{label, `[{"254":9}]`, 2, "", ""},
	} {
		got, refusal, err := ourFabricEntries(c.attr, json.RawMessage(c.in), datatype.FabricIndex(c.ours), "our fabric index on the node is not known yet")
		if err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		if c.refusal == "" && refusal != "" || c.refusal != "" && !strings.Contains(refusal, c.refusal) {
			t.Errorf("%s (ours %d): refusal %q, want %q", c.in, c.ours, refusal, c.refusal)
		}
		want := c.want
		if want == "" {
			want = c.in
		}
		if string(got) != want {
			t.Errorf("%s (ours %d): sent %s, want %s", c.in, c.ours, got, want)
		}
	}
	if _, _, err := ourFabricEntries(acl, json.RawMessage(`[{`), 1, ""); err == nil {
		t.Error("a value that is no JSON passed")
	}
}
