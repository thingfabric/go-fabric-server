// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/camera/webRtcProviderArguments.ts (matterjs-server) — pin lifts are followed function by function.
//
// Structure: parallel to packages/ws-controller/src/camera/wireArgumentChecks.ts (matterjs-server) — pin lifts are followed function by function.

package controllerapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"thingfabric.dev/go-fabric/cluster/spec"
	wpdef "thingfabric.dev/go-fabric/cluster/spec/webrtctransportprovider"
	"thingfabric.dev/go-fabric/schema"

	"thingfabric.dev/go-fabric-server/protocol"
)

// The JSON form of a WebRtcTransportProvider command on this API
// (send_webrtc_provider_command's payload, camera_provide_answer's and
// camera_provide_ice_candidates' fields): matterjs-server's
// toProviderCommandFields
// (packages/ws-controller/src/camera/webRtcProviderArguments.ts:52-344 at
// 8e5c5ea4). Since go-fabric v0.37.0 the module takes the
// generated requests and holds them to the cluster's model; the matching
// of a client's JSON — key spellings ignoring case and separators, the
// ICE server keys, JSON types, null, the mandatory fields a typed request
// cannot leave out — is this server's, ported from go-fabric v0.36.1
// controller/camera/provider_arguments.go and field_ranges.go, which
// ported that file and packages/ws-controller/src/camera/cameraFieldRanges.ts.
// A value of
// the right JSON type is the module's to judge against its field's
// constraint (camera.ErrInvalidArgument, its text passed through); a
// refusal here keeps the wording the module gave it before. The fields,
// their names, types, conformance and bounds come from the generated
// model (wpdef.Definition), not from a table of this server's.

// The provider commands a client may send. EndSession is absent on
// purpose: stopping a stream owns it. Mirrors matterjs-server
// packages/ws-controller/src/camera/webRtcProviderArguments.ts:18-32 at
// 8e5c5ea4.
const (
	cmdProvideOffer         = "ProvideOffer"
	cmdSolicitOffer         = "SolicitOffer"
	cmdProvideAnswer        = "ProvideAnswer"
	cmdProvideIceCandidates = "ProvideIceCandidates"
)

// providerRequestTypes are the generated request each provider command
// decodes into, in matterjs-server's order.
var providerRequestTypes = []struct {
	name string
	typ  reflect.Type
}{
	{cmdProvideOffer, reflect.TypeFor[wpdef.ProvideOfferRequest]()},
	{cmdSolicitOffer, reflect.TypeFor[wpdef.SolicitOfferRequest]()},
	{cmdProvideAnswer, reflect.TypeFor[wpdef.ProvideAnswerRequest]()},
	{cmdProvideIceCandidates, reflect.TypeFor[wpdef.ProvideIceCandidatesRequest]()},
}

// The structs the provider commands carry; a struct without a converter
// panics when the contracts are built. Mirrors matterjs-server
// packages/ws-controller/src/camera/webRtcProviderArguments.ts:110-117 at
// 8e5c5ea4.
const (
	iceServerStruct    = "WebRtcTransportDefinitions.ICEServerStruct"
	iceCandidateStruct = "WebRtcTransportDefinitions.ICECandidateStruct"
)

// payloadError is a refusal of a client's payload: error 8 with the text
// as details, as camera.ErrInvalidArgument is answered.
func payloadError(format string, args ...any) *protocol.Error {
	return protocol.Errorf(protocol.InvalidArguments, format, args...)
}

var nonAlphanumeric = regexp.MustCompile(`[^A-Za-z0-9]`)

// canonicalKey is a key's letters and digits in lower case: a client may write
// webrtc_session_id for webRtcSessionId, or sdpMLineIndex for sdpmLineIndex.
// Mirrors matterjs-server
// packages/ws-controller/src/camera/webRtcProviderArguments.ts:55-61 at
// 8e5c5ea4.
func canonicalKey(key string) string {
	return strings.ToLower(nonAlphanumeric.ReplaceAllString(key, ""))
}

// propertyName is a model field's name as matter.js spells the property.
func propertyName(f *spec.Field) string {
	if f.Name == "" {
		return ""
	}
	return strings.ToLower(f.Name[:1]) + f.Name[1:]
}

