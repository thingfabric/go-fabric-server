// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// fabricIndexOnPeer is our fabric's index on the node, 0 while it is not
// known: go-fabric's record of it, filled at commissioning and backfilled from
// the node's CurrentFabricIndex (client.Record.FabricIndexOnPeer) — the index
// matterjs-server's writes check against
// (this.#nodes.get(nodeId).fabricIndexOnPeer,
// packages/ws-controller/src/controller/ControllerCommandHandler.ts:1807 at
// 8e5c5ea4). One difference remains: matter.js reads CurrentFabricIndex live
// when it has no record (packages/node/src/node/ClientNode.ts:98-105 at
// matter.js effbe2151); go-fabric copies it into the record only for a node
// with a peer address, after a report (controller/client/opcreds.go:79-96 at
// v0.41.1), so a node restored without the record counts as not known until
// then. A variable, so a test can take the index away: a node commissioned
// here always has it.
var fabricIndexOnPeer = func(n *client.Node) datatype.FabricIndex {
	return n.Record().FabricIndexOnPeer
}

// ourFabricEntries is matterjs-server's ourFabricEntriesOf
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:401-441
// at 8e5c5ea4) over a write's JSON value of a fabric-scoped list: the write
// takes only entries of our fabric, since whatever we write becomes ours on
// the device. An entry whose FabricIndex is absent or ours is kept; one with 0
// or null (the CHIP Python cluster classes' default) loses the field, so it
// goes without one and the device fills it; any other FabricIndex is a refusal
// — of an entry of another fabric while ours is known, of one the server
// cannot check while it is not (ours is 0, unknown says why).
//
// It fails closed on what go-fabric's JSON encoder would send. The FabricIndex
// member is the entry struct's fabricIndex, named by its name in any case
// (go-fabric's memberOf, where matterjs-server matches the property
// case-sensitively, packages/ws-controller/src/server/Converters.ts:159-162)
// or by its id in any base an object key may take (encodeAny parses keys with
// their prefix); its value is read as go-fabric's jsonUint reads one — a
// number, or a string in decimal or 0x hex — and one it cannot read refuses
// the write. So does a value that is not a list, and an entry that is not an
// object: a shape this pass cannot read is not sent. matterjs-server leaves
// those to its converter and the write. It also keeps an entry with -1, matter.js's
// FabricIndex.OMIT_FABRIC (ControllerCommandHandler.ts:432); here -1 is no fabric index and refused.
//
// The value comes back unchanged when no entry lost its FabricIndex.
func ourFabricEntries(attr *schema.Attribute, raw json.RawMessage, ours datatype.FabricIndex, unknown string) (value json.RawMessage, refusal string, err error) {
	field := fabricIndexField(attr)
	if field == nil {
		return raw, "", nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return raw, "", err
	}
	list, ok := v.([]any)
	if !ok {
		return raw, fmt.Sprintf("Refusing to write %s: the value is not a list of entries", attr.Property), nil
	}
	changed := false
	for _, e := range list {
		m, ok := e.(map[string]any)
		if !ok {
			return raw, fmt.Sprintf("Refusing to write %s: an entry is not an object", attr.Property), nil
		}
		for k, fv := range m {
			if !isFabricIndexKey(k, field) {
				continue
			}
			if fv == nil {
				delete(m, k)
				changed = true
				continue
			}
			idx, ok := fabricIndexValue(fv)
			switch {
			case !ok:
				return raw, fmt.Sprintf("Refusing to write %s: an entry's FabricIndex %v is not a fabric index", attr.Property, fv), nil
			case idx == 0:
				delete(m, k)
				changed = true
			case ours == 0:
				return raw, fmt.Sprintf("Refusing to write %s: an entry names fabric %d, and %s", attr.Property, idx, unknown), nil
			case idx != uint64(ours):
				return raw, fmt.Sprintf("Refusing to write %s: an entry of fabric %d is not ours", attr.Property, idx), nil
			}
		}
	}
	if !changed {
		return raw, "", nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(list); err != nil {
		return raw, "", err
	}
	return json.RawMessage(bytes.TrimRight(buf.Bytes(), "\n")), "", nil
}

// isFabricIndexKey reports whether an entry's key names the FabricIndex
// field: its name in any case, or its id in decimal, 0x hex or another
// base strconv reads with its prefix.
func isFabricIndexKey(k string, field *schema.Field) bool {
	if strings.EqualFold(k, field.Name) {
		return true
	}
	id, err := strconv.ParseUint(k, 0, 64)
	return err == nil && id == uint64(field.ID)
}

// fabricIndexValue reads a FabricIndex as go-fabric's jsonUint does: a
// JSON number, or a string in decimal or 0x hex; false for anything
// else.
func fabricIndexValue(v any) (uint64, bool) {
	var s string
	switch x := v.(type) {
	case json.Number:
		s = x.String()
	case string:
		s = x
	default:
		return 0, false
	}
	base := 10
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		s, base = s[2:], 16
	}
	u, err := strconv.ParseUint(s, base, 64)
	return u, err == nil
}

// fabricIndexField is the FabricIndex field of a fabric-scoped list's entry
// struct — matter.js's fabricIndex property, which ourFabricEntriesOf reads
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:427 at
// 8e5c5ea4); nil for an attribute that is no fabric-scoped list of structs.
func fabricIndexField(attr *schema.Attribute) *schema.Field {
	if attr == nil || !attr.FabricScopedList || attr.Type.Entry == nil || attr.Type.Entry.Struct == nil {
		return nil
	}
	for i := range attr.Type.Entry.Struct.Fields {
		if f := &attr.Type.Entry.Struct.Fields[i]; f.Property == "fabricIndex" {
			return f
		}
	}
	return nil
}

// fabricListWrite is a write's fabric-scoped list pass (#attributeWriteOf,
// packages/ws-controller/src/controller/ControllerCommandHandler.ts:1784-1817
// at 8e5c5ea4): the value to send and the refusal, logged at notice there and
// at warning here (slog has no notice level).
func (s *Server) fabricListWrite(command string, n *client.Node, attr *schema.Attribute, raw json.RawMessage) (value json.RawMessage, refusal string, err error) {
	if attr == nil || !attr.FabricScopedList {
		return raw, "", nil
	}
	value, refusal, err = ourFabricEntries(attr, raw, fabricIndexOnPeer(n), "our fabric index on the node is not known yet")
	if refusal != "" {
		s.log.Warn("fabricserver.write.foreign_fabric", slog.String("command", command), slog.String("node", n.ID()), slog.String("refusal", refusal))
	}
	return value, refusal, err
}

// constraintError is the one answer entry of a write refused before it
// was sent: CONSTRAINT_ERROR (135) for the path.
func constraintError(ep uint16, cluster, attribute uint32) []writeResult {
	r := make([]writeResult, 1)
	r[0].Path.EndpointID, r[0].Path.ClusterID, r[0].Path.AttributeID = ep, cluster, attribute
	r[0].Status = int(contract.StatusConstraintError)
	return r
}
