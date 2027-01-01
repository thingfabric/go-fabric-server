// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package controllerapi

import (
	"bytes"
	"crypto/rand"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller"

	"thingfabric.dev/go-fabric-server/internal/sealfile"
	"thingfabric.dev/go-fabric-server/protocol"
)

// validDataset is a Thread operational dataset that reads as MeshCoP TLVs
// (matter.js packages/protocol/test/thread/OperationalDatasetTest.ts:11-12
// at effbe2151).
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
	cfg, err := openSettings(dir, slog.New(slog.NewTextHandler(&logs, nil)), sealfile.Keys{})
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
	cfg, err := openSettings(dir, slog.New(slog.DiscardHandler), sealfile.Keys{})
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
	again, err := openSettings(dir, slog.New(slog.DiscardHandler), sealfile.Keys{})
	if err != nil || len(again.data.Thread) != 1 || again.data.Thread[0].Dataset != validDataset {
		t.Fatalf("reopened: %+v, %v", again, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "server.json.tmp-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

// TestSettingsUnchangedOnFailedSave pins the settings store's memory to
// what server.json holds: a change whose save fails leaves
// every entry and the label as they were, and the error is the save's,
// not a refusal of the value (isInvalidSetting).
func TestSettingsUnchangedOnFailedSave(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory the test cannot write")
	}
	dir := t.TempDir()
	cfg, err := openSettings(dir, slog.New(slog.DiscardHandler), sealfile.Keys{})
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

func testSealer(t *testing.T) sealfile.Sealer {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	s, err := controller.NewAESGCMSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestSettingsSealedAtRest (#85): under a seal key a
// server.json in clear is read and sealed when the server starts
// (sealAtRest); the sealed file holds no password in clear, opens under
// its key and is refused without it or under another; a rotation opens
// it under the previous key and seals it under the new one. Without a key
// nothing changes (the other tests of this file read clear JSON).
func TestSettingsSealedAtRest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.json")
	log := slog.New(slog.DiscardHandler)
	inClear, err := openSettings(dir, log, sealfile.Keys{})
	if err != nil {
		t.Fatal(err)
	}
	if err := inClear.setWifi("w", "home", "secret-password"); err != nil {
		t.Fatal(err)
	}
	key, next := testSealer(t), testSealer(t)
	// Migration: read in clear, sealed at Start, not before.
	s, err := openSettings(dir, log, sealfile.Keys{Current: key})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !bytes.Contains(b, []byte("secret-password")) {
		t.Fatal("server.json sealed before Start")
	}
	if err := s.sealAtRest(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || bytes.Contains(b, []byte("secret-password")) || !sealfile.IsSealed(b) {
		t.Fatalf("after sealAtRest: %s %v", b, err)
	}
	// Round trip under its key; refused without it and under another.
	again, err := openSettings(dir, log, sealfile.Keys{Current: key})
	if err != nil {
		t.Fatal(err)
	}
	if w, _, _ := again.credentials(new("w"), nil); w == nil || w.Credentials != "secret-password" {
		t.Fatalf("sealed round trip: %+v", w)
	}
	if _, err := openSettings(dir, log, sealfile.Keys{}); !errors.Is(err, sealfile.ErrNoKey) {
		t.Fatalf("no key: %v", err)
	}
	if _, err := openSettings(dir, log, sealfile.Keys{Current: next}); !errors.Is(err, sealfile.ErrWrongKey) {
		t.Fatalf("another key: %v", err)
	}
	// Rotation: opened under the previous key, sealed under the new one.
	rotated, err := openSettings(dir, log, sealfile.Keys{Current: next, Previous: key})
	if err != nil {
		t.Fatal(err)
	}
	if err := rotated.sealAtRest(); err != nil {
		t.Fatal(err)
	}
	if _, err := openSettings(dir, log, sealfile.Keys{Current: next}); err != nil {
		t.Fatalf("after the rotation, under the new key: %v", err)
	}
	if _, err := openSettings(dir, log, sealfile.Keys{Current: key}); !errors.Is(err, sealfile.ErrWrongKey) {
		t.Fatalf("after the rotation, under the old key: %v", err)
	}
}

// TestNormalizeLabel holds matterjs-server's normalizeFabricLabel
// (packages/ws-controller/src/server/ConfigStorage.ts:50-53 at 8e5c5ea4): the
// spaces around a label go, an empty one is the default, and 32 bytes of whole
// runes stay, with no space at the end.
func TestNormalizeLabel(t *testing.T) {
	for in, want := range map[string]string{
		"  Home  ":                            "Home",
		"   ":                                 defaultFabricLabel,
		strings.Repeat("a", 40):               strings.Repeat("a", 32),
		strings.Repeat("ä", 20):               strings.Repeat("ä", 16),
		strings.Repeat("a", 31) + " b":        strings.Repeat("a", 31),
		"x" + strings.Repeat("ä", 15) + "ä12": "x" + strings.Repeat("ä", 15),
	} {
		if got := normalizeLabel(in); got != want {
			t.Errorf("normalizeLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestCredentialBounds: a value longer than a node could take, a long id and
// an entry beyond the count are refused as invalid; what is stored already
// loads, and can be replaced and removed.
func TestCredentialBounds(t *testing.T) {
	dir := t.TempDir()
	long := strings.Repeat("x", 100)
	doc := `{"wifi":[{"id":"` + long + `","ssid":"` + long + `","credentials":"` + long + `"}]}`
	if err := os.WriteFile(filepath.Join(dir, SettingsFile), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := openSettings(dir, slog.New(slog.DiscardHandler), sealfile.Keys{})
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.setWifi(long, "home", "password"); err != nil {
		t.Errorf("a stored long id: %v", err)
	}
	x := func(n int) string { return strings.Repeat("x", n) }
	dataset := func(n int) string { return strings.Repeat("ab", n) }
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"an SSID of 32 bytes":     {cfg.setWifi("a", x(32), "p"), true},
		"an SSID of 33 bytes":     {cfg.setWifi("b", x(33), "p"), false},
		"no SSID":                 {cfg.setWifi("b", "", "p"), false},
		"a password of 64 bytes":  {cfg.setWifi("a", "s", x(64)), true},
		"a password of 65 bytes":  {cfg.setWifi("b", "s", x(65)), false},
		"an id of 64 bytes":       {cfg.setWifi(x(64), "s", "p"), true},
		"an id of 65 bytes":       {cfg.setWifi(x(65), "s", "p"), false},
		"a dataset of 254 bytes":  {cfg.setThread("a", dataset(254)), true},
		"a dataset of 255 bytes":  {cfg.setThread("b", dataset(255)), false},
		"a Thread id of 65 bytes": {cfg.setThread(x(65), dataset(9)), false},
	} {
		if (c.err == nil) != c.want || (c.err != nil && !isInvalidSetting(c.err)) {
			t.Errorf("%s: %v", name, c.err)
		}
	}
	for i := len(cfg.data.Wifi); i < maxCredentials; i++ {
		if err := cfg.setWifi("w"+strconv.Itoa(i), "s", "p"); err != nil {
			t.Fatalf("Wi-Fi entry %d: %v", i+1, err)
		}
	}
	for i := len(cfg.data.Thread); i < maxCredentials; i++ {
		if err := cfg.setThread("t"+strconv.Itoa(i), dataset(9)); err != nil {
			t.Fatalf("Thread entry %d: %v", i+1, err)
		}
	}
	if err := cfg.setWifi("one-more", "s", "p"); !isInvalidSetting(err) {
		t.Errorf("Wi-Fi entry %d: %v", maxCredentials+1, err)
	}
	if err := cfg.setThread("one-more", dataset(9)); !isInvalidSetting(err) {
		t.Errorf("Thread entry %d: %v", maxCredentials+1, err)
	}
	if err := cfg.setWifi("a", "changed", "p"); err != nil {
		t.Errorf("a stored entry of a full list: %v", err)
	}
	if err := cfg.removeWifi(long); err != nil {
		t.Fatal(err)
	}
	if err := cfg.setWifi("one-more", "s", "p"); err != nil {
		t.Errorf("after a removal: %v", err)
	}
}
