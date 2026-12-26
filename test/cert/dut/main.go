// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

// Command dut starts the daemon as the controller under test of matter.js's
// controller certification suite. The suite's adapter starts a
// matterjs-server: with that server's command line, and waiting for that
// server's readiness line. This command translates the command line into the
// daemon's flags, runs the daemon in its own process and writes the
// readiness line. It is a test tool: no release, image or add-on carries it
// (script/cert/run-cert.sh builds it).
//
// An option the daemon has no counterpart for is refused by name, never
// ignored: a case must not pass or fail on a setting that had no effect.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"thingfabric.dev/go-fabric-server/internal/daemon"
)

// certContextFile is the file with the group keys of a case, which the
// adapter writes into the storage directory before the start (matter.js
// support/chip-testing/src/matter-server/matter-server-cert-context.ts:22
// at 3724f2949).
const certContextFile = "cert-context.json"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dut:", err)
		os.Exit(1)
	}
}

// run runs the daemon under the adapter's command line until ctx ends. The
// readiness line goes to stdout, the daemon's log to stderr.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cfg, err := configOf(args, stderr)
	if err != nil {
		return err
	}
	cfg.Ready = func(bound net.Addr) {
		// matterjs-server's readiness line, a contract of its command line
		// (matterjs-server docs/cli.md:113-124 at 8ceddf9a), raw: the
		// adapter reads the port after the last colon.
		_, _ = fmt.Fprintf(stdout, "Webserver listening on http://%s\n", bound)
	}
	return daemon.Run(ctx, cfg, stderr)
}

// configOf is the daemon's configuration for the adapter's command line
// (matter.js support/chip-testing/src/matter-server/matter-server-process.ts:195-219
// at 3724f2949).
func configOf(args []string, stderr io.Writer) (daemon.Config, error) {
	fs := flag.NewFlagSet("dut", flag.ContinueOnError)
	fs.SetOutput(stderr)
	disableAutoSubscription := fs.Bool("disable-auto-subscription", false, "the daemon's flag of the same name")
	enableTestNetDCL := fs.Bool("enable-test-net-dcl", false, "the daemon's flag of the same name")
	dclOffline := fs.Bool("dcl-offline", false, "the daemon's flag of the same name")
	logLevel := fs.String("log-level", "info", "the daemon's flag of the same name")
	storage := fs.String("storage-path", "", "the daemon's flag of the same name (required)")
	host := fs.String("listen-address", "", "the host of the daemon's --listen (required)")
	port := fs.Uint("port", 0, "the port of the daemon's --listen; 0 is a free one")
	primaryInterface := fs.String("primary-interface", "", "refused: the daemon has no counterpart")
	revocationSets := fs.String("revocation-sets-dir", "", "refused: the daemon has no counterpart")
	if err := fs.Parse(args); err != nil {
		return daemon.Config{}, err
	}
	switch {
	case fs.NArg() > 0:
		return daemon.Config{}, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	case *primaryInterface != "":
		return daemon.Config{}, errors.New("--primary-interface is not supported: the controller half cannot be bound to one network interface")
	case *revocationSets != "":
		return daemon.Config{}, errors.New("--revocation-sets-dir is not supported: the daemon reads no revocation sets from a directory (thingfabric/go-fabric#860)")
	case *storage == "":
		return daemon.Config{}, errors.New("--storage-path is required")
	case *host == "":
		return daemon.Config{}, errors.New("--listen-address is required")
	case *port > 0xFFFF:
		return daemon.Config{}, fmt.Errorf("--port %d is above 65535", *port)
	}
	if _, err := os.Lstat(filepath.Join(*storage, certContextFile)); err == nil {
		return daemon.Config{}, fmt.Errorf("%s is not supported: the daemon takes no group keys at start (thingfabric/go-fabric#861)", certContextFile)
	} else if !errors.Is(err, os.ErrNotExist) {
		return daemon.Config{}, err
	}
	// Through the daemon's own flags, so everything the adapter does not
	// set has the daemon's default.
	return daemon.ParseFlags([]string{
		"--listen", net.JoinHostPort(*host, strconv.FormatUint(uint64(*port), 10)),
		"--storage-path", *storage,
		"--log-level", *logLevel,
		"--disable-auto-subscription=" + strconv.FormatBool(*disableAutoSubscription),
		"--enable-test-net-dcl=" + strconv.FormatBool(*enableTestNetDCL),
		"--dcl-offline=" + strconv.FormatBool(*dclOffline),
	}, stderr)
}
