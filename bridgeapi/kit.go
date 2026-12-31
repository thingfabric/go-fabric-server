// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"unicode"

	"thingfabric.dev/go-fabric/cluster/spec"
	doorlockdef "thingfabric.dev/go-fabric/cluster/spec/doorlock"
	"thingfabric.dev/go-fabric/cluster/spec/specjson"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// clusterKit is one typed cluster package of go-fabric
// (cluster/spec/<cluster>, imported as <cluster>def) as the bridge half
// drives it: a patch decoded into its Patch, a Declare built from it, its
// typed Server's Set and Get. kits (clusters_gen.go, generated
// by internal/gen) holds one per cluster.
type clusterKit interface {
	// cluster is the snapshot's cluster.
	cluster() *schema.Cluster
	// err is why the package does not fit the kit's reading of it; nil
	// when it does.
	err() error
	// decodePatch decodes a patch object into the package's Patch; path
	// names the object in an error.
	decodePatch(raw json.RawMessage, path string) (any, error)
	// attribute resolves a patch key to the attribute it names.
	attribute(key string) (datatype.AttributeID, bool)
	// declare is the package's Declare: the patch as its Initial, the
	// feature selection, and the host's hooks.
	declare(patch any, features uint32, h *hooks) (device.Declaration, error)
	// set applies a patch through the typed server's Set, the typed
	// server of d's cluster.
	set(ctx context.Context, d *device.Device, patch any) error
	// state is the typed server's state in wire form: served attributes
	// by property name; an attribute that does not encode is null there
	// and named in the error.
	state(ctx context.Context, d *device.Device) (map[string]any, error)
	// hasFeatures reports whether the Declare takes a feature selection.
	hasFeatures() bool
	// handles reports whether the Declare has a handler field for the
	// command.
	handles(cmd datatype.CommandID) bool
	// responseDecoder decodes a host's response to the handled command
	// cmd into a value of its own, a pointer to the handler's response
	// type ([decodeResponse]); nil for a command not handled.
	responseDecoder(cmd datatype.CommandID) func(json.RawMessage) (any, error)
	// patchAttributes are the attribute ids the Patch sets, ascending.
	patchAttributes() []datatype.AttributeID
}

// typedServer is the method set of a generated <cluster>def.Server the
// kit uses. Changes are followed through device.Device.OnChangedAsync,
// on the device's own goroutine, not through the typed OnChanged, which
// runs inline in the server's change.
type typedServer[P, S any] interface {
	Set(ctx context.Context, p P) error
	Get(ctx context.Context) S
}

// kit is the [clusterKit] of one package: P its Patch, S its State, D its
// Declare, T its *Server. The layout of P, S and D is read once, by
// reflection: the attribute each Patch field sets (from the Patch's own
// AttributeValues), the State field of the same name, and the Declare's
// Initial, Features, OnWrite and Handle<Command> fields.
type kit[P, S any, D device.Declaration, T typedServer[P, S]] struct {
	cl *schema.Cluster
	// typed is the generated device.ServerOf[<cluster>def.Server]: a
	// typed server comes from its device only.
	typed func(*device.Device) (T, error)
	bad   error

	patchField map[datatype.AttributeID]int    // attribute → Patch field index
	stateField map[datatype.AttributeID]int    // attribute → State field index
	byKey      map[string]datatype.AttributeID // lower-cased Go field and property name → attribute
	attrs      []datatype.AttributeID

	initialField  int
	featuresField int // -1 when the Declare takes no selection
	onWriteField  int // -1 when it takes no veto
	handlers      map[datatype.CommandID]int
}

