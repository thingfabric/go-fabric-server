// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	model "thingfabric.dev/go-fabric/schema"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// nodeState is the cache entry of one commissioned node: its attributes in
// wire form and what the node data derives from them — matterjs-server's
// AttributeDataCache NodeSnapshot
// (packages/ws-controller/src/controller/AttributeDataCache.ts:35-38) with the
// availability packages/ws-controller/src/controller/Nodes.ts keeps (:21-27).
type nodeState struct {
	nodeID datatype.NodeID
	local  string
	attrs  map[string]json.RawMessage
	// matter is the Matter version attrs were rendered by, the node's then.
	matter *model.VersionProfile
	// clusters are the rendered attribute keys and the data version of
	// each "endpoint/cluster", so a report re-renders only the clusters it
	// changed.
	clusters  map[string]clusterState
	endpoints map[datatype.EndpointNumber]bool
	parents   map[datatype.EndpointNumber]datatype.EndpointNumber
	available bool
	// primed is set once the node was Connected since the server started —
	// matterjs-server's change bus latching the peer as reporting from its
	// first established subscription
	// (packages/ws-controller/src/controller/PeerChangeBus.ts:60-66, :115-117,
	// :118-129 at 8ceddf9a). Before, a change is sent as node_updated only, as
	// the values of a first report are not sent as attribute_updated
	// (docs/websockets_api.md:2165). go-fabric's Connected additionally needs
	// a session (controller/client/network.go:668 at v0.28.0), so this
	// approximates the latch.
	primed bool
	// restored is set for an entry built at Start from the stored nodes
	// (matterjs-server registers those with restored=true,
	// packages/ws-controller/src/controller/ControllerCommandHandler.ts:1269,
	// a commissioned one with false, :2595); such a node is not available
	// before it is primed.
	restored bool
	// nested is set once a value of the node was left out for its nesting
	// (renderable): the log says so once per node.
	nested        bool
	commissioned  time.Time
	lastInterview time.Time
}

type clusterState struct {
	version    datatype.DataVersion
	hasVersion bool
	keys       []string
}

// The ids the node data derives fields from, by the snapshot's names.
var (
	basicInformation   = schema.ClusterByName("BasicInformation")
	descriptor         = schema.ClusterByName("Descriptor")
	aggregatorType     = schema.DeviceTypeByName("Aggregator")
	attrSpecVersion    = basicInformation.AttributeByName("SpecificationVersion")
	attrDataModelRev   = basicInformation.AttributeByName("DataModelRevision")
	attrVendorID       = basicInformation.AttributeByName("VendorId")
	attrProductID      = basicInformation.AttributeByName("ProductId")
	attrDeviceTypeList = descriptor.AttributeByName("DeviceTypeList")
)

// snapshot renders a node's image; prev, when not nil, lends the rendered
// values of the clusters whose data version did not change, while the node
// stays at its Matter version, and carries
// primed and restored (Start passes an empty entry with restored set).
// nil for a node
// that is not commissioned — Node.IsCommissioned, not PeerAddress, which
// since go-fabric v0.25.0 also answers for a node that failed to load
// (controller/client/record.go:714-754); such a node stays off /ws.
func (s *Server) snapshot(n *client.Node, prev *nodeState) *nodeState {
	if !n.IsCommissioned() {
		return nil
	}
	addr, ok := n.PeerAddress()
	if !ok {
		return nil
	}
	matter := n.Version()
	st := &nodeState{
		nodeID: addr.NodeID, local: n.ID(),
		attrs: map[string]json.RawMessage{}, clusters: map[string]clusterState{},
		endpoints: map[datatype.EndpointNumber]bool{}, parents: map[datatype.EndpointNumber]datatype.EndpointNumber{},
		commissioned: n.Record().CommissionedAt, matter: matter,
	}
	if prev != nil {
		st.primed, st.restored, st.lastInterview, st.nested = prev.primed, prev.restored, prev.lastInterview, prev.nested
		if !prev.commissioned.IsZero() {
			st.commissioned = prev.commissioned
		}
	}
	if st.lastInterview.IsZero() {
		st.lastInterview = time.Now()
	}
	st.setState(n.ConnectionState())
	for _, ep := range n.Endpoints() {
		if !ep.Installed() {
			continue
		}
		num := ep.Number()
		st.endpoints[num] = true
		if num != 0 {
			if o := ep.Owner(); o != nil {
				st.parents[num] = o.Number()
			}
		}
		for _, c := range ep.Clusters() {
			key := clusterKey(num, c.ID())
			version, hasVersion := c.Version()
			if prev != nil && prev.matter == matter {
				if pc, ok := prev.clusters[key]; ok && hasVersion && pc.hasVersion && pc.version == version {
					for _, k := range pc.keys {
						if v, ok := prev.attrs[k]; ok {
							st.attrs[k] = v
						}
					}
					st.clusters[key] = pc
					continue
				}
			}
			cs := clusterState{version: version, hasVersion: hasVersion}
			for _, id := range c.AttributeList() {
				v, ok := c.Value(id)
				if !ok {
					continue
				}
				k := attrKey(num, c.ID(), id)
				st.attrs[k] = attributeJSON(matter, c.ID(), id, v)
				if !renderable(v) {
					s.warnNested(st, slog.String("attribute", k))
				}
				cs.keys = append(cs.keys, k)
			}
			st.clusters[key] = cs
		}
	}
	return st
}

