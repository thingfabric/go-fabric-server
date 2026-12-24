// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

// Command coverfloor checks the statement coverage of each package
// against its floor. It reads a profile of
// `go test -coverpkg=./... -coverprofile=FILE ./...` — every test binary's
// blocks, a block covered when any binary covered it — and floors.txt
// beside this file ("<package> <percent>" per line, optionally followed
// by "own <percent>"; # comments).
//
// The tool began here (f1b2be0). go-hamapping, go-ha2fabric and go-fabric-ui
// took it over the same day, and each has changed its copy since.
//
// Usage: go run ./script/coverfloor FILE
//
// The floors are a ratchet, and the tool keeps it: a
// package below its floor fails, and so does one more than maxSlack
// points above it, and one with statements but no floor
// (a new package is not unguarded until someone
// remembers its line) — raise the floor in the commit that raises the
// coverage, never lower one without a reason in that commit.
//
// The profile counts a package as covered by every package's tests
// (-coverpkg=./...), so a package exercised only through others'
// integration tests meets its floor without a test of its own. An "own"
// floor is checked against the package's own tests: the tool runs
// `go test -coverprofile` on that package alone, with the same slack rule.
package main

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// maxSlack is how far, in points, a package's coverage may lie above its
// floor before the floor has to be raised. A floor is set at the measured
// coverage minus 2: the 2 points below it are the room for a test that
// covers less on one run, and the 2 above it (up to 4) the room for a run
// that covers more — the same code measures a few tenths apart from run
// to run (bridgeapi 90.8 and 91.1), which a slack of 3
// over a floor of measured − 3 did not leave.
const maxSlack = 4

const module = "thingfabric.dev/go-fabric-server/"

type block struct {
	stmts   int
	covered bool
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: coverfloor PROFILE")
		os.Exit(2)
	}
	blocks, err := readProfile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "coverfloor:", err)
		os.Exit(2)
	}
	floors, err := readFloors("script/coverfloor/floors.txt")
	if err != nil {
		fmt.Fprintln(os.Stderr, "coverfloor:", err)
		os.Exit(2)
	}
	own := map[string]float64{}
	for p, f := range floors {
		if !f.hasOwn {
			continue
		}
		pct, err := ownCoverage(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, "coverfloor:", err)
			os.Exit(2)
		}
		own[p] = pct
	}
	lines, failed := check(coverage(blocks), floors, own)
	for _, l := range lines {
		fmt.Println(l)
	}
	if failed {
		os.Exit(1)
	}
}

// floor is one line of floors.txt.
type floor struct {
	all    float64 // against the whole profile
	own    float64 // against the package's own tests, when hasOwn
	hasOwn bool
}

// coverage is each package's statement coverage in percent.
func coverage(blocks map[string]block) map[string]float64 {
	total, covered := map[string]int{}, map[string]int{}
	for key, b := range blocks {
		pkg := path.Dir(strings.TrimPrefix(key[:strings.IndexByte(key, ':')], module))
		total[pkg] += b.stmts
		if b.covered {
			covered[pkg] += b.stmts
		}
	}
	out := make(map[string]float64, len(total))
	for p, n := range total {
		out[p] = 100 * float64(covered[p]) / float64(max(n, 1))
	}
	return out
}

// judge is the ratchet's rule for one coverage against its floor: "" when
// it holds, else what is wrong.
func judge(pct, floor float64) string {
	switch {
	case pct+1e-9 < floor:
		return "below its floor"
	case pct-floor > maxSlack+1e-9:
		return fmt.Sprintf("more than %d points above its floor: raise it to at least %.0f", maxSlack, math.Ceil(pct-maxSlack))
	}
	return ""
}

// check judges every package of pct against floors (and the own
// coverages against the own floors); it returns the report's lines and
// whether a check failed. A package with statements but without a floor
// fails, as does a floor without statements.
func check(pct map[string]float64, floors map[string]floor, own map[string]float64) (lines []string, failed bool) {
	pkgs := make([]string, 0, len(pct))
	for p := range pct {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	for _, p := range pkgs {
		f, ok := floors[p]
		mark, why := "  ", "has no floor: add its line to script/coverfloor/floors.txt"
		if ok {
			why = judge(pct[p], f.all)
		}
		if why != "" {
			mark, failed = "✗ ", true
			why = "  " + why
		}
		lines = append(lines, fmt.Sprintf("%s%-28s %6.1f%%  floor %5.1f%%%s", mark, p, pct[p], f.all, why))
		if ok && f.hasOwn {
			mark, why = "  ", judge(own[p], f.own)
			if why != "" {
				mark, failed = "✗ ", true
				why = "  " + why
			}
			lines = append(lines, fmt.Sprintf("%s%-28s %6.1f%%  own floor %5.1f%%%s", mark, p+" (own)", own[p], f.own, why))
		}
	}
	names := make([]string, 0, len(floors))
	for p := range floors {
		names = append(names, p)
	}
	sort.Strings(names)
	for _, p := range names {
		if _, ok := pct[p]; !ok {
			lines = append(lines, fmt.Sprintf("✗ %-28s has a floor but no statements in the profile", p))
			failed = true
		}
	}
	return lines, failed
}

// ownCoverage runs the package's own tests with a coverage profile and
// returns its statement coverage.
func ownCoverage(pkg string) (float64, error) {
	dir, err := os.MkdirTemp("", "coverfloor")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	prof := filepath.Join(dir, "own.out")
	cmd := exec.CommandContext(context.Background(), "go", "test", "-count=1", "-coverprofile="+prof, "./"+pkg) //nolint:gosec // a package named in floors.txt
	cmd.Stderr = os.Stderr
	if out, err := cmd.Output(); err != nil {
		return 0, fmt.Errorf("go test ./%s: %w\n%s", pkg, err, out)
	}
	blocks, err := readProfile(prof)
	if err != nil {
		return 0, err
	}
	return coverage(blocks)[pkg], nil
}

func readProfile(name string) (map[string]block, error) {
	f, err := os.Open(name) //nolint:gosec // the profile the caller names
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	blocks := map[string]block{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "mode:") || line == "" {
			continue
		}
		// file:a.b,c.d stmts count
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return nil, fmt.Errorf("profile line %q", line)
		}
		stmts, err1 := strconv.Atoi(fields[1])
		count, err2 := strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("profile line %q", line)
		}
		b := blocks[fields[0]]
		b.stmts = stmts
		b.covered = b.covered || count > 0
		blocks[fields[0]] = b
	}
	return blocks, sc.Err()
}

func readFloors(name string) (map[string]floor, error) {
	b, err := os.ReadFile(name) //nolint:gosec // the repository's floors file
	if err != nil {
		return nil, err
	}
	return parseFloors(string(b))
}

// parseFloors reads floors.txt's lines: "<package> <percent>", optionally
// followed by "own <percent>".
func parseFloors(text string) (map[string]floor, error) {
	out := map[string]floor{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 && (len(fields) != 4 || fields[2] != "own") {
			return nil, fmt.Errorf("floors line %q", line)
		}
		var f floor
		var err error
		if f.all, err = strconv.ParseFloat(fields[1], 64); err != nil {
			return nil, fmt.Errorf("floors line %q", line)
		}
		if len(fields) == 4 {
			f.hasOwn = true
			if f.own, err = strconv.ParseFloat(fields[3], 64); err != nil {
				return nil, fmt.Errorf("floors line %q", line)
			}
		}
		if _, dup := out[fields[0]]; dup {
			return nil, fmt.Errorf("floors: %s twice", fields[0])
		}
		out[fields[0]] = f
	}
	return out, nil
}