func newKit[P, S any, D device.Declaration, T typedServer[P, S]](name string, typed func(*device.Device) (T, error)) clusterKit {
	k := &kit[P, S, D, T]{
		typed: typed, patchField: map[datatype.AttributeID]int{}, stateField: map[datatype.AttributeID]int{}, byKey: map[string]datatype.AttributeID{},
		initialField: -1, featuresField: -1, onWriteField: -1, handlers: map[datatype.CommandID]int{},
	}
	k.cl = schema.ClusterByName(name)
	if k.cl == nil {
		k.bad = fmt.Errorf("cluster %s is not in the snapshot", name)
		return k
	}
	if !registered(datatype.ClusterID(k.cl.ID)) {
		k.bad = fmt.Errorf("cluster %s has no registered definition", name)
		return k
	}
	k.bad = k.read()
	return k
}

func (k *kit[P, S, D, T]) read() error {
	type valuer interface {
		AttributeValues() map[datatype.AttributeID]any
	}
	pt := reflect.TypeFor[P]()
	for i := range pt.NumField() {
		f := pt.Field(i)
		if f.Type.Kind() != reflect.Pointer {
			return fmt.Errorf("%s: Patch field %s is not a pointer", k.cl.Name, f.Name)
		}
		var p P
		reflect.ValueOf(&p).Elem().Field(i).Set(reflect.New(f.Type.Elem()))
		v, ok := any(p).(valuer)
		if !ok {
			return fmt.Errorf("%s: Patch has no AttributeValues", k.cl.Name)
		}
		vals := v.AttributeValues()
		if len(vals) != 1 {
			return fmt.Errorf("%s: Patch field %s sets %d attributes", k.cl.Name, f.Name, len(vals))
		}
		for id := range vals {
			k.patchField[id] = i
			k.attrs = append(k.attrs, id)
			k.byKey[strings.ToLower(f.Name)] = id
			if a := k.cl.Attribute(uint32(id)); a != nil {
				k.byKey[strings.ToLower(a.Property)] = id
			}
			sf, ok := reflect.TypeFor[S]().FieldByName(f.Name)
			if !ok || len(sf.Index) != 1 {
				return fmt.Errorf("%s: State has no field %s", k.cl.Name, f.Name)
			}
			k.stateField[id] = sf.Index[0]
		}
	}
	slices.Sort(k.attrs)
	dt := reflect.TypeFor[D]()
	for i := range dt.NumField() {
		f := dt.Field(i)
		switch {
		case f.Name == "Initial" && f.Type == pt:
			k.initialField = i
		case f.Name == "Features" && f.Type.Kind() == reflect.Uint32:
			k.featuresField = i
		case f.Name == "OnWrite" && f.Type == reflect.TypeFor[func(context.Context, S, datatype.AttributeID) error]():
			k.onWriteField = i
		case strings.HasPrefix(f.Name, "Handle") && f.Type.Kind() == reflect.Func:
			ft := f.Type
			if ft.NumIn() != 2 || ft.NumOut() != 2 || ft.Out(1) != reflect.TypeFor[error]() {
				return fmt.Errorf("%s: %s is not func(ctx, req) (resp, error)", k.cl.Name, f.Name)
			}
			// A handler of a command the snapshot does not state as a
			// request of this cluster (one its conformance disallows,
			// MicrowaveOvenMode's ChangeToMode) is not offered.
			if cmd := commandNamed(k.cl, strings.TrimPrefix(f.Name, "Handle")); cmd != nil {
				k.handlers[datatype.CommandID(cmd.ID)] = i
			}
		}
	}
	if k.initialField < 0 {
		return fmt.Errorf("%s: Declare has no Initial", k.cl.Name)
	}
	return nil
}

// commandNamed is the request command whose name, as a Go identifier,
// is goName.
func commandNamed(cl *schema.Cluster, goName string) *schema.Command {
	for i := range cl.Commands {
		c := &cl.Commands[i]
		if c.Request && strings.EqualFold(identifier(c.Name), goName) {
			return c
		}
	}
	return nil
}

func identifier(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, name)
}

