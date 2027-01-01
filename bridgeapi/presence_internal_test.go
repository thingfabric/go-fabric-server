// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"

	levelcontroldef "thingfabric.dev/go-fabric/cluster/spec/levelcontrol"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// answers are the commands the servers of b answer without refusing them as
// errNoHost, each invoked with an empty request.
func answers(t *testing.T, s *Server, b *bridged) (answered, refused []string) {
	t.Helper()
	ctx := contract.WithSubject(t.Context(), contract.Subject{AuthMode: datatype.AuthModeCASE, Fabric: 1, NodeID: 7, Timed: true})
	for _, srv := range b.dev.Servers() {
		desc := srv.MatterDescribe()
		k := s.kits[desc.ID]
		if k == nil || k.err() != nil {
			continue
		}
		decl, err := k.declare(mustPatch(t, k), 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, cmd := range desc.AcceptedCommands {
			if !k.handles(cmd) {
				continue
			}
			c := k.cluster().Command(uint32(cmd))
			f, ok := reflect.TypeOf(decl).FieldByNameFunc(func(name string) bool { return strings.EqualFold(name, "Handle"+identifier(c.Name)) })
			if !ok {
				t.Fatalf("%s has no handler of %s", k.cluster().Name, c.Name)
			}
			_, err := srv.MatterInvoke(ctx, cmd, reflect.Zero(f.Type.In(1)).Interface())
			if name := k.cluster().Name + "." + c.Name; errors.Is(err, errNoHost) {
				refused = append(refused, name)
			} else {
				answered = append(answered, name)
			}
		}
	}
	slices.Sort(answered)
	slices.Sort(refused)
	return answered, refused
}

func mustPatch(t *testing.T, k clusterKit) any {
	t.Helper()
	p, err := k.decodePatch(nil, "initial")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestAwayDevicesAnswerNothing: of every device type the kit builds bare, no
// server answers a command while the client is away, and every one does again
// as before once it is back.
func TestAwayDevicesAnswerNothing(t *testing.T) {
	var logs bytes.Buffer
	s := New(Options{Surface: matter16, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	types, commands := 0, 0
	var declaration struct {
		Defs struct {
			Device struct {
				Properties struct {
					Type struct {
						Enum []string `json:"enum"`
					} `json:"type"`
				} `json:"properties"`
			} `json:"device"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(schema.DeclarationSchema(), &declaration); err != nil {
		t.Fatal(err)
	}
	docs := append(make([]string, 0, 128),
		lockDevice("DoorLock", ""),
		`{"key":"Thermostat","type":"Thermostat","clusters":{"Thermostat":{"features":["Heating","Cooling"]}}}`,
		`{"key":"WindowCovering","type":"WindowCovering","clusters":{"WindowCovering":{"features":["Lift","PositionAwareLift"]}}}`,
	)
	for _, name := range declaration.Defs.Device.Properties.Type.Enum {
		docs = append(docs, fmt.Sprintf(`{"key":%q,"type":%[1]q}`, name))
	}
	for i, document := range docs {
		devs, err := s.decodeDeclaration(t.Context(), json.RawMessage(devices(document)))
		if err != nil {
			t.Fatal(err)
		}
		b := devs[0]
		name := b.key
		if i < 3 && b.refused != nil {
			t.Fatal(b.refused)
		}
		if b.refused != nil || b.withheld != nil {
			continue
		}
		t.Cleanup(b.release)
		types++
		s.setAway(t.Context(), b, true)
		if b.dev.Reachable() {
			t.Errorf("%s: reachable while away", name)
		}
		answered, refused := answers(t, s, b)
		if len(answered) > 0 {
			t.Errorf("%s: answered while away: %v", name, answered)
		}
		commands += len(refused)
		s.setAway(t.Context(), b, false)
		if !b.dev.Reachable() {
			t.Errorf("%s: not reachable once back", name)
		}
		if _, refused := answers(t, s, b); len(refused) > 0 {
			t.Errorf("%s: refused once back: %v", name, refused)
		}
	}
	if types < 30 || commands < 100 {
		t.Errorf("only %d types and %d commands were tried", types, commands)
	}
	t.Logf("%d device types, %d commands", types, commands)
	if strings.Contains(logs.String(), "fabricserver.bridge.away") {
		t.Errorf("a server was not reached:\n%.2000s", logs.String())
	}
}

// TestAwayRefusesWrites: a controller's write is refused while the client is
// away, unless the host opted into the cluster's writes, which has its own
// refusal then; the client's own set is not.
func TestAwayRefusesWrites(t *testing.T) {
	s := New(Options{Surface: matter16})
	declareLocal(t, s, `{"devices":[{"key":"a","type":"OnOffLight"},{"key":"h","type":"OnOffLight","clusters":{"OnOff":{"handle_writes":true,"handle_commands":["Toggle"]}}}]}`)
	ctx := contract.WithSubject(t.Context(), contract.Subject{AuthMode: datatype.AuthModeCASE, Fabric: 1, NodeID: 7})
	for _, key := range []string{"a", "h"} {
		b := s.devices[key]
		srv, err := device.ServerOf[onoffdef.Server](b.dev)
		if err != nil {
			t.Fatal(err)
		}
		write := func(v uint16) error {
			_, err := srv.Underlying().MatterWrite(ctx, onoffdef.AttrOnTime, v)
			return err
		}
		s.setAway(t.Context(), b, true)
		if err := write(5); !errors.Is(err, errNoHost) {
			t.Errorf("%s: a write while away: %v", key, err)
		}
		on := true
		if err := srv.Set(t.Context(), onoffdef.Patch{OnOff: &on}); err != nil {
			t.Errorf("%s: the host's own set: %v", key, err)
		}
		s.setAway(t.Context(), b, false)
		err = write(7)
		if stillHooked := key == "h"; errors.Is(err, errNoHost) != stillHooked {
			t.Errorf("%s: a write once back: %v", key, err)
		}
	}
}

// TestDeclarationRefusedByTheDevice: a device that does not take the values of
// an equal declaration again is replaced by one built with them.
func TestDeclarationRefusedByTheDevice(t *testing.T) {
	e := newKeepEnv(t)
	const dimmed = `{"key":"a","type":"DimmableLight","clusters":{"LevelControl":{"initial":{"currentLevel":100,"minLevel":1,"maxLevel":254}}}}`
	e.declare(dimmed)
	e.must("set", `{"device":"a","cluster":"LevelControl","patch":{"currentLevel":7}}`)
	number := e.number("a")
	prev := e.s.devices["a"]
	e.s.stateBytes = MaxNodeStateBytes
	prev.sizes[levelcontroldef.ClusterID][levelcontroldef.AttrCurrentLevel] = 0
	res, _ := e.declare(dimmed)["devices"].([]declared)
	if len(res) != 1 || res[0].Action != "replaced" || res[0].Error != "" || e.s.devices["a"] == prev {
		t.Fatalf("declared %+v, want a replaced", res)
	}
	if got := e.number("a"); got != number {
		t.Errorf("endpoint number %d, had %d", got, number)
	}
}
