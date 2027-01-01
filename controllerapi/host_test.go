// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/ble"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-fabric-server/controllerapi"
)

// TestHostCredentials: the host side of the credential store — the list
// by name, the set and remove rules, the secrets for a commissioning, and
// the store persisted for the next start.
func TestHostCredentials(t *testing.T) {
	dir := t.TempDir()
	s, err := controllerapi.New(controllerapi.Options{MatterVersion: surface.Matter16, StoragePath: dir})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Credentials(); len(got) != 0 {
		t.Fatalf("empty store lists %+v", got)
	}
	if err := s.SetWiFiCredential("home", "", "pass"); !errors.Is(err, controllerapi.ErrInvalidCredential) {
		t.Fatalf("blank ssid: %v", err)
	}
	if err := s.SetWiFiCredential("home", "HomeNet", ""); !errors.Is(err, controllerapi.ErrInvalidCredential) {
		t.Fatalf("new entry without a passphrase: %v", err)
	}
	if err := s.SetWiFiCredential("home", "HomeNet", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWiFiCredential("home", "HomeNet", ""); err != nil {
		t.Fatalf("blank passphrase for the unchanged SSID: %v", err)
	}
	if ssid, pass, ok := s.WiFiCredential("home"); !ok || ssid != "HomeNet" || pass != "secret" {
		t.Fatalf("wifi home: %q %q %v", ssid, pass, ok)
	}
	if _, _, ok := s.WiFiCredential("other"); ok {
		t.Fatal("an unknown wifi id is found")
	}
	if _, err := s.SetThreadDataset(t.Context(), "mesh", nil); !errors.Is(err, controllerapi.ErrInvalidCredential) {
		t.Fatalf("empty dataset: %v", err)
	}
	if _, err := s.SetThreadDataset(t.Context(), "mesh", []byte{0x0e}); !errors.Is(err, controllerapi.ErrInvalidCredential) {
		t.Fatalf("truncated dataset: %v", err)
	}
	ds, _ := hex.DecodeString("0e080000000000010000000300000f35060004001fffe0020811111111222222220708fd000000000000000510001122334455667788" +
		"99aabbccddeeff030e4f70656e54687265616444656d6f010212340410445f2b5ca6f2a93a55ce570a70efeecb0c0402a0f7f8")
	if warning, err := s.SetThreadDataset(t.Context(), "mesh", ds); err != nil || warning != "" {
		t.Fatal(err)
	}
	if got, ok := s.ThreadDataset("mesh"); !ok || hex.EncodeToString(got) != hex.EncodeToString(ds) {
		t.Fatalf("thread mesh: %v", ok)
	}
	want := []controllerapi.Credential{{Kind: "wifi", ID: "home", Name: "HomeNet"}, {Kind: "thread", ID: "mesh", Name: "OpenThreadDemo"}}
	got := s.Credentials()
	if len(got) != 2 || got[1].Dataset == nil || *got[1].Dataset.Channel != 15 {
		t.Fatalf("credentials %+v", got)
	}
	got[1].Dataset = nil // TestCredentialDataset holds the rest of it
	if got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("credentials %+v", got)
	}

	// The store is server.json: a second server on the directory lists it.
	s2, err := controllerapi.New(controllerapi.Options{MatterVersion: surface.Matter16, StoragePath: dir})
	if err != nil {
		t.Fatal(err)
	}
	if got := s2.Credentials(); len(got) != 2 {
		t.Fatalf("after a restart %+v", got)
	}

	// An id-less set stores the default entry, the one listed Default
	// (the pages preselect it, go-fabric-ui contract 0.7.1).
	if err := s.SetWiFiCredential("", "Fallback", "secret"); err != nil {
		t.Fatal(err)
	}
	if got := s.Credentials(); len(got) != 3 || got[0] != (controllerapi.Credential{Kind: "wifi", ID: "default", Name: "Fallback", Default: true}) || got[1].Default || got[2].Default {
		t.Fatalf("with a default entry %+v", got)
	}
	if err := s.RemoveCredential("wifi", "default"); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ kind, id string }{{"wifi", "home"}, {"thread", "mesh"}} {
		if err := s.RemoveCredential(c.kind, c.id); err != nil {
			t.Fatal(err)
		}
		if err := s.RemoveCredential(c.kind, c.id); !errors.Is(err, controllerapi.ErrUnknownCredential) {
			t.Fatalf("second remove of %s %s: %v", c.kind, c.id, err)
		}
	}
	if err := s.RemoveCredential("zigbee", "x"); !errors.Is(err, controllerapi.ErrUnknownCredential) {
		t.Fatalf("unknown kind: %v", err)
	}
	if got := s.Credentials(); len(got) != 0 {
		t.Fatalf("after remove %+v", got)
	}
}

