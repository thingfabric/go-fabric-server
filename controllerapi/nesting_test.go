// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"thingfabric.dev/go-fabric/cluster/custom/unittesting"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/cluster/specserver"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/protocol"
)

// nested is a value of depth arrays, one in the other.
func nested(t *testing.T, depth int) client.Encodable {
	t.Helper()
	v, err := client.EncodeJSON(client.Field{}, []byte(strings.Repeat("[", depth)+strings.Repeat("]", depth)))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// nestingServer is UnitTesting whose listLongOctetString is value.
type nestingServer struct {
	contract.ClusterServer
	value atomic.Pointer[client.Encodable]
}

func (s *nestingServer) MatterRead(ctx context.Context, a datatype.AttributeID) (any, bool) {
	if a == unittesting.AttrListLongOctetString {
		return *s.value.Load(), true
	}
	return s.ClusterServer.MatterRead(ctx, a)
}

// TestDeeplyNestedAttribute: a device's attribute value that nests deeper
// than JSON can be written reaches the node's image over TCP, the transport
// with room for it, and the server goes on: the value is null in the node
// data, its neighbours keep theirs, and start_listening answers every client.
func TestDeeplyNestedAttribute(t *testing.T) {
	unit, err := specserver.New(unittesting.Definition, specserver.Selection{Attributes: []datatype.AttributeID{
		unittesting.AttrFloatSingle, unittesting.AttrListLongOctetString,
	}}, specserver.Config{Initial: map[datatype.AttributeID]any{
		unittesting.AttrFloatSingle:         float32(0),
		unittesting.AttrListLongOctetString: [][]byte{},
	}})
	if err != nil {
		t.Fatal(err)
	}
	srv := &nestingServer{ClusterServer: unit}
	set := func(depth int) { v := nested(t, depth); srv.value.Store(&v) }
	set(1)
	d, err := device.NewOnOffPlugInUnit(t.Context(), device.Options{Surface: matter16, StableKey: device.StringKey("nested:1"), Name: "nested"},
		onoffdef.Declare{}, device.HostServer(srv))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, envOptions{bridged: d, camera: true})
	id := e.commission().NodeID
	ep, ok := e.dev.EndpointOf("nested:1")
	if !ok {
		t.Fatal("the device has no endpoint")
	}
	n := e.ctrl.Registry().Commissioned()[0]
	path := fmt.Sprintf("%d/%d/%d", ep, unittesting.ClusterID, unittesting.AttrListLongOctetString)
	neighbour := fmt.Sprintf("%d/%d/%d", ep, unittesting.ClusterID, unittesting.AttrFloatSingle)
	// report has the device give the value at depth, and waits until the server
	// has told its clients.
	writes := 0
	report := func(depth int) {
		t.Helper()
		set(depth)
		large := true
		req := client.ReadRequest{IncludeKnownVersions: true}
		req.LargeMessage = &large
		req.Attributes = []client.AttributePath{client.AttributeAt(ep, unittesting.ClusterID, unittesting.AttrListLongOctetString)}
		rep, err := n.Read(e.ctx, req)
		if err != nil || len(rep.Attributes) != 1 {
			t.Fatalf("depth %d: %+v %v", depth, rep, err)
		}
		// The read's value is in the node's image; the server looks at the
		// cluster again once its data version moves, as a report of the write
		// has it.
		writes++
		if _, err := e.client.WriteAttribute(e.ctx, id, neighbour, float64(writes)); err != nil {
			t.Fatal(err)
		}
		flat := fmt.Sprintf("%q,[]]", path)
		e.waitEvent(e.client, "attribute_updated", func(raw json.RawMessage) bool {
			return strings.Contains(string(raw), strconv.Quote(path)) && strings.Contains(string(raw), flat) == (depth == 1)
		})
	}
	// 9,997 levels leave no room for a dump around the value, 9,998 none for
	// a node_updated, 9,999 none for an attribute_updated: encoding/json
	// writes 10,000.
	for _, depth := range []int{9997, 9998, 9999, 10000} {
		report(depth)
		c := e.dial(fsclient.Options{})
		var nodes []fsclient.Node
		if err := c.Call(e.ctx, "start_listening", nil, &nodes); err != nil {
			t.Fatalf("depth %d: start_listening: %v", depth, err)
		}
		if len(nodes) != 1 {
			t.Fatalf("depth %d: %d nodes", depth, len(nodes))
		}
		if v, ok := nodes[0].Attributes[path]; !ok || v != nil {
			t.Errorf("depth %d: the value is %.80v (%v), want null", depth, v, ok)
		}
		if v := nodes[0].Attributes[neighbour]; v == nil {
			t.Errorf("depth %d: the neighbour's value is gone", depth)
		}
		if _, err := c.GetNode(e.ctx, id); err != nil {
			t.Errorf("depth %d: get_node: %v", depth, err)
		}
		report(1)
	}
}

// TestImportTestNodeNesting: a dump whose value nests too deep to be written
// back is refused before anything is stored, and start_listening answers on.
func TestImportTestNodeNesting(t *testing.T) {
	e := newEnv(t, envOptions{})
	dump := func(depth int) string {
		return `{"data":{"node":{"node_id":1,"available":true,"attributes":{"1/6/0":true,"1/6/99":` +
			strings.Repeat("[", depth) + strings.Repeat("]", depth) + `}}}}`
	}
	if err := e.client.Call(e.ctx, "import_test_node", map[string]any{"dump": dump(64)}, nil); err != nil {
		t.Fatal(err)
	}
	for _, depth := range []int{65, 9995} {
		err := e.client.Call(e.ctx, "import_test_node", map[string]any{"dump": dump(depth)}, nil)
		wantCode(t, err, protocol.InvalidArguments, "nests deeper")
	}
	c := e.dial(fsclient.Options{})
	var nodes []json.RawMessage
	if err := c.Call(e.ctx, "start_listening", nil, &nodes); err != nil || len(nodes) != 1 {
		t.Fatalf("%d nodes, %v", len(nodes), err)
	}
}
