// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/thread/otbr"
)

// TestThreadDiagnosticsFlags: no border router is asked unless
// --thread-diagnostics says so, and then on --thread-rest-probe-port; a port
// that is none stops the start.
func TestThreadDiagnosticsFlags(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	for _, tc := range []struct {
		args []string
		on   bool
		port int
	}{
		{nil, false, otbr.DefaultPort},
		{[]string{"--thread-rest-probe-port", "8080"}, false, 8080},
		{[]string{"--thread-diagnostics"}, true, otbr.DefaultPort},
		{[]string{"--thread-diagnostics", "--thread-rest-probe-port", "8080"}, true, 8080},
	} {
		c, err := ParseFlags(tc.args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		var cfg controller.Config
		if err := controllerFlags(&cfg, c, log); err != nil {
			t.Fatal(err)
		}
		if on := len(cfg.ThreadDiagnostics.Transports) == 1; on != tc.on {
			t.Errorf("%v: border routers are asked: %v, want %v", tc.args, on, tc.on)
		}
		got := diagnosticsConfig(c, log)
		if got.Port != tc.port || got.AllowAddress != nil {
			t.Errorf("%v: port %d, own address rule %v, want port %d and go-fabric's rule", tc.args, got.Port, got.AllowAddress != nil, tc.port)
		}
	}
	for _, port := range []int{-1, 65536} {
		if err := checkProbePort(Config{ThreadRESTProbePort: port}); err == nil || !strings.Contains(err.Error(), "--thread-rest-probe-port (FABRIC_SERVER_THREAD_REST_PROBE_PORT)") {
			t.Errorf("port %d: %v", port, err)
		}
	}
}
