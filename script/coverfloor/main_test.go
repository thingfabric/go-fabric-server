// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestJudge (SR-P3-test-06, -190): the ratchet's rule — below the floor
// fails, up to maxSlack (4) points above it holds, more fails and names
// the floor to raise to, rounded up.
func TestJudge(t *testing.T) {
	for _, c := range []struct {
		pct, floor float64
		want       string
	}{
		{80, 80, ""},
		{84, 80, ""},
		{83.1, 80, ""},
		{79.9, 80, "below its floor"},
		{84.1, 80, "raise it to at least 81"},
		{90.1, 84, "raise it to at least 87"},
		{91.1, 86.5, "raise it to at least 88"},
	} {
		if got := judge(c.pct, c.floor); c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("judge(%v, %v) = %q, want %q", c.pct, c.floor, got, c.want)
		}
	}
}

// TestCheck: a profile's packages against the floors, the own floors
// included; a floor without statements fails; a package without a floor
// is reported only.
func TestCheck(t *testing.T) {
	prof := filepath.Join(t.TempDir(), "c.out")
	if err := os.WriteFile(prof, []byte("mode: set\n"+
		module+"a/x.go:1.1,2.1 3 1\n"+
		module+"a/x.go:3.1,4.1 1 0\n"+
		module+"a/x.go:3.1,4.1 1 1\n"+ // another binary covered it
		module+"b/y.go:1.1,2.1 1 0\n"+
		module+"c/z.go:1.1,2.1 1 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	blocks, err := readProfile(prof)
	if err != nil {
		t.Fatal(err)
	}
	pct := coverage(blocks)
	if pct["a"] != 100 || pct["b"] != 0 || pct["c"] != 100 {
		t.Fatalf("coverage %v", pct)
	}
	floors, err := parseFloors("# comment\na 98 own 60\nb 0\nc 98\n")
	if err != nil {
		t.Fatal(err)
	}
	lines, failed := check(pct, floors, map[string]float64{"a": 62})
	if failed {
		t.Fatalf("failed:\n%s", strings.Join(lines, "\n"))
	}
	lines, failed = check(pct, floors, map[string]float64{"a": 64.5})
	if !failed || !strings.Contains(strings.Join(lines, "\n"), "a (own)") {
		t.Fatalf("an own coverage 4.5 points above its floor passed:\n%s", strings.Join(lines, "\n"))
	}
	delete(floors, "c")
	if lines, failed = check(pct, floors, map[string]float64{"a": 60}); !failed || !strings.Contains(strings.Join(lines, "\n"), "has no floor") {
		t.Fatalf("a package without a floor passed (SR-P4-test-117):\n%s", strings.Join(lines, "\n"))
	}
	floors["c"] = floor{all: 98}
	floors["gone"] = floor{all: 50}
	if lines, failed = check(pct, floors, map[string]float64{"a": 60}); !failed || !strings.Contains(strings.Join(lines, "\n"), "gone") {
		t.Fatalf("a floor without statements passed:\n%s", strings.Join(lines, "\n"))
	}
}

// TestParseFloors refuses a malformed line and a package given twice.
func TestParseFloors(t *testing.T) {
	for _, bad := range []string{"a", "a x", "a 1 2", "a 1 own", "a 1 own x", "a 1 mine 2", "a 1\na 2"} {
		if _, err := parseFloors(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	if _, err := readProfile(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("a missing profile read")
	}
	prof := filepath.Join(t.TempDir(), "bad.out")
	for _, bad := range []string{"x.go:1.1,2.1 1\n", "x.go:1.1,2.1 a 1\n"} {
		if err := os.WriteFile(prof, []byte("mode: set\n"+bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readProfile(prof); err == nil {
			t.Errorf("profile line %q read", bad)
		}
	}
}

// TestFloorsFile: the committed floors.txt parses.
func TestFloorsFile(t *testing.T) {
	floors, err := readFloors("floors.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !floors["client"].hasOwn {
		t.Error("client has no own floor (SR-P3-test-06)")
	}
}
