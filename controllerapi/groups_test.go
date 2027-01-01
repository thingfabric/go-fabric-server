// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	groupcastdef "thingfabric.dev/go-fabric/cluster/spec/groupcast"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

// groupNode is the Group Node ID of a group.
func groupNode(id uint16) uint64 { return 0xFFFF_FFFF_FFFF_0000 | uint64(id) }

func testGroup(id uint16, address string) fsclient.Group {
	return fsclient.Group{
		GroupID: id, KeySetID: id, AddressPolicy: address,
		Epochs: []fsclient.GroupEpoch{{Key: bytes.Repeat([]byte{byte(id)}, 16), StartTime: 1}},
	}
}

// joinGroup makes the light a member of g through /ws: KeySetWrite, then
// Groupcast's JoinGroup with the access entry for the group.
func joinGroup(ctx context.Context, t *testing.T, c *fsclient.Client, nodeID uint64, endpoint uint16, g fsclient.Group) {
	t.Helper()
	if _, err := c.DeviceCommand(ctx, nodeID, 0, 63, "KeySetWrite", map[string]any{"groupKeySet": map[string]any{
		"groupKeySetId": g.KeySetID, "groupKeySecurityPolicy": 0,
		"epochKey0": base64.StdEncoding.EncodeToString(g.Epochs[0].Key), "epochStartTime0": g.Epochs[0].StartTime,
		"epochKey1": nil, "epochStartTime1": nil, "epochKey2": nil, "epochStartTime2": nil,
	}}); err != nil {
		t.Fatalf("KeySetWrite: %v", err)
	}
	join := map[string]any{"groupId": g.GroupID, "endpoints": []uint16{endpoint}, "keySetId": g.KeySetID, "useAuxiliaryAcl": true, "mcastAddrPolicy": groupcastdef.MulticastAddrPolicyPerGroup}
	if g.AddressPolicy == fsclient.GroupAddressIANA {
		join["mcastAddrPolicy"] = groupcastdef.MulticastAddrPolicyIanaAddr
	}
	if _, err := c.DeviceCommand(ctx, nodeID, 0, uint32(groupcastdef.ClusterID), "JoinGroup", join); err != nil {
		t.Fatalf("JoinGroup: %v", err)
	}
}

// waitAttribute polls an attribute of the node until it has the value.
func waitAttribute(ctx context.Context, t *testing.T, c *fsclient.Client, nodeID uint64, path, want string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		got, err := c.ReadAttribute(ctx, nodeID, path)
		if err == nil && fmt.Sprint(got[path]) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s is %v (%v), want %s", path, got[path], err, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func lightingLight(t *testing.T) *device.OnOffLight {
	t.Helper()
	light, err := device.NewOnOffLight(t.Context(), device.Options{Surface: matter16, StableKey: device.StringKey("light:1"), Name: "light"},
		onoffdef.Declare{Initial: onoffdef.Patch{OnOff: new(false)}, Features: onoffdef.FeatureLighting})
	if err != nil {
		t.Fatal(err)
	}
	return light
}

// TestGroupReachesMembers: a command and a write to a Group Node ID reach the
// group's member on the address of either policy and answer null; a group
// without a key, before set_group and after remove_group, is error 0 with a
// message naming it.
func TestGroupReachesMembers(t *testing.T) {
	light := lightingLight(t)
	r := newLifeRigWith(t, fabrictest.Topology{Bridged: []node.Endpoint{light}})
	run := r.start()
	c, ctx := run.client, r.ctx
	nodeID := commissionRig(t, r, run)
	ep, ok := light.EndpointNumber()
	if !ok {
		t.Fatal("the light has no endpoint")
	}
	onOff, onTime := fmt.Sprintf("%d/6/0", ep), fmt.Sprintf("%d/6/16385", ep)

	// A group with a key the light is no member of.
	stranger := testGroup(0x0109, "")
	if err := c.SetGroup(ctx, stranger); err != nil {
		t.Fatal(err)
	}
	for i, address := range []string{fsclient.GroupAddressPerGroup, fsclient.GroupAddressIANA} {
		g := testGroup(uint16(0x0101+i), address) //nolint:gosec // G115: 0 or 1
		id := groupNode(g.GroupID)
		wantCode(t, c.GroupCommand(ctx, id, 6, "On", nil), protocol.UnknownError, fmt.Sprintf("group %d", g.GroupID))
		joinGroup(ctx, t, c, nodeID, uint16(ep), g)
		if err := c.SetGroup(ctx, g); err != nil {
			t.Fatal(err)
		}
		if err := c.GroupCommand(ctx, groupNode(stranger.GroupID), 6, "On", nil); err != nil {
			t.Fatal(err)
		}
		// OnTime is sent after the stranger's On: once it is there, so
		// would the On be.
		seconds := 50 + i
		raw, err := c.CallRaw(ctx, "write_attribute", map[string]any{"node_id": id, "attribute_path": "*/6/16385", "value": seconds})
		if err != nil || string(raw) != "null" {
			t.Fatalf("%s: write_attribute answered %s, %v", address, raw, err)
		}
		waitAttribute(ctx, t, c, nodeID, onTime, fmt.Sprint(seconds))
		waitAttribute(ctx, t, c, nodeID, onOff, "false")
		raw, err = c.CallRaw(ctx, "device_command", map[string]any{"node_id": id, "endpoint_id": nil, "cluster_id": 6, "command_name": "on", "payload": map[string]any{}})
		if err != nil || string(raw) != "null" {
			t.Fatalf("%s: device_command answered %s, %v", address, raw, err)
		}
		waitAttribute(ctx, t, c, nodeID, onOff, "true")
		if _, err := c.DeviceCommand(ctx, nodeID, uint16(ep), 6, "Off", nil); err != nil {
			t.Fatal(err)
		}
		if err := c.RemoveGroup(ctx, g.GroupID); err != nil {
			t.Fatal(err)
		}
		wantCode(t, c.GroupCommand(ctx, id, 6, "On", nil), protocol.UnknownError, fmt.Sprintf("group %d", g.GroupID))
	}
}

