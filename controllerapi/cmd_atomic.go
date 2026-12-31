// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/controller/ControllerCommandHandler.ts (matterjs-server) — the order of its steps is the behaviour, held by TestAtomicHandshakeHolds.

package controllerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// defaultAtomicTimeout is the timeout a BeginWrite asks for without
// atomic_timeout_ms — matterjs-server's DEFAULT_ATOMIC_WRITE_TIMEOUT
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:304-305 at
// 8ceddf9a).
const defaultAtomicTimeout = 30 * time.Second

// The names the snapshot gives the atomic write's request, answer and
// request types (§7.15): no Matter id is written here, each is read from
// the model by name.
const (
	atomicRequestCommand  = "AtomicRequest"
	atomicRequestTypeEnum = "AtomicRequestTypeEnum"
	atomicStatusStruct    = "AtomicAttributeStatusStruct"
	atomicBeginWrite      = "BeginWrite"
	atomicCommitWrite     = "CommitWrite"
	atomicRollbackWrite   = "RollbackWrite"
)

// atomicPathRefusal is matterjs-server's refusal of a path that is not one
// attribute on one endpoint
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:1707-1708 at
// 8ceddf9a).
const atomicPathRefusal = "write_atomic_attribute needs attribute_path as endpoint/cluster/attribute, each a number: an atomic write covers one attribute on one endpoint"

// atomicWrite is a write_atomic_attribute's checked arguments.
type atomicWrite struct {
	endpoint  datatype.EndpointNumber
	cluster   datatype.ClusterID
	attribute datatype.AttributeID
	cl        *schema.Cluster
	attr      *schema.Attribute
	value     json.RawMessage
	// dataVersion goes with the write, nil without one (skip_data_version_check).
	dataVersion    *datatype.DataVersion
	ignoreMismatch bool
	timed          time.Duration
	// timeout is atomic_timeout_ms; 0 is defaultAtomicTimeout.
	timeout time.Duration
}

// atomicArgs are write_atomic_attribute's arguments
// (packages/ws-client/src/models/model.ts:1389-1426 at 8ceddf9a). The flags and
// numbers are read raw, so that one of another JSON type is refused, not dropped.
type atomicArgs struct {
	nodeArg
	AttributePath             *string         `json:"attribute_path"`
	Value                     json.RawMessage `json:"value"`
	DataVersion               json.RawMessage `json:"data_version"`
	SkipDataVersionCheck      json.RawMessage `json:"skip_data_version_check"`
	IgnoreDataVersionMismatch json.RawMessage `json:"ignore_data_version_mismatch"`
	TimedTimeout              *json.Number    `json:"timed_request_timeout_ms"`
	AtomicTimeout             json.RawMessage `json:"atomic_timeout_ms"`
}

// given reports whether an optional argument was given: absent and null
// are not given.
func given(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && string(t) != "null"
}

// uintArg reads an integer argument of bits bits: a JSON number whose
// value is an integer from 0 to 2^bits-1 (Number.isInteger, as isUint,
// WebSocketControllerHandler.ts:122-124 at 8ceddf9a). An integral value
// written as a float (5e3) is taken too; either form is parsed with
// strconv.ParseUint at the bit size, which bounds it.
func uintArg(raw json.RawMessage, bits int) (uint64, bool) {
	// json.Number takes a quoted number too; isUint takes numbers only.
	if t := bytes.TrimSpace(raw); len(t) == 0 || t[0] == '"' {
		return 0, false
	}
	var n json.Number
	if json.Unmarshal(raw, &n) != nil {
		return 0, false
	}
	text := n.String()
	if f, err := n.Float64(); err == nil && f == math.Trunc(f) && f >= 0 && f < math.Exp2(64) {
		if _, err := strconv.ParseUint(text, 10, 64); err != nil {
			text = strconv.FormatFloat(f, 'f', -1, 64)
		}
	}
	v, err := strconv.ParseUint(text, 10, bits)
	return v, err == nil
}

