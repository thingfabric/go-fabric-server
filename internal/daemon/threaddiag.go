// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"fmt"
	"log/slog"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/thread/otbr"
)

// checkProbePort refuses a --thread-rest-probe-port that is no TCP port, as
// matterjs-server does (packages/matter-server/src/cli.ts:367-374 at 8e5c5ea4);
// 0 is the default here.
func checkProbePort(c Config) error {
	if c.ThreadRESTProbePort < 0 || c.ThreadRESTProbePort > 65535 {
		return fmt.Errorf("--thread-rest-probe-port (%s) %d, want a TCP port: 1 to 65535, or 0 for the default", env("thread-rest-probe-port"), c.ThreadRESTProbePort)
	}
	return nil
}

// threadDiagnostics is how the controller asks the Thread border routers around
// for diagnostics: not at all without --thread-diagnostics, for each one DNS-SD
// announces gets requests as soon as there is a way.
func threadDiagnostics(c Config, log *slog.Logger) controller.ThreadDiagnosticsConfig {
	if !c.ThreadDiagnostics {
		return controller.ThreadDiagnosticsConfig{}
	}
	return controller.ThreadDiagnosticsConfig{Transports: []controller.ThreadDiagnosticsTransport{
		otbr.DiagnosticsTransport(diagnosticsConfig(c, log)),
	}}
}

// diagnosticsConfig leaves the addresses to go-fabric's rule (otbr.OnLink): the
// ones on this host's networks.
func diagnosticsConfig(c Config, log *slog.Logger) otbr.DiagnosticsConfig {
	return otbr.DiagnosticsConfig{Port: c.ThreadRESTProbePort, Logger: log}
}
