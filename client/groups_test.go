// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package client

import (
	"bytes"
	"testing"
)

func TestGroupCommands(t *testing.T) {
	f := &fake{first: serverInfo, answers: map[string]string{
		"get_groups":      `[{"group_id":257,"key_set_id":5,"key_security_policy":"TrustFirst","epoch_start_time0":1,"epoch_start_time1":2,"address_policy":"IanaAddr"}]`,
		"write_attribute": `null`,
	}}
	ctx := testCtx(t)
	c, err := Dial(ctx, serve(t, f), Options{NoListen: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	check := func(command, args string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		sameJSON(t, command, f.last(t, command).Args, args)
	}
	key := bytes.Repeat([]byte{0xAB}, 16)
	const keyHex = "abababababababababababababababab"
	check("set_group", `{"group_id":257,"key_set_id":5,"epoch_key0":"`+keyHex+`","epoch_start_time0":1}`,
		c.SetGroup(ctx, Group{GroupID: 257, KeySetID: 5, Epochs: []GroupEpoch{{Key: key, StartTime: 1}}}))
	check("set_group", `{"group_id":257,"key_set_id":5,"epoch_key0":"`+keyHex+`","epoch_start_time0":1,"epoch_key1":"`+keyHex+`","epoch_start_time1":2,"key_security_policy":"CacheAndSync","address_policy":"IanaAddr"}`,
		c.SetGroup(ctx, Group{
			GroupID: 257, KeySetID: 5, Epochs: []GroupEpoch{{Key: key, StartTime: 1}, {Key: key, StartTime: 2}},
			KeySecurityPolicy: "CacheAndSync", AddressPolicy: GroupAddressIANA,
		}))
	if err := c.SetGroup(ctx, Group{GroupID: 1, KeySetID: 1, Epochs: make([]GroupEpoch, 4)}); err == nil {
		t.Error("four epochs were sent")
	}
	check("remove_group", `{"group_id":257}`, c.RemoveGroup(ctx, 257))
	groups, err := c.GetGroups(ctx)
	if err != nil || len(groups) != 1 || groups[0].GroupID != 257 || groups[0].EpochStartTime1 == nil || groups[0].EpochStartTime2 != nil || groups[0].AddressPolicy != GroupAddressIANA {
		t.Errorf("get_groups %+v %v", groups, err)
	}
	check("device_command", `{"node_id":18446744073709486337,"cluster_id":6,"command_name":"On","payload":{}}`,
		c.GroupCommand(ctx, 18446744073709486337, 6, "On", nil))
	res, err := c.WriteAttribute(ctx, 18446744073709486337, "*/6/16385", 5)
	check("write_attribute", `{"node_id":18446744073709486337,"attribute_path":"*/6/16385","value":5}`, err)
	if res != nil {
		t.Errorf("a write to a group answered %+v", res)
	}
}
