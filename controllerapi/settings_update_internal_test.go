// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi

import (
	"errors"
	"log/slog"
	"reflect"
	"testing"

	"thingfabric.dev/go-fabric-server/internal/sealfile"
)

// TestUpdateCarriesEveryField: update's copy holds every field of the
// settings, so a field server.json gains later is not dropped by the next
// change (SR-P1-data-194). The fixture sets every field: a new one fails
// here until it is set.
func TestUpdateCarriesEveryField(t *testing.T) {
	st, err := openSettings(t.TempDir(), slog.New(slog.DiscardHandler), sealfile.Keys{})
	if err != nil {
		t.Fatal(err)
	}
	st.data = settingsData{
		FabricLabel: "label",
		Wifi:        []wifiCredential{{ID: "w", SSID: "s", Credentials: "c"}},
		Thread:      []threadCredential{{ID: "t", Dataset: "0e08"}},
	}
	v := reflect.ValueOf(st.data)
	for i := range v.NumField() {
		if v.Field(i).IsZero() {
			t.Fatalf("the fixture leaves settingsData.%s zero", v.Type().Field(i).Name)
		}
	}
	before := st.data
	if err := st.update(func(*settingsData) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, st.data) {
		t.Fatalf("after an empty change: %+v, before %+v", st.data, before)
	}
}

// TestUpdateAfterAFailedDirectorySync: when the rename put the new
// server.json in place and only the directory's sync failed, the file
// holds the new value, so memory follows it and the change is answered
// as stored; the failed sync is logged (SR-P1-data-193).
func TestUpdateAfterAFailedDirectorySync(t *testing.T) {
	dir := t.TempDir()
	st, err := openSettings(dir, slog.New(slog.DiscardHandler), sealfile.Keys{})
	if err != nil {
		t.Fatal(err)
	}
	prev := syncSettingsDir
	syncSettingsDir = func(string) error { return errors.New("sync failed") }
	t.Cleanup(func() { syncSettingsDir = prev })
	if err := st.setLabel("new label"); err != nil {
		t.Fatalf("a failed directory sync after the rename: %v", err)
	}
	if got := st.label(); got != "new label" {
		t.Fatalf("memory %q", got)
	}
	again, err := openSettings(dir, slog.New(slog.DiscardHandler), sealfile.Keys{})
	if err != nil || again.label() != "new label" {
		t.Fatalf("the file: %q %v", again.label(), err)
	}
}