// atomicWriteOf checks write_atomic_attribute's arguments in
// matterjs-server's order (#handleWriteAtomicAttribute,
// WebSocketControllerHandler.ts:1693-1755 at 8ceddf9a): the path, the
// attribute and its Atomic quality, the flags, the data version or its
// skip, the atomic timeout, a timed write with a data version.
func atomicWriteOf(c *call) (atomicArgs, atomicWrite, *protocol.Error) {
	cmd := c.req.Command
	var a atomicArgs
	if err := c.args(&a); err != nil {
		return a, atomicWrite{}, err
	}
	if a.NodeID == nil {
		return a, atomicWrite{}, invalidArgs(cmd, "node_id is required")
	}
	if a.AttributePath == nil {
		return a, atomicWrite{}, invalidArgs(cmd, atomicPathRefusal)
	}
	wp, err := parsePath(*a.AttributePath, 3, true)
	if err != nil || wp.Endpoint == nil || wp.Cluster == nil || wp.Element == nil {
		return a, atomicWrite{}, invalidArgs(cmd, atomicPathRefusal)
	}
	w := atomicWrite{endpoint: datatype.EndpointNumber(*wp.Endpoint), cluster: datatype.ClusterID(*wp.Cluster), attribute: datatype.AttributeID(*wp.Element)}
	w.cl = schema.ClusterByID(*wp.Cluster)
	if w.cl != nil {
		w.attr = w.cl.Attribute(*wp.Element)
	}
	if w.attr == nil {
		return a, w, invalidArgs(cmd, "Attribute %d on cluster %d unknown", *wp.Element, *wp.Cluster)
	}
	if !w.attr.Atomic {
		return a, w, invalidArgs(cmd, "%s.%s does not require atomic writes; use write_attribute", w.cl.Name, w.attr.Name)
	}
	flags := []struct {
		name string
		raw  json.RawMessage
		dst  *bool
	}{
		{"skip_data_version_check", a.SkipDataVersionCheck, new(bool)},
		{"ignore_data_version_mismatch", a.IgnoreDataVersionMismatch, &w.ignoreMismatch},
	}
	for _, f := range flags {
		if !given(f.raw) {
			continue
		}
		if json.Unmarshal(f.raw, f.dst) != nil {
			return a, w, invalidArgs(cmd, "%s must be true or false", f.name)
		}
	}
	skip := *flags[0].dst
	if skip {
		if given(a.DataVersion) {
			return a, w, invalidArgs(cmd, "write_atomic_attribute takes either data_version or skip_data_version_check, not both")
		}
	} else {
		v, ok := uintArg(a.DataVersion, 32)
		if !given(a.DataVersion) || !ok {
			return a, w, invalidArgs(cmd, "write_atomic_attribute needs data_version, the cluster's data version as `read` reports it (0 to 4294967295), or skip_data_version_check")
		}
		version := datatype.DataVersion(v) //nolint:gosec // bounded by uintArg
		w.dataVersion = &version
	}
	if given(a.AtomicTimeout) {
		v, ok := uintArg(a.AtomicTimeout, 16)
		if !ok || v == 0 {
			return a, w, invalidArgs(cmd, "atomic_timeout_ms must be an integer from 1 to 65535")
		}
		w.timeout = time.Duration(v) * time.Millisecond //nolint:gosec // bounded by uintArg
	}
	timed, perr := timedTimeout(cmd, a.TimedTimeout)
	if perr != nil {
		return a, w, perr
	}
	w.timed = timed
	// A data version cannot go with a timed write, as matter.js sends it with the
	// version on every list entry (writesTimed,
	// packages/ws-controller/src/util/atomicWrite.ts:14-16 at 8ceddf9a;
	// WebSocketControllerHandler.ts:1751-1755).
	if w.dataVersion != nil && w.writesTimed() {
		return a, w, invalidArgs(cmd, "write_atomic_attribute sends a timed write here, which needs skip_data_version_check instead of data_version")
	}
	// A missing value is refused before anything is sent. matterjs-server
	// does not check it and hands the absent value to matter.js after the
	// BeginWrite (convertWebSocketTagBasedToMatter,
	// packages/ws-controller/src/server/Converters.ts:135-142 at 8ceddf9a).
	if len(a.Value) == 0 {
		return a, w, invalidArgs(cmd, "value is required")
	}
	w.value = a.Value
	return a, w, nil
}

// writesTimed reports whether the write goes timed, by the client's timeout or by
// the attribute's access.
func (w *atomicWrite) writesTimed() bool { return w.timed > 0 || w.attr.Timed }

