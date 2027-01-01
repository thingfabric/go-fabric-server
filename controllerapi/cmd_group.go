// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"

	"thingfabric.dev/go-fabric/cluster/spec"
	groupcastdef "thingfabric.dev/go-fabric/cluster/spec/groupcast"
	gkmdef "thingfabric.dev/go-fabric/cluster/spec/groupkeymanagement"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// --- a Group Node ID as node_id ---

// groupOf is the group a Group Node ID names, NoGroupID included. The id's
// layout is go-fabric's (controller/client, isGroupNodeID), which exports no
// function for it: the group id with every bit above it set.
func groupOf(id datatype.NodeID) (datatype.GroupID, bool) {
	const groupBits = datatype.NodeID(datatype.AllNodesGroupID)
	return datatype.GroupID(id & groupBits), id|groupBits == ^datatype.NodeID(0)
}

// groupTarget is the group node_id names, for the two commands that take one,
// device_command and write_attribute; ok is false for the id of one node. An
// id that can name neither is InvalidArguments — matterjs-server's
// #targetNodeIdOrGroup
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:354-363). An
// imported test node's id never gets here (testNodeFor).
func groupTarget(command string, id *protocol.Uint64) (group datatype.GroupID, ok bool, perr *protocol.Error) {
	if id == nil {
		return 0, false, invalidArgs(command, "node_id is required")
	}
	nodeID := datatype.NodeID(*id)
	group, ok = groupOf(nodeID)
	switch {
	case ok && group == datatype.NoGroupID:
		return 0, false, invalidArgs(command, "node_id %d is the Null Group ID: it must name one node or one group", nodeID)
	case !ok && !nodeID.IsOperational():
		return 0, false, invalidArgs(command, "node_id %d must name one node or one group", nodeID)
	}
	return group, ok, nil
}

// groupError maps an error of go-fabric's Groups. What a group cannot carry is
// InvalidArguments. Everything else is UnknownError naming the group, as
// matterjs-server answers for a group without a key
// (docs/websockets_api.md:1003-1005): no node is involved whose state another
// code could tell.
func groupError(command string, group datatype.GroupID, err error) *protocol.Error {
	if errors.Is(err, controller.ErrGroupInvalidID) || errors.Is(err, controller.ErrGroupInvalidOperation) ||
		errors.Is(err, controller.ErrGroupKeySet) || errors.Is(err, controller.ErrConfiguration) {
		return invalidArgs(command, "group %d: %v", group, err)
	}
	return protocol.Errorf(protocol.UnknownError, "%s: group %d: %v", command, group, err)
}

// groupWrite is write_attribute to a group: sent once, answered null, since no
// member answers (#handleWriteAttribute,
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:1658-1683, and
// handleGroupWriteAttribute,
// packages/ws-controller/src/controller/ControllerCommandHandler.ts:2224-2260).
// The path is as strict as a node's; matterjs-server reads a malformed endpoint
// as the wildcard here.
func (s *Server) groupWrite(ctx context.Context, command string, group datatype.GroupID, wp wirePath, value json.RawMessage, timedTimeout *json.Number) *protocol.Error {
	if wp.Endpoint != nil {
		return invalidArgs(command, `a write to a group takes "*" as the endpoint: each member's group table decides which of its endpoints it reaches`)
	}
	if timedTimeout != nil {
		return invalidArgs(command, "timed_request_timeout_ms cannot accompany a write to a group")
	}
	attr := schema.ClusterByID(*wp.Cluster).Attribute(*wp.Element)
	if attr == nil {
		return invalidArgs(command, "attribute %d on cluster %d is not in the server's model", *wp.Element, *wp.Cluster)
	}
	// The members may know our fabric by different indexes, so an entry
	// names none, not ours either.
	raw, refusal, err := ourFabricEntries(attr, value, 0, "a write to a group takes no FabricIndex")
	if err != nil {
		return invalidArgs(command, "%v", err)
	}
	if refusal != "" {
		return invalidArgs(command, "%s", refusal)
	}
	encoded, timed, err := encodeAttribute(s.matter, datatype.ClusterID(*wp.Cluster), datatype.AttributeID(*wp.Element), raw)
	if err != nil {
		return invalidArgs(command, "%v", err)
	}
	// go-fabric refuses the timed write an attribute may need.
	if err := s.b().Groups().Write(ctx, group, attributePath(wp), encoded, controller.GroupRequestOptions{Timed: timed}); err != nil {
		return groupError(command, group, err)
	}
	return nil
}

// groupCommandArgs are device_command's arguments a group takes, and those it
// refuses when they are stated.
type groupCommandArgs struct {
	endpoint                  *uint16
	timed, interactionTimeout *json.Number
	cluster                   *uint32
	name                      *string
	payload                   json.RawMessage
}

