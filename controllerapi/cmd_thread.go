// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package controllerapi

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"strings"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/thread"
	"thingfabric.dev/go-fabric/thread/netdiag"

	"thingfabric.dev/go-fabric-server/protocol"
)

// get_thread_border_routers and get_thread_diagnostics answer from go-fabric's
// border-router registry and its Thread diagnostics service; this file maps
// both to matterjs-server's wire shapes. The service has no way in over
// MeshCoP: a stored Thread dataset opens none (docs/protocol.md, "Thread
// networks").

// threadCommands opt the connection in to thread_diagnostics_updated, also when
// they fail (packages/ws-controller/src/server/WebSocketControllerHandler.ts:143-145,
// :815-818 at 8ceddf9a).
var threadCommands = map[string]bool{"get_thread_border_routers": true, "get_thread_diagnostics": true}

// threadBorderRouter is matter.js's BorderRouterEntry, which matterjs-server
// sends as it is (packages/thread-br-client/src/discovery/BorderRouterEntry.ts:15-54
// at 2fc8945be).
type threadBorderRouter struct {
	ExtAddressHex      string   `json:"extAddressHex"`
	ExtendedPanIDHex   string   `json:"extendedPanIdHex,omitempty"`
	NetworkName        string   `json:"networkName,omitempty"`
	VendorName         string   `json:"vendorName,omitempty"`
	ModelName          string   `json:"modelName,omitempty"`
	Hostname           string   `json:"hostname,omitempty"`
	Addresses          []string `json:"addresses"`
	MeshCoPPort        uint16   `json:"meshcopPort,omitempty"`
	TRELPort           uint16   `json:"trelPort,omitempty"`
	ThreadVersion      string   `json:"threadVersion,omitempty"`
	SwVersion          string   `json:"swVersion,omitempty"`
	RecordVersion      string   `json:"recordVersion,omitempty"`
	BorderAgentIDHex   string   `json:"borderAgentIdHex,omitempty"`
	StateBitmapHex     string   `json:"stateBitmapHex,omitempty"`
	ActiveTimestampHex string   `json:"activeTimestampHex,omitempty"`
	PartitionIDHex     string   `json:"partitionIdHex,omitempty"`
	DomainName         string   `json:"domainName,omitempty"`
	Sources            []string `json:"sources"`
	LastSeen           int64    `json:"lastSeen"`
}