// cmdWriteAtomicAttribute is the write of an attribute the model marks Atomic,
// with its handshake (schema 15) — matterjs-server's #handleWriteAtomicAttribute
// and handleWriteAtomicAttribute (WebSocketControllerHandler.ts:1693-1775,
// ControllerCommandHandler.ts:1932-2023 at 8ceddf9a): BeginWrite, the write, then
// CommitWrite, and RollbackWrite in its place after a failed write. The answer is
// one entry in write_attribute's shape. The arguments are checked in the order of
// matterjs-server's WebSocket handler; after them this server looks the node
// up, checks the value, then the endpoint's cluster. matterjs-server converts the value first
// (#attributeWriteOf, ControllerCommandHandler.ts:1797) and looks the node up
// afterwards (:1807 for a fabric-scoped list, else #clusterEndpoint, :1987).
// Either way nothing is sent before.
func cmdWriteAtomicAttribute(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	a, w, perr := atomicWriteOf(c)
	if perr != nil {
		return nil, perr
	}
	n, nodeID, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	// A fabric-scoped list's refusal answers 135 before the lock is taken
	// (ControllerCommandHandler.ts:1984-1986 at 8ceddf9a); today's model has no
	// fabric-scoped Atomic attribute.
	raw, refusal, err := s.fabricListWrite(c.req.Command, n, w.attr, w.value)
	if err != nil {
		return nil, invalidArgs(c.req.Command, "%v", err)
	}
	if refusal != "" {
		return w.result(contract.StatusConstraintError, nil), nil
	}
	w.value = raw
	if _, _, err := encodeAttribute(n.Version(), w.cluster, w.attribute, w.value); err != nil {
		return nil, invalidArgs(c.req.Command, "%v", err)
	}
	if perr := clusterOnEndpoint(c.req.Command, n, w.endpoint, w.cluster, w.cl.Name); perr != nil {
		return nil, perr
	}
	return s.atomicWrites.write(ctx, s.log, atomicKey{node: nodeID, cluster: w.cluster}, &w, nodeDevice{n: n, w: &w})
}

// result is the answer entry for the write's path.
func (w *atomicWrite) result(status contract.Status, cluster *uint8) writeResult {
	var r writeResult
	r.Path.EndpointID, r.Path.ClusterID, r.Path.AttributeID = uint16(w.endpoint), uint32(w.cluster), uint32(w.attribute)
	r.Status = int(status)
	if cluster != nil {
		cs := int(*cluster)
		r.ClusterStatus = &cs
	}
	return r
}

// clusterOnEndpoint refuses a cluster the node does not serve on the endpoint, or
// an endpoint it lacks — matterjs-server's #clusterEndpoint
// (ControllerCommandHandler.ts:1640-1650 at 8ceddf9a).
func clusterOnEndpoint(command string, n *client.Node, ep datatype.EndpointNumber, cluster datatype.ClusterID, name string) *protocol.Error {
	for _, e := range n.Endpoints() {
		if !e.Installed() || e.Number() != ep {
			continue
		}
		for _, cl := range e.Clusters() {
			if cl.ID() == cluster {
				return nil
			}
		}
		return invalidArgs(command, "Cluster %q does not exist on endpoint %d", name, ep)
	}
	return invalidArgs(command, "Endpoint %d does not exist", ep)
}

// atomicStepMargin is what a step after the BeginWrite may take beyond
// the device's timeout: past it the device discarded the write on its
// own (§7.15.6.4.1).
const atomicStepMargin = 5 * time.Second

// atomicDevice is the device side of an atomic write: AtomicRequest and
// the attribute's write. nodeDevice is the node's; the tests stub it.
type atomicDevice interface {
	// request invokes AtomicRequest; a BeginWrite carries timeout.
	request(ctx context.Context, requestType string, attributes []datatype.AttributeID, timeout time.Duration) (atomicResponse, error)
	// write sends the attribute's write with version and answers the first failed
	// status, nil without one; an error is one the device did not answer with a
	// status.
	write(ctx context.Context, version *datatype.DataVersion) (*client.WriteStatus, error)
}