// originatingEndpointID is not the client's to set: go-fabric fills in the
// endpoint of its requestor, so a stated one is dropped. Mirrors
// matterjs-server
// packages/ws-controller/src/camera/webRtcProviderArguments.ts:119-120 at
// 8e5c5ea4.
var originatingEndpointID = canonicalKey("originatingEndpointId")

// fieldConverter converts a client's JSON value for one field into dst, a
// settable value of the field's Go type with its optional pointer and its
// spec.Nullable taken off.
type fieldConverter func(value json.RawMessage, name string, dst reflect.Value) *protocol.Error

// fieldContract is what this API owes one field: its property name, its
// canonical key, its Go field, its converter, and whether it is mandatory
// and nullable. Mirrors matterjs-server
// packages/ws-controller/src/camera/webRtcProviderArguments.ts:188-195 at
// 8e5c5ea4.
type fieldContract struct {
	property  string
	key       string
	goField   int
	convert   fieldConverter
	mandatory bool
	nullable  bool
}

// fieldsContract is the contract of a command or struct: its fields in
// model order, by canonical key, and the one key dropped rather than
// refused.
type fieldsContract struct {
	typ       reflect.Type
	fields    []*fieldContract
	byKey     map[string]*fieldContract
	mandatory []string
	accepted  []string
	dropped   string
}

// isMandatory is matter.js's Conformance.isMandatory
// (packages/model/src/aspects/Conformance.ts:84-100 at effbe2151): M, or an
// otherwise list whose first M comes before any P.
func isMandatory(c schema.Conformance) bool {
	switch c.Op {
	case schema.ConfMandatory:
		return true
	case schema.ConfOtherwise:
		for _, clause := range c.Args {
			switch clause.Op {
			case schema.ConfProvisional:
				return false
			case schema.ConfMandatory:
				return true
			default:
			}
		}
	default:
	}
	return false
}

// providerModel is the provider commands' JSON form at one Matter version:
// the contract of each command and the bounds of an ICE server's members.
type providerModel struct {
	version   *schema.VersionProfile
	ice       iceServerLimits
	contracts map[string]*fieldsContract
}

// contractFor builds the contract of fields decoded into typ. It panics
// when one canonical key would name two of them, or when typ lacks a Go
// field of a model field's name: a regenerated model this API cannot describe stops the
// program at start. Mirrors matterjs-server
// packages/ws-controller/src/camera/webRtcProviderArguments.ts:237-269 at
// 8e5c5ea4.
func (m *providerModel) contractFor(fields []spec.Field, typ reflect.Type, skip string) *fieldsContract {
	c := &fieldsContract{typ: typ, byKey: map[string]*fieldContract{}}
	for i := range fields {
		f := &fields[i]
		property := propertyName(f)
		key := canonicalKey(property)
		if key == skip {
			c.dropped = key
			continue
		}
		if clash, ok := c.byKey[key]; ok {
			panic(fmt.Sprintf("controllerapi: %s states %s and %s, which no wire key can tell apart", typ, property, clash.property))
		}
		sf, ok := typ.FieldByName(f.Name)
		if !ok || len(sf.Index) != 1 {
			panic(fmt.Sprintf("controllerapi: %s has no field %s", typ, f.Name))
		}
		goType := sf.Type
		if goType.Kind() == reflect.Pointer {
			goType = goType.Elem()
		}
		if isNullable(goType) != f.Quality.Nullable {
			panic(fmt.Sprintf("controllerapi: %s.%s is nullable in the model but not in Go, or the other way", typ, f.Name))
		}
		fc := &fieldContract{
			property:  property,
			key:       key,
			goField:   sf.Index[0],
			convert:   m.converterFor(f),
			mandatory: isMandatory(f.Conformance),
			nullable:  f.Quality.Nullable,
		}
		c.fields = append(c.fields, fc)
		c.byKey[key] = fc
		c.accepted = append(c.accepted, property)
		if fc.mandatory {
			c.mandatory = append(c.mandatory, property)
		}
	}
	return c
}

// providerModels are the forms by Matter version, built when the package loads.
var providerModels = func() map[*schema.VersionProfile]*providerModel {
	out := map[*schema.VersionProfile]*providerModel{}
	for _, p := range schema.VersionProfiles() {
		m := &providerModel{version: p, contracts: make(map[string]*fieldsContract, len(providerRequestTypes))}
		m.ice = m.iceServerLimits()
		for _, r := range providerRequestTypes {
			m.contracts[r.name] = m.contractFor(m.requestFields(r.name), r.typ, originatingEndpointID)
		}
		out[p] = m
	}
	return out
}()