// groupInvoke is device_command to a group: sent once, answered null
// (#handleDeviceCommand,
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:1834-1859, and
// handleGroupInvoke,
// packages/ws-controller/src/controller/ControllerCommandHandler.ts:2265-2305).
func (s *Server) groupInvoke(ctx context.Context, command string, group datatype.GroupID, a groupCommandArgs) *protocol.Error {
	switch {
	case a.endpoint != nil:
		return invalidArgs(command, "a command to a group takes no endpoint_id: each member's group table decides which of its endpoints it reaches")
	case a.timed != nil:
		return invalidArgs(command, "timed_request_timeout_ms cannot accompany a command to a group: no member answers")
	case a.interactionTimeout != nil:
		return invalidArgs(command, "interaction_timeout_ms cannot accompany a command to a group: no member answers")
	case a.cluster == nil:
		return invalidArgs(command, "cluster_id is required")
	case a.name == nil || *a.name == "":
		return invalidArgs(command, "command_name is required")
	}
	cmd := schema.ClusterByID(*a.cluster).CommandByName(*a.name)
	switch {
	case cmd == nil:
		return invalidArgs(command, "cluster %d has no command %q in the server's model", *a.cluster, *a.name)
	case cmd.Timed:
		return invalidArgs(command, "command %q must be sent as a timed request, which a group cannot carry", cmd.Name)
	}
	req, err := encodeCommand(s.matter, datatype.ClusterID(*a.cluster), datatype.CommandID(cmd.ID), a.payload)
	if err != nil {
		return invalidArgs(command, "%v", err)
	}
	if err := s.b().Groups().Invoke(ctx, group, req, controller.GroupRequestOptions{}); err != nil {
		return groupError(command, group, err)
	}
	return nil
}

// --- the groups the controller sends to (our extension) ---

// groupData is an entry of get_groups. It has no field for a key.
type groupData struct {
	GroupID           uint16  `json:"group_id"`
	KeySetID          uint16  `json:"key_set_id"`
	KeySecurityPolicy string  `json:"key_security_policy"`
	EpochStartTime0   uint64  `json:"epoch_start_time0"`
	EpochStartTime1   *uint64 `json:"epoch_start_time1,omitempty"`
	EpochStartTime2   *uint64 `json:"epoch_start_time2,omitempty"`
	AddressPolicy     string  `json:"address_policy"`
}

// enumName is the model's name of an enum's value, "" for one it does not have.
func enumName(e *spec.Enum, value uint64) string {
	for i := range e.Values {
		if e.Values[i].Value == value {
			return e.Values[i].Name
		}
	}
	return ""
}

// enumArg reads an argument that names an enum's value by the model's name; nil
// is absent.
func enumArg(command, member string, e *spec.Enum, name *string, absent uint64) (uint64, *protocol.Error) {
	if name == nil {
		return absent, nil
	}
	names := make([]string, 0, len(e.Values))
	for i := range e.Values {
		v := &e.Values[i]
		if v.Name == *name {
			return v.Value, nil
		}
		names = append(names, v.Name)
	}
	return 0, invalidArgs(command, "%s must be one of %q", member, names)
}

// epochArg reads one epoch of set_group, its key and its start time, which are
// stated together; a nil key is an epoch not stated. A refusal names the
// member and never its value.
func epochArg(command, slot string, key, start json.RawMessage) (epochKey []byte, startTime uint64, perr *protocol.Error) {
	absent := func(raw json.RawMessage) bool { return len(raw) == 0 || string(raw) == "null" }
	if absent(key) && absent(start) {
		return nil, 0, nil
	}
	if absent(key) || absent(start) {
		return nil, 0, invalidArgs(command, "epoch_key%s and epoch_start_time%s must be stated together", slot, slot)
	}
	var text string
	if json.Unmarshal(key, &text) != nil {
		return nil, 0, invalidArgs(command, "epoch_key%s must be a hex string", slot)
	}
	k, err := hex.DecodeString(text)
	if err != nil || len(k) != groupKeyLength {
		return nil, 0, invalidArgs(command, "epoch_key%s must be %d hex digits", slot, 2*groupKeyLength)
	}
	us, err := protocol.ParseUint64(start)
	if err != nil {
		return nil, 0, invalidArgs(command, "epoch_start_time%s must be an unsigned integer", slot)
	}
	return k, us, nil
}

// epochOrder refuses epochs a member refuses in KeySetWrite, which go-fabric's
// Groups.Set keeps: nobody could hear a group with such a key set.
func epochOrder(command string, ks *controller.GroupKeySet) *protocol.Error {
	switch {
	case ks.EpochStart0 == 0:
		return invalidArgs(command, "epoch_start_time0 must be at least 1")
	case ks.EpochKey1 != nil && ks.EpochStart1 <= ks.EpochStart0:
		return invalidArgs(command, "epoch_start_time1 must be greater than epoch_start_time0")
	case ks.EpochKey2 != nil && ks.EpochKey1 == nil:
		return invalidArgs(command, "epoch_key2 needs epoch_key1")
	case ks.EpochKey2 != nil && ks.EpochStart2 <= ks.EpochStart1:
		return invalidArgs(command, "epoch_start_time2 must be greater than epoch_start_time1")
	}
	return nil
}

// groupKeyLength is the length of an epoch key go-fabric's store takes.
const groupKeyLength = 16

// setNumber sets an enum field whose type the facade does not name.
func setNumber[T ~uint8](field *T, value uint64) { *field = T(value) } //nolint:gosec // G115: an 8-bit enum's value