// atomicHandshake is one atomic write's exchange with the device — the
// handshake of matterjs-server's #atomicWrite
// (ControllerCommandHandler.ts:2025-2151 at 8ceddf9a).
type atomicHandshake struct {
	log  *slog.Logger
	dev  atomicDevice
	w    *atomicWrite
	node datatype.NodeID
	// deviceTimeout is the atomic write's timeout: the requested one until the
	// BeginWrite's answer grants another.
	deviceTimeout time.Duration
	// beginAnswered is the time of the BeginWrite's answer, the start of
	// deviceTimeout.
	beginAnswered time.Time
	// hold, when set, keeps the cluster's lock this long after the
	// handshake: the device may keep an atomic write open that could not
	// be rolled back.
	hold time.Duration
}

// atomicResponse is an AtomicResponse's members.
type atomicResponse struct {
	status     contract.Status
	attributes []atomicAttributeStatus
	// timeout is the granted timeout of a BeginWrite answer, nil when the
	// answer has none; a granted 0 is taken (matterjs-server's
	// `begin.timeout !== undefined`, ControllerCommandHandler.ts:2102-2104
	// at 8ceddf9a).
	timeout *time.Duration
}

type atomicAttributeStatus struct {
	attribute datatype.AttributeID
	status    contract.Status
}

// failure is the first failed attribute's status, the answer's own without one —
// matterjs-server's atomicFailureOf (ControllerCommandHandler.ts:327-330 at
// 8ceddf9a).
func (r atomicResponse) failure() contract.Status {
	for _, a := range r.attributes {
		if a.status != contract.StatusSuccess {
			return a.status
		}
	}
	return r.status
}

// errNoAtomicResponse is a device that answered AtomicRequest without an
// AtomicResponse (ControllerCommandHandler.ts:314-317 at 8ceddf9a).
var errNoAtomicResponse = errors.New("the device answered AtomicRequest without an AtomicResponse")

// run is the handshake: its answer, or the error of a step the device did not
// answer with a status. It sets h.hold where the outcome on the device is not
// known.
//
// The BeginWrite goes on the caller's context: a client gone before it
// was sent leaves nothing open on the device, and an ICD that does not
// wake ends with the caller. From the BeginWrite's answer on, the device
// holds a write the server must commit or roll back, so every later step
// runs without the caller's cancellation, bounded by the device's
// timeout plus atomicStepMargin.
//
// A status the device answered (go-fabric's client.StatusError, made
// only from a received CommandStatusIB or StatusResponse —
// client/interaction/interaction.go:59-64, client/interaction/invoke.go:183, :196 at
// v0.41.1 — matter.js's ReceivedStatusResponseError) holds nothing:
// refusing a BeginWrite opened no atomic write, and refusing a CommitWrite
// discarded it (§7.15.6.4.2) — matterjs-server neither holds nor rolls
// back there (ControllerCommandHandler.ts:2093-2097, :2141-2148).
func (h *atomicHandshake) run(ctx context.Context) (writeResult, *protocol.Error) {
	cmd := "write_atomic_attribute"
	if err := ctx.Err(); err != nil {
		return writeResult{}, nodeError(cmd, err)
	}
	begin, err := h.dev.request(ctx, atomicBeginWrite, []datatype.AttributeID{h.w.attribute}, h.deviceTimeout)
	if err != nil {
		if status, cluster, ok := deviceStatus(err); ok {
			return h.w.result(status, cluster), nil
		}
		if !neverSent(err) {
			h.holdUntilDeviceTimeout("no answer to the BeginWrite", err)
		}
		return writeResult{}, nodeError(cmd, err)
	}
	if begin.status != contract.StatusSuccess {
		return h.w.result(begin.failure(), nil), nil
	}
	h.beginAnswered = time.Now()
	if begin.timeout != nil {
		h.deviceTimeout = *begin.timeout
	}
	atomicAttributes := []datatype.AttributeID{h.w.attribute}
	if len(begin.attributes) > 0 {
		atomicAttributes = atomicAttributes[:0]
		for _, a := range begin.attributes {
			atomicAttributes = append(atomicAttributes, a.attribute)
		}
	}
	write := func(ctx context.Context, version *datatype.DataVersion) (*client.WriteStatus, error) {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.deviceTimeout+atomicStepMargin)
		defer cancel()
		return h.dev.write(sctx, version)
	}
	rollback := func(ctx context.Context) {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.deviceTimeout+atomicStepMargin)
		defer cancel()
		h.rollback(sctx, atomicAttributes)
	}

	failed, err := write(ctx, h.w.dataVersion)
	if err == nil && failed != nil && failed.Status == contract.StatusDataVersionMismatch && h.w.ignoreMismatch {
		h.log.Info("fabricserver.atomic.version_mismatch", slog.Uint64("node", uint64(h.node)), slog.String("attribute", h.w.cl.Name+"."+h.w.attr.Name))
		failed, err = write(ctx, nil)
	}
	if err != nil {
		rollback(ctx)
		return writeResult{}, nodeError(cmd, err)
	}
	if failed != nil {
		rollback(ctx)
		return h.w.result(failed.Status, failed.ClusterStatus), nil
	}

	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.deviceTimeout+atomicStepMargin)
	defer cancel()
	commit, err := h.dev.request(sctx, atomicCommitWrite, atomicAttributes, 0)
	if err != nil {
		if status, cluster, ok := deviceStatus(err); ok {
			return h.w.result(status, cluster), nil
		}
		// A lost answer may hide a commit that landed: no rollback,
		// which could discard another client's atomic write.
		h.holdUntilDeviceTimeout("no answer to the CommitWrite", err)
		return writeResult{}, nodeError(cmd, err)
	}
	if commit.status == contract.StatusSuccess {
		return h.w.result(contract.StatusSuccess, nil), nil
	}
	return h.w.result(commit.failure(), nil), nil
}

