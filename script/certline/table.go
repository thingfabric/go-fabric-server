// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The states of a row, and what each says about a run.
const (
	// statePass: the case passed, and skipped the row's steps and no other.
	statePass = "pass"
	// stateGap: the same, with steps the suite skips because it knows no
	// command of the server's API for them.
	stateGap = "controller-gap"
	// stateDerived: the case passed, and the launcher derived log lines while
	// it ran: bytes go-fabric's log leaves out, computed from what it states
	// (test/cert/dut, derivedMark). The suite judged those, not what was sent.
	stateDerived = "derived"
	// stateSkipped: the suite skipped every step.
	stateSkipped = "skipped"
	// stateNoRecord: the suite skipped the case as a whole and left no
	// evidence of a step.
	stateNoRecord = "no-record"
	// stateWaits: the case fails at the row's step with an error that holds
	// the row's text. The steps after it are not judged.
	stateWaits = "waits"
	// stateWatch: the case is run and not judged.
	stateWatch = "watch"
	// stateOut: the case is not run.
	stateOut = "out"
)

// row is one case of the table.
type row struct {
	tc     string
	state  string
	steps  int // 0: the state has none
	skip   []string
	fail   string
	err    string // a part of the failure's text, without white space
	reason string
}

func (r row) String() string {
	steps := "-"
	if r.steps > 0 {
		steps = strconv.Itoa(r.steps)
	}
	s := fmt.Sprintf("%-23s %-14s %-2s", r.tc, r.state, steps)
	if len(r.skip) > 0 {
		s += " skip=" + strings.Join(r.skip, ",")
	}
	if r.fail != "" {
		s += " fail=" + r.fail
	}
	if r.err != "" {
		s += " error=" + r.err
	}
	if r.reason != "" {
		s += " -- " + r.reason
	}
	return strings.TrimRight(s, " ")
}

// table is results.txt: what the suite at ref, with the patch that adds this
// server's controller type, shows with the device.
type table struct {
	ref    string
	patch  string // the SHA-256 of the patch
	device string
	rows   []row
}

func (t table) has(tc string) bool {
	return slices.ContainsFunc(t.rows, func(r row) bool { return r.tc == tc })
}

// tables are the table of each kind of device the suite commissions.
var tables = map[string]string{
	"matterjs":   "test/cert/results.txt",
	"chip-local": "test/cert/results-chip-local.txt",
}

// loadDevice reads the table of a kind of device.
func loadDevice(device string) (table, error) {
	path, ok := tables[device]
	if !ok {
		return table{}, fmt.Errorf("no table for a device %q, only for %s", device, strings.Join(slices.Sorted(maps.Keys(tables)), ", "))
	}
	t, err := loadTable(path, refPath, patchPath)
	if err == nil && t.device != device {
		err = fmt.Errorf("%s is for the device %s, not %s", path, t.device, device)
	}
	return t, err
}

var (
	refRE   = regexp.MustCompile(`^[0-9a-f]{40}$`)
	patchRE = regexp.MustCompile(`^[0-9a-f]{64}$`)
	caseRE  = regexp.MustCompile(`^TC-[A-Z]+-\d+(\.\d+)*$`)
	issueRE = regexp.MustCompile(`(^|\s)([\w.-]+/[\w.-]+)?#\d+`)
)

// loadTable reads the table and checks that it is for the matter.js the suite
// runs at, and for its patch.
func loadTable(path, refFile, patchFile string) (table, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // a fixed path
	if err != nil {
		return table{}, err
	}
	t, err := parseTable(string(raw))
	if err != nil {
		return table{}, fmt.Errorf("%s: %w", path, err)
	}
	ref, err := os.ReadFile(refFile) //nolint:gosec // a fixed path
	if err != nil {
		return table{}, err
	}
	if got := strings.TrimSpace(string(ref)); got != t.ref {
		return table{}, fmt.Errorf("%s is for matter.js %s, %s names %s: run the suite there and renew the rows", path, t.ref, refFile, got)
	}
	patch, err := os.ReadFile(patchFile) //nolint:gosec // a fixed path
	if err != nil {
		return table{}, err
	}
	if sum := sha256.Sum256(patch); hex.EncodeToString(sum[:]) != t.patch {
		return table{}, fmt.Errorf("%s is for the patch %s, %s is %x: run the suite with it and renew the rows", path, t.patch, patchFile, sum)
	}
	return t, nil
}

