// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/controller/ControllerCommandHandler.ts (matterjs-server) — pin lifts are followed function by function.

package controllerapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"thingfabric.dev/go-fabric/cluster/spec"
	acldef "thingfabric.dev/go-fabric/cluster/spec/accesscontrol"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/dcl/snapshot"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/dcl"

	"thingfabric.dev/go-fabric-server/protocol"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// listWriteResult is set_acl_entry's and set_node_binding's result entry —
// the snake_case AttributeWriteResult (packages/ws-client/src/models/model.ts:1536-1539).
type listWriteResult struct {
	Path struct {
		EndpointID  uint16 `json:"endpoint_id"`
		ClusterID   uint32 `json:"cluster_id"`
		AttributeID uint32 `json:"attribute_id"`
	} `json:"path"`
	Status int `json:"status"`
}

// writeList writes a whole fabric-scoped list attribute, named by cluster and
// attribute name, in one write, and answers matterjs-server's one-entry result,
// its status the node's first failure, else 0: a list written in chunks answers
// once per chunk, and a node may refuse the write as a whole
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:3131-3143,
// :3165-3171, #writeAttribute :1672-1690 at 8e5c5ea4).
// The entries go without a FabricIndex, which the device fills with our fabric's
// (FabricIndex.OMIT_FABRIC, :3106, :3160). As long as we do not know our fabric
// index there, the write is not sent and answers CONSTRAINT_ERROR (135), as
// matterjs-server's write through the node's state (:3131, :3165) does: its
// writer requires the index for a fabric-scoped list
// (packages/node/src/storage/client/RemoteWriter.ts:111-114 at db91886c,
// FabricScopedListWrite.requireFabricIndex
// packages/node/src/storage/client/FabricScopedListWrite.ts:59-68 at matter.js
// db91886c).
func (s *Server) writeList(ctx context.Context, command string, n *client.Node, ep datatype.EndpointNumber, cluster, attribute string, entries []map[string]any) (any, *protocol.Error) {
	cl := schema.ClusterByName(cluster)
	a := cl.AttributeByName(attribute)
	if a == nil {
		return nil, protocol.Errorf(protocol.UnknownError, "%s: the snapshot has no %s.%s", command, cluster, attribute)
	}
	var r listWriteResult
	r.Path.EndpointID, r.Path.ClusterID, r.Path.AttributeID = uint16(ep), cl.ID, a.ID
	if fabricIndexOnPeer(n) == 0 {
		s.log.Warn("fabricserver.write.fabric_index_unknown", slog.String("command", command), slog.String("node", n.ID()), slog.String("attribute", a.Name))
		r.Status = int(contract.StatusConstraintError)
		return []listWriteResult{r}, nil
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return nil, invalidArgs(command, "%v", err)
	}
	value, timed, err := encodeAttribute(n.Version(), datatype.ClusterID(cl.ID), datatype.AttributeID(a.ID), raw)
	if err != nil {
		return nil, invalidArgs(command, "%v", err)
	}
	if s.locksUsOut(datatype.ClusterID(cl.ID), datatype.AttributeID(a.ID), value) {
		return nil, invalidArgs(command, lockOutRefusal)
	}
	path := client.AttributePath{Endpoint: ep, Cluster: datatype.ClusterID(cl.ID), Attribute: datatype.AttributeID(a.ID), HasEndpoint: true, HasCluster: true, HasAttribute: true}
	statuses, err := writeToNode(n, ctx, []client.WriteRequest{{Path: path, Value: value}}, client.WriteOptions{Timed: timed})
	failed, err := writeFailure(statuses, err)
	if err != nil {
		return nil, nodeError(command, err)
	}
	if failed != nil {
		r.Status = int(failed.Status)
	}
	return []listWriteResult{r}, nil
}

// lockOutRefusal is the refusal of an access control list without an entry for
// our own node.
const lockOutRefusal = "the list has no entry that gives this controller (controller_node_id) Administer (5) through CASE (2) without targets; " +
	"with it the device would refuse this controller everything, its own removal too, until a factory reset"

