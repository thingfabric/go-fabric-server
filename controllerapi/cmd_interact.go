// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/server/WebSocketControllerHandler.ts (matterjs-server) — pin lifts are followed function by function.

package controllerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	wpdef "thingfabric.dev/go-fabric/cluster/spec/webrtctransportprovider"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/camera"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	model "thingfabric.dev/go-fabric/schema"

	"thingfabric.dev/go-fabric-server/protocol"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// readBatch is matterjs-server's batch of read_attribute paths per Read
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:1427).
const readBatch = 9

func attributePath(p wirePath) client.AttributePath {
	var a client.AttributePath
	if p.Endpoint != nil {
		a.Endpoint, a.HasEndpoint = datatype.EndpointNumber(*p.Endpoint), true
	}
	if p.Cluster != nil {
		a.Cluster, a.HasCluster = datatype.ClusterID(*p.Cluster), true
	}
	if p.Element != nil {
		a.Attribute, a.HasAttribute = datatype.AttributeID(*p.Element), true
	}
	return a
}

func eventPath(p wirePath, urgent bool) client.EventPath {
	var e client.EventPath
	if p.Endpoint != nil {
		e.Endpoint, e.HasEndpoint = datatype.EndpointNumber(*p.Endpoint), true
	}
	if p.Cluster != nil {
		e.Cluster, e.HasCluster = datatype.ClusterID(*p.Cluster), true
	}
	if p.Element != nil {
		e.Event, e.HasEvent = datatype.EventID(*p.Element), true
	}
	e.IsUrgent = urgent
	return e
}

// stringOrList reads read_attribute's attribute_path: one path or a list.
func stringOrList(raw json.RawMessage) ([]string, bool) {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}, true
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return many, true
	}
	return nil, false
}