func (k *kit[P, S, D, T]) cluster() *schema.Cluster                { return k.cl }
func (k *kit[P, S, D, T]) err() error                              { return k.bad }
func (k *kit[P, S, D, T]) hasFeatures() bool                       { return k.featuresField >= 0 }
func (k *kit[P, S, D, T]) patchAttributes() []datatype.AttributeID { return k.attrs }

func (k *kit[P, S, D, T]) handles(cmd datatype.CommandID) bool {
	_, ok := k.handlers[cmd]
	return ok
}

// attribute resolves a patch key: a property name or the Go field name,
// without regard to case.
func (k *kit[P, S, D, T]) attribute(key string) (datatype.AttributeID, bool) {
	id, ok := k.byKey[strings.ToLower(key)]
	return id, ok
}

func (k *kit[P, S, D, T]) decodePatch(raw json.RawMessage, path string) (any, error) {
	var p P
	if t := bytes.TrimSpace(raw); len(t) == 0 || string(t) == "null" {
		return p, nil
	}
	if err := uniqueKeys(raw, path); err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%s: a patch is an object of attributes by name", path)
	}
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pv := reflect.ValueOf(&p).Elem()
	seen := map[datatype.AttributeID]string{}
	for _, key := range keys {
		at := path + "." + key
		id, ok := k.attribute(key)
		if !ok {
			return nil, fmt.Errorf("%s: the %s cluster has no attribute %q", at, k.cl.Name, key)
		}
		if prev, dup := seen[id]; dup {
			return nil, fmt.Errorf("%s: the attribute is also given as %q", at, prev)
		}
		seen[id] = key
		val := bytes.TrimSpace(m[key])
		f := pv.Field(k.patchField[id])
		// A nullable attribute's Patch field is a *spec.Nullable[T]; the
		// codec decodes a JSON null into it as spec.NullOf.
		if string(val) == "null" {
			if _, ok := nullableValue(f.Type().Elem()); !ok {
				return nil, fmt.Errorf("%s: the attribute is not nullable", at)
			}
		}
		v, err := k.decodeAttribute(id, val, f.Type().Elem())
		if err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		ptr := reflect.New(f.Type().Elem())
		ptr.Elem().Set(v)
		f.Set(ptr)
	}
	return p, nil
}

// decodeAttribute decodes one attribute's JSON value, not null, into t,
// the Patch field's element type, through go-fabric's codec
// (cluster/spec/specjson, go-fabric#664; by the attribute's ids,
// UnmarshalAttribute, go-fabric#674): the definition's field decides
// names, nullable and optional members, and a member the model does not
// name is refused.
func (k *kit[P, S, D, T]) decodeAttribute(id datatype.AttributeID, val []byte, t reflect.Type) (reflect.Value, error) {
	out := reflect.New(t)
	if err := specjson.UnmarshalAttribute(datatype.ClusterID(k.cl.ID), id, val, out.Interface()); err != nil {
		if errors.Is(err, specjson.ErrUnknown) {
			return reflect.Value{}, fmt.Errorf("the attribute 0x%04X has no definition", id)
		}
		return reflect.Value{}, &valueError{codecError(err)}
	}
	return out.Elem(), nil
}

// registered reports whether go-fabric's codec knows the cluster: its
// generated package is linked and registered its definition. specjson
// looks the cluster up before the command, so a request id no cluster
// defines misses with KindCluster only for a cluster it does not know.
func registered(cluster datatype.ClusterID) bool {
	_, _, err := specjson.CommandFields(cluster, ^datatype.CommandID(0))
	var u *specjson.UnknownError
	return !errors.As(err, &u) || u.Kind != specjson.KindCluster
}

// codecError words a codec failure without its package prefixes.
func codecError(err error) string {
	msg := err.Error()
	for _, p := range []string{"specjson: value does not fit its field\n", "specjson: ", "spec: ", "json: "} {
		msg = strings.TrimPrefix(msg, p)
	}
	return msg
}

