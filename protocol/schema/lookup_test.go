// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package schema_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// TestLookupHandsOutCopies pins the package's exported state: the embedded
// schemas and the cluster list a caller gets are its own, so a change to them
// reaches neither the next caller nor the served GET /schema.
func TestLookupHandsOutCopies(t *testing.T) {
	for name, get := range map[string]func() []byte{"JSONSchema": schema.JSONSchema, "DeclarationSchema": schema.DeclarationSchema} {
		a := get()
		want := bytes.Clone(a)
		a[0] = 'X'
		if b := get(); !bytes.Equal(b, want) {
			t.Errorf("%s: a caller's change reached the next caller", name)
		}
	}
	cs := schema.Clusters()
	first := cs[0]
	cs[0] = nil
	if schema.Clusters()[0] != first {
		t.Error("Clusters: a caller's change reached the next caller")
	}
}

// TestGlobalAttributeIDFoldsCase pins GlobalAttributeID to the case rule
// of the other name lookups.
func TestGlobalAttributeIDFoldsCase(t *testing.T) {
	want, ok := schema.GlobalAttributeID("FeatureMap")
	if !ok {
		t.Fatal("FeatureMap unknown")
	}
	for _, name := range []string{"featureMap", "featuremap", "FEATUREMAP"} {
		if id, ok := schema.GlobalAttributeID(name); !ok || id != want {
			t.Errorf("%s: %d %v, want %d", name, id, ok, want)
		}
	}
}

