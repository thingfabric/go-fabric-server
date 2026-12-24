// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package sealfile_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller"

	"thingfabric.dev/go-fabric-server/internal/sealfile"
)

func newSealer(t *testing.T) sealfile.Sealer {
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

// TestSealedFile: a file sealed under a key opens under it and nowhere
// else — not without a key, not under another one, not under another
// name — and opens under the previous key of a rotation, to be written
// again; a clear file reads as it is, to be sealed once a key is set.
func TestSealedFile(t *testing.T) {
	cur, prev, other := newSealer(t), newSealer(t), newSealer(t)
	plain := []byte(`{"wifi":[{"id":"w","ssid":"home","credentials":"secret-password"}]}`)
	sealed, err := sealfile.Seal("/x/server.json", plain, cur)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("secret-password")) || !sealfile.IsSealed(sealed) {
		t.Fatalf("sealed file: %s", sealed)
	}
	for _, c := range []struct {
		name        string
		path        string
		keys        sealfile.Keys
		want        error
		wantRewrite bool
	}{
		{"its key", "/x/server.json", sealfile.Keys{Current: cur}, nil, false},
		{"its key as the previous one", "/x/server.json", sealfile.Keys{Current: other, Previous: cur}, nil, true},
		{"no key", "/x/server.json", sealfile.Keys{}, sealfile.ErrNoKey, false},
		{"another key", "/x/server.json", sealfile.Keys{Current: other, Previous: prev}, sealfile.ErrWrongKey, false},
		{"another file's name", "/x/nodes.json", sealfile.Keys{Current: cur}, sealfile.ErrWrongKey, false},
	} {
		got, rewrite, err := sealfile.Open(c.path, sealed, c.keys)
		switch {
		case c.want != nil:
			if !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", c.name, err, c.want)
			}
		case err != nil || !bytes.Equal(got, plain) || rewrite != c.wantRewrite:
			t.Errorf("%s: %q rewrite %v %v", c.name, got, rewrite, err)
		}
	}
	// In clear: read as is; written again only once a key is set.
	for _, k := range []sealfile.Keys{{}, {Current: cur}} {
		got, rewrite, err := sealfile.Open("/x/server.json", plain, k)
		if err != nil || !bytes.Equal(got, plain) || rewrite != (k.Current != nil) {
			t.Errorf("clear file, key %v: %q rewrite %v %v", k.Current != nil, got, rewrite, err)
		}
	}
	// Without a key, Seal writes the clear content.
	if b, err := sealfile.Seal("/x/server.json", plain, nil); err != nil || !bytes.Equal(b, plain) {
		t.Errorf("no key: %q %v", b, err)
	}
	// An envelope of another version is refused, not taken for clear.
	if _, _, err := sealfile.Open("/x/server.json", []byte(`{"sealed":"v9","data":""}`), sealfile.Keys{Current: cur}); err == nil || !strings.Contains(err.Error(), "v9") {
		t.Errorf("v9: %v", err)
	}
}
