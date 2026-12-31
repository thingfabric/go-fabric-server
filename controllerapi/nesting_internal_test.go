// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller/client"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// typeDepth is how deep a value of t nests; a type that holds itself fails.
func typeDepth(t *testing.T, name string, ty *schema.Type, level int) int {
	t.Helper()
	if level > maxValueDepth {
		t.Fatalf("%s: a type without an end", name)
	}
	deepest := 0
	switch {
	case ty.Meta == schema.MetaStruct && ty.Struct != nil:
		for i := range ty.Struct.Fields {
			deepest = max(deepest, typeDepth(t, name, &ty.Struct.Fields[i].Type, level+1))
		}
		return deepest + 1
	case ty.Meta == schema.MetaList:
		if ty.Entry != nil {
			deepest = typeDepth(t, name, ty.Entry, level+1)
		}
		return deepest + 1
	}
	return 0
}

// TestModelDepth holds maxValueDepth above what the model's types need, with
// four times the room.
func TestModelDepth(t *testing.T) {
	deepest := 0
	for _, cl := range schema.Clusters() {
		for i := range cl.Attributes {
			deepest = max(deepest, typeDepth(t, cl.Name+"."+cl.Attributes[i].Name, &cl.Attributes[i].Type, 0))
		}
		for i := range cl.Events {
			deepest = max(deepest, typeDepth(t, cl.Name+"."+cl.Events[i].Name, structOf(cl.Events[i].Fields), 0))
		}
		for i := range cl.Commands {
			deepest = max(deepest, typeDepth(t, cl.Name+"."+cl.Commands[i].Name, structOf(cl.Commands[i].Fields), 0))
		}
	}
	if deepest < 2 || 4*deepest > maxValueDepth {
		t.Fatalf("the model's types nest %d deep, maxValueDepth is %d", deepest, maxValueDepth)
	}
	t.Logf("the model's types nest %d deep", deepest)
}

// TestRenderableDepth: the limit itself renders, one more is null — for a
// typed field, an untyped one and an event.
func TestRenderableDepth(t *testing.T) {
	deep := func(n int) client.Value {
		t.Helper()
		e, err := client.EncodeJSON(client.Field{}, []byte(strings.Repeat("[", n)+strings.Repeat("]", n)))
		if err != nil {
			t.Fatal(err)
		}
		v, err := client.ValueOf(e)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if got := string(attributeJSON(matter16, 0xFFF1FC99, 0, deep(maxValueDepth))); got != strings.Repeat("[", maxValueDepth)+strings.Repeat("]", maxValueDepth) {
		t.Errorf("%d levels: %.80s", maxValueDepth, got)
	}
	for what, got := range map[string]string{
		"attribute": string(attributeJSON(matter16, 0xFFF1FC99, 0, deep(maxValueDepth+1))),
		"event":     string(eventJSON(matter16, 0xFFF1FC99, 0, deep(maxValueDepth+1))),
		"response":  string(responseJSON(matter16, 0xFFF1FC99, 0, deep(maxValueDepth+1))),
	} {
		if got != "null" {
			t.Errorf("%s of %d levels: %.80s, want null", what, maxValueDepth+1, got)
		}
	}
}

func TestJSONNestsAtMost(t *testing.T) {
	for _, c := range []struct {
		raw   string
		limit int
		want  bool
	}{
		{`1`, 0, true},
		{`[]`, 0, false},
		{`{"a":[{}],"b":[[]]}`, 3, true},
		{`{"a":[{}],"b":[[]]}`, 2, false},
		{`["[[[[", "\"[[[", "\\"]`, 1, true},
		{`["\\",[]]`, 1, false},
	} {
		if got := jsonNestsAtMost([]byte(c.raw), c.limit); got != c.want {
			t.Errorf("%s within %d: %v, want %v", c.raw, c.limit, got, c.want)
		}
	}
}
