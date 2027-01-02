// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from python-matter-server, Copyright 2022 Stefan Agner, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/controller/ControllerCommandHandler.ts (matterjs-server) — pin lifts are followed function by function.

package controllerapi

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"thingfabric.dev/go-fabric/cluster/spec"
	opcreds "thingfabric.dev/go-fabric/cluster/spec/operationalcredentials"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	model "thingfabric.dev/go-fabric/schema"

	"thingfabric.dev/go-fabric-server/protocol"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// nodeArg is the node_id argument every node-targeted command takes.
type nodeArg struct {
	NodeID *protocol.Uint64 `json:"node_id"`
}

// node resolves the node_id of a command: a missing one is
// InvalidArguments, one the registry does not hold NodeNotExists.
func (s *Server) node(command string, id *protocol.Uint64) (*client.Node, datatype.NodeID, *protocol.Error) {
	if id == nil {
		return nil, 0, invalidArgs(command, "node_id is required")
	}
	nodeID := datatype.NodeID(*id)
	b := s.b()
	n := b.Registry().GetByAddress(b.Fabric().AddressOf(nodeID))
	if n == nil || !n.IsCommissioned() {
		return nil, nodeID, protocol.Errorf(protocol.NodeNotExists, "Node %d does not exist or is not yet interviewed", nodeID)
	}
	return n, nodeID, nil
}

// nodeData is the node data of a node, refreshed from its image first.
func (s *Server) nodeDataOf(n *client.Node) (nodeData, bool) {
	s.refresh(n.ID())
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.nodes[n.ID()]
	if st == nil {
		return nodeData{}, false
	}
	return st.data(), true
}

func cmdGetNodes(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		OnlyAvailable bool `json:"only_available"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nodeListLocked(a.OnlyAvailable), nil
}

func cmdGetNode(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a nodeArg
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, id, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	d, ok := s.nodeDataOf(n)
	if !ok {
		return nil, protocol.Errorf(protocol.NodeNotExists, "Node %d does not exist or is not yet interviewed", id)
	}
	return d, nil
}

// cmdRemoveNode decommissions the node (client.Registry.Decommission: the node
// removes our fabric, and the registry deletes the node); node_removed follows
// from the registry's change. A node whose stored record failed to load
// (client.ErrLoadFailed, hidden on /ws) is forgotten locally instead
// (client.Registry.Forget: no fabric operation reaches it), without a
// node_removed, as no node_added announced it (#75): a deliberate difference from
// matterjs-server, which answers NodeNotExists
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:2789-2792 at
// 8e5c5ea4; docs/protocol.md). One whose earlier removal was cut short and whose
// device is not reached is forgotten locally too (removeNode): matterjs-server
// does that on the first removal (:2800-2815), this server only on a repeated
// one. With forget (our extension) the node goes even when its device does not.
func cmdRemoveNode(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		nodeArg
		Forget bool `json:"forget"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, _, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil && a.NodeID != nil {
		b := s.b()
		if f := b.Registry().GetByAddress(b.Fabric().AddressOf(datatype.NodeID(*a.NodeID))); f != nil && errors.Is(f.LoadError(), client.ErrLoadFailed) {
			if err := b.Registry().Forget(ctx, f); err != nil {
				return nil, nodeError(c.req.Command, err)
			}
			s.refresh(f.ID())
			return nil, nil
		}
	}
	if perr != nil {
		return nil, perr
	}
	if err := s.removal(ctx, s.b().Registry(), n, a.Forget); err != nil {
		e := nodeError(c.req.Command, err)
		if !a.Forget && deviceKept(err) {
			e.Details += forgetHint
		}
		return nil, e
	}
	s.refresh(n.ID())
	return nil, nil
}

// forgetHint ends the details of a remove_node whose device did not let go.
const forgetHint = "; the node stays. With \"forget\": true it is removed here without its device, which then needs a factory reset"

