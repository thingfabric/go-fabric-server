// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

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
// known: go-fabric's record of it, filled at commissioning and backfilled
// from the node's CurrentFabricIndex (client.Record.FabricIndexOnPeer) —
// the index matterjs-server's writes check against
// (this.#nodes.get(nodeId).fabricIndexOnPeer,
// ControllerCommandHandler.ts:1807 at 8ceddf9a).
// A variable, so a test can take the index away: a node commissioned
// here always has it.
var fabricIndexOnPeer = func(n *client.Node) datatype.FabricIndex {
	return n.Record().FabricIndexOnPeer
}

// ourFabricEntries is matterjs-server's ourFabricEntriesOf
// (ControllerCommandHandler.ts:400-440 at 8ceddf9a) over a write's JSON
// value of a fabric-scoped list: the write takes only entries of our
// fabric, as the device stores every written entry under the writer's
// fabric. An entry whose FabricIndex is absent or ours is kept; one with
// 0 or null (the CHIP Python cluster classes' default) loses the field,
// so it goes without one and the device fills it; any other FabricIndex
// is a refusal — of an entry of another fabric while ours is known, of
// one the server cannot check while it is not (ours is 0). The FabricIndex
// field is the entry struct's fabricIndex, named by its id or its name as
// go-fabric's JSON encoder reads a member. A value that is not a list,
// and an entry that is not an object, are left to the encoder.
//
// The value comes back unchanged when no entry lost its FabricIndex.
func ourFabricEntries(attr *schema.Attribute, raw json.RawMessage, ours datatype.FabricIndex) (value json.RawMessage, refusal string, err error) {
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
		return raw, "", nil
	}
	id := strconv.FormatUint(uint64(field.ID), 10)
	changed := false
	for _, e := range list {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		for k, fv := range m {
			if k != id && !strings.EqualFold(k, field.Name) {
				continue
			}
			if fv == nil {
				delete(m, k)
				changed = true
				continue
			}
			num, ok := fv.(json.Number)
			if !ok {
				continue // not an index: the encoder refuses it
			}
			idx, err := strconv.ParseUint(num.String(), 10, 64)
			if err != nil {
				continue // the encoder refuses it
			}
			switch {
			case idx == 0:
				delete(m, k)
				changed = true
			case ours == 0:
				return raw, fmt.Sprintf("Refusing to write %s: an entry names fabric %d, and our fabric index on the node is not known yet", attr.Property, idx), nil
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

// fabricIndexField is the FabricIndex field of a fabric-scoped list's
// entry struct — matter.js's fabricIndex property, which
// ourFabricEntriesOf reads (ControllerCommandHandler.ts:426 at 8ceddf9a);
// nil for an attribute that is no fabric-scoped list of structs.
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

// fabricListWrite is a write's fabric-scoped list pass
// (#attributeWriteOf, ControllerCommandHandler.ts:1784-1817 at 8ceddf9a):
// the value to send and the refusal, logged at notice there and at
// warning here (slog has no notice level).
func (s *Server) fabricListWrite(command string, n *client.Node, attr *schema.Attribute, raw json.RawMessage) (value json.RawMessage, refusal string, err error) {
	if attr == nil || !attr.FabricScopedList {
		return raw, "", nil
	}
	value, refusal, err = ourFabricEntries(attr, raw, fabricIndexOnPeer(n))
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
