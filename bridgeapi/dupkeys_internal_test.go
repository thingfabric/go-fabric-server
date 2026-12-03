// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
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
