// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-fabric-server/protocol"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// bridged is one declared device.
type bridged struct {
	key      string
	typeName string
	dev      *device.Device
	// canon is the device's declaration in canonical JSON (canonDevice):
	// a declare that states the same leaves the device as it is.
	canon string
	// stated are the clusters the declaration names, by id; name and
	// statesReachable its other values, empty and nil when it names none.
	stated          map[datatype.ClusterID]statedCluster
	name            string
	statesReachable *bool
	// refused is why no device was built from the declaration; only key is set
	// beside it.
	refused error
	// withheld is set when the node's specification level does not know
	// the device's type or a cluster it mandates (device.New returned the
	// device with it): the device serves nothing, the node records it.
	withheld *surface.WithheldError
	unsub    []func()
	// records are the lock's stored users, codes and schedules, nil for a
	// device without a lock; rebuild builds the device from its declaration
	// again, until it is handed over (handOver).
	records *lockRecords
	rebuild func(ctx context.Context) (*bridged, error)

	// wiped is set once no lock records are left under the key of a device
	// that is no lock (wipeUnlocked); declMu guards it.
	wiped bool

	// replaces is set when prev did not take the values b states.
	replaces bool

	// setMu serialises the sets of the device, whose sizes it guards, and
	// guards reachable, what the client stated last, and away, set while no
	// client speaks for the device (setAway);
	// stateBytes is the sizes' total, guarded by the server's lock.
	setMu      sync.Mutex
	reachable  bool
	away       bool
	sizes      stateSizes
	stateBytes int
}

// states reports whether b declares what prev, the device served under its
// key, already is. A lock served without its stored records is not what its
// declaration says once they load again, nor is a device that did not take its
// values again (restate).
func (b *bridged) states(prev *bridged) bool {
	loads := prev.records.unusable() && !b.records.unusable()
	return !b.replaces && !loads && b.canon == prev.canon
}

func (b *bridged) release() {
	for _, u := range b.unsub {
		u()
	}
	b.unsub = nil
}

// The declaration document: names, not ids.
type declDevice struct {
	Key       string                     `json:"key"`
	Type      string                     `json:"type"`
	Name      string                     `json:"name"`
	Vendor    string                     `json:"vendor"`
	DeviceKey string                     `json:"device_key"`
	Reachable *bool                      `json:"reachable"`
	Clusters  map[string]json.RawMessage `json:"clusters"`
}

// canonDevice is what a declaration declares, in one form: names
// resolved to the snapshot's, clusters by id, each initial patch as its
// decoded Patch, features as their bits, handled commands by id. The
// order of the document's members and the case of its names do not
// change it.
type canonDevice struct {
	Key       string         `json:"key"`
	Type      string         `json:"type"`
	Name      string         `json:"name"`
	Vendor    string         `json:"vendor"`
	DeviceKey string         `json:"device_key"`
	Reachable *bool          `json:"reachable"`
	Clusters  []canonCluster `json:"clusters"`
}

type canonCluster struct {
	ID             datatype.ClusterID   `json:"id"`
	Initial        any                  `json:"initial"`
	Features       uint32               `json:"features"`
	HandleWrites   bool                 `json:"handle_writes"`
	HandleCommands []datatype.CommandID `json:"handle_commands"`
}

type declCluster struct {
	Initial        json.RawMessage `json:"initial"`
	Features       []string        `json:"features"`
	HandleWrites   bool            `json:"handle_writes"`
	HandleCommands []string        `json:"handle_commands"`
}

// strict decodes raw into dst, an unknown key refused, the error naming
// path.
func strict(raw json.RawMessage, path string, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%s: %s", path, decodeError(err))
	}
	if protocol.End(dec) != nil {
		return fmt.Errorf("%s: data after the object", path)
	}
	return nil
}

