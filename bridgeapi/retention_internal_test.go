// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock/clocktest"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// keepEnv is a bridge half on a running node, timed by a fake clock.
type keepEnv struct {
	*storeEnv
	dev   *fabrictest.Device
	clock *clocktest.Fake
}

func newKeepEnv(t *testing.T) *keepEnv {
	t.Helper()
	e := &keepEnv{
		storeEnv: &storeEnv{t: t}, clock: clocktest.New(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)),
		dev: fabrictest.NewSite(t, fabrictest.Options{Logger: slog.New(slog.DiscardHandler)}).AddDevice(fabrictest.Topology{}),
	}
	e.start()
	t.Cleanup(func() { e.s.Shutdown(context.Background()) })
	return e
}

// start puts a new half on the node, as the daemon does.
func (e *keepEnv) start() {
	e.t.Helper()
	e.n, e.s = e.dev.Node(), New(Options{Surface: matter16, Clock: e.clock, Logger: slog.New(slog.NewTextHandler(&e.logs, nil))})
	if err := e.s.Start(e.t.Context(), e.n); err != nil {
		e.t.Fatal(err)
	}
}

// restart is the daemon's: the clock stands at at when it runs again.
func (e *keepEnv) restart(at time.Time) {
	e.t.Helper()
	e.s.Shutdown(e.t.Context())
	if err := e.dev.Restart(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
	e.clock = clocktest.New(at)
	e.start()
}

func (e *keepEnv) declare(list ...string) map[string]any {
	e.t.Helper()
	res, _ := e.must("declare", devices(list...)).(map[string]any)
	return res
}

func (e *keepEnv) number(key string) uint16 {
	e.t.Helper()
	ep, ok := e.s.devices[key].dev.EndpointNumber()
	if !ok {
		e.t.Fatalf("%s has no endpoint number", key)
	}
	return uint16(ep)
}

// kept are the keys in retention as the store has them.
func (e *keepEnv) kept() []string {
	e.t.Helper()
	r := retention{}
	if err := r.load(e.t.Context(), e.n.Store()); err != nil {
		e.t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(r.steps))
}

// logged reports whether one line of the log holds every one of words.
func (e *keepEnv) logged(words ...string) bool {
	for line := range strings.Lines(e.logs.String()) {
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(line, w) }) {
			return true
		}
	}
	return false
}

// TestUndeclaredKeyComesBack: a device no longer declared leaves at once and is
// named in the log; declared again it has its endpoint number, and a lock its
// codes: after an empty or a partial declaration, the first one of a run
// included, and after a remove.
func TestUndeclaredKeyComesBack(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		leave   func(e *keepEnv) map[string]any
		removed []string
	}{
		"restart, empty declaration":   {func(e *keepEnv) map[string]any { e.restart(now); return e.declare() }, []string{"l", "lamp"}},
		"restart, partial declaration": {func(e *keepEnv) map[string]any { e.restart(now); return e.declare(lamp) }, []string{"l"}},
		"partial declaration":          {func(e *keepEnv) map[string]any { return e.declare(lamp) }, []string{"l"}},
		"remove, partial declaration": {func(e *keepEnv) map[string]any {
			e.must("remove", `{"device":"l"}`)
			return e.declare(lamp)
		}, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newKeepEnv(t)
			e.declare(lamp, lockDevice("l", ""))
			if err := e.addPIN("l", lockPIN); err != nil {
				t.Fatal(err)
			}
			number := e.number("l")
			if got, _ := c.leave(e)["removed"].([]string); !slices.Equal(got, c.removed) {
				t.Errorf("removed %v, want %v", got, c.removed)
			}
			if e.s.devices["l"] != nil || serves(e.n, "l") {
				t.Error("the device has not left")
			}
			if !e.logged("level=INFO", "fabricserver.bridge.undeclared", `"l"`) && !e.logged("level=INFO", "fabricserver.bridge.undeclared", "[l") {
				t.Errorf("the log does not name it:\n%s", e.logs.String())
			}
			e.declare(`{"key":"new","type":"OnOffLight"}`, lamp, lockDevice("l", ""))
			if got := e.number("l"); got != number {
				t.Errorf("endpoint number %d, had %d", got, number)
			}
			e.want("declared again", true, "l", lockPIN)
			if kept := e.kept(); len(kept) != 0 {
				t.Errorf("declared keys in retention: %v", kept)
			}
		})
	}
}

