// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

// Command certline holds what matter.js's controller certification suite
// (script/cert/run-cert.sh) shows for this server: a table for each kind of
// device (results.txt, results-chip-local.txt) has one row
// per case with the outcome it must have, and a run is compared with it in
// both directions, as coverfloor does. A case that got better fails too:
// raise its row in the same change.
//
// Usage, from the repository's root:
//
//	go run ./script/certline lint
//	go run ./script/certline run [-device matterjs] [-interface en0] [-no-setup] [-check] [-case TC-OO-3.2]... [-shard 1/4]
//	go run ./script/certline check [-strict] RUN
//	go run ./script/certline rows RUN...
//
// lint checks the tables alone: each names the matter.js of
// test/cert/matterjs.ref and the patch script/cert/run-cert.sh applies to it. run calls the suite once per case, since one
// call can end at its first failing case, and leaves a directory
// .cert/runs/<start>: the one launcher every case ran, run.json with the exit
// codes, and per case its log and evidence. check compares such a directory
// with the table, and takes no run of another matter.js or patch; -strict also asks for a complete run of the commit checked
// out, server and suite unmodified. rows prints what the runs measured as rows of the table, and
// marks a case on which they differ. -shard 2/4 runs the second of four parts of
// the cases, for hosts that share a run; each part is a run of its own.
//
// An exit code of 0 is no pass: a case the suite skips as a whole ends so, and
// leaves no evidence of a step.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
)

const (
	refPath   = "test/cert/matterjs.ref"
	patchPath = "script/cert/patches/go-fabric-server-controller.patch"
	certDir   = ".cert"
)

// errFindings is a comparison that found something; it is printed already.
var errFindings = errors.New("the results are not the table's")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := command(ctx, os.Args[1:], os.Stdout)
	stop()
	switch {
	case errors.Is(err, errFindings):
		fmt.Fprintln(os.Stderr, "certline:", err)
		os.Exit(1)
	case err != nil:
		fmt.Fprintln(os.Stderr, "certline:", err)
		os.Exit(2)
	}
}

// say prints to the report, whose write errors nobody could be told of.
func say(out io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(out, format, a...) }

type caseList []string

func (l *caseList) String() string     { return fmt.Sprint(*l) }
func (l *caseList) Set(s string) error { *l = append(*l, s); return nil }

func command(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: certline lint | run | check | rows, see its package comment")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(out)
	var (
		o      runOptions
		device string
		cases  caseList
		checks bool
		strict bool
	)
	switch args[0] {
	case "run":
		fs.StringVar(&device, "device", "matterjs", "the kind of device the suite commissions: matterjs or chip-local")
		fs.StringVar(&o.netInterface, "interface", "", "the interface the suite's own nodes speak mDNS on")
		fs.BoolVar(&o.noSetup, "no-setup", false, "reuse the matter.js the last run built")
		fs.Var(&cases, "case", "run this case only; repeatable")
		fs.Func("shard", "run part `i/n` of the cases", func(s string) (err error) {
			o.shard, err = parseShard(s)
			return err
		})
		fs.BoolVar(&checks, "check", false, "compare the run with the table afterwards")
	case "check":
		fs.BoolVar(&strict, "strict", false, "ask for a complete run of the commit checked out, unmodified")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if n := fs.NArg(); n > 0 && (args[0] == "run" || args[0] == "lint") {
		return fmt.Errorf("%s takes no argument %q; a case is named with -case", args[0], fs.Arg(0))
	}
	switch args[0] {
	case "rows":
		return printRows(fs.Args(), out)
	case "lint":
		for _, d := range slices.Sorted(maps.Keys(tables)) {
			t, err := loadDevice(d)
			if err != nil {
				return err
			}
			say(out, "certline: %d rows for %s, ok\n", len(t.rows), d)
		}
		return nil
	case "run":
		t, err := loadDevice(device)
		if err != nil {
			return err
		}
		o.cases = cases
		dir, err := runSuite(ctx, t, o, out)
		if err != nil || !checks {
			return err
		}
		return checkRun(t, dir, "", out)
	case "check":
		if fs.NArg() != 1 {
			return errors.New("usage: certline check [-strict] RUN")
		}
		head := ""
		if strict {
			var err error
			if head, err = headCommit(ctx); err != nil {
				return err
			}
		}
		dir, err := filepath.Abs(fs.Arg(0))
		if err != nil {
			return err
		}
		info, err := readRun(dir)
		if err != nil {
			return err
		}
		t, err := loadDevice(info.Device)
		if err != nil {
			return err
		}
		return checkRun(t, dir, head, out)
	}
	return fmt.Errorf("unknown command %q", args[0])
}