func commissionRig(t *testing.T, r *lifeRig, run *lifeRun) uint64 {
	t.Helper()
	payload, err := r.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	n, err := run.client.CommissionWithCode(r.ctx, payload.QR, true)
	if err != nil {
		t.Fatalf("commission_with_code: %v", err)
	}
	return n.NodeID
}

// TestGroupsSurviveARestart: after a restart get_groups answers what it did,
// and a command still reaches the member, on the address its policy names.
func TestGroupsSurviveARestart(t *testing.T) {
	light := lightingLight(t)
	r := newLifeRigWith(t, fabrictest.Topology{Bridged: []node.Endpoint{light}})
	run := r.start()
	nodeID := commissionRig(t, r, run)
	ep, _ := light.EndpointNumber()
	g := testGroup(0x0101, fsclient.GroupAddressIANA)
	joinGroup(r.ctx, t, run.client, nodeID, uint16(ep), g)
	if err := run.client.SetGroup(r.ctx, g); err != nil {
		t.Fatal(err)
	}
	before, err := run.client.CallRaw(r.ctx, "get_groups", nil)
	if err != nil {
		t.Fatal(err)
	}
	run.stop()

	again := r.start()
	after, err := again.client.CallRaw(r.ctx, "get_groups", nil)
	if err != nil || !bytes.Equal(before, after) || !strings.Contains(string(after), `"group_id":257`) {
		t.Fatalf("get_groups %s, after the restart %s, %v", before, after, err)
	}
	if err := again.client.GroupCommand(r.ctx, groupNode(g.GroupID), 6, "On", nil); err != nil {
		t.Fatal(err)
	}
	waitAttribute(r.ctx, t, again.client, nodeID, fmt.Sprintf("%d/6/0", ep), "true")
}