func parseTable(text string) (table, error) {
	var t table
	sc := bufio.NewScanner(strings.NewReader(text))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		switch {
		case f[0] == "ref" && len(f) == 2 && refRE.MatchString(f[1]) && t.ref == "":
			t.ref = f[1]
			continue
		case f[0] == "patch" && len(f) == 2 && patchRE.MatchString(f[1]) && t.patch == "":
			t.patch = f[1]
			continue
		case f[0] == "device" && len(f) == 2 && t.device == "":
			t.device = f[1]
			continue
		}
		r, err := parseRow(line)
		if err != nil {
			return t, fmt.Errorf("line %d: %w", n, err)
		}
		if t.has(r.tc) {
			return t, fmt.Errorf("line %d: %s has a row already", n, r.tc)
		}
		t.rows = append(t.rows, r)
	}
	if err := sc.Err(); err != nil {
		return t, err
	}
	if t.ref == "" || t.patch == "" || t.device == "" {
		return t, fmt.Errorf("it needs the lines `ref <commit of matter.js>`, `patch <SHA-256 of the patch>` and `device <name>`")
	}
	return t, nil
}

func parseRow(line string) (row, error) {
	head, reason, _ := strings.Cut(line, " -- ")
	f := strings.Fields(head)
	if len(f) < 3 || !caseRE.MatchString(f[0]) {
		return row{}, fmt.Errorf("%q is no row `<case> <state> <steps or -> [skip=a,b] [fail=a error=text] [-- reason]`", line)
	}
	r := row{tc: f[0], state: f[1], reason: strings.TrimSpace(reason)}
	if f[2] != "-" {
		n, err := strconv.Atoi(f[2])
		if err != nil || n < 1 {
			return r, fmt.Errorf("%s: %q is no number of steps", r.tc, f[2])
		}
		r.steps = n
	}
	for _, o := range f[3:] {
		k, v, _ := strings.Cut(o, "=")
		switch {
		case k == "skip" && v != "" && r.skip == nil:
			r.skip = strings.Split(v, ",")
		case k == "fail" && v != "" && r.fail == "":
			r.fail = v
		case k == "error" && v != "" && r.err == "":
			r.err = v
		default:
			return r, fmt.Errorf("%s: %q is none of skip=a,b, fail=a, error=text", r.tc, o)
		}
	}
	return r, r.valid()
}

// valid checks that a row says what its state needs, and no more.
func (r row) valid() error {
	var steps, skip, fail bool
	switch r.state {
	case statePass, stateDerived, stateGap:
		steps, skip = true, true
	case stateSkipped:
		steps = true
	case stateWaits:
		steps, skip, fail = true, true, true
	case stateNoRecord, stateWatch, stateOut:
	default:
		return fmt.Errorf("%s: no state %q", r.tc, r.state)
	}
	switch {
	case steps != (r.steps > 0):
		return fmt.Errorf("%s: a row in state %s has a number of steps: %t", r.tc, r.state, steps)
	case !skip && len(r.skip) > 0:
		return fmt.Errorf("%s: a row in state %s takes no skip=", r.tc, r.state)
	case fail != (r.fail != ""):
		return fmt.Errorf("%s: a row in state %s has a fail=: %t", r.tc, r.state, fail)
	case fail != (r.err != ""):
		return fmt.Errorf("%s: a row in state %s has an error=: %t", r.tc, r.state, fail)
	case r.state != statePass && r.reason == "":
		return fmt.Errorf("%s: a row in state %s needs its reason after ` -- `", r.tc, r.state)
	case r.state == stateWaits && !issueRE.MatchString(r.reason):
		return fmt.Errorf("%s: a row that waits names the issue it waits on", r.tc)
	}
	return nil
}
