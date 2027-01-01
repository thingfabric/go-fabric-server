// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"thingfabric.dev/go-fabric/controller/ble"

	"thingfabric.dev/go-fabric-server/controllerapi"
)

// fakeCentral stands in for the BlueZ central: no BLE in CI.
type fakeCentral struct{ ble.Central }

// stubCentral replaces newCentral for one test and records the adapter
// names it was asked for.
func stubCentral(t *testing.T, c ble.Central, err error) *[]string {
	t.Helper()
	var asked []string
	prev := newCentral
	newCentral = func(_ context.Context, name string) (ble.Central, error) {
		asked = append(asked, name)
		return c, err
	}
	t.Cleanup(func() { newCentral = prev })
	return &asked
}

// TestBluetoothAdapterWired: --bluetooth-adapter opens the BlueZ central
// on the adapter it names and the controller half's Options.BLE carries it.
func TestBluetoothAdapterWired(t *testing.T) {
	fake := &fakeCentral{}
	asked := stubCentral(t, fake, nil)

	if c, err := adapterCentral(t.Context(), ""); c != nil || err != nil {
		t.Fatalf("no adapter: %v %v", c, err)
	}
	if len(*asked) != 0 {
		t.Fatalf("no adapter opened %v", *asked)
	}
	for _, adapter := range []string{"0", "hci1"} {
		c, err := adapterCentral(t.Context(), adapter)
		if err != nil || c != fake {
			t.Fatalf("%s: %v %v", adapter, c, err)
		}
	}
	if got := *asked; len(got) != 2 || got[0] != "hci0" || got[1] != "hci1" {
		t.Fatalf("adapters %v, want [hci0 hci1]", got)
	}

	c, err := adapterCentral(t.Context(), "0")
	if err != nil {
		t.Fatal(err)
	}
	api, err := controllerapi.New(controllerOptions(Config{StoragePath: t.TempDir()}, slog.New(slog.DiscardHandler), new(slog.LevelVar), nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := api.PairOptions().BLE; got != nil {
		t.Fatalf("a central before one opened: %v", got)
	}
	api.SetBLE(c)
	if api.PairOptions().BLE != fake {
		t.Fatalf("the pairings' central %v, want the adapter's", api.PairOptions().BLE)
	}
	if o := controllerOptions(Config{MaxConnections: 5}, slog.New(slog.DiscardHandler), new(slog.LevelVar), nil, nil); o.MaxConnections != 5 {
		t.Fatalf("--max-connections: Options.MaxConnections %d", o.MaxConnections)
	}

	stubCentral(t, nil, errors.New("bluez: no such adapter"))
	if _, err := adapterCentral(t.Context(), "7"); err == nil || err.Error() != "--bluetooth-adapter 7: bluez: no such adapter" {
		t.Fatalf("refusal: %v", err)
	}
}