// requestFields are a provider command's request fields from the
// generated model.
func (m *providerModel) requestFields(name string) []spec.Field {
	commands := wpdef.Definition(m.version).Commands
	for i := range commands {
		if c := &commands[i]; c.Name == name && c.Direction == spec.Request {
			return c.Fields
		}
	}
	panic("controllerapi: the Matter model states no WebRtcTransportProvider." + name)
}

// iceServerField is the field name of ICEServerStruct; it panics when the
// model has none.
func (m *providerModel) iceServerField(name string) *spec.Field {
	fields := wpdef.ICEServerStructDef(m.version).Fields
	for i := range fields {
		if fields[i].Name == name {
			return &fields[i]
		}
	}
	panic("controllerapi: the Matter model states no ICEServerStruct." + name)
}

// fieldRange is the range a number of a field takes: its type's width,
// narrowed by the constraint the field states. It words a refusal.
type fieldRange struct{ min, max int64 }

func fieldRangeOf(f *spec.Field) fieldRange {
	switch {
	case (f.Type.Kind == spec.KindUint || f.Type.Kind == spec.KindEnum) && f.Type.Bits > 0 && f.Type.Bits < 64:
	default:
		panic(fmt.Sprintf("controllerapi: the Matter model gives %s the unhandled scalar type %s", f.Name, f.Type.Name))
	}
	r := fieldRange{min: 0, max: int64(1)<<f.Type.Bits - 1}
	if b := f.Constraint.Min; b.IsInt() {
		r.min = b.Int
	}
	if b := f.Constraint.Max; b.IsInt() {
		r.max = b.Int
	}
	return r
}

// rangeText words a range. Mirrors matterjs-server
// packages/ws-controller/src/camera/wireArgumentChecks.ts:29-31 at 8e5c5ea4.
func rangeText(r fieldRange) string {
	return "an integer between " + strconv.FormatInt(r.min, 10) + " and " + strconv.FormatInt(r.max, 10)
}

// maxSafeInteger is JavaScript's Number.MAX_SAFE_INTEGER.
const maxSafeInteger = 1<<53 - 1

// numberInto reads a JSON integer into dst, an unsigned Go value: a safe
// integer, not negative, within dst's width. The field's own range is the
// module's to hold it to; r words the refusal.
func numberInto(value json.RawMessage, name string, dst reflect.Value, r fieldRange) *protocol.Error {
	var n float64
	if jsonKind(value) != '0' || json.Unmarshal(value, &n) != nil ||
		n != math.Trunc(n) || n < 0 || n > maxSafeInteger || dst.OverflowUint(uint64(n)) {
		return payloadError("%s must be %s", name, rangeText(r))
	}
	dst.SetUint(uint64(n))
	return nil
}

// stringInto reads a JSON string into dst; expected words the refusal of
// any other value.
func stringInto(value json.RawMessage, name, expected string, dst reflect.Value) *protocol.Error {
	var s string
	if jsonKind(value) != '"' || json.Unmarshal(value, &s) != nil {
		return payloadError("%s must be %s", name, expected)
	}
	dst.SetString(s)
	return nil
}

// stringExpected words what a string field takes, by the bounds its field
// states, as matterjs-server words it
// (packages/ws-controller/src/camera/webRtcProviderArguments.ts:122-137 at
// 8e5c5ea4).
func stringExpected(f *spec.Field) string {
	if b := f.Constraint.Max; b.IsInt() {
		return fmt.Sprintf("a string of 1 to %d characters", b.Int)
	}
	if b := f.Constraint.Min; b.IsInt() {
		return fmt.Sprintf("a string of at least %d characters", b.Int)
	}
	return "a string"
}