// cmdSetGroup keeps a group's key set and address policy (go-fabric
// controller.Groups.Set) in place of what the controller held for the group.
// It makes no node a member. The keys are in no answer, error or log line.
func cmdSetGroup(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		GroupID           *uint16         `json:"group_id"`
		KeySetID          *uint16         `json:"key_set_id"`
		KeySecurityPolicy *string         `json:"key_security_policy"`
		EpochKey0         json.RawMessage `json:"epoch_key0"`
		EpochStartTime0   json.RawMessage `json:"epoch_start_time0"`
		EpochKey1         json.RawMessage `json:"epoch_key1"`
		EpochStartTime1   json.RawMessage `json:"epoch_start_time1"`
		EpochKey2         json.RawMessage `json:"epoch_key2"`
		EpochStartTime2   json.RawMessage `json:"epoch_start_time2"`
		AddressPolicy     *string         `json:"address_policy"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	switch {
	case a.GroupID == nil:
		return nil, invalidArgs(c.req.Command, "group_id is required")
	case a.KeySetID == nil:
		return nil, invalidArgs(c.req.Command, "key_set_id is required")
	}
	group := controller.Group{ID: datatype.GroupID(*a.GroupID)}
	ks := &group.KeySet
	ks.GroupKeySetID = *a.KeySetID
	var perr *protocol.Error
	if ks.EpochKey0, ks.EpochStart0, perr = epochArg(c.req.Command, "0", a.EpochKey0, a.EpochStartTime0); perr != nil {
		return nil, perr
	}
	if ks.EpochKey1, ks.EpochStart1, perr = epochArg(c.req.Command, "1", a.EpochKey1, a.EpochStartTime1); perr != nil {
		return nil, perr
	}
	if ks.EpochKey2, ks.EpochStart2, perr = epochArg(c.req.Command, "2", a.EpochKey2, a.EpochStartTime2); perr != nil {
		return nil, perr
	}
	if ks.EpochKey0 == nil {
		return nil, invalidArgs(c.req.Command, "epoch_key0 is required")
	}
	if err := epochOrder(c.req.Command, ks); err != nil {
		return nil, err
	}
	security, perr := enumArg(c.req.Command, "key_security_policy", gkmdef.GroupKeySecurityPolicyEnumDef(s.matter), a.KeySecurityPolicy, uint64(gkmdef.GroupKeySecurityPolicyTrustFirst))
	if perr != nil {
		return nil, perr
	}
	setNumber(&ks.SecurityPolicy, security)
	address, perr := enumArg(c.req.Command, "address_policy", groupcastdef.MulticastAddrPolicyEnumDef(s.matter), a.AddressPolicy, uint64(groupcastdef.MulticastAddrPolicyPerGroup))
	if perr != nil {
		return nil, perr
	}
	if address == uint64(groupcastdef.MulticastAddrPolicyIanaAddr) {
		group.AddressPolicy = controller.GroupAddressIANA
	}
	if err := s.b().Groups().Set(ctx, group); err != nil {
		return nil, groupError(c.req.Command, group.ID, err)
	}
	return struct{}{}, nil
}

// cmdRemoveGroup forgets a group (go-fabric controller.Groups.Remove); one the
// controller does not hold is no error.
func cmdRemoveGroup(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		GroupID *uint16 `json:"group_id"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.GroupID == nil {
		return nil, invalidArgs(c.req.Command, "group_id is required")
	}
	id := datatype.GroupID(*a.GroupID)
	if err := s.b().Groups().Remove(ctx, id); err != nil {
		return nil, groupError(c.req.Command, id, err)
	}
	return struct{}{}, nil
}

// cmdGetGroups lists the groups the controller holds a key set for, by id,
// without the keys go-fabric's list carries.
func cmdGetGroups(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	groups, err := s.b().Groups().List(ctx)
	if err != nil {
		return nil, protocol.Errorf(protocol.UnknownError, "%s: %v", c.req.Command, err)
	}
	out := make([]groupData, 0, len(groups))
	for i := range groups {
		g := &groups[i]
		address := groupcastdef.MulticastAddrPolicyPerGroup
		if g.AddressPolicy == controller.GroupAddressIANA {
			address = groupcastdef.MulticastAddrPolicyIanaAddr
		}
		d := groupData{
			GroupID: uint16(g.ID), KeySetID: g.KeySet.GroupKeySetID,
			KeySecurityPolicy: enumName(gkmdef.GroupKeySecurityPolicyEnumDef(s.matter), uint64(g.KeySet.SecurityPolicy)),
			EpochStartTime0:   g.KeySet.EpochStart0,
			AddressPolicy:     enumName(groupcastdef.MulticastAddrPolicyEnumDef(s.matter), uint64(address)),
		}
		if len(g.KeySet.EpochKey1) > 0 {
			d.EpochStartTime1 = &g.KeySet.EpochStart1
		}
		if len(g.KeySet.EpochKey2) > 0 {
			d.EpochStartTime2 = &g.KeySet.EpochStart2
		}
		out = append(out, d)
	}
	return out, nil
}