// cmdReadAttribute reads attribute paths, wildcards allowed, in batches of nine
// without data version filters, unfiltered unless fabric_filtered
// (ControllerCommandHandler.ts:1420-1470,
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:1499-1513).
func cmdReadAttribute(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		nodeArg
		AttributePath  json.RawMessage `json:"attribute_path"`
		FabricFiltered bool            `json:"fabric_filtered"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, _, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	paths, ok := stringOrList(a.AttributePath)
	if !ok || len(paths) == 0 {
		return nil, invalidArgs(c.req.Command, "attribute_path must be a path or a list of paths")
	}
	parsed := make([]client.AttributePath, 0, len(paths))
	for _, p := range paths {
		wp, err := parsePath(p, 3, false)
		if err != nil {
			return nil, invalidArgs(c.req.Command, "%v", err)
		}
		parsed = append(parsed, attributePath(wp))
	}
	out := map[string]json.RawMessage{}
	for i := 0; i < len(parsed); i += readBatch {
		req := client.ReadRequest{IncludeKnownVersions: true}
		req.Attributes = parsed[i:min(i+readBatch, len(parsed))]
		req.NoFabricFilter = !a.FabricFiltered
		rep, err := n.Read(ctx, req)
		if err != nil {
			return nil, nodeError(c.req.Command, err)
		}
		for i := range rep.Attributes {
			d := &rep.Attributes[i]
			out[attrKey(d.Path.Endpoint, d.Path.Cluster, d.Path.Attribute)] = attributeJSON(n.Version(), d.Path.Cluster, d.Path.Attribute, d.Value)
		}
	}
	if len(out) == 0 {
		return nil, protocol.Errorf(protocol.SDKStackError, "Failed to read attribute: no values returned")
	}
	return out, nil
}

// readArgs are the arguments read and subscribe share (InteractionReadArgs,
// packages/ws-client/src/models/model.ts:411-423).
type readArgs struct {
	nodeArg
	AttributePaths []string `json:"attribute_paths"`
	EventPaths     []struct {
		Path     string `json:"path"`
		IsUrgent *bool  `json:"is_urgent"`
	} `json:"event_paths"`
	EventMin           *protocol.Uint64 `json:"event_min"`
	FabricFiltered     *bool            `json:"fabric_filtered"`
	DataVersionFilters []struct {
		Path        string  `json:"path"`
		DataVersion *uint32 `json:"data_version"`
	} `json:"data_version_filters"`
}

// request checks and converts the read arguments
// (docs/websockets_api.md:727-746): strict paths, at least one path,
// event_min only with event paths, version filters only with attribute
// paths.
func (a *readArgs) request(command string) (client.ReadRequest, *protocol.Error) {
	var r client.ReadRequest
	for _, p := range a.AttributePaths {
		wp, err := parsePath(p, 3, true)
		if err != nil {
			return r, invalidArgs(command, "%v", err)
		}
		r.Attributes = append(r.Attributes, attributePath(wp))
	}
	for _, e := range a.EventPaths {
		wp, err := parsePath(e.Path, 3, true)
		if err != nil {
			return r, invalidArgs(command, "%v", err)
		}
		r.Events = append(r.Events, eventPath(wp, e.IsUrgent != nil && *e.IsUrgent))
	}
	if len(r.Attributes) == 0 && len(r.Events) == 0 {
		return r, invalidArgs(command, "at least one attribute or event path is required")
	}
	if a.EventMin != nil {
		if len(r.Events) == 0 {
			return r, invalidArgs(command, "event_min needs at least one event path")
		}
		r.EventFilters = []client.EventMinimumNumber{{EventMin: datatype.EventNumber(*a.EventMin)}}
	}
	if len(a.DataVersionFilters) > 0 && len(r.Attributes) == 0 {
		return r, invalidArgs(command, "data_version_filters need at least one attribute path")
	}
	for _, f := range a.DataVersionFilters {
		wp, err := parsePath(f.Path, 2, true)
		if err != nil || wp.Endpoint == nil || wp.Cluster == nil {
			return r, invalidArgs(command, "data version filter path %q must be endpoint/cluster, both numbers", f.Path)
		}
		if f.DataVersion == nil {
			return r, invalidArgs(command, "data_version is required")
		}
		r.DataVersionFilters = append(r.DataVersionFilters, client.DataVersionFilter{Endpoint: datatype.EndpointNumber(*wp.Endpoint), Cluster: datatype.ClusterID(*wp.Cluster), DataVersion: datatype.DataVersion(*f.DataVersion)})
	}
	r.NoFabricFilter = a.FabricFiltered != nil && !*a.FabricFiltered
	return r, nil
}

// reportData is InteractionReportData
// (packages/ws-client/src/models/model.ts:435-442).
type reportData struct {
	Attributes      map[string]json.RawMessage `json:"attributes"`
	Events          []nodeEventData            `json:"events"`
	AttributeStatus map[string]pathStatus      `json:"attribute_status,omitempty"`
	EventStatus     map[string]pathStatus      `json:"event_status,omitempty"`
	DataVersions    map[string]uint32          `json:"data_versions,omitempty"`
}

type pathStatus struct {
	Status        int  `json:"status"`
	ClusterStatus *int `json:"cluster_status,omitempty"`
}

func newReportData() reportData {
	return reportData{Attributes: map[string]json.RawMessage{}, Events: []nodeEventData{}}
}

func (r *reportData) add(version *model.VersionProfile, nodeID datatype.NodeID, rep *client.Report) {
	for i := range rep.Attributes {
		d := &rep.Attributes[i]
		r.Attributes[attrKey(d.Path.Endpoint, d.Path.Cluster, d.Path.Attribute)] = attributeJSON(version, d.Path.Cluster, d.Path.Attribute, d.Value)
		if d.DataVersion != nil {
			if r.DataVersions == nil {
				r.DataVersions = map[string]uint32{}
			}
			r.DataVersions[clusterKey(d.Path.Endpoint, d.Path.Cluster)] = uint32(*d.DataVersion)
		}
	}
	for _, st := range rep.Statuses {
		if r.AttributeStatus == nil {
			r.AttributeStatus = map[string]pathStatus{}
		}
		r.AttributeStatus[attrKey(st.Path.Endpoint, st.Path.Cluster, st.Path.Attribute)] = statusEntry(int(st.Status), st.ClusterStatus)
	}
	for i := range rep.Events {
		e := &rep.Events[i]
		r.Events = append(r.Events, eventData(version, nodeID, e))
	}
	for _, st := range rep.EventStatuses {
		if r.EventStatus == nil {
			r.EventStatus = map[string]pathStatus{}
		}
		r.EventStatus[eventKey(st.Path.Endpoint, st.Path.Cluster, st.Path.Event)] = statusEntry(int(st.Status), st.ClusterStatus)
	}
}

func statusEntry(status int, cluster *uint8) pathStatus {
	p := pathStatus{Status: status}
	if cluster != nil {
		c := int(*cluster)
		p.ClusterStatus = &c
	}
	return p
}

// cmdRead is one Read request as given: no data version filters of the
// server's own (docs/websockets_api.md:767-819).
func cmdRead(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a readArgs
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, nodeID, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	paths, perr := a.request(c.req.Command)
	if perr != nil {
		return nil, perr
	}
	paths.IncludeKnownVersions = true
	rep, err := n.Read(ctx, paths)
	if err != nil {
		return nil, nodeError(c.req.Command, err)
	}
	out := newReportData()
	out.add(n.Version(), nodeID, rep)
	return out, nil
}

// writeResult is one entry of the write_attribute result, in the casing
// docs/websockets_api.md:627 documents: PascalCase, unlike the
// AttributeWriteResult of set_acl_entry and set_node_binding
// (packages/ws-client/src/models/model.ts:1536, listWriteResult).
type writeResult struct {
	Path struct {
		EndpointID  uint16 `json:"EndpointId"`
		ClusterID   uint32 `json:"ClusterId"`
		AttributeID uint32 `json:"AttributeId"`
	} `json:"Path"`
	Status        int  `json:"Status"`
	ClusterStatus *int `json:"ClusterStatus,omitempty"`
}

// timedTimeout reads timed_request_timeout_ms: an integer from 0 to
// 65535, 0 and null as not given (docs/websockets_api.md:594-596).
func timedTimeout(command string, raw *json.Number) (time.Duration, *protocol.Error) {
	if raw == nil {
		return 0, nil
	}
	v, err := strconv.ParseUint(raw.String(), 10, 16)
	if err != nil {
		return 0, invalidArgs(command, "timed_request_timeout_ms must be an integer from 0 to 65535")
	}
	return time.Duration(v) * time.Millisecond, nil
}

// cmdWriteAttribute writes one attribute on one endpoint, or on every endpoint
// with "*" (WebSocketControllerHandler.ts:1658-1698). An attribute the model
// marks Atomic is answered BUSY, unsent, until a write_atomic_attribute under way
// on its cluster ends (atomicBusy). A Group Node ID writes to the group
// (groupWrite).
func cmdWriteAttribute(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		nodeArg
		AttributePath *string         `json:"attribute_path"`
		Value         json.RawMessage `json:"value"`
		TimedTimeout  *json.Number    `json:"timed_request_timeout_ms"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	group, toGroup, perr := groupTarget(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	var (
		n      *client.Node
		nodeID datatype.NodeID
	)
	if !toGroup {
		if n, nodeID, perr = s.node(c.req.Command, a.NodeID); perr != nil {
			return nil, perr
		}
	}
	if a.AttributePath == nil {
		return nil, invalidArgs(c.req.Command, "attribute_path is required")
	}
	wp, err := parsePath(*a.AttributePath, 3, true)
	if err != nil {
		return nil, invalidArgs(c.req.Command, `write_attribute needs attribute_path as endpoint/cluster/attribute, each a number or "*"`)
	}
	if wp.Cluster == nil || wp.Element == nil {
		return nil, invalidArgs(c.req.Command, "write_attribute takes a wildcard endpoint only, not a wildcard cluster or attribute")
	}
	if len(a.Value) == 0 {
		return nil, invalidArgs(c.req.Command, "value is required")
	}
	if toGroup {
		return nil, s.groupWrite(ctx, c.req.Command, group, wp, a.Value, a.TimedTimeout)
	}
	timed, perr := timedTimeout(c.req.Command, a.TimedTimeout)
	if perr != nil {
		return nil, perr
	}
	// A fabric-scoped list is written only for our fabric
	// (ControllerCommandHandler.ts:1849-1862 at 8e5c5ea4): an entry
	// naming another fabric, or one we cannot check yet, refuses the write
	// before anything is sent — InvalidArguments for a wildcard endpoint,
	// CONSTRAINT_ERROR for a specific one; an entry with 0 or null goes
	// without its FabricIndex.
	attr := schema.ClusterByID(*wp.Cluster).Attribute(*wp.Element)
	raw, refusal, err := s.fabricListWrite(c.req.Command, n, attr, a.Value)
	if err != nil {
		return nil, invalidArgs(c.req.Command, "%v", err)
	}
	if refusal != "" {
		if wp.Endpoint == nil {
			return nil, invalidArgs(c.req.Command, "%s", refusal)
		}
		return constraintError(*wp.Endpoint, *wp.Cluster, *wp.Element), nil
	}
	value, attrTimed, err := encodeAttribute(n.Version(), datatype.ClusterID(*wp.Cluster), datatype.AttributeID(*wp.Element), raw)
	if err != nil {
		return nil, invalidArgs(c.req.Command, "%v", err)
	}
	if s.locksUsOut(datatype.ClusterID(*wp.Cluster), datatype.AttributeID(*wp.Element), value) {
		return nil, invalidArgs(c.req.Command, lockOutRefusal)
	}
	// The check and the send are not one step: a write_atomic_attribute
	// that takes the lock between them is not seen. matterjs-server's
	// handleWriteAttribute checks the same way (ControllerCommandHandler.ts:1838-1870
	// at 8e5c5ea4); closing the gap would hold every write of the cluster
	// behind the lock for the whole send.
	if busy := s.atomicBusy(n, nodeID, wp); len(busy) > 0 {
		return busy, nil
	}
	// matterjs-server writes an untimed value for one endpoint to the node's
	// state, which refuses a fabric-scoped list as long as our fabric index there
	// is unknown: 135, whether or not an entry has a FabricIndex
	// (docs/websockets_api.md:615-617 at 8e5c5ea4).
	if attr != nil && attr.FabricScopedList && wp.Endpoint != nil && timed == 0 && fabricIndexOnPeer(n) == 0 {
		s.log.Warn("fabricserver.write.fabric_index_unknown", slog.String("command", c.req.Command), slog.Uint64("node_id", uint64(nodeID)), slog.String("attribute", attr.Name))
		return constraintError(*wp.Endpoint, *wp.Cluster, *wp.Element), nil
	}
	// A list goes out in chunks to one endpoint only: with "*" the device
	// expands the path per endpoint, and matterjs-server sends the list whole
	// (ControllerCommandHandler.ts:1892-1893 at 8e5c5ea4).
	opts := client.WriteOptions{Timed: timed > 0 || attrTimed, TimedTimeout: timed, DisableListChunking: wp.Endpoint == nil}
	w := client.WriteRequest{Path: attributePath(wp), Value: value}
	statuses, err := writeToNode(n, ctx, []client.WriteRequest{w}, opts)
	if err != nil && firstFailed(statuses) == nil {
		// A device that refuses the write as a whole gives one endpoint its
		// status; with "*" there is none to name, and it is an error
		// (ControllerCommandHandler.ts:1688-1689, :1914-1922 at 8e5c5ea4).
		st, _ := writeFailure(nil, err)
		if st == nil || wp.Endpoint == nil {
			return nil, nodeError(c.req.Command, err)
		}
		st.Path.Endpoint, st.Path.Cluster, st.Path.Attribute = datatype.EndpointNumber(*wp.Endpoint), datatype.ClusterID(*wp.Cluster), datatype.AttributeID(*wp.Element)
		statuses = client.WriteStatuses{*st}
	}
	merged := endpointStatuses(statuses)
	out := make([]writeResult, 0, len(merged))
	for _, st := range merged {
		var r writeResult
		r.Path.EndpointID, r.Path.ClusterID, r.Path.AttributeID = uint16(st.Path.Endpoint), uint32(st.Path.Cluster), uint32(st.Path.Attribute)
		r.Status = int(st.Status)
		if st.ClusterStatus != nil {
			cs := int(*st.ClusterStatus)
			r.ClusterStatus = &cs
		}
		out = append(out, r)
	}
	return out, nil
}

// endpointStatuses is a write's answer with one status per endpoint, in the
// order the endpoints first appear: a list written in chunks answers once per
// chunk, and an endpoint's first failure is its status
// (ControllerCommandHandler.ts:1899-1913 at 8e5c5ea4). The statuses are those of
// one attribute.
func endpointStatuses(statuses client.WriteStatuses) client.WriteStatuses {
	out := make(client.WriteStatuses, 0, 1)
	at := map[datatype.EndpointNumber]int{}
	for _, st := range statuses {
		i, known := at[st.Path.Endpoint]
		switch {
		case !known:
			at[st.Path.Endpoint] = len(out)
			out = append(out, st)
		case out[i].Status == contract.StatusSuccess:
			out[i] = st
		}
	}
	return out
}

// writeToNode sends a write to a node; a variable for the tests, whose
// devices do not refuse a write as a whole.
var writeToNode = (*client.Node).Write

// firstFailed is a write's first status that is no success, nil when there is
// none.
func firstFailed(statuses client.WriteStatuses) *client.WriteStatus {
	for i := range statuses {
		if statuses[i].Status != contract.StatusSuccess {
			return &statuses[i]
		}
	}
	return nil
}

// cmdDeviceCommand invokes a command by name with its payload by field
// names (WebSocketControllerHandler.ts:1819-1939, docs/websockets_api.md:955-1005).
// A command the snapshot does not have for the cluster, or a payload that
// does not fit it, is InvalidArguments. A Group Node ID invokes on the group
// (groupInvoke).
func cmdDeviceCommand(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		nodeArg
		EndpointID         *uint16         `json:"endpoint_id"`
		ClusterID          *uint32         `json:"cluster_id"`
		CommandName        *string         `json:"command_name"`
		Payload            json.RawMessage `json:"payload"`
		TimedTimeout       *json.Number    `json:"timed_request_timeout_ms"`
		InteractionTimeout *json.Number    `json:"interaction_timeout_ms"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	group, toGroup, perr := groupTarget(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	if toGroup {
		return nil, s.groupInvoke(ctx, c.req.Command, group, groupCommandArgs{
			endpoint: a.EndpointID, timed: a.TimedTimeout, interactionTimeout: a.InteractionTimeout,
			cluster: a.ClusterID, name: a.CommandName, payload: a.Payload,
		})
	}
	n, nodeID, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	switch {
	case a.EndpointID == nil:
		return nil, invalidArgs(c.req.Command, "device_command requires endpoint_id unless node_id is a Group Node ID")
	case a.ClusterID == nil:
		return nil, invalidArgs(c.req.Command, "cluster_id is required")
	case a.CommandName == nil || *a.CommandName == "":
		return nil, invalidArgs(c.req.Command, "command_name is required")
	}
	timed, perr := timedTimeout(c.req.Command, a.TimedTimeout)
	if perr != nil {
		return nil, perr
	}
	processing, perr := interactionTimeout(c.req.Command, a.InteractionTimeout)
	if perr != nil {
		return nil, perr
	}
	clusterID, endpoint := datatype.ClusterID(*a.ClusterID), datatype.EndpointNumber(*a.EndpointID)
	cl := schema.ClusterByID(uint32(clusterID))
	cmd := cl.CommandByName(*a.CommandName)
	if cmd == nil {
		return nil, invalidArgs(c.req.Command, "cluster %d has no command %q in the server's model", *a.ClusterID, *a.CommandName)
	}
	payload, err := encodeCommand(n.Version(), clusterID, datatype.CommandID(cmd.ID), a.Payload)
	if err != nil {
		return nil, invalidArgs(c.req.Command, "%v", err)
	}
	// A WebRtcTransportProvider EndSession ends the camera service's
	// records of the session with it, the connection the requester
	// (Provider.EndSession, as WebSocketControllerHandler.ts:1883-1896 hooks
	// it); without a readable session id it is the plain invoke
	// (:1888-1891).
	if svc := s.cameraService(); svc != nil && clusterID == wpdef.ClusterID && datatype.CommandID(cmd.ID) == wpdef.CmdEndSession {
		if req, ok := endSessionOf(a.Payload); ok {
			p, err := svc.Provider(n, endpoint)
			if err == nil {
				err = p.EndSession(ctx, req, camera.OwnerOf(c.conn.id))
			}
			if err != nil {
				return nil, cameraError(c.req.Command, err)
			}
			return nil, nil
		}
	}
	// A session this opens ends with the connection, as one of
	// send_webrtc_provider_command does (docs/by_design.md B41).
	svc, ictx := s.cameraService(), ctx
	opens := svc != nil && clusterID == wpdef.ClusterID && opensSession(payload)
	if opens {
		var cancel context.CancelFunc
		ictx, cancel = s.openingContext(ctx)
		defer cancel()
	}
	opts := client.InvokeOptions{Timed: timed > 0 || cmd.Timed, TimedTimeout: timed, ExpectedProcessingTime: processing}
	res, err := n.Invoke(ictx, endpoint, payload, opts)
	if err != nil {
		return nil, nodeError(c.req.Command, err)
	}
	if id, ok := openedSession(res); ok && opens {
		s.rawOpened(ctx, svc, c.conn, sessionAt{nodeID, endpoint, id})
	}
	if clusterID == wpdef.ClusterID && payload.Command == wpdef.CmdEndSession {
		if id, err := sessionIDOf(payload); err == nil && !id.Null {
			s.rawEnded(sessionAt{nodeID, endpoint, id.Value})
		}
	}
	if !res.HasFields {
		return nil, nil
	}
	return responseJSON(n.Version(), clusterID, res.Command, res.Fields), nil
}

// batchedResult is BatchedCommandResult
// (python_client/matter_server/common/models.py:904-910): the command's status,
// the cluster's own beside it if the answer had one, its response's fields by
// name when it answered with data.
type batchedResult struct {
	Status        int             `json:"status"`
	ClusterStatus *int            `json:"cluster_status,omitempty"`
	Response      json.RawMessage `json:"response,omitempty"`
}

// cmdBatchedDeviceCommands invokes several commands on one node in one
// InvokeRequest, in their order (client.Node.InvokeBatch, go-fabric v0.12.1) —
// matterjs-server's #handleBatchedDeviceCommands
// (WebSocketControllerHandler.ts:1910-1972,
// ControllerCommandHandler.ts:2308-2393): every entry is checked before the
// request goes out; a batch above the node's MaxPathsPerInvoke is refused, not
// split; a failed command leaves the others' results as they are, a failed
// exchange fails the request.
func cmdBatchedDeviceCommands(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		nodeArg
		Commands           []json.RawMessage `json:"commands"`
		TimedTimeout       *json.Number      `json:"timed_request_timeout_ms"`
		InteractionTimeout *json.Number      `json:"interaction_timeout_ms"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, nodeID, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	if len(a.Commands) == 0 {
		return nil, invalidArgs(c.req.Command, "requires a non-empty commands list")
	}
	timed, perr := timedTimeout(c.req.Command, a.TimedTimeout)
	if perr != nil {
		return nil, perr
	}
	processing, perr := interactionTimeout(c.req.Command, a.InteractionTimeout)
	if perr != nil {
		return nil, perr
	}
	reqs, anyTimed, perr := batchRequests(n.Version(), c.req.Command, a.Commands)
	if perr != nil {
		return nil, perr
	}
	if most := n.MaxPathsPerInvoke(); len(reqs) > most {
		return nil, invalidArgs(c.req.Command, "has %d commands, but node %d accepts at most %d per invoke (its MaxPathsPerInvoke, 1 when it reports none)", len(reqs), nodeID, most)
	}
	opts := client.InvokeOptions{Timed: timed > 0 || anyTimed, TimedTimeout: timed, ExpectedProcessingTime: processing}
	results, err := n.InvokeBatch(ctx, reqs, opts)
	if err != nil {
		return nil, nodeError(c.req.Command, err)
	}
	out := make([]batchedResult, len(results))
	for i := range results {
		r := &results[i]
		out[i].Status = int(r.Status)
		if r.ClusterStatus != nil {
			cs := int(*r.ClusterStatus)
			out[i].ClusterStatus = &cs
		}
		if r.HasFields {
			out[i].Response = responseJSON(n.Version(), reqs[i].Path().Cluster, r.Command, r.Fields)
		}
	}
	return out, nil
}

// batchRequests checks and encodes the entries of batched_device_commands
// (WebSocketControllerHandler.ts:1915-1939).
func batchRequests(version *model.VersionProfile, command string, raw []json.RawMessage) (reqs []client.CommandRequest, anyTimed bool, perr *protocol.Error) {
	reqs = make([]client.CommandRequest, 0, len(raw))
	for i, r := range raw {
		var e struct {
			EndpointID  *uint16         `json:"endpoint_id"`
			ClusterID   *uint32         `json:"cluster_id"`
			CommandName *string         `json:"command_name"`
			Payload     json.RawMessage `json:"payload"`
		}
		if b := bytes.TrimSpace(r); len(b) == 0 || b[0] != '{' {
			return nil, false, invalidArgs(command, "command %d must be an object", i)
		}
		if json.Unmarshal(r, &e) != nil || e.EndpointID == nil || *e.EndpointID == 0xFFFF || e.ClusterID == nil || e.CommandName == nil {
			return nil, false, invalidArgs(command, "command %d needs endpoint_id, cluster_id and command_name", i)
		}
		cl := schema.ClusterByID(*e.ClusterID)
		if cl == nil {
			return nil, false, invalidArgs(command, "command %d: Cluster Id \"%d\" unknown", i, *e.ClusterID)
		}
		if cl.Name == "WebRtcTransportProvider" {
			return nil, false, invalidArgs(command, "command %d: send WebRTC Transport Provider commands with device_command or send_webrtc_provider_command", i)
		}
		cmd := cl.CommandByName(*e.CommandName)
		if cmd == nil {
			return nil, false, invalidArgs(command, "command %d: Command \"%s\" does not exist on cluster \"%s\"", i, *e.CommandName, cl.Name)
		}
		req, err := encodeCommand(version, datatype.ClusterID(cl.ID), datatype.CommandID(cmd.ID), e.Payload)
		if err != nil {
			return nil, false, invalidArgs(command, "command %d: Invalid command fields: %v", i, err)
		}
		anyTimed = anyTimed || cmd.Timed
		reqs = append(reqs, client.CommandRequest{Endpoint: datatype.EndpointNumber(*e.EndpointID), Request: req})
	}
	return reqs, anyTimed, nil
}

// interactionTimeout reads interaction_timeout_ms: an integer from 0 to
// 2^53-1, the JSON bound matterjs-server accepts. A value beyond what a
// time.Duration holds (about 292 years) is the longest one, never a
// wrapped product.
func interactionTimeout(command string, raw *json.Number) (time.Duration, *protocol.Error) {
	if raw == nil {
		return 0, nil
	}
	v, err := strconv.ParseUint(raw.String(), 10, 53)
	if err != nil {
		return 0, invalidArgs(command, "interaction_timeout_ms must be an integer from 0 to 2^53-1")
	}
	if v > math.MaxInt64/uint64(time.Millisecond) {
		return time.Duration(math.MaxInt64), nil
	}
	return time.Duration(v) * time.Millisecond, nil //nolint:gosec // bounded just above
}

// endSessionOf reads an EndSession payload's session id and reason, keys
// matched as the invoke matched them (case and separators ignored).
func endSessionOf(raw json.RawMessage) (wpdef.EndSessionRequest, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' {
		return wpdef.EndSessionRequest{}, false
	}
	keys, fields, err := objectFields(t)
	if err != nil {
		return wpdef.EndSessionRequest{}, false
	}
	var (
		req           wpdef.EndSessionRequest
		haveID, haveR bool
	)
	for _, k := range keys {
		switch strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(k, "_", ""), "-", "")) {
		case "webrtcsessionid":
			if v, ok := uintOfJSON(fields[k], 0xFFFF); ok {
				req.WebRtcSessionId, haveID = uint16(v), true //nolint:gosec // G115: checked above
			}
		case "reason":
			if v, ok := uintOfJSON(fields[k], 0xFF); ok {
				req.Reason, haveR = uint8(v), true //nolint:gosec // G115: checked above
			}
		}
	}
	return req, haveID && haveR
}
