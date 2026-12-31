// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"thingfabric.dev/go-fabric/cluster/spec"
	doorlockdef "thingfabric.dev/go-fabric/cluster/spec/doorlock"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
)

// lockEnv is one declared DoorLock whose host listens.
type lockEnv struct {
	t   *testing.T
	s   *Server
	k   sink
	srv *doorlockdef.Server
	ctx context.Context // a controller's request
}

const lockPIN = "482913"

// newLock declares a lock that requires a PIN code, whose host named commands.
func newLock(t *testing.T, commands string) *lockEnv {
	t.Helper()
	s := New(Options{Surface: matter16})
	e := &lockEnv{t: t, s: s, k: listening(t, s)}
	declareLocal(t, s, `{"devices":[{"key":"l","type":"DoorLock","clusters":{"DoorLock":{
		"features":["PinCredential","CredentialOverTheAirAccess","User","Unbolting","WeekDayAccessSchedules"],
		"initial":{"lockState":"Locked","requirePinForRemoteOperation":true,"wrongCodeEntryLimit":3,"userCodeTemporaryDisableTime":10,
			"numberOfTotalUsersSupported":4,"numberOfPinUsersSupported":4,"numberOfCredentialsSupportedPerUser":2,"minPinCodeLength":4,"maxPinCodeLength":8,
			"numberOfWeekDaySchedulesSupportedPerUser":2},
		"handle_commands":[`+commands+`]}}}]}`)
	var err error
	if e.srv, err = device.ServerOf[doorlockdef.Server](s.devices["l"].dev); err != nil {
		t.Fatal(err)
	}
	e.ctx = contract.WithSubject(t.Context(), contract.Subject{AuthMode: datatype.AuthModeCASE, Fabric: 1, NodeID: 7, Timed: true})
	resp, err := e.invoke(doorlockdef.CmdSetCredential, doorlockdef.SetCredentialRequest{
		Credential:     doorlockdef.CredentialStruct{CredentialType: doorlockdef.CredentialTypePin, CredentialIndex: 1},
		CredentialData: []byte(lockPIN), UserIndex: spec.NullOf[uint16](),
		UserStatus: spec.NullOf[doorlockdef.UserStatusEnum](), UserType: spec.NullOf[doorlockdef.UserTypeEnum](),
	})
	if r, ok := resp.(doorlockdef.SetCredentialResponse); err != nil || !ok || r.Status != 0 {
		t.Fatalf("SetCredential: %+v %v", resp, err)
	}
	return e
}

func (e *lockEnv) invoke(cmd datatype.CommandID, req any) (any, error) {
	return e.srv.Underlying().MatterInvoke(e.ctx, cmd, req)
}

// operate invokes a lock command and lets the host answer its event with
// result; it returns the event's frame, "" when the host got none.
func (e *lockEnv) operate(cmd datatype.CommandID, req any, says string) (string, error) {
	e.t.Helper()
	done := make(chan error, 1)
	go func() { _, err := e.invoke(cmd, req); done <- err }()
	return e.answer(says), <-done
}

// answer takes the command event the host got, "" for none, and answers it.
func (e *lockEnv) answer(says string) string {
	e.t.Helper()
	synctest.Wait()
	event := ""
	for {
		select {
		case f := <-e.k.frames:
			if strings.Contains(f, `"event":"command"`) {
				event = f
			}
			continue
		default:
		}
		break
	}
	if event != "" {
		if err := result(e.s, fmt.Sprintf(`{"correlation":%d,%s}`, e.s.seq.Load(), says)); err != nil {
			e.t.Fatal(err)
		}
	}
	return event
}

func (e *lockEnv) lockState() any {
	v, _ := e.srv.Underlying().MatterRead(contract.WithSubject(e.t.Context(), contract.InternalSubject()), doorlockdef.AttrLockState)
	return v
}

func (e *lockEnv) say(state string) {
	e.t.Helper()
	k := kits[doorlockdef.ClusterID]
	p, err := k.decodePatch(json.RawMessage(`{"lockState":`+state+`}`), "patch")
	if err == nil {
		err = k.set(e.t.Context(), e.s.devices["l"].dev, p)
	}
	if err != nil {
		e.t.Fatal(err)
	}
}

