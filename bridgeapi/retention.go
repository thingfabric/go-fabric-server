// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/store"
)

// What the node keeps of a key that is no longer declared: its endpoint number,
// a lock's users, codes and schedules, and the values stored under it. A client
// that declares too early after a restart, or loses a device for a day, gets
// all of it back; forget frees it at once.
//
// RetainFor counts the time the half ran, in steps of an hour, and no date is
// stored: a clock that was set back or far ahead frees nothing, and a daemon
// that was off for a month comes back with everything it had. A restart loses
// the step it cuts short, so a key is kept longer, never shorter.
//
// MaxRetainedKeys bounds the keys kept so. Beyond it the ones longest
// undeclared are freed early. With the declared devices they stay below the
// 65533 endpoint numbers a node has (go-fabric endpoint/allocate.go:14-17 at
// v0.52.0), so kept numbers cost a new device none as long as most devices are
// one endpoint.
const (
	RetainFor       = 30 * 24 * time.Hour
	MaxRetainedKeys = 4 * MaxDeclaredDevices

	retainStep = time.Hour
)

// settingUndeclared holds the retention in the node's own store, so an erase
// of the node empties it and a copy of the store carries it.
const settingUndeclared store.Setting = "fabricserver.bridge.undeclared"

// retention is how many steps each key has been undeclared. The server's declMu
// (write-locked) guards it.
type retention struct {
	loaded bool
	steps  map[string]int
}

// load reads the retention once; one that does not parse starts anew, which
// keeps every key longer.
func (r *retention) load(ctx context.Context, st node.StorePort) error {
	if r.loaded {
		return nil
	}
	text, ok, err := st.GetSetting(ctx, settingUndeclared)
	if err != nil {
		return err
	}
	r.loaded, r.steps = true, map[string]int{}
	if !ok {
		return nil
	}
	steps := map[string]int{}
	if err := json.Unmarshal([]byte(text), &steps); err != nil {
		return fmt.Errorf("the stored retention starts anew: %w", err)
	}
	for key, n := range steps {
		r.steps[key] = max(n, 0)
	}
	return nil
}

func (r *retention) save(ctx context.Context, st node.StorePort) error {
	if len(r.steps) == 0 {
		return st.DeleteSettings(ctx, settingUndeclared)
	}
	text, err := json.Marshal(r.steps)
	if err != nil {
		return err
	}
	return st.SetSetting(ctx, settingUndeclared, string(text))
}

