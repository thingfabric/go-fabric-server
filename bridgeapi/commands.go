// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"time"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-fabric-server/protocol"
)

type serverInfoData struct {
	BridgeSchemaVersion int      `json:"bridge_schema_version"`
	SDKVersion          string   `json:"sdk_version"`
	Capabilities        []string `json:"capabilities"`
	Node                string   `json:"node"`
}

func (s *Server) serverInfo() serverInfoData {
	return serverInfoData{
		BridgeSchemaVersion: BridgeSchemaVersion,
		SDKVersion:          fmt.Sprintf("go-fabric-server/%s (go-fabric/%s)", s.opts.Version, s.opts.GoFabricVersion),
		Capabilities:        Capabilities(),
		Node:                s.nodeKey(),
	}
}

func cmdServerInfo(_ context.Context, s *Server, _ *call) (any, *protocol.Error) {
	return s.serverInfo(), nil
}

// originName is a change's origin on the wire.
func originName(o contract.Origin) string {
	switch o {
	case contract.OriginHostSet:
		return "host_set"
	case contract.OriginControllerWrite:
		return "controller_write"
	case contract.OriginCommand:
		return "command"
	default:
		return "unknown"
	}
}

// follow sends a changed event after every change of one of b's servers
// the host did not make itself. It follows each server through
// device.Device.OnChangedAsync: the event is built on the device's own
// goroutine, after the change, never inside the server's change. The
// OnOff switch of a LevelControl "with On/Off" command is a command's
// change since go-fabric v0.32.0 (issue 658), so it is followed too.
func (s *Server) follow(b *bridged) {
	for _, srv := range b.dev.Servers() {
		id := srv.MatterDescribe().ID
		k, ok := s.kits[id]
		if !ok || k.err() != nil {
			continue
		}
		b.unsub = append(b.unsub, b.dev.OnChangedAsync(id, func(ctx context.Context, c contract.Change) {
			if c.Origin == contract.OriginHostSet {
				return
			}
			cl := k.cluster()
			names := make([]string, 0, len(c.Attributes))
			for _, a := range c.Attributes {
				if at := cl.Attribute(uint32(a)); at != nil {
					names = append(names, at.Property)
				}
			}
			st, err := k.state(ctx, b.dev)
			if err != nil {
				s.encodeFailed(b.key, cl.Name, err)
			}
			data := map[string]any{
				"device": b.key, "cluster": cl.Name, "state": st,
				"attributes": names, "origin": originName(c.Origin),
			}
			if ep, ok := b.dev.EndpointNumber(); ok {
				data["endpoint"] = ep
			}
			s.emit("changed", data)
		}))
	}
}

type declared struct {
	Key      string  `json:"key"`
	Action   string  `json:"action"`
	Endpoint *uint16 `json:"endpoint,omitempty"`
	Error    string  `json:"error,omitempty"`
	// withheldAtCall: the Add or Replace call answered the declaration's
	// *surface.WithheldError, so the node recorded it withheld then.
	withheldAtCall bool
}

// withheldDevice is one entry of declare's withheld list: a declared
// device the node's specification level withholds.
type withheldDevice struct {
	Key        string `json:"key"`
	DeviceType string `json:"device_type"`
	SpecLevel  string `json:"spec_level"`
}

// batchAdd is node.Batch.Add; a variable so a test can make an add fail.
var batchAdd = func(bt *node.Batch, ep node.Endpoint) error { return bt.Add(ep) }

// batchRemove and batchForget are node.Batch.Remove and Forget; variables so a
// test can make one fail at its call.
var (
	batchRemove = func(bt *node.Batch, key device.SourceKey) error { return bt.Remove(key) }
	batchForget = func(bt *node.Batch, key device.SourceKey) error { return bt.Forget(key) }
)

// aggregatorForget is node.Aggregator.Forget as forget calls it; a variable so
// a test can make it fail.
var aggregatorForget = func(ctx context.Context, a *node.Aggregator, key device.SourceKey) error { return a.Forget(ctx, key) }

// batchReplace is node.Batch.Replace; a variable so a test can make a
// replacement fail.
var batchReplace = func(bt *node.Batch, key device.SourceKey, ep node.Endpoint) error { return bt.Replace(key, ep) }

