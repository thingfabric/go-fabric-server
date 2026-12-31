// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// FuzzReadSealKey: a key file of any content is read or refused without a
// panic; a key it accepts is sealKeySize bytes and is what the file's
// hex digits, white space trimmed, say.
func FuzzReadSealKey(f *testing.F) {
	key := bytes.Repeat([]byte{0xA5}, sealKeySize)
	for _, s := range []string{
		hex.EncodeToString(key) + "\n", " " + hex.EncodeToString(key) + " \r\n", hex.EncodeToString(key[:31]),
		hex.EncodeToString(key) + "00", "zz", "", "\x00",
	} {
		f.Add([]byte(s))
	}
	path := filepath.Join(f.TempDir(), "seal.key") // one file per worker, rewritten per input
	f.Fuzz(func(t *testing.T, b []byte) {
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := readSealKey(path, discard())
		if err != nil {
			return
		}
		want, err := hex.DecodeString(string(bytes.TrimSpace(b)))
		if err != nil || len(got) != sealKeySize || !bytes.Equal(got, want) {
			t.Fatalf("%q read as %x", b, got)
		}
	})
}

// FuzzOpenRegistry: nodes.json of any content opens or stops the start
// without a panic; a registry it opens holds the invariants check states:
// keys valid and unique, labels not blank, discriminators and fixed ports
// apart from each other and from the default node's.
func FuzzOpenRegistry(f *testing.F) {
	for _, s := range []string{
		`{"nodes":[]}`,
		`{"nodes":[{"key":"kitchen","label":"Kitchen","listen":":5541","discriminator":3841,"passcode":20202021,"created_at":"2026-11-01T00:00:00Z"}]}`,
		`{"nodes":[{"key":"a","label":"A","discriminator":1},{"key":"b","label":"B","discriminator":2,"listen":"[::]:0"}]}`,
		`{"nodes":[{"key":"a","label":"A","discriminator":1},{"key":"a","label":"B","discriminator":2}]}`,
		`{"nodes":[{"key":"a","label":" ","discriminator":1}]}`,
		`{"nodes":[{"key":"a","label":"A","listen":":5540"}]}`,
		`{"nodes":null}`, `[]`, `{`, ``,
	} {
		f.Add([]byte(s))
	}
	primary := nodeSpec{Key: "default", Listen: "", Label: "Bridge", Passcode: 20202021, Discriminator: 3840}
	dir := f.TempDir() // one directory per worker, the file rewritten per input
	f.Fuzz(func(t *testing.T, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, registryFile), b, 0o600); err != nil {
			t.Fatal(err)
		}
		r, err := openRegistry(registryOptions{dir: dir, limit: 4, primary: primary})
		if err != nil {
			return
		}
		for i := range r.entries {
			if err := r.check(&r.entries[i], r.entries[:i]); err != nil {
				t.Fatalf("%s: opened, yet entry %d fails its check: %v", b, i, err)
			}
		}
		if got := r.list.Load(); got == nil || len(*got) != len(r.entries) {
			t.Fatalf("%s: %d entries, the pages' list is not published in full", b, len(r.entries))
		}
	})
}
