// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"encoding/json"
	"net/netip"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/thread"
	"thingfabric.dev/go-fabric/thread/brdiscovery"
	"thingfabric.dev/go-fabric/thread/netdiag"
)

func wantJSON(t *testing.T, what string, v any, want string) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Errorf("%s:\n got %s\nwant %s", what, b, want)
	}
}

// TestWireThreadBatch: the batch as matterjs-server sends it — the cases of its
// packages/ws-controller/test/SerializeBatchTest.ts at 8e5c5ea4, and the names of
// source and reason go-fabric has differently.
func TestWireThreadBatch(t *testing.T) {
	var none *controller.ThreadDiagnostics
	at := time.UnixMilli(1000)
	wantJSON(t, "nobody asked", wireThreadBatch(none, netdiag.Batch{ExtPANID: "AABBCCDDEEFF0011", CollectedAt: at, Partial: netdiag.ReasonBorderRouterUnreachable}),
		`{"extPanIdHex":"AABBCCDDEEFF0011","networkName":"","collectedAt":1000,"source":"none","nodes":[],"partialReason":"border_router_unreachable"}`)
	wantJSON(t, "complete", wireThreadBatch(none, netdiag.Batch{ExtPANID: "AABBCCDDEEFF0011", NetworkName: "TestNet", CollectedAt: at, Source: netdiag.KindOTBRREST}),
		`{"extPanIdHex":"AABBCCDDEEFF0011","networkName":"TestNet","collectedAt":1000,"source":"otbr-rest","nodes":[]}`)
	for reason, want := range map[netdiag.Reason]string{
		netdiag.ReasonBorderRouterUnreachable: "border_router_unreachable",
		netdiag.ReasonNoSource:                "no_source",
		netdiag.ReasonUnreachable:             "rest_unreachable",
		netdiag.ReasonProtocol:                "rest_protocol",
		netdiag.ReasonTimeout:                 "timeout",
		netdiag.ReasonInProgress:              "in_progress",
		netdiag.ReasonNoResponsesYet:          "rest_no_responses_yet",
	} {
		if got := wireThreadBatch(none, netdiag.Batch{Partial: reason}).PartialReason; got != want {
			t.Errorf("%s is %q on the wire, want %q", reason, got, want)
		}
	}
}

