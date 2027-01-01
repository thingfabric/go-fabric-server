// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric-server/protocol"
)

// The client's own tests: a scripted server in place of the daemon, so the
// package's coverage does not rest on the halves' integration tests. The
// server answers each command from a table and records what it was sent; the
// tests compare both.

// request is one command the fake server received.
type request struct {
	Command string          `json:"command"`
	Args    json.RawMessage `json:"args"`
	ID      json.RawMessage `json:"message_id"`
}

// fake is a scripted server: first is its first frame, answers the result
// per command (absent is null), fails the commands answered with an
// error, events the frames pushed before each answer.
type fake struct {
	first   string
	answers map[string]string
	fails   map[string]string
	events  []string
	path    string // the path the client asked for
	auth    string // its Authorization header

	mu   sync.Mutex
	reqs []request
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.path, f.auth = r.URL.Path, r.Header.Get("Authorization")
	f.mu.Unlock()
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ctx := r.Context()
	if ws.Write(ctx, websocket.MessageText, []byte(f.first)) != nil {
		return
	}
	for {
		_, b, err := ws.Read(ctx)
		if err != nil {
			return
		}
		var req request
		if json.Unmarshal(b, &req) != nil {
			continue
		}
		f.mu.Lock()
		f.reqs = append(f.reqs, req)
		f.mu.Unlock()
		if req.Command == "silent" {
			continue
		}
		if req.Command == "hang_up" {
			_ = ws.Close(websocket.StatusNormalClosure, "")
			return
		}
		for _, e := range f.events {
			_ = ws.Write(ctx, websocket.MessageText, []byte(e))
		}
		// A frame the reader skips: neither an event nor an answer.
		_ = ws.Write(ctx, websocket.MessageText, []byte(`{"note":1}`))
		f.mu.Lock()
		answer := `{"message_id":` + string(req.ID) + `,"result":` + or(f.answers[req.Command], "null") + `}`
		if d, ok := f.fails[req.Command]; ok {
			answer = `{"message_id":` + string(req.ID) + `,"error_code":` + d + `}`
		}
		f.mu.Unlock()
		if ws.Write(ctx, websocket.MessageText, []byte(answer)) != nil {
			return
		}
	}
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// answer sets the result of command.
func (f *fake) answer(command, result string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[command] = result
}

// dialled is the path and the Authorization header of the last dial.
func (f *fake) dialled() (path, auth string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.path, f.auth
}

// last is the last request of command.
func (f *fake) last(t *testing.T, command string) request {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.reqs) - 1; i >= 0; i-- {
		if f.reqs[i].Command == command {
			return f.reqs[i]
		}
	}
	t.Fatalf("the server got no %s", command)
	return request{}
}

