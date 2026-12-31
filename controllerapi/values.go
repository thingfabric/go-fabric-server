// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	model "thingfabric.dev/go-fabric/schema"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// The values of the protocol go through go-fabric's JSON route
// (controller/client json.go, v0.12.1: client.DecodeJSON, client.EncodeJSON,
// typed by the generated cluster definitions). It renders in matterjs-server's
// forms (packages/ws-controller/src/server/Converters.ts:430-531 at 8ceddf9a):
// attribute values tag-based (a struct keyed by field id, members the model
// does not name left out), command responses and event data name-based
// (camelCase), bytes base64, enums and bitmaps numbers, epoch times the raw
// TLV value; without a type in the model a value keeps its TLV form, a
// structure's members under their tags. The server keeps one rule of its own: the
// FeatureMap of a cluster the snapshot does not know is {}
// (docs/websockets_api.md:2442-2447; go-fabric types FeatureMap globally as a
// bitmap).
//
// The route types only the clusters go-fabric has a generated definition of
// (cluster/spec); for any other, client.AttributeField and its siblings are
// untyped. At go-fabric v0.46.0 that is no attribute of the snapshot. For an
// untyped field the server shapes the untyped form by protocol/schema, the tables
// generated from the same snapshot: a rendered value is re-keyed by field name
// or stripped of members the model does not name, and a value to send is put
// into the untyped encoder's form (decimal member ids, "base64:" before bytes,
// and before signed and float values the prefixes "s:", "f:" and "d:" that
// chip-tool gives them,
// examples/chip-tool/commands/clusters/CustomArgument.h:32-36 of
// connectedhomeip at 043d5633). The fallback goes the moment go-fabric types
// the cluster: a typed field is never reshaped.

// featureMapID is the FeatureMap attribute id, as the snapshot names it.
var featureMapID, _ = schema.GlobalAttributeID("FeatureMap")

var jsonNull = json.RawMessage("null")

// maxValueDepth is how deep a value may nest to be rendered: containers in
// containers, the outermost counted. The number is this server's judgement:
// the types of the model nest less deep by far (TestModelDepth), and
// encoding/json refuses to write past 10,000, for the whole frame a value is
// in.
const maxValueDepth = 64

// renderable reports whether v nests at most maxValueDepth deep.
func renderable(v client.Value) bool { return nestsAtMost(v, maxValueDepth) }

func nestsAtMost(v client.Value, limit int) bool {
	if !v.El.IsContainer {
		return true
	}
	if limit == 0 {
		return false
	}
	for i := range v.Children {
		if !nestsAtMost(v.Children[i], limit-1) {
			return false
		}
	}
	return true
}

// attributeJSON renders an attribute value of the node data (tag-based) by
// version's definition of the cluster: that of the node the value comes from
// (client.Node.Version), as in eventJSON and responseJSON.
func attributeJSON(version *model.VersionProfile, cluster datatype.ClusterID, attribute datatype.AttributeID, v client.Value) json.RawMessage {
	c := schema.ClusterByID(uint32(cluster))
	if uint32(attribute) == featureMapID && c == nil {
		return json.RawMessage("{}")
	}
	var t *schema.Type
	if a := c.Attribute(uint32(attribute)); a != nil {
		t = &a.Type
	}
	return renderJSON(client.AttributeField(version, cluster, attribute), t, v, client.TagBased)
}

// eventJSON renders an event's data by field name.
func eventJSON(version *model.VersionProfile, cluster datatype.ClusterID, event datatype.EventID, v client.Value) json.RawMessage {
	var t *schema.Type
	if e := schema.ClusterByID(uint32(cluster)).Event(uint32(event)); e != nil {
		t = structOf(e.Fields)
	}
	return renderJSON(client.EventField(version, cluster, event), t, v, client.NameBased)
}