// rollback sends RollbackWrite. INVALID_IN_STATE says that nothing was open,
// which is as good as Success; after any other refusal, or no answer, the
// device's timeout has to end the atomic write.
func (h *atomicHandshake) rollback(ctx context.Context, attributes []datatype.AttributeID) {
	r, err := h.dev.request(ctx, atomicRollbackWrite, attributes, 0)
	var failure error
	switch {
	case err == nil && (r.status == contract.StatusSuccess || r.status == contract.StatusInvalidInState):
		return
	case err == nil:
		failure = fmt.Errorf("status %d", r.status)
	default:
		if status, _, ok := deviceStatus(err); ok && status == contract.StatusInvalidInState {
			return
		}
		failure = err
	}
	h.holdUntilDeviceTimeout("could not roll back", failure)
}

// holdUntilDeviceTimeout keeps the cluster's lock for what remains of
// the device's timeout: from the BeginWrite's answer, or the whole
// requested timeout when none came.
func (h *atomicHandshake) holdUntilDeviceTimeout(reason string, cause error) {
	remaining := h.deviceTimeout
	if !h.beginAnswered.IsZero() {
		remaining = max(0, h.deviceTimeout-time.Since(h.beginAnswered))
	}
	h.hold = max(remaining, time.Nanosecond)
	h.log.Warn("fabricserver.atomic.hold", slog.Uint64("node", uint64(h.node)), slog.Int("endpoint", int(h.w.endpoint)),
		slog.String("attribute", h.w.cl.Name+"."+h.w.attr.Name), slog.String("reason", reason),
		slog.Duration("busy_for", remaining), slog.Any("cause", cause))
}

// nodeDevice is a node's atomicDevice.
type nodeDevice struct {
	n *client.Node
	w *atomicWrite
}

// write sends the attribute's write with version, chunked as a list
// needs (go-fabric's default, matter.js's chunkLists) —
// #atomicWriteFailure (ControllerCommandHandler.ts:2153-2183 at
// 8ceddf9a).
func (d nodeDevice) write(ctx context.Context, version *datatype.DataVersion) (*client.WriteStatus, error) {
	value, _, err := encodeAttribute(d.n.Version(), d.w.cluster, d.w.attribute, d.w.value)
	if err != nil {
		return nil, err
	}
	path := client.AttributePath{
		Endpoint: d.w.endpoint, HasEndpoint: true,
		Cluster: d.w.cluster, HasCluster: true,
		Attribute: d.w.attribute, HasAttribute: true,
	}
	opts := client.WriteOptions{Timed: d.w.writesTimed(), TimedTimeout: d.w.timed}
	statuses, err := d.n.Write(ctx, []client.WriteRequest{{Path: path, Value: value, DataVersion: version}}, opts)
	return writeFailure(statuses, err)
}