func serve(t *testing.T, f *fake) string {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// sameJSON compares two JSON documents by value.
func sameJSON(t *testing.T, what string, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %s: %v", what, got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: want %s: %v", what, want, err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if !bytes.Equal(gb, wb) {
		t.Errorf("%s: args %s, want %s", what, gb, wb)
	}
}

const serverInfo = `{"fabric_id":1,"compressed_fabric_id":2,"schema_version":11,"min_supported_schema_version":11,"sdk_version":"v-test","capabilities":["a"]}`

// TestControllerCommands: Dial reads server_info, sends the token and
// start_listening; each typed method sends its command with its
// arguments and decodes the answer; events arrive in order.
func TestControllerCommands(t *testing.T) {
	f := &fake{
		first: serverInfo,
		answers: map[string]string{
			"start_listening":               `[{"node_id":7,"available":true,"attributes":{"0/40/1":"v"}}]`,
			"get_nodes":                     `[{"node_id":7}]`,
			"get_node":                      `{"node_id":7}`,
			"commission_with_code":          `{"node_id":8}`,
			"commission_on_network":         `{"node_id":9}`,
			"discover_commissionable_nodes": `[{"instance_name":"x"}]`,
			"read_attribute":                `{"1/6/0":true}`,
			"write_attribute":               `[{"Path":{"EndpointId":1,"ClusterId":6,"AttributeId":0},"Status":0}]`,
			"write_atomic_attribute":        `[{"Path":{"EndpointId":1,"ClusterId":513,"AttributeId":80},"Status":0}]`,
			"device_command":                `{"x":1}`,
			"read":                          `{"attributes":{"1/6/0":true},"events":[]}`,
			"subscribe":                     `{"subscription_id":3,"attributes":{}}`,
			"ping_node":                     `{"fe80::1":true}`,
			"get_node_ip_addresses":         `["fe80::1"]`,
			"open_commissioning_window":     `{"setup_pin_code":1}`,
			"get_matter_fabrics":            `[{"fabric_index":1}]`,
			"get_all_credentials":           `{"wifi":[]}`,
			"get_fabric_label":              `{"fabric_label":"home"}`,
			"get_loglevel":                  `{"console_loglevel":"info"}`,
			"set_loglevel":                  `{"console_loglevel":"debug"}`,
			"diagnostics":                   `{"info":{}}`,
		},
		events: []string{`{"event":"node_updated","data":{"node_id":7}}`},
	}
	ctx := testCtx(t)
	c, err := Dial(ctx, serve(t, f)+"/ws", Options{Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if path, auth := f.dialled(); auth != "Bearer tok" || path != "/ws" {
		t.Fatalf("dialled %s with %q", path, auth)
	}
	if c.ServerInfo().SchemaVersion != 11 || c.ServerInfo().SDKVersion != "v-test" {
		t.Fatalf("server_info %+v", c.ServerInfo())
	}
	if n := c.Nodes(); len(n) != 1 || n[0].NodeID != 7 || n[0].Attributes["0/40/1"] != "v" {
		t.Fatalf("nodes %+v", n)
	}
	select {
	case e := <-c.Events():
		if e.Event != "node_updated" || string(e.Data) != `{"node_id":7}` {
			t.Fatalf("event %+v", e)
		}
	case <-ctx.Done():
		t.Fatal("no event")
	}

	check := func(command, args string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		r := f.last(t, command)
		if args == "" {
			if r.Args != nil {
				t.Errorf("%s: args %s, want none", command, r.Args)
			}
			return
		}
		sameJSON(t, command, r.Args, args)
	}
	nodes, err := c.GetNodes(ctx, true)
	check("get_nodes", `{"only_available":true}`, err)
	if len(nodes) != 1 || nodes[0].NodeID != 7 {
		t.Errorf("get_nodes %+v", nodes)
	}
	n, err := c.GetNode(ctx, 7)
	check("get_node", `{"node_id":7}`, err)
	if n.NodeID != 7 {
		t.Errorf("get_node %+v", n)
	}
	n, err = c.CommissionWithCode(ctx, "MT:X", true)
	check("commission_with_code", `{"code":"MT:X","network_only":true}`, err)
	if n.NodeID != 8 {
		t.Errorf("commission_with_code %+v", n)
	}
	_, err = c.CommissionOnNetwork(ctx, 20202021, 0, 0, "")
	check("commission_on_network", `{"setup_pin_code":20202021,"filter_type":0}`, err)
	n, err = c.CommissionOnNetwork(ctx, 20202021, 2, 3840, "fe80::1")
	check("commission_on_network", `{"setup_pin_code":20202021,"filter_type":2,"filter":3840,"ip_addr":"fe80::1"}`, err)
	if n.NodeID != 9 {
		t.Errorf("commission_on_network %+v", n)
	}
	_, err = c.CommissionWithCodeAndTerms(ctx, "MT:X", false, Terms{Version: 2, Acknowledgements: 3})
	check("commission_with_code", `{"code":"MT:X","network_only":false,"tc_version":2,"tc_acknowledgements":3}`, err)
	_, err = c.CommissionOnNetworkWithTerms(ctx, 20202021, 0, 0, "", Terms{Version: 2, Acknowledgements: 0})
	check("commission_on_network", `{"setup_pin_code":20202021,"filter_type":0,"tc_version":2,"tc_acknowledgements":0}`, err)
	found, err := c.Discover(ctx)
	check("discover_commissionable_nodes", "", err)
	if len(found) != 1 {
		t.Errorf("discover %+v", found)
	}
	_, err = c.ReadAttribute(ctx, 7, "1/6/0")
	check("read_attribute", `{"node_id":7,"attribute_path":"1/6/0"}`, err)
	attrs, err := c.ReadAttribute(ctx, 7, "1/6/0", "1/6/1")
	check("read_attribute", `{"node_id":7,"attribute_path":["1/6/0","1/6/1"]}`, err)
	if attrs["1/6/0"] != true {
		t.Errorf("read_attribute %+v", attrs)
	}
	wr, err := c.WriteAttribute(ctx, 7, "1/6/16385", 5)
	check("write_attribute", `{"node_id":7,"attribute_path":"1/6/16385","value":5}`, err)
	if len(wr) != 1 || wr[0].Path.ClusterID != 6 {
		t.Errorf("write_attribute %+v", wr)
	}
	version := uint32(4)
	wr, err = c.WriteAtomicAttribute(ctx, 7, "1/513/80", []any{}, WriteAtomicOptions{DataVersion: &version})
	check("write_atomic_attribute", `{"node_id":7,"attribute_path":"1/513/80","value":[],"data_version":4}`, err)
	if len(wr) != 1 || wr[0].Path.AttributeID != 80 {
		t.Errorf("write_atomic_attribute %+v", wr)
	}
	_, err = c.WriteAtomicAttribute(ctx, 7, "1/513/80", []any{}, WriteAtomicOptions{
		SkipDataVersionCheck: true, IgnoreDataVersionMismatch: true, TimedRequestTimeout: time.Microsecond, AtomicTimeout: 5*time.Second + time.Microsecond,
	})
	check("write_atomic_attribute", `{"node_id":7,"attribute_path":"1/513/80","value":[],"skip_data_version_check":true,"ignore_data_version_mismatch":true,"timed_request_timeout_ms":1,"atomic_timeout_ms":5001}`, err)
	raw, err := c.DeviceCommand(ctx, 7, 1, 6, "On", nil)
	check("device_command", `{"node_id":7,"endpoint_id":1,"cluster_id":6,"command_name":"On","payload":{}}`, err)
	if string(raw) != `{"x":1}` {
		t.Errorf("device_command %s", raw)
	}
	_, err = c.DeviceCommand(ctx, 7, 1, 8, "MoveToLevel", map[string]any{"level": 1})
	check("device_command", `{"node_id":7,"endpoint_id":1,"cluster_id":8,"command_name":"MoveToLevel","payload":{"level":1}}`, err)
	_, err = c.Read(ctx, 7, nil, nil)
	check("read", `{"node_id":7}`, err)
	rep, err := c.Read(ctx, 7, []string{"1/6/0"}, []string{"0/40/0"})
	check("read", `{"node_id":7,"attribute_paths":["1/6/0"],"event_paths":[{"path":"0/40/0"}]}`, err)
	if rep.Attributes["1/6/0"] != true {
		t.Errorf("read %+v", rep)
	}
	rep, err = c.Subscribe(ctx, 7, []string{"1/6/0"}, 1, 10)
	check("subscribe", `{"node_id":7,"attribute_paths":["1/6/0"],"min_interval":1,"max_interval":10}`, err)
	if rep.SubscriptionID != 3 {
		t.Errorf("subscribe %+v", rep)
	}
	check("unsubscribe", `{"node_id":7,"subscription_id":3}`, c.Unsubscribe(ctx, 7, 3))
	check("remove_node", `{"node_id":7}`, c.RemoveNode(ctx, 7))
	check("remove_node", `{"node_id":7,"forget":true}`, c.ForgetNode(ctx, 7))
	check("update_operational_certificate", `{"node_id":7}`, c.UpdateOperationalCertificate(ctx, 7))
	check("interview_node", `{"node_id":7}`, c.InterviewNode(ctx, 7))
	ping, err := c.PingNode(ctx, 7)
	check("ping_node", `{"node_id":7}`, err)
	if !ping["fe80::1"] {
		t.Errorf("ping_node %+v", ping)
	}
	f.answer("ping_node", `[{"ip":"fe80::1","port":5540,"reachable":true,"round_trip_ms":1.5}]`)
	pr, err := c.PingNodeAddresses(ctx, 7, 3)
	check("ping_node", `{"node_id":7,"details":true,"attempts":3}`, err)
	if len(pr) != 1 || pr[0].RoundTripMS == nil || *pr[0].RoundTripMS != 1.5 {
		t.Errorf("ping_node details %+v", pr)
	}
	_, err = c.PingNodeAddresses(ctx, 7, 0)
	check("ping_node", `{"node_id":7,"details":true}`, err)
	ips, err := c.GetNodeIPAddresses(ctx, 7)
	check("get_node_ip_addresses", `{"node_id":7}`, err)
	if len(ips) != 1 {
		t.Errorf("get_node_ip_addresses %v", ips)
	}
	_, err = c.OpenCommissioningWindow(ctx, 7, 300)
	check("open_commissioning_window", `{"node_id":7,"timeout":300}`, err)
	f.answer("open_commissioning_window", `{"setup_pin_code":null,"setup_manual_code":null,"setup_qr_code":null,"discriminator":null,"vendor_id":65521,"product_id":null,"commissioning_timeout":300}`)
	bw, err := c.OpenBasicCommissioningWindow(ctx, 7, 300)
	check("open_commissioning_window", `{"node_id":7,"timeout":300,"basic":true}`, err)
	if bw.VendorID == nil || *bw.VendorID != 65521 || bw.ProductID != nil || bw.CommissioningTimeout != 300 {
		t.Errorf("open_commissioning_window basic %+v", bw)
	}
	_, err = c.GetMatterFabrics(ctx, 7)
	check("get_matter_fabrics", `{"node_id":7}`, err)
	check("remove_matter_fabric", `{"node_id":7,"fabric_index":2}`, c.RemoveMatterFabric(ctx, 7, 2))
	check("set_wifi_credentials", `{"ssid":"s","credentials":"p"}`, c.SetWifiCredentials(ctx, "s", "p"))
	check("set_thread_dataset", `{"dataset":"0e08"}`, c.SetThreadDataset(ctx, "0e08"))
	_, err = c.GetAllCredentials(ctx)
	check("get_all_credentials", "", err)
	check("set_default_fabric_label", `{"label":"home"}`, c.SetDefaultFabricLabel(ctx, "home"))
	label, err := c.GetFabricLabel(ctx)
	check("get_fabric_label", "", err)
	if label != "home" {
		t.Errorf("get_fabric_label %q", label)
	}
	lv, err := c.GetLogLevel(ctx)
	check("get_loglevel", "", err)
	if lv.Console != "info" {
		t.Errorf("get_loglevel %+v", lv)
	}
	lv, err = c.SetLogLevel(ctx, "debug")
	check("set_loglevel", `{"console_loglevel":"debug"}`, err)
	if lv.Console != "debug" {
		t.Errorf("set_loglevel %+v", lv)
	}
	d, err := c.Diagnostics(ctx)
	check("diagnostics", "", err)
	if _, ok := d["info"]; !ok {
		t.Errorf("diagnostics %v", d)
	}
}

// TestCallErrors: an error frame is a *protocol.Error; a numeric message
// id is matched by its literal; the context ends a wait unanswered; a
// result that does not decode is an error; after the server hangs up
// Done is closed and a call is ErrClosed.
func TestCallErrors(t *testing.T) {
	f := &fake{
		first:   serverInfo,
		answers: map[string]string{"get_node": `"not a node"`},
		fails:   map[string]string{"remove_node": `5,"details":"Node 7 does not exist"`},
	}
	ctx := testCtx(t)
	c, err := Dial(ctx, serve(t, f), Options{NoListen: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	var perr *protocol.Error
	if err := c.RemoveNode(ctx, 7); !errors.As(err, &perr) || perr.ErrorCode != 5 || perr.Details != "Node 7 does not exist" {
		t.Fatalf("remove_node: %v", err)
	}
	if _, err := c.GetNode(ctx, 7); err == nil {
		t.Fatal("a result that is not a node decoded")
	}
	// A numeric message id: the fake echoes it, the reader matches 42.
	raw, err := c.SendRaw(ctx, "42", []byte(`{"message_id":42,"command":"get_fabric_label"}`))
	if err != nil || string(raw) != "null" {
		t.Fatalf("numeric id: %s %v", raw, err)
	}
	if _, err := c.CallRaw(ctx, "bad", func() {}); err == nil {
		t.Fatal("arguments that do not encode were sent")
	}
	// A command the server never answers: the context ends the wait.
	cctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := c.SendRaw(cctx, "x", []byte(`{"message_id":"x","command":"silent"}`)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unanswered: %v", err)
	}
	if err := c.Call(ctx, "hang_up", nil, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("hang_up: %v", err)
	}
	select {
	case <-c.Done():
	case <-ctx.Done():
		t.Fatal("Done not closed after the server hung up")
	}
	if err := c.Call(ctx, "get_nodes", nil, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("after the end: %v", err)
	}
}

// TestDroppedEvents: an event that finds the buffer full is dropped and
// counted.
func TestDroppedEvents(t *testing.T) {
	f := &fake{first: serverInfo, events: []string{`{"event":"a"}`, `{"event":"b"}`, `{"event":"c"}`}}
	ctx := testCtx(t)
	c, err := Dial(ctx, serve(t, f), Options{NoListen: true, EventBuffer: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Call(ctx, "get_nodes", nil, nil); err != nil {
		t.Fatal(err)
	}
	if c.Dropped() != 2 {
		t.Fatalf("dropped %d, want 2", c.Dropped())
	}
	if e := <-c.Events(); e.Event != "a" {
		t.Fatalf("kept %+v", e)
	}
}

// TestDialRefusals: a refusal as the first frame is a *protocol.Error; a
// first frame that is not server_info, a failing start_listening and a
// server that does not answer the upgrade are errors.
func TestDialRefusals(t *testing.T) {
	ctx := testCtx(t)
	var perr *protocol.Error
	_, err := DialBridge(ctx, serve(t, &fake{first: `{"message_id":"","error_code":16,"details":"one bridge client at a time"}`}), Options{})
	if !errors.As(err, &perr) || perr.ErrorCode != 16 {
		t.Fatalf("refusal: %v", err)
	}
	if _, err := Dial(ctx, serve(t, &fake{first: `[1]`}), Options{}); err == nil || !strings.Contains(err.Error(), "server_info") {
		t.Fatalf("a first frame that is not server_info: %v", err)
	}
	if _, err := DialBridge(ctx, serve(t, &fake{first: `[1]`}), Options{}); err == nil || !strings.Contains(err.Error(), "server_info") {
		t.Fatalf("bridge: a first frame that is not server_info: %v", err)
	}
	fails := map[string]string{"start_listening": `3,"details":"no"`}
	if _, err := Dial(ctx, serve(t, &fake{first: serverInfo, fails: fails}), Options{}); !errors.As(err, &perr) {
		t.Fatalf("start_listening refused: %v", err)
	}
	if _, err := DialBridge(ctx, serve(t, &fake{first: `{}`, fails: fails}), Options{}); !errors.As(err, &perr) {
		t.Fatalf("bridge start_listening refused: %v", err)
	}
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	if _, err := Dial(ctx, "ws"+strings.TrimPrefix(plain.URL, "http"), Options{}); err == nil {
		t.Fatal("a server without the upgrade was dialled")
	}
	if _, err := DialBridge(ctx, "ws://h\x7f/bridge", Options{Node: "n"}); err == nil {
		t.Fatal("a URL that does not parse was dialled")
	}
	// The server closes before its first frame.
	closing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err == nil {
			_ = ws.Close(websocket.StatusNormalClosure, "")
		}
	}))
	defer closing.Close()
	if _, err := Dial(ctx, "ws"+strings.TrimPrefix(closing.URL, "http"), Options{}); err == nil {
		t.Fatal("a server that closed at once was dialled")
	}
}

// TestBridgeCommands: DialBridge reads the bridge half's server_info and
// the device dump; each host command sends its arguments.
func TestBridgeCommands(t *testing.T) {
	f := &fake{
		first: `{"bridge_schema_version":4,"sdk_version":"v-test","capabilities":["c"],"node":"n1"}`,
		answers: map[string]string{
			"start_listening": `{"devices":[{"key":"a","type":"OnOffLight","endpoint":3,"reachable":true}]}`,
			"declare":         `{"devices":[{"key":"a","action":"added","endpoint":3}],"removed":["b"]}`,
			"pairing_codes":   `{"qr_code":"MT:Q","manual_code":"123","window":"own","generation":2}`,
			"node_info":       `{"vendor_id":65521}`,
		},
	}
	ctx := testCtx(t)
	b, err := DialBridge(ctx, serve(t, f)+"/bridge", Options{Node: "n1"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	if path, _ := f.dialled(); path != "/bridge/n1" || b.Info().Node != "n1" || b.Info().BridgeSchemaVersion != 4 {
		t.Fatalf("dialled %s, info %+v", path, b.Info())
	}
	if d := b.Devices(); len(d) != 1 || d[0].Key != "a" || d[0].Endpoint == nil || *d[0].Endpoint != 3 {
		t.Fatalf("devices %+v", d)
	}
	check := func(command, args string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		sameJSON(t, command, f.last(t, command).Args, args)
	}
	res, err := b.Declare(ctx, map[string]any{"devices": []any{}})
	check("declare", `{"devices":[]}`, err)
	if len(res.Devices) != 1 || res.Devices[0].Action != "added" || len(res.Removed) != 1 {
		t.Errorf("declare %+v", res)
	}
	check("set", `{"device":"a","cluster":"onOff","patch":{"onOff":true}}`, b.Set(ctx, "a", "onOff", map[string]any{"onOff": true}))
	name, reach := "lamp", false
	check("host", `{"device":"a","name":"lamp","reachable":false}`, b.Host(ctx, HostStatement{Device: "a", Name: &name, Reachable: &reach}))
	check("remove", `{"device":"a"}`, b.Remove(ctx, "a"))
	check("forget", `{"device":"a"}`, b.Forget(ctx, "a"))
	check("result", `{"correlation":4,"ok":true}`, b.Result(ctx, 4, nil, nil))
	check("result", `{"correlation":5,"ok":true,"response":{"x":1}}`, b.Result(ctx, 5, map[string]any{"x": 1}, nil))
	status := 1
	check("result", `{"correlation":6,"error":{"status":1}}`, b.Result(ctx, 6, nil, &ResultError{Status: &status}))
	qr, manual, err := b.PairingCodes(ctx)
	if err != nil || f.last(t, "pairing_codes").Args != nil {
		t.Fatalf("pairing_codes: %v, args %s", err, f.last(t, "pairing_codes").Args)
	}
	if qr != "MT:Q" || manual != "123" {
		t.Errorf("pairing_codes %q %q", qr, manual)
	}
	w, err := b.Pairing(ctx)
	if err != nil || w.Window != "own" || w.Generation != 2 {
		t.Errorf("pairing %+v %v", w, err)
	}
	f.answer("pairing_codes", `{"qr_code":null,"manual_code":null,"window":"basic","generation":3}`)
	if qr, manual, err := b.PairingCodes(ctx); err != nil || qr != "" || manual != "" {
		t.Errorf("pairing_codes of another window: %q %q %v", qr, manual, err)
	}
	info, err := b.NodeInfo(ctx)
	if err != nil || fmt.Sprint(info["vendor_id"]) != "65521" {
		t.Errorf("node_info %+v %v", info, err)
	}
}

// TestUnixSocket: a "unix:" URL dials the socket and asks for /ws, or
// /bridge/<key> with Options.Node.
func TestUnixSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix sockets in the test's temporary directory on Windows")
	}
	f := &fake{first: serverInfo}
	sock := filepath.Join(t.TempDir(), "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("no Unix socket here: %v", err)
	}
	srv := &http.Server{Handler: f, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	ctx := testCtx(t)
	c, err := Dial(ctx, "unix:"+sock, Options{NoListen: true})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	if path, _ := f.dialled(); path != "/ws" {
		t.Fatalf("asked for %s", path)
	}
	b, err := DialBridge(ctx, "unix:"+sock, Options{NoListen: true, Node: "n1"})
	if err != nil {
		t.Fatal(err)
	}
	_ = b.Close()
	if path, _ := f.dialled(); path != "/bridge/n1" {
		t.Fatalf("asked for %s", path)
	}
}
