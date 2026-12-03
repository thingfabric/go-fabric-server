// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric-server/protocol"
)

// validDataset is a Thread operational dataset that reads as MeshCoP TLVs
// (go-fabric thread's parity vector, dataset_parity_matterjs_test.go).
const validDataset = "00010f02081122334455667788030a4f70656e5468726561640410000102030405060708090a0b0c0d0e0f0e080000000000010000"

// TestStoredThreadDatasetReported: a stored Thread dataset that is not a
// dataset (a hand-edited or damaged server.json) is logged by name when
// the store opens, kept so set_thread_dataset or remove can replace it,
// and a commissioning that names it is refused naming the entry instead
// of going on without the Thread network.
func TestStoredThreadDatasetReported(t *testing.T) {
	dir := t.TempDir()
	doc := `{"thread":[{"id":"good","dataset":"` + validDataset + `"},{"id":"bad","dataset":"zz"},{"id":"short","dataset":"0e08"}]}`
	if err := os.WriteFile(filepath.Join(dir, "server.json"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	cfg, err := openSettings(dir, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	out := logs.String()
	for _, id := range []string{"bad", "short"} {
		if !strings.Contains(out, "fabricserver.thread.invalid") || !strings.Contains(out, "id="+id) {
			t.Errorf("no log line names the invalid entry %q:\n%s", id, out)
		}
	}
	if strings.Contains(out, "id=good") {
		t.Errorf("the valid entry is reported:\n%s", out)
	}
	if len(cfg.data.Thread) != 3 {
		t.Errorf("entries kept: %d, want 3", len(cfg.data.Thread))
	}

	s := &Server{cfg: cfg}
	good := "good"
	if _, tn, perr := s.bleNetwork("commission_with_code", nil, &good); perr != nil || tn == nil || len(tn.OperationalDataset) == 0 {
		t.Fatalf("the valid entry: %v, %v", tn, perr)
	}
	bad := "bad"
	_, tn, perr := s.bleNetwork("commission_with_code", nil, &bad)
	if perr == nil || perr.ErrorCode != protocol.InvalidArguments || !strings.Contains(perr.Details, `"bad"`) {
		t.Fatalf("the invalid entry: %v, %+v", tn, perr)
	}
}

// TestSettingsSaveAtomic: server.json is written through a fresh
// temporary file of the directory, never through a fixed name, so a
// planted server.json.tmp symlink is not followed, and the file stays
// readable by the owner only.
func TestSettingsSaveAtomic(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, "server.json.tmp")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	cfg, err := openSettings(dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.setThread("t", validDataset); err != nil {
		t.Fatalf("save: %v", err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("the planted symlink was followed: the target now holds %q", b)
	}
	fi, err := os.Lstat(filepath.Join(dir, "server.json"))
	if err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("server.json: %v, %v", fi, err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("server.json mode %v, want 0600", fi.Mode().Perm())
	}
	again, err := openSettings(dir, slog.New(slog.DiscardHandler))
	if err != nil || len(again.data.Thread) != 1 || again.data.Thread[0].Dataset != validDataset {
		t.Fatalf("reopened: %+v, %v", again, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "server.json.tmp-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

// TestSettingsUnchangedOnFailedSave pins the settings store's memory to
// what server.json holds (SR-P1-err-06): a change whose save fails leaves
// every entry and the label as they were, and the error is the save's,
// not a refusal of the value (isInvalidSetting).
func TestSettingsUnchangedOnFailedSave(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory the test cannot write")
	}
	dir := t.TempDir()
	cfg, err := openSettings(dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.setWifi("w", "ssid", "pass"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.setThread("t", validDataset); err != nil {
		t.Fatal(err)
	}
	before := cfg.data
	before.Wifi = append([]wifiCredential(nil), cfg.data.Wifi...)
	before.Thread = append([]threadCredential(nil), cfg.data.Thread...)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	for name, change := range map[string]func() error{
		"setLabel":      func() error { return cfg.setLabel("NewLabel") },
		"setWifi new":   func() error { return cfg.setWifi("x", "ssid", "secret-pass") },
		"setWifi same":  func() error { return cfg.setWifi("w", "other", "other-pass") },
		"setThread":     func() error { return cfg.setThread("t", "0e08") },
		"setThread new": func() error { return cfg.setThread("u", validDataset) },
		"removeWifi":    func() error { return cfg.removeWifi("w") },
		"removeThread":  func() error { return cfg.removeThread("t") },
	} {
		err := change()
		if err == nil {
			t.Fatalf("%s: the save into a read-only directory succeeded", name)
		}
		if isInvalidSetting(err) {
			t.Errorf("%s: a save error reads as a refused value: %v", name, err)
		}
		if cfg.data.FabricLabel != before.FabricLabel || !slices.Equal(cfg.data.Wifi, before.Wifi) || !slices.Equal(cfg.data.Thread, before.Thread) {
			t.Fatalf("%s: memory changed by a failed save: %+v, want %+v", name, cfg.data, before)
		}
	}
	if err := cfg.setWifi("n", "ssid", ""); !isInvalidSetting(err) || err.Error() != "credentials must not be empty for a new entry" {
		t.Errorf("a blank password for a new entry: %v, want the refusal's text alone", err)
	}
}