// writeFailure is a write's first failed status, else the status the error
// carries, else the error: an error beside statuses that all succeeded is not
// dropped.
func writeFailure(statuses client.WriteStatuses, err error) (*client.WriteStatus, error) {
	if st := firstFailed(statuses); st != nil {
		return st, nil
	}
	if err == nil {
		return nil, nil
	}
	if status, cluster, ok := deviceStatus(err); ok && status != contract.StatusSuccess {
		return &client.WriteStatus{Status: status, ClusterStatus: cluster}, nil
	}
	return nil, err
}

// request invokes the cluster's AtomicRequest with the request type and
// attributes; a BeginWrite carries timeout. Every id and name is the
// snapshot's: the command by its name on the attribute's cluster, the
// request type by its enum's member names.
func (d nodeDevice) request(ctx context.Context, requestType string, attributes []datatype.AttributeID, timeout time.Duration) (atomicResponse, error) {
	cl := d.w.cl
	cmd := cl.CommandByName(atomicRequestCommand)
	typ, ok := schema.GlobalEnum(atomicRequestTypeEnum).Value(requestType)
	if cmd == nil || !ok || len(cmd.Fields) < 2 {
		return atomicResponse{}, fmt.Errorf("the model has no %s.%s %s", cl.Name, atomicRequestCommand, requestType)
	}
	ids := make([]uint32, len(attributes))
	for i, a := range attributes {
		ids[i] = uint32(a)
	}
	fields := map[string]any{
		fieldID(cmd.Fields, "RequestType"):       typ,
		fieldID(cmd.Fields, "AttributeRequests"): ids,
	}
	if requestType == atomicBeginWrite {
		fields[fieldID(cmd.Fields, "Timeout")] = uint64(min(timeout/time.Millisecond, math.MaxUint16)) //nolint:gosec // bounded by min
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return atomicResponse{}, err
	}
	payload, err := encodeCommand(d.n.Version(), d.w.cluster, datatype.CommandID(cmd.ID), raw)
	if err != nil {
		return atomicResponse{}, err
	}
	res, err := d.n.Invoke(ctx, d.w.endpoint, payload, client.InvokeOptions{})
	if err != nil {
		return atomicResponse{}, err
	}
	var resp *schema.Command
	for i := range cl.Commands {
		if c := &cl.Commands[i]; !c.Request && c.Name == cmd.Response {
			resp = c
		}
	}
	if !res.HasFields || resp == nil || res.Command != datatype.CommandID(resp.ID) {
		return atomicResponse{}, errNoAtomicResponse
	}
	b, err := client.DecodeJSON(client.ResponseField(d.n.Version(), d.w.cluster, res.Command), res.Fields, client.TagBased)
	if err != nil {
		return atomicResponse{}, fmt.Errorf("%w: %w", errNoAtomicResponse, err)
	}
	return parseAtomicResponse(b, resp)
}

// fieldID is the decimal id of the named field, the key encodeCommand
// takes.
func fieldID(fields []schema.Field, name string) string {
	for _, f := range fields {
		if f.Name == name {
			return strconv.FormatUint(uint64(f.ID), 10)
		}
	}
	return name
}

// parseAtomicResponse reads an AtomicResponse in the tag-keyed JSON form
// by the ids the snapshot gives its fields and the entries'
// AtomicAttributeStatusStruct; a member that does not read as its type
// makes the whole answer errNoAtomicResponse, as matterjs-server's
// atomicResponseOf (ControllerCommandHandler.ts:314-317 at 8ceddf9a).
func parseAtomicResponse(b []byte, resp *schema.Command) (atomicResponse, error) {
	entry := schema.GlobalStruct(atomicStatusStruct)
	attrKey, statusKey := entry.Field("AttributeId"), entry.Field("StatusCode")
	var top map[string]json.RawMessage
	if attrKey == nil || statusKey == nil || json.Unmarshal(b, &top) != nil {
		return atomicResponse{}, errNoAtomicResponse
	}
	var out atomicResponse
	status, ok := uintArg(top[fieldID(resp.Fields, "StatusCode")], 8)
	var entries []map[string]json.RawMessage
	if !ok || json.Unmarshal(top[fieldID(resp.Fields, "AttributeStatus")], &entries) != nil {
		return atomicResponse{}, errNoAtomicResponse
	}
	out.status = contract.Status(status) //nolint:gosec // bounded by uintArg
	for _, e := range entries {
		id, okID := uintArg(e[strconv.FormatUint(uint64(attrKey.ID), 10)], 32)
		st, okStatus := uintArg(e[strconv.FormatUint(uint64(statusKey.ID), 10)], 8)
		if !okID || !okStatus {
			return atomicResponse{}, errNoAtomicResponse
		}
		out.attributes = append(out.attributes, atomicAttributeStatus{attribute: datatype.AttributeID(id), status: contract.Status(st)}) //nolint:gosec // bounded by uintArg
	}
	if raw := top[fieldID(resp.Fields, "Timeout")]; given(raw) {
		t, ok := uintArg(raw, 16)
		if !ok {
			return atomicResponse{}, errNoAtomicResponse
		}
		d := time.Duration(t) * time.Millisecond //nolint:gosec // bounded by uintArg
		out.timeout = &d
	}
	return out, nil
}

