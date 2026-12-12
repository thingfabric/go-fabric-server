// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi_test

import (
	"fmt"
	"testing"

	"thingfabric.dev/go-fabric-server/bridgeapi"
)

// TestSetNullableNull: a JSON null on a nullable attribute is applied
// through the host's set, not refused (go-fabric review finding #46: the
// generated Patch carries a nullable attribute as a *spec.Nullable[T]
// and has no Null list since v0.38.0), and a value after it is applied
// again; the controller reads each.
func TestSetNullableNull(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	res, err := e.host.Declare(e.ctx, doc(dimmable))
	if err != nil {
		t.Fatalf("declare: %v", err)
	}
	ep := endpoints(t, res)["dim-1"]
	nodeID := e.controller()
	onLevel := path(t, ep, "LevelControl", "onLevel")
	read := func() (any, bool) {
		t.Helper()
		vals, err := e.ctl.ReadAttribute(e.ctx, nodeID, onLevel)
		if err != nil {
			t.Fatal(err)
		}
		v, ok := vals[onLevel]
		return v, ok
	}
	for _, step := range []struct {
		value any
		want  string
	}{{7, "7"}, {nil, "<nil>"}, {9, "9"}} {
		if err := e.host.Set(e.ctx, "dim-1", "LevelControl", map[string]any{"onLevel": step.value}); err != nil {
			t.Fatalf("set onLevel %v: %v", step.value, err)
		}
		if v, ok := read(); !ok || fmt.Sprint(v) != step.want {
			t.Fatalf("onLevel after set %v: read %v (present %v), want %s", step.value, v, ok, step.want)
		}
	}
	// A null on an attribute that is not nullable is still refused.
	if err := e.host.Set(e.ctx, "dim-1", "LevelControl", map[string]any{"minLevel": nil}); err == nil {
		t.Fatal("null on minLevel: no error")
	}
}
