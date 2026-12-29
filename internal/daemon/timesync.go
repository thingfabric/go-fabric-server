// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"fmt"
	"log/slog"
	"time"
	_ "time/tzdata" // the zones, for a host or an image without them

	"thingfabric.dev/go-fabric/controller"

	"thingfabric.dev/go-fabric-server/internal/version"
)

// timeZone is --time-zone's; nil without it. "Local" is refused: it names no
// zone, and what the host has set need not be where the devices are.
func timeZone(c Config) (*time.Location, error) {
	if c.TimeZone == "" {
		return nil, nil //nolint:nilnil // no zone is an answer
	}
	loc, err := time.LoadLocation(c.TimeZone)
	if err != nil || loc == time.Local {
		return nil, fmt.Errorf("--time-zone (%s) %q, want a name of the IANA time zone database, for example Europe/Berlin", env("time-zone"), c.TimeZone)
	}
	return loc, nil
}

// timeConfig is what the nodes get of the host's time: nil, nothing, without
// --enable-time-sync, which is the operator's word for the host's clock, and
// no time zone without --time-zone, which replaces the one a node has.
func timeConfig(c Config, log *slog.Logger) (*controller.TimeConfig, error) {
	loc, err := timeZone(c)
	if err != nil {
		return nil, err
	}
	if !c.EnableTimeSync {
		if loc != nil {
			log.Info("fabricserver.time.zone_unused", slog.String("reason", "--time-zone has no effect without --enable-time-sync: the nodes get no time"))
		}
		return nil, nil //nolint:nilnil // no time is an answer
	}
	src := controller.TimeSource{Location: loc}
	// A clock before the build is wrong. A build without a date has no floor.
	if built, err := time.Parse(time.RFC3339, version.BuildDate); err == nil {
		src.Floor = built
	}
	return &controller.TimeConfig{Source: src, Service: true}, nil
}
