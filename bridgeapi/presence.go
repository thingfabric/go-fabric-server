// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
)

// AwayAfter is how long the devices stay as their client stated them while none
// speaks for them. Past it they are not reachable, and what a controller sends
// them fails: nothing would switch. It spans a client's restart, and a start of
// the daemon until the client is back.
const AwayAfter = 2 * time.Minute

// statesDevices are the commands by which a connection speaks for the devices:
// it states them, or listens for what a controller wants of them.
func statesDevices(command string) bool {
	switch command {
	case "start_listening", "declare", "set", "host":
		return true
	}
	return false
}

// present notes that conn speaks for the devices. Devices that were left are
// served again before its command runs; a declare does that itself, once its
// values are in place (cmdDeclare).
func (s *Server) present(ctx context.Context, conn *bconn, command string) {
	s.mu.Lock()
	if s.conn != conn {
		s.mu.Unlock()
		return // it ended
	}
	conn.speaks = true
	s.cancelLocked(s.leaving)
	s.leaving = nil
	away := s.away
	s.mu.Unlock()
	if away && command != "declare" {
		s.declMu.Lock()
		defer s.declMu.Unlock()
		s.returned(context.WithoutCancel(ctx))
	}
}

// expectLocked gives a client AwayAfter to speak for the devices; s.mu is held.
func (s *Server) expectLocked(ctx context.Context) {
	s.cancelLocked(s.leaving)
	s.leaving = s.afterLocked(ctx, AwayAfter, s.leave)
}

// leave serves the devices as not reachable while no client speaks for them.
func (s *Server) leave(ctx context.Context) {
	s.declMu.Lock()
	defer s.declMu.Unlock()
	s.mu.Lock()
	if s.conn != nil && s.conn.speaks {
		s.mu.Unlock()
		return
	}
	s.away = true
	devs := s.declaredLocked()
	s.mu.Unlock()
	for _, b := range devs {
		s.setAway(ctx, b, true)
	}
	if len(devs) > 0 {
		s.log.Warn("fabricserver.bridge.client_away", slog.Int("devices", len(devs)), slog.Duration("after", AwayAfter))
	}
}

// returned serves the devices again as they were last stated, if their client is
// still there; the caller holds declMu.
func (s *Server) returned(ctx context.Context) {
	s.mu.Lock()
	if !s.away || s.conn == nil || !s.conn.speaks {
		s.mu.Unlock()
		return
	}
	s.away = false
	devs := s.declaredLocked()
	s.mu.Unlock()
	for _, b := range devs {
		s.setAway(ctx, b, false)
	}
	if len(devs) > 0 {
		s.log.Info("fabricserver.bridge.client_back", slog.Int("devices", len(devs)))
	}
}

func (s *Server) declaredLocked() []*bridged {
	devs := make([]*bridged, 0, len(s.order))
	for _, key := range s.order {
		devs = append(devs, s.devices[key])
	}
	return devs
}

// setAway takes b out of its client's hands, or gives it back: not reachable,
// its commands and writes refused as the host's own are without a client
// (errNoHost).
func (s *Server) setAway(ctx context.Context, b *bridged, away bool) {
	b.setMu.Lock()
	defer b.setMu.Unlock()
	if b.away == away || b.withheld != nil {
		return
	}
	b.away = away
	var refusal error
	if away {
		refusal = errNoHost
	}
	errs := []error{b.dev.SetReachable(ctx, b.reachable && !away)}
	for _, d := range append([]*device.Device{b.dev}, b.dev.Parts()...) {
		for _, srv := range d.Servers() {
			id := srv.MatterDescribe().ID
			k, ok := s.kits[id]
			if !ok || k.err() != nil {
				continue
			}
			hooked := canonCluster{}
			if d == b.dev {
				hooked = b.stated[id].canonCluster
			}
			errs = append(errs, k.guard(d, hooked, refusal))
		}
	}
	if err := errors.Join(errs...); err != nil {
		s.log.Warn("fabricserver.bridge.away", slog.String("device", b.key), slog.Bool("away", away), slog.Any("error", err))
	}
}

// statedCluster is a cluster as the declaration states it, with the size of
// each value.
type statedCluster struct {
	canonCluster
	sizes map[datatype.AttributeID]int
}

// setReachable serves b as its client states it.
func (b *bridged) setReachable(ctx context.Context, reachable bool) error {
	b.setMu.Lock()
	defer b.setMu.Unlock()
	if !b.away {
		if err := b.dev.SetReachable(ctx, reachable); err != nil {
			return err
		}
	}
	b.reachable = reachable
	return nil
}

// restate applies what b's declaration states to the device served under it: a
// declaration states the current values, and a controller, or an earlier set,
// may have left others. What it does not state stays. A withheld device has no
// server to take them.
func (s *Server) restate(ctx context.Context, b *bridged) error {
	for id, c := range b.stated {
		// Values the kit takes at construction only belong to no server, as
		// BridgedDeviceBasicInformation's.
		if len(c.sizes) == 0 || b.dev.Server(id) == nil {
			continue
		}
		// A value the server takes at construction only refuses a whole patch,
		// though it is the one served.
		k := s.kits[id]
		patch, left, err := k.differing(ctx, b.dev, c.Initial)
		if err != nil {
			return err
		}
		if !left {
			continue
		}
		if err := s.apply(ctx, b, k, patch, c.sizes); err != nil {
			return err
		}
	}
	if b.name != "" {
		if err := b.dev.Update(ctx, func(st *device.HostStatement) { st.Name = b.name }); err != nil {
			return err
		}
	}
	if b.statesReachable != nil {
		return b.setReachable(ctx, *b.statesReachable)
	}
	return nil
}