// TestHostFabricLabel: the host's label is the command's — normalized and
// stored; refused while --default-fabric-label pins it.
func TestHostFabricLabel(t *testing.T) {
	s, err := controllerapi.New(controllerapi.Options{MatterVersion: surface.Matter16})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetFabricLabel(context.Background(), "  Pages  "); err != nil || s.FabricLabel() != "Pages" {
		t.Fatalf("label %q, %v", s.FabricLabel(), err)
	}
	if err := s.SetFabricLabel(context.Background(), ""); err != nil || s.FabricLabel() != "HomeAssistant" {
		t.Fatalf("empty label %q, %v", s.FabricLabel(), err)
	}
	p, err := controllerapi.New(controllerapi.Options{MatterVersion: surface.Matter16, DefaultFabricLabel: "Pinned"})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetFabricLabel(context.Background(), "Pages"); !errors.Is(err, controllerapi.ErrLabelPinned) || p.FabricLabel() != "Pinned" {
		t.Fatalf("pinned: %q, %v", p.FabricLabel(), err)
	}
	for _, c := range []struct{ in, want string }{
		{strings.Repeat("a", 40), strings.Repeat("a", 32)},
		// 32 runes of two bytes: 16 of them fill the 32 bytes.
		{strings.Repeat("ä", 32), strings.Repeat("ä", 16)},
		// A three-byte rune across the bound is dropped whole.
		{strings.Repeat("a", 31) + "€", strings.Repeat("a", 31)},
	} {
		if err := s.SetFabricLabel(context.Background(), c.in); err != nil || s.FabricLabel() != c.want {
			t.Errorf("label %q: %q, %v; want %q", c.in, s.FabricLabel(), err, c.want)
		}
	}
	q, err := controllerapi.New(controllerapi.Options{MatterVersion: surface.Matter16, DisableAutoSubscription: true})
	if err != nil {
		t.Fatal(err)
	}
	if po := q.PairOptions(); po.AutoSubscribe != client.AutoSubscribeOff || po.BLE != nil {
		t.Fatalf("pair options %+v", po)
	}
}

