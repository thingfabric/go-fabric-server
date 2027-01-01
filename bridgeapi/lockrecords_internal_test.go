// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/cluster/spec"
	doorlockdef "thingfabric.dev/go-fabric/cluster/spec/doorlock"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/store"

	"thingfabric.dev/go-fabric-server/protocol"
)

// storeEnv is a bridge half on a node with a store file.
type storeEnv struct {
	t      *testing.T
	path   string
	sealer node.Sealer
	n      *node.Node
	s      *Server
	logs   bytes.Buffer
}

func newStoreEnv(t *testing.T, sealer node.Sealer) *storeEnv {
	t.Helper()
	e := &storeEnv{t: t, path: filepath.Join(t.TempDir(), "bridge.db"), sealer: sealer}
	e.open()
	t.Cleanup(func() { _ = e.n.Stop(context.Background()) })
	return e
}

func (e *storeEnv) open() {
	e.t.Helper()
	log := slog.New(slog.NewTextHandler(&e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	n, err := node.New(e.t.Context(), node.Config{
		Network:            node.Network{Listen: "[::1]:0"},
		Commissioning:      node.Commissioning{Passcode: 20202021, Discriminator: 3840, PBKDFIterations: 1000, Salt: bytes.Repeat([]byte{7}, 32), WindowOnDemand: true},
		ProductDescription: node.ProductDescription{VendorID: 0xFFF1, ProductID: 0x8001, DeviceType: device.AggregatorType(kitsProfile).ID},
		Store:              node.StorePath{Path: e.path, Sealer: e.sealer},
		Logger:             log,
		Surface:            matter16,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	e.bind(n)
}

// bind puts a new half on n.
func (e *storeEnv) bind(n *node.Node) {
	e.n, e.s = n, New(Options{Surface: matter16, Logger: slog.New(slog.NewTextHandler(&e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	e.s.node.Store(n)
}

// restart stops the node and opens its store again under a new half.
func (e *storeEnv) restart() {
	e.t.Helper()
	if err := e.n.Stop(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
	e.open()
}

func (e *storeEnv) run(command, args string) (any, *protocol.Error) {
	c := &call{req: protocol.Request{Command: command, Args: json.RawMessage(args)}}
	return map[string]func(context.Context, *Server, *call) (any, *protocol.Error){
		"declare": cmdDeclare, "remove": cmdRemove, "forget": cmdForget,
	}[command](e.t.Context(), e.s, c)
}

func (e *storeEnv) must(command, args string) any {
	e.t.Helper()
	res, err := e.run(command, args)
	if err != nil {
		e.t.Fatalf("%s: %+v", command, err)
	}
	return res
}

// lockDevice is a lock that requires a PIN code; extra joins its members.
func lockDevice(key, extra string) string {
	return fmt.Sprintf(`{"key":%q,"type":"DoorLock"%s,"clusters":{"DoorLock":{
		"features":["PinCredential","CredentialOverTheAirAccess","User","WeekDayAccessSchedules"],
		"initial":{"lockState":"Locked","requirePinForRemoteOperation":true,"wrongCodeEntryLimit":200,"userCodeTemporaryDisableTime":1,
			"numberOfTotalUsersSupported":4,"numberOfPinUsersSupported":4,"numberOfCredentialsSupportedPerUser":2,"minPinCodeLength":4,"maxPinCodeLength":8,
			"numberOfWeekDaySchedulesSupportedPerUser":2}}}}`, key, extra)
}

func devices(list ...string) string { return `{"devices":[` + strings.Join(list, ",") + `]}` }

const lamp = `{"key":"lamp","type":"OnOffLight"}`

func (e *storeEnv) invoke(key string, cmd datatype.CommandID, req any) (any, error) {
	e.t.Helper()
	srv, err := device.ServerOf[doorlockdef.Server](e.s.devices[key].dev)
	if err != nil {
		e.t.Fatal(err)
	}
	ctx := contract.WithSubject(e.t.Context(), contract.Subject{AuthMode: datatype.AuthModeCASE, Fabric: 1, NodeID: 7, Timed: true})
	return srv.Underlying().MatterInvoke(ctx, cmd, req)
}

// addPIN stores a PIN code in the lock, as a controller does.
func (e *storeEnv) addPIN(key, pin string) error {
	e.t.Helper()
	for i := uint16(1); ; i++ {
		resp, err := e.invoke(key, doorlockdef.CmdSetCredential, doorlockdef.SetCredentialRequest{
			Credential:     doorlockdef.CredentialStruct{CredentialType: doorlockdef.CredentialTypePin, CredentialIndex: i},
			CredentialData: []byte(pin), UserIndex: spec.NullOf[uint16](),
			UserStatus: spec.NullOf[doorlockdef.UserStatusEnum](), UserType: spec.NullOf[doorlockdef.UserTypeEnum](),
		})
		if err != nil {
			return err
		}
		switch r, _ := resp.(doorlockdef.SetCredentialResponse); {
		case r.Status == 0:
			return nil
		case i == 4:
			return fmt.Errorf("SetCredential: %+v", resp)
		}
	}
}

// opens reports whether pin unlocks the lock.
func (e *storeEnv) opens(key, pin string) bool {
	e.t.Helper()
	code := []byte(pin)
	_, err := e.invoke(key, doorlockdef.CmdUnlockDoor, doorlockdef.UnlockDoorRequest{PinCode: &code})
	return err == nil
}

func (e *storeEnv) want(when string, opens bool, key string, pins ...string) {
	e.t.Helper()
	for _, pin := range pins {
		if got := e.opens(key, pin); got != opens {
			e.t.Fatalf("%s: the code %s opens %s: %v, want %v", when, pin, key, got, opens)
		}
	}
}

func (e *storeEnv) stored(key string) store.DoorLockAuth {
	e.t.Helper()
	auth, _, err := e.n.Store().LoadDoorLockAuth(e.t.Context(), key)
	if err != nil {
		e.t.Fatal(err)
	}
	return auth
}

// TestLockRecordsPersist: a lock's codes, users and schedules survive a
// restart, a declaration that replaces the device, and a remove whose key comes
// back; a code cleared later does not come back.
func TestLockRecordsPersist(t *testing.T) {
	for name, sealer := range map[string]node.Sealer{"clear": nil, "sealed": testSealer(t, 1)} {
		t.Run(name, func(t *testing.T) {
			e := newStoreEnv(t, sealer)
			e.must("declare", devices(lamp, lockDevice("l", "")))
			if err := e.addPIN("l", lockPIN); err != nil {
				t.Fatal(err)
			}
			if _, err := e.invoke("l", doorlockdef.CmdSetWeekDaySchedule, doorlockdef.SetWeekDayScheduleRequest{WeekDayIndex: 1, UserIndex: 1, DaysMask: 1, StartHour: 9, EndHour: 10}); err != nil {
				t.Fatal(err)
			}
			e.want("stored", true, "l", lockPIN)
			e.restart()
			e.must("declare", devices(lamp, lockDevice("l", "")))
			e.want("after a restart", true, "l", lockPIN)
			if err := e.addPIN("l", "7777"); err != nil {
				t.Fatal(err)
			}
			e.must("declare", devices(lamp, lockDevice("l", `,"name":"Door"`)))
			e.want("after a replacement", true, "l", lockPIN, "7777")
			e.must("remove", `{"device":"l"}`)
			e.must("declare", devices(lamp, lockDevice("l", `,"name":"Front door"`)))
			e.want("after a remove", true, "l", lockPIN, "7777")
			if auth := e.stored("l"); len(auth.Users) != 2 || len(auth.WeekDaySchedules) != 1 {
				t.Fatalf("stored %d users, %d schedules", len(auth.Users), len(auth.WeekDaySchedules))
			}
			if _, err := e.invoke("l", doorlockdef.CmdClearCredential, doorlockdef.ClearCredentialRequest{Credential: spec.ValueOf(doorlockdef.CredentialStruct{CredentialType: doorlockdef.CredentialTypePin, CredentialIndex: 1})}); err != nil {
				t.Fatal(err)
			}
			e.restart()
			e.must("declare", devices(lockDevice("l", "")))
			e.want("cleared, after a restart", false, "l", lockPIN)
			e.want("after a restart", true, "l", "7777")
		})
	}
}

// TestLockRecordsDeleted: forget, a declaration of the key without its lock, and
// an erase of the node delete a lock's records, so the next lock
// under the key starts without codes; a restart between the two does not bring
// them back.
func TestLockRecordsDeleted(t *testing.T) {
	for name, gone := range map[string]func(e *storeEnv){
		"forget":             func(e *storeEnv) { e.must("forget", `{"device":"l"}`) },
		"remove then forget": func(e *storeEnv) { e.must("remove", `{"device":"l"}`); e.must("forget", `{"device":"l"}`) },
		"restart then forget": func(e *storeEnv) {
			e.restart()
			e.must("forget", `{"device":"l"}`)
		},
		"cluster dropped": func(e *storeEnv) { e.must("declare", devices(lamp, `{"key":"l","type":"OnOffLight"}`)) },
		"restart then cluster dropped": func(e *storeEnv) {
			e.restart()
			e.must("declare", devices(lamp, `{"key":"l","type":"OnOffLight"}`))
		},
		"erase": func(e *storeEnv) {
			e.s.Shutdown(e.t.Context())
			if err := e.n.FactoryReset(e.t.Context()); err != nil {
				e.t.Fatal(err)
			}
			e.open()
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newStoreEnv(t, nil)
			e.must("declare", devices(lamp, lockDevice("l", ""), lockDevice("other", "")))
			for _, key := range []string{"l", "other"} {
				if err := e.addPIN(key, lockPIN); err != nil {
					t.Fatal(err)
				}
			}
			old := e.s.devices["l"]
			gone(e)
			if auth := e.stored("l"); len(auth.Users)+len(auth.Credentials) != 0 {
				t.Fatalf("still stored: %d users, %d credentials", len(auth.Users), len(auth.Credentials))
			}
			// The dropped lock writes nothing back.
			if old.records.SaveDoorLockAuth(t.Context(), "l", store.DoorLockAuth{Users: []store.DoorLockUser{{UserIndex: 1, UserStatus: 1}}}) == nil {
				t.Fatal("the dropped lock still saves")
			}
			e.must("declare", devices(lamp, lockDevice("l", "")))
			e.want("the key's next lock", false, "l", lockPIN)
			if err := e.addPIN("l", "8888"); err != nil {
				t.Fatal(err)
			}
			e.want("its own code", true, "l", "8888")
		})
	}
}

// TestLockRecordsDeletedByErase: an erase of the running node deletes the lock
// records of its devices.
func TestLockRecordsDeletedByErase(t *testing.T) {
	dev := fabrictest.NewSite(t, fabrictest.Options{Logger: slog.New(slog.DiscardHandler)}).AddDevice(fabrictest.Topology{})
	e := &storeEnv{t: t}
	e.bind(dev.Node())
	e.must("declare", devices(lamp, lockDevice("l", "")))
	if err := e.addPIN("l", lockPIN); err != nil {
		t.Fatal(err)
	}
	if err := dev.FactoryReset(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.bind(dev.Node())
	if auth := e.stored("l"); len(auth.Users)+len(auth.Credentials) != 0 {
		t.Fatalf("still stored: %d users, %d credentials", len(auth.Users), len(auth.Credentials))
	}
	e.must("declare", devices(lamp, lockDevice("l", "")))
	e.want("the key's next lock", false, "l", lockPIN)
}

// TestLockForgetIsPerDevice: a forgotten lock leaves its neighbour's codes.
func TestLockForgetIsPerDevice(t *testing.T) {
	e := newStoreEnv(t, nil)
	e.must("declare", devices(lockDevice("l", ""), lockDevice("other", "")))
	for _, key := range []string{"l", "other"} {
		if err := e.addPIN(key, lockPIN); err != nil {
			t.Fatal(err)
		}
	}
	e.must("forget", `{"device":"l"}`)
	e.restart()
	e.must("declare", devices(lockDevice("other", "")))
	e.want("the neighbour", true, "other", lockPIN)
}

// TestDamagedLockRecords: records that do not load, or that name a status or
// type no user has, leave a lock no code opens, beside devices that are served;
// they are kept, so a cause that passes gives the codes back, and forget
// starts anew.
func TestDamagedLockRecords(t *testing.T) {
	edit := func(change func(*store.DoorLockAuth)) func(e *storeEnv) {
		return func(e *storeEnv) {
			auth := e.stored("l")
			change(&auth)
			if err := e.n.Store().SaveDoorLockAuth(e.t.Context(), "l", auth); err != nil {
				e.t.Fatal(err)
			}
		}
	}
	for name, damage := range map[string]func(e *storeEnv){
		"credential data":        edit(func(a *store.DoorLockAuth) { a.Credentials[0].Data = []byte("no ciphertext of the key's at all") }),
		"user status":            edit(func(a *store.DoorLockAuth) { a.Users[0].UserStatus = 9 }),
		"user type":              edit(func(a *store.DoorLockAuth) { a.Users[0].UserType = 77 }),
		"credential rule":        edit(func(a *store.DoorLockAuth) { a.Users[0].CredentialRule = 9 }),
		"credential type":        edit(func(a *store.DoorLockAuth) { a.Credentials[0].Type = 77 }),
		"user's credential type": edit(func(a *store.DoorLockAuth) { a.Users[0].Credentials[0].Type = 77 }),
		"credential key": func(e *storeEnv) {
			if err := e.n.Store().SetSetting(e.t.Context(), store.SettingDoorLockCredentialKey, "zz"); err != nil {
				e.t.Fatal(err)
			}
		},
		"another credential key": func(e *storeEnv) {
			if err := e.n.Store().SetSetting(e.t.Context(), store.SettingDoorLockCredentialKey, strings.Repeat("ab", 16)); err != nil {
				e.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newStoreEnv(t, nil)
			e.must("declare", devices(lockDevice("l", "")))
			if err := e.addPIN("l", lockPIN); err != nil {
				t.Fatal(err)
			}
			good := e.stored("l")
			key, _, err := e.n.Store().GetSetting(t.Context(), store.SettingDoorLockCredentialKey)
			if err != nil {
				t.Fatal(err)
			}
			damage(e)
			e.restart()
			e.must("declare", devices(lamp, lockDevice("l", "")))
			if e.s.devices["lamp"] == nil {
				t.Fatal("the other device is not declared")
			}
			e.want("damaged", false, "l", lockPIN)
			if err := e.addPIN("l", "8888"); err == nil || e.opens("l", "8888") {
				t.Fatalf("a lock whose records do not load took a code: %v", err)
			}
			if !strings.Contains(e.logs.String(), "fabricserver.bridge.lock_records") {
				t.Fatal("nothing logged")
			}
			// The cause passes.
			if err := errors.Join(e.n.Store().SaveDoorLockAuth(t.Context(), "l", good), e.n.Store().SetSetting(t.Context(), store.SettingDoorLockCredentialKey, key)); err != nil {
				t.Fatal(err)
			}
			e.restart()
			e.must("declare", devices(lockDevice("l", "")))
			e.want("whole again", true, "l", lockPIN)
			damage(e)
			e.restart()
			e.must("forget", `{"device":"l"}`)
			if !strings.HasSuffix(name, "key") {
				e.must("declare", devices(lockDevice("l", "")))
				if err := e.addPIN("l", "8888"); err != nil {
					t.Fatalf("after forget: %v", err)
				}
			}
		})
	}
	t.Run("credential without its user", func(t *testing.T) {
		e := newStoreEnv(t, nil)
		e.must("declare", devices(lockDevice("l", "")))
		if err := e.addPIN("l", lockPIN); err != nil {
			t.Fatal(err)
		}
		edit(func(a *store.DoorLockAuth) { a.Users = nil })(e)
		e.restart()
		e.must("declare", devices(lockDevice("l", "")))
		e.want("no user", false, "l", lockPIN)
	})
}

// TestLockSavedDuringDeclaration: a code the served lock stores after its
// successor loaded is the successor's too; a declaration that changes nothing
// leaves the served lock the one that saves.
func TestLockSavedDuringDeclaration(t *testing.T) {
	e := newStoreEnv(t, nil)
	e.must("declare", devices(lockDevice("l", "")))
	old := maps.Clone(e.s.devices)
	devs, err := e.s.decodeDeclaration(t.Context(), json.RawMessage(devices(lockDevice("l", `,"name":"Door"`))))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.addPIN("l", lockPIN); err != nil {
		t.Fatal(err)
	}
	if err := e.s.handOver(t.Context(), devs, old); err != nil {
		t.Fatal(err)
	}
	if err := e.addPIN("l", "9999"); err == nil {
		t.Fatal("the replaced lock still saves")
	}
	e.s.devices["l"] = devs[0]
	e.want("the successor", true, "l", lockPIN)
	e.want("refused by the predecessor", false, "l", "9999")

	e.must("declare", devices(lockDevice("l", `,"name":"Door"`)))
	if err := e.addPIN("l", "9999"); err != nil {
		t.Fatalf("after an unchanged declaration: %v", err)
	}
}

// TestLockNotLetGo: a lock the node does not let go keeps its codes, in the
// store too, and is still the one that saves: dropped by a declaration,
// forgotten, or declared as another device.
func TestLockNotLetGo(t *testing.T) {
	refused := errors.New("refused by the test")
	for name, c := range map[string]struct {
		refuse        func() (restore func())
		command, args string
	}{
		"dropped": {func() func() { return SetBatchRemove(func(*node.Batch, device.SourceKey) error { return refused }) }, "declare", devices(lamp)},
		"forget": {func() func() {
			return SetAggregatorForget(func(context.Context, *node.Aggregator, device.SourceKey) error { return refused })
		}, "forget", `{"device":"l"}`},
		"another type": {func() func() {
			return SetBatchReplace(func(*node.Batch, device.SourceKey, node.Endpoint) error { return refused })
		}, "declare", devices(`{"key":"l","type":"OnOffLight"}`)},
	} {
		t.Run(name, func(t *testing.T) {
			e := newStoreEnv(t, nil)
			e.must("declare", devices(lockDevice("l", "")))
			if err := e.addPIN("l", lockPIN); err != nil {
				t.Fatal(err)
			}
			restore := c.refuse()
			res, perr := e.run(c.command, c.args)
			restore()
			if text, _ := json.Marshal(res); perr == nil && !strings.Contains(string(text), refused.Error()) {
				t.Fatalf("the refusal is no error: %s", text)
			}
			if auth := e.stored("l"); len(auth.Credentials) != 1 {
				t.Errorf("%d codes stored", len(auth.Credentials))
			}
			if err := e.addPIN("l", "7777"); err != nil {
				t.Fatal(err)
			}
			e.want("still served", true, "l", lockPIN, "7777")
			e.restart()
			e.must("declare", devices(lockDevice("l", "")))
			e.want("after a restart", true, "l", lockPIN, "7777")
		})
	}
}

// TestLockCodesStayInside: a stored code is in no answer, no log line and, in
// clear, not in the store.
func TestLockCodesStayInside(t *testing.T) {
	e := newStoreEnv(t, testSealer(t, 1))
	e.must("declare", devices(lockDevice("l", "")))
	if err := e.addPIN("l", lockPIN); err != nil {
		t.Fatal(err)
	}
	e.want("stored", true, "l", lockPIN)
	attributes, err := kits[doorlockdef.ClusterID].state(t.Context(), e.s.devices["l"].dev)
	if err != nil {
		t.Fatal(err)
	}
	state, err := json.Marshal(attributes)
	if err != nil {
		t.Fatal(err)
	}
	report, err := e.n.DiagnoseComposition(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	diagnosis, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "copy.db")
	if err := e.n.SnapshotStore(t.Context(), snapshot); err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(e.stored("l"))
	if err != nil {
		t.Fatal(err)
	}
	forms := []string{lockPIN, base64.StdEncoding.EncodeToString([]byte(lockPIN)), hex.EncodeToString([]byte(lockPIN))}
	for where, text := range map[string]string{"the state": string(state), "the diagnostic report": string(diagnosis), "the log": e.logs.String(), "the record": string(record)} {
		if slices.ContainsFunc(forms, func(f string) bool { return strings.Contains(text, f) }) {
			t.Errorf("%s shows the code", where)
		}
	}

	// The backup's copy holds the codes, under the same key only.
	if err := e.n.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.path = snapshot
	e.open()
	e.must("declare", devices(lockDevice("l", "")))
	e.want("from the backup's copy", true, "l", lockPIN)
}

func testSealer(t *testing.T, seed byte) node.Sealer {
	t.Helper()
	s, err := node.NewAESGCMSealer(bytes.Repeat([]byte{seed}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestLockRecordsLoadAgain: a lock whose records did not load once has its codes
// back with the next declaration, the same one included, once they load; while
// they do not, the served lock stays.
func TestLockRecordsLoadAgain(t *testing.T) {
	e := newStoreEnv(t, nil)
	e.must("declare", devices(lamp, lockDevice("l", "")))
	if err := e.addPIN("l", lockPIN); err != nil {
		t.Fatal(err)
	}
	key, _, err := e.n.Store().GetSetting(t.Context(), store.SettingDoorLockCredentialKey)
	if err != nil {
		t.Fatal(err)
	}
	set := func(value string) {
		t.Helper()
		if err := e.n.Store().SetSetting(t.Context(), store.SettingDoorLockCredentialKey, value); err != nil {
			t.Fatal(err)
		}
	}
	set("zz")
	e.restart()
	e.must("declare", devices(lamp, lockDevice("l", "")))
	e.want("the records do not load", false, "l", lockPIN)
	served := e.s.devices["l"]
	e.must("declare", devices(lamp, lockDevice("l", "")))
	if e.s.devices["l"] != served {
		t.Fatal("a lock that is no better replaced the served one")
	}
	set(key)
	e.must("declare", devices(lamp, lockDevice("l", "")))
	e.want("they load again", true, "l", lockPIN)
	if err := e.addPIN("l", "7777"); err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(e.logs.String()) {
		if strings.Contains(line, "fabricserver.bridge.lock_records") && !strings.Contains(line, "forget deletes the lock's users, codes and schedules") {
			t.Errorf("the log does not say what forget deletes: %s", line)
		}
	}
}

// TestDeclareOfAClientThatLeft: a declaration whose client went while it was
// built is not applied; the same one of the client that comes back is, with the
// codes of its locks.
func TestDeclareOfAClientThatLeft(t *testing.T) {
	e := newStoreEnv(t, nil)
	e.must("declare", devices(lockDevice("l", "")))
	if err := e.addPIN("l", lockPIN); err != nil {
		t.Fatal(err)
	}
	e.restart()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := cmdDeclare(ctx, e.s, &call{req: protocol.Request{Command: "declare", Args: json.RawMessage(devices(lockDevice("l", "")))}}); err == nil {
		t.Error("answered as applied")
	}
	if len(e.s.devices) != 0 {
		t.Errorf("declared all the same: %d devices", len(e.s.devices))
	}
	e.must("declare", devices(lockDevice("l", "")))
	e.want("the client is back", true, "l", lockPIN)
}