// decodeError words a decoding failure without encoding/json's "json:"
// prefix and with the Go type in the protocol's terms.
func decodeError(err error) string {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		if te.Field != "" {
			return fmt.Sprintf("member %s: %s is not a valid %s", te.Field, te.Value, kindName(te.Type))
		}
		return fmt.Sprintf("%s is not a valid %s", te.Value, kindName(te.Type))
	}
	return strings.TrimPrefix(err.Error(), "json: ")
}

func kindName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Bool:
		return "boolean"
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return fmt.Sprintf("unsigned %d-bit integer", t.Bits())
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return fmt.Sprintf("signed %d-bit integer", t.Bits())
	case reflect.Float32, reflect.Float64:
		return "number"
	case reflect.String:
		return "string"
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return "base64 string"
		}
		return "list"
	case reflect.Struct:
		return "object"
	default:
		return t.String()
	}
}

func (k *kit[P, S, D, T]) declare(patch any, features uint32, h *hooks) (device.Declaration, error) {
	p, ok := patch.(P)
	if !ok {
		return nil, fmt.Errorf("%s: the patch is a %T", k.cl.Name, patch)
	}
	var d D
	dv := reflect.ValueOf(&d).Elem()
	dv.Field(k.initialField).Set(reflect.ValueOf(p))
	if features != 0 {
		if k.featuresField < 0 {
			return nil, fmt.Errorf("the %s cluster takes no feature selection", k.cl.Name)
		}
		dv.Field(k.featuresField).SetUint(uint64(features))
	}
	if h == nil {
		return d, nil
	}
	if h.writes {
		if k.onWriteField < 0 {
			return nil, fmt.Errorf("the %s cluster takes no write veto", k.cl.Name)
		}
		veto := func(ctx context.Context, next S, attrID datatype.AttributeID) error {
			v, err := k.attributeValue(next, attrID)
			if err != nil {
				h.s.encodeFailed(h.device, h.cluster, err)
			}
			return h.write(ctx, attrID, v)
		}
		dv.Field(k.onWriteField).Set(reflect.ValueOf(veto))
	}
	lock, isLock := any(&d).(*doorlockdef.Declare)
	if isLock {
		h.operate(lock)
	}
	for _, cmd := range h.commands {
		if isLock && slices.Contains(lockOperations, cmd) {
			continue
		}
		idx, ok := k.handlers[cmd]
		if !ok {
			return nil, fmt.Errorf("the %s cluster has no host handler for command 0x%02X", k.cl.Name, cmd)
		}
		ft := dv.Field(idx).Type()
		respType := ft.Out(0)
		reqField, _ := k.commandFields(cmd)
		decode := k.responseDecoder(cmd)
		fn := reflect.MakeFunc(ft, func(args []reflect.Value) []reflect.Value {
			ctx, _ := args[0].Interface().(context.Context)
			wf, err := wireFields(reqField, args[1].Interface())
			if err != nil {
				h.s.encodeFailed(h.device, h.cluster, err)
			}
			resp, err := h.command(ctx, cmd, wf, decode)
			out := []reflect.Value{reflect.Zero(respType), reflect.Zero(reflect.TypeFor[error]())}
			if err != nil {
				out[1] = reflect.ValueOf(&err).Elem()
			} else if resp != nil {
				out[0] = reflect.ValueOf(resp).Elem()
			}
			return out
		})
		dv.Field(idx).Set(fn)
	}
	return d, nil
}

func (k *kit[P, S, D, T]) responseDecoder(cmd datatype.CommandID) func(json.RawMessage) (any, error) {
	idx, ok := k.handlers[cmd]
	if !ok {
		return nil
	}
	respType := reflect.TypeFor[D]().Field(idx).Type.Out(0)
	_, respField := k.commandFields(cmd)
	// Each result is decoded into a value of its own: a refused one
	// leaves nothing behind for the next.
	return func(raw json.RawMessage) (any, error) {
		v := reflect.New(respType)
		if err := decodeResponse(respField, raw, v.Interface()); err != nil {
			return nil, err
		}
		return v.Interface(), nil
	}
}