// responseJSON renders a command response's fields by field name; command
// is the response command's id.
func responseJSON(version *model.VersionProfile, cluster datatype.ClusterID, command datatype.CommandID, v client.Value) json.RawMessage {
	var t *schema.Type
	if r := schema.ClusterByID(uint32(cluster)).Response(uint32(command)); r != nil {
		t = structOf(r.Fields)
	}
	return renderJSON(client.ResponseField(version, cluster, command), t, v, client.NameBased)
}

func structOf(fields []schema.Field) *schema.Type {
	return &schema.Type{Meta: schema.MetaStruct, Struct: &schema.Struct{Fields: fields}}
}

// renderJSON renders v by f; an untyped f the snapshot types as t is
// reshaped. A value that does not render, one nested deeper than
// maxValueDepth included, is null.
func renderJSON(f client.Field, t *schema.Type, v client.Value, form client.Form) json.RawMessage {
	if !renderable(v) {
		return jsonNull
	}
	b, err := client.DecodeJSON(f, v, form)
	if err != nil {
		return jsonNull
	}
	if f.Typed() || t == nil {
		return b
	}
	out, err := json.Marshal(reshape(*t, decodeAny(b), form == client.NameBased))
	if err != nil {
		return b
	}
	return out
}

// reshape keys an untyped rendering's structs as t names their members:
// by property name when nameBased, else by field id with the members t
// does not name left out.
func reshape(t schema.Type, v any, nameBased bool) any {
	switch t.Meta {
	case schema.MetaStruct:
		m, ok := v.(map[string]any)
		if !ok || t.Struct == nil {
			return v
		}
		out := make(map[string]any, len(m))
		for i := range t.Struct.Fields {
			f := &t.Struct.Fields[i]
			val, ok := m[strconv.FormatUint(uint64(f.ID), 10)]
			if !ok {
				continue
			}
			key := strconv.FormatUint(uint64(f.ID), 10)
			if nameBased {
				key = f.Property
			}
			out[key] = reshape(f.Type, val, nameBased)
		}
		return out
	case schema.MetaList:
		arr, ok := v.([]any)
		if !ok || t.Entry == nil {
			return v
		}
		out := make([]any, len(arr))
		for i, e := range arr {
			out[i] = reshape(*t.Entry, e, nameBased)
		}
		return out
	case schema.MetaAny, schema.MetaBool, schema.MetaUint, schema.MetaInt, schema.MetaFloat, schema.MetaDouble,
		schema.MetaString, schema.MetaBytes, schema.MetaEnum, schema.MetaBitmap:
	}
	return v
}

// untypedForm puts a JSON value of the protocol's form, typed t by the
// snapshot, into the form of go-fabric's untyped encoder: struct members
// by decimal id (a null for an optional member that is not nullable left
// out), bytes "base64:…", signed integers "s:…", floats "f:…" and "d:…".
// A string the model calls a string goes as it is (a value starting with
// one of the prefixes would be read as one).
func untypedForm(t schema.Type, v any) any {
	switch t.Meta {
	case schema.MetaBytes:
		if s, ok := v.(string); ok {
			return "base64:" + s
		}
	case schema.MetaInt:
		if n, ok := v.(json.Number); ok {
			return "s:" + n.String()
		}
	case schema.MetaFloat:
		if n, ok := v.(json.Number); ok {
			return "f:" + n.String()
		}
	case schema.MetaDouble:
		if n, ok := v.(json.Number); ok {
			return "d:" + n.String()
		}
	case schema.MetaStruct:
		m, ok := v.(map[string]any)
		if !ok || t.Struct == nil {
			return v
		}
		out := make(map[string]any, len(m))
		for k, val := range m {
			f := memberField(t.Struct, k)
			if f == nil {
				out[k] = val
				continue
			}
			if val == nil && !f.Mandatory && !f.Nullable {
				continue
			}
			out[strconv.FormatUint(uint64(f.ID), 10)] = untypedForm(f.Type, val)
		}
		return out
	case schema.MetaList:
		arr, ok := v.([]any)
		if !ok || t.Entry == nil {
			return v
		}
		out := make([]any, len(arr))
		for i, e := range arr {
			out[i] = untypedForm(*t.Entry, e)
		}
		return out
	case schema.MetaAny, schema.MetaBool, schema.MetaUint, schema.MetaString, schema.MetaEnum, schema.MetaBitmap:
	}
	return v
}