// setState takes the node's connection state: primed latches on the
// first Connected, available follows availableFor.
func (st *nodeState) setState(state client.ConnectionState) {
	if state == client.Connected {
		st.primed = true
	}
	st.available = availableFor(state, st.restored, st.primed)
}

// availableFor is matterjs-server's availability of a node
// (packages/ws-controller/src/controller/Nodes.ts:122-137 at 8ceddf9a): its
// connection state is Connected or Reconnecting (:127-129), and it does not
// wait for its first report (:135-137) — only a restored node waits, until it
// is primed
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:1091-1093).
func availableFor(state client.ConnectionState, restored, primed bool) bool {
	if state != client.Connected && state != client.Reconnecting {
		return false
	}
	return !restored || primed
}

// nodeData is MatterNodeData (packages/ws-client/src/models/node.ts:9-33).
type nodeData struct {
	NodeID                 uint64                     `json:"node_id"`
	DateCommissioned       string                     `json:"date_commissioned"`
	LastInterview          string                     `json:"last_interview"`
	InterviewVersion       int                        `json:"interview_version"`
	Available              bool                       `json:"available"`
	IsBridge               bool                       `json:"is_bridge"`
	Attributes             map[string]json.RawMessage `json:"attributes"`
	AttributeSubscriptions []any                      `json:"attribute_subscriptions"`
	MatterVersion          *string                    `json:"matter_version,omitempty"`
	EndpointParents        map[string]uint16          `json:"endpoint_parents"`
}

// interviewVersion is matterjs-server's constant
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:1406).
const interviewVersion = 6

func (st *nodeState) data() nodeData {
	d := nodeData{
		NodeID:                 uint64(st.nodeID),
		DateCommissioned:       dateString(st.commissioned),
		LastInterview:          dateString(st.lastInterview),
		InterviewVersion:       interviewVersion,
		Available:              st.available,
		IsBridge:               st.isBridge(),
		Attributes:             st.attrs,
		AttributeSubscriptions: []any{},
		MatterVersion:          st.matterVersion(),
		EndpointParents:        map[string]uint16{},
	}
	// endpoint_parents has an entry per endpoint of attributes whose parent is
	// known, the root left out
	// (packages/ws-controller/src/controller/AttributeDataCache.ts:234-254).
	for k := range st.attrs {
		ep, err := strconv.ParseUint(k[:strings.IndexByte(k, '/')], 10, 16)
		if err != nil || ep == 0 {
			continue
		}
		if p, ok := st.parents[datatype.EndpointNumber(ep)]; ok {
			d.EndpointParents[strconv.FormatUint(ep, 10)] = uint16(p)
		}
	}
	return d
}

// dateString is matterjs-server's getDateAsString
// (packages/ws-controller/src/server/Converters.ts:657-668): local time,
// milliseconds and three zero microsecond digits, no zone. A zero time is the
// current one, as getNodeDetails falls back to Date.now()
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:1403-1405).
func dateString(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.Local().Format("2006-01-02T15:04:05.000") + "000"
}

// isBridge is matterjs-server's isBridgeNode
// (packages/ws-controller/src/util/bridgeDetection.ts:28-38): any endpoint's
// DeviceTypeList holds the Aggregator device type.
func (st *nodeState) isBridge() bool {
	if aggregatorType == nil || attrDeviceTypeList == nil {
		return false
	}
	suffix := "/" + strconv.FormatUint(uint64(descriptor.ID), 10) + "/" + strconv.FormatUint(uint64(attrDeviceTypeList.ID), 10)
	for k, v := range st.attrs {
		if !strings.HasSuffix(k, suffix) || strings.Count(k, "/") != 2 {
			continue
		}
		list, _ := decodeAny(v).([]any)
		for _, e := range list {
			if m, ok := e.(map[string]any); ok && numberIs(m["0"], uint64(aggregatorType.ID)) {
				return true
			}
		}
	}
	return false
}