// commandFields are the codec's fields of request cmd's payload and of
// its response's; the response's is nil for a command answered with a
// status only.
func (k *kit[P, S, D, T]) commandFields(cmd datatype.CommandID) (req, resp *spec.Field) {
	req, resp, err := specjson.CommandFields(datatype.ClusterID(k.cl.ID), cmd)
	if err != nil && req == nil {
		return nil, nil
	}
	return req, resp
}

// decodeResponse decodes a host's command response into dst, the
// command's response type, through go-fabric's codec (specjson, the
// response command's field f): members by camelCase or model name without
// regard to case, null a nullable member's null, an unknown member
// refused. A command answered with a status only (f nil, dst a
// *struct{}) takes an empty object or none. An absent response of a
// command with a response is read as {}: refused while a member is
// mandatory, as specjson refuses a mandatory member left out. A response is
// untrusted /bridge input like a declaration or a patch, read by the same
// rules first (uniqueKeys): a member given twice and a document nested deeper
// than MaxNesting are refused.
func decodeResponse(f *spec.Field, raw json.RawMessage, dst any) error {
	if t := bytes.TrimSpace(raw); len(t) == 0 || string(t) == "null" {
		if f == nil {
			return nil
		}
		raw = json.RawMessage(`{}`)
	}
	if err := uniqueKeys(raw, "response"); err != nil {
		return err
	}
	if d, ok := dst.(specjson.Decodable); ok && f != nil {
		if err := specjson.Unmarshal(f, raw, d); err != nil {
			return fmt.Errorf("response: %w", &valueError{codecError(err)})
		}
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("response: %s", decodeError(err))
	}
	return nil
}

func (k *kit[P, S, D, T]) set(ctx context.Context, d *device.Device, patch any) error {
	p, ok := patch.(P)
	if !ok {
		return fmt.Errorf("%s: the patch is a %T", k.cl.Name, patch)
	}
	t, err := k.typed(d)
	if err != nil {
		return err
	}
	return t.Set(ctx, p)
}

func (k *kit[P, S, D, T]) state(ctx context.Context, d *device.Device) (map[string]any, error) {
	t, err := k.typed(d)
	if err != nil {
		return nil, err
	}
	return k.wireState(t.Get(ctx), served(d.Server(datatype.ClusterID(k.cl.ID))))
}