// deviceStatus is the status a device answered with: an IM status the
// error carries (matter.js's ReceivedStatusResponseError).
func deviceStatus(err error) (contract.Status, *uint8, bool) {
	var se *client.StatusError
	if !errors.As(err, &se) {
		return 0, nil, false
	}
	return se.Status, se.ClusterStatus, true
}

// neverSent reports whether an error shows the request was not sent —
// matterjs-server's wasNeverSent (ControllerCommandHandler.ts:322-325 at
// 8ceddf9a): a peer no session came up with (matter.js's
// PeerUnreachableError, go-fabric's client.PeerUnreachableError), an
// ICD that did not wake, a node not (or no longer) held.
func neverSent(err error) bool {
	var (
		unreachable *client.PeerUnreachableError
		asleep      *client.ICDPeerAsleepError
	)
	return errors.As(err, &unreachable) || errors.As(err, &asleep) ||
		errors.Is(err, client.ErrNotCommissioned) ||
		errors.Is(err, client.ErrDisabled) || errors.Is(err, client.ErrClosed)
}

// atomicKey is a node's cluster, the scope of the server's atomic write
// lock.
type atomicKey struct {
	node    datatype.NodeID
	cluster datatype.ClusterID
}

// atomicLocks are the server's open atomic writes, per node cluster and endpoint
// — matterjs-server's #atomicWrites and #atomicWriteHolds
// (ControllerCommandHandler.ts:516-519 at 8ceddf9a). To the device all clients of
// this server are the same writer, so the server has to tell their writes apart:
// until an atomic write ends, a second one and a write_attribute to an Atomic
// attribute of the cluster are answered BUSY and not sent.
type atomicLocks struct {
	mu     sync.Mutex
	open   map[atomicKey]map[datatype.EndpointNumber]bool
	holds  map[*time.Timer]struct{}
	closed bool
}

// write runs one atomic write under the cluster's lock: BUSY while
// another is open on the endpoint's cluster, else the handshake on dev.
// The lock is released, or held for the device's timeout, however the
// handshake ends — a panic included.
func (l *atomicLocks) write(ctx context.Context, log *slog.Logger, key atomicKey, w *atomicWrite, dev atomicDevice) ([]writeResult, *protocol.Error) {
	if !l.acquire(key, w.endpoint) {
		log.Info("fabricserver.atomic.busy", slog.Uint64("node", uint64(key.node)), slog.String("attribute", w.cl.Name+"."+w.attr.Name))
		return []writeResult{w.result(contract.StatusBusy, nil)}, nil
	}
	h := atomicHandshake{log: log, dev: dev, w: w, node: key.node, deviceTimeout: w.timeout}
	if h.deviceTimeout == 0 {
		h.deviceTimeout = defaultAtomicTimeout
	}
	defer func() {
		if h.hold > 0 {
			l.holdFor(key, w.endpoint, h.hold)
		} else {
			l.release(key, w.endpoint)
		}
	}()
	res, perr := h.run(ctx)
	if perr != nil {
		return nil, perr
	}
	return []writeResult{res}, nil
}

// acquire takes the lock of the endpoint's cluster; false when an atomic
// write of it is open.
func (l *atomicLocks) acquire(k atomicKey, ep datatype.EndpointNumber) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open[k][ep] {
		return false
	}
	if l.open == nil {
		l.open = map[atomicKey]map[datatype.EndpointNumber]bool{}
	}
	if l.open[k] == nil {
		l.open[k] = map[datatype.EndpointNumber]bool{}
	}
	l.open[k][ep] = true
	return true
}

