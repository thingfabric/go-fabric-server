// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol_test

import (
	"testing"

	"thingfabric.dev/go-fabric-server/protocol"
)

func TestElements(t *testing.T) {
	for raw, want := range map[string]int{
		``: 0, `1`: 0, `{}`: 1, `[0,0,0]`: 3, `{"a":1,"b":[1,2]}`: 4,
		`"a,b[{"`: 0, `["\",[",","\\"]`: 2, `["\\",{}]`: 3,
	} {
		if got := protocol.Elements([]byte(raw)); got != want {
			t.Errorf("%s: %d elements, want %d", raw, got, want)
		}
	}
	if got := protocol.DecodedBytes([]byte(`[0]`)); got != 3+protocol.ElementBytes {
		t.Errorf("DecodedBytes %d", got)
	}
}