// took judges the answer of b's Add or Replace call. A device the
// specification level withheld is recorded by the node (node.Aggregator.Add,
// Replace), serves nothing and is no error: it is logged once as a
// warning, as go-fabric's reference daemon does
// (examples/reference-bridge/surface.go addAll).
func (s *Server) took(r *declared, b *bridged, err error) {
	var w *surface.WithheldError
	switch {
	case err == nil:
	case errors.As(err, &w):
		b.withheld, r.withheldAtCall = w, true
		s.logWithheld(b)
	default:
		r.Error = err.Error()
	}
}

func (s *Server) logWithheld(b *bridged) {
	s.log.Warn("fabricserver.bridge.withheld", slog.String("key", b.key),
		slog.String("device_type", b.typeName), slog.String("spec_level", string(b.withheld.Report.Level)))
}

// replace puts b's device in the place of prev's. A served prev is
// replaced in one step, whether b is served or withheld: since go-fabric
// v0.26.0 (#585) Batch.Replace by a withheld declaration takes the served
// endpoint off the wire, the key keeping its endpoint number, records the
// declaration withheld and answers its *surface.WithheldError, and a
// replacement it refuses leaves the served endpoint in place (go-fabric
// CHANGELOG.md:151 at v0.26.0, node/aggregator.go:696-805). A withheld
// prev holds no place in the Aggregator, so b is added.
func (s *Server) replace(bt *node.Batch, r *declared, prev, b *bridged) {
	if prev.withheld != nil {
		s.took(r, b, batchAdd(bt, b.dev))
		return
	}
	s.took(r, b, batchReplace(bt, device.StringKey(b.key), b.dev))
}

// commitErrors sorts the error of a Batch by go-fabric v0.28.0's shape:
// nil, fn's own error when nothing failed after fn, an error of no call
// (node.ErrStopped), or a *node.BatchError whose
// Calls are the calls that answered nil and failed after fn returned, one
// entry per call (node/batch_error.go:47-83, :113-134 at v0.28.0; the
// result, node/aggregator.go:589-611). withheld are the keys whose held
// declaration the node recorded withheld at the commit (no error);
// refusals the calls refused with a key refusal (ErrDuplicateKey,
// ErrUnknownKey, ErrReservedKey, ErrPolicyMismatch) or for a UniqueID another
// endpoint has (ErrUniqueIDShared); other the rest — fn's
// error, a call's store work or a device's attach error, the store errors
// of no call (BatchError.Store) and the reassembly's.
func commitErrors(err error) (withheld map[string]*surface.WithheldError, refusals, other []error) {
	withheld = map[string]*surface.WithheldError{}
	if err == nil {
		return withheld, nil, nil
	}
	be, ok := errors.AsType[*node.BatchError](err)
	if !ok {
		return withheld, nil, []error{err}
	}
	if be.Fn != nil {
		other = append(other, be.Fn)
	}
	for _, c := range be.Calls {
		if w, ok := errors.AsType[*surface.WithheldError](c.Err); ok {
			withheld[w.Endpoint] = w
			continue
		}
		switch {
		case errors.Is(c.Err, node.ErrDuplicateKey), errors.Is(c.Err, node.ErrUnknownKey),
			errors.Is(c.Err, node.ErrReservedKey), errors.Is(c.Err, node.ErrPolicyMismatch),
			errors.Is(c.Err, node.ErrUniqueIDShared):
			refusals = append(refusals, c)
		default:
			other = append(other, c)
		}
	}
	for _, e := range []error{be.Store, be.Reassembly} {
		if e != nil {
			other = append(other, e)
		}
	}
	return withheld, refusals, other
}

