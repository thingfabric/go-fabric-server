// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"

	accountlogindef "thingfabric.dev/go-fabric/cluster/spec/accountlogin"
	contentcontroldef "thingfabric.dev/go-fabric/cluster/spec/contentcontrol"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestRefusedValuesNotLogged: the log line of a refused request names the
// command and the member, never the value; the client gets the whole text.
func TestRefusedValuesNotLogged(t *testing.T) {
	const secret = "73519246"
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		s := New(Options{Surface: matter16, Logger: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))})
		k := listening(t, s)
		declareLocal(t, s, `{"devices":[{"key":"a","type":"OnOffLight","clusters":{"FixedLabel":{}}}]}`)
		pend := func(id uint64, cluster datatype.ClusterID, cmd datatype.CommandID) {
			s.pending[id] = &pending{correlation: id, what: "command", done: make(chan outcome, 1), decode: kits[cluster].responseDecoder(cmd)}
		}
		pend(1, accountlogindef.ClusterID, accountlogindef.CmdGetSetupPin)
		pend(2, contentcontroldef.ClusterID, contentcontroldef.CmdResetPin)
		lock := `{"devices":[{"key":"l","type":"DoorLock","clusters":{"DoorLock":{"initial":{"aliroGroupResolvingKey":`
		for _, c := range []struct{ command, args, member string }{
			{"result", `{"correlation":1,"ok":true,"response":{"setupPin":` + secret + `}}`, "response"},
			{"result", `{"correlation":2,"ok":true,"response":{"pinCode":` + secret + `}}`, "response"},
			{"declare", lock + secret + `}}}}]}`, "aliroGroupResolvingKey"},
			{"declare", lock + `[` + secret + `]}}}}]}`, "aliroGroupResolvingKey"},
			{"set", `{"device":"a","cluster":"FixedLabel","patch":{"labelList":` + secret + `}}`, "labelList"},
		} {
			logs.Reset()
			var perr *protocol.Error
			if c.command == "declare" {
				// Past the node, which this server has none of.
				cl := &call{req: protocol.Request{Command: c.command}}
				devs, err := s.decodeDeclaration(t.Context(), json.RawMessage(c.args))
				if err != nil {
					t.Fatal(err)
				}
				perr = cl.refuse(devs[0].refused)
				logs.WriteString(loggedDetails(perr.Details, cl.cause))
			} else {
				s.conn.answer(t.Context(), []byte(`{"message_id":"m","command":"`+c.command+`","args":`+c.args+`}`), func() {})
				synctest.Wait()
				perr = &protocol.Error{}
				if err := json.Unmarshal([]byte(<-k.frames), perr); err != nil {
					t.Fatal(err)
				}
			}
			if perr.ErrorCode != protocol.InvalidArguments || !strings.Contains(perr.Details, secret) {
				t.Errorf("%s: the client got %+v, want the whole text", c.args, perr)
			}
			if out := logs.String(); strings.Contains(out, secret) || !strings.Contains(out, redacted) || !strings.Contains(out, c.member) {
				t.Errorf("%s: logged %s", c.args, out)
			}
		}
	})
}
