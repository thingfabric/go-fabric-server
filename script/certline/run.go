// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// caseLimit is the longest a case may take. The slowest measured needed 280 s.
const caseLimit = 10 * time.Minute

// killDelay is how long a stopped case has to end by itself; the suite gives its
// own shutdown 15 s (MATTER_TEST_SHUTDOWN_TIMEOUT_MS in run-cert.sh).
const killDelay = 20 * time.Second

type runOptions struct {
	netInterface string
	noSetup      bool
	cases        []string // none: every case that is not out
	shard        shard
}

// shard is one of n equal parts of the cases, counted from 1; the zero value is
// all of them.
type shard struct{ i, n int }

func parseShard(s string) (shard, error) {
	a, b, _ := strings.Cut(s, "/")
	i, err1 := strconv.Atoi(a)
	n, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil || i < 1 || i > n {
		return shard{}, fmt.Errorf("%q is no part i/n with 1 <= i <= n", s)
	}
	return shard{i, n}, nil
}

// of is the shard's part of the cases: every n-th, which spreads the
// cases of one cluster, neighbours in the table.
func (s shard) of(cases []string) []string {
	if s.n == 0 {
		return cases
	}
	var out []string
	for i := s.i - 1; i < len(cases); i += s.n {
		out = append(out, cases[i])
	}
	return out
}

// runner is what runSuite does outside the process, for the tests.
type runner struct {
	script   string // run-cert.sh
	limit    time.Duration
	delay    time.Duration // killDelay
	build    func(ctx context.Context, path string) error
	modified func(ctx context.Context, dir, tree string) (bool, error)
}

func runSuite(ctx context.Context, t table, o runOptions, out io.Writer) (string, error) {
	return runner{script: "script/cert/run-cert.sh", limit: caseLimit, delay: killDelay, build: buildLauncher, modified: treeModified}.run(ctx, t, o, out)
}

func buildLauncher(ctx context.Context, path string) error {
	c := exec.CommandContext(ctx, "go", "build", "-buildvcs=true", "-o", path, "./test/cert/dut") //nolint:gosec // our own launcher
	c.Env = append(os.Environ(), "CGO_ENABLED=0")
	c.Stderr = os.Stderr
	return c.Run()
}

// treeModified reports whether a file git tracks differs from the tree the suite
// was built from, its commit with the patch: run-cert.sh applies that to the
// index, so the index is this tree and the files are the index's.
func treeModified(ctx context.Context, dir, tree string) (bool, error) {
	index, err := exec.CommandContext(ctx, "git", "-C", dir, "write-tree").Output() //nolint:gosec // our own checkout
	if err != nil {
		return false, err
	}
	// Two columns, the index against the commit and the file against the index.
	status, err := exec.CommandContext(ctx, "git", "-C", dir, "status", "--porcelain", "--untracked-files=no").Output() //nolint:gosec // our own checkout
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(string(status)) {
		if len(line) > 1 && line[1] != ' ' {
			return true, nil
		}
	}
	return strings.TrimSpace(string(index)) != tree, nil
}

// inGroup runs a command in a process group of its own. When ctx ends, the group
// is told to end, has delay to do so, and is killed; what a command that ended by
// itself leaves of its group is killed at once.
func inGroup(ctx context.Context, c *exec.Cmd, delay time.Duration) error {
	ownGroup(c)
	err := c.Run()
	if c.Process == nil {
		return err
	}
	for end := time.Now().Add(delay); ctx.Err() != nil && groupAlive(c) && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
	}
	killGroup(c)
	return err
}