// lockRequests are the four commands that move the bolt, each with a PIN code
// or none, and the operation the host is asked for.
var lockRequests = []struct {
	cmd        datatype.CommandID
	req        func(pin *[]byte) any
	name, asks string
}{
	{doorlockdef.CmdLockDoor, func(p *[]byte) any { return doorlockdef.LockDoorRequest{PinCode: p} }, "LockDoor", "LockDoor"},
	{doorlockdef.CmdUnlockDoor, func(p *[]byte) any { return doorlockdef.UnlockDoorRequest{PinCode: p} }, "UnlockDoor", "UnlockDoor"},
	{doorlockdef.CmdUnboltDoor, func(p *[]byte) any { return doorlockdef.UnboltDoorRequest{PinCode: p} }, "UnboltDoor", "UnboltDoor"},
	{doorlockdef.CmdUnlockWithTimeout, func(p *[]byte) any { return doorlockdef.UnlockWithTimeoutRequest{Timeout: 30, PinCode: p} }, "UnlockWithTimeout", "UnlockDoor"},
}

// TestLockOperationsAuthorizedFirst: each of the lock's commands reaches the
// host once the server admitted its PIN code, without the code; one without a
// code, with a wrong one, during the lockout, in a mode without remote
// operation, outside the user's schedule or without a fabric sends no event.
func TestLockOperationsAuthorizedFirst(t *testing.T) {
	right, wrong := []byte(lockPIN), []byte("000000")
	for _, c := range lockRequests {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newLock(t, `"`+c.name+`"`)
				refused := func(why string, req any) {
					t.Helper()
					if ev, err := e.operate(c.cmd, req, `"ok":true`); err == nil || ev != "" {
						t.Fatalf("%s: %v, the host got %q", why, err, ev)
					}
				}
				admitted := func(why string) {
					t.Helper()
					ev, err := e.operate(c.cmd, c.req(&right), `"ok":true`)
					if err != nil || !strings.Contains(ev, `"command":"`+c.asks+`"`) || !strings.Contains(ev, `"fields":{}`) || strings.Contains(ev, "pin") {
						t.Fatalf("%s: %v, the host got %q", why, err, ev)
					}
				}
				admitted("the right code")
				refused("no code", c.req(nil))
				refused("a wrong code", c.req(&wrong))
				admitted("the right code after two wrong ones")

				anon := e.ctx
				e.ctx = contract.WithSubject(t.Context(), contract.Subject{AuthMode: datatype.AuthModePASE})
				refused("no accessing fabric", c.req(&right))
				e.ctx = anon

				for range 3 {
					refused("a wrong code", c.req(&wrong))
				}
				refused("the right code during the lockout", c.req(&right))
				time.Sleep(11 * time.Second)
				admitted("the right code after the lockout")

				mode := doorlockdef.OperatingModeNoRemoteLockUnlock
				if err := e.srv.Set(t.Context(), doorlockdef.Patch{OperatingMode: &mode}); err != nil {
					t.Fatal(err)
				}
				refused("a mode without remote operation", c.req(&right))
				mode = doorlockdef.OperatingModeNormal
				if err := e.srv.Set(t.Context(), doorlockdef.Patch{OperatingMode: &mode}); err != nil {
					t.Fatal(err)
				}

				// The bubble's clock starts on a Saturday, 2000-01-01.
				if _, err := e.invoke(doorlockdef.CmdSetUser, doorlockdef.SetUserRequest{
					OperationType: doorlockdef.DataOperationTypeModify, UserIndex: 1, UserName: spec.NullOf[string](), UserUniqueId: spec.NullOf[uint32](),
					UserStatus: spec.NullOf[doorlockdef.UserStatusEnum](), UserType: spec.Nullable[doorlockdef.UserTypeEnum]{Value: doorlockdef.UserTypeWeekDayScheduleUser}, CredentialRule: spec.NullOf[doorlockdef.CredentialRuleEnum](),
				}); err != nil {
					t.Fatal(err)
				}
				if _, err := e.invoke(doorlockdef.CmdSetWeekDaySchedule, doorlockdef.SetWeekDayScheduleRequest{
					WeekDayIndex: 1, UserIndex: 1, DaysMask: doorlockdef.DaysMaskWednesday, StartHour: 9, EndHour: 10,
				}); err != nil {
					t.Fatal(err)
				}
				refused("outside the user's schedule", c.req(&right))
			})
		})
	}
}

