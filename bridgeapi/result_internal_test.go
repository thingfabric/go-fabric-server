// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	accountlogindef "thingfabric.dev/go-fabric/cluster/spec/accountlogin"
	doorlockdef "thingfabric.dev/go-fabric/cluster/spec/doorlock"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestResultStatusOutOfRange: a result whose status or cluster status is
// not a Matter status (0-255) is refused and the event stays pending,
// so a valid result still answers it.
func TestResultStatusOutOfRange(t *testing.T) {
	s := New(Options{Surface: matter16})
	p := &pending{correlation: 1, what: "write", done: make(chan outcome, 1)}
	s.pending[1] = p
	res := func(args string) *protocol.Error {
		_, err := cmdResult(context.Background(), s, &call{req: protocol.Request{Command: "result", Args: json.RawMessage(args)}})
		return err
	}
	for _, bad := range []string{
		`{"correlation":1,"error":{"status":300}}`,
		`{"correlation":1,"error":{"status":-1}}`,
		`{"correlation":1,"error":{"status":1,"cluster_status":256}}`,
	} {
		if err := res(bad); err == nil || err.ErrorCode != protocol.InvalidArguments {
			t.Fatalf("%s: %+v", bad, err)
		}
	}
	if err := res(`{"correlation":1,"error":{"status":135,"cluster_status":2}}`); err != nil {
		t.Fatalf("a valid result after the refusals: %v", err)
	}
	o := <-p.done
	if o.err == nil || *o.err.status != 135 || *o.err.clusterStatus != 2 {
		t.Fatalf("outcome %+v", o)
	}
}

// TestResultWithResponse: a command's result carries the host's
// response, checked against go-fabric's response type when it arrives: a
// member the type has no field for is refused and the event stays
// pending; a valid one answers it with the value decoded then, which the
// hook hands on without decoding again.
func TestResultWithResponse(t *testing.T) {
	s := New(Options{Surface: matter16})
	k := kits[accountlogindef.ClusterID]
	p := &pending{correlation: 2, what: "command", done: make(chan outcome, 1), decode: k.responseDecoder(accountlogindef.CmdGetSetupPin)}
	s.pending[2] = p
	res := func(args string) *protocol.Error {
		_, err := cmdResult(context.Background(), s, &call{req: protocol.Request{Command: "result", Args: json.RawMessage(args)}})
		return err
	}
	if err := res(`{"correlation":2,"ok":true,"response":{"pin":"1"}}`); err == nil || err.ErrorCode != protocol.InvalidArguments {
		t.Fatalf("unknown member: %+v", err)
	}
	if err := res(`{"correlation":2,"ok":true,"response":{"setupPin":"20202021"}}`); err != nil {
		t.Fatal(err)
	}
	o := <-p.done
	got, ok := o.response.(*accountlogindef.GetSetupPinResponse)
	if o.err != nil || !ok || got.SetupPin != "20202021" {
		t.Fatalf("outcome %+v", o)
	}
}

// result answers correlation id with the arguments args.
func result(s *Server, args string) *protocol.Error {
	_, err := cmdResult(context.Background(), s, &call{req: protocol.Request{Command: "result", Args: json.RawMessage(args)}})
	return err
}

// TestResultSaysWhatItAnswers: a result without ok, error or a command's
// response approves nothing: it is refused and the event stays pending. A
// response alone answers its command.
func TestResultSaysWhatItAnswers(t *testing.T) {
	s := New(Options{Surface: matter16})
	status := kits[doorlockdef.ClusterID].responseDecoder(doorlockdef.CmdLockDoor)
	for what, decode := range map[string]func(json.RawMessage) (any, error){"write": nil, "command": status} {
		p := &pending{correlation: 6, what: what, done: make(chan outcome, 1), decode: decode}
		s.pending[6] = p
		says := []string{`{"correlation":6}`, `{"correlation":6,"status":126}`, `{"correlation":6,"ok":null}`, `{"correlation":6,"ok":null,"error":null,"response":null}`}
		if what == "write" {
			says = append(says, `{"correlation":6,"response":{}}`)
		}
		for _, args := range says {
			if err := result(s, args); err == nil || err.ErrorCode != protocol.InvalidArguments || s.pending[6] != p {
				t.Fatalf("%s, %s: %+v", what, args, err)
			}
		}
	}
	p := s.pending[6]
	p.decode, p.done = kits[accountlogindef.ClusterID].responseDecoder(accountlogindef.CmdGetSetupPin), make(chan outcome, 1)
	if err := result(s, `{"correlation":6,"response":{"setupPin":"20202021"}}`); err != nil {
		t.Fatalf("a response alone: %+v", err)
	}
}

// TestResultResponseFreshPerAttempt: a refused response leaves nothing behind:
// the accepted one carries only its own members. Before, every attempt decoded
// into the invocation's one value, so a DaysMask of the refused first answer
// reached the controller.
func TestResultResponseFreshPerAttempt(t *testing.T) {
	s := New(Options{Surface: matter16})
	p := &pending{correlation: 4, what: "command", done: make(chan outcome, 1), decode: kits[doorlockdef.ClusterID].responseDecoder(doorlockdef.CmdGetWeekDaySchedule)}
	s.pending[4] = p
	if err := result(s, `{"correlation":4,"ok":true,"response":{"weekDayIndex":1,"userIndex":1,"status":0,"daysMask":1,"startHour":99}}`); err == nil || !strings.Contains(err.Details, "StartHour") {
		t.Fatalf("startHour 99: %+v", err)
	}
	if err := result(s, `{"correlation":4,"ok":true,"response":{"weekDayIndex":1,"userIndex":1,"status":139}}`); err != nil {
		t.Fatal(err)
	}
	o := <-p.done
	got, ok := o.response.(*doorlockdef.GetWeekDayScheduleResponse)
	if !ok {
		t.Fatalf("outcome %+v", o)
	}
	if got.DaysMask != nil || got.StartHour != nil {
		t.Fatalf("members of the refused response kept: DaysMask %v, StartHour %v", got.DaysMask, got.StartHour)
	}
}

