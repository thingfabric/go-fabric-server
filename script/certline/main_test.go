// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	sha      = "3724f29497f9df34af3b70b8b1e9c5c4e7e4bf00"
	goodHead = "ref " + sha + "\ndevice matterjs\n"
)

// TestCommittedTables: each table parses, is for matterjs.ref and for its
// device, and all have the same cases.
func TestCommittedTables(t *testing.T) {
	t.Chdir("../..")
	var first table
	for _, d := range []string{"matterjs", "chip-local"} {
		tab, err := loadDevice(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range tab.rows {
			if back, err := parseRow(r.String()); err != nil || back.String() != r.String() {
				t.Errorf("%s: read back as %q, %v", r.tc, back, err)
			}
			if first.rows != nil && !first.has(r.tc) {
				t.Errorf("%s has %s, %s does not", d, r.tc, first.device)
			}
		}
		if first.rows != nil && len(tab.rows) != len(first.rows) {
			t.Errorf("%d cases for %s, %d for %s", len(tab.rows), d, len(first.rows), first.device)
		}
		first = tab
	}
	if _, err := loadDevice("toaster"); err == nil || !strings.Contains(err.Error(), "chip-local, matterjs") {
		t.Errorf("an unknown device: %v", err)
	}
}

func TestParseTableRefuses(t *testing.T) {
	for name, c := range map[string]struct{ text, want string }{
		"no ref":              {"device matterjs\n", "needs a line `ref"},
		"short ref":           {"ref 3724\ndevice matterjs\n", "is no row"},
		"twice":               {goodHead + "TC-A-1 pass 1\nTC-A-1 pass 1\n", "line 4: TC-A-1 has a row already"},
		"state":               {goodHead + "TC-A-1 green 1\n", "no state"},
		"pass without steps":  {goodHead + "TC-A-1 pass -\n", "number of steps: true"},
		"steps":               {goodHead + "TC-A-1 pass x\n", "no number of steps"},
		"derived, no reason":  {goodHead + "TC-A-1 derived 1\n", "needs its reason"},
		"no reason":           {goodHead + "TC-A-1 no-record -\n", "needs its reason"},
		"no record, steps":    {goodHead + "TC-A-1 no-record 2 -- why\n", "number of steps: false"},
		"skip where none":     {goodHead + "TC-A-1 out - skip=1 -- why\n", "takes no skip="},
		"waits without fail":  {goodHead + "TC-A-1 waits 3 -- #1\n", "has a fail=: true"},
		"waits without issue": {goodHead + "TC-A-1 waits 3 fail=2 error=x -- some day\n", "names the issue"},
		"waits without error": {goodHead + "TC-A-1 waits 3 fail=2 -- #1\n", "has an error=: true"},
		"pass with fail":      {goodHead + "TC-A-1 pass 3 fail=2\n", "has a fail=: false"},
		"option":              {goodHead + "TC-A-1 pass 3 skip\n", "none of skip="},
	} {
		if _, err := parseTable(c.text); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestLoadTableOtherRef(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "t"), goodHead)
	write(t, filepath.Join(dir, "r"), strings.Repeat("a", 40)+"\n")
	if _, err := loadTable(filepath.Join(dir, "t"), filepath.Join(dir, "r")); err == nil || !strings.Contains(err.Error(), "renew the rows") {
		t.Fatal(err)
	}
}

// record is a result.json of the suite with the steps' verdicts; step ids are
// numbers, but for "3.b" in third place.
func record(verdict string, steps ...string) *result {
	r := &result{Verdict: verdict}
	for i, v := range steps {
		s := struct {
			Step    any    `json:"step"`
			Verdict string `json:"verdict"`
		}{float64(i + 1), v}
		if i == 2 {
			s.Step = "3.b"
		}
		r.Steps = append(r.Steps, s)
	}
	return r
}

func derivedRecord(verdict string, steps ...string) *result {
	r := record(verdict, steps...)
	r.derived = true
	return r
}

func TestMeasure(t *testing.T) {
	for name, c := range map[string]struct {
		run  caseRun
		rec  *result
		want string // the row, or the error
	}{
		"pass":             {caseRun{}, record("pass", "pass", "pass"), "TC-A-1 pass 2"},
		"pass, skips":      {caseRun{}, record("pass", "skipped", "pass", "skipped"), "TC-A-1 pass 3 skip=1,3.b"},
		"derived":          {caseRun{}, derivedRecord("pass", "pass", "skipped"), "TC-A-1 derived 2 skip=2"},
		"derived, fails":   {caseRun{Exit: 1}, derivedRecord("fail", "fail"), "TC-A-1 waits 1 fail=1"},
		"gap":              {caseRun{}, record("controller-gap", "pass", "skipped"), "TC-A-1 controller-gap 2 skip=2"},
		"skipped":          {caseRun{}, record("skipped", "skipped", "skipped"), "TC-A-1 skipped 2"},
		"no record":        {caseRun{}, nil, "TC-A-1 no-record -"},
		"skipped, no step": {caseRun{}, record("controller-gap"), "TC-A-1 no-record -"},
		"fails":            {caseRun{Exit: 1}, record("fail", "skipped", "pass", "fail", "aborted", "skipped"), "TC-A-1 waits 5 skip=1 fail=3.b"},
		"crash":            {caseRun{Exit: 1}, nil, "exit code 1 and no record of a step"},
		"timeout":          {caseRun{Exit: -1, Timeout: true, Seconds: 600}, record("pass", "pass"), "stopped after 600 s"},
		"pass, exit 1":     {caseRun{Exit: 1}, record("pass", "pass"), "exit code 1"},
		"fail, exit 0":     {caseRun{}, record("fail", "fail"), "exit code 0"},
		"unverified":       {caseRun{}, record("unverified", "pass", "unverified"), "step 2 is unverified"},
		"no failed step":   {caseRun{Exit: 1}, record("error", "aborted"), "step 1 is aborted"},
		"part skipped":     {caseRun{}, record("skipped", "pass", "skipped"), "verdict skipped"},
	} {
		c.run.Case = "TC-A-1"
		got, err := measure(c.run, c.rec)
		s := strings.Join(strings.Fields(got.String()), " ")
		if err != nil {
			s = err.Error()
		}
		if s != c.want && (err == nil || !strings.Contains(s, c.want)) {
			t.Errorf("%s: %q, want %q", name, s, c.want)
		}
	}
}

func TestCompare(t *testing.T) {
	for name, c := range map[string]struct {
		want, got string
		same      bool
		better    bool
	}{
		"same, reason aside": {"TC-A-1 no-record - -- why", "TC-A-1 no-record - -- x", true, false},
		"a new skip":         {"TC-A-1 pass 3", "TC-A-1 pass 3 skip=2", false, false},
		"another skip":       {"TC-A-1 pass 3 skip=1", "TC-A-1 pass 3 skip=2", false, false},
		"a skip gone":        {"TC-A-1 pass 3 skip=1", "TC-A-1 pass 3", false, true},
		"a step more":        {"TC-A-1 pass 3", "TC-A-1 pass 4", false, false},
		"passes unaided":     {"TC-A-1 derived 3 -- why", "TC-A-1 pass 3", false, true},
		"derived now":        {"TC-A-1 pass 3", "TC-A-1 derived 3 -- why", false, false},
		"passes now":         {"TC-A-1 waits 3 fail=2 error=x -- #1", "TC-A-1 pass 3", false, true},
		"fails later":        {"TC-A-1 waits 3 fail=2 error=x -- #1", "TC-A-1 waits 3 fail=3 error=x -- #1", false, false},
		"skipped now":        {"TC-A-1 pass 3", "TC-A-1 skipped 3 -- why", false, false},
	} {
		want, err1 := parseRow(c.want)
		got, err2 := parseRow(c.got)
		if err := errors.Join(err1, err2); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got.reason, got.err = "", ""
		d := compare(want, got)
		if (d == "") != c.same || strings.Contains(d, "raise the row") != c.better {
			t.Errorf("%s: %q", name, d)
		}
	}
}

// suite stands in for run-cert.sh: it writes the record its case asks for.
const suite = `#!/usr/bin/env bash
set -eu
tc= entry= evidence=
while (($#)); do
	case "$1" in
	--no-setup) shift; continue ;;
	--setup-only) exit 0 ;;
	--tc) tc=$2 ;;
	--entry) entry=$2 ;;
	--evidence) evidence=$2 ;;
	esac
	shift 2
done
steps='{"step":1,"verdict":"pass"},{"step":"2.a","verdict":"skipped"}' verdict=pass code=0
case "$tc" in
TC-A-2) exit 0 ;;
TC-A-3) exit 7 ;;
TC-A-4) (trap "sleep 0.3; echo done >\"$evidence.end\"; exit" TERM; while :; do sleep 0.1; done) & wait ;;
TC-A-5) steps='{"step":1,"verdict":"fail"}' verdict=fail code=1 ;;
TC-A-6) sleep 300 & echo $! >"$evidence.pid"; exit 0 ;;
esac
mkdir -p "$evidence/x"
echo '{"tc":"'$tc'","run":{"timestamp":"2999-01-01T00:00:00Z","controllerBuild":{"entry":"'$entry'"},"devices":[{"flavor":"matterjs"}],"matterJsCommit":"` + sha + `"},"steps":['$steps'],"verdict":"'$verdict'","runError":"write 1/2/3 failed"}' >"$evidence/x/result.json"
exit $code
`

const suiteTable = goodHead + `
TC-A-1 pass 2 skip=2.a
TC-A-2 no-record - -- skipped whole
TC-A-3 watch - -- crashes
TC-A-4 watch - -- hangs
TC-A-5 waits 1 fail=1 error=1/2/3 -- #1
TC-A-6 no-record - -- leaves a process
TC-B-1 out - -- not now
`

// newRepo is a repository whose suite has the cases; the working
// directory is in it.
func newRepo(t *testing.T, cases ...string) runner {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("run-cert.sh is a bash script")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	tests := filepath.Join(certDir, "matter.js", "support", "chip-testing", "test", "cert")
	for _, tc := range cases {
		write(t, filepath.Join(tests, tc+".test.ts"), "")
	}
	write(t, filepath.Join(certDir, "built-ref"), sha+"\nmain\n")
	write(t, "suite.sh", suite)
	if err := os.Chmod("suite.sh", 0o755); err != nil {
		t.Fatal(err)
	}
	return runner{script: "./suite.sh", limit: time.Minute, delay: 10 * time.Second, build: fakeBuild(t), modified: func(context.Context, string) (bool, error) { return false, nil }}
}

// fakeBuild builds a program in a repository of its own, so that its build
// information names a commit.
func fakeBuild(t *testing.T) func(context.Context, string) error {
	t.Helper()
	src := t.TempDir()
	write(t, filepath.Join(src, "go.mod"), "module x\n\ngo 1.27\n")
	write(t, filepath.Join(src, "main.go"), "package main\n\nfunc main() {}\n")
	for _, a := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "x"}} {
		c := exec.Command("git", a...)
		c.Dir = src
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", a, err, out)
		}
	}
	return func(ctx context.Context, path string) error {
		c := exec.CommandContext(ctx, "go", "build", "-buildvcs=true", "-o", path, ".")
		c.Dir = src
		c.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Logf("%s", out)
		}
		return err
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRunAndCheck(t *testing.T) {
	r := newRepo(t, "TC-A-1", "TC-A-2", "TC-A-3", "TC-A-4", "TC-A-5", "TC-A-6", "TC-B-1")
	r.limit = 5 * time.Second
	tab, err := parseTable(suiteTable)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	dir, err := r.run(t.Context(), tab, runOptions{netInterface: "en0"}, &log)
	if err != nil {
		t.Fatalf("%v\n%s", err, &log)
	}
	info, err := readRun(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Cases) != 6 || !info.Finished || info.Interface != "en0" || info.Cases[2].Exit != 7 || !info.Cases[3].Timeout || info.Cases[4].Exit != 1 {
		t.Fatalf("%+v", info)
	}
	// The stopped case ended by itself, and none leaves a process.
	if _, err := os.Stat(filepath.Join(dir, "TC-A-4.end")); err != nil {
		t.Errorf("the stopped case had no time to end: %v", err)
	}
	if pid, err := os.ReadFile(filepath.Join(dir, "TC-A-6.pid")); err != nil {
		t.Error(err)
	} else if out, err := exec.Command("ps", "-o", "stat=", "-p", strings.TrimSpace(string(pid))).Output(); err == nil && !strings.HasPrefix(strings.TrimSpace(string(out)), "Z") {
		t.Errorf("a process of a finished case is left: %s", out)
	}
	if _, err := os.Stat(filepath.Join(certDir, "running")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the lock is left: %v", err)
	}
	commit, _, err := builtFrom(filepath.Join(dir, "dut"))
	if err != nil {
		t.Fatal(err)
	}

	// findings checks the run and returns what it prints.
	findings := func(tab table, head string) string {
		var out strings.Builder
		err := checkRun(tab, dir, head, &out)
		if err != nil && !errors.Is(err, errFindings) {
			t.Fatal(err)
		}
		if (err == nil) != strings.Contains(out.String(), " 0 findings") {
			t.Errorf("%v, but printed %s", err, &out)
		}
		return out.String()
	}
	change := func(tc, line string) table {
		c := tab
		c.rows = slices.Clone(tab.rows)
		i := slices.IndexFunc(c.rows, func(r row) bool { return r.tc == tc })
		if line == "" {
			c.rows = slices.Delete(c.rows, i, i+1)
			return c
		}
		n, err := parseRow(line)
		if err != nil {
			t.Fatal(err)
		}
		c.rows[i] = n
		return c
	}
	if got := findings(tab, commit); !strings.Contains(got, "4 cases judged, 0 findings") {
		t.Errorf("the table's own run, strict: %s", got)
	}
	for name, c := range map[string]struct {
		tab  table
		head string
		want string
	}{
		"other commit":      {tab, strings.Repeat("0", 40), "a strict check wants"},
		"a skip more":       {change("TC-A-1", "TC-A-1 pass 2"), "", "skip=2.a"},
		"better":            {change("TC-A-1", "TC-A-1 waits 2 fail=1 error=x -- #1"), "", "raise the row"},
		"no row":            {change("TC-B-1", ""), "", "TC-B-1: the suite has it, the table does not"},
		"another failure":   {change("TC-A-5", "TC-A-5 waits 1 fail=1 error=4/5/6 -- #1"), "", "but not with"},
		"crash judged":      {change("TC-A-3", "TC-A-3 no-record - -- why"), "", "exit code 7 and no record of a step"},
		"timeout judged":    {change("TC-A-4", "TC-A-4 no-record - -- why"), "", "stopped after"},
		"not run, strict":   {change("TC-B-1", "TC-B-1 no-record - -- why"), commit, "TC-B-1: not run"},
		"no pass on exit 0": {change("TC-A-2", "TC-A-2 pass 2"), "", `the run "TC-A-2`},
	} {
		if got := findings(c.tab, c.head); !strings.Contains(got, c.want) || !strings.Contains(got, " 1 findings") {
			t.Errorf("%s: %s", name, got)
		}
	}

	if got := findings(change("TC-B-1", "TC-B-2 out - -- why"), ""); !strings.Contains(got, "TC-B-2: the table has it, the suite does not") {
		t.Errorf("no such case: %s", got)
	}

	var rows strings.Builder
	if err := printRows([]string{dir, dir}, &rows); err != nil {
		t.Fatal(err)
	}
	if got := rows.String(); !strings.Contains(got, "TC-A-1                  pass           2  skip=2.a\n") || !strings.Contains(got, "# TC-A-3: 2 of 2 runs") {
		t.Errorf("rows:\n%s", got)
	}

	// A pass with a line the launcher derived is no plain pass.
	log1 := filepath.Join(dir, "TC-A-1", "x", "controller-dut.log")
	write(t, log1, "level=INFO msg=a\ndut: derived: the payload above\n")
	if got := findings(tab, ""); !strings.Contains(got, `the run "TC-A-1                  derived`) {
		t.Errorf("a derived line: %s", got)
	}
	if got := findings(change("TC-A-1", "TC-A-1 derived 2 skip=2.a -- why"), ""); !strings.Contains(got, " 0 findings") {
		t.Errorf("a derived row: %s", got)
	}
	if err := os.Remove(log1); err != nil {
		t.Fatal(err)
	}

	// Evidence of another origin does not count.
	path := filepath.Join(dir, "TC-A-1", "x", "result.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ old, new, want string }{
		"launcher":  {dir + "/dut", "/elsewhere/dut", "of the launcher"},
		"matter.js": {sha, strings.Repeat("b", 40), "of matter.js"},
		"device":    {`"matterjs"`, `"chip-local"`, "of a device chip-local"},
		"case":      {`"tc":"TC-A-1"`, `"tc":"TC-A-9"`, "is of TC-A-9"},
		"old":       {"2999", "1999", "older than the run"},
	} {
		s := strings.ReplaceAll(string(raw), c.old, c.new)
		if s == string(raw) {
			t.Fatalf("%s: nothing replaced", name)
		}
		write(t, path, s)
		if got := findings(tab, ""); !strings.Contains(got, c.want) {
			t.Errorf("%s: %s", name, got)
		}
	}
	write(t, path, string(raw))
	write(t, filepath.Join(dir, "TC-A-1", "y", "result.json"), string(raw))
	if got := findings(tab, ""); !strings.Contains(got, "2 records of one call") {
		t.Errorf("two records: %s", got)
	}

	info.Modified = true
	if err := writeRun(dir, info); err != nil {
		t.Fatal(err)
	}
	if got := findings(tab, commit); !strings.Contains(got, "matter.js was modified") {
		t.Errorf("a modified suite: %s", got)
	}

	// A run of the suite at another commit is not compared at all.
	info.MatterJS = strings.Repeat("b", 40)
	if err := writeRun(dir, info); err != nil {
		t.Fatal(err)
	}
	if err := checkRun(tab, dir, "", &log); err == nil || errors.Is(err, errFindings) {
		t.Errorf("a run of another matter.js: %v", err)
	}
}