// TestBitmapBitsMatchTables pins schema.json's bitmap members to the
// tables: every member's x-bitmap-bits is its first bit and its
// x-bitmap-widths its width, as BitmapMember gives them — a member given by a
// range of bits no longer shows its field index.
func TestBitmapBitsMatchTables(t *testing.T) {
	bitmaps := map[string][]*schema.Bitmap{}
	var walk func(ty *schema.Type)
	walk = func(ty *schema.Type) {
		switch {
		case ty == nil:
		case ty.Bitmap != nil:
			bitmaps[ty.Bitmap.Name] = append(bitmaps[ty.Bitmap.Name], ty.Bitmap)
		case ty.Struct != nil:
			for i := range ty.Struct.Fields {
				walk(&ty.Struct.Fields[i].Type)
			}
		case ty.Entry != nil:
			walk(ty.Entry)
		}
	}
	for _, c := range schema.Clusters() {
		for i := range c.Attributes {
			walk(&c.Attributes[i].Type)
		}
		for i := range c.Commands {
			for j := range c.Commands[i].Fields {
				walk(&c.Commands[i].Fields[j].Type)
			}
		}
		for i := range c.Events {
			for j := range c.Events[i].Fields {
				walk(&c.Events[i].Fields[j].Type)
			}
		}
	}
	var doc struct {
		Defs map[string]struct {
			Title  string         `json:"title"`
			Bits   map[string]int `json:"x-bitmap-bits"`
			Widths map[string]int `json:"x-bitmap-widths"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(schema.JSONSchema(), &doc); err != nil {
		t.Fatal(err)
	}
	checked, multi := 0, 0
	for key, d := range doc.Defs {
		if d.Bits == nil {
			continue
		}
		cands := bitmaps[d.Title]
		if len(cands) == 0 {
			t.Errorf("%s: no bitmap %q in the tables", key, d.Title)
			continue
		}
		match := false
		for _, bm := range cands {
			ok := len(bm.Members) == len(d.Bits)
			for _, m := range bm.Members {
				bit, has := d.Bits[m.Name]
				ok = ok && has && bit == m.Bit && d.Widths[m.Name] == m.Width
			}
			match = match || ok
		}
		if !match {
			t.Errorf("%s: bits %v widths %v, want one of the tables' %q", key, d.Bits, d.Widths, d.Title)
		}
		checked++
		for _, w := range d.Widths {
			if w > 1 {
				multi++
			}
		}
	}
	if checked == 0 || multi == 0 {
		t.Fatalf("%d bitmaps, %d multi-bit members checked: the walk found nothing to hold", checked, multi)
	}
}

// TestAtomicAndGlobalDatatypes pins what write_atomic_attribute reads from
// the snapshots: the Atomic quality on the Thermostat's Presets and
// Schedules and on the list Apple adds to it, and the global AtomicRequestTypeEnum and
// AtomicAttributeStatusStruct by name.
func TestAtomicAndGlobalDatatypes(t *testing.T) {
	var atomic []string
	for _, c := range schema.Clusters() {
		for _, a := range c.Attributes {
			if a.Atomic {
				atomic = append(atomic, c.Name+"."+a.Name)
			}
		}
	}
	if !slices.Equal(atomic, []string{"Thermostat.Presets", "Thermostat.Schedules", "Thermostat.ApplePresetParticipationList"}) {
		t.Errorf("atomic attributes %v", atomic)
	}
	e := schema.GlobalEnum("AtomicRequestTypeEnum")
	if e == nil {
		t.Fatal("AtomicRequestTypeEnum unknown")
	}
	for name, want := range map[string]uint64{"BeginWrite": 0, "CommitWrite": 1, "RollbackWrite": 2} {
		if v, ok := e.Value(name); !ok || v != want {
			t.Errorf("%s: %d %v, want %d", name, v, ok, want)
		}
	}
	if _, ok := e.Value("Unknown"); ok {
		t.Error("an unknown member has a value")
	}
	s := schema.GlobalStruct("AtomicAttributeStatusStruct")
	if s == nil {
		t.Fatal("AtomicAttributeStatusStruct unknown")
	}
	if f := s.Field("AttributeId"); f == nil || f.ID != 0 {
		t.Errorf("AttributeId %+v", f)
	}
	if f := s.Field("StatusCode"); f == nil || f.ID != 1 {
		t.Errorf("StatusCode %+v", f)
	}
	if s.Field("Unknown") != nil || schema.GlobalEnum("Unknown") != nil || schema.GlobalStruct("Unknown") != nil {
		t.Error("an unknown name was found")
	}
	var none *schema.Enum
	if _, ok := none.Value("BeginWrite"); ok || (*schema.Struct)(nil).Field("StatusCode") != nil {
		t.Error("a nil datatype answered")
	}
}

// TestCommandByName: a request command is found by its name in any case and
// with separators, a response command by none
// (packages/ws-controller/test/ModelMapperTest.ts:10-26,
// packages/ws-controller/test/WebSocketRequestLoggingTest.ts:287-303 at 8e5c5ea4).
func TestCommandByName(t *testing.T) {
	level, groups := schema.ClusterByID(0x0008), schema.ClusterByID(0x0004)
	for _, name := range []string{"MoveToLevel", "moveToLevel", "movetolevel", "move_to_level", "move-to-level", "Move To Level"} {
		if c := level.CommandByName(name); c == nil || c.Name != "MoveToLevel" {
			t.Errorf("%q: %v", name, c)
		}
	}
	for _, name := range []string{"", "_", "move_to", "MoveToLevelX"} {
		if c := level.CommandByName(name); c != nil {
			t.Errorf("%q named %s", name, c.Name)
		}
	}
	// AddGroup and its response share the id 0.
	if c := groups.CommandByName("add_group"); c == nil || c.Name != "AddGroup" || !c.Request {
		t.Errorf("add_group: %v", c)
	}
	for _, name := range []string{"AddGroupResponse", "addGroupResponse", "add_group_response"} {
		if c := groups.CommandByName(name); c != nil {
			t.Errorf("%q named %s", name, c.Name)
		}
	}
	// Without its separators no command's name is another's.
	for _, cl := range schema.Clusters() {
		for i := range cl.Commands {
			x := &cl.Commands[i]
			if x.Request && cl.CommandByName(x.Name) != x {
				t.Errorf("%s.%s names another command", cl.Name, x.Name)
			}
		}
	}
}