// converterFor is the converter of a model field; a field it cannot
// describe panics. Mirrors matterjs-server
// packages/ws-controller/src/camera/webRtcProviderArguments.ts:162-186 at
// 8e5c5ea4.
func (m *providerModel) converterFor(f *spec.Field) fieldConverter {
	switch f.Type.Kind {
	case spec.KindStruct:
		switch f.Type.Name {
		case iceServerStruct:
			return func(value json.RawMessage, name string, dst reflect.Value) *protocol.Error {
				s, perr := toIceServer(m, value, name)
				if perr == nil {
					dst.Set(reflect.ValueOf(s))
				}
				return perr
			}
		case iceCandidateStruct:
			return m.structConverter(f)
		default:
			panic(fmt.Sprintf("controllerapi: %s carries the struct %s; name a converter for it", f.Name, f.Type.Name))
		}
	case spec.KindList:
		return m.listConverter(f)
	case spec.KindString:
		expected := stringExpected(f)
		return func(value json.RawMessage, name string, dst reflect.Value) *protocol.Error {
			return stringInto(value, name, expected, dst)
		}
	case spec.KindBool:
		return func(value json.RawMessage, name string, dst reflect.Value) *protocol.Error {
			var b bool
			if jsonKind(value) != 't' || json.Unmarshal(value, &b) != nil {
				return payloadError("%s must be a boolean", name)
			}
			dst.SetBool(b)
			return nil
		}
	default:
		r := fieldRangeOf(f)
		return func(value json.RawMessage, name string, dst reflect.Value) *protocol.Error {
			return numberInto(value, name, dst, r)
		}
	}
}

// listConverter reads a JSON array into a slice and every entry by the entry's
// type. Its length is the module's to hold to the field; the bounds word the
// refusal of a value that is no array. Mirrors matterjs-server
// packages/ws-controller/src/camera/webRtcProviderArguments.ts:139-160 at
// 8e5c5ea4.
func (m *providerModel) listConverter(f *spec.Field) fieldConverter {
	if f.Type.Entry == nil {
		panic("controllerapi: the Matter model states no entry type for " + f.Name)
	}
	convertEntry := m.converterFor(f.Type.Entry)
	minLength, maxLength := int64(0), int64(-1)
	if b := f.Constraint.Min; b.IsInt() {
		minLength = b.Int
	}
	if b := f.Constraint.Max; b.IsInt() {
		maxLength = b.Int
	}
	expected := fmt.Sprintf("an array of %d or more entries", minLength)
	if maxLength >= 0 {
		expected = fmt.Sprintf("an array of %d to %d entries", minLength, maxLength)
	}
	return func(value json.RawMessage, name string, dst reflect.Value) *protocol.Error {
		entries, ok := jsonArray(value)
		if !ok {
			return payloadError("%s must be %s", name, expected)
		}
		out := reflect.MakeSlice(dst.Type(), len(entries), len(entries))
		for i, e := range entries {
			if perr := convertEntry(e, fmt.Sprintf("%s[%d]", name, i), out.Index(i)); perr != nil {
				return perr
			}
		}
		dst.Set(out)
		return nil
	}
}

// structConverter reads a struct in the spelling of the webrtc_callback
// event. Mirrors matterjs-server
// packages/ws-controller/src/camera/webRtcProviderArguments.ts:271-278 at
// 8e5c5ea4.
func (m *providerModel) structConverter(f *spec.Field) fieldConverter {
	var contract *fieldsContract
	switch f.Type.Name {
	case iceCandidateStruct:
		contract = m.contractFor(wpdef.ICECandidateStructDef(m.version).Fields, reflect.TypeFor[wpdef.ICECandidateStruct](), "")
	default:
		panic("controllerapi: no Go type for the struct " + f.Type.Name)
	}
	return func(value json.RawMessage, name string, dst reflect.Value) *protocol.Error {
		members, ok := jsonObject(value)
		if !ok {
			return payloadError("%s must be an object", name)
		}
		v, perr := contract.toValue(members, name, name)
		if perr == nil {
			dst.Set(v)
		}
		return perr
	}
}

// isNullable reports whether t is a spec.Nullable.
func isNullable(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t.PkgPath() == reflect.TypeFor[spec.Nullable[uint16]]().PkgPath() &&
		strings.HasPrefix(t.Name(), "Nullable[")
}