func memberField(s *schema.Struct, key string) *schema.Field {
	for i := range s.Fields {
		f := &s.Fields[i]
		if strings.EqualFold(key, f.Name) || strings.EqualFold(key, f.Property) || key == strconv.FormatUint(uint64(f.ID), 10) {
			return f
		}
	}
	return nil
}

// encodeBy encodes raw by f, or, when f is untyped and the snapshot types
// the value as t, through the untyped encoder in t's shape. Its error never
// quotes the value (valueRefusal).
func encodeBy(f client.Field, t *schema.Type, raw json.RawMessage) (client.Encodable, error) {
	v, err := encodeRaw(f, t, raw)
	if err != nil {
		return nil, valueRefusal(err)
	}
	return v, nil
}

func encodeRaw(f client.Field, t *schema.Type, raw json.RawMessage) (client.Encodable, error) {
	if f.Typed() || t == nil {
		return client.EncodeJSON(f, raw)
	}
	v, err := decodeStrict(raw)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(untypedForm(*t, v))
	if err != nil {
		return nil, err
	}
	return client.EncodeJSON(f, b)
}

func decodeStrict(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, errors.Join(client.ErrJSONValue, err)
	}
	return v, nil
}

// encodeAttribute encodes the value of a write to an attribute: by the
// attribute's type when version's model knows it, untyped otherwise; version is
// that of the node written to, the controller's for a group. timed
// reports an attribute whose write must be timed.
func encodeAttribute(version *model.VersionProfile, cluster datatype.ClusterID, attribute datatype.AttributeID, raw json.RawMessage) (value client.Encodable, timed bool, err error) {
	var t *schema.Type
	if a := schema.ClusterByID(uint32(cluster)).Attribute(uint32(attribute)); a != nil {
		timed, t = a.Timed, &a.Type
	}
	value, err = encodeBy(client.AttributeField(version, cluster, attribute), t, raw)
	return value, timed, err
}

// encodeCommand encodes a request command's payload, an object of its
// fields by name or decimal id, as the request that names its command;
// nil, empty or null is the empty payload, and a mandatory field left out
// takes matter.js's fallback (client.EncodeJSON).
func encodeCommand(version *model.VersionProfile, cluster datatype.ClusterID, command datatype.CommandID, raw json.RawMessage) (client.CustomRequest, error) {
	if t := bytes.TrimSpace(raw); len(t) == 0 || string(t) == "null" {
		raw = json.RawMessage("{}")
	}
	var t *schema.Type
	if c := schema.ClusterByID(uint32(cluster)).Command(uint32(command)); c != nil {
		t = structOf(c.Fields)
	}
	fields, err := encodeBy(client.CommandField(version, cluster, command), t, raw)
	if err != nil {
		return client.CustomRequest{}, err
	}
	return client.CustomRequest{Cluster: cluster, Command: command, Fields: fields}, nil
}

// decodeAny reads a rendered value back as a Go value, numbers as
// json.Number.
func decodeAny(raw json.RawMessage) any {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil
	}
	return v
}

// uintOf reads a rendered integer.
func uintOf(raw json.RawMessage) (uint64, bool) {
	v, err := strconv.ParseUint(string(bytes.TrimSpace(raw)), 10, 64)
	return v, err == nil
}

// numberIs reports whether a decoded JSON value is the integer want.
func numberIs(v any, want uint64) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	u, err := strconv.ParseUint(n.String(), 10, 64)
	return err == nil && u == want
}