// The caps of a declaration. A key is stored with its endpoint number in
// the node's store until forget, so neither the device count nor a key's
// length is left to the 16 MiB frame. MaxDeclaredDevices sits far above a
// large home (a Home Assistant install of a few thousand entities) and
// below the endpoint space a node has to give (16-bit endpoint numbers,
// with composite devices taking several); MaxKeyBytes takes a Home
// Assistant entity id (at most 255 characters), a UUID or a topic path.
//
// What the cap costs (#109): a declaration runs in one go-fabric batch
// (node.Aggregator.Batch), all under declMu, so the host's set and host calls
// wait for it. Up to go-fabric v0.33.0 its cost grew quadratically with the
// device count (8192 devices about 8 minutes); v0.34.0 indexes the served keys
// per batch (go-fabric#694). Measured through /bridge at v0.34.0: 1024 devices
// about 1.2 s, 2048 about 3 s, 8192 about 16 s. TestDeclarationScales holds
// the growth.
const (
	MaxDeclaredDevices = 8192
	MaxKeyBytes        = 256
)

// decodeDeclaration decodes a declare's args into devices built by the
// kit, nothing applied yet. A document whose devices cannot be told apart is
// an error naming the path: no JSON, a member given twice, a device without a
// key of its own. What is wrong with one device is that device's refusal
// (bridged.refused) and leaves the others: its path, a name the model does not
// have, the kit's message (device.New), or the node's surface policies with how
// the operator lifts them (surfaceHint). A device the specification level
// withholds is no refusal: it is kept, marked withheld (buildDevice).
func (s *Server) decodeDeclaration(ctx context.Context, raw json.RawMessage) ([]*bridged, error) {
	var doc struct {
		Devices json.RawMessage `json:"devices"`
	}
	if err := uniqueKeys(raw, "declare"); err != nil {
		return nil, err
	}
	if err := strict(raw, "declare", &doc); err != nil {
		return nil, err
	}
	devices, err := declaredDevices(doc.Devices)
	if err != nil {
		return nil, fmt.Errorf("declare: %w", err)
	}
	out := make([]*bridged, 0, len(devices))
	keys := map[string]int{}
	for i, rawDev := range devices {
		path := fmt.Sprintf("devices[%d]", i)
		key, err := deviceKey(rawDev, path)
		if err != nil {
			return nil, err
		}
		if j, dup := keys[key]; dup {
			return nil, fmt.Errorf("%s.key: %q is also the key of devices[%d]", path, key, j)
		}
		keys[key] = i
	}
	for i, rawDev := range devices {
		path := fmt.Sprintf("devices[%d]", i)
		b, err := s.buildDevice(ctx, rawDev, path)
		if err != nil {
			key, _ := deviceKey(rawDev, path)
			b = &bridged{key: key, refused: err}
		}
		out = append(out, b)
	}
	return out, nil
}

// deviceKey is the key of one device of a declaration, whatever else is in it.
func deviceKey(raw json.RawMessage, path string) (string, error) {
	var d struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return "", fmt.Errorf("%s: %s", path, decodeError(err))
	}
	if d.Key == "" {
		return "", fmt.Errorf("%s.key: a device needs its stable key", path)
	}
	if len(d.Key) > MaxKeyBytes {
		return "", fmt.Errorf("%s.key: %d bytes, at most %d", path, len(d.Key), MaxKeyBytes)
	}
	return d.Key, nil
}

// declaredDevices splits the document's devices, counting before it keeps
// one: a list past the cap costs no more than its text.
func declaredDevices(raw json.RawMessage) ([]json.RawMessage, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, errors.New("devices is required (an empty list removes every device)")
	}
	if raw[0] != '[' {
		return nil, errors.New("member devices: not a valid list")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("member devices: %s", decodeError(err))
	}
	devices := []json.RawMessage{}
	n := 0
	for ; dec.More(); n++ {
		var dev json.RawMessage
		if err := dec.Decode(&dev); err != nil {
			return nil, fmt.Errorf("member devices: %s", decodeError(err))
		}
		if n < MaxDeclaredDevices {
			devices = append(devices, dev)
		}
	}
	if n > MaxDeclaredDevices {
		return nil, fmt.Errorf("%d devices, at most %d per declaration", n, MaxDeclaredDevices)
	}
	return devices, nil
}