// toValue converts members by the contract into a value of its Go type;
// keyPrefix "" names a field by its key alone. A key the contract does not
// know is refused, two spellings of one field are refused, null on an
// optional field that is not nullable is unset, null on a mandatory one
// that is not nullable is refused, and every mandatory field must be
// stated. Mirrors matterjs-server
// packages/ws-controller/src/camera/webRtcProviderArguments.ts:280-316 at
// 8e5c5ea4.
func (c *fieldsContract) toValue(members []jsonMember, subject, keyPrefix string) (reflect.Value, *protocol.Error) {
	out := reflect.New(c.typ).Elem()
	// seen are the keys read, those of an unset null among them, so a second
	// spelling is always found; set are the fields the request carries.
	seen, set := map[string]bool{}, map[string]bool{}
	for _, m := range members {
		canonical := canonicalKey(m.key)
		if c.dropped != "" && canonical == c.dropped {
			continue
		}
		f, ok := c.byKey[canonical]
		if !ok {
			return reflect.Value{}, payloadError("unknown %s key: %s. Keys are matched with case and word separators ignored. Accepted: %s",
				subject, m.key, strings.Join(c.accepted, ", "))
		}
		if seen[canonical] {
			return reflect.Value{}, payloadError("%s states %s twice, last as %s", subject, f.property, m.key)
		}
		seen[canonical] = true
		named := m.key
		if keyPrefix != "" {
			named = keyPrefix + "." + m.key
		}
		if jsonKind(m.value) == 'n' && !f.nullable {
			if !f.mandatory {
				continue // unset
			}
			return reflect.Value{}, payloadError("%s must not be null", named)
		}
		if perr := assign(out.Field(f.goField), m.value, named, f); perr != nil {
			return reflect.Value{}, perr
		}
		set[canonical] = true
	}
	for _, f := range c.fields {
		if f.mandatory && !set[f.key] {
			return reflect.Value{}, payloadError("%s requires %s", subject, f.property)
		}
	}
	return out, nil
}

// assign sets dst, a field of a generated request, from value: a pointer
// (an optional field) is allocated, a spec.Nullable is null for a JSON
// null, and the inner value is converted by the field's converter.
func assign(dst reflect.Value, value json.RawMessage, name string, f *fieldContract) *protocol.Error {
	if dst.Kind() == reflect.Pointer {
		p := reflect.New(dst.Type().Elem())
		if perr := assign(p.Elem(), value, name, f); perr != nil {
			return perr
		}
		dst.Set(p)
		return nil
	}
	if isNullable(dst.Type()) {
		if jsonKind(value) == 'n' {
			dst.FieldByName("Null").SetBool(true)
			return nil
		}
		return f.convert(value, name, dst.FieldByName("Value"))
	}
	return f.convert(value, name, dst)
}

// iceServerLimits word the refusals of an ICE server's members: the
// bounds of wpdef.ICEServerStruct's fields.
type iceServerLimits struct {
	url, username, credential string
	caid                      fieldRange
}

func (m *providerModel) iceServerLimits() iceServerLimits {
	urls := m.iceServerField("Urls")
	if urls.Constraint.Entry == nil || !urls.Constraint.Entry.Max.IsInt() {
		panic("controllerapi: the Matter model states no bounds for ICEServerStruct.Urls")
	}
	return iceServerLimits{
		url:        fmt.Sprintf("a string of 1 to %d characters", urls.Constraint.Entry.Max.Int),
		username:   stringExpected(m.iceServerField("Username")),
		credential: stringExpected(m.iceServerField("Credential")),
		caid:       fieldRangeOf(m.iceServerField("Caid")),
	}
}

// toIceServer converts a wire ICE server (W3C RTCIceServer: urls is one URL
// or a list) into the ICEServerStruct (urls always a list). Its bounds are
// the module's to hold it to (validateICEServer). Mirrors matterjs-server
// packages/ws-controller/src/camera/webRtcProviderArguments.ts:72-100 at
// 8e5c5ea4.
func toIceServer(m *providerModel, value json.RawMessage, field string) (wpdef.ICEServerStruct, *protocol.Error) {
	var out wpdef.ICEServerStruct
	members, ok := jsonObject(value)
	if !ok {
		return out, payloadError("%s must be an object", field)
	}
	got := map[string]json.RawMessage{}
	var unknown []string
	for _, m := range members {
		if !slices.Contains(iceServerKeys, m.key) {
			unknown = append(unknown, m.key)
		}
		got[m.key] = m.value
	}
	if len(unknown) > 0 {
		return out, payloadError("unknown %s key: %s. Accepted: %s", field, strings.Join(unknown, ", "), strings.Join(iceServerKeys, ", "))
	}
	l := m.ice
	if raw, ok := got["urls"]; ok {
		urls := []json.RawMessage{raw}
		if list, isList := jsonArray(raw); isList {
			urls = list
		}
		out.Urls = make([]string, len(urls))
		for i, u := range urls {
			if perr := stringInto(u, fmt.Sprintf("%s.urls[%d]", field, i), l.url, reflect.ValueOf(&out.Urls[i]).Elem()); perr != nil {
				return out, perr
			}
		}
	}
	for _, s := range []struct {
		key, expected string
		dst           **string
	}{{"username", l.username, &out.Username}, {"credential", l.credential, &out.Credential}} {
		if raw, ok := got[s.key]; ok {
			v := new(string)
			if perr := stringInto(raw, field+"."+s.key, s.expected, reflect.ValueOf(v).Elem()); perr != nil {
				return out, perr
			}
			*s.dst = v
		}
	}
	if raw, ok := got["caid"]; ok {
		v := new(uint16)
		if perr := numberInto(raw, field+".caid", reflect.ValueOf(v).Elem(), l.caid); perr != nil {
			return out, perr
		}
		out.Caid = v
	}
	return out, nil
}