// TestFirstDeclarationNamesWhatLeft: a node that waited for its client starts
// with the first declaration and holds the numbers of the earlier run only from
// then on; what the declaration leaves out is named and kept all the same.
func TestFirstDeclarationNamesWhatLeft(t *testing.T) {
	e := newStoreEnv(t, nil)
	start := func() {
		e.s.opts.Primed = func() {
			if err := e.n.Start(context.WithoutCancel(t.Context())); err != nil {
				t.Error(err)
			}
		}
	}
	start()
	e.must("declare", devices(lamp, lockDevice("l", "")))
	e.restart()
	start()
	e.logs.Reset()
	res, _ := e.must("declare", devices(lamp)).(map[string]any)
	if got, _ := res["removed"].([]string); !slices.Equal(got, []string{"l"}) {
		t.Errorf("removed %v, want l", got)
	}
	if !strings.Contains(e.logs.String(), "fabricserver.bridge.undeclared count=1 keys=[l]") {
		t.Error("the log does not name l")
	}
	if n, kept := e.s.retention.steps["l"]; !kept || n != 0 {
		t.Errorf("l is kept: %v, for %d steps", kept, n)
	}
}

func serves(n *node.Node, key string) bool {
	return slices.ContainsFunc(n.Topology().Devices, func(d node.BridgedDevice) bool { return d.Key != nil && d.Key.String() == key })
}

// TestRetentionEnds: what is kept of an undeclared key is freed once the half
// ran RetainFor without it being declared, across a restart, with the key in
// the log, and no sooner for a clock that is set back or far ahead.
func TestRetentionEnds(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	e := newKeepEnv(t)
	e.declare(lamp, lockDevice("l", ""))
	if err := e.addPIN("l", lockPIN); err != nil {
		t.Fatal(err)
	}
	number := e.number("l")
	e.declare(lamp)

	e.clock.StepWall(50 * 365 * 24 * time.Hour)
	e.clock.Advance(10 * 24 * time.Hour)
	e.restart(now.Add(90 * 365 * 24 * time.Hour)) // far ahead
	e.declare(lamp)
	e.clock.Advance(10 * 24 * time.Hour)
	e.restart(now.Add(-50 * 365 * 24 * time.Hour)) // a clock that lost its time
	e.declare(lamp)
	e.clock.Advance(10 * 24 * time.Hour)
	if kept := e.kept(); !slices.Equal(kept, []string{"l"}) || len(e.stored("l").Credentials) != 1 {
		t.Fatalf("freed before its time: kept %v, %d codes", kept, len(e.stored("l").Credentials))
	}
	e.clock.Advance(retainStep)
	if kept := e.kept(); len(kept) != 0 || len(e.stored("l").Credentials) != 0 {
		t.Fatalf("kept beyond its time: %v, %d codes", kept, len(e.stored("l").Credentials))
	}
	if !e.logged("level=INFO", "fabricserver.bridge.freed", "[l]", "not declared for 720h") {
		t.Errorf("the log does not name what was freed:\n%s", e.logs.String())
	}
	e.declare(lamp, lockDevice("l", ""))
	if got := e.number("l"); got == number {
		t.Errorf("the freed key has its number %d back", got)
	}
	e.want("freed", false, "l", lockPIN)
}

// TestRetentionLeavesTheHostsEndpoints: an endpoint the host itself puts on the
// Aggregator is not freed for being away at one declaration.
func TestRetentionLeavesTheHostsEndpoints(t *testing.T) {
	e := newKeepEnv(t)
	profile, err := matter16.Version.Profile()
	if err != nil {
		t.Fatal(err)
	}
	typ, _ := device.Lookup(profile, datatype.DeviceTypeID(schema.DeviceTypeByName("OnOffLight").ID))
	add := func() {
		t.Helper()
		dev, err := device.New(t.Context(), typ, device.Options{Surface: matter16, StableKey: device.StringKey("own")})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.n.Aggregator().Add(t.Context(), dev); err != nil {
			t.Fatal(err)
		}
	}
	serves := func() bool {
		return slices.ContainsFunc(e.n.Endpoints(), func(ep node.EndpointInfo) bool { return ep.Key != nil && ep.Key.String() == "own" })
	}
	add()
	if err := e.n.Aggregator().Remove(t.Context(), device.StringKey("own")); err != nil {
		t.Fatal(err)
	}
	e.declare(lamp)
	if !slices.Contains(e.kept(), "own") {
		t.Fatalf("kept %v, want the key that is away", e.kept())
	}
	add()
	e.clock.Advance(RetainFor + 2*retainStep)
	if !serves() {
		t.Error("the host's endpoint was freed while served")
	}
}