// TestWireThreadNode: every record under the wire's name, octets as upper-case
// hex, a record the node did not answer absent and an empty one empty
// (packages/ws-controller/src/server/serializeBatch.ts:19-93 at 8e5c5ea4).
func TestWireThreadNode(t *testing.T) {
	wantJSON(t, "nothing answered", wireThreadNode(&thread.DiagnosticResponse{}), `{}`)
	wantJSON(t, "empty tables", wireThreadNode(&thread.DiagnosticResponse{
		IPv6Addresses: []netip.Addr{}, ChildTable: []thread.ChildTableEntry{}, ChannelPages: []uint8{}, Route64: &thread.Route64{IDSequence: 1},
	}), `{"route64":{"idSequence":1,"entries":[]},"ipv6Addresses":[],"childTable":[],"channelPages":[]}`)
	wantJSON(t, "zeros answered", wireThreadNode(&thread.DiagnosticResponse{Rloc16: new(uint16(0)), Timeout: new(uint32(0)), BatteryLevel: new(uint8(0)), VendorName: new("")}),
		`{"rloc16":0,"timeout":0,"batteryLevel":0,"vendorName":""}`)
	mode := thread.Mode{RxOnWhenIdle: true, FullThreadDevice: true}
	wantJSON(t, "everything", wireThreadNode(&thread.DiagnosticResponse{
		ExtMACAddress: []byte{0xaa, 0xbb, 1, 2, 3, 4, 5, 6}, Rloc16: new(uint16(0x400)), Mode: &mode, Timeout: new(uint32(240)),
		Connectivity:  &thread.Connectivity{ParentPriority: -1, LinkQuality3: 3, LinkQuality2: 2, LinkQuality1: 1, LeaderCost: 4, IDSequence: 5, ActiveRouters: 6, SEDBufferSize: 1280, SEDDatagramCount: 7},
		Route64:       &thread.Route64{IDSequence: 9, Entries: []thread.Route64Entry{{RouterID: 1, LinkQualityIn: 2, LinkQualityOut: 3, RouteCost: 4}}},
		LeaderData:    &thread.LeaderData{PartitionID: 1, Weighting: 2, DataVersion: 3, StableDataVersion: 4, LeaderRouterID: 5},
		NetworkData:   &thread.NetworkData{Raw: []byte{8, 0xfe}},
		IPv6Addresses: []netip.Addr{netip.MustParseAddr("fe80::ab")},
		MacCounters:   &thread.MacCounters{IfInUnknownProtos: 1, IfInErrors: 2, IfOutErrors: 3, IfInUcastPkts: 4, IfInBroadcastPkts: 5, IfInDiscards: 6, IfOutUcastPkts: 7, IfOutBroadcastPkts: 8, IfOutDiscards: 9},
		BatteryLevel:  new(uint8(80)), SupplyVoltage: new(uint16(3000)),
		ChildTable:         []thread.ChildTableEntry{{TimeoutExponent: 8, TimeoutSeconds: 256, IncomingLinkQuality: 3, ChildID: 7, Mode: mode}},
		ChildIPv6Addresses: &thread.ChildIPv6Addresses{Rloc16: 1}, RouterNeighbors: []thread.RouterNeighbor{{Rloc16: 1}},
		ChannelPages: []uint8{0, 2}, MaxChildTimeout: new(uint32(240)), EUI64: []byte{0xff, 0, 0, 0, 0, 0, 0, 1}, Version: new(uint16(4)),
		VendorName: new("Example"), VendorModel: new("Plug"), VendorSwVersion: new("1.2"), ThreadStackVersion: new("OPENTHREAD"), VendorAppURL: new("https://example.com"),
		MleCounters: &thread.MleCounters{
			DisabledRole: 1, DetachedRole: 2, ChildRole: 3, RouterRole: 4, LeaderRole: 5, AttachAttempts: 6, PartitionIDChanges: 7, BetterPartitionAttachAttempts: 8, ParentChanges: 9,
			TrackedTime: 1 << 60, DisabledTime: 11, DetachedTime: 12, ChildTime: 13, RouterTime: 14, LeaderTime: 15,
		},
		Unknown: []thread.UnknownTLV{{Type: 200, Value: []byte{0xde, 0xad}}},
	}), `{"extMacAddress":"AABB010203040506","rloc16":1024,"mode":{"rxOnWhenIdle":true,"ftd":true,"fullNetworkData":false},"timeout":240,`+
		`"connectivity":{"parentPriority":-1,"linkQuality3":3,"linkQuality2":2,"linkQuality1":1,"leaderCost":4,"idSequence":5,"activeRouters":6,"sedBufferSize":1280,"sedDatagramCount":7},`+
		`"route64":{"idSequence":9,"entries":[{"routerId":1,"linkQualityIn":2,"linkQualityOut":3,"routeCost":4}]},`+
		`"leaderData":{"partitionId":1,"weighting":2,"dataVersion":3,"stableDataVersion":4,"leaderRouterId":5},"networkData":"08FE",`+
		`"ipv6Addresses":["FE8000000000000000000000000000AB"],`+
		`"macCounters":{"ifInUnknownProtos":1,"ifInErrors":2,"ifOutErrors":3,"ifInUcastPkts":4,"ifInBroadcastPkts":5,"ifInDiscards":6,"ifOutUcastPkts":7,"ifOutBroadcastPkts":8,"ifOutDiscards":9},`+
		`"batteryLevel":80,"supplyVoltage":3000,`+
		`"childTable":[{"timeoutExponent":8,"timeoutSeconds":256,"incomingLinkQuality":3,"childId":7,"mode":{"rxOnWhenIdle":true,"ftd":true,"fullNetworkData":false}}],`+
		`"channelPages":[0,2],"maxChildTimeout":240,"eui64":"FF00000000000001","version":4,"vendorName":"Example","vendorModel":"Plug","vendorSwVersion":"1.2",`+
		`"threadStackVersion":"OPENTHREAD","vendorAppUrl":"https://example.com",`+
		`"mleCounters":{"disabledRole":1,"detachedRole":2,"childRole":3,"routerRole":4,"leaderRole":5,"attachAttempts":6,"partitionIdChanges":7,"betterPartitionAttachAttempts":8,"parentChanges":9,`+
		`"trackedTime":1152921504606846976,"disabledTime":11,"detachedTime":12,"childTime":13,"routerTime":14,"leaderTime":15},`+
		`"unknown":[{"type":200,"value":"DEAD"}]}`)
}

// TestWireBorderRouters: a field no instance stated is absent,
// addresses and sources always there, no zone.
func TestWireBorderRouters(t *testing.T) {
	wantJSON(t, "none", wireBorderRouters(nil), `[]`)
	wantJSON(t, "entries", wireBorderRouters([]brdiscovery.Entry{
		{ExtAddress: "0A0B0C0D0E0F1011", LastSeen: time.UnixMilli(5)},
		{
			ExtAddress: "AABBCCDDEEFF0011", ExtPanID: "1122334455667788", NetworkName: "Mesh", VendorName: "Example", ModelName: "BR", HostName: "kitchen.local",
			Addresses:   []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("fe80::1%eth0"), netip.MustParseAddr("fe80::1%eth1")},
			MeshCoPPort: 49154, TRELPort: 1234, ThreadVersion: "1.3.0", SoftwareVersion: "9", RecordVersion: "1", DomainName: "Default",
			BorderAgentID: "00FF", StateBitmap: "000001B1", ActiveTimestamp: "0000000000010000", PartitionID: "01020304",
			Sources: []brdiscovery.Source{brdiscovery.SourceMeshCoP, brdiscovery.SourceTREL}, LastSeen: time.UnixMilli(1735689590000),
		},
	}), `[{"extAddressHex":"0A0B0C0D0E0F1011","addresses":[],"sources":[],"lastSeen":5},`+
		`{"extAddressHex":"AABBCCDDEEFF0011","extendedPanIdHex":"1122334455667788","networkName":"Mesh","vendorName":"Example","modelName":"BR","hostname":"kitchen.local",`+
		`"addresses":["192.0.2.1","fe80::1"],"meshcopPort":49154,"trelPort":1234,"threadVersion":"1.3.0","swVersion":"9","recordVersion":"1","borderAgentIdHex":"00FF",`+
		`"stateBitmapHex":"000001B1","activeTimestampHex":"0000000000010000","partitionIdHex":"01020304","domainName":"Default","sources":["meshcop","trel"],"lastSeen":1735689590000}]`)
}
