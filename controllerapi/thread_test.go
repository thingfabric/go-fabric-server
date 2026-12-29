// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/netip"
	"strings"
	"testing"
	"time"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/protocol"

	"thingfabric.dev/go-fabric/client/discovery"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/mdns"
	"thingfabric.dev/go-fabric/thread/otbr"
	"thingfabric.dev/go-fabric/thread/otbr/otbrtest"
)

// lanConn is a LAN nobody answers on, but for what the test announces.
type lanConn struct{ out chan mdns.QueryResponse }

func (c lanConn) Send([]byte) error                    { return nil }
func (c lanConn) Responses() <-chan mdns.QueryResponse { return c.out }
func (c lanConn) Close() error                         { return nil }

// meshcopAnnouncement is the mDNS response of a border router at 127.0.0.1.
func meshcopAnnouncement(t *testing.T, xa, xp, networkName string) []byte {
	t.Helper()
	name := func(labels ...string) []byte {
		var b []byte
		for _, l := range labels {
			b = append(append(b, byte(len(l))), l...)
		}
		return append(b, 0)
	}
	raw := func(s string) string {
		b, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const typeA, typeTXT, typeSRV, classFlush, ttl = 1, 16, 33, 0x8001, 4500
	instance, host := name("BR", "_meshcop", "_udp", "local"), name("br", "local")
	var txt []byte
	for _, kv := range []string{"xa=" + raw(xa), "xp=" + raw(xp), "nn=" + networkName} {
		txt = append(append(txt, byte(len(kv))), kv...)
	}
	msg := []byte{0, 0, 0x84, 0, 0, 0, 0, 3, 0, 0, 0, 0} // a response with three answers
	record := func(owner []byte, typ uint16, data []byte) {
		msg = append(msg, owner...)
		msg = binary.BigEndian.AppendUint16(msg, typ)
		msg = binary.BigEndian.AppendUint16(msg, classFlush)
		msg = binary.BigEndian.AppendUint32(msg, ttl)
		msg = binary.BigEndian.AppendUint16(msg, uint16(len(data)))
		msg = append(msg, data...)
	}
	record(instance, typeSRV, append([]byte{0, 0, 0, 0, 0xC0, 0x02}, host...))
	record(instance, typeTXT, txt)
	record(host, typeA, []byte{127, 0, 0, 1})
	return msg
}

// TestThreadCommands: the border router DNS-SD announces is listed, its network's
// diagnostics are read over its REST API and answered, and the connection that
// asked hears each batch, the other one none.
func TestThreadCommands(t *testing.T) {
	const network = "1122334455667788"
	br := otbrtest.New(otbrtest.Options{Active: unhex(t, otbrtest.DatasetActiveHex)})
	t.Cleanup(br.Close)
	lan := lanConn{make(chan mdns.QueryResponse)}
	e := newEnv(t, envOptions{configure: func(cfg *controller.Config) {
		cfg.Names = func(log *slog.Logger) (*discovery.Names, error) { return discovery.NewNames(lan, log), nil }
		cfg.ThreadDiagnostics.Transports = []controller.ThreadDiagnosticsTransport{otbr.DiagnosticsTransport(otbr.DiagnosticsConfig{
			Port: br.Port(), AllowAddress: func(a netip.Addr) bool { return a.IsLoopback() },
		})}
	}})
	other := e.dial(fsclient.Options{})
	lan.out <- mdns.QueryResponse{Msg: meshcopAnnouncement(t, "0011223344556601", network, "TestNet")}

	var routers []struct {
		ExtAddressHex, ExtendedPanIDHex, NetworkName, Hostname string
		Addresses, Sources                                     []string
		MeshcopPort                                            int
		LastSeen                                               int64
	}
	for deadline := time.Now().Add(30 * time.Second); len(routers) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no border router")
		}
		if err := e.client.Call(e.ctx, "get_thread_border_routers", nil, &routers); err != nil {
			t.Fatal(err)
		}
	}
	if r := routers[0]; r.ExtAddressHex != "0011223344556601" || r.ExtendedPanIDHex != network || r.NetworkName != "TestNet" || r.MeshcopPort != 0xC002 ||
		strings.Join(r.Addresses, " ") != "127.0.0.1" || strings.Join(r.Sources, " ") != "meshcop" || r.LastSeen == 0 {
		t.Errorf("border router %+v", r)
	}

	type batch struct {
		ExtPanIDHex, NetworkName, Source, PartialReason string
		CollectedAt                                     int64
		Nodes                                           []map[string]json.RawMessage
		ExpiresInMs                                     *int64
	}
	check := func(what string, b batch) {
		t.Helper()
		if b.ExtPanIDHex != network || b.NetworkName != "TestNet" || b.Source != "otbr-rest" || b.PartialReason != "" || b.CollectedAt == 0 || len(b.Nodes) != 5 {
			t.Fatalf("%s: %+v", what, b)
		}
		if b.ExpiresInMs == nil || *b.ExpiresInMs <= 0 || *b.ExpiresInMs > time.Hour.Milliseconds() {
			t.Errorf("%s: expires in %v", what, b.ExpiresInMs)
		}
		if got := string(b.Nodes[0]["extMacAddress"]); got != `"0011223344556602"` {
			t.Errorf("%s: the first node is %s", what, got)
		}
	}
	var one batch
	if err := e.client.Call(e.ctx, "get_thread_diagnostics", map[string]any{"ext_pan_id": network}, &one); err != nil {
		t.Fatal(err)
	}
	check("get_thread_diagnostics", one)
	var told batch
	decode(t, e.waitEvent(e.client, "thread_diagnostics_updated", func(raw json.RawMessage) bool { return !strings.Contains(string(raw), "partialReason") }), &told)
	check("thread_diagnostics_updated", told)
	var all []batch
	if err := e.client.Call(e.ctx, "get_thread_diagnostics", nil, &all); err != nil || len(all) != 1 {
		t.Fatalf("all networks: %d, %v", len(all), err)
	}
	check("all networks", all[0])
	wantCode(t, e.client.Call(e.ctx, "get_thread_diagnostics", map[string]any{"ext_pan_id": "12"}, nil), protocol.InvalidArguments, `Invalid ext_pan_id "12": expected 16 hex characters`)

	wantCode(t, e.client.Call(e.ctx, "get_thread_diagnostics", map[string]any{"ext_pan_id": nil}, nil), protocol.InvalidArguments, `Invalid ext_pan_id "null": expected 16 hex characters`)

	// The other connection asked for nothing yet; what it was sent precedes the
	// answer to its request.
	if _, err := other.GetNodes(e.ctx, false); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case ev := <-other.Events():
			if ev.Event == "thread_diagnostics_updated" {
				t.Error("a connection that never asked hears thread_diagnostics_updated")
			}
			continue
		default:
		}
		break
	}
	// It asks, also when the request is refused.
	wantCode(t, other.Call(e.ctx, "get_thread_diagnostics", map[string]any{"ext_pan_id": "x"}, nil), protocol.InvalidArguments, "expected 16 hex characters")
	if err := e.client.Call(e.ctx, "get_thread_diagnostics", map[string]any{"ext_pan_id": network, "force": true}, nil); err != nil {
		t.Fatal(err)
	}
	e.waitEvent(other, "thread_diagnostics_updated", nil)
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.TrimSpace(s))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestThreadDiagnosticsOff: without a way to ask a border router the border
// routers are listed all the same, and the diagnostics are null and the empty
// list.
func TestThreadDiagnosticsOff(t *testing.T) {
	e := newEnv(t, envOptions{})
	for _, tc := range []struct {
		command string
		args    map[string]any
		want    string
	}{
		{"get_thread_border_routers", nil, "[]"},
		{"get_thread_diagnostics", nil, "[]"},
		{"get_thread_diagnostics", map[string]any{"force": true}, "[]"},
		{"get_thread_diagnostics", map[string]any{"ext_pan_id": "1122334455667788"}, "null"},
	} {
		raw := json.RawMessage("unset")
		if err := e.client.Call(e.ctx, tc.command, tc.args, &raw); err != nil || string(raw) != tc.want {
			t.Errorf("%s %v: %s, %v, want %s", tc.command, tc.args, raw, err, tc.want)
		}
	}
}