func (l *atomicLocks) release(k atomicKey, ep datatype.EndpointNumber) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.releaseLocked(k, ep)
}

func (l *atomicLocks) releaseLocked(k atomicKey, ep datatype.EndpointNumber) {
	delete(l.open[k], ep)
	if len(l.open[k]) == 0 {
		delete(l.open, k)
	}
}

// holdFor releases the lock after d; at once once the server is closed.
func (l *atomicLocks) holdFor(k atomicKey, ep datatype.EndpointNumber, d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		l.releaseLocked(k, ep)
		return
	}
	if l.holds == nil {
		l.holds = map[*time.Timer]struct{}{}
	}
	var t *time.Timer
	t = time.AfterFunc(d, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if _, ok := l.holds[t]; !ok {
			return // stopped by close
		}
		delete(l.holds, t)
		l.releaseLocked(k, ep)
	})
	l.holds[t] = struct{}{}
}

// busy is the endpoints a write_attribute to an Atomic attribute of the
// cluster answers BUSY for: the endpoint when its atomic write is open;
// for a wildcard (ep nil) every endpoint in all, when one of the
// cluster's is open (#endpointsInAtomicWrite,
// ControllerCommandHandler.ts:1819-1836 at 8ceddf9a).
func (l *atomicLocks) busy(k atomicKey, ep *datatype.EndpointNumber, all func() []datatype.EndpointNumber) []datatype.EndpointNumber {
	l.mu.Lock()
	open := len(l.open[k]) > 0
	concrete := ep != nil && l.open[k][*ep]
	l.mu.Unlock()
	switch {
	case !open:
		return nil
	case ep != nil:
		if concrete {
			return []datatype.EndpointNumber{*ep}
		}
		return nil
	}
	return all()
}

// close stops the holds; the locks die with the server.
func (l *atomicLocks) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	for t := range l.holds {
		t.Stop()
	}
	clear(l.holds)
}

// endpointsWith is the node's endpoints that have the cluster, in order.
func endpointsWith(n *client.Node, cluster datatype.ClusterID) []datatype.EndpointNumber {
	var out []datatype.EndpointNumber
	for _, e := range n.Endpoints() {
		if !e.Installed() {
			continue
		}
		if slices.ContainsFunc(e.Clusters(), func(c *client.Cluster) bool { return c.ID() == cluster }) {
			out = append(out, e.Number())
		}
	}
	slices.Sort(out)
	return out
}

// atomicBusy is write_attribute's answer while a write_atomic_attribute of the
// cluster is open and the attribute has the Atomic quality: BUSY for the
// endpoint, for a wildcard one entry for each endpoint that has the cluster,
// nothing sent — matterjs-server's handleWriteAttribute
// (ControllerCommandHandler.ts:1838-1870 at 8ceddf9a; the device would make the
// write part of the pending one, §7.15.3). Nil when the write goes out.
func (s *Server) atomicBusy(n *client.Node, nodeID datatype.NodeID, wp wirePath) []writeResult {
	cl := schema.ClusterByID(*wp.Cluster)
	if cl == nil {
		return nil
	}
	if a := cl.Attribute(*wp.Element); a == nil || !a.Atomic {
		return nil
	}
	var ep *datatype.EndpointNumber
	if wp.Endpoint != nil {
		e := datatype.EndpointNumber(*wp.Endpoint)
		ep = &e
	}
	cluster := datatype.ClusterID(*wp.Cluster)
	busy := s.atomicWrites.busy(atomicKey{node: nodeID, cluster: cluster}, ep, func() []datatype.EndpointNumber { return endpointsWith(n, cluster) })
	if len(busy) == 0 {
		return nil
	}
	s.log.Info("fabricserver.atomic.busy", slog.Uint64("node", uint64(nodeID)), slog.String("attribute", cl.Name+"."+cl.Attribute(*wp.Element).Name))
	out := make([]writeResult, len(busy))
	for i, e := range busy {
		out[i].Path.EndpointID, out[i].Path.ClusterID, out[i].Path.AttributeID = uint16(e), *wp.Cluster, *wp.Element
		out[i].Status = int(contract.StatusBusy)
	}
	return out
}
