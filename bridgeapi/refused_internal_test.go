// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// refusals are the errors of a declare's answer by key.
func refusals(t *testing.T, res any) map[string]string {
	t.Helper()
	m, _ := res.(map[string]any)
	list, ok := m["devices"].([]declared)
	if !ok {
		t.Fatalf("declare answered %v", res)
	}
	out := map[string]string{}
	for _, d := range list {
		if d.Error != "" {
			out[d.Key] = d.Error
		}
	}
	return out
}

// TestRefusedDeviceAlone: a device the half cannot build is refused with its
// own error and the others are applied. Served before, it stays as it was; the
// first declaration after a restart does not serve it and keeps its number and
// codes, for as long as the client names it.
func TestRefusedDeviceAlone(t *testing.T) {
	const badLock = `{"key":"l","type":"DoorLock","clusters":{"DoorLock":{"initial":{"lockState":"wide open"}}}}`
	const other = `{"key":"o","type":"OnOffLight"}`
	e := newKeepEnv(t)
	e.declare(lamp, lockDevice("l", ""))
	if err := e.addPIN("l", lockPIN); err != nil {
		t.Fatal(err)
	}
	number := e.number("l")

	refused := refusals(t, e.must("declare", devices(badLock, other, lamp)))
	if len(refused) != 1 || !strings.Contains(refused["l"], "devices[0].clusters.DoorLock.initial") {
		t.Errorf("refused %v, want l alone", refused)
	}
	if !serves(e.n, "o") || !serves(e.n, "lamp") || !serves(e.n, "l") {
		t.Error("the others were not applied, or the refused device left")
	}
	e.want("refused while served", true, "l", lockPIN)
	if strings.Contains(e.logs.String(), "wide open") || !e.logged("level=WARN", "fabricserver.bridge.device_refused", "device=l") {
		t.Errorf("the refusal is not logged, or with the client's value:\n%s", e.logs.String())
	}

	e.restart(time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC))
	e.declare(lamp, badLock)
	if !serves(e.n, "lamp") || serves(e.n, "l") {
		t.Error("after a restart: want the lamp served and the refused lock not")
	}
	e.clock.Advance(RetainFor + 2*retainStep)
	e.declare(lamp, lockDevice("l", ""))
	if got := e.number("l"); got != number {
		t.Errorf("endpoint number %d, had %d", got, number)
	}
	e.want("declared right again", true, "l", lockPIN)
}

// TestAllRefusedStartsNothing: a declaration whose every device is refused does
// not start the waiting node, which would show it to the controllers empty; one
// that is empty does.
func TestAllRefusedStartsNothing(t *testing.T) {
	e := newStoreEnv(t, nil)
	primed := 0
	e.s.opts.Primed = func() { primed++ }
	e.must("declare", devices(`{"key":"a","type":"Nope"}`))
	if primed != 0 {
		t.Error("the node started without a device")
	}
	e.must("declare", devices())
	if primed != 1 {
		t.Errorf("primed %d times, want once", primed)
	}
}

// TestRemoveLeavesTheRefused: the removal of one device starts no retention of a
// key the declaration names, though this run never built its device.
func TestRemoveLeavesTheRefused(t *testing.T) {
	e := newKeepEnv(t)
	e.declare(lamp, lockDevice("l", ""))
	e.restart(time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC))
	e.declare(lamp, `{"key":"l","type":"NoSuchType"}`, `{"key":"x","type":"OnOffLight"}`)
	e.must("remove", `{"device":"x"}`)
	if kept := e.kept(); !slices.Equal(kept, []string{"x"}) {
		t.Errorf("the retention runs for %v, want the removed device alone", kept)
	}
}
