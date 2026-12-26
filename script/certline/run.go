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
	"strings"
	"time"
)

// caseLimit is the longest a case may take. The slowest measured needed 280 s.
const caseLimit = 10 * time.Minute

// killDelay is how long a stopped case has to end by itself.
const killDelay = 5 * time.Second

type runOptions struct {
	netInterface string
	noSetup      bool
	cases        []string // none: every case that is not out
}

// runner is what runSuite does outside the process, for the tests.
type runner struct {
	script string // run-cert.sh
	limit  time.Duration
	build  func(ctx context.Context, path string) error
}

func runSuite(ctx context.Context, t table, o runOptions, out io.Writer) (string, error) {
	return runner{script: "script/cert/run-cert.sh", limit: caseLimit, build: buildLauncher}.run(ctx, t, o, out)
}

func buildLauncher(ctx context.Context, path string) error {
	c := exec.CommandContext(ctx, "go", "build", "-buildvcs=true", "-o", path, "./test/cert/dut") //nolint:gosec // our own launcher
	c.Env = append(os.Environ(), "CGO_ENABLED=0")
	c.Stderr = os.Stderr
	return c.Run()
}

// run calls the suite for each case and returns the run's directory. A case
// that fails does not stop it, and is no error: that is check's to say.
func (r runner) run(ctx context.Context, t table, o runOptions, out io.Writer) (dir string, err error) {
	cases, err := selectCases(t, o.cases)
	if err != nil {
		return "", err
	}
	root, err := filepath.Abs(".")
	if err != nil {
		return "", err
	}
	cert := filepath.Join(root, certDir)
	if err := os.MkdirAll(cert, 0o750); err != nil {
		return "", err
	}
	// The suite's harness containers and ports take one run at a time.
	lock := filepath.Join(cert, "running")
	if err := os.Mkdir(lock, 0o750); err != nil {
		return "", fmt.Errorf("another run is under way; if none is, remove %s: %w", lock, err)
	}
	defer func() { err = errors.Join(err, os.Remove(lock)) }()

	if !o.noSetup {
		c := exec.CommandContext(ctx, r.script, "--setup-only", "--device", t.device) //nolint:gosec // our script
		c.Stdout, c.Stderr = out, os.Stderr
		if err := c.Run(); err != nil {
			return "", fmt.Errorf("the setup of matter.js: %w", err)
		}
	}
	built, err := os.ReadFile(filepath.Join(cert, "built-ref")) //nolint:gosec // our own directory
	if err != nil {
		return "", err
	}
	commit, _, _ := strings.Cut(string(built), "\n")
	info := runInfo{Started: time.Now().UTC().Truncate(time.Second), MatterJS: strings.TrimSpace(commit), Device: t.device, Interface: o.netInterface}
	if info.MatterJS != t.ref {
		return "", fmt.Errorf("%s holds matter.js %s, the table is for %s", cert, info.MatterJS, t.ref)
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
	c.WaitDelay = killDelay
	ownGroup(c)
	start := time.Now()
	err = c.Run()
	if c.Process != nil {
		killGroup(c)
	}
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