// TestResultAbsentResponse over every handled command: a result without a
// response is read as the empty response — refused when a member is mandatory,
// as "response": {} is, never a zero value the controller would send; a
// command answered with a status only takes none. Through cmdResult the
// refusal keeps the event pending.
func TestResultAbsentResponse(t *testing.T) {
	commands, mandatory := 0, 0
	for _, k := range kits {
		if k.err() != nil {
			continue
		}
		for _, c := range k.cluster().Commands {
			if !c.Request || !k.handles(datatype.CommandID(c.ID)) {
				continue
			}
			commands++
			decode := k.responseDecoder(datatype.CommandID(c.ID))
			_, absent := decode(nil)
			_, null := decode(json.RawMessage(`null`))
			_, empty := decode(json.RawMessage(`{}`))
			if (absent == nil) != (empty == nil) || (null == nil) != (empty == nil) {
				t.Errorf("%s.%s: absent %v, null %v, {} %v", k.cluster().Name, c.Name, absent, null, empty)
			}
			if empty != nil {
				mandatory++
			}
		}
	}
	if commands == 0 || mandatory == 0 {
		t.Fatalf("%d handled commands, %d with a mandatory response member: the table is empty", commands, mandatory)
	}
	s := New(Options{Surface: matter16})
	p := &pending{correlation: 7, what: "command", done: make(chan outcome, 1), decode: kits[doorlockdef.ClusterID].responseDecoder(doorlockdef.CmdGetWeekDaySchedule)}
	s.pending[7] = p
	if err := result(s, `{"correlation":7,"ok":true}`); err == nil || err.ErrorCode != protocol.InvalidArguments || !strings.Contains(err.Details, "weekDayIndex") {
		t.Fatalf("ok without a response: %+v", err)
	}
	if s.pending[7] != p {
		t.Fatal("the refused result answered the event")
	}
}

// TestResultDecodedOutsideTheLock: the response is decoded without the
// server's lock, which every event, every hook and Health take; a 15 MiB
// response held it for seconds.
func TestResultDecodedOutsideTheLock(t *testing.T) {
	s := New(Options{Surface: matter16})
	prev := decodeResult
	t.Cleanup(func() { decodeResult = prev })
	decodes, locked := 0, 0
	decodeResult = func(p *pending, raw json.RawMessage) (any, error) {
		decodes++
		if s.mu.TryLock() {
			s.mu.Unlock()
		} else {
			locked++
		}
		return prev(p, raw)
	}
	p := &pending{correlation: 5, what: "command", done: make(chan outcome, 1), decode: kits[accountlogindef.ClusterID].responseDecoder(accountlogindef.CmdGetSetupPin)}
	s.pending[5] = p
	if err := result(s, `{"correlation":5,"ok":true,"response":{"setupPin":"20202021"}}`); err != nil {
		t.Fatal(err)
	}
	if decodes != 1 || locked != 0 {
		t.Fatalf("%d decodes, %d of them under the server's lock; want 1 and 0", decodes, locked)
	}
	if o := <-p.done; o.response == nil {
		t.Fatalf("outcome %+v", o)
	}
}

// TestPendingAnsweredWhenTheClientGoes: an event still pending when the
// half shuts down (or its client goes) is answered at once, so the
// controller waiting on it is not held to the deadline.
func TestPendingAnsweredWhenTheClientGoes(t *testing.T) {
	s := New(Options{Surface: matter16})
	p := &pending{correlation: 3, what: "write", done: make(chan outcome, 1)}
	s.pending[3] = p
	s.Shutdown(context.Background())
	select {
	case o := <-p.done:
		if o.err == nil || !o.err.gone {
			t.Fatalf("outcome %+v", o)
		}
	default:
		t.Fatal("the pending event was not answered")
	}
	if len(s.pending) != 0 {
		t.Fatal("still pending")
	}
}

// TestResultAnsweredOnce: two results for one event decoded at once — both
// past the first lookup before either takes the lock again — answer it once;
// the other is refused as not pending.
func TestResultAnsweredOnce(t *testing.T) {
	s := New(Options{Surface: matter16})
	prev := decodeResult
	t.Cleanup(func() { decodeResult = prev })
	var arrived sync.WaitGroup
	arrived.Add(2)
	decodeResult = func(p *pending, raw json.RawMessage) (any, error) {
		arrived.Done()
		arrived.Wait()
		return prev(p, raw)
	}
	p := &pending{correlation: 9, what: "command", done: make(chan outcome, 2), decode: kits[accountlogindef.ClusterID].responseDecoder(accountlogindef.CmdGetSetupPin)}
	s.pending[9] = p
	var wg sync.WaitGroup
	accepted := make([]bool, 2)
	for i := range accepted {
		wg.Go(func() {
			accepted[i] = result(s, `{"correlation":9,"ok":true,"response":{"setupPin":"20202021"}}`) == nil
		})
	}
	wg.Wait()
	n := 0
	for _, ok := range accepted {
		if ok {
			n++
		}
	}
	if n != 1 || len(p.done) != 1 {
		t.Fatalf("two results for one event: %d accepted, %d outcomes sent; want 1 and 1", n, len(p.done))
	}
}