// TestRetentionStartsAnew: a key declared in between starts its retention anew.
func TestRetentionStartsAnew(t *testing.T) {
	e := newKeepEnv(t)
	const b = `{"key":"b","type":"OnOffLight"}`
	for range 3 {
		e.declare(lamp, b)
		e.declare(lamp)
		e.clock.Advance(20 * 24 * time.Hour)
	}
	if kept := e.kept(); !slices.Equal(kept, []string{"b"}) {
		t.Fatalf("kept %v", kept)
	}
}

// TestRetentionBound: of more undeclared keys than MaxRetainedKeys the ones
// longest undeclared are freed, so a client that cycles fresh keys leaves no
// more behind.
func TestRetentionBound(t *testing.T) {
	prev := maxRetainedKeys
	maxRetainedKeys = 2
	t.Cleanup(func() { maxRetainedKeys = prev })
	e := newKeepEnv(t)
	for _, key := range []string{"z", "y", "x", "w"} {
		e.declare(`{"key":"` + key + `","type":"OnOffLight"}`)
		e.must("remove", `{"device":"`+key+`"}`)
		e.clock.Advance(retainStep)
	}
	if kept := e.kept(); !slices.Equal(kept, []string{"w", "x"}) {
		t.Errorf("kept %v, want the two latest", kept)
	}
	retained, err := e.n.Aggregator().Retained(t.Context())
	if err != nil || len(retained) != 2 {
		t.Errorf("the node retains %v %v", retained, err)
	}
	if !e.logged("fabricserver.bridge.freed", "[z]", "more than 2 keys") {
		t.Errorf("the log does not name what was freed:\n%s", e.logs.String())
	}
	if MaxRetainedKeys+2*MaxDeclaredDevices >= 65533 {
		t.Error("the kept numbers can take a new device's")
	}
}

// TestForgetEndsRetention: forget frees what is kept of a key at once.
func TestForgetEndsRetention(t *testing.T) {
	e := newKeepEnv(t)
	e.declare(lamp, lockDevice("l", ""))
	if err := e.addPIN("l", lockPIN); err != nil {
		t.Fatal(err)
	}
	e.declare(lamp)
	e.must("forget", `{"device":"l"}`)
	if kept := e.kept(); len(kept) != 0 || len(e.stored("l").Credentials) != 0 {
		t.Fatalf("kept %v, %d codes", kept, len(e.stored("l").Credentials))
	}
	if !e.logged("fabricserver.bridge.freed", "[l]", "reason=forget") {
		t.Errorf("not logged:\n%s", e.logs.String())
	}
}

// TestRetentionFailures: a store that fails frees nothing early and fails no
// declaration; what could not be freed is freed with the next step.
func TestRetentionFailures(t *testing.T) {
	refused := errors.New("refused by the test")
	e := newKeepEnv(t)
	e.declare(lamp, `{"key":"b","type":"OnOffLight"}`)
	restore := SetAggregatorRetained(func(context.Context, *node.Aggregator) ([]node.RetainedEndpoint, error) { return nil, refused })
	e.declare(lamp)
	restore()
	if !e.logged("level=WARN", "fabricserver.bridge.retention", refused.Error()) {
		t.Errorf("the failed listing is not logged:\n%s", e.logs.String())
	}
	restore = SetBatchForget(func(*node.Batch, device.SourceKey) error { return refused })
	e.clock.Advance(RetainFor + retainStep)
	restore()
	if kept := e.kept(); !slices.Equal(kept, []string{"b"}) {
		t.Fatalf("kept %v", kept)
	}
	e.clock.Advance(retainStep)
	if kept := e.kept(); len(kept) != 0 {
		t.Fatalf("kept %v", kept)
	}
	// A record that does not parse starts the retention anew.
	e.declare(lamp, `{"key":"b","type":"OnOffLight"}`)
	e.declare(lamp)
	e.clock.Advance(20 * 24 * time.Hour)
	if err := e.n.Store().SetSetting(t.Context(), settingUndeclared, "{"); err != nil {
		t.Fatal(err)
	}
	e.restart(time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC))
	e.declare(lamp)
	e.clock.Advance(20 * 24 * time.Hour)
	if kept := e.kept(); !slices.Equal(kept, []string{"b"}) {
		t.Fatalf("kept %v", kept)
	}
}
