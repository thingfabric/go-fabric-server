// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// marker is in every form of the values below.
const marker = "91735"

// refusedForms are JSON values that carry the marker in each JSON type, and
// in the prefixed spellings the encoder reads.
var refusedForms = []string{
	`"` + marker + `-x"`, `"hex:` + marker + `"`, `"u:-` + marker + `"`, `"s:` + marker + `x"`, `"f:` + marker + `x"`, `"base64:` + marker + `"`,
	marker + `246`, marker + `2469173524691735246`, `-` + marker + `246`, marker + `.5`, marker + `e300`, marker + `e400`,
	`{"0":"` + marker + `"}`, `{"0":{"0":` + marker + `246}}`, `["` + marker + `"]`, `[[` + marker + `246]]`,
	`"` + marker + `\n is not a uint8"`,
}

// place puts raw at every position of a value of t, one at a time.
func place(t *schema.Type, raw string, level int) []string {
	out := []string{raw}
	if level > 6 {
		return out
	}
	switch {
	case t.Struct != nil:
		for i := range t.Struct.Fields {
			f := &t.Struct.Fields[i]
			for _, v := range place(&f.Type, raw, level+1) {
				out = append(out, `{"`+f.Property+`":`+v+`}`)
			}
		}
	case t.Entry != nil:
		for _, v := range place(t.Entry, raw, level+1) {
			out = append(out, `[`+v+`]`)
		}
	}
	return out
}

// TestRefusalsQuoteNoValue: whatever a client puts in whatever place of a
// command's payload or an attribute's value, the refusal does not hold it —
// over every command and attribute the server knows, and for ids it does not.
func TestRefusalsQuoteNoValue(t *testing.T) {
	refused, named := 0, 0
	check := func(where, raw string, err error) {
		if err == nil {
			return
		}
		refused++
		if strings.HasPrefix(err.Error(), client.ErrJSONValue.Error()+": ") && strings.Count(err.Error(), ": ") > 1 {
			named++
		}
		if strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), marker[:4]) {
			t.Fatalf("%s: %s: the refusal quotes it: %v", where, raw, err)
		}
	}
	for _, form := range refusedForms {
		for _, cl := range schema.Clusters() {
			for i := range cl.Commands {
				cmd := &cl.Commands[i]
				for _, raw := range place(structOf(cmd.Fields), form, 0) {
					_, err := encodeCommand(matter16, datatype.ClusterID(cl.ID), datatype.CommandID(cmd.ID), json.RawMessage(raw))
					check(cl.Name+"."+cmd.Name, raw, err)
				}
			}
			for i := range cl.Attributes {
				a := &cl.Attributes[i]
				for _, raw := range place(&a.Type, form, 0) {
					_, _, err := encodeAttribute(matter16, datatype.ClusterID(cl.ID), datatype.AttributeID(a.ID), json.RawMessage(raw))
					check(cl.Name+"."+a.Name, raw, err)
				}
			}
		}
		_, _, err := encodeAttribute(matter16, 0xFFF1FC99, 0, json.RawMessage(form))
		check("an unknown attribute", form, err)
		_, err = encodeCommand(matter16, 0xFFF1FC99, 0, json.RawMessage(form))
		check("an unknown command", form, err)
	}
	// Most refusals say why; a codec that words them anew shows here.
	if refused < 1000 || named*10 < refused*9 {
		t.Fatalf("%d refusals, %d of them with a reason", refused, named)
	}
	t.Logf("%d refusals, %d of them with a reason", refused, named)
}

// TestValueRefusal: the words of a refusal, and the general one for an error
// nobody listed.
func TestValueRefusal(t *testing.T) {
	onoff := schema.ClusterByName("OnOff")
	owe := onoff.CommandByName("OffWithEffect")
	dl := schema.ClusterByName("DoorLock")
	lock := dl.CommandByName("LockDoor")
	for _, c := range []struct {
		cluster, command uint32
		raw, want        string
	}{
		{onoff.ID, owe.ID, `{"effectIdentifier":"x"}`, "effectIdentifier: not a uint8"},
		{onoff.ID, owe.ID, `{"effectIdentifier":0,"effectVariant":true}`, "effectVariant: want an unsigned number"},
		{onoff.ID, owe.ID, `{"effectIdentifier":0,"effectVariant":0,"nope":1}`, `value: Unexpected field name: "nope"`},
		{dl.ID, lock.ID, `{"pinCode":123456}`, "pinCode: want bytes as base64"},
	} {
		_, err := encodeCommand(matter16, datatype.ClusterID(c.cluster), datatype.CommandID(c.command), json.RawMessage(c.raw))
		if err == nil || !strings.EqualFold(err.Error(), client.ErrJSONValue.Error()+": "+c.want) {
			t.Errorf("%s: %v, want %q", c.raw, err, c.want)
		}
	}
	if got := valueRefusal(errors.New("something new: 4711")).Error(); got != client.ErrJSONValue.Error() {
		t.Errorf("an unknown error: %q", got)
	}
}