// TestFabricLabelMultibyte: a label of 32 two-byte runes is stored cut
// to 32 bytes, and the controller starts with the stored label (go-fabric
// refuses a fabric label beyond 32 bytes at the fabric's creation).
func TestFabricLabelMultibyte(t *testing.T) {
	dir := t.TempDir()
	s, err := controllerapi.New(controllerapi.Options{MatterVersion: surface.Matter16, StoragePath: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetFabricLabel(context.Background(), strings.Repeat("ö", 32)); err != nil {
		t.Fatal(err)
	}
	cut := s.FabricLabel()
	if cut != strings.Repeat("ö", 16) {
		t.Fatalf("label %q", cut)
	}
	e := newEnv(t, envOptions{
		server:    controllerapi.Options{StoragePath: dir},
		configure: func(c *controller.Config) { c.Label = cut },
	})
	if got := e.api.FabricLabel(); got != cut {
		t.Fatalf("the stored label at the next start %q", got)
	}
	n := e.commission()
	waitFor(t, func() bool {
		f, err := e.client.GetMatterFabrics(e.ctx, n.NodeID)
		return err == nil && len(f) == 1 && f[0]["fabric_label"] == cut
	})
}

// TestStoredLabelCut: a server.json of 0.9.3, whose fabric label of 32
// two-byte runes (64 bytes) was within 0.9.3's 32 characters, is cut at
// load to 32 bytes on a rune boundary, logged at Warn and saved back; the
// controller starts with the cut label.
func TestStoredLabelCut(t *testing.T) {
	dir := t.TempDir()
	stored := strings.Repeat("ö", 32)
	raw, err := json.Marshal(map[string]any{"fabric_label": stored, "wifi": []any{}, "thread": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "server.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	s, err := controllerapi.New(controllerapi.Options{MatterVersion: surface.Matter16, StoragePath: dir, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	cut := strings.Repeat("ö", 16)
	if s.FabricLabel() != cut {
		t.Fatalf("label %q", s.FabricLabel())
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "fabricserver.label.cut") || !strings.Contains(logs.String(), "bytes=64") {
		t.Fatalf("no Warn: %s", logs.String())
	}
	saved, err := os.ReadFile(filepath.Join(dir, "server.json"))
	if err != nil || !strings.Contains(string(saved), `"fabric_label": "`+cut+`"`) {
		t.Fatalf("server.json after the load: %s %v", saved, err)
	}
	e := newEnv(t, envOptions{
		server:    controllerapi.Options{StoragePath: dir},
		configure: func(c *controller.Config) { c.Label = cut },
	})
	if got := e.api.FabricLabel(); got != cut {
		t.Fatalf("the label at the start %q", got)
	}
}

// TestLabelOfAFabricWithoutSettings: a controller whose fabric has a label and
// whose server.json is gone keeps the label; a label somebody chose wins.
func TestLabelOfAFabricWithoutSettings(t *testing.T) {
	for _, c := range []struct {
		name, stored, pinned, want string
	}{
		{"no server.json", "", "", "Haus"},
		{"a stored label", "Garten", "", "Garten"},
		{"a pinned label", "", "Keller", "Keller"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.stored != "" {
				if err := os.WriteFile(filepath.Join(dir, controllerapi.SettingsFile), []byte(`{"fabric_label":"`+c.stored+`"}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var logs logBuffer
			e := newEnv(t, envOptions{
				server:    controllerapi.Options{StoragePath: dir, DefaultFabricLabel: c.pinned, Logger: slog.New(slog.NewTextHandler(&logs, nil))},
				configure: func(cfg *controller.Config) { cfg.Label = "Haus" },
			})
			if got := e.api.FabricLabel(); got != c.want {
				t.Fatalf("the label %q, want %q", got, c.want)
			}
			// The label is brought to the fabric in the background.
			waitFor(t, func() bool { return e.ctrl.Fabric().CurrentLabel() == c.want })
			if adopted := strings.Contains(logs.String(), "fabricserver.label.adopted"); adopted != (c.want == "Haus") {
				t.Fatalf("adopted: %v\n%s", adopted, logs.String())
			}
			if got := e.api.StartLabel(); got != c.want {
				t.Fatalf("the next start's label %q", got)
			}
		})
	}
	s, err := controllerapi.New(controllerapi.Options{MatterVersion: surface.Matter16, StoragePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.StartLabel(); got != "" {
		t.Fatalf("without server.json the controller is given the label %q", got)
	}
}

// TestBluetoothComesLater: a central brought after the server's start is what
// the commissionings use, and every connection is told.
func TestBluetoothComesLater(t *testing.T) {
	e := newEnv(t, envOptions{})
	info := func() bool {
		var i struct {
			BluetoothEnabled bool `json:"bluetooth_enabled"`
		}
		if err := e.client.Call(e.ctx, "server_info", nil, &i); err != nil {
			t.Fatal(err)
		}
		return i.BluetoothEnabled
	}
	if info() || e.api.PairOptions().BLE != nil {
		t.Fatal("Bluetooth without a central")
	}
	central := struct{ ble.Central }{}
	e.api.SetBLE(central)
	e.waitEvent(e.client, "server_info_updated", nil)
	if !info() || e.api.PairOptions().BLE != central {
		t.Fatal("the central is not used")
	}
	e.api.SetBLE(nil)
	if info() || e.api.PairOptions().BLE != nil {
		t.Fatal("the central is still used")
	}
}
