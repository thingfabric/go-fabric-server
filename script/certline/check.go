// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package main

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// runInfo is run.json, what the runner knows of a run and the suite's evidence
// does not say.
type runInfo struct {
	Started   time.Time `json:"started"`
	Finished  bool      `json:"finished"` // every case asked for was called
	MatterJS  string    `json:"matterjs"`
	Patch     string    `json:"patch"` // the SHA-256 of the patch on it
	Device    string    `json:"device"`
	Interface string    `json:"interface"` // "": all
	Modified  bool      `json:"modified"`  // matter.js is not its commit with the patch
	Suite     []string  `json:"suite"`     // the cases matter.js has
	Cases     []caseRun `json:"cases"`
}

// caseRun is one call of the suite.
type caseRun struct {
	Case    string `json:"case"`
	Exit    int    `json:"exit"`
	Timeout bool   `json:"timeout,omitempty"`
	Seconds int    `json:"seconds"`
}

// result is the part of the suite's result.json that is judged
// (packages/testing/src/chip/cert/evidence.ts at matter.js 3724f294).
type result struct {
	TC  string `json:"tc"`
	Run struct {
		Timestamp       time.Time `json:"timestamp"`
		ControllerBuild struct {
			Entry string `json:"entry"`
		} `json:"controllerBuild"`
		Devices []struct {
			Flavor string `json:"flavor"`
		} `json:"devices"`
		MatterJSCommit string `json:"matterJsCommit"`
	} `json:"run"`
	Steps []struct {
		Step    any    `json:"step"` // a number or a string
		Verdict string `json:"verdict"`
	} `json:"steps"`
	Verdict  string `json:"verdict"`
	RunError string `json:"runError"`
	// derived: the launcher's log has a line it derived. It is read from the
	// log beside the record, which does not say it.
	derived bool
}

// derivedMark begins the line test/cert/dut writes after one it derived.
const derivedMark = "dut: derived: "

// derivedIn reports whether a log of the controller under test beside a record
// has a derived line.
func derivedIn(dir string) (bool, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "controller-dut.log")) //nolint:gosec // the run asked for
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return bytes.Contains(raw, []byte(derivedMark)), err
}

func readRun(dir string) (runInfo, error) {
	var info runInfo
	raw, err := os.ReadFile(filepath.Join(dir, "run.json")) //nolint:gosec // the run asked for
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return info, fmt.Errorf("%s: %w", dir, err)
	}
	return info, nil
}

// evidence reads a case's result.json, nil when it left none. One that another
// run, launcher, device or matter.js wrote is an error. A case skipped as a whole
// before its controller starts can leave a record without a controller and steps.
func evidence(dir string, info runInfo, tc string) (*result, error) {
	files, err := filepath.Glob(filepath.Join(dir, tc, "*", "result.json"))
	if err != nil || len(files) == 0 {
		return nil, err
	}
	if len(files) > 1 {
		return nil, fmt.Errorf("%d records of one call", len(files))
	}
	raw, err := os.ReadFile(files[0]) //nolint:gosec // the run asked for
	if err != nil {
		return nil, err
	}
	var r result
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", files[0], err)
	}
	switch {
	case r.TC != tc:
		return nil, fmt.Errorf("its record is of %s", r.TC)
	case r.Run.MatterJSCommit != info.MatterJS && (r.Run.MatterJSCommit != notRecorded || !r.pythonWrapped()):
		return nil, fmt.Errorf("its record is of matter.js %s", r.Run.MatterJSCommit)
	case filepath.FromSlash(launcherOf(r.Run.ControllerBuild.Entry)) != filepath.Join(dir, "dut") && !r.wholeSkip():
		return nil, fmt.Errorf("its record is of the launcher %s", r.Run.ControllerBuild.Entry)
	case r.Run.Timestamp.Before(info.Started):
		return nil, errors.New("its record is older than the run")
	case len(r.Steps) == 0 && !r.wholeSkip():
		return nil, errors.New("its record has no steps")
	}
	for _, d := range r.Run.Devices {
		if d.Flavor != info.Device && (d.Flavor != flavorPython || info.Device != "chip-local") {
			return nil, fmt.Errorf("its record is of a device %s", d.Flavor)
		}
	}
	if r.derived, err = derivedIn(filepath.Dir(files[0])); err != nil {
		return nil, err
	}
	return &r, nil
}