// served is the attributes srv serves, as its description lists them
// (contract.ClusterDescription.Attributes); nil when it lists none.
func served(srv contract.ClusterServer) map[datatype.AttributeID]bool {
	ids := srv.MatterDescribe().Attributes
	if len(ids) == 0 {
		return nil
	}
	m := make(map[datatype.AttributeID]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

// wireState is a State in wire form: each attribute the server serves
// (every one when only is nil), by property name.
func (k *kit[P, S, D, T]) wireState(st S, only map[datatype.AttributeID]bool) (map[string]any, error) {
	out := make(map[string]any, len(k.attrs))
	var errs []error
	for _, id := range k.attrs {
		if only != nil && !only[id] {
			continue
		}
		a := k.cl.Attribute(uint32(id))
		if a == nil {
			continue
		}
		v, err := k.attributeValue(st, id)
		if err != nil {
			errs = append(errs, err)
		}
		out[a.Property] = v
	}
	return out, errors.Join(errs...)
}

// attributeValue is one attribute of a State in wire form; nil and an
// error naming the attribute when it does not encode. The value goes
// through the Patch's AttributeValues, and node.AttributeValue.JSON
// takes it in the stored form the node serves and renders it by the
// attribute's definition — the form of go-fabric's codec (specjson): a nullable null
// null, an absent optional member left out.
func (k *kit[P, S, D, T]) attributeValue(st S, id datatype.AttributeID) (any, error) {
	type valuer interface {
		AttributeValues() map[datatype.AttributeID]any
	}
	idx, ok := k.stateField[id]
	if !ok {
		return nil, nil
	}
	sv := reflect.ValueOf(st).Field(idx)
	var p P
	pf := reflect.ValueOf(&p).Elem().Field(k.patchField[id])
	if x, ok := nullableValue(pf.Type().Elem()); ok {
		// A State holds a nullable attribute behind a pointer, nil the
		// null; its Patch field is a *spec.Nullable[T]
		// (spec.NullableOf).
		n := reflect.New(pf.Type().Elem())
		switch {
		case sv.Kind() == reflect.Pointer && sv.Type().Elem() == x:
			if sv.IsNil() {
				n.Elem().FieldByName("Null").SetBool(true)
			} else {
				n.Elem().FieldByName("Value").Set(sv.Elem())
			}
		case sv.Type() == x:
			n.Elem().FieldByName("Value").Set(sv)
		default:
			return nil, fmt.Errorf("attribute 0x%04X: a State %s does not fill a %s", id, sv.Type(), pf.Type().Elem())
		}
		pf.Set(n)
	} else if sv.Type() == pf.Type() {
		pf.Set(sv)
	} else {
		ptr := reflect.New(sv.Type())
		ptr.Elem().Set(sv)
		pf.Set(ptr)
	}
	vals, _ := any(p).(valuer)
	v := vals.AttributeValues()[id]
	raw, err := node.AttributeValue{Cluster: datatype.ClusterID(k.cl.ID), Attribute: id, Value: v}.JSON()
	if err == nil && !json.Valid(raw) {
		err = errors.New("not valid JSON")
	}
	if err != nil {
		name := fmt.Sprintf("0x%04X", id)
		if a := k.cl.Attribute(uint32(id)); a != nil {
			name = a.Property
		}
		return nil, fmt.Errorf("attribute %s: %w", name, err)
	}
	return raw, nil
}

// wireFields is a command request in wire form, through go-fabric's
// codec (specjson) with the command's field f: its fields by property
// name; nil and an error when it does not encode.
func wireFields(f *spec.Field, req any) (any, error) {
	e, ok := req.(spec.Encodable)
	if !ok {
		return nil, fmt.Errorf("command fields: a %T is not a generated payload", req)
	}
	raw, err := specjson.Marshal(f, e)
	if err != nil {
		return nil, fmt.Errorf("command fields: %s", codecError(err))
	}
	return raw, nil
}

// kitByName is the kit of a cluster name, without regard to case.
func kitByName(name string) (clusterKit, error) {
	cl := schema.ClusterByName(name)
	if cl == nil {
		return nil, fmt.Errorf("no cluster %q", name)
	}
	if cl.Custom {
		return nil, fmt.Errorf("the %s cluster is outside the Matter model and cannot be declared", cl.Name)
	}
	k, ok := kits[datatype.ClusterID(cl.ID)]
	if !ok {
		return nil, fmt.Errorf("the %s cluster has no typed package in go-fabric and cannot be declared", cl.Name)
	}
	if err := k.err(); err != nil {
		return nil, err
	}
	return k, nil
}

// nullableType is the generic type spec.Nullable, by package and name.
var nullableType = reflect.TypeFor[spec.Nullable[bool]]()

// nullableValue reports whether t is a spec.Nullable[X], the form of a
// nullable attribute's Patch field, and X.
func nullableValue(t reflect.Type) (reflect.Type, bool) {
	if t.Kind() != reflect.Struct || t.PkgPath() != nullableType.PkgPath() || !strings.HasPrefix(t.Name(), "Nullable[") {
		return nil, false
	}
	f, ok := t.FieldByName("Value")
	if !ok {
		return nil, false
	}
	return f.Type, true
}
