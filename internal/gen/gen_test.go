// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestCommittedOutputIsCurrent fails when protocol/schema does not match
// what the generator writes from the go-fabric module this build uses — a
// go-fabric bump without `go run ./internal/gen`, or a hand edit.
func TestCommittedOutputIsCurrent(t *testing.T) {
	files, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if v := goFabricVersion(); v == "unknown" || v == "" {
		t.Fatalf("go-fabric version %q: the build carries no module information", v)
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		// A checkout that converted line endings is not stale.
		if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
			t.Errorf("%s is stale: run go run ./internal/gen and commit the output", name)
		}
	}
}

func TestCamelize(t *testing.T) {
	for in, want := range map[string]string{
		"OnOff": "onOff", "DSTOffset": "dstOffset", "PINCode": "pinCode", "VendorID": "vendorId",
		"NOCs": "nocs", "IPv6Addresses": "iPv6Addresses", "MeasuredValue100ths": "measuredValue100ths",
		"PIROccupiedToUnoccupiedDelay": "pirOccupiedToUnoccupiedDelay", "FabricIndex": "fabricIndex", "ACL": "acl",
	} {
		if got := camelize(in); got != want {
			t.Errorf("camelize(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestWithCustom: the tables' clusters are the model's, the vendors' elements
// added, and the clusters outside it; the model's own list, which the bridge
// half's files are generated from, stays as it was, and an id or a name that
// exists already is refused.
func TestWithCustom(t *testing.T) {
	attr := func(id uint32, name string) sAttribute { return sAttribute{ID: id, Name: name} }
	model := []sCluster{{ID: 258, Name: "WindowCovering", Attributes: []sAttribute{attr(0, "Type")}, Commands: []sCommand{{ID: 0, Name: "UpOrOpen", Direction: "request"}}, Datatypes: []sDatatype{{Name: "TypeEnum"}}}}
	vendor := sCluster{ID: 0x120BFC01, Name: "Vendor", Class: "vendor"}
	got, err := withCustom(model, &custom{
		Clusters:   []sCluster{vendor},
		Extensions: []sCluster{{ID: 258, Attributes: []sAttribute{attr(0x15340001, "Up")}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[0].Attributes) != 2 || got[1].Name != "Vendor" || len(model[0].Attributes) != 1 {
		t.Errorf("merged %+v, model %+v", got, model)
	}
	for name, c := range map[string]custom{
		"no such cluster": {Extensions: []sCluster{{ID: 1}}},
		"events":          {Extensions: []sCluster{{ID: 258, Events: []sEvent{{}}}}},
		"attribute id":    {Extensions: []sCluster{{ID: 258, Attributes: []sAttribute{attr(0, "Up")}}}},
		"attribute name":  {Extensions: []sCluster{{ID: 258, Attributes: []sAttribute{attr(9, "type")}}}},
		"command":         {Extensions: []sCluster{{ID: 258, Commands: []sCommand{{ID: 0, Name: "Up", Direction: "request"}}}}},
		"datatype":        {Extensions: []sCluster{{ID: 258, Datatypes: []sDatatype{{Name: "TypeEnum"}}}}},
		"no class":        {Clusters: []sCluster{{ID: 5, Name: "X"}}},
		"cluster id":      {Clusters: []sCluster{{ID: 258, Name: "X", Class: "vendor"}}},
		"cluster name":    {Clusters: []sCluster{{ID: 5, Name: "windowcovering", Class: "vendor"}}},
	} {
		if _, err := withCustom(model, &c); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