// A case that one of connectedhomeip's own scripts runs states this flavor and
// no commit (matter.js support/chip-testing/test/cert/TC-DA-1.9.test.ts:296 at
// 3724f2949); its devices are apps of connectedhomeip. run-cert.sh holds the
// checkout to the ref before the case, and the launcher and the time still tie
// the record to the run.
const (
	flavorPython = "python-wrapped"
	notRecorded  = "(not recorded)"
)

// pythonWrapped reports whether every device of the record is of such a script.
func (r *result) pythonWrapped() bool {
	for _, d := range r.Run.Devices {
		if d.Flavor != flavorPython {
			return false
		}
	}
	return len(r.Run.Devices) > 0
}

// wholeSkip reports whether the record is of a case that never started.
func (r *result) wholeSkip() bool {
	return len(r.Steps) == 0 && r.Run.ControllerBuild.Entry == "" && (r.Verdict == "skipped" || r.Verdict == "controller-gap")
}

// measure is the row a call of the suite gives, without a reason; an error is
// an outcome no row can name.
func measure(c caseRun, r *result) (row, error) {
	m := row{tc: c.Case}
	if c.Timeout {
		return m, fmt.Errorf("stopped after %d s", c.Seconds)
	}
	if r == nil || r.wholeSkip() {
		if c.Exit != 0 {
			return m, fmt.Errorf("exit code %d and no record of a step", c.Exit)
		}
		m.state = stateNoRecord
		return m, nil
	}
	m.steps = len(r.Steps)
	for _, s := range r.Steps {
		id := fmt.Sprint(s.Step)
		switch {
		case s.Verdict == "skipped" && m.fail == "":
			m.skip = append(m.skip, id)
		case s.Verdict == "pass" || m.fail != "":
		case s.Verdict == "fail":
			m.fail = id
		default:
			return m, fmt.Errorf("step %s is %s", id, s.Verdict)
		}
	}
	switch {
	case r.Verdict == "fail" && m.fail != "" && c.Exit != 0:
		m.state = stateWaits
		return m, nil
	case c.Exit != 0 || m.fail != "":
		return m, fmt.Errorf("verdict %s, first failing step %q, exit code %d", r.Verdict, m.fail, c.Exit)
	case r.Verdict == "pass" && r.derived:
		m.state = stateDerived
	case r.Verdict == "pass":
		m.state = statePass
	case r.Verdict == "controller-gap":
		m.state = stateGap
	case r.Verdict == "skipped" && len(m.skip) == m.steps:
		m.state, m.skip = stateSkipped, nil
	default:
		return m, fmt.Errorf("verdict %s", r.Verdict)
	}
	return m, nil
}

// compare says how a measured row differs from the table's, "" when it does
// not.
func compare(want, got row) string {
	want.reason, want.err = "", ""
	if want.String() == got.String() {
		return ""
	}
	hint := ""
	if got.state == statePass && (want.state != statePass || len(got.skip) < len(want.skip)) {
		hint = " (better: raise the row)"
	}
	return fmt.Sprintf("the table has %q, the run %q%s", want, got, hint)
}