// cmdDeclare applies the declaration document as one Aggregator.Batch: a
// new key is added, a changed device replaced, an unchanged one left in place
// and given the values it states (restate), a key the document no longer names removed (Batch.Remove); what the node
// keeps of it stays for its retention (undeclare). A device the specification level withholds is
// declared like any other and named in the answer's withheld list.
//
// A device that was not built (bridged.refused) changes nothing: one served
// under its key stays served and declared, and what the node keeps under the
// key stays kept, since the document names it. The answer carries its refusal as
// the batch's refusal of a device below.
//
// The half's devices follow what the node serves once the batch
// committed: a call the batch held and refused at its commit leaves its
// device undeclared (an Add) or the replaced device declared (a Replace),
// with the refusal as that device's error. A key the batch could not
// remove (at the call or at the commit) stays declared and answers
// UnknownError, as does an error of the commit that is no key refusal or
// a key refusal no device carries. A device refused at the commit carries
// every key refusal of the batch, as before go-fabric v0.28.0, which names
// each failed call by its key (node.BatchCallError.Key, go-fabric #616):
// the answer's shape stays as it was.
func cmdDeclare(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	n := s.node.Load()
	// Decoded and built under the lock: the reader runs up to MaxInFlight
	// requests at once, and declarations are applied one after the other
	// anyway, so only one document of up to 16 MiB is built at a time.
	s.declMu.Lock()
	defer s.declMu.Unlock()
	// Devices that were left are served again once what the client states is
	// in place, or at once when it cannot be read.
	defer s.returned(context.WithoutCancel(ctx))
	devs, err := s.decodeDeclaration(ctx, c.req.Args)
	if err != nil {
		return nil, c.refuse(err)
	}
	// A client that went while its devices were built cut short what the
	// building read from the store: nothing of it is applied. From here on the
	// declaration is applied whole, whether or not the client stays.
	if err := ctx.Err(); err != nil {
		for _, b := range devs {
			b.release()
		}
		return nil, protocol.Errorf(protocol.UnknownError, "declare: not applied, the connection ended: %v", err)
	}
	ctx = context.WithoutCancel(ctx)
	s.mu.Lock()
	old := maps.Clone(s.devices)
	s.mu.Unlock()
	for _, b := range devs {
		if prev := old[b.key]; prev != nil && b.refused == nil && prev.withheld == nil && b.states(prev) {
			// What the device does not take again a new one is built with.
			b.replaces = s.restate(ctx, prev) != nil
		}
	}
	s.handOver(ctx, devs, old)
	for _, b := range devs {
		if b.refused != nil {
			_, declared := old[b.key]
			s.log.Warn("fabricserver.bridge.device_refused", slog.String("device", b.key), slog.Bool("stays_declared", declared),
				slog.String("reason", protocol.Clip(loggedDetails(b.refused.Error(), b.refused), protocol.LoggedInputBytes)))
		}
	}
	results := make([]declared, len(devs))
	named := map[string]bool{}
	var removed []string
	// removeErrs are the Removes that failed at their call: their keys
	// stay declared.
	var removeErrs []error
	batchErr := n.Aggregator().Batch(ctx, func(bt *node.Batch) error {
		for i, b := range devs {
			named[b.key] = true
			r := &results[i]
			r.Key = b.key
			prev, ok := old[b.key]
			if b.refused != nil {
				r.Action = "added"
				if ok {
					r.Action = "replaced"
				}
				r.Error = b.refused.Error()
				continue
			}
			switch {
			case ok && b.states(prev):
				r.Action = "unchanged"
			case ok:
				r.Action = "replaced"
				s.replace(bt, r, prev, b)
			default:
				r.Action = "added"
				s.took(r, b, batchAdd(bt, b.dev))
			}
		}
		for key := range old {
			if named[key] {
				continue
			}
			if err := batchRemove(bt, device.StringKey(key)); err != nil && !errors.Is(err, node.ErrUnknownKey) {
				removeErrs = append(removeErrs, fmt.Errorf("remove %s: %w", key, err))
				continue
			}
			removed = append(removed, key)
		}
		return nil
	})
	// The first declaration is applied: a node bound before its start
	// starts now (Options.Primed), so the devices below read the endpoint
	// numbers the start assigns. One whose every device is refused states
	// nothing to start with: the node goes on waiting.
	if len(devs) == 0 || slices.ContainsFunc(devs, func(b *bridged) bool { return b.refused == nil }) {
		s.primeLocked()
	}
	withheldAtCommit, refusals, other := commitErrors(batchErr)
	other = append(removeErrs, other...)
	served := serving(n)
	// taken reports whether the node took b's declaration: served, or
	// recorded withheld at the call or at the commit.
	taken := func(r *declared, b *bridged) bool {
		if b.withheld == nil {
			return served[b.dev]
		}
		if r.withheldAtCall {
			return true
		}
		if w, ok := withheldAtCommit[b.key]; ok {
			b.withheld = w
			s.logWithheld(b)
			return true
		}
		return false
	}
	refusal := errors.Join(refusals...)
	refusedAtCommit := false
	s.mu.Lock()
	order := make([]string, 0, len(devs))
	for i, b := range devs {
		r := &results[i]
		if r.Action != "unchanged" && r.Error == "" && !taken(r, b) {
			// Held at the call, refused at the commit.
			refusedAtCommit = true
			r.Error = "the node refused it when the batch committed"
			if refusal != nil {
				r.Error += ": " + refusal.Error()
			}
		}
		switch {
		case r.Error != "":
			b.release()
			b.records.serve(false)
			if prev, ok := old[b.key]; ok && r.Action == "replaced" {
				prev.records.serve(true)
				order = append(order, prev.key)
			}
			continue
		case r.Action == "unchanged":
			b.release()
			b = old[b.key]
		case r.Action == "replaced":
			old[b.key].release()
		}
		s.devices[b.key] = b
		s.recountLocked()
		order = append(order, b.key)
		if ep, ok := b.dev.EndpointNumber(); ok {
			r.Endpoint = new(uint16(ep))
		}
	}
	// A key the document no longer names that the node still serves stays
	// declared.
	gone := removed[:0]
	removeRefused := false
	for _, key := range removed {
		if prev := old[key]; prev.withheld == nil && served[prev.dev] {
			removeRefused = true
			continue
		}
		prev := old[key]
		prev.release()
		delete(s.devices, key)
		s.recountLocked()
		gone = append(gone, key)
	}
	kept := make([]string, 0, len(old))
	for key := range old {
		if _, ok := s.devices[key]; ok && !named[key] {
			kept = append(kept, key)
			old[key].records.serve(true)
		}
	}
	sort.Strings(kept)
	order = append(order, kept...)
	s.order = order
	s.sumStateLocked()
	var withheld []withheldDevice
	for _, key := range order {
		if w := s.devices[key].withheld; w != nil {
			withheld = append(withheld, withheldDevice{Key: key, DeviceType: s.devices[key].typeName, SpecLevel: string(w.Report.Level)})
		}
	}
	s.mu.Unlock()
	if err := s.wipeUnlocked(ctx); err != nil {
		other = append(other, err)
	}
	for _, key := range kept {
		named[key] = true
	}
	// With the devices this half knew go those an earlier run declared.
	removed = s.undeclare(ctx, n, named, gone)
	// A key refusal is claimed by the devices refused at the commit; a
	// refused Remove has no device entry to carry it.
	if unclaimed := refusal != nil && (!refusedAtCommit || removeRefused); len(other) > 0 || unclaimed {
		var errs []error
		if unclaimed {
			errs = append(errs, refusal)
		}
		return nil, protocol.Errorf(protocol.UnknownError, "declare: the node's batch: %v", errors.Join(append(errs, other...)...))
	}
	if removed == nil {
		removed = []string{}
	}
	out := map[string]any{"devices": results, "removed": removed}
	if withheld != nil {
		out["withheld"] = withheld
	}
	return out, nil
}

