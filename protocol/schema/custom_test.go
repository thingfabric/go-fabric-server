// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package schema_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric-server/cluster/custom"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// TestCustomClusters: the tables and schema.json have every cluster and every
// added attribute of parity/custom.json, what its source leaves out stays out,
// and the bridge half's declaration.schema.json has none of them.
func TestCustomClusters(t *testing.T) {
	type cluster struct {
		ID         uint32  `json:"id"`
		Name       string  `json:"name"`
		Revision   *uint16 `json:"revision"`
		Attributes []struct {
			ID   uint32 `json:"id"`
			Name string `json:"name"`
		} `json:"attributes"`
		Events []struct {
			ID       uint32 `json:"id"`
			Priority string `json:"priority"`
		} `json:"events"`
	}
	var snap struct {
		Clusters, Extensions []cluster
	}
	if err := json.Unmarshal(custom.SnapshotJSON(), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Clusters) == 0 || len(snap.Extensions) == 0 {
		t.Fatal("the snapshot is empty")
	}
	var doc struct {
		Defs map[string]struct {
			Description string                    `json:"description"`
			Properties  map[string]map[string]any `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(schema.JSONSchema(), &doc); err != nil {
		t.Fatal(err)
	}
	declaration := strings.ToLower(string(schema.DeclarationSchema()))
	attributes := func(c cluster) {
		tc := schema.ClusterByID(c.ID)
		for _, a := range c.Attributes {
			if ta := tc.Attribute(a.ID); ta == nil || ta.Name != a.Name || !ta.Custom {
				t.Errorf("%s.%s: the table has %+v", c.Name, a.Name, ta)
			}
			p := doc.Defs["cluster."+strconv.FormatUint(uint64(c.ID), 10)].Properties[strconv.FormatUint(uint64(a.ID), 10)]
			if p["title"] != a.Name {
				t.Errorf("%s.%s: schema.json has %v", c.Name, a.Name, p)
			}
		}
	}
	unstated := 0
	for _, c := range snap.Clusters {
		tc := schema.ClusterByID(c.ID)
		if tc == nil || tc != schema.ClusterByName(c.Name) || !tc.Custom {
			t.Errorf("%s: the table has %+v", c.Name, tc)
			continue
		}
		if (tc.Revision == nil) != (c.Revision == nil) || c.Revision != nil && *tc.Revision != *c.Revision {
			t.Errorf("%s: another revision than the snapshot's", c.Name)
		}
		stated := !strings.Contains(doc.Defs["cluster."+strconv.FormatUint(uint64(c.ID), 10)].Description, "revision not stated")
		if stated != (c.Revision != nil) {
			t.Errorf("%s: schema.json states a revision: %v", c.Name, stated)
		}
		if c.Revision == nil {
			unstated++
		}
		for _, e := range c.Events {
			if te := tc.Event(e.ID); te == nil || te.Priority != e.Priority {
				t.Errorf("%s: event %d: %+v", c.Name, e.ID, te)
			}
		}
		attributes(c)
		if strings.Contains(declaration, `"`+strings.ToLower(c.Name)+`"`) {
			t.Errorf("%s is in declaration.schema.json", c.Name)
		}
	}
	if unstated == 0 {
		t.Error("every cluster states a revision: the test reads none without")
	}
	for _, x := range snap.Extensions {
		if tc := schema.ClusterByID(x.ID); tc == nil || tc.Custom || tc.Revision == nil {
			t.Errorf("%s: %+v", x.Name, tc)
		}
		attributes(x)
		for _, a := range x.Attributes {
			if strings.Contains(declaration, `"`+strings.ToLower(a.Name)+`"`) {
				t.Errorf("%s.%s is in declaration.schema.json", x.Name, a.Name)
			}
		}
	}
	// An id above the global attributes' is not one of them.
	if _, ok := schema.GlobalAttributeID("WagoTravelTimeUp"); ok {
		t.Error("a vendor's attribute is a global one")
	}
}