// past are the keys kept for longer than RetainFor; over the ones longest
// undeclared past MaxRetainedKeys.
func (r *retention) past() []string {
	var keys []string
	for key, n := range r.steps {
		if n > int(RetainFor/retainStep) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

func (r *retention) over() []string {
	n := len(r.steps) - maxRetainedKeys
	if n <= 0 {
		return nil
	}
	keys := make([]string, 0, len(r.steps))
	for key := range r.steps {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b string) int {
		return cmp.Or(cmp.Compare(r.steps[b], r.steps[a]), cmp.Compare(a, b))
	})
	return keys[:n]
}

// maxRetainedKeys is MaxRetainedKeys; a variable so a test can lower it.
var maxRetainedKeys = MaxRetainedKeys

// aggregatorRetained is node.Aggregator.Retained; a variable so a test can make
// the listing fail.
var aggregatorRetained = func(ctx context.Context, a *node.Aggregator) ([]node.RetainedEndpoint, error) { return a.Retained(ctx) }

// unnamed are the keys the node holds a number for that neither this
// declaration nor an earlier one of this half names: what an earlier run
// declared. The caller holds declMu.
func (s *Server) unnamed(ctx context.Context, n *node.Node, named map[string]bool) []string {
	retained, err := aggregatorRetained(ctx, n.Aggregator())
	if err != nil {
		s.log.Warn("fabricserver.bridge.retention", slog.String("step", "list"), slog.Any("error", err))
	}
	var keys []string
	for _, r := range retained {
		if key := r.Key.String(); !named[key] {
			keys = append(keys, key)
		}
	}
	return keys
}

// undeclare starts the retention of gone, which named does not hold, ends that
// of named, and returns the keys whose retention began. The caller holds
// declMu.
//
// A store that refuses leaves the keys kept, so nothing here fails the
// command.
func (s *Server) undeclare(ctx context.Context, n *node.Node, named map[string]bool, gone []string) (began []string) {
	s.loadRetention(ctx, n)
	changed := false
	for key := range named {
		if _, ok := s.retention.steps[key]; ok {
			delete(s.retention.steps, key)
			changed = true
		}
	}
	for _, key := range gone {
		if _, ok := s.retention.steps[key]; !ok {
			s.retention.steps[key] = 0
			began = append(began, key)
		}
	}
	slices.Sort(began)
	s.logKeys(ctx, "fabricserver.bridge.undeclared", began, slog.Duration("retained_for", RetainFor))
	s.free(ctx, n, s.retention.over(), "more than "+fmt.Sprint(maxRetainedKeys)+" keys are kept")
	if changed || len(began) > 0 {
		s.saveRetention(ctx, n)
	}
	return began
}

// age is one step of the retention.
func (s *Server) age(ctx context.Context) {
	s.declMu.Lock()
	defer s.declMu.Unlock()
	n := s.node.Load()
	s.loadRetention(ctx, n)
	if len(s.retention.steps) == 0 {
		return
	}
	// A key a host of the same Aggregator serves again is no longer undeclared,
	// though no declaration names it.
	eps := n.Endpoints()
	for i := range eps {
		if key := eps[i].Key; key != nil {
			delete(s.retention.steps, key.String())
		}
	}
	for key := range s.retention.steps {
		s.retention.steps[key]++
	}
	s.free(ctx, n, s.retention.past(), "not declared for "+RetainFor.String())
	s.saveRetention(ctx, n)
}

// free frees what the node keeps of keys, in one batch. Keys of a batch that
// failed stay in the retention and are tried again with its next step: freeing
// twice is no error.
func (s *Server) free(ctx context.Context, n *node.Node, keys []string, reason string) {
	if len(keys) == 0 {
		return
	}
	var errs []error
	err := n.Aggregator().Batch(ctx, func(bt *node.Batch) error {
		for _, key := range keys {
			errs = append(errs, batchForget(bt, device.StringKey(key)))
		}
		return nil
	})
	if err := errors.Join(append(errs, err)...); err != nil {
		s.log.Warn("fabricserver.bridge.retention", slog.String("step", "free"), slog.Any("error", err))
		return
	}
	for _, key := range keys {
		delete(s.retention.steps, key)
	}
	s.logKeys(ctx, "fabricserver.bridge.freed", keys, slog.String("reason", reason))
}

func (s *Server) loadRetention(ctx context.Context, n *node.Node) {
	if err := s.retention.load(ctx, n.Store()); err != nil {
		s.log.Warn("fabricserver.bridge.retention", slog.String("step", "load"), slog.Any("error", err))
	}
	if s.retention.steps == nil {
		s.retention.steps = map[string]int{}
	}
}

func (s *Server) saveRetention(ctx context.Context, n *node.Node) {
	if err := s.retention.save(ctx, n.Store()); err != nil {
		s.log.Warn("fabricserver.bridge.retention", slog.String("step", "save"), slog.Any("error", err))
	}
}

// keysPerLine bounds the device keys of one log line.
const keysPerLine = 50

func (s *Server) logKeys(ctx context.Context, event string, keys []string, attr slog.Attr) {
	for part := range slices.Chunk(keys, keysPerLine) {
		s.log.LogAttrs(ctx, slog.LevelInfo, event, slog.Int("count", len(keys)), slog.Any("keys", part), attr)
	}
}
