// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// FuzzDecodeDeclaration: the declaration decoder never panics, and a
// document it accepts names each key once.
func FuzzDecodeDeclaration(f *testing.F) {
	for _, seed := range []string{
		`{"devices":[]}`,
		`{"devices":[{"key":"a","type":"OnOffLight","clusters":{"OnOff":{"initial":{"onOff":true},"handle_writes":true,"handle_commands":["Toggle"]}}}]}`,
		`{"devices":[{"key":"z","type":"ElectricalSensor","clusters":{"PowerTopology":{"features":["NodeTopology"]},"ElectricalPowerMeasurement":{"features":["ALTC"],"initial":{"activePower":-5}},"PowerSource":{"features":["Battery"],"initial":{"batPercentRemaining":180,"batTimeRemaining":null}}}}]}`,
		`{"devices":[{"key":"a","type":"DimmableLight","clusters":{"LevelControl":{"initial":{"currentLevel":null}}}}]}`,
		`{"devices":[{"key":"a","type":"Nope"}]}`,
		`{"devices":{}}`,
		`[]`,
		`{"devices":[],"x":` + string(nested(MaxNesting, 1)) + `}`,
		`{"devices":[{"key":"a","type":"OnOffLight","clusters":{"OnOff":{"initial":{"onOff":true,"onOff":false}}}}]}`,
		`{"devices":[{"key":"a","KEY":"b","type":"OnOffLight"}]}`,
		`{"devices":[{"key":"a","type":"OnOffLight"}],"Devices":[]}`,
		`10{"":[{"0":"0","0":1}]}`,
		`{"devices":[]}{"devices":[],"devices":[]}`,
	} {
		f.Add([]byte(seed))
	}
	s := New(Options{Surface: matter16})
	f.Fuzz(func(t *testing.T, data []byte) {
		// A document that is not JSON passes uniqueKeys, whose walk ends with
		// the first value; the decoder refuses it, held below.
		valid := json.Valid(data)
		if valid && uniqueKeys(json.RawMessage(data), "declare") == nil {
			if a, b, ok := foldedTwice(data); ok {
				t.Fatalf("uniqueKeys accepted %s: members %q and %q of one object are equal without regard to case", data, a, b)
			}
		}
		devs, err := s.decodeDeclaration(context.Background(), json.RawMessage(data))
		if err != nil {
			return
		}
		if !valid {
			t.Fatalf("accepted a declaration that is not JSON: %s", data)
		}
		if d := depth(data); d > MaxNesting {
			t.Fatalf("accepted a declaration nested %d levels deep", d)
		}
		seen := map[string]bool{}
		for _, b := range devs {
			if seen[b.key] || (b.dev == nil) != (b.refused != nil) {
				t.Fatalf("accepted %s: key %q twice, or neither a device nor a refusal", data, b.key)
			}
			seen[b.key] = true
			b.release()
		}
	})
}

// FuzzDecodePatch: a patch of every shape decodes or is refused, without
// a panic, for a cluster with lists of structs and nullable attributes.
func FuzzDecodePatch(f *testing.F) {
	for _, seed := range []string{
		`{"activePower":1}`, `{"accuracy":[{"measurementType":2,"accuracyRanges":[{"rangeMin":1}]}]}`,
		`{"voltage":null}`, `{"ACTIVEPOWER":"x"}`, `null`, `{}`, `{"ranges":[{}]}`,
	} {
		f.Add([]byte(seed))
	}
	k, err := kits.byName("ElectricalPowerMeasurement")
	if err != nil {
		f.Fatal(err)
	}
	f.Add([]byte(nested(MaxNesting, 1)))
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, err := k.decodePatch(json.RawMessage(data), "patch"); err == nil && depth(data) > MaxNesting {
			t.Fatalf("accepted a patch nested %d levels deep", depth(data))
		}
	})
}

// depth is how deep the JSON document data nests, by its brackets outside
// strings; the outer value is level 1.
func depth(data []byte) int {
	d, deepest, inString, escaped := 0, 0, false, false
	for _, c := range data {
		switch {
		case escaped:
			escaped = false
		case inString && c == '\\':
			escaped = true
		case c == '"':
			inString = !inString
		case inString:
		case c == '{' || c == '[':
			d++
			deepest = max(deepest, d)
		case c == '}' || c == ']':
			d--
		}
	}
	return deepest
}

// foldedTwice finds two members of one object of the JSON document data
// whose names are equal under strings.EqualFold; the walk ends at the first
// token error.
func foldedTwice(data []byte) (first, second string, found bool) {
	type frame struct {
		object, wantKey bool
		names           []string
	}
	var stack []*frame
	// valueDone marks the end of a member's value: its object wants the
	// next name.
	valueDone := func() {
		if n := len(stack); n > 0 && stack[n-1].object {
			stack[n-1].wantKey = true
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	for tok, err := dec.Token(); err == nil; tok, err = dec.Token() {
		if n := len(stack); n > 0 && stack[n-1].object && stack[n-1].wantKey {
			top := stack[n-1]
			if tok == json.Delim('}') {
				stack = stack[:n-1]
				valueDone()
				continue
			}
			key, _ := tok.(string)
			for _, k := range top.names {
				if strings.EqualFold(k, key) {
					return k, key, true
				}
			}
			top.names = append(top.names, key)
			top.wantKey = false
			continue
		}
		switch tok {
		case json.Delim('{'):
			stack = append(stack, &frame{object: true, wantKey: true})
		case json.Delim('['):
			stack = append(stack, &frame{})
		case json.Delim(']'):
			stack = stack[:len(stack)-1]
			valueDone()
		default:
			valueDone()
		}
	}
	return "", "", false
}