// checkRun compares a run with the table and prints every difference. head is
// the commit a strict check wants, "" for one that is not.
func checkRun(t table, dir, head string, out io.Writer) error {
	info, err := readRun(dir)
	if err != nil {
		return err
	}
	if info.MatterJS != t.ref || info.Device != t.device {
		return fmt.Errorf("the run is of matter.js %s with device %s, the table of %s with %s", info.MatterJS, info.Device, t.ref, t.device)
	}
	if info.Patch != t.patch {
		return fmt.Errorf("the run is of matter.js with the patch %q, the table of %q", info.Patch, t.patch)
	}
	var found []string
	find := func(format string, a ...any) { found = append(found, fmt.Sprintf(format, a...)) }

	commit, modified, err := builtFrom(filepath.Join(dir, "dut"))
	if err != nil {
		return err
	}
	if head != "" {
		if commit != head || modified {
			find("the launcher is of commit %s, modified: %t; a strict check wants %s, unmodified", commit, modified, head)
		}
		if info.Modified {
			find("the suite's matter.js was modified")
		}
		if !info.Finished {
			find("the run was broken off")
		}
	}
	for _, tc := range info.Suite {
		if !t.has(tc) {
			find("%s: the suite has it, the table does not", tc)
		}
	}
	ran := map[string]caseRun{}
	for _, c := range info.Cases {
		ran[c.Case] = c
	}
	judged := 0
	for _, want := range t.rows {
		if !slices.Contains(info.Suite, want.tc) {
			find("%s: the table has it, the suite does not", want.tc)
			continue
		}
		c, ok := ran[want.tc]
		if !ok {
			if head != "" && want.state != stateOut {
				find("%s: not run", want.tc)
			}
			continue
		}
		if want.state == stateWatch || want.state == stateOut {
			continue
		}
		judged++
		r, err := evidence(dir, info, want.tc)
		if err != nil {
			find("%s: %v", want.tc, err)
			continue
		}
		got, err := measure(c, r)
		if err != nil {
			find("%s: %v", want.tc, err)
			continue
		}
		if d := compare(want, got); d != "" {
			find("%s: %s", want.tc, d)
		} else if r != nil && !strings.Contains(r.RunError, want.err) {
			find("%s: fails at step %s as the table has it, but not with %q: %s", want.tc, want.fail, want.err, r.RunError)
		}
	}
	for _, f := range found {
		say(out, "%s\n", f)
	}
	say(out, "certline: %d cases judged, %d findings; server %s, modified: %t\n", judged, len(found), commit, modified)
	if len(found) > 0 {
		return errFindings
	}
	return nil
}

// printRows prints what the runs measured. A case the runs disagree on is
// printed with every outcome, as a comment.
func printRows(dirs []string, out io.Writer) error {
	if len(dirs) == 0 {
		return errors.New("rows needs the directory of a run")
	}
	var order []string
	got := map[string][]string{}
	for _, d := range dirs {
		dir, err := filepath.Abs(d)
		if err != nil {
			return err
		}
		info, err := readRun(dir)
		if err != nil {
			return err
		}
		for _, c := range info.Cases {
			if _, seen := got[c.Case]; !seen {
				order = append(order, c.Case)
			}
			r, err := evidence(dir, info, c.Case)
			var m row
			if err == nil {
				m, err = measure(c, r)
			}
			line := m.String()
			if err != nil {
				line = fmt.Sprintf("%s: %v", c.Case, err)
			}
			got[c.Case] = append(got[c.Case], line)
		}
	}
	slices.Sort(order)
	for _, tc := range order {
		lines := got[tc]
		if same := slices.Compact(slices.Clone(lines)); len(same) == 1 && len(lines) == len(dirs) && !strings.HasPrefix(same[0], tc+": ") {
			say(out, "%s\n", same[0])
			continue
		}
		say(out, "# %s: %d of %d runs, not one outcome\n", tc, len(lines), len(dirs))
		for _, l := range lines {
			say(out, "#   %s\n", l)
		}
	}
	return nil
}

// builtFrom is the commit a binary was built from, by its own build
// information.
func builtFrom(path string) (commit string, modified bool, err error) {
	bi, err := buildinfo.ReadFile(path)
	if err != nil {
		return "", false, err
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if commit == "" {
		return "", false, fmt.Errorf("%s does not say which commit it is of", path)
	}
	return commit, modified, nil
}

func headCommit(ctx context.Context) (string, error) {
	b, err := exec.CommandContext(ctx, "git", "rev-parse", "HEAD").Output()
	if err != nil {
		return "", fmt.Errorf("git rev-parse HEAD: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

// launcherOf is the program of a record's entry, which run-cert.sh may give the
// interface it holds the server to; a path holds no white space there.
func launcherOf(entry string) string {
	program, _, _ := strings.Cut(entry, " ")
	return program
}