// removalGrace is how long a removal goes on after the client that asked for it
// went: longer than the 90 s go-fabric tries to connect to a device
// (client/peer/timing.go:103 at v0.52.0), so a device that is found late still
// hears of it. An answer slower than the rest of it is not waited for. A removal held for a sleeping device ends with it,
// unsent.
const removalGrace = 2 * time.Minute

// forgetAttempt bounds the attempt to tell the device before its node is
// forgotten at the client's wish: a device that is there answers in seconds.
var forgetAttempt = 30 * time.Second

// removal is removeNode on a context of its own, for a device that was told to
// leave has left, whoever still waits for it. It outlives its client by
// removalGrace, and so the server's stop, which closes the connections first: the
// registry ends it when it closes, and then keeps the note of an unfinished
// removal (client.Registry.Decommission), which a cancelled context takes back.
func (s *Server) removal(ctx context.Context, reg nodeRemover, n *client.Node, forget bool) error {
	rctx, cancel := lingering(ctx, removalGrace)
	done := make(chan error, 1)
	go func() {
		defer cancel()
		err := errors.New("the removal ended in a panic")
		defer func() {
			if r := recover(); r != nil {
				s.log.Error("fabricserver.node.removal_panic", slog.String("node", n.ID()), slog.Any("panic", r))
			}
			done <- err
		}()
		err = s.removeNode(rctx, reg, n, n.DecommissionUnfinished(), forget)
		if err != nil && ctx.Err() != nil {
			s.log.WarnContext(rctx, "fabricserver.node.removal_failed", slog.String("node", n.ID()), slog.Any("error", err))
		}
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// nodeRemover is the part of client.Registry a removal needs.
type nodeRemover interface {
	Decommission(ctx context.Context, n *client.Node) error
	Forget(ctx context.Context, n *client.Node) error
}

// removeNode decommissions n. unfinished says that an earlier removal of n was
// cut short (client.Node.DecommissionUnfinished): its device may have left the
// fabric already and then answers nobody on it, so a device that is not reached
// is forgotten locally. forget says that the client wants the node gone in any
// case: one attempt of at most forgetAttempt, then it is forgotten whether the
// device was not reached or refused.
func (s *Server) removeNode(ctx context.Context, reg nodeRemover, n *client.Node, unfinished, forget bool) error {
	attempt := ctx
	if forget {
		var cancel context.CancelFunc
		attempt, cancel = context.WithTimeout(ctx, forgetAttempt)
		defer cancel()
	}
	err := reg.Decommission(attempt, n)
	if err == nil || ctx.Err() != nil || !deviceKept(err) {
		return err
	}
	var reason string
	switch {
	case forget:
		reason = "the client asked to remove it without its device"
	case unfinished && unreachable(err):
		reason = "its removal was cut short before and the device does not answer"
	default:
		return err
	}
	s.log.WarnContext(ctx, "fabricserver.node.forgotten", slog.String("node", n.ID()), slog.String("reason", reason), slog.Any("error", err))
	return reg.Forget(ctx, n)
}

// deviceKept reports whether a failed removal failed at the device: not at a
// registry or node that closed, at another operation on the node, or at the
// store.
func deviceKept(err error) bool {
	return !errors.Is(err, client.ErrClosed) && !errors.Is(err, client.ErrFabricOperationInProgress) && !errors.Is(err, client.ErrNotPersisted)
}

// cmdInterviewNode reads the whole node again, without data version
// filters (ControllerCommandHandler.ts:1335-1350), and sends node_updated.
func cmdInterviewNode(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a nodeArg
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, id, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	req := client.ReadRequest{IncludeKnownVersions: true}
	req.Attributes = []client.AttributePath{{}}
	if _, err := n.Read(ctx, req); err != nil {
		e := nodeError(c.req.Command, err)
		if e.ErrorCode == protocol.UnknownError {
			e.ErrorCode = protocol.NodeInterviewFailed
		}
		return nil, e
	}
	s.refresh(n.ID())
	s.mu.Lock()
	if st := s.nodes[n.ID()]; st != nil {
		st.lastInterview = time.Now()
	}
	s.mu.Unlock()
	s.broadcastNodeUpdated(id)
	return nil, nil
}

// addresses are a node's known IP addresses, from its record — the
// addresses of its last discovery; scoped keeps an IPv6 zone.
func addresses(n *client.Node, scoped bool) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, a := range n.Record().Addresses {
		ip := a.IP
		if !scoped {
			ip = ip.WithZone("")
		}
		s := ip.String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// cmdGetNodeIPAddresses lists the node's addresses from its record.
// matterjs-server looks the node up anew over DNS-SD without prefer_cache
// (getNodeIpAddresses, ControllerCommandHandler.ts:2675-2707 at 8e5c5ea4);
// go-fabric's facade offers no route for that, so prefer_cache is accepted
// and the record answers either way.
func cmdGetNodeIPAddresses(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		nodeArg
		PreferCache *bool `json:"prefer_cache"`
		Scoped      bool  `json:"scoped"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, _, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	return addresses(n, a.Scoped), nil
}

// pingArgs are ping_node's arguments: matterjs-server's node_id and attempts
// (#handlePingNode,
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:2349-2353 at
// 8e5c5ea4), and the details extension.
type pingArgs struct {
	nodeArg
	Attempts *int `json:"attempts"`
	// Details answers one pingResult per address instead of
	// matterjs-server's {ip: reachable} (an extension, docs/protocol.md).
	Details bool `json:"details"`
}

// attempts is the attempts argument, 1 to 10, 1 when absent.
func (a pingArgs) attempts() int {
	if a.Attempts != nil && *a.Attempts > 0 {
		return min(*a.Attempts, 10)
	}
	return 1
}

// pingResult is one address's outcome in ping_node's details.
type pingResult struct {
	IP        string `json:"ip"`
	Port      uint16 `json:"port"`
	Reachable bool   `json:"reachable"`
	// RoundTripMS is the round trip of the answered attempt, in
	// milliseconds; absent when no attempt was answered.
	RoundTripMS *float64 `json:"round_trip_ms,omitempty"`
	// Error is the last attempt's error; absent when reachable.
	Error string `json:"error,omitempty"`
	// err is Error's value, for the fallback's test of ErrNoSession.
	err error
}

// pingAttemptTimeout bounds one attempt; go-fabric's ping caps its own
// transmissions, so this only ends an attempt that would outlive them.
const pingAttemptTimeout = 10 * time.Second

// pingFunc probes one address — client.Node.PingAddress.
type pingFunc func(context.Context, netip.AddrPort) (time.Duration, error)

// readFunc is one session-opening read of the node — the fallback.
type readFunc func(context.Context) error

// cmdPingNode probes each address of the node's record with go-fabric's
// client.Node.PingAddress, all addresses in parallel, up to attempts times each,
// as matterjs-server pings each address in parallel
// (ControllerCommandHandler.ts:2748-2787). matterjs-server sends ICMP echoes
// (pingIp), independent of any Matter session; a non-root daemon in a distroless
// image has no raw socket, so an attempt is an empty Matter read over the session
// the server holds, sent to that address (docs/by_design.md B1). A node without a session therefore
// does not fail closed: the attempts fall back to one session-opening read of
// DataModelRevision, whose outcome answers every address (pingFallback). The
// answer is matterjs-server's NodePingResult, {ip: reachable}
// (packages/ws-client/src/models/model.ts:1927), an IP reachable when any of its
// ports answered; with details, one pingResult per address.
func cmdPingNode(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a pingArgs
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, _, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	res := pingAddresses(ctx, n.Record().Addresses, a.attempts(), pingAttemptTimeout, n.PingAddress)
	res = pingFallback(ctx, res, a.attempts(), pingAttemptTimeout, func(ctx context.Context) error {
		req := client.ReadRequest{IncludeKnownVersions: true}
		req.Attributes = []client.AttributePath{client.AttributeAt(0, datatype.ClusterID(basicInformation.ID), datatype.AttributeID(attrDataModelRev.ID))}
		_, err := n.Read(ctx, req)
		return err
	})
	if a.Details {
		return res, nil
	}
	return pingMap(res), nil
}

// pingAddresses probes each distinct address of addrs in parallel and
// answers in the order of their IP strings (as get_node_ip_addresses),
// then ports.
func pingAddresses(ctx context.Context, addrs []client.NetworkAddress, attempts int, timeout time.Duration, ping pingFunc) []pingResult {
	seen := map[netip.AddrPort]bool{}
	targets := []netip.AddrPort{}
	for _, a := range addrs {
		ap := netip.AddrPortFrom(a.IP, a.Port)
		if !seen[ap] {
			seen[ap] = true
			targets = append(targets, ap)
		}
	}
	sort.Slice(targets, func(i, j int) bool {
		si, sj := targets[i].Addr().String(), targets[j].Addr().String()
		if si != sj {
			return si < sj
		}
		return targets[i].Port() < targets[j].Port()
	})
	out := make([]pingResult, len(targets))
	var wg sync.WaitGroup
	for i, ap := range targets {
		wg.Go(func() { out[i] = pingOne(ctx, ap, attempts, timeout, ping) })
	}
	wg.Wait()
	return out
}

// pingOne probes ap until an attempt answers, at most attempts times. A
// node without a session, a closed node or the end of ctx ends the
// attempts early: a further attempt cannot answer.
func pingOne(ctx context.Context, ap netip.AddrPort, attempts int, timeout time.Duration, ping pingFunc) pingResult {
	r := pingResult{IP: ap.Addr().String(), Port: ap.Port()}
	var err error
	for range attempts {
		actx, cancel := context.WithTimeout(ctx, timeout)
		var rtt time.Duration
		rtt, err = ping(actx, ap)
		cancel()
		if err == nil {
			r.Reachable, r.RoundTripMS = true, roundTripMS(rtt)
			return r
		}
		if ctx.Err() != nil || errors.Is(err, client.ErrNoSession) || errors.Is(err, client.ErrClosed) || errors.Is(err, client.ErrNotCommissioned) {
			break
		}
	}
	r.Error, r.err = err.Error(), err
	return r
}

// pingFallback answers every address with the outcome of read when a
// result says the node holds no session (client.ErrNoSession — not
// connected yet): matterjs-server's ICMP ping needs no session, so a
// missing one is no unreachable address. read opens the session, as
// ping_node did before PingAddress; it is tried up to attempts times, and
// its round trip — on the server's clock — or its last error answers each
// entry. Without such a result res is returned as it is; a closed or
// uncommissioned node has no node to read and keeps its errors.
func pingFallback(ctx context.Context, res []pingResult, attempts int, timeout time.Duration, read readFunc) []pingResult {
	if !slices.ContainsFunc(res, func(r pingResult) bool { return errors.Is(r.err, client.ErrNoSession) }) {
		return res
	}
	var err error
	var rtt time.Duration
	for range attempts {
		actx, cancel := context.WithTimeout(ctx, timeout)
		start := time.Now()
		err = read(actx)
		rtt = time.Since(start)
		cancel()
		if err == nil || ctx.Err() != nil {
			break
		}
	}
	for i := range res {
		r := pingResult{IP: res[i].IP, Port: res[i].Port}
		if err == nil {
			r.Reachable, r.RoundTripMS = true, roundTripMS(rtt)
		} else {
			r.Error, r.err = err.Error(), err
		}
		res[i] = r
	}
	return res
}

// roundTripMS is d in fractional milliseconds.
func roundTripMS(d time.Duration) *float64 {
	ms := float64(d.Microseconds()) / 1000
	return &ms
}

// pingMap folds results into matterjs-server's {ip: reachable}.
func pingMap(res []pingResult) map[string]bool {
	out := map[string]bool{}
	for _, r := range res {
		out[r.IP] = out[r.IP] || r.Reachable
	}
	return out
}

// --- fabrics ---

var (
	opCreds          = schema.ClusterByName("OperationalCredentials")
	attrFabrics      = opCreds.AttributeByName("Fabrics")
	cmdRemoveFabricC = opCreds.CommandByName("RemoveFabric")
)

// cmdGetMatterFabrics reads the node's Fabrics unfiltered
// (ControllerCommandHandler.ts:2869-2897) and answers
// [{fabric_id, vendor_id, fabric_index, fabric_label}].
func cmdGetMatterFabrics(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a nodeArg
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, _, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	req := client.ReadRequest{IncludeKnownVersions: true}
	req.Attributes = []client.AttributePath{client.AttributeAt(0, datatype.ClusterID(opCreds.ID), datatype.AttributeID(attrFabrics.ID))}
	req.NoFabricFilter = true
	rep, err := n.Read(ctx, req)
	if err != nil {
		return nil, nodeError(c.req.Command, err)
	}
	return fabricList(n.Version(), rep.Attributes)
}

// fabricList answers the first Fabrics list of the read; a read that brought none
// is matterjs-server's SDKStackError (ControllerCommandHandler.ts:2888-2901), not
// an empty list.
func fabricList(version *model.VersionProfile, attrs []client.AttributeData) (any, *protocol.Error) {
	for i := range attrs {
		d := &attrs[i]
		if d.Path.Cluster != datatype.ClusterID(opCreds.ID) || d.Path.Attribute != datatype.AttributeID(attrFabrics.ID) {
			continue
		}
		list, ok := decodeAny(renderJSON(client.AttributeField(version, datatype.ClusterID(opCreds.ID), datatype.AttributeID(attrFabrics.ID)), &attrFabrics.Type, d.Value, client.NameBased)).([]any)
		if !ok {
			continue
		}
		out := []map[string]any{}
		for _, e := range list {
			m, ok := e.(map[string]any)
			if !ok {
				continue
			}
			out = append(out, map[string]any{
				"fabric_id":    m["fabricId"],
				"vendor_id":    m["vendorId"],
				"fabric_index": m["fabricIndex"],
				"fabric_label": m["label"],
			})
		}
		return out, nil
	}
	return nil, protocol.Errorf(protocol.SDKStackError, "No or invalid response received while querying fabrics")
}

// cmdRemoveMatterFabric invokes OperationalCredentials RemoveFabric.
func cmdRemoveMatterFabric(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		nodeArg
		FabricIndex *uint8 `json:"fabric_index"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, _, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	if a.FabricIndex == nil {
		return nil, invalidArgs(c.req.Command, "fabric_index is required")
	}
	payload, err := encodeCommand(n.Version(), datatype.ClusterID(opCreds.ID), datatype.CommandID(cmdRemoveFabricC.ID), []byte(`{"fabricIndex":`+strconv.Itoa(int(*a.FabricIndex))+`}`))
	if err != nil {
		return nil, invalidArgs(c.req.Command, "%v", err)
	}
	res, err := n.Invoke(ctx, 0, payload, client.InvokeOptions{})
	if err != nil {
		return nil, nodeError(c.req.Command, err)
	}
	if refusal := nocRefusal(n.Version(), res); refusal != "" {
		return nil, protocol.Errorf(protocol.UnknownError, "%s: %s", c.req.Command, refusal)
	}
	return struct{}{}, nil
}

// nocRefusal is why a node did not carry out a command it answers with a
// NOCResponse: the status and the node's text, both the node's own; "" when it
// did. The command itself succeeds either way (docs/by_design.md B42).
func nocRefusal(version *model.VersionProfile, res client.Result) string {
	if !res.HasFields || res.Command != opcreds.CmdNocResponse {
		return "the node answered without a NOCResponse"
	}
	r, err := spec.DecodeStruct[opcreds.NocResponse](res.Fields)
	if err != nil {
		return "the node's NOCResponse is not one"
	}
	if r.StatusCode == opcreds.NodeOperationalCertStatusOk {
		return ""
	}
	name := "status " + strconv.Itoa(int(r.StatusCode))
	statuses := opcreds.NodeOperationalCertStatusEnumDef(version).Values
	for i := range statuses {
		if v := &statuses[i]; v.Value == uint64(r.StatusCode) {
			name = v.Name + " (" + strconv.Itoa(int(r.StatusCode)) + ")"
		}
	}
	if r.DebugText != nil && *r.DebugText != "" {
		name += ", " + strconv.Quote(protocol.Clip(*r.DebugText, protocol.LoggedInputBytes))
	}
	return "the node refused: " + name
}

// windowData is CommissioningParameters
// (python_client/matter_server/common/models.py:281-291): every key present,
// commissioning_timeout in seconds. The codes and the discriminator are null
// for a basic window, whose codes are the node's own and unknown here;
// vendor_id and product_id are null when the node's image lacks them.
type windowData struct {
	SetupPinCode         *uint32 `json:"setup_pin_code"`
	SetupManualCode      *string `json:"setup_manual_code"`
	SetupQRCode          *string `json:"setup_qr_code"`
	Discriminator        *uint16 `json:"discriminator"`
	VendorID             *uint16 `json:"vendor_id"`
	ProductID            *uint16 `json:"product_id"`
	CommissioningTimeout int64   `json:"commissioning_timeout"`
}

// basicWindow is the answer for a basic window of the node: what it says
// about itself and the timeout. A code of the node the server happens to keep
// (--controller-keep-onboarding-codes) is not served on /ws.
func (s *Server) basicWindow(n *client.Node, timeout time.Duration) windowData {
	id := func(a *schema.Attribute) *uint16 {
		raw, _ := s.cachedValue(n, 0, datatype.ClusterID(basicInformation.ID), datatype.AttributeID(a.ID))
		v, ok := uintOf(raw)
		if !ok || v > 0xFFFF {
			return nil
		}
		return new(uint16(v)) //nolint:gosec // bounded above
	}
	return windowData{VendorID: id(attrVendorID), ProductID: id(attrProductID), CommissioningTimeout: int64(timeout / time.Second)}
}

// cmdOpenCommissioningWindow opens an enhanced commissioning window on the
// node (client.Node.OpenCommissioningWindow, go-fabric v0.12.1) for
// timeout seconds — matterjs-server's #handleOpenCommissioningWindow
// (WebSocketControllerHandler.ts:2516-2530, ControllerCommandHandler.ts:2851-2866):
// iteration, option and discriminator are accepted and not used (the
// window takes a random discriminator and passcode), a timeout that is not
// a positive number is InvalidArguments, and the answer carries the
// pairing codes. The answer holds the passcode and is never logged.
//
// With basic (our extension) the window is a basic one, which takes the
// node's own code, and the answer has no codes. option does not select it:
// matterjs-server ignores it, its python client sends option 1 with every call
// (python_client/matter_server/client/client.py:437-444), and two numberings
// of it exist (docs/by_design.md B35).
func cmdOpenCommissioningWindow(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		nodeArg
		Timeout       *float64 `json:"timeout"`
		Iteration     *float64 `json:"iteration"`
		Option        *float64 `json:"option"`
		Discriminator *float64 `json:"discriminator"`
		Basic         bool     `json:"basic"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, _, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	var timeout time.Duration
	if a.Timeout != nil {
		if *a.Timeout <= 0 || *a.Timeout > 0xFFFF {
			return nil, invalidArgs(c.req.Command, "Commissioning window timeout must be a positive number of seconds (at most 65535)")
		}
		timeout = time.Duration(*a.Timeout * float64(time.Second))
	}
	w, err := n.OpenCommissioningWindow(ctx, timeout, client.WindowOptions{Basic: a.Basic})
	if errors.Is(err, client.ErrNoBasicWindow) {
		return nil, invalidArgs(c.req.Command, "the node has no basic commissioning window; without basic the window is an enhanced one")
	}
	if err != nil {
		return nil, nodeError(c.req.Command, err)
	}
	if a.Basic {
		return s.basicWindow(n, w.Timeout), nil
	}
	return windowData{
		SetupPinCode: &w.Passcode, SetupManualCode: &w.ManualCode, SetupQRCode: &w.QRCode,
		Discriminator: &w.Discriminator, VendorID: new(uint16(w.VendorID)), ProductID: &w.ProductID,
		CommissioningTimeout: int64(w.Timeout / time.Second),
	}, nil
}