// TestGroupArguments: what a group cannot carry is InvalidArguments, although
// the group has a key and would be sent to; so is a node id that names
// neither a node nor a group, on the two commands that take a group.
func TestGroupArguments(t *testing.T) {
	e := newEnv(t, envOptions{})
	if err := e.client.SetGroup(e.ctx, testGroup(0x0101, "")); err != nil {
		t.Fatal(err)
	}
	id := groupNode(0x0101)
	command := func(extra map[string]any) map[string]any {
		m := map[string]any{"node_id": id, "cluster_id": 6, "command_name": "On"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	write := func(path string, value any, extra map[string]any) map[string]any {
		m := map[string]any{"node_id": id, "attribute_path": path, "value": value}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	binding := func(index any) []any {
		return []any{map[string]any{"node": 1, "endpoint": 1, "cluster": 6, "fabricIndex": index}}
	}
	// Our own index on a node is 1 here, and no index is taken in a group.
	for _, c := range []struct {
		command string
		args    map[string]any
		want    string
	}{
		{"device_command", command(map[string]any{"endpoint_id": 1}), "endpoint_id"},
		{"device_command", command(map[string]any{"timed_request_timeout_ms": 0}), "timed_request_timeout_ms"},
		{"device_command", command(map[string]any{"interaction_timeout_ms": 0}), "interaction_timeout_ms"},
		{"device_command", command(map[string]any{"cluster_id": nil}), "cluster_id is required"},
		{"device_command", command(map[string]any{"cluster_id": 0xFFF0}), "has no command"},
		{"device_command", command(map[string]any{"command_name": "Fly"}), "has no command"},
		// A response command (packages/ws-controller/test/GroupcastTest.ts:208-222).
		{"device_command", command(map[string]any{"cluster_id": 4, "command_name": "addGroupResponse"}), "has no command"},
		{"device_command", command(map[string]any{"cluster_id": 257, "command_name": "LockDoor"}), "timed request"},
		{"device_command", command(map[string]any{"payload": map[string]any{"nonsense": 1}}), "nonsense"},
		{"write_attribute", write("1/6/16385", 5, nil), "endpoint"},
		{"write_attribute", write("x/6/16385", 5, nil), "each a number"},
		{"write_attribute", write("*/*/16385", 5, nil), "wildcard cluster or attribute"},
		{"write_attribute", write("*/6/*", 5, nil), "wildcard cluster or attribute"},
		{"write_attribute", write("*/6/16385", 5, map[string]any{"timed_request_timeout_ms": 0}), "timed_request_timeout_ms"},
		{"write_attribute", write("*/65520/0", 5, nil), "not in the server's model"},
		{"write_attribute", write("*/6/4660", 5, nil), "not in the server's model"},
		{"write_attribute", write("*/6/16385", "x", nil), ""},
		{"write_attribute", write("*/30/0", binding(1), nil), "takes no FabricIndex"},
		{"write_attribute", write("*/30/0", binding(2), nil), "takes no FabricIndex"},
	} {
		if _, err := e.client.CallRaw(e.ctx, c.command, c.args); err == nil {
			t.Errorf("%s %v was sent", c.command, c.args)
		} else {
			wantCode(t, err, protocol.InvalidArguments, c.want)
		}
	}
	for _, index := range []any{0, nil} {
		if raw, err := e.client.CallRaw(e.ctx, "write_attribute", write("*/30/0", binding(index), nil)); err != nil || string(raw) != "null" {
			t.Errorf("FabricIndex %v: %s %v", index, raw, err)
		}
	}

	for _, unusable := range []uint64{0, groupNode(0), 0xFFFF_FFFD_0001_0001, 0xFFFF_FFFB_0000_0001, 0xFFFF_FFF0_0000_0000, 0xFFFF_FFFF_FFFE_0101} {
		for _, name := range []string{"device_command", "write_attribute"} {
			err := e.client.Call(e.ctx, name, map[string]any{"node_id": unusable, "endpoint_id": 1, "cluster_id": 6, "command_name": "On", "attribute_path": "1/6/0", "value": 1}, nil)
			wantCode(t, err, protocol.InvalidArguments, "must name one node or one group")
		}
		wantCode(t, e.client.InterviewNode(e.ctx, unusable), protocol.NodeNotExists, "")
	}
	// The other commands take no group.
	wantCode(t, e.client.InterviewNode(e.ctx, id), protocol.NodeNotExists, "")
	wantCode(t, e.client.Call(e.ctx, "batched_device_commands", map[string]any{"node_id": id, "commands": []any{}}, nil), protocol.NodeNotExists, "")
	// A node that does not exist is still NodeNotExists.
	_, err := e.client.DeviceCommand(e.ctx, 4242, 1, 6, "On", nil)
	wantCode(t, err, protocol.NodeNotExists, "")
}

// TestGroupCommands: set_group, get_groups and remove_group, their refusals,
// and that no key is in an answer, an error or a log line.
func TestGroupCommands(t *testing.T) {
	log := &lockedBuffer{}
	debug := slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e := newEnv(t, envOptions{server: controllerapi.Options{Logger: debug}, configure: func(c *controller.Config) { c.Logger = debug }})
	key := hex.EncodeToString([]byte("an epoch key 16b"))
	var answers []string
	call := func(command string, args map[string]any) (json.RawMessage, error) {
		raw, err := e.client.CallRaw(e.ctx, command, args)
		answers = append(answers, string(raw), fmt.Sprint(err))
		return raw, err
	}
	want := func(command string, args map[string]any, answer string) {
		t.Helper()
		if raw, err := call(command, args); err != nil || string(raw) != answer {
			t.Errorf("%s: %s, %v, want %s", command, raw, err, answer)
		}
	}
	set := func(extra map[string]any) map[string]any {
		m := map[string]any{"group_id": 257, "key_set_id": 5, "epoch_key0": key, "epoch_start_time0": 1}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	want("get_groups", nil, `[]`)
	want("set_group", set(nil), `{}`)
	want("get_groups", nil, `[{"group_id":257,"key_set_id":5,"key_security_policy":"TrustFirst","epoch_start_time0":1,"address_policy":"PerGroup"}]`)
	want("set_group", set(map[string]any{
		"epoch_key1": key, "epoch_start_time1": 20, "epoch_key2": strings.ToUpper(key), "epoch_start_time2": 30,
		"key_security_policy": "CacheAndSync", "address_policy": "IanaAddr",
	}), `{}`)
	want("get_groups", nil, `[{"group_id":257,"key_set_id":5,"key_security_policy":"CacheAndSync","epoch_start_time0":1,"epoch_start_time1":20,"epoch_start_time2":30,"address_policy":"IanaAddr"}]`)

	for _, c := range []struct {
		extra map[string]any
		want  string
	}{
		{map[string]any{"group_id": nil}, "group_id is required"},
		{map[string]any{"group_id": 0}, "group 0"},
		{map[string]any{"group_id": 65536}, "group_id"},
		{map[string]any{"key_set_id": nil}, "key_set_id is required"},
		{map[string]any{"key_set_id": 0}, "key set 0"},
		{map[string]any{"epoch_key0": nil, "epoch_start_time0": nil}, "epoch_key0 is required"},
		{map[string]any{"epoch_start_time0": nil}, "stated together"},
		{map[string]any{"epoch_start_time2": 9}, "stated together"},
		{map[string]any{"epoch_key0": key[:30]}, "32 hex digits"},
		{map[string]any{"epoch_key0": key + "zz"}, "32 hex digits"},
		{map[string]any{"epoch_key0": []string{key}}, "hex string"},
		{map[string]any{"epoch_start_time0": key}, "unsigned integer"},
		{map[string]any{"epoch_start_time0": 1.5}, "unsigned integer"},
		{map[string]any{"epoch_start_time0": 0}, "epoch_start_time0 must be at least 1"},
		{map[string]any{"epoch_start_time0": uint64(math.MaxUint64)}, "invalid group key set"},
		{map[string]any{"epoch_key1": key, "epoch_start_time1": 1}, "epoch_start_time1 must be greater"},
		{map[string]any{"epoch_key2": key, "epoch_start_time2": 2}, "epoch_key2 needs epoch_key1"},
		{map[string]any{"epoch_key1": key, "epoch_start_time1": 3, "epoch_key2": key, "epoch_start_time2": 2}, "epoch_start_time2 must be greater"},
		{map[string]any{"key_security_policy": "trust"}, "TrustFirst"},
		{map[string]any{"address_policy": "PerGroupId"}, "PerGroup"},
	} {
		_, err := call("set_group", set(c.extra))
		wantCode(t, err, protocol.InvalidArguments, c.want)
	}
	// Nothing refused was stored.
	want("get_groups", nil, `[{"group_id":257,"key_set_id":5,"key_security_policy":"CacheAndSync","epoch_start_time0":1,"epoch_start_time1":20,"epoch_start_time2":30,"address_policy":"IanaAddr"}]`)

	// A key set whose only epoch is still to come.
	future := uint64(clock.System{}.Now().Add(time.Hour).UnixMicro()) //nolint:gosec // G115: after 1970
	want("set_group", set(map[string]any{"group_id": 258, "key_set_id": 6, "epoch_start_time0": future}), `{}`)
	_, err := call("device_command", map[string]any{"node_id": groupNode(258), "cluster_id": 6, "command_name": "On"})
	wantCode(t, err, protocol.UnknownError, "group 258")
	want("device_command", map[string]any{"node_id": groupNode(257), "cluster_id": 6, "command_name": "On"}, `null`)

	want("remove_group", map[string]any{"group_id": 257}, `{}`)
	want("remove_group", map[string]any{"group_id": 257}, `{}`)
	want("remove_group", map[string]any{"group_id": 258}, `{}`)
	want("get_groups", nil, `[]`)
	_, err = call("remove_group", nil)
	wantCode(t, err, protocol.InvalidArguments, "group_id is required")
	_, err = call("remove_group", map[string]any{"group_id": 0})
	wantCode(t, err, protocol.InvalidArguments, "group 0")

	for _, command := range []string{"set_group", "remove_group", "get_groups"} {
		if !slices.Contains(e.client.ServerInfo().Capabilities, command) {
			t.Errorf("capabilities lack %s", command)
		}
	}
	var logged bytes.Buffer
	log.writeTo(&logged)
	if !strings.Contains(logged.String(), "command=set_group") {
		t.Fatal("the debug log has no set_group request")
	}
	assertNoKey(t, key, logged.String(), strings.Join(answers, "\n"))
}

// assertNoKey fails when a text has the key, or its start, in hex or base64,
// or as slog prints bytes.
func assertNoKey(t *testing.T, key string, texts ...string) {
	t.Helper()
	b, err := hex.DecodeString(key)
	if err != nil {
		t.Fatal(err)
	}
	forms := []string{key[:12], base64.StdEncoding.EncodeToString(b)[:8], strings.Trim(fmt.Sprintf("%d", b[:6]), "[]")}
	for _, text := range texts {
		for _, form := range forms {
			if i := strings.Index(strings.ToLower(text), strings.ToLower(form)); i >= 0 {
				t.Errorf("a key is shown: …%s…", text[max(0, i-120):min(len(text), i+60)])
			}
		}
	}
}
