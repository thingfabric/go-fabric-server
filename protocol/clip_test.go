// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestClip: a string that fits is kept; a longer one is cut at a rune
// boundary at or below the bound and marked with its length.
func TestClip(t *testing.T) {
	if got := protocol.Clip("short", 8); got != "short" {
		t.Errorf("fits: %q", got)
	}
	long := strings.Repeat("ä", 10) // 20 bytes
	got := protocol.Clip(long, 5)
	if got != "ää…(20 bytes)" || !utf8.ValidString(got) {
		t.Errorf("cut inside a rune: %q", got)
	}
	if got := protocol.Clip("abc", 0); got != "…(3 bytes)" {
		t.Errorf("zero: %q", got)
	}
}
