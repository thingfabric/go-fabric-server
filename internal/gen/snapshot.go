// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package main

import (
	"encoding/json"
	"fmt"
	"runtime/debug"
	"slices"
	"strings"

	"thingfabric.dev/go-fabric/parity"

	customdefs "thingfabric.dev/go-fabric-server/cluster/custom"
)

// The parts of parity/schema.json the generator reads.
type snapshot struct {
	Matter struct {
		Revision     string `json:"revision"`
		SourceCommit string `json:"sourceCommit"`
	} `json:"matter"`
	Clusters        []sCluster    `json:"clusters"`
	DeviceTypes     []sDeviceType `json:"deviceTypes"`
	GlobalDatatypes []sDatatype   `json:"globalDatatypes"`
	// Definitions are the snapshot's shared definition sets
	// (WebRtcTransportDefinitions), whose datatypes a cluster names as
	// "<set>.<datatype>".
	Definitions []sDefinitions `json:"definitions"`
}

type sDefinitions struct {
	Name      string      `json:"name"`
	Datatypes []sDatatype `json:"datatypes"`
}

type sCluster struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	// Revision is nil where the source states none.
	Revision   *uint16      `json:"revision"`
	Base       string       `json:"base"`
	Attributes []sAttribute `json:"attributes"`
	Commands   []sCommand   `json:"commands"`
	Events     []sEvent     `json:"events"`
	Features   []sFeature   `json:"features"`
	Datatypes  []sDatatype  `json:"datatypes"`
	// Class is set for a cluster of cluster/custom/custom.json: "vendor", "test" or
	// "draft".
	Class string `json:"class"`
}

// custom is cluster/custom/custom.json: the clusters the server knows that are not in
// the Matter model, and the elements vendors add to clusters that are.
type custom struct {
	Sources []struct {
		Name       string `json:"name"`
		Repository string `json:"repository"`
		Commit     string `json:"commit"`
	} `json:"sources"`
	Clusters   []sCluster `json:"clusters"`
	Extensions []sCluster `json:"extensions"`
}

type sAccess struct {
	RW    string `json:"rw"`
	Timed bool   `json:"timed"`
	// Fabric is the fabric access: "F" fabric-scoped, "S" fabric-sensitive.
	Fabric string `json:"fabric"`
}

type sQuality struct {
	Nullable bool `json:"nullable"`
	Atomic   bool `json:"atomic"`
}

type sConformance struct {
	Text string `json:"text"`
}

// sValue is a typed element: an attribute's or a field's effective type, a
// list entry. Secret is matter.js's isSecret mark: on a field object
// beside its id and name (read through sField's embedded sValue), and on
// an attribute inside its effective (DoorLock AliroGroupResolvingKey).
type sValue struct {
	Type        string       `json:"type"`
	Metatype    string       `json:"metatype"`
	Primitive   string       `json:"primitive"`
	Scope       string       `json:"scope"`
	Entry       *sValue      `json:"entry"`
	Quality     sQuality     `json:"quality"`
	Conformance sConformance `json:"conformance"`
	Access      sAccess      `json:"access"`
	Secret      bool         `json:"isSecret"`
}

type sAttribute struct {
	ID        uint32 `json:"id"`
	Name      string `json:"name"`
	Effective sValue `json:"effective"`
	custom    bool   // from cluster/custom/custom.json
}

type sField struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	sValue
	Constraint struct {
		Value *int `json:"value"`
		Min   any  `json:"min"`
		Max   any  `json:"max"`
	} `json:"constraint"`
}

type sCommand struct {
	ID        uint32 `json:"id"`
	Name      string `json:"name"`
	Direction string `json:"direction"`
	Response  string `json:"response"`
	Effective struct {
		Access sAccess  `json:"access"`
		Fields []sField `json:"fields"`
	} `json:"effective"`
	custom bool // from cluster/custom/custom.json
}

type sEvent struct {
	ID        uint32 `json:"id"`
	Name      string `json:"name"`
	Priority  string `json:"priority"`
	Effective struct {
		Fields []sField `json:"fields"`
	} `json:"effective"`
}

type sFeature struct {
	Name      string `json:"name"`
	Bit       int    `json:"bit"`
	Effective struct {
		Title string `json:"title"`
	} `json:"effective"`
}

type sDatatype struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Metatype  string   `json:"metatype"`
	Primitive string   `json:"primitive"`
	Fields    []sField `json:"fields"`
}

type sDeviceType struct {
	ID       uint32 `json:"id"`
	Name     string `json:"name"`
	Revision uint16 `json:"revision"`
}

func loadSnapshot() (*snapshot, error) {
	var s snapshot
	if err := json.Unmarshal(parity.SchemaJSON(), &s); err != nil {
		return nil, fmt.Errorf("parity/schema.json: %w", err)
	}
	return &s, nil
}

func loadCustom() (*custom, error) {
	var c custom
	if err := json.Unmarshal(customdefs.SnapshotJSON(), &c); err != nil {
		return nil, fmt.Errorf("cluster/custom/custom.json: %w", err)
	}
	for _, list := range [][]sCluster{c.Clusters, c.Extensions} {
		for i := range list {
			for j := range list[i].Attributes {
				list[i].Attributes[j].custom = true
			}
			for j := range list[i].Commands {
				list[i].Commands[j].custom = true
			}
		}
	}
	return &c, nil
}

