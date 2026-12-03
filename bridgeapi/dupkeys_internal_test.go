// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestDuplicateKeysRefused: a member given twice in a declaration or a
// patch is refused with its path, not taken last-wins (SR-P1-data-90).
func TestDuplicateKeysRefused(t *testing.T) {
	s := New(Options{})
	for in, want := range map[string]string{
		`{"devices":[{"key":"k","type":"OnOffLight","clusters":{"OnOff":{},"OnOff":{}}}]}`:                            `devices[0].clusters`,
		`{"devices":[{"key":"k","key":"j","type":"OnOffLight"}]}`:                                                     `devices[0]`,
		`{"devices":[{"key":"k","type":"OnOffLight","clusters":{"OnOff":{"initial":{"onOff":true,"onOff":false}}}}]}`: `initial`,
	} {
		_, err := s.decodeDeclaration(context.Background(), json.RawMessage(in))
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "twice") {
			t.Errorf("%s: %v", in, err)
		}
	}
	k, err := kitByName("OnOff")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.decodePatch(json.RawMessage(`{"onOff":true,"onOff":false}`), "patch"); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("patch: %v", err)
	}
	// Not a duplicate: the same key in sibling objects.
	if _, err := s.decodeDeclaration(context.Background(), json.RawMessage(`{"devices":[{"key":"a","type":"OnOffLight"},{"key":"b","type":"OnOffLight"}]}`)); err != nil {
		t.Errorf("siblings: %v", err)
	}
}

// TestUniqueKeysEndsOnBrokenJSON: a document broken inside an object
// ends the walk; the decoder stays at its syntax error, and a walk that
// went on read the same byte for ever (the seed
// testdata/fuzz/FuzzDecodeDeclaration/2376ac1953796811).
func TestUniqueKeysEndsOnBrokenJSON(t *testing.T) {
	for _, in := range []string{
		`{"devices":[{"clusters":{"OnOff":{"initial":{"onOff":"typ},"handle_writes":true}}}]}`,
		`{"a":{"b":tru,"c":1}}`, `[1,{"a":}]`, `{"a":1`, `{"a" 1}`,
	} {
		done := make(chan error, 1)
		go func() { done <- uniqueKeys(json.RawMessage(in), "x") }()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v (not JSON is the decoder's to report)", in, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the walk did not end", in)
		}
	}
}