// run calls the suite for each case and returns the run's directory. A case
// that fails does not stop it, and is no error: that is check's to say.
func (r runner) run(ctx context.Context, t table, o runOptions, out io.Writer) (dir string, err error) {
	cases, err := selectCases(t, o.cases)
	if err != nil {
		return "", err
	}
	if cases = o.shard.of(cases); len(cases) == 0 {
		return "", errors.New("no case to run")
	}
	root, err := filepath.Abs(".")
	if err != nil {
		return "", err
	}
	cert := filepath.Join(root, certDir)
	if err := os.MkdirAll(cert, 0o750); err != nil {
		return "", err
	}
	// The suite takes one run at a time. This keeps a second certline out of this
	// checkout; its harness containers are the host's, and make cert does not
	// look here.
	lock := filepath.Join(cert, "running")
	if err := os.Mkdir(lock, 0o750); err != nil {
		return "", fmt.Errorf("another run is under way; if none is, remove %s: %w", lock, err)
	}
	defer func() { err = errors.Join(err, os.Remove(lock)) }()

	if !o.noSetup {
		c := exec.CommandContext(ctx, r.script, "--setup-only", "--device", t.device) //nolint:gosec // our script
		c.Stdout, c.Stderr = out, os.Stderr
		if err := inGroup(ctx, c, r.delay); err != nil {
			return "", fmt.Errorf("the setup of matter.js: %w", err)
		}
	}
	built, err := os.ReadFile(filepath.Join(cert, "built-ref")) //nolint:gosec // our own directory
	if err != nil {
		return "", err
	}
	// The commit, the ref asked for, the patch and the tree, a line each.
	stamp := strings.Split(strings.TrimSpace(string(built)), "\n")
	if len(stamp) != 4 {
		return "", fmt.Errorf("%s/built-ref does not say which commit, patch and tree the suite was built from: run without -no-setup", cert)
	}
	info := runInfo{Started: time.Now().UTC().Truncate(time.Second), MatterJS: stamp[0], Patch: stamp[2], Device: t.device, Interface: o.netInterface}
	if info.MatterJS != t.ref || info.Patch != t.patch {
		return "", fmt.Errorf("%s holds matter.js %s with the patch %s, the table is for %s with %s", cert, info.MatterJS, info.Patch, t.ref, t.patch)
	}
	if info.Modified, err = r.modified(ctx, filepath.Join(cert, "matter.js"), stamp[3]); err != nil {
		return "", fmt.Errorf("the state of matter.js: %w", err)
	}
	if info.Suite, err = suiteCases(filepath.Join(cert, "matter.js", "support", "chip-testing", "test", "cert")); err != nil {
		return "", err
	}
	dir = filepath.Join(cert, "runs", info.Started.Format("20060102T150405Z"))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	if err := r.build(ctx, filepath.Join(dir, "dut")); err != nil {
		return "", fmt.Errorf("build the launcher: %w", err)
	}
	say(out, "certline: %d cases, %s\n", len(cases), dir)
	for _, tc := range cases {
		c, err := r.call(ctx, dir, tc, info)
		if ctx.Err() != nil {
			return dir, fmt.Errorf("broken off at %s: %w", tc, ctx.Err())
		}
		if err != nil {
			return dir, fmt.Errorf("%s: %w", tc, err)
		}
		info.Cases = append(info.Cases, c)
		info.Finished = len(info.Cases) == len(cases)
		if err := writeRun(dir, info); err != nil {
			return dir, err
		}
		say(out, "%s exit %d, timeout %t, %d s\n", tc, c.Exit, c.Timeout, c.Seconds)
	}
	return dir, nil
}

// call runs the suite with one case.
func (r runner) call(ctx context.Context, dir, tc string, info runInfo) (caseRun, error) {
	log, err := os.Create(filepath.Join(dir, tc+".log")) //nolint:gosec // a case of the table
	if err != nil {
		return caseRun{}, err
	}
	defer func() { _ = log.Close() }()
	args := []string{"--no-setup", "--tc", tc, "--device", info.Device, "--entry", filepath.Join(dir, "dut"), "--evidence", filepath.Join(dir, tc)}
	if info.Interface != "" {
		args = append(args, "--interface", info.Interface)
	}
	limited, cancel := context.WithTimeout(ctx, r.limit)
	defer cancel()
	c := exec.CommandContext(limited, r.script, args...) //nolint:gosec // our script
	c.Stdout, c.Stderr = log, log
	start := time.Now()
	err = inGroup(limited, c, r.delay)
	res := caseRun{Case: tc, Seconds: int(time.Since(start).Seconds()), Timeout: errors.Is(limited.Err(), context.DeadlineExceeded)}
	var exit *exec.ExitError
	switch {
	case err == nil, res.Timeout:
	case errors.As(err, &exit):
		res.Exit = exit.ExitCode()
	default:
		return res, err
	}
	if res.Timeout {
		res.Exit = -1
	}
	return res, nil
}

func writeRun(dir string, info runInfo) error {
	raw, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "run.json"), append(raw, '\n'), 0o600)
}

// selectCases is the cases to run in the table's order: those asked for, or
// every one that is not out.
func selectCases(t table, asked []string) ([]string, error) {
	for _, tc := range asked {
		if !t.has(tc) {
			return nil, fmt.Errorf("%s has no row", tc)
		}
	}
	var out []string
	for _, r := range t.rows {
		if slices.Contains(asked, r.tc) || len(asked) == 0 && r.state != stateOut {
			out = append(out, r.tc)
		}
	}
	return out, nil
}

// suiteCases is the cases matter.js has, by their files.
func suiteCases(dir string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "TC-*.test.ts"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s holds no TC-*.test.ts", dir)
	}
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = strings.TrimSuffix(filepath.Base(f), ".test.ts")
	}
	return out, nil
}
