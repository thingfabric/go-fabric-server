// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// TestAtomicLocks holds the server's atomic write lock
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:1819-1836,
// :1965-2023 at 8ceddf9a): one atomic write per endpoint's cluster; a
// write_attribute to an Atomic attribute answers BUSY for the open endpoint,
// and when it names none for each one that has the cluster; a hold releases
// after its time, at once after close.
func TestAtomicLocks(t *testing.T) {
	var l atomicLocks
	k := atomicKey{node: 7, cluster: 513}
	all := func() []datatype.EndpointNumber { return []datatype.EndpointNumber{1, 2} }
	one, two := datatype.EndpointNumber(1), datatype.EndpointNumber(2)
	if got := l.busy(k, &one, all); got != nil {
		t.Fatalf("busy without a write: %v", got)
	}
	if !l.acquire(k, one) || l.acquire(k, one) {
		t.Fatal("a second atomic write of the endpoint's cluster was taken")
	}
	if !l.acquire(atomicKey{node: 7, cluster: 514}, one) || !l.acquire(atomicKey{node: 8, cluster: 513}, one) {
		t.Fatal("another cluster or node is apart")
	}
	if got := l.busy(k, &one, all); !slices.Equal(got, []datatype.EndpointNumber{1}) {
		t.Fatalf("busy %v", got)
	}
	if got := l.busy(k, &two, all); got != nil {
		t.Fatalf("busy on another endpoint: %v", got)
	}
	if got := l.busy(k, nil, all); !slices.Equal(got, []datatype.EndpointNumber{1, 2}) {
		t.Fatalf("busy for a wildcard: %v", got)
	}
	l.release(k, one)
	if got := l.busy(k, nil, all); got != nil {
		t.Fatalf("busy after the release: %v", got)
	}

	l.acquire(k, two)
	l.holdFor(k, two, 20*time.Millisecond)
	if l.acquire(k, two) {
		t.Fatal("the hold released at once")
	}
	deadline := time.Now().Add(5 * time.Second)
	for !l.acquire(k, two) {
		if time.Now().After(deadline) {
			t.Fatal("the hold never released")
		}
		time.Sleep(5 * time.Millisecond)
	}
	l.holdFor(k, two, time.Hour)
	l.close()
	if len(l.holds) != 0 {
		t.Fatal("close left a hold")
	}
	l.holdFor(atomicKey{node: 9, cluster: 513}, one, time.Hour)
	if !l.acquire(atomicKey{node: 9, cluster: 513}, one) {
		t.Fatal("a hold after close kept its lock")
	}
}

// stubDevice answers an atomic write's steps from its fields: begin,
// commit and rollback per request type (a nil func answers Success),
// write for the write.
type stubDevice struct {
	begin, commit, rollback func() (atomicResponse, error)
	writes                  func(ctx context.Context) (*client.WriteStatus, error)

	mu    sync.Mutex
	steps []string
}

func (d *stubDevice) request(_ context.Context, requestType string, _ []datatype.AttributeID, _ time.Duration) (atomicResponse, error) {
	d.mu.Lock()
	d.steps = append(d.steps, requestType)
	d.mu.Unlock()
	f := map[string]func() (atomicResponse, error){atomicBeginWrite: d.begin, atomicCommitWrite: d.commit, atomicRollbackWrite: d.rollback}[requestType]
	if f == nil {
		return atomicResponse{status: contract.StatusSuccess}, nil
	}
	return f()
}

func (d *stubDevice) write(ctx context.Context, _ *datatype.DataVersion) (*client.WriteStatus, error) {
	d.mu.Lock()
	d.steps = append(d.steps, "Write")
	d.mu.Unlock()
	if d.writes == nil {
		return nil, nil
	}
	return d.writes(ctx)
}

func (d *stubDevice) sent() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.steps)
}

func answered(status contract.Status) func() (atomicResponse, error) {
	return func() (atomicResponse, error) { return atomicResponse{status: status}, nil }
}

func granted(timeout time.Duration) func() (atomicResponse, error) {
	return func() (atomicResponse, error) {
		return atomicResponse{status: contract.StatusSuccess, timeout: &timeout}, nil
	}
}

func lost() (atomicResponse, error) { return atomicResponse{}, errors.New("no answer") }