// The shapes of a batch (packages/ws-client/src/models/model.ts:25-226 at
// 8ceddf9a). Every field of a node is optional: a node has the records it
// answered.
type (
	threadBatch struct {
		ExtPanIDHex   string       `json:"extPanIdHex"`
		NetworkName   string       `json:"networkName"`
		CollectedAt   int64        `json:"collectedAt"`
		Source        string       `json:"source"`
		Nodes         []threadNode `json:"nodes"`
		PartialReason string       `json:"partialReason,omitempty"`
		ExpiresInMs   *int64       `json:"expiresInMs,omitempty"`
	}
	threadNode struct {
		ExtMacAddress      *string             `json:"extMacAddress,omitempty"`
		Rloc16             *uint16             `json:"rloc16,omitempty"`
		Mode               *threadMode         `json:"mode,omitempty"`
		Timeout            *uint32             `json:"timeout,omitempty"`
		Connectivity       *threadConnectivity `json:"connectivity,omitempty"`
		Route64            *threadRoute64      `json:"route64,omitempty"`
		LeaderData         *threadLeaderData   `json:"leaderData,omitempty"`
		NetworkData        *string             `json:"networkData,omitempty"`
		IPv6Addresses      []string            `json:"ipv6Addresses,omitzero"`
		MacCounters        *threadMacCounters  `json:"macCounters,omitempty"`
		BatteryLevel       *uint8              `json:"batteryLevel,omitempty"`
		SupplyVoltage      *uint16             `json:"supplyVoltage,omitempty"`
		ChildTable         []threadChild       `json:"childTable,omitzero"`
		ChannelPages       []int               `json:"channelPages,omitzero"`
		MaxChildTimeout    *uint32             `json:"maxChildTimeout,omitempty"`
		EUI64              *string             `json:"eui64,omitempty"`
		Version            *uint16             `json:"version,omitempty"`
		VendorName         *string             `json:"vendorName,omitempty"`
		VendorModel        *string             `json:"vendorModel,omitempty"`
		VendorSwVersion    *string             `json:"vendorSwVersion,omitempty"`
		ThreadStackVersion *string             `json:"threadStackVersion,omitempty"`
		VendorAppURL       *string             `json:"vendorAppUrl,omitempty"`
		MleCounters        *threadMleCounters  `json:"mleCounters,omitempty"`
		Unknown            []threadUnknown     `json:"unknown,omitempty"`
	}
	threadMode struct {
		RxOnWhenIdle    bool `json:"rxOnWhenIdle"`
		FTD             bool `json:"ftd"`
		FullNetworkData bool `json:"fullNetworkData"`
	}
	threadConnectivity struct {
		ParentPriority   int8   `json:"parentPriority"`
		LinkQuality3     uint8  `json:"linkQuality3"`
		LinkQuality2     uint8  `json:"linkQuality2"`
		LinkQuality1     uint8  `json:"linkQuality1"`
		LeaderCost       uint8  `json:"leaderCost"`
		IDSequence       uint8  `json:"idSequence"`
		ActiveRouters    uint8  `json:"activeRouters"`
		SEDBufferSize    uint16 `json:"sedBufferSize"`
		SEDDatagramCount uint8  `json:"sedDatagramCount"`
	}
	threadRoute64 struct {
		IDSequence uint8               `json:"idSequence"`
		Entries    []threadRoute64Item `json:"entries"`
	}
	threadRoute64Item struct {
		RouterID       uint8 `json:"routerId"`
		LinkQualityIn  uint8 `json:"linkQualityIn"`
		LinkQualityOut uint8 `json:"linkQualityOut"`
		RouteCost      uint8 `json:"routeCost"`
	}
	threadLeaderData struct {
		PartitionID       uint32 `json:"partitionId"`
		Weighting         uint8  `json:"weighting"`
		DataVersion       uint8  `json:"dataVersion"`
		StableDataVersion uint8  `json:"stableDataVersion"`
		LeaderRouterID    uint8  `json:"leaderRouterId"`
	}
	threadMacCounters struct {
		IfInUnknownProtos  uint32 `json:"ifInUnknownProtos"`
		IfInErrors         uint32 `json:"ifInErrors"`
		IfOutErrors        uint32 `json:"ifOutErrors"`
		IfInUcastPkts      uint32 `json:"ifInUcastPkts"`
		IfInBroadcastPkts  uint32 `json:"ifInBroadcastPkts"`
		IfInDiscards       uint32 `json:"ifInDiscards"`
		IfOutUcastPkts     uint32 `json:"ifOutUcastPkts"`
		IfOutBroadcastPkts uint32 `json:"ifOutBroadcastPkts"`
		IfOutDiscards      uint32 `json:"ifOutDiscards"`
	}
	threadChild struct {
		TimeoutExponent     uint8      `json:"timeoutExponent"`
		TimeoutSeconds      uint32     `json:"timeoutSeconds"`
		IncomingLinkQuality uint8      `json:"incomingLinkQuality"`
		ChildID             uint16     `json:"childId"`
		Mode                threadMode `json:"mode"`
	}
	threadMleCounters struct {
		DisabledRole                  uint16 `json:"disabledRole"`
		DetachedRole                  uint16 `json:"detachedRole"`
		ChildRole                     uint16 `json:"childRole"`
		RouterRole                    uint16 `json:"routerRole"`
		LeaderRole                    uint16 `json:"leaderRole"`
		AttachAttempts                uint16 `json:"attachAttempts"`
		PartitionIDChanges            uint16 `json:"partitionIdChanges"`
		BetterPartitionAttachAttempts uint16 `json:"betterPartitionAttachAttempts"`
		ParentChanges                 uint16 `json:"parentChanges"`
		TrackedTime                   uint64 `json:"trackedTime"`
		DisabledTime                  uint64 `json:"disabledTime"`
		DetachedTime                  uint64 `json:"detachedTime"`
		ChildTime                     uint64 `json:"childTime"`
		RouterTime                    uint64 `json:"routerTime"`
		LeaderTime                    uint64 `json:"leaderTime"`
	}
	threadUnknown struct {
		Type  uint8  `json:"type"`
		Value string `json:"value"`
	}
)

// cmdGetThreadBorderRouters lists the border routers the registry knows
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:1075-1078 at
// 8ceddf9a). Only DNS-SD is read for it.
func cmdGetThreadBorderRouters(_ context.Context, s *Server, _ *call) (any, *protocol.Error) {
	return wireBorderRouters(s.b().BorderRouters().List()), nil
}

