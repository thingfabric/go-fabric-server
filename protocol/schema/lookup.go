// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package schema

import (
	"bytes"
	_ "embed"
	"slices"
	"strings"
	"sync"
	"unicode"
)

//go:embed schema.json
var jsonSchema []byte

// JSONSchema is the JSON Schema (draft 2020-12) of the node data values,
// as GET /schema serves it: the caller's own copy.
func JSONSchema() []byte { return bytes.Clone(jsonSchema) }

//go:embed declaration.schema.json
var declarationSchema []byte

// DeclarationSchema is the JSON Schema (draft 2020-12) of the bridge
// half's declaration document and of a set's patch, as GET
// /schema/declaration serves it: the caller's own copy.
func DeclarationSchema() []byte { return bytes.Clone(declarationSchema) }

type index struct {
	byID     map[uint32]*Cluster
	byName   map[string]*Cluster
	dtByID   map[uint32]*DeviceType
	dtByName map[string]*DeviceType
	global   map[string]uint32
}

var (
	once sync.Once
	idx  index
)

func lookup() *index {
	once.Do(func() {
		idx = index{
			byID: map[uint32]*Cluster{}, byName: map[string]*Cluster{},
			dtByID: map[uint32]*DeviceType{}, dtByName: map[string]*DeviceType{},
			global: map[string]uint32{},
		}
		for _, c := range clusters {
			idx.byID[c.ID] = c
			idx.byName[strings.ToLower(c.Name)] = c
		}
		for i := range deviceTypes {
			d := &deviceTypes[i]
			idx.dtByID[d.ID] = d
			idx.dtByName[strings.ToLower(d.Name)] = d
		}
		for _, g := range globalAttributes {
			idx.global[strings.ToLower(g.Name)] = g.ID
		}
	})
	return &idx
}

// Clusters are the model's clusters in the snapshot's order, then the Custom
// ones: the caller's own
// slice. The clusters it points to, and every lookup's result, are the
// package's tables, shared and read-only.
func Clusters() []*Cluster { return slices.Clone(clusters) }

// ClusterByID is the cluster with id, or nil for one neither snapshot has.
func ClusterByID(id uint32) *Cluster { return lookup().byID[id] }

// ClusterByName is the cluster with name, compared without regard to
// case, or nil.
func ClusterByName(name string) *Cluster { return lookup().byName[strings.ToLower(name)] }

// DeviceTypeByID is the device type with id, or nil.
func DeviceTypeByID(id uint32) *DeviceType { return lookup().dtByID[id] }

// DeviceTypeByName is the device type with name, compared without regard
// to case, or nil.
func DeviceTypeByName(name string) *DeviceType { return lookup().dtByName[strings.ToLower(name)] }

// GlobalAttributeID is the id of the global attribute the snapshot names
// name ("FeatureMap"), compared without regard to case as the other name
// lookups; false when it names none.
func GlobalAttributeID(name string) (uint32, bool) {
	id, ok := lookup().global[strings.ToLower(name)]
	return id, ok
}

// Attribute is the cluster's attribute with id, or nil.
func (c *Cluster) Attribute(id uint32) *Attribute {
	if c == nil {
		return nil
	}
	for i := range c.Attributes {
		if c.Attributes[i].ID == id {
			return &c.Attributes[i]
		}
	}
	return nil
}

// AttributeByName is the cluster's attribute with name (or property
// name), compared without regard to case, or nil.
func (c *Cluster) AttributeByName(name string) *Attribute {
	if c == nil {
		return nil
	}
	for i := range c.Attributes {
		if strings.EqualFold(c.Attributes[i].Name, name) || strings.EqualFold(c.Attributes[i].Property, name) {
			return &c.Attributes[i]
		}
	}
	return nil
}

// Command is the cluster's request command with id, or nil.
func (c *Cluster) Command(id uint32) *Command { return c.command(id, true) }

// Response is the cluster's response command with id, or nil.
func (c *Cluster) Response(id uint32) *Command { return c.command(id, false) }

func (c *Cluster) command(id uint32, request bool) *Command {
	if c == nil {
		return nil
	}
	for i := range c.Commands {
		if c.Commands[i].ID == id && c.Commands[i].Request == request {
			return &c.Commands[i]
		}
	}
	return nil
}

// CommandByName is the cluster's request command with name, compared
// without regard to case and separators ("on", "moveToLevelWithOnOff",
// "move_to_level"), or nil — matterjs-server camelizes command_name, which
// joins words at any character but a letter or digit, before it looks it up
// (WebSocketControllerHandler.ts:1870 at 8e5c5ea4). A response command has no
// entry by name.
func (c *Cluster) CommandByName(name string) *Command {
	if c == nil {
		return nil
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, name)
	for i := range c.Commands {
		x := &c.Commands[i]
		if x.Request && (strings.EqualFold(x.Name, name) || strings.EqualFold(x.Property, name)) {
			return x
		}
	}
	return nil
}

// Event is the cluster's event with id, or nil.
func (c *Cluster) Event(id uint32) *Event {
	if c == nil {
		return nil
	}
	for i := range c.Events {
		if c.Events[i].ID == id {
			return &c.Events[i]
		}
	}
	return nil
}

// GlobalEnum is the global enum datatype the snapshot names name
// ("AtomicRequestTypeEnum"), or nil.
func GlobalEnum(name string) *Enum { return globalEnums[name] }

// GlobalStruct is the global struct datatype the snapshot names name
// ("AtomicAttributeStatusStruct"), or nil.
func GlobalStruct(name string) *Struct { return globalStructs[name] }

// Value is the value of the enum's member name, false when it has none.
func (e *Enum) Value(name string) (uint64, bool) {
	if e == nil {
		return 0, false
	}
	for _, v := range e.Values {
		if v.Name == name {
			return v.Value, true
		}
	}
	return 0, false
}

// Field is the struct's field name, or nil.
func (s *Struct) Field(name string) *Field {
	if s == nil {
		return nil
	}
	for i := range s.Fields {
		if s.Fields[i].Name == name {
			return &s.Fields[i]
		}
	}
	return nil
}
