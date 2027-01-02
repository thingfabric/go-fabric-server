// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric-server/bridgeapi"
)

// rawBridge is a client that does not wait for the answer of one request
// before it sends the next.
type rawBridge struct {
	e  *env
	ws *websocket.Conn
	id int
}

// rawBridge connects in place of e.host, which it closes.
func (e *env) rawBridge() *rawBridge {
	e.t.Helper()
	_ = e.host.Close()
	for e.br.HasClient() {
		time.Sleep(time.Millisecond)
	}
	ws, resp, err := websocket.Dial(e.ctx, e.base+"/bridge", nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = ws.CloseNow() })
	r := &rawBridge{e: e, ws: ws}
	r.read() // server_info
	return r
}

func (r *rawBridge) send(command, args string) string {
	r.e.t.Helper()
	r.id++
	id := fmt.Sprint(r.id)
	if err := r.ws.Write(r.e.ctx, websocket.MessageText, fmt.Appendf(nil, `{"message_id":%q,"command":%q,"args":%s}`, id, command, args)); err != nil {
		r.e.t.Fatal(err)
	}
	return id
}

// rawReply is a response frame.
type rawReply struct {
	MessageID string          `json:"message_id"`
	Result    json.RawMessage `json:"result"`
	ErrorCode *int            `json:"error_code"`
	Details   string          `json:"details"`
}

func (r *rawBridge) read() rawReply {
	r.e.t.Helper()
	_, raw, err := r.ws.Read(r.e.ctx)
	if err != nil {
		r.e.t.Fatal(err)
	}
	var m rawReply
	if err := json.Unmarshal(raw, &m); err != nil {
		r.e.t.Fatal(err)
	}
	return m
}

// onOff is what the node serves of the lamp.
func (r *rawBridge) onOff() bool {
	r.e.t.Helper()
	r.send("start_listening", `{}`)
	var res struct {
		Devices []struct {
			Clusters struct{ OnOff struct{ OnOff bool } }
		}
	}
	if err := json.Unmarshal(r.read().Result, &res); err != nil || len(res.Devices) != 1 {
		r.e.t.Fatalf("dump: %+v %v", res, err)
	}
	return res.Devices[0].Clusters.OnOff.OnOff
}

// TestStatementsInArrivalOrder: what a client states without waiting for each
// answer takes effect in the order it sent it, also behind a declaration.
func TestStatementsInArrivalOrder(t *testing.T) {
	const lamp = `{"devices":[{"key":"lamp","type":"OnOffLight"}]}`
	t.Run("set after set", func(t *testing.T) {
		e := newEnv(t, bridgeapi.Options{})
		if _, err := e.host.Declare(e.ctx, doc(lamp)); err != nil {
			t.Fatal(err)
		}
		r := e.rawBridge()
		for round := range 30 {
			const n = 10
			release := e.br.HoldDeclarations()
			for i := range n {
				r.send("set", fmt.Sprintf(`{"device":"lamp","cluster":"OnOff","patch":{"onOff":%v}}`, i%2 == 0))
			}
			time.Sleep(5 * time.Millisecond)
			release()
			for range n {
				if m := r.read(); m.ErrorCode != nil {
					t.Fatalf("%+v", m)
				}
			}
			if r.onOff() {
				t.Fatalf("round %d: the lamp is on, the last set said off", round)
			}
		}
	})
	t.Run("set after its declaration", func(t *testing.T) {
		e := newEnv(t, bridgeapi.Options{})
		r := e.rawBridge()
		for range 30 {
			r.send("declare", lamp)
			r.send("set", `{"device":"lamp","cluster":"OnOff","patch":{"onOff":true}}`)
			r.send("remove", `{"device":"lamp"}`)
			r.send("forget", `{"device":"lamp"}`)
			for range 4 {
				if m := r.read(); m.ErrorCode != nil {
					t.Fatalf("%+v", m)
				}
			}
		}
	})
}