// locksUsOut reports whether value, written to the attribute, is an access
// control list that takes our node's administration of the device away: none of
// its entries has the privilege Administer, the auth mode CASE, our node id
// among its subjects or none at all, which is every node of the fabric, and no
// target. What does not decode as such a list is the device's to refuse.
func (s *Server) locksUsOut(cluster datatype.ClusterID, attribute datatype.AttributeID, value client.Encodable) bool {
	if cluster != acldef.ClusterID || attribute != acldef.AttrAcl {
		return false
	}
	v, err := client.ValueOf(value)
	if err != nil {
		return false
	}
	entries, err := spec.DecodeList(spec.DecodeStruct[acldef.AccessControlEntryStruct])(v)
	if err != nil {
		return false
	}
	us := uint64(s.b().Fabric().RootNodeID)
	return !slices.ContainsFunc(entries, func(e acldef.AccessControlEntryStruct) bool {
		return e.Privilege == acldef.AccessControlEntryPrivilegeAdminister && e.AuthMode == acldef.AccessControlEntryAuthModeCase &&
			len(e.Targets.Value) == 0 && (len(e.Subjects.Value) == 0 || slices.Contains(e.Subjects.Value, us))
	})
}

// cmdSetACLEntry replaces our fabric's ACL entries on the node
// (ControllerCommandHandler.ts:3095-3144): the node's own id is taken out of the
// subjects, since a node needs no entry for itself; an entry that then has none
// is dropped, and the call still succeeds. A list that would lock this
// controller out is refused, which matterjs-server sends (locksUsOut).
func cmdSetACLEntry(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		nodeArg
		Entry *[]struct {
			Privilege *json.Number       `json:"privilege"`
			AuthMode  *json.Number       `json:"auth_mode"`
			Subjects  *[]protocol.Uint64 `json:"subjects"`
			Targets   *[]struct {
				Cluster    *json.Number `json:"cluster"`
				Endpoint   *json.Number `json:"endpoint"`
				DeviceType *json.Number `json:"device_type"`
			} `json:"targets"`
		} `json:"entry"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, nodeID, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	if a.Entry == nil {
		return nil, invalidArgs(c.req.Command, "entry is required")
	}
	entries := make([]map[string]any, 0, len(*a.Entry))
	for i, e := range *a.Entry {
		if e.Privilege == nil || e.AuthMode == nil {
			return nil, invalidArgs(c.req.Command, "entry[%d] needs privilege and auth_mode", i)
		}
		m := map[string]any{"privilege": *e.Privilege, "authMode": *e.AuthMode, "subjects": nil, "targets": nil}
		if e.Subjects != nil {
			subjects := []uint64{}
			for _, sub := range *e.Subjects {
				if uint64(sub) != uint64(nodeID) {
					subjects = append(subjects, uint64(sub))
				}
			}
			if len(subjects) == 0 && len(*e.Subjects) > 0 {
				s.log.Warn("fabricserver.acl.self_subject", "node_id", nodeID)
				continue
			}
			if len(subjects) < len(*e.Subjects) {
				s.log.Warn("fabricserver.acl.self_subject", "node_id", nodeID)
			}
			m["subjects"] = subjects
		}
		if e.Targets != nil {
			targets := make([]map[string]any, 0, len(*e.Targets))
			for _, t := range *e.Targets {
				targets = append(targets, map[string]any{"cluster": t.Cluster, "endpoint": t.Endpoint, "deviceType": t.DeviceType})
			}
			m["targets"] = targets
		}
		entries = append(entries, m)
	}
	return s.writeList(ctx, c.req.Command, n, 0, "AccessControl", "acl", entries)
}

// cmdSetNodeBinding replaces our fabric's Binding entries on an endpoint
// of the node (ControllerCommandHandler.ts:3150-3172); a null member is
// left out.
func cmdSetNodeBinding(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		nodeArg
		Endpoint *uint16 `json:"endpoint"`
		Bindings *[]struct {
			Node     *protocol.Uint64 `json:"node"`
			Group    *json.Number     `json:"group"`
			Endpoint *json.Number     `json:"endpoint"`
			Cluster  *json.Number     `json:"cluster"`
		} `json:"bindings"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, _, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	if a.Endpoint == nil {
		return nil, invalidArgs(c.req.Command, "endpoint is required")
	}
	if a.Bindings == nil {
		return nil, invalidArgs(c.req.Command, "bindings is required")
	}
	entries := make([]map[string]any, 0, len(*a.Bindings))
	for _, b := range *a.Bindings {
		m := map[string]any{}
		if b.Node != nil {
			m["node"] = uint64(*b.Node)
		}
		if b.Group != nil {
			m["group"] = *b.Group
		}
		if b.Endpoint != nil {
			m["endpoint"] = *b.Endpoint
		}
		if b.Cluster != nil {
			m["cluster"] = *b.Cluster
		}
		entries = append(entries, m)
	}
	return s.writeList(ctx, c.req.Command, n, datatype.EndpointNumber(*a.Endpoint), "Binding", "binding", entries)
}

