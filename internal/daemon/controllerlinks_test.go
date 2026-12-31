// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/controllerapi"
)

// TestControllerPagesLinks: the pages link a switch with a light on the daemon's
// controller. The link is a Binding a /ws client reads on the switch, and it goes
// with the link's removal.
func TestControllerPagesLinks(t *testing.T) {
	e := newPagesEnv(t, Config{WebAdmin: true})
	dimmer, err := device.NewDimmerSwitch(e.ctx, device.Options{Surface: matter16, StableKey: device.StringKey("dimmer"), Name: "Dimmer"})
	if err != nil {
		t.Fatal(err)
	}
	light, err := device.NewDimmableLight(e.ctx, device.Options{Surface: matter16, StableKey: device.StringKey("light"), Name: "Light"})
	if err != nil {
		t.Fatal(err)
	}
	commission := func(ep node.Endpoint, discriminator uint16) uint64 {
		t.Helper()
		dev := e.site.AddDevice(fabrictest.Topology{Bridged: []node.Endpoint{ep}, Configure: func(cfg *node.Config) {
			cfg.Commissioning.Discriminator = discriminator
		}})
		payload, err := dev.Node().SetupPayload()
		if err != nil {
			t.Fatal(err)
		}
		n, err := e.ws.CommissionWithCode(e.ctx, payload.QR, true)
		if err != nil {
			t.Fatalf("commission_with_code: %v", err)
		}
		return n.NodeID
	}
	source := commission(dimmer, fabrictest.DefaultDiscriminator+1)
	target := commission(light, fabrictest.DefaultDiscriminator+2)
	number := func(ep interface {
		EndpointNumber() (datatype.EndpointNumber, bool)
	},
	) int {
		t.Helper()
		n, ok := ep.EndpointNumber()
		if !ok {
			t.Fatal("the device has no endpoint")
		}
		return int(n)
	}
	end := func(node uint64, ep int) string {
		return fmt.Sprintf(`"node_id_hex":"%016X","endpoint":%d`, node, ep)
	}
	link := `"source":{` + end(source, number(dimmer)) + `},"targets":[{` + end(target, number(light)) + `,"clusters_hex":["0x0006"]}]`

	var st struct {
		Capabilities struct {
			Links bool `json:"links"`
		} `json:"capabilities"`
	}
	e.json(http.MethodGet, "/controller/status", "", http.StatusOK, &st)
	if !st.Capabilities.Links {
		t.Fatal("the controller serves no links")
	}
	var plan struct {
		Plan    string `json:"plan"`
		Changes []any  `json:"changes"`
	}
	e.json(http.MethodPost, "/controller/links/plan", `{`+link+`}`, http.StatusOK, &plan)
	if len(plan.Changes) != 2 {
		t.Fatalf("plan %+v, want the grant and the binding", plan)
	}
	e.json(http.MethodPost, "/controller/links", `{"operation":"test-0001","plan":"`+plan.Plan+`",`+link+`}`, http.StatusOK, nil)
	e.waitLinks(1)
	bindings := fmt.Sprintf("%d/30/0", number(dimmer))
	if got := e.wsList(source, bindings); len(got) != 1 {
		t.Errorf("the switch's bindings over /ws: %v, want one", got)
	}

	e.json(http.MethodPost, "/controller/links/remove", `{"operation":"test-0002",`+link+`}`, http.StatusOK, nil)
	e.waitLinks(0)
	if got := e.wsList(source, bindings); len(got) != 0 {
		t.Errorf("the switch's bindings over /ws after the removal: %v", got)
	}
}

// waitLinks waits until the pages list n links, each of them working.
func (e *pagesEnv) waitLinks(n int) {
	e.t.Helper()
	var last []byte
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var list struct {
			Links []struct {
				Clusters []struct {
					State string `json:"state"`
				} `json:"clusters"`
			} `json:"links"`
		}
		_, last = e.call(http.MethodGet, "/controller/links", "")
		if err := json.Unmarshal(last, &list); err != nil {
			e.t.Fatalf("%v: %s", err, last)
		}
		working := 0
		for _, l := range list.Links {
			if len(l.Clusters) == 1 && l.Clusters[0].State == "ok" {
				working++
			}
		}
		if working == n && len(list.Links) == n {
			return
		}
	}
	e.t.Fatalf("no %d links: %s", n, last)
}

// wsList is a list attribute as a /ws client reads it from the device.
func (e *pagesEnv) wsList(nodeID uint64, path string) []any {
	e.t.Helper()
	v, err := e.ws.ReadAttribute(e.ctx, nodeID, path)
	if err != nil {
		e.t.Fatal(err)
	}
	list, ok := v[path].([]any)
	if !ok {
		e.t.Fatalf("%s is %T", path, v[path])
	}
	return list
}

// TestControllerPagesLinksAdmin: every route of the links is an admin's, the
// reading ones too: they tell which device controls which.
func TestControllerPagesLinksAdmin(t *testing.T) {
	e := newPagesEnv(t, Config{})
	for _, r := range [][2]string{
		{http.MethodGet, "/controller/links"},
		{http.MethodGet, "/controller/links/endpoints"},
		{http.MethodPost, "/controller/links/plan"},
		{http.MethodPost, "/controller/links"},
		{http.MethodPost, "/controller/links/remove"},
		{http.MethodPost, "/controller/links/check"},
		{http.MethodGet, "/controller/links/operations/test-0001"},
		{http.MethodDelete, "/controller/links/operations/test-0001"},
	} {
		body := ""
		if r[0] == http.MethodPost {
			body = "{}"
		}
		if status, out := e.call(r[0], r[1], body); status != http.StatusForbidden {
			t.Errorf("%s %s: %d, want 403: %s", r[0], r[1], status, out)
		}
	}
}

// TestThreadIdentity: what the pages are told of a stored dataset, and that one
// which cannot be trusted says nothing but that.
func TestThreadIdentity(t *testing.T) {
	channel, timestamp, invalid := uint16(15), uint64(1<<16), uint64(math.MaxUint64)
	if threadIdentity(nil) != nil {
		t.Error("a Wi-Fi entry has a dataset")
	}
	for name, d := range map[string]controllerapi.DatasetIdentity{
		"unreadable": {Unreadable: true},
		"damaged":    {Damaged: true},
	} {
		if got := threadIdentity(&d); *got != (fabricui.ThreadDatasetIdentity{Damaged: true}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	got := threadIdentity(&controllerapi.DatasetIdentity{Channel: &channel, ExtPANID: "1111111122222222", ActiveTimestamp: &timestamp})
	if got.Damaged || got.Channel != &channel || got.PANID != nil || got.ExtPANID != "1111111122222222" || got.ActiveTimestamp != &timestamp {
		t.Errorf("%+v", got)
	}
	if got := threadIdentity(&controllerapi.DatasetIdentity{ActiveTimestamp: &invalid}); got.ActiveTimestamp != nil {
		t.Errorf("an invalid timestamp is told: %d", *got.ActiveTimestamp)
	}
}