func TestRunRefuses(t *testing.T) {
	r := newRepo(t, "TC-A-1")
	tab, err := parseTable(goodHead + "TC-A-1 pass 2 skip=2.a\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.run(t.Context(), tab, runOptions{cases: []string{"TC-A-2"}}, os.Stderr); err == nil || !strings.Contains(err.Error(), "has no row") {
		t.Errorf("an unknown case: %v", err)
	}
	if err := os.Mkdir(filepath.Join(certDir, "running"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := r.run(t.Context(), tab, runOptions{noSetup: true}, os.Stderr); err == nil || !strings.Contains(err.Error(), "another run") {
		t.Errorf("a second run: %v", err)
	}
	if err := os.Remove(filepath.Join(certDir, "running")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(certDir, "built-ref"), strings.Repeat("b", 40)+"\n")
	if _, err := r.run(t.Context(), tab, runOptions{}, os.Stderr); err == nil || !strings.Contains(err.Error(), "the table is for") {
		t.Errorf("another matter.js: %v", err)
	}
}

// TestRunBrokenOff: a run that is stopped keeps what it has, and no strict
// check takes it.
func TestRunBrokenOff(t *testing.T) {
	r := newRepo(t, "TC-A-1", "TC-A-4")
	tab, err := parseTable(goodHead + "TC-A-1 pass 2 skip=2.a\nTC-A-4 watch - -- hangs\n")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir, err := r.run(ctx, tab, runOptions{}, writerFunc(func(p []byte) (int, error) {
		if strings.HasPrefix(string(p), "TC-A-1 ") {
			cancel()
		}
		return len(p), nil
	}))
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var info runInfo
	if err := json.Unmarshal(raw, &info); err != nil || info.Finished || len(info.Cases) != 1 {
		t.Fatalf("%+v, %v", info, err)
	}
	commit, _, err := builtFrom(filepath.Join(dir, "dut"))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := checkRun(tab, dir, commit, &out); !errors.Is(err, errFindings) || !strings.Contains(out.String(), "broken off") {
		t.Errorf("%v: %s", err, &out)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestCommandUsage(t *testing.T) {
	t.Chdir("../..")
	var out strings.Builder
	if err := command(t.Context(), []string{"lint"}, &out); err != nil || !strings.Contains(out.String(), "rows for chip-local, ok") {
		t.Errorf("lint: %v, %s", err, &out)
	}
	for _, args := range [][]string{nil, {"other"}, {"check"}, {"rows"}, {"run", "-nope"}, {"run", "TC-OO-3.2", "-check"}, {"lint", "x"}} {
		if err := command(t.Context(), args, &out); err == nil {
			t.Errorf("%q: no error", args)
		}
	}
}

// TestEvidenceOf: whose a record is, by its commit, device and launcher.
func TestEvidenceOf(t *testing.T) {
	for name, c := range map[string]struct{ device, flavor, commit, entry, want string }{
		"its own":                      {"chip-local", "chip-local", sha, "", ""},
		"held to an interface":         {"chip-local", "chip-local", sha, " --primary-interface docker0", ""},
		"of a script":                  {"chip-local", flavorPython, notRecorded, "", ""},
		"of a script, with the commit": {"chip-local", flavorPython, sha, "", ""},
		"of a script, other devices":   {"matterjs", flavorPython, notRecorded, "", "of a device python-wrapped"},
		"no commit":                    {"chip-local", "chip-local", notRecorded, "", "of matter.js (not recorded)"},
		"another commit":               {"chip-local", flavorPython, "1234", "", "of matter.js 1234"},
		"another device":               {"chip-local", "matterjs", sha, "", "of a device matterjs"},
		"another launcher":             {"chip-local", "chip-local", sha, "x", "of the launcher"},
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "TC-A-1", "x", "result.json"), `{"tc":"TC-A-1","verdict":"pass","steps":[{"step":1,"verdict":"pass"}],"run":{"timestamp":"2999-01-01T00:00:00Z",`+
			`"controllerBuild":{"entry":"`+filepath.ToSlash(filepath.Join(dir, "dut"))+c.entry+`"},"devices":[{"flavor":"`+c.flavor+`"}],"matterJsCommit":"`+c.commit+`"}}`)
		_, err := evidence(dir, runInfo{MatterJS: sha, Device: c.device}, "TC-A-1")
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