// TestLockOperationResult: the host's result is the command's answer, and the
// lock's state is what the host states.
func TestLockOperationResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pin := []byte(lockPIN)
		e := newLock(t, `"UnlockDoor"`)
		if got := e.lockState(); got != uint8(doorlockdef.LockStateLocked) {
			t.Fatalf("declared Locked, reads %v", got)
		}
		_, err := e.operate(doorlockdef.CmdUnlockDoor, doorlockdef.UnlockDoorRequest{PinCode: &pin}, `"error":{"status":156}`)
		var se contract.StatusError
		if !errors.As(err, &se) || se.Status != contract.StatusBusy {
			t.Fatalf("the host's status 156: %v", err)
		}
		// The host may state the lock's state before it answers.
		done := make(chan error, 1)
		go func() {
			_, err := e.invoke(doorlockdef.CmdUnlockDoor, doorlockdef.UnlockDoorRequest{PinCode: &pin})
			done <- err
		}()
		synctest.Wait()
		start := time.Now()
		e.say(`"Unlocked"`)
		if ev := e.answer(`"ok":true`); ev == "" {
			t.Fatal("no event")
		}
		if err := <-done; err != nil || time.Since(start) != 0 || e.lockState() != uint8(doorlockdef.LockStateUnlocked) {
			t.Fatalf("a set before the result: %v after %s, reads %v", err, time.Since(start), e.lockState())
		}
		// A lock whose host named one operation asks it for every one.
		ev, err := e.operate(doorlockdef.CmdLockDoor, doorlockdef.LockDoorRequest{PinCode: &pin}, `"ok":true`)
		if err != nil || !strings.Contains(ev, `"command":"LockDoor"`) {
			t.Fatalf("LockDoor: %v, the host got %q", err, ev)
		}
		for _, c := range []struct {
			says string
			want any
		}{
			{`"Unlocked"`, uint8(doorlockdef.LockStateUnlocked)},
			{`"NotFullyLocked"`, uint8(doorlockdef.LockStateNotFullyLocked)},
			{`null`, nil},
			{`"Locked"`, uint8(doorlockdef.LockStateLocked)},
			{`"Unlatched"`, uint8(doorlockdef.LockStateUnlocked)},
		} {
			e.say(c.says)
			if got := e.lockState(); got != c.want {
				t.Fatalf("lockState %s reads %v, want %v", c.says, got, c.want)
			}
		}
	})
}

// TestLockRelockReachesHost: the relock of an UnlockWithTimeout is a LockDoor
// event, although the host named UnlockWithTimeout only.
func TestLockRelockReachesHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pin := []byte(lockPIN)
		e := newLock(t, `"UnlockWithTimeout"`)
		if _, err := e.operate(doorlockdef.CmdUnlockWithTimeout, doorlockdef.UnlockWithTimeoutRequest{Timeout: 30, PinCode: &pin}, `"ok":true`); err != nil {
			t.Fatal(err)
		}
		e.say(`"Unlocked"`)
		time.Sleep(31 * time.Second)
		if ev := e.answer(`"ok":true`); !strings.Contains(ev, `"command":"LockDoor"`) {
			t.Fatalf("after the timeout the host got %q", ev)
		}
	})
}

// TestLockWithoutRequiredPIN: a lock that requires no PIN code sends its
// operations without one.
func TestLockWithoutRequiredPIN(t *testing.T) {
	for _, c := range lockRequests {
		synctest.Test(t, func(t *testing.T) {
			e := newLock(t, `"`+c.name+`"`)
			no := false
			if err := e.srv.Set(t.Context(), doorlockdef.Patch{RequirePinForRemoteOperation: &no}); err != nil {
				t.Fatal(err)
			}
			if ev, err := e.operate(c.cmd, c.req(nil), `"ok":true`); err != nil || !strings.Contains(ev, `"command":"`+c.asks+`"`) {
				t.Fatalf("%s: %v, the host got %q", c.name, err, ev)
			}
		})
	}
}