// providerRequest converts a client's payload of the provider command name (a
// JSON object, its keys matched by canonicalKey) into its generated request,
// as *wpdef.<Command>Request's value. subject names the payload in a refusal
// ("" for "<command> payload"), version the camera's Matter version. Mirrors matterjs-server
// packages/ws-controller/src/camera/webRtcProviderArguments.ts:331-344 at
// 8e5c5ea4.
func providerRequest(version *schema.VersionProfile, name string, payload json.RawMessage, subject string) (any, *protocol.Error) {
	contract, ok := providerModels[version].contracts[name]
	if !ok {
		return nil, payloadError("command_name must be one of %s", providerCommandNames)
	}
	if subject == "" {
		subject = name + " payload"
	}
	members, ok := jsonObject(payload)
	if !ok {
		return nil, payloadError("%s must be an object", subject)
	}
	v, perr := contract.toValue(members, subject, "")
	if perr != nil {
		return nil, perr
	}
	return v.Interface(), nil
}

// iceCandidatesOf converts camera_provide_ice_candidates' ice_candidates —
// a list of ICECandidateStruct objects (candidate, sdpMid, sdpMLineIndex,
// matched by canonicalKey) — by the converter
// ProvideIceCandidates' iceCandidates field has, so a refusal is worded as
// there ("ice_candidates[0] requires sdpMid"). Mirrors matterjs-server
// packages/ws-controller/src/camera/cameraCommands.ts:342-366 at 8e5c5ea4.
func iceCandidatesOf(version *schema.VersionProfile, value json.RawMessage) ([]wpdef.ICECandidateStruct, *protocol.Error) {
	f := providerModels[version].contracts[cmdProvideIceCandidates].byKey[canonicalKey("iceCandidates")]
	var list []wpdef.ICECandidateStruct
	if perr := assign(reflect.ValueOf(&list).Elem(), value, "ice_candidates", f); perr != nil {
		return nil, perr
	}
	return list, nil
}

// jsonKind classifies a JSON value by its first byte: '{' object, '['
// array, '"' string, 't' boolean, 'n' null, '0' number, and 0 for no
// value.
func jsonKind(value json.RawMessage) byte {
	for _, c := range value {
		switch c {
		case ' ', '\t', '\r', '\n':
			continue
		case '{', '[', '"', 'n':
			return c
		case 't', 'f':
			return 't'
		default:
			return '0'
		}
	}
	return 0
}

// jsonMember is one key of a JSON object and its value.
type jsonMember struct {
	key   string
	value json.RawMessage
}

// jsonObject reads a JSON object's members in their order, ok false for
// anything that is not an object (isRecord, matterjs-server
// packages/ws-controller/src/camera/wireArgumentChecks.ts:11-13 at 8e5c5ea4).
// A key stated twice keeps its first position and its last value, as
// JSON.parse leaves it.
func jsonObject(value json.RawMessage) ([]jsonMember, bool) {
	if jsonKind(value) != '{' {
		return nil, false
	}
	keys, fields, err := objectFields(bytes.TrimSpace(value))
	if err != nil {
		return nil, false
	}
	members := make([]jsonMember, len(keys))
	for i, k := range keys {
		members[i] = jsonMember{key: k, value: fields[k]}
	}
	return members, true
}

// jsonArray reads a JSON array's entries, ok false for anything else.
func jsonArray(value json.RawMessage) ([]json.RawMessage, bool) {
	var entries []json.RawMessage
	if jsonKind(value) != '[' || json.Unmarshal(value, &entries) != nil {
		return nil, false
	}
	return entries, true
}