// withCustom is the model's clusters, each with the elements c's extensions
// add to it, and c's clusters after them. The model's own list stays as it
// is. An id or a name both have is an error: one would hide the other in the
// tables' lookups.
func withCustom(model []sCluster, c *custom) ([]sCluster, error) {
	out := slices.Clone(model)
	for i := range c.Extensions {
		x := &c.Extensions[i]
		at := slices.IndexFunc(out, func(m sCluster) bool { return m.ID == x.ID })
		if at < 0 {
			return nil, fmt.Errorf("cluster/custom/custom.json extends cluster %s (%d), which the model does not have", x.Name, x.ID)
		}
		if len(x.Events) > 0 || len(x.Features) > 0 {
			return nil, fmt.Errorf("cluster/custom/custom.json adds events or features to %s: the generator does not merge them", x.Name)
		}
		m := &out[at]
		for i := range x.Attributes {
			a := &x.Attributes[i]
			if slices.ContainsFunc(m.Attributes, func(b sAttribute) bool { return a.ID == b.ID || strings.EqualFold(a.Name, b.Name) }) {
				return nil, fmt.Errorf("cluster/custom/custom.json: %s has the attribute %s (%d) already", m.Name, a.Name, a.ID)
			}
		}
		for i := range x.Commands {
			a := &x.Commands[i]
			if slices.ContainsFunc(m.Commands, func(b sCommand) bool {
				return a.ID == b.ID && a.Direction == b.Direction || strings.EqualFold(a.Name, b.Name)
			}) {
				return nil, fmt.Errorf("cluster/custom/custom.json: %s has the command %s (%d) already", m.Name, a.Name, a.ID)
			}
		}
		for i := range x.Datatypes {
			if slices.ContainsFunc(m.Datatypes, func(b sDatatype) bool { return x.Datatypes[i].Name == b.Name }) {
				return nil, fmt.Errorf("cluster/custom/custom.json: %s has the datatype %s already", m.Name, x.Datatypes[i].Name)
			}
		}
		m.Attributes = slices.Concat(m.Attributes, x.Attributes)
		m.Commands = slices.Concat(m.Commands, x.Commands)
		m.Datatypes = slices.Concat(m.Datatypes, x.Datatypes)
	}
	for i := range c.Clusters {
		x := &c.Clusters[i]
		if x.Class == "" {
			return nil, fmt.Errorf("cluster/custom/custom.json: %s has no class", x.Name)
		}
		if slices.ContainsFunc(out, func(m sCluster) bool { return m.ID == x.ID || strings.EqualFold(m.Name, x.Name) }) {
			return nil, fmt.Errorf("cluster/custom/custom.json: the cluster %s (%d) exists already", x.Name, x.ID)
		}
		out = append(out, *x)
	}
	return out, nil
}

// revisionText is a cluster's revision for a description.
func revisionText(c *sCluster) string {
	if c.Revision == nil {
		return "revision not stated"
	}
	return fmt.Sprintf("revision %d", *c.Revision)
}

// goFabricVersion is the version of the go-fabric module this build uses —
// the version the output is generated from.
func goFabricVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, d := range info.Deps {
		if d.Path == "thingfabric.dev/go-fabric" {
			if d.Replace != nil {
				return d.Replace.Version
			}
			return d.Version
		}
	}
	return "unknown"
}

// camelize is a port of matter.js's camelize (packages/general/src/util/identifier-case.ts:21-101
// at db91886c) for the property name of an element, without its cache and
// its upperFirst form: pieces split at a lower-to-upper change and before the last
// capital of an acronym, a pluralised acronym kept whole, digits pieces of
// their own, the first piece lower-cased, every other capitalised, and
// "100Ths" written "100ths".
func camelize(name string) string {
	var pieces []string
	pieceStart, sawUpper, sawLower, i := 0, false, false, 0
	addPiece := func(to int) {
		if pieceStart < to {
			pieces = append(pieces, name[pieceStart:to])
		}
		sawLower, sawUpper = false, false
	}
	isLower := func(j int) bool { return j < len(name) && name[j] >= 'a' && name[j] <= 'z' }
	for ; i < len(name); i++ {
		ch := name[i]
		if ch == '$' {
			break
		}
		if ch >= 'A' && ch <= 'Z' {
			if sawLower {
				addPiece(i)
				pieceStart = i
			}
			sawUpper = true
			continue
		}
		if ch >= 'a' && ch <= 'z' {
			if !sawLower && sawUpper {
				if ch == 's' && !isLower(i+1) {
					addPiece(i + 1)
					pieceStart = i + 1
					continue
				}
				addPiece(i - 1)
				pieceStart = i - 1
			}
			sawLower = true
			continue
		}
		addPiece(i)
		if ch >= '0' && ch <= '9' {
			pieces = append(pieces, string(ch))
		}
		pieceStart = i + 1
	}
	addPiece(i)
	var b strings.Builder
	for k, p := range pieces {
		first := p[:1]
		if k == 0 {
			first = strings.ToLower(first)
		} else {
			first = strings.ToUpper(first)
		}
		b.WriteString(first + strings.ToLower(p[1:]))
	}
	result := b.String()
	if j := thsIndex(result); j >= 0 {
		result = result[:j+1] + "ths" + result[j+4:]
	}
	if i < len(name) {
		result += name[i:]
	}
	return result
}

// thsIndex is the index of the digit of the first (\d)Ths match, case
// insensitive, or -1.
func thsIndex(s string) int {
	for j := 0; j+3 < len(s); j++ {
		if s[j] >= '0' && s[j] <= '9' && strings.EqualFold(s[j+1:j+4], "ths") {
			return j
		}
	}
	return -1
}
