// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync/atomic"

	doorlockdef "thingfabric.dev/go-fabric/cluster/spec/doorlock"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
)

// lockOperations are the DoorLock commands that move the bolt. A command
// handler of go-fabric's runs in place of the whole command, its authorization
// included, so these never become one: a host that names any of them operates
// the lock through [hostLock], behind the server's checks.
var lockOperations = []datatype.CommandID{
	doorlockdef.CmdLockDoor, doorlockdef.CmdUnlockDoor, doorlockdef.CmdUnlockWithTimeout, doorlockdef.CmdUnboltDoor,
}

// hostLock is the bridge client as a lock's actuator
// (doorlockdef.StateSource). go-fabric's DoorLock server calls an operation
// once it admitted the command: accessing fabric, operating mode, wrong-code
// lockout, PIN code, the user's status, type and schedule. The operation is a
// command event of its own name without the request's fields — the PIN code
// is the server's to judge —, and the client's result decides whether the lock
// moved.
//
// Every operation reaches the client, whichever of the commands it named: an
// UnlockWithTimeout is an UnlockDoor whose relock the server runs, and a relock
// that reached nobody would report a bolt locked that is not.
type hostLock struct {
	h *hooks
	// server is the lock's server, set once its device is built.
	server atomic.Pointer[heldValues]
}

// heldValues is what go-fabric's servers answer of the values they hold,
// without asking their source: a source must not read itself through them.
type heldValues interface {
	Value(attrID datatype.AttributeID) (any, bool)
}

var _ doorlockdef.StateSource = (*hostLock)(nil)

// operate makes the host the actuator of the lock d declares, when it named a
// lock operation in handle_commands. The optional ones it named are accepted,
// as go-fabric accepts an optional command with a handler.
func (h *hooks) operate(d *doorlockdef.Declare) {
	if !slices.ContainsFunc(h.commands, func(id datatype.CommandID) bool { return slices.Contains(lockOperations, id) }) {
		return
	}
	d.Commands.UnlockWithTimeout = slices.Contains(h.commands, doorlockdef.CmdUnlockWithTimeout)
	d.Commands.UnboltDoor = slices.Contains(h.commands, doorlockdef.CmdUnboltDoor)
	d.StateSource = &hostLock{h: h}
}

// bindLock gives the host's lock among decls the server dev built for it, and
// that server the lockState the declaration states: go-fabric leaves the
// initial one of a lock with a source to the source, which reads it back here.
func bindLock(ctx context.Context, dev *device.Device, decls []device.Declaration) error {
	for _, decl := range decls {
		d, ok := decl.(doorlockdef.Declare)
		if !ok {
			continue
		}
		if l, ok := d.StateSource.(*hostLock); ok {
			srv, err := device.ServerOf[doorlockdef.Server](dev)
			if err != nil {
				return err
			}
			held, ok := srv.Underlying().(heldValues)
			if !ok {
				return fmt.Errorf("the DoorLock server is a %T, which answers no held value", srv.Underlying())
			}
			l.server.Store(&held)
			if state := d.Initial.LockState; state != nil {
				if err := srv.Set(ctx, doorlockdef.Patch{LockState: state}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (l *hostLock) operation(ctx context.Context, cmd datatype.CommandID) error {
	_, err := l.h.command(ctx, cmd, json.RawMessage(`{}`), l.h.s.kits[doorlockdef.ClusterID].responseDecoder(cmd))
	return err
}

// LockDoor implements [doorlockdef.StateSource]; an auto-relock arrives here
// too.
func (l *hostLock) LockDoor(ctx context.Context) error {
	return l.operation(ctx, doorlockdef.CmdLockDoor)
}

// UnlockDoor implements [doorlockdef.StateSource].
func (l *hostLock) UnlockDoor(ctx context.Context) error {
	return l.operation(ctx, doorlockdef.CmdUnlockDoor)
}

// UnboltDoor implements [doorlockdef.StateSource].
func (l *hostLock) UnboltDoor(ctx context.Context) error {
	return l.operation(ctx, doorlockdef.CmdUnboltDoor)
}

// stated is the lockState the client last stated, by initial or set; false
// while it stated none, or null.
func (l *hostLock) stated() (doorlockdef.LockStateEnum, bool) {
	srv := l.server.Load()
	if srv == nil {
		return 0, false
	}
	v, _ := (*srv).Value(doorlockdef.AttrLockState)
	state, ok := v.(uint8)
	return doorlockdef.LockStateEnum(state), ok
}

// IsJammed implements [doorlockdef.StateSource].
func (l *hostLock) IsJammed(context.Context) bool {
	state, ok := l.stated()
	return ok && state == doorlockdef.LockStateNotFullyLocked
}

// IsLocked implements [doorlockdef.StateSource]. The port has no Unlatched: it
// reads as Unlocked.
func (l *hostLock) IsLocked(context.Context) (locked, observed bool) {
	state, ok := l.stated()
	return state == doorlockdef.LockStateLocked, ok
}