// matterVersion is matterjs-server's determineMatterVersion
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:203-225):
// the SpecificationVersion as major.minor.patch (its top three bytes), else an
// estimate from DataModelRevision. The bytes are go-fabric's
// client.SpecVersionOf; the string keeps matterjs-server's three components
// (the reserved byte is not shown, as there).
func (st *nodeState) matterVersion() *string {
	if basicInformation == nil {
		return nil
	}
	if attrSpecVersion != nil {
		if v, ok := uintOf(st.attrs[attrKey(0, datatype.ClusterID(basicInformation.ID), datatype.AttributeID(attrSpecVersion.ID))]); ok && v > 0 && v <= 0xFFFFFFFF {
			sv := client.SpecVersionOf(uint32(v))
			s := fmt.Sprintf("%d.%d.%d", sv.Major, sv.Minor, sv.Patch)
			return &s
		}
	}
	if attrDataModelRev != nil {
		if v, ok := uintOf(st.attrs[attrKey(0, datatype.ClusterID(basicInformation.ID), datatype.AttributeID(attrDataModelRev.ID))]); ok {
			var s string
			switch {
			case v <= 16:
				s = "<1.2.0"
			case v == 17:
				s = "1.2.0"
			default:
				return nil
			}
			return &s
		}
	}
	return nil
}

// nodeListLocked is the node data of every node in node id order; the
// caller holds s.mu.
func (s *Server) nodeListLocked(onlyAvailable bool) []any {
	states := slices.Collect(maps.Values(s.nodes))
	sort.Slice(states, func(i, j int) bool { return states[i].nodeID < states[j].nodeID })
	out := make([]any, 0, len(states)+len(s.testNodes))
	for _, st := range states {
		if onlyAvailable && !st.available {
			continue
		}
		out = append(out, st.data())
	}
	// The test nodes follow, as matterjs-server lists them after the real ones
	// (packages/ws-controller/src/server/WebSocketControllerHandler.ts,
	// #collectNodes).
	for _, n := range s.testNodeListLocked() {
		if onlyAvailable && string(n.Available) != "true" {
			continue
		}
		out = append(out, n)
	}
	return out
}

// stateByNodeID is the cache entry of a node id; the caller holds s.mu.
func (s *Server) stateByNodeID(id datatype.NodeID) *nodeState {
	for _, st := range s.nodes {
		if st.nodeID == id {
			return st
		}
	}
	return nil
}

// --- following the controller ---

// decommissioned is a node's Decommissioned hook: the node leaves the
// cache with its next refresh (Server.left); an empty id, which cannot
// name the node, refreshes every node.
func (s *Server) decommissioned(id string) {
	if id != "" {
		s.mu.Lock()
		s.left[id] = true
		s.mu.Unlock()
	}
	s.markDirty(id)
}

func (s *Server) markDirty(id string) {
	s.dirtyMu.Lock()
	s.dirty[id] = true
	s.dirtyMu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// loop refreshes the nodes the hooks marked, one pass after the other.
func (s *Server) loop() {
	defer close(s.loopDone)
	for {
		select {
		case <-s.stop:
			return
		case <-s.wake:
		}
		s.dirtyMu.Lock()
		ids := s.dirty
		s.dirty = map[string]bool{}
		s.dirtyMu.Unlock()
		if ids[""] {
			s.refreshAll()
		} else {
			for id := range ids {
				s.follow(id)
			}
		}
	}
}

func (s *Server) refreshAll() {
	b := s.b()
	if b == nil {
		return
	}
	seen := map[string]bool{}
	for _, n := range b.Registry().Commissioned() {
		seen[n.ID()] = true
		s.follow(n.ID())
	}
	s.mu.Lock()
	var gone []string
	for id := range s.nodes {
		if !seen[id] {
			gone = append(gone, id)
		}
	}
	s.mu.Unlock()
	for _, id := range gone {
		s.follow(id)
	}
}

// follow is a refresh of the server's own loop. What a node reports is the
// node's: a fault in its refresh is that node's alone, logged, and the
// others are followed on — as a command's fault is that command's (dispatch).
func (s *Server) follow(id string) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("fabricserver.node.refresh_failed", slog.String("node", id), slog.Any("panic", r))
		}
	}()
	s.refresh(id)
}

// warnNested says once per node that a value it reported is null on /ws.
func (s *Server) warnNested(st *nodeState, where slog.Attr) {
	if st.nested {
		return
	}
	st.nested = true
	s.log.Warn("fabricserver.node.value_too_nested", slog.Uint64("node_id", uint64(st.nodeID)), where, slog.Int("max_depth", maxValueDepth))
}