// cmdGetThreadDiagnostics answers the diagnostics of one network, or without
// ext_pan_id what is cached of all, and starts collecting those anew
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:2276-2300 at
// 8ceddf9a). Without the service — the host asks no border router — it is null
// and the empty list, as there with the feature disabled. An ext_pan_id of null
// is no id, not an absent one, as there.
func cmdGetThreadDiagnostics(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		ExtPanID json.RawMessage `json:"ext_pan_id"`
		Force    bool            `json:"force"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	svc := s.b().ThreadDiagnostics()
	if a.ExtPanID == nil {
		svc.RefreshAll(a.Force)
		out := []threadBatch{}
		for _, b := range svc.Cached() {
			out = append(out, wireThreadBatch(svc, b))
		}
		return out, nil
	}
	id := string(a.ExtPanID)
	_ = json.Unmarshal(a.ExtPanID, &id) // null and what is no string stay as sent
	if b, err := hex.DecodeString(id); err != nil || len(b) != 8 {
		return nil, protocol.Errorf(protocol.InvalidArguments, "Invalid ext_pan_id %q: expected 16 hex characters", protocol.Clip(id, protocol.LoggedInputBytes))
	}
	b, ok, err := svc.Fetch(ctx, id, a.Force)
	if err != nil {
		return nil, protocol.Errorf(protocol.UnknownError, "get_thread_diagnostics: %v", err)
	}
	if !ok {
		return nil, nil
	}
	return wireThreadBatch(svc, b), nil
}

// threadBatchChanged sends thread_diagnostics_updated to the connections that
// asked for Thread data: the newest batch of a network wins on a slow one, and
// it is encoded when its turn comes, so the time it has left is then's
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:666-682 at
// 8ceddf9a).
func (s *Server) threadBatchChanged(svc *controller.ThreadDiagnostics, b controller.ThreadDiagnosticsBatch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	for c := range s.conns {
		if c.thread.Load() {
			c.send.SendCoalescable("thread:"+b.ExtPANID, func() []byte {
				return protocol.MustEncode(protocol.Event{Event: "thread_diagnostics_updated", Data: wireThreadBatch(svc, b)})
			})
		}
	}
}

func wireBorderRouters(entries []controller.BorderRouter) []threadBorderRouter {
	out := make([]threadBorderRouter, 0, len(entries))
	for i := range entries {
		e := &entries[i]
		w := threadBorderRouter{
			ExtAddressHex: e.ExtAddress, ExtendedPanIDHex: e.ExtPanID, NetworkName: e.NetworkName, VendorName: e.VendorName,
			ModelName: e.ModelName, Hostname: e.HostName, Addresses: unzoned(e.Addresses), MeshCoPPort: e.MeshCoPPort, TRELPort: e.TRELPort,
			ThreadVersion: e.ThreadVersion, SwVersion: e.SoftwareVersion, RecordVersion: e.RecordVersion, BorderAgentIDHex: e.BorderAgentID,
			StateBitmapHex: e.StateBitmap, ActiveTimestampHex: e.ActiveTimestamp, PartitionIDHex: e.PartitionID, DomainName: e.DomainName,
			Sources: make([]string, 0, len(e.Sources)), LastSeen: e.LastSeen.UnixMilli(),
		}
		for _, src := range e.Sources {
			w.Sources = append(w.Sources, string(src))
		}
		out = append(out, w)
	}
	return out
}

// unzoned are addrs in their order without their zone, each once: a zone names
// an interface of this host, and matter.js's entry has none.
func unzoned(addrs []netip.Addr) []string {
	out := make([]string, 0, len(addrs))
	seen := map[netip.Addr]bool{}
	for _, a := range addrs {
		if a = a.WithZone(""); !seen[a] {
			seen[a] = true
			out = append(out, a.String())
		}
	}
	return out
}

// wireReasons are matterjs-server's names of the reasons go-fabric names
// without the source: REST is the only one there is. The others are the same in
// both. no_source is the reason of a network none of whose border routers has
// the REST API; matterjs-server says no_credentials there
// (packages/ws-controller/src/controller/ThreadDiagnosticsService.ts:528-540 at
// 8ceddf9a), which a stored dataset would mend, and here none does. Its
// dashboard shows both alike
// (packages/dashboard/src/pages/network/network-details.ts:965-967 at 8ceddf9a).
var wireReasons = map[netdiag.Reason]string{
	netdiag.ReasonUnreachable:    "rest_unreachable",
	netdiag.ReasonProtocol:       "rest_protocol",
	netdiag.ReasonNoResponsesYet: "rest_no_responses_yet",
}

// wireThreadBatch is a batch in matterjs-server's wire shape
// (packages/ws-controller/src/server/serializeBatch.ts:95-106 at 8ceddf9a).
func wireThreadBatch(svc *controller.ThreadDiagnostics, b controller.ThreadDiagnosticsBatch) threadBatch {
	w := threadBatch{
		ExtPanIDHex: b.ExtPANID, NetworkName: b.NetworkName, CollectedAt: b.CollectedAt.UnixMilli(),
		Source: string(b.Source), Nodes: make([]threadNode, 0, len(b.Nodes)), PartialReason: string(b.Partial),
	}
	if w.Source == "" {
		w.Source = "none"
	}
	if name, ok := wireReasons[b.Partial]; ok {
		w.PartialReason = name
	}
	if left, expires := svc.Remaining(b); expires {
		w.ExpiresInMs = new(left.Milliseconds())
	}
	for i := range b.Nodes {
		w.Nodes = append(w.Nodes, wireThreadNode(&b.Nodes[i]))
	}
	return w
}

// wireThreadNode is one node's records
// (packages/ws-controller/src/server/serializeBatch.ts:19-93 at 8ceddf9a): octets as
// upper-case hex, and the children's addresses and the neighbours of a router
// left out, as there.
func wireThreadNode(r *thread.DiagnosticResponse) threadNode {
	w := threadNode{
		ExtMacAddress: upperHex(r.ExtMACAddress), Rloc16: r.Rloc16, Timeout: r.Timeout,
		Connectivity: (*threadConnectivity)(r.Connectivity), LeaderData: (*threadLeaderData)(r.LeaderData),
		MacCounters: (*threadMacCounters)(r.MacCounters), BatteryLevel: r.BatteryLevel, SupplyVoltage: r.SupplyVoltage,
		MaxChildTimeout: r.MaxChildTimeout, EUI64: upperHex(r.EUI64), Version: r.Version,
		VendorName: r.VendorName, VendorModel: r.VendorModel, VendorSwVersion: r.VendorSwVersion,
		ThreadStackVersion: r.ThreadStackVersion, VendorAppURL: r.VendorAppURL, MleCounters: (*threadMleCounters)(r.MleCounters),
	}
	if r.Mode != nil {
		w.Mode = new(wireThreadMode(*r.Mode))
	}
	if r.Route64 != nil {
		w.Route64 = &threadRoute64{IDSequence: r.Route64.IDSequence, Entries: make([]threadRoute64Item, 0, len(r.Route64.Entries))}
		for _, e := range r.Route64.Entries {
			w.Route64.Entries = append(w.Route64.Entries, threadRoute64Item(e))
		}
	}
	if r.NetworkData != nil {
		w.NetworkData = new(strings.ToUpper(hex.EncodeToString(r.NetworkData.Raw)))
	}
	if r.IPv6Addresses != nil {
		w.IPv6Addresses = make([]string, 0, len(r.IPv6Addresses))
		for _, a := range r.IPv6Addresses {
			octets := a.As16()
			w.IPv6Addresses = append(w.IPv6Addresses, *upperHex(octets[:]))
		}
	}
	if r.ChildTable != nil {
		w.ChildTable = make([]threadChild, 0, len(r.ChildTable))
		for _, c := range r.ChildTable {
			w.ChildTable = append(w.ChildTable, threadChild{
				TimeoutExponent: c.TimeoutExponent, TimeoutSeconds: c.TimeoutSeconds,
				IncomingLinkQuality: c.IncomingLinkQuality, ChildID: c.ChildID, Mode: wireThreadMode(c.Mode),
			})
		}
	}
	if r.ChannelPages != nil {
		// Numbers, not the base64 string of a []byte.
		w.ChannelPages = make([]int, 0, len(r.ChannelPages))
		for _, p := range r.ChannelPages {
			w.ChannelPages = append(w.ChannelPages, int(p))
		}
	}
	for _, u := range r.Unknown {
		w.Unknown = append(w.Unknown, threadUnknown{Type: u.Type, Value: strings.ToUpper(hex.EncodeToString(u.Value))})
	}
	return w
}

func wireThreadMode(m thread.Mode) threadMode {
	return threadMode{RxOnWhenIdle: m.RxOnWhenIdle, FTD: m.FullThreadDevice, FullNetworkData: m.FullNetworkData}
}

// upperHex is b as upper-case hex, nil for none.
func upperHex(b []byte) *string {
	if b == nil {
		return nil
	}
	return new(strings.ToUpper(hex.EncodeToString(b)))
}
