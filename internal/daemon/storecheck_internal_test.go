// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStoreCheck: which missing databases are told, of every store.
func TestStoreCheck(t *testing.T) {
	second := registryStore("second")
	for _, c := range []struct {
		name  string
		files map[string]string
		check func(storeCheck) error
		told  bool
	}{
		{"a first start", nil, func(s storeCheck) error { return s.check(primaryStore, bridgeCredentialsFile) }, false},
		{"the database there", map[string]string{primaryStore: "x", bridgeCredentialsFile: "{}"}, func(s storeCheck) error { return s.check(primaryStore, bridgeCredentialsFile) }, false},
		{"the passcode without the bridge's database", map[string]string{bridgeCredentialsFile: "{}"}, func(s storeCheck) error { return s.check(primaryStore, bridgeCredentialsFile) }, true},
		{"its lock file alone", map[string]string{primaryStore + ".lock": ""}, func(s storeCheck) error { return s.check(primaryStore) }, true},
		{"an emptied database", map[string]string{primaryStore: "", primaryStore + ".pid": "1"}, func(s storeCheck) error { return s.check(primaryStore) }, true},
		{"another half's files", map[string]string{controllerStore: "x"}, func(s storeCheck) error { return s.check(primaryStore, bridgeCredentialsFile) }, false},
		{"a node nodes.json names", nil, func(s storeCheck) error { return s.named(second) }, true},
		{"its database there", map[string]string{second: "x"}, func(s storeCheck) error { return s.named(second) }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range c.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var logs syncBuffer
			log := slog.New(slog.NewTextHandler(&logs, nil))
			l := newPartLedger(log)
			if err := c.check(storeCheck{c: Config{StoragePath: dir, parts: l}, log: log}); err != nil {
				t.Fatal(err)
			}
			if told := strings.Contains(logs.String(), "fabricserver.store.missing"); told != c.told || len(l.found()) > 0 != c.told {
				t.Fatalf("told %v, %d notes, want %v", told, len(l.found()), c.told)
			}
			err := c.check(storeCheck{c: Config{StoragePath: dir, parts: l, RequireExistingStore: true}, log: log})
			there := c.files[primaryStore] != "" || c.files[second] != ""
			if (err == nil) != there {
				t.Fatalf("with --require-existing-store: %v", err)
			}
		})
	}
}