// refresh brings one node's cache entry up to date and emits what changed:
// attribute_updated for changed and removed values, node_updated for a change
// of structure, availability or the set of attributes, then endpoint_added /
// endpoint_removed (a node_updated carrying an added endpoint goes first,
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:496-504,
// called at :625), node_added for a node new to the cache and node_removed for
// one that left it.
func (s *Server) refresh(id string) {
	b := s.b()
	if b == nil {
		return
	}
	n := b.Registry().Get(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	old := s.nodes[id]
	if n == nil {
		delete(s.left, id)
	}
	var st *nodeState
	if n != nil && n.IsCommissioned() && !s.left[id] {
		st = s.snapshot(n, old)
	}
	s.applyLocked(id, old, st)
}

// applyLocked replaces a node's cache entry old with st (nil: the node
// left) and emits what changed; the caller holds s.mu.
func (s *Server) applyLocked(id string, old, st *nodeState) {
	switch {
	case st == nil && old == nil:
		return
	case st == nil:
		delete(s.nodes, id)
		s.recountLocked()
		frame := s.eventFrame("node_removed", old.nodeID)
		s.emitLocked(func(c *wsConn) { c.send.SendOrdered(frame, false) })
		s.endNodeSubscriptions(old.nodeID)
		return
	case old == nil:
		s.nodes[id] = st
		s.recountLocked()
		frame := s.eventFrame("node_added", st.data())
		s.emitLocked(func(c *wsConn) { c.send.SendOrdered(frame, false) })
		return
	}
	s.nodes[id] = st
	structural := old.available != st.available || !maps.Equal(old.endpoints, st.endpoints) || !sameKeys(old.attrs, st.attrs)
	if old.primed {
		for k, v := range st.attrs {
			if ov, ok := old.attrs[k]; ok && !bytes.Equal(ov, v) {
				s.attributeUpdatedLocked(st, k, v)
			}
		}
		for k := range old.attrs {
			if _, ok := st.attrs[k]; ok {
				continue
			}
			// An endpoint that is gone is told by endpoint_removed, not by
			// its attributes (docs/websockets_api.md:2165).
			if ep, err := strconv.ParseUint(k[:strings.IndexByte(k, '/')], 10, 16); err == nil && !st.endpoints[datatype.EndpointNumber(ep)] {
				continue
			}
			s.attributeUpdatedLocked(st, k, nil)
		}
	}
	if !structural && old.primed == st.primed {
		return
	}
	s.nodeUpdatedLocked(st)
	for ep := range st.endpoints {
		if !old.endpoints[ep] {
			s.endpointEventLocked("endpoint_added", st.nodeID, ep)
		}
	}
	for ep := range old.endpoints {
		if !st.endpoints[ep] {
			s.endpointEventLocked("endpoint_removed", st.nodeID, ep)
		}
	}
}

func sameKeys(a, b map[string]json.RawMessage) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

// emitLocked runs send for every listening connection; the caller holds
// s.mu.
func (s *Server) emitLocked(send func(c *wsConn)) {
	for c := range s.conns {
		if c.listening {
			send(c)
		}
	}
}

// attributeUpdatedLocked is attribute_updated, coalesced per node and path
// under backpressure
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:536-564). For
// a client that is far behind many of them give way to one node_updated, which
// holds their values (protocol.Conn.SendPart; docs/by_design.md B43).
func (s *Server) attributeUpdatedLocked(st *nodeState, key string, value any) {
	frame := s.eventFrame("attribute_updated", []any{st.nodeID, key, value})
	coalesce := "attr:" + strconv.FormatUint(uint64(st.nodeID), 10) + "/" + key
	// A copy: the entry's own last interview is written under the server's
	// lock, and whole runs without it. What the maps hold never changes.
	now := *st
	whole := func() []byte { return s.eventFrame("node_updated", now.data()) }
	s.emitLocked(func(c *wsConn) { c.send.SendPart(coalesce, func() []byte { return frame }, nodeKey(st.nodeID), whole) })
}

// nodeKey is the key a node's node_updated coalesces under.
func nodeKey(id datatype.NodeID) string { return "node:" + strconv.FormatUint(uint64(id), 10) }

// nodeUpdatedLocked is node_updated, coalesced per node under backpressure
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:467-471): a
// later node_updated of the node replaces a queued one, so the frame sent
// holds the state of the latest change.
func (s *Server) nodeUpdatedLocked(st *nodeState) {
	key := nodeKey(st.nodeID)
	frame := s.eventFrame("node_updated", st.data())
	s.emitLocked(func(c *wsConn) { c.send.SendCoalescable(key, func() []byte { return frame }) })
}

func (s *Server) endpointEventLocked(event string, nodeID datatype.NodeID, ep datatype.EndpointNumber) {
	frame := s.eventFrame(event, map[string]any{"node_id": nodeID, "endpoint_id": ep})
	s.emitLocked(func(c *wsConn) { c.send.SendOrdered(frame, false) })
}

// broadcastNodeUpdated sends node_updated for a node id, as after an
// interview.
func (s *Server) broadcastNodeUpdated(nodeID datatype.NodeID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.stateByNodeID(nodeID); st != nil {
		s.nodeUpdatedLocked(st)
	}
}