// presetsWrite is a write of the Thermostat's Presets on endpoint 1 with
// the atomic timeout.
func presetsWrite(t *testing.T, timeout time.Duration) *atomicWrite {
	t.Helper()
	cl := schema.ClusterByID(513)
	if cl == nil || cl.Attribute(80) == nil {
		t.Fatal("no Thermostat.Presets in the model")
	}
	return &atomicWrite{endpoint: 1, cluster: 513, attribute: 80, cl: cl, attr: cl.Attribute(80), value: json.RawMessage(`[]`), timeout: timeout}
}

// TestAtomicHandshakeHolds runs the handshake against a stub device and checks
// the cluster's lock after it — matterjs-server's #atomicWrite
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:2025-2151
// at 8ceddf9a): held for the device's timeout while the device's side can
// still be open, free at once otherwise.
func TestAtomicHandshakeHolds(t *testing.T) {
	const short = 150 * time.Millisecond
	key := atomicKey{node: 7, cluster: 513}
	cases := []struct {
		name   string
		dev    *stubDevice
		status int // the answer's status; -1 an error
		hold   bool
		steps  []string
	}{
		{"committed", &stubDevice{}, 0, false, []string{"BeginWrite", "Write", "CommitWrite"}},
		{"no answer to the BeginWrite", &stubDevice{begin: lost}, -1, true, []string{"BeginWrite"}},
		{"BeginWrite never sent", &stubDevice{begin: func() (atomicResponse, error) { return atomicResponse{}, client.ErrNotCommissioned }}, -1, false, []string{"BeginWrite"}},
		{"BeginWrite to an unreachable peer", &stubDevice{begin: func() (atomicResponse, error) {
			return atomicResponse{}, fmt.Errorf("invoke: %w", &client.PeerUnreachableError{TimeOffline: 90 * time.Second})
		}}, -1, false, []string{"BeginWrite"}},
		{"BeginWrite refused by status", &stubDevice{begin: func() (atomicResponse, error) {
			return atomicResponse{}, &client.StatusError{Status: contract.StatusBusy}
		}}, int(contract.StatusBusy), false, []string{"BeginWrite"}},
		{"BeginWrite answered a failure", &stubDevice{begin: answered(contract.StatusInvalidInState)}, int(contract.StatusInvalidInState), false, []string{"BeginWrite"}},
		{"write refused, rolled back", &stubDevice{writes: func(context.Context) (*client.WriteStatus, error) {
			return &client.WriteStatus{Status: contract.StatusConstraintError}, nil
		}}, int(contract.StatusConstraintError), false, []string{"BeginWrite", "Write", "RollbackWrite"}},
		{"write refused, rollback refused", &stubDevice{rollback: answered(contract.StatusFailure), writes: func(context.Context) (*client.WriteStatus, error) {
			return &client.WriteStatus{Status: contract.StatusConstraintError}, nil
		}}, int(contract.StatusConstraintError), true, []string{"BeginWrite", "Write", "RollbackWrite"}},
		{"write lost, rollback in no state", &stubDevice{rollback: answered(contract.StatusInvalidInState), writes: func(context.Context) (*client.WriteStatus, error) {
			return nil, errors.New("no answer")
		}}, -1, false, []string{"BeginWrite", "Write", "RollbackWrite"}},
		{"write lost, rollback lost", &stubDevice{rollback: lost, writes: func(context.Context) (*client.WriteStatus, error) {
			return nil, errors.New("no answer")
		}}, -1, true, []string{"BeginWrite", "Write", "RollbackWrite"}},
		{"no answer to the CommitWrite", &stubDevice{commit: lost}, -1, true, []string{"BeginWrite", "Write", "CommitWrite"}},
		{"CommitWrite refused by status", &stubDevice{commit: func() (atomicResponse, error) {
			return atomicResponse{}, &client.StatusError{Status: contract.StatusBusy}
		}}, int(contract.StatusBusy), false, []string{"BeginWrite", "Write", "CommitWrite"}},
		{"CommitWrite answered a failure", &stubDevice{commit: func() (atomicResponse, error) {
			return atomicResponse{status: contract.StatusFailure, attributes: []atomicAttributeStatus{{80, contract.StatusConstraintError}}}, nil
		}}, int(contract.StatusConstraintError), false, []string{"BeginWrite", "Write", "CommitWrite"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var l atomicLocks
			res, perr := l.write(context.Background(), slog.New(slog.DiscardHandler), key, presetsWrite(t, short), tc.dev)
			switch {
			case tc.status < 0 && perr == nil:
				t.Fatalf("answer %+v, want an error", res)
			case tc.status >= 0 && (perr != nil || len(res) != 1 || res[0].Status != tc.status):
				t.Fatalf("answer %+v %v, want status %d", res, perr, tc.status)
			}
			if got := tc.dev.sent(); !slices.Equal(got, tc.steps) {
				t.Errorf("steps %v, want %v", got, tc.steps)
			}
			one := datatype.EndpointNumber(1)
			busy := l.busy(key, &one, nil) != nil
			if busy != tc.hold {
				t.Fatalf("busy %v after the handshake, want %v", busy, tc.hold)
			}
			if !tc.hold {
				return
			}
			res, _ = l.write(context.Background(), slog.New(slog.DiscardHandler), key, presetsWrite(t, short), &stubDevice{})
			if len(res) != 1 || res[0].Status != int(contract.StatusBusy) {
				t.Fatalf("a write during the hold: %+v", res)
			}
			deadline := time.Now().Add(5 * time.Second)
			for l.busy(key, &one, nil) != nil {
				if time.Now().After(deadline) {
					t.Fatal("the hold never ended")
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

// TestAtomicHoldRemainingTime holds for what remains of the timeout the
// BeginWrite granted, counted from its answer, a granted 0 included
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:2102-2104
// at 8ceddf9a).
func TestAtomicHoldRemainingTime(t *testing.T) {
	for _, grant := range []time.Duration{0, 400 * time.Millisecond} {
		h := atomicHandshake{
			log: slog.New(slog.DiscardHandler), w: presetsWrite(t, time.Hour), deviceTimeout: time.Hour,
			dev: &stubDevice{begin: granted(grant), commit: lost, writes: func(context.Context) (*client.WriteStatus, error) {
				time.Sleep(100 * time.Millisecond)
				return nil, nil
			}},
		}
		if _, perr := h.run(context.Background()); perr == nil {
			t.Fatal("a lost CommitWrite answered")
		}
		if h.deviceTimeout != grant {
			t.Errorf("device timeout %v, want the granted %v", h.deviceTimeout, grant)
		}
		if h.hold <= 0 || h.hold > max(grant-100*time.Millisecond, time.Nanosecond) {
			t.Errorf("grant %v: hold %v, want what remains after the write", grant, h.hold)
		}
	}
}

// TestAtomicCancelledBeforeBegin sends nothing for a client gone before
// the BeginWrite and holds nothing; a client gone after it does not stop
// the handshake, whose later steps run on a context of their own bounded
// by the device's timeout.
func TestAtomicCancelledBeforeBegin(t *testing.T) {
	var l atomicLocks
	key := atomicKey{node: 7, cluster: 513}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dev := &stubDevice{}
	if _, perr := l.write(ctx, slog.New(slog.DiscardHandler), key, presetsWrite(t, time.Second), dev); perr == nil {
		t.Fatal("a cancelled request answered")
	}
	one := datatype.EndpointNumber(1)
	if len(dev.sent()) != 0 || l.busy(key, &one, nil) != nil {
		t.Fatalf("sent %v, busy %v", dev.sent(), l.busy(key, &one, nil))
	}

	ctx, cancel = context.WithCancel(context.Background())
	var deadline time.Time
	dev = &stubDevice{
		begin: func() (atomicResponse, error) { cancel(); return granted(time.Second)() },
		writes: func(ctx context.Context) (*client.WriteStatus, error) {
			if ctx.Err() != nil {
				t.Error("the write runs on the cancelled context")
			}
			deadline, _ = ctx.Deadline()
			return nil, nil
		},
	}
	res, perr := l.write(ctx, slog.New(slog.DiscardHandler), key, presetsWrite(t, time.Second), dev)
	if perr != nil || res[0].Status != 0 || !slices.Equal(dev.sent(), []string{"BeginWrite", "Write", "CommitWrite"}) {
		t.Fatalf("%+v %v %v", res, perr, dev.sent())
	}
	if left := time.Until(deadline); deadline.IsZero() || left > time.Second+atomicStepMargin {
		t.Errorf("the write's deadline is %v away, want at most the timeout plus the margin", left)
	}
}

// TestAtomicPanicReleases frees the lock when the handshake panics.
func TestAtomicPanicReleases(t *testing.T) {
	var l atomicLocks
	key := atomicKey{node: 7, cluster: 513}
	dev := &stubDevice{writes: func(context.Context) (*client.WriteStatus, error) { panic("stub") }}
	func() {
		defer func() { _ = recover() }()
		_, _ = l.write(context.Background(), slog.New(slog.DiscardHandler), key, presetsWrite(t, time.Second), dev)
	}()
	one := datatype.EndpointNumber(1)
	if l.busy(key, &one, nil) != nil {
		t.Fatal("a panic kept the lock")
	}
}

// TestWriteFailure keeps an error beside statuses that all succeeded.
func TestWriteFailure(t *testing.T) {
	ok := client.WriteStatuses{{Status: contract.StatusSuccess}}
	if f, err := writeFailure(ok, nil); f != nil || err != nil {
		t.Errorf("success: %+v %v", f, err)
	}
	lostErr := errors.New("no answer")
	if f, err := writeFailure(ok, lostErr); f != nil || !errors.Is(err, lostErr) {
		t.Errorf("an error beside success: %+v %v", f, err)
	}
	if f, err := writeFailure(nil, &client.StatusError{Status: contract.StatusBusy}); err != nil || f == nil || f.Status != contract.StatusBusy {
		t.Errorf("a status error: %+v %v", f, err)
	}
	bad := client.WriteStatuses{{Status: contract.StatusSuccess}, {Status: contract.StatusConstraintError}}
	if f, err := writeFailure(bad, lostErr); err != nil || f == nil || f.Status != contract.StatusConstraintError {
		t.Errorf("a failing status: %+v %v", f, err)
	}
}

// TestParseAtomicResponse refuses an AtomicResponse whose members do not
// read as their types, entries included, and takes a granted 0.
func TestParseAtomicResponse(t *testing.T) {
	cl := schema.ClusterByID(513)
	var resp *schema.Command
	for i := range cl.Commands {
		if c := &cl.Commands[i]; !c.Request && c.Name == "AtomicResponse" {
			resp = c
		}
	}
	if resp == nil {
		t.Fatal("no AtomicResponse in the model")
	}
	got, err := parseAtomicResponse([]byte(`{"0":0,"1":[{"0":80,"1":0}],"2":0}`), resp)
	if err != nil || got.status != 0 || len(got.attributes) != 1 || got.attributes[0].attribute != 80 || got.timeout == nil || *got.timeout != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := parseAtomicResponse([]byte(`{"0":0,"1":[]}`), resp); err != nil || got.timeout != nil {
		t.Fatalf("without a timeout: %+v %v", got, err)
	}
	for _, bad := range []string{
		`{"0":"0","1":[]}`,
		`{"0":0}`,
		`{"0":0,"1":[{"0":"80","1":0}]}`,
		`{"0":0,"1":[{"1":0}]}`,
		`{"0":0,"1":[{"0":80,"1":256}]}`,
		`{"0":0,"1":[],"2":"5"}`,
		`[]`,
	} {
		if _, err := parseAtomicResponse([]byte(bad), resp); !errors.Is(err, errNoAtomicResponse) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

// TestUintArg takes integers within the bit size, written as integers or
// integral floats, and refuses strings, fractions and overflows.
func TestUintArg(t *testing.T) {
	for raw, want := range map[string]uint64{`5`: 5, `5e3`: 5000, `65535`: 65535, `5.0`: 5} {
		if v, ok := uintArg(json.RawMessage(raw), 16); !ok || v != want {
			t.Errorf("%s: %d %v", raw, v, ok)
		}
	}
	for _, raw := range []string{`"5"`, ` "5"`, `5.5`, `-1`, `65536`, `1e300`, `null`, ``, `true`} {
		if v, ok := uintArg(json.RawMessage(raw), 16); ok {
			t.Errorf("%s: %d taken", raw, v)
		}
	}
}