// serving are the devices the node serves, by the device and not by the
// node.Endpoint: a host's endpoint on the same Aggregator may be a value Go
// cannot compare (go-fabric CHANGELOG.md:171 at v0.26.0), which a map key would
// panic on.
func serving(n *node.Node) map[*device.Device]bool {
	devs := map[*device.Device]bool{}
	for _, ep := range n.Aggregator().Endpoints() {
		if d, ok := ep.(*device.Device); ok {
			devs[d] = true
		}
	}
	return devs
}

// device is the declared device with key.
func (s *Server) device(command, key string) (*bridged, *protocol.Error) {
	if key == "" {
		return nil, invalidArgs(command, "device is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.devices[key]
	if !ok {
		return nil, invalidArgs(command, "no device %q is declared", key)
	}
	return b, nil
}

// cmdSet applies a patch through the cluster's typed Set: every value is
// checked by the kit, and all are stored or none. A patch that grows the state
// past a cap (limits.go) is refused before it is applied.
func cmdSet(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Device  string          `json:"device"`
		Cluster string          `json:"cluster"`
		Patch   json.RawMessage `json:"patch"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	s.declMu.RLock()
	defer s.declMu.RUnlock()
	b, perr := s.device(c.req.Command, a.Device)
	if perr != nil {
		return nil, perr
	}
	k, err := s.kits.byName(a.Cluster)
	if err != nil {
		return nil, invalidArgs(c.req.Command, "cluster: %v", err)
	}
	srv := b.dev.Server(datatype.ClusterID(k.cluster().ID))
	if srv == nil {
		return nil, invalidArgs(c.req.Command, "the device %q serves no %s cluster", a.Device, k.cluster().Name)
	}
	if len(a.Patch) == 0 {
		return nil, invalidArgs(c.req.Command, "patch is required")
	}
	p, err := k.decodePatch(a.Patch, "patch")
	if err != nil {
		return nil, c.refuse(err)
	}
	if err := s.apply(ctx, b, k, p, patchSizes(k, a.Patch)); err != nil {
		return nil, c.refuse(err)
	}
	return struct{}{}, nil
}

// apply sets a patch of k's cluster on b and counts its sizes.
func (s *Server) apply(ctx context.Context, b *bridged, k clusterKit, patch any, sizes map[datatype.AttributeID]int) error {
	cluster := datatype.ClusterID(k.cluster().ID)
	b.setMu.Lock()
	defer b.setMu.Unlock()
	growth := b.sizes.growth(cluster, sizes)
	if err := s.reserve(b, growth); err != nil {
		return err
	}
	if err := k.set(ctx, b.dev, patch); err != nil {
		s.unreserve(b, growth)
		return fmt.Errorf("%s: %w", k.cluster().Name, &valueError{err.Error()})
	}
	b.sizes.store(cluster, sizes)
	return nil
}

// cmdHost changes the host's statements about a device: a persisted label
// (Rename), its name (device.Device.Update) and its
// reachability (SetReachable), in this order, stopping at the first
// refusal. The label goes first because it is the one go-fabric may
// refuse for a reason of the node's: Rename returns the node's refusal to
// store it, and the label is then not served and the device keeps its name
// (go-fabric v0.25.0 device/lifecycle.go:289-309) — so a refused label
// changes nothing. ErrNotBridged (a part, :34-40) is the host's mistake,
// InvalidArguments; any other refusal is UnknownError.
func cmdHost(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Device    string  `json:"device"`
		Name      *string `json:"name"`
		Reachable *bool   `json:"reachable"`
		Label     *string `json:"label"`
		// The addresses 0.13 took (go-fabric v0.37.0 has none): refused,
		// so a host still sending them learns of the break instead of
		// seeing them dropped.
		DeviceAddress  json.RawMessage `json:"device_address"`
		ChannelAddress json.RawMessage `json:"channel_address"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.DeviceAddress != nil || a.ChannelAddress != nil {
		return nil, invalidArgs(c.req.Command, "device_address and channel_address are retired: a device's grouping is the declaration's device_key")
	}
	for member, text := range map[string]*string{"name": a.Name, "label": a.Label} {
		if text != nil {
			if err := nameTooLong(member, *text); err != nil {
				return nil, c.refuse(err)
			}
		}
	}
	s.declMu.RLock()
	defer s.declMu.RUnlock()
	b, perr := s.device(c.req.Command, a.Device)
	if perr != nil {
		return nil, perr
	}
	if a.Label != nil {
		if err := b.dev.Rename(ctx, *a.Label); err != nil {
			return nil, refusedStatement(c.req.Command, err)
		}
	}
	if a.Name != nil {
		err := b.dev.Update(ctx, func(st *device.HostStatement) {
			st.Name = *a.Name
		})
		if err != nil {
			return nil, refusedStatement(c.req.Command, err)
		}
	}
	if a.Reachable != nil {
		if err := b.setReachable(ctx, *a.Reachable); err != nil {
			return nil, refusedStatement(c.req.Command, err)
		}
	}
	return struct{}{}, nil
}

// refusedStatement is the command error of a host statement go-fabric refused.
func refusedStatement(command string, err error) *protocol.Error {
	if errors.Is(err, device.ErrNotBridged) {
		return invalidArgs(command, "%v", err)
	}
	return protocol.Errorf(protocol.UnknownError, "%s: %v", command, err)
}

// cmdRemove removes one device (Aggregator.Remove); its endpoint number
// stays stored under its key, so a later declare of the key gets it back
// (go-fabric v0.13.0: a stored number is kept until Forget), until its
// retention ends (undeclare).
func cmdRemove(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Device string `json:"device"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	s.declMu.Lock()
	defer s.declMu.Unlock()
	b, perr := s.device(c.req.Command, a.Device)
	if perr != nil {
		return nil, perr
	}
	ctx = context.WithoutCancel(ctx)
	n := s.node.Load()
	// The records stay for the key's return, as its endpoint number does.
	b.records.serve(false)
	err := n.Aggregator().Remove(ctx, device.StringKey(a.Device))
	if err != nil && !errors.Is(err, node.ErrUnknownKey) {
		b.records.serve(true)
		return nil, protocol.Errorf(protocol.UnknownError, "remove: %v", err)
	}
	s.mu.Lock()
	s.drop(a.Device)
	s.mu.Unlock()
	b.release()
	s.undeclare(ctx, n, s.declaredKeys(), []string{a.Device})
	return struct{}{}, nil
}

// cmdForget removes one device if it is still declared and frees what the node
// keeps under its key (Aggregator.Forget), the endpoint number and a lock's
// records (go-fabric node/reserve.go:270-294 at v0.52.0): a later
// declare of the key gets a fresh number, as a new device would. It is
// idempotent: a key that is not declared (one remove dropped, one a past
// run knew, or none at all) is forgotten too and answers the same, since
// go-fabric's Forget of a key with nothing stored is no error and nothing
// tells whether a number was stored; only an empty key is refused. It
// mirrors go-fabric's Forget beside
// Remove (node/reserve.go, matter.js Endpoint.delete beside close,
// packages/node/src/endpoint/Endpoint.ts:987-992, :1024-1032 at 862ad75f).
func cmdForget(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Device string `json:"device"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	s.declMu.Lock()
	defer s.declMu.Unlock()
	if a.Device == "" {
		return nil, invalidArgs(c.req.Command, "device is required")
	}
	ctx = context.WithoutCancel(ctx)
	n := s.node.Load()
	s.mu.Lock()
	b := s.devices[a.Device]
	s.mu.Unlock()
	if b != nil {
		b.records.serve(false)
	}
	err := aggregatorForget(ctx, n.Aggregator(), device.StringKey(a.Device))
	if b != nil {
		if err != nil && (b.withheld != nil || serving(n)[b.dev]) {
			// Refused: the device stays as it was, its records with it.
			b.records.serve(true)
			return nil, protocol.Errorf(protocol.UnknownError, "forget: %v", err)
		}
		s.mu.Lock()
		s.drop(a.Device)
		s.mu.Unlock()
		b.release()
	}
	if err != nil {
		return nil, protocol.Errorf(protocol.UnknownError, "forget: %v", err)
	}
	s.loadRetention(ctx, n)
	if _, kept := s.retention.steps[a.Device]; kept {
		delete(s.retention.steps, a.Device)
		s.saveRetention(ctx, n)
	}
	s.logKeys(ctx, "fabricserver.bridge.freed", []string{a.Device}, slog.String("reason", "forget"))
	return map[string]any{"device": a.Device}, nil
}

// declaredKeys are the keys of the declared devices.
func (s *Server) declaredKeys() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make(map[string]bool, len(s.devices))
	for key := range s.devices {
		keys[key] = true
	}
	return keys
}

// drop deletes key from the declared devices and their order; s.mu is
// held.
func (s *Server) drop(key string) {
	delete(s.devices, key)
	s.recountLocked()
	s.sumStateLocked()
	for i, k := range s.order {
		if k == key {
			s.order = append(s.order[:i:i], s.order[i+1:]...)
			break
		}
	}
}

// cmdResult answers a write or command event before its deadline. The result
// says what it answers: ok, error, or a command's response. One that says none
// of them is refused and leaves the event pending, since an approval stores a
// write and tells a controller Success.
func cmdResult(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Correlation *protocol.Uint64 `json:"correlation"`
		OK          *bool            `json:"ok"`
		Error       *struct {
			Status        *int `json:"status"`
			ClusterStatus *int `json:"cluster_status"`
		} `json:"error"`
		Response json.RawMessage `json:"response"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.Correlation == nil {
		return nil, invalidArgs(c.req.Command, "correlation is required")
	}
	if a.Error != nil {
		for name, v := range map[string]*int{"status": a.Error.Status, "cluster_status": a.Error.ClusterStatus} {
			if v != nil && (*v < 0 || *v > 0xFF) {
				return nil, invalidArgs(c.req.Command, "error.%s %d is not a status (0-255)", name, *v)
			}
		}
	}
	id := uint64(*a.Correlation)
	notPending := func() *protocol.Error {
		return invalidArgs(c.req.Command, "correlation %d is not pending: answered, past its deadline, or never sent", id)
	}
	s.mu.Lock()
	p, ok := s.pending[id]
	if s.conn != nil {
		s.conn.silence.spoke()
	}
	s.mu.Unlock()
	if !ok {
		return nil, notPending()
	}
	var o outcome
	answered := a.OK != nil || a.Error != nil || p.decode != nil && hasValue(a.Response)
	switch {
	case !answered:
		return nil, invalidArgs(c.req.Command, "correlation %d: say ok or error", id)
	case a.Error != nil:
		o.err = &hostError{status: a.Error.Status, clusterStatus: a.Error.ClusterStatus}
	case a.OK != nil && !*a.OK:
		o.err = &hostError{}
	case p.decode != nil:
		// Decoded outside the server's lock, which every event, hook and
		// Health takes; a refusal keeps the event pending, so the host may
		// answer again.
		v, err := decodeResult(p, a.Response)
		if err != nil {
			return nil, c.refuse(err)
		}
		o.response = v
	}
	s.mu.Lock()
	if s.pending[id] != p {
		// Answered by a concurrent result, or past its deadline, while
		// this one was decoded.
		s.mu.Unlock()
		return nil, notPending()
	}
	delete(s.pending, id)
	if s.conn != nil {
		s.conn.silence.answered(p.device)
	}
	s.mu.Unlock()
	p.done <- o
	return struct{}{}, nil
}

// hasValue reports whether a member was given with a value other than null.
func hasValue(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && string(t) != "null"
}

// decodeResult decodes a result's response for p (a seam: a test checks
// the server's lock is free while it runs).
var decodeResult = func(p *pending, raw json.RawMessage) (any, error) { return p.decode(raw) }

// cmdPairingCodes names the codes that pair with the node now: those of the
// open window, by its kind and generation; null codes while none is open.
func cmdPairingCodes(_ context.Context, s *Server, _ *call) (any, *protocol.Error) {
	n := s.node.Load()
	return windowCodes(n, n.Window()), nil
}

// The bounds of open_pairing_window's timeout, in seconds: the ones of the
// pages' window.
const (
	windowMinSeconds     = 180
	windowMaxSeconds     = 900
	windowDefaultSeconds = 900
)

// cmdOpenPairingWindow opens the node's commissioning window on fresh
// credentials (node.OpenBasicWindow) and answers as pairing_codes does. It
// replaces a window of the node's own, whoever opened it; an administrator's
// stays, and so does a node that refuses commissioning.
func cmdOpenPairingWindow(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Timeout *int `json:"timeout"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	seconds := windowDefaultSeconds
	if a.Timeout != nil {
		seconds = *a.Timeout
	}
	if seconds < windowMinSeconds || seconds > windowMaxSeconds {
		return nil, protocol.Errorf(protocol.InvalidArguments, "open_pairing_window: timeout %d is outside %d to %d seconds", seconds, windowMinSeconds, windowMaxSeconds)
	}
	creds, err := node.NewWindowCredentials(time.Duration(seconds) * time.Second)
	if err != nil {
		return nil, protocol.Errorf(protocol.UnknownError, "open_pairing_window: %v", err)
	}
	n := s.node.Load()
	if err := n.OpenBasicWindow(ctx, creds); err != nil {
		return nil, windowError("open_pairing_window", err)
	}
	return windowCodes(n, n.Window()), nil
}

// cmdClosePairingWindow closes the open commissioning window, whoever opened
// it; without one it does nothing.
func cmdClosePairingWindow(ctx context.Context, s *Server, _ *call) (any, *protocol.Error) {
	if err := s.node.Load().CloseWindow(ctx); err != nil {
		return nil, windowError("close_pairing_window", err)
	}
	return struct{}{}, nil
}

// windowError answers err of a window call: NodeNotReady while the node does
// not run, UnknownError with the cause otherwise.
func windowError(command string, err error) *protocol.Error {
	if errors.Is(err, node.ErrNotStarted) || errors.Is(err, node.ErrStopped) {
		return protocol.Errorf(protocol.NodeNotReady, "%s: %v", command, err)
	}
	return protocol.Errorf(protocol.UnknownError, "%s: %v", command, err)
}

// windowCodes are the pairing codes of window w of node n, with the window's
// kind and generation: the codes go-fabric's node gives for it
// (node.Node.WindowCodes, go-fabric#665) — the configured ones for the
// node's own window and an administrator's basic window, those of the
// credentials a fresh window was opened with (node.OpenBasicWindow) — when
// they describe w (same generation and kind). Null while no window is open,
// since no code pairs then; for an administrator's enhanced window, of which
// the node holds only the verifier; and for a window that has moved on since
// w was taken, whose codes would not pair with w.
func windowCodes(n *node.Node, w node.WindowSnapshot) map[string]any {
	out := map[string]any{"qr_code": nil, "manual_code": nil, "window": w.Kind.String(), "generation": w.Generation}
	if !w.Open {
		return out
	}
	if c, ok := n.WindowCodes(); ok && c.Generation == w.Generation && c.Kind == w.Kind {
		out["qr_code"], out["manual_code"] = c.QR, c.Manual
	}
	return out
}

// cmdNodeInfo is the node as the controllers see it: the bridged devices,
// the fabrics, the commissioning window and the subscription count.
func cmdNodeInfo(ctx context.Context, s *Server, _ *call) (any, *protocol.Error) {
	n := s.node.Load()
	topo := n.Topology()
	devs := make([]map[string]any, 0, len(topo.Devices))
	for i := range topo.Devices {
		d := &topo.Devices[i]
		e := map[string]any{"endpoint": d.Endpoint, "device_type": d.DeviceType, "name": d.Name, "reachable": d.Reachable}
		if d.Key != nil {
			e["key"] = d.Key.String()
		}
		devs = append(devs, e)
	}
	fabrics := []map[string]any{}
	infos, err := n.FabricInfos(ctx)
	if err != nil {
		return nil, protocol.Errorf(protocol.UnknownError, "node_info: fabrics: %v", err)
	}
	for _, f := range infos {
		fabrics = append(fabrics, fabricData(f))
	}
	out := map[string]any{"aggregator_endpoint": topo.Aggregator, "devices": devs, "fabrics": fabrics}
	w := n.Window()
	out["commissioning_window"] = map[string]any{"open": w.Open, "own": w.Own}
	if subs := n.Subscriptions(); subs != nil {
		out["subscriptions"] = subs.Active()
	}
	return out, nil
}

// dumpLocked is start_listening's answer: every declared device with the
// state of each cluster it serves.
func (s *Server) dumpLocked(ctx context.Context) []map[string]any {
	out := make([]map[string]any, 0, len(s.order))
	for _, key := range s.order {
		b := s.devices[key]
		if b == nil {
			continue
		}
		clusters := map[string]any{}
		for _, srv := range b.dev.Servers() {
			if k, ok := s.kits[srv.MatterDescribe().ID]; ok && k.err() == nil {
				st, err := k.state(ctx, b.dev)
				if err != nil {
					s.encodeFailed(b.key, k.cluster().Name, err)
				}
				clusters[k.cluster().Name] = st
			}
		}
		e := map[string]any{"key": b.key, "type": b.typeName, "reachable": b.dev.Reachable(), "clusters": clusters}
		if ep, ok := b.dev.EndpointNumber(); ok {
			e["endpoint"] = ep
		}
		out = append(out, e)
	}
	return out
}

// encodeFailed logs a value of the device key's cluster that the wire
// carries as null because it does not encode (toWire).
func (s *Server) encodeFailed(key, cluster string, err error) {
	s.log.Warn("fabricserver.bridge.encode", slog.String("device", key), slog.String("cluster", cluster), slog.Any("err", err))
}

func fabricData(f node.FabricInfo) map[string]any {
	return map[string]any{
		"fabric_index": f.FabricIndex, "fabric_id": f.FabricID, "node_id": f.NodeID, "vendor_id": f.VendorID,
		"label": f.Label, "compressed_fabric_id": binary.BigEndian.Uint64(f.CompressedFabricID[:]),
	}
}

// windowData is the commissioning_window event: the window's state and,
// as pairing_codes names them, its codes, kind and generation.
func (s *Server) windowData(w node.WindowSnapshot) map[string]any {
	out := map[string]any{"qr_code": nil, "manual_code": nil, "window": w.Kind.String(), "generation": w.Generation}
	if n := s.node.Load(); n != nil {
		out = windowCodes(n, w)
	}
	out["open"], out["own"], out["commissioning_mode"] = w.Open, w.Own, w.CommissioningMode
	out["discriminator"], out["window_status"] = w.Discriminator, uint8(w.Administrator.Status)
	return out
}
