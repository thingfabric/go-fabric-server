// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"encoding/json"
	"testing"
)

// TestCanonicalDeclaration: a declaration's canonical form is that of
// what it declares, not of its text — the order of members, of features
// and of handled commands and the case of names do not change it, so a
// re-declare that states the same answers unchanged.
func TestCanonicalDeclaration(t *testing.T) {
	s := New(Options{Surface: matter16})
	canon := func(doc string) string {
		t.Helper()
		b, err := s.buildDevice(context.Background(), json.RawMessage(doc), "devices[0]")
		if err != nil {
			t.Fatalf("%s: %v", doc, err)
		}
		b.release()
		return b.canon
	}
	same := [][2]string{
		{
			`{"key":"k","type":"OnOffLight","clusters":{"OnOff":{"initial":{"onOff":false},"handle_writes":true}}}`,
			`{"key":"k","type":"OnOffLight","clusters":{"OnOff":{"handle_writes":true,"initial":{"onOff":false}}}}`,
		},
		{
			`{"key":"k","type":"OnOffLight","clusters":{"OnOff":{"initial":{"onOff":true}}}}`,
			`{"type":"onofflight","key":"k","clusters":{"onoff":{"initial":{"OnOff":true}}}}`,
		},
		{
			`{"key":"k","type":"OnOffLight","clusters":{"OnOff":{"handle_commands":["On","Off"]}}}`,
			`{"key":"k","type":"OnOffLight","clusters":{"OnOff":{"handle_commands":["off","on"]}}}`,
		},
	}
	for _, p := range same {
		if a, b := canon(p[0]), canon(p[1]); a != b {
			t.Errorf("not the same:\n%s\n%s", a, b)
		}
	}
	a := canon(`{"key":"k","type":"OnOffLight","clusters":{"OnOff":{"initial":{"onOff":true}}}}`)
	if b := canon(`{"key":"k","type":"OnOffLight","clusters":{"OnOff":{"initial":{"onOff":false}}}}`); a == b {
		t.Error("a changed initial value reads as the same declaration")
	}
	if b := canon(`{"key":"k","type":"OnOffLight","name":"n","clusters":{"OnOff":{"initial":{"onOff":true}}}}`); a == b {
		t.Error("a changed name reads as the same declaration")
	}
}