// buildDevice builds the device declared by raw, whose key deviceKey accepted.
func (s *Server) buildDevice(ctx context.Context, raw json.RawMessage, path string) (*bridged, error) {
	var d declDevice
	if err := strict(raw, path, &d); err != nil {
		return nil, err
	}
	if len(d.DeviceKey) > MaxKeyBytes {
		return nil, fmt.Errorf("%s.device_key: %d bytes, at most %d", path, len(d.DeviceKey), MaxKeyBytes)
	}
	if err := nameTooLong(path+".name", d.Name); err != nil {
		return nil, err
	}
	dt := schema.DeviceTypeByName(d.Type)
	if dt == nil {
		return nil, fmt.Errorf("%s.type: no device type %q", path, d.Type)
	}
	typ, ok := device.Lookup(s.matter, datatype.DeviceTypeID(dt.ID))
	if !ok {
		return nil, fmt.Errorf("%s.type: go-fabric's device kit does not build %s devices", path, dt.Name)
	}
	names := make([]string, 0, len(d.Clusters))
	for name := range d.Clusters {
		names = append(names, name)
	}
	sort.Strings(names)
	b := &bridged{key: d.Key, typeName: dt.Name, stated: map[datatype.ClusterID]statedCluster{}, name: d.Name, statesReachable: d.Reachable, reachable: true, sizes: stateSizes{}}
	canon := canonDevice{
		Key: d.Key, Type: dt.Name, Name: d.Name, Vendor: d.Vendor,
		DeviceKey: d.DeviceKey, Reachable: d.Reachable,
	}
	var decls []device.Declaration
	for _, name := range names {
		at := path + ".clusters." + name
		k, err := s.kits.byName(name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		cl := k.cluster()
		if _, twice := b.stated[datatype.ClusterID(cl.ID)]; twice {
			return nil, fmt.Errorf("%s: the %s cluster is declared twice", at, cl.Name)
		}
		decl, cc, sizes, err := s.clusterDeclaration(k, d.Clusters[name], at, d.Key)
		if err != nil {
			return nil, err
		}
		b.stated[cc.ID] = statedCluster{cc, sizes}
		b.sizes.store(cc.ID, sizes)
		decls = append(decls, decl)
		canon.Clusters = append(canon.Clusters, cc)
	}
	if b.stateBytes = b.sizes.total(); b.stateBytes > MaxDeviceStateBytes {
		return nil, fmt.Errorf("%s: the declared state is %d bytes, at most %d per device", path, b.stateBytes, MaxDeviceStateBytes)
	}
	sort.Slice(canon.Clusters, func(i, j int) bool { return canon.Clusters[i].ID < canon.Clusters[j].ID })
	opts := device.Options{
		StableKey: device.StringKey(d.Key), Name: d.Name, Vendor: d.Vendor,
		Surface: s.opts.Surface,
	}
	// device_key groups the declarations that are one physical device
	// (go-fabric's device.Options.DeviceKey, opaque, never served): their
	// endpoints share one ConfigurationVersion raise. Without one the
	// device is its own.
	if d.DeviceKey != "" {
		opts.DeviceKey = device.KeyOf(d.DeviceKey)
	}
	if b.records = s.keepLock(d.Key, decls); b.records != nil {
		b.rebuild = func(ctx context.Context) (*bridged, error) { return s.buildDevice(ctx, raw, path) }
	}
	dev, err := newDevice(ctx, typ, opts, decls, b.records)
	// A device the specification level withholds runs on: device.New
	// returns it with its *surface.WithheldError, it serves nothing and
	// node.Aggregator.Add records it (go-fabric ADR 0030: an operator's
	// choice of a level stops no node). Mirrors go-fabric's reference
	// daemon, examples/reference-bridge/surface.go withheldOr.
	var w *surface.WithheldError
	switch {
	case err == nil:
	case errors.Is(err, surface.ErrWithheld) && dev != nil && errors.As(err, &w):
		b.withheld = w
	default:
		if hint := s.surfaceHint(err); hint != "" {
			return nil, fmt.Errorf("%s (%s): %w%s", path, d.Key, err, hint)
		}
		return nil, fmt.Errorf("%s (%s): %w", path, d.Key, &valueError{err.Error()})
	}
	if d.Reachable != nil {
		if err := dev.SetReachable(ctx, *d.Reachable); err != nil {
			return nil, fmt.Errorf("%s (%s).reachable: %w", path, d.Key, err)
		}
		b.reachable = *d.Reachable
	}
	if b.withheld == nil {
		if err := bindLock(ctx, dev, decls); err != nil {
			return nil, fmt.Errorf("%s (%s): %w", path, d.Key, err)
		}
	}
	b.dev = dev
	text, err := json.Marshal(canon)
	if err != nil {
		return nil, err
	}
	b.canon = string(text)
	s.follow(b)
	return b, nil
}

// clusterDeclaration is one cluster's Declare: its initial patch through
// the package's typed Patch, the features by name, the host's hooks;
// the cluster's canonical form; and the counted size of its attributes.
func (s *Server) clusterDeclaration(k clusterKit, raw json.RawMessage, path, key string) (device.Declaration, canonCluster, map[datatype.AttributeID]int, error) {
	cl := k.cluster()
	var c declCluster
	if err := strict(raw, path, &c); err != nil {
		return nil, canonCluster{}, nil, err
	}
	patch, err := k.decodePatch(c.Initial, path+".initial")
	if err != nil {
		return nil, canonCluster{}, nil, err
	}
	var features uint32
	for i, name := range c.Features {
		bit, ok := featureBit(cl, name)
		if !ok {
			return nil, canonCluster{}, nil, fmt.Errorf("%s.features[%d]: the %s cluster has no feature %q", path, i, cl.Name, name)
		}
		features |= 1 << bit
	}
	if features != 0 && !k.hasFeatures() {
		return nil, canonCluster{}, nil, fmt.Errorf("%s.features: the %s cluster takes no feature selection", path, cl.Name)
	}
	var h *hooks
	if c.HandleWrites || len(c.HandleCommands) > 0 {
		h = &hooks{s: s, device: key, cluster: cl.Name, writes: c.HandleWrites}
		for i, name := range c.HandleCommands {
			cmd := cl.CommandByName(name)
			if cmd == nil {
				return nil, canonCluster{}, nil, fmt.Errorf("%s.handle_commands[%d]: the %s cluster has no command %q", path, i, cl.Name, name)
			}
			if !k.handles(datatype.CommandID(cmd.ID)) {
				return nil, canonCluster{}, nil, fmt.Errorf("%s.handle_commands[%d]: go-fabric's %s server takes no host handler for %s", path, i, cl.Name, cmd.Name)
			}
			// A name given twice hooks the command once.
			if id := datatype.CommandID(cmd.ID); !slices.Contains(h.commands, id) {
				h.commands = append(h.commands, id)
			}
		}
	}
	decl, err := k.declare(patch, features, h)
	if err != nil {
		return nil, canonCluster{}, nil, fmt.Errorf("%s: %w", path, err)
	}
	cc := canonCluster{ID: datatype.ClusterID(cl.ID), Initial: patch, Features: features, HandleWrites: c.HandleWrites}
	if h != nil {
		cc.HandleCommands = slices.Sorted(slices.Values(h.commands))
	}
	return decl, cc, patchSizes(k, c.Initial), nil
}

// featureBit resolves a feature by its title (Lighting) or its code (LT),
// without regard to case.
func featureBit(cl *schema.Cluster, name string) (int, bool) {
	for _, f := range cl.Features {
		if strings.EqualFold(f.Title, name) || strings.EqualFold(f.Name, name) {
			return f.Bit, true
		}
	}
	return 0, false
}

// MaxNesting caps how deep a declaration and a patch nest, the outer
// object being level 1. A declaration's deepest member is a cluster
// value inside initial (devices, a device, clusters, a cluster, initial,
// the attribute, then the value's own lists and structs), and no cluster
// value of the snapshot nests beyond a handful of levels; the cap stops a
// document of thousands of levels at the door, before any decoder walks it.
const MaxNesting = 32

// pathKeyBytes bounds a member name quoted in a refusal's path.
const pathKeyBytes = 64

// uniqueKeys refuses a JSON document in which an object gives a member
// twice, naming the object's path under path: encoding/json takes the
// last one silently, while a declaration and a patch are read strictly.
// Two names that differ only in case are the same member (foldKey): every
// reader of the half matches names without regard to case, encoding/json
// as well. It also refuses a document nested deeper than MaxNesting. A
// document that is not JSON passes; its decoder reports that.
//
// The walk is linear in the document: one frame per open object or array
// on an explicit stack, each holding its member set and the member or
// index being read, and a path is built only for a refusal. A walk that
// built each level's path as it went held every level's path at once,
// quadratic in the depth. It ends at the first token error: a decoder does not
// move past a syntax error, so going on would read the same bad byte for ever.
func uniqueKeys(raw json.RawMessage, path string) error {
	type frame struct {
		object  bool
		wantKey bool // an object expecting a member name or its end
		seen    map[string]struct{}
		key     string // the member whose value is being read
		index   int    // the element being read, -1 before the first
	}
	var stack []frame
	// at is the path of the value the frames below n are reading.
	at := func(n int) string {
		var b strings.Builder
		b.WriteString(path)
		for _, f := range stack[:n] {
			if f.object {
				b.WriteString("." + protocol.Clip(f.key, pathKeyBytes))
			} else {
				b.WriteString("[" + strconv.Itoa(f.index) + "]")
			}
		}
		return b.String()
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	// A token error ends the walk: not JSON is the decoder's to report.
	for tok, err := dec.Token(); err == nil; tok, err = dec.Token() {
		if n := len(stack); n > 0 {
			top := &stack[n-1]
			switch {
			case top.wantKey:
				if tok == json.Delim('}') {
					stack = stack[:n-1]
					break
				}
				key, _ := tok.(string)
				folded := foldKey(key)
				if _, dup := top.seen[folded]; dup {
					return fmt.Errorf("%s: member %q is given twice", at(n-1), protocol.Clip(key, pathKeyBytes))
				}
				top.seen[folded] = struct{}{}
				top.key, top.wantKey = key, false
				continue
			case !top.object && tok == json.Delim(']'):
				stack = stack[:n-1]
			case !top.object:
				top.index++
			}
		}
		switch tok {
		case json.Delim('{'), json.Delim('['):
			if len(stack) == MaxNesting {
				return fmt.Errorf("%s: nested deeper than %d levels", at(len(stack)), MaxNesting)
			}
			object := tok == json.Delim('{')
			f := frame{object: object, wantKey: object, index: -1}
			if object {
				f.seen = map[string]struct{}{}
			}
			stack = append(stack, f)
			continue
		}
		// A value ended (a scalar, or the close that popped its frame).
		if len(stack) == 0 {
			return nil
		}
		if top := &stack[len(stack)-1]; top.object {
			top.wantKey = true
		}
	}
	return nil
}

// foldKey is key's case-folded form: each rune the smallest rune of its
// simple case-folding orbit (unicode.SimpleFold), as encoding/json's
// foldName does, so two names fold equal exactly when strings.EqualFold —
// the rule encoding/json matches a member to a field by — says they are
// equal (the Kelvin sign folds with K, the long s with S; İ, whose orbit
// is itself, with nothing else). TestFoldKeyAgreesWithEqualFold and
// FuzzFoldKey hold the two together. An ASCII name is its upper case,
// each letter's orbit minimum.
func foldKey(key string) string {
	ascii := true
	for i := range len(key) {
		if key[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToUpper(key)
	}
	var b strings.Builder
	b.Grow(len(key))
	for _, r := range key {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		b.WriteRune(least)
	}
	return b.String()
}
