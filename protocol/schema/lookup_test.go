// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package schema_test

import (
	"bytes"
	"testing"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// TestLookupHandsOutCopies pins the package's exported state
// (SR-P1-api-118): the embedded schemas and the cluster list a caller gets
// are its own, so a change to them reaches neither the next caller nor
// the served GET /schema.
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
// of the other name lookups (SR-P1-api-118).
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