// VendorSource lists the vendor names by vendor id — the DCL's vendor
// records ([dcl.Client.Vendors]) unless Options.Vendors sets another.
type VendorSource func(ctx context.Context) (map[datatype.VendorID]string, error)

// dclVendors is the default VendorSource — matterjs-server's vendor info service
// (packages/ws-controller/src/controller/MatterController.ts:684-686,
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:1784-1817): the
// vendors of go-fabric's embedded ledger snapshot
// (controller/dcl/snapshot.Vendors, v0.12.1, itself over matter.js's static
// vendors), with the production ledger's live records over them, fetched once and
// kept for a day. Without the ledger the snapshot answers alone.
func dclVendors() VendorSource { return DCLVendors(dcl.NewClient("")) }

// DCLVendors is the default VendorSource over the ledger client ledger,
// which the daemon shares with the OTA push's ledger lookups; nil asks no
// ledger (--dcl-offline): the snapshot answers alone.
func DCLVendors(ledger *dcl.Client) VendorSource {
	base := map[datatype.VendorID]string{}
	if snap, err := snapshot.Embedded(); err == nil && snap != nil {
		for _, v := range snap.Vendors() {
			base[v.VendorID] = v.VendorName
		}
	}
	return cachedVendors(base, func(ctx context.Context) (map[datatype.VendorID]string, error) {
		if ledger == nil {
			return nil, nil
		}
		vendors, err := ledger.Vendors(ctx)
		if err != nil {
			return nil, err
		}
		out := make(map[datatype.VendorID]string, len(vendors))
		for _, v := range vendors {
			out[v.VendorID] = v.VendorName
		}
		return out, nil
	}, time.Now)
}

// vendorsTTL is how long the ledger's vendors are kept; vendorsRetry how
// long a failed fetch is remembered before the next one, so an offline
// server does not fetch again on every get_vendor_names, each under the
// lock and up to the DCL client's timeout.
const (
	vendorsTTL   = 24 * time.Hour
	vendorsRetry = time.Hour
)

// cachedVendors is base with fetch's vendors over it, fetched at most once
// per vendorsTTL and, after a failure, not again for vendorsRetry; in the
// meantime the last answer (or base) answers.
func cachedVendors(base map[datatype.VendorID]string, fetch func(context.Context) (map[datatype.VendorID]string, error), now func() time.Time) VendorSource {
	var (
		mu      sync.Mutex
		cache   map[datatype.VendorID]string
		fetched time.Time
		failed  time.Time
		lastErr error
	)
	return func(ctx context.Context) (map[datatype.VendorID]string, error) {
		mu.Lock()
		defer mu.Unlock()
		t := now()
		fresh := cache != nil && t.Sub(fetched) < vendorsTTL
		backoff := !failed.IsZero() && t.Sub(failed) < vendorsRetry
		if !fresh && !backoff {
			vendors, err := fetch(ctx)
			if err == nil {
				cache = make(map[datatype.VendorID]string, len(base)+len(vendors))
				for id, name := range base {
					cache[id] = name
				}
				for id, name := range vendors {
					cache[id] = name
				}
				fetched, failed, lastErr = t, time.Time{}, nil
				return cache, nil
			}
			failed, lastErr = t, err
		}
		switch {
		case cache != nil:
			return cache, nil
		case len(base) > 0:
			return base, nil
		default:
			return nil, lastErr
		}
	}
}

// cmdGetVendorNames answers the vendor names by decimal vendor id, all of
// them or those filter_vendors names (WebSocketControllerHandler.ts:1784-1817).
// The names are the embedded snapshot's with the ledger's over them
// (dclVendors), as matterjs-server merges its static table under the
// DCL's.
func cmdGetVendorNames(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Filter []json.Number `json:"filter_vendors"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	names, err := s.vendors(ctx)
	if err != nil {
		return nil, protocol.Errorf(protocol.UnknownError, "%s: the DCL vendor list: %v", c.req.Command, err)
	}
	out := map[string]string{}
	if len(a.Filter) == 0 {
		for id, name := range names {
			out[strconv.FormatUint(uint64(id), 10)] = name
		}
		return out, nil
	}
	ids := make([]uint64, 0, len(a.Filter))
	for _, f := range a.Filter {
		id, err := strconv.ParseUint(f.String(), 10, 16)
		if err != nil {
			return nil, invalidArgs(c.req.Command, "filter_vendors: %s is not a vendor id", f)
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if name, ok := names[datatype.VendorID(id)]; ok && name != "" { //nolint:gosec // parsed with bitSize 16
			out[strconv.FormatUint(id, 10)] = name
		}
	}
	return out, nil
}
