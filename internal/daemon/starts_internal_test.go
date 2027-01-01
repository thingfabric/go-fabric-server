// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/ble/esphome"
)

// codeError is an error with an SQLite result code.
type codeError int

func (e codeError) Error() string { return fmt.Sprintf("sqlite (%d)", int(e)) }
func (e codeError) Code() int     { return int(e) }

// TestPassing: which reasons of a failed start are waited for.
func TestPassing(t *testing.T) {
	_, noInterface := net.InterfaceByName("no-such-if0")
	for _, c := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("unknown"), false},
		{fs.ErrPermission, false},
		{fs.ErrNotExist, false},
		{&os.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC}, true},
		{&os.PathError{Op: "write", Path: "x", Err: syscall.EROFS}, true},
		{&net.OpError{Op: "listen", Err: os.NewSyscallError("bind", syscall.EADDRINUSE)}, true},
		{&net.OpError{Op: "listen", Err: os.NewSyscallError("bind", syscall.EADDRNOTAVAIL)}, true},
		{&net.OpError{Op: "listen", Err: os.NewSyscallError("bind", syscall.EACCES)}, false},
		{&net.DNSError{Err: "no such host", Name: "proxy.local", IsNotFound: true}, true},
		{noInterface, true},
		{context.DeadlineExceeded, true},
		{codeError(5), true},
		{codeError(13 | 1<<8), true}, // an extended code of FULL
		{codeError(11), false},
		{codeError(26), false},
		{proxyError(fmt.Errorf("a: %w", esphome.ErrInvalidKey)), false},
		{proxyError(errors.New("a: no answer")), true},
	} {
		if got := passing(c.err); got != c.want {
			t.Errorf("passing(%v) = %v", c.err, got)
		}
		if c.err != nil && passing(fmt.Errorf("the part: %w", c.err)) != c.want {
			t.Errorf("wrapped %v: not %v", c.err, c.want)
		}
	}
	for _, c := range []struct {
		err  error
		want string
	}{{codeError(11), "restore it from a backup"}, {codeError(26), "restore it from a backup"}, {errors.New("x"), "correct what the error names"}} {
		if got := wayOut(c.err); !strings.Contains(got, c.want) || strings.Contains(strings.ToLower(got), "erase") {
			t.Errorf("wayOut(%v) = %q", c.err, got)
		}
	}
}

// TestRetryPause: the pause grows to a minute and is never the same for all.
func TestRetryPause(t *testing.T) {
	for n, most := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second, time.Minute, time.Minute} {
		for range 50 {
			if d := retryPause(n); d < most/2 || d >= most {
				t.Fatalf("pause %d: %v, want %v to %v", n, d, most/2, most)
			}
		}
	}
	s := newStarter(t.Context(), newPartLedger(discard()))
	for want := range 3 {
		if got := s.count("web"); got != want {
			t.Fatalf("retry %d counted as %d", want, got)
		}
	}
	s.tried["web"] = tries{n: 9, at: time.Now().Add(-2 * triedFor)}
	if got := s.count("web"); got != 0 {
		t.Fatalf("after a long time serving: %d", got)
	}
}

// TestStarter: a part is tried again until it serves or fails for good, a
// failure told while an attempt ends wins over that attempt's success, and a
// part that is gone is left alone.
func TestStarter(t *testing.T) {
	quickRetries(t)
	busy := passingError{errors.New("busy")}
	var out syncBuffer
	l := newPartLedger(slog.New(slog.NewTextHandler(&out, nil)))
	s := newStarter(t.Context(), l)

	var n atomic.Int32
	if err := s.start(partController, func(context.Context) error {
		if n.Add(1) < 4 {
			return busy
		}
		return nil
	}); err == nil {
		t.Fatal("the first attempt's error is lost")
	}
	eventually(t, "the part served", func() bool { return l.state(partController) == partServing })
	if got := strings.Count(out.String(), "fabricserver.part.retrying"); got != 1 || n.Load() != 4 {
		t.Fatalf("%d lines for %d attempts", got, n.Load())
	}

	n.Store(0)
	_ = s.start(partBackup, func(context.Context) error {
		if n.Add(1) == 1 {
			return busy
		}
		return errors.New("damaged")
	})
	eventually(t, "the part failed for good", func() bool { return l.state(partBackup) == partFailed })

	n.Store(0)
	var attempt func(context.Context) error
	attempt = func(context.Context) error {
		if n.Add(1) < 3 {
			s.settle(partPages, busy, attempt) // it came up and failed at once
		}
		return nil
	}
	_ = s.start(partPages, attempt)
	eventually(t, "the part that failed at once", func() bool { return n.Load() == 3 && l.state(partPages) == partServing })

	n.Store(0)
	_ = s.start("gone", func(context.Context) error { n.Add(1); return errPartGone })
	if err := s.stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	_ = s.start(partOTA, func(context.Context) error { n.Add(1); return busy })
	time.Sleep(60 * time.Millisecond)
	if n.Load() != 2 {
		t.Fatalf("%d attempts of a part that is gone and of one after the stop", n.Load())
	}
}

// TestLedgerHopeless: the daemon ends only when every half failed and none ever
// served.
func TestLedgerHopeless(t *testing.T) {
	hopeless := func(l *partLedger) bool {
		select {
		case <-l.hopeless:
			return true
		default:
			return false
		}
	}
	bad := errors.New("damaged")
	l := newPartLedger(discard())
	l.expect(partController, partBridge)
	l.set(partController, partFailed, bad)
	l.set(partBridge, partRetrying, bad)
	l.settle(nil)
	if hopeless(l) || l.lasting() != nil {
		t.Fatal("hopeless while a half is tried again")
	}
	l.set(partBridge, partFailed, bad)
	if !hopeless(l) || !errors.Is(l.lasting(), bad) {
		t.Fatal("not hopeless with both halves failed")
	}
	l = newPartLedger(discard())
	l.set(partBridge, partServing, nil)
	l.settle(nil)
	l.set(partBridge, partFailed, bad)
	if hopeless(l) {
		t.Fatal("hopeless although the half served: its pages say why it does not now")
	}
	l = newPartLedger(discard())
	l.set(partBluetooth, partFailed, bad)
	l.settle(nil)
	if hopeless(l) {
		t.Fatal("hopeless without a half")
	}
}

// TestDeletedNodeLeavesTheLedger: a node deleted while it is being started, or
// between two tries, is no missing part afterwards.
func TestDeletedNodeLeavesTheLedger(t *testing.T) {
	quickRetries(t)
	l := newPartLedger(discard())
	s := newStarter(t.Context(), l)
	id := nodePart("kitchen")
	in, out := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.start(id, func(context.Context) error { close(in); <-out; return passingError{errors.New("port in use")} })
	}()
	<-in
	s.end(id)
	close(out)
	<-done
	if m := l.missing(); len(m) != 0 {
		t.Fatalf("missing after the deletion: %+v", m)
	}
	// A new node of the same key is its own.
	if err := s.start(id, func(context.Context) error { return errors.New("damaged") }); err == nil || l.state(id) != partFailed {
		t.Fatalf("the next node of the key: %v, %s", err, l.state(id))
	}
	if err := s.stop(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// TestPagesStopBounded: a page's request in flight, a commissioning of minutes,
// does not take the time of the stops after it.
func TestPagesStopBounded(t *testing.T) {
	saved := halfShutdownBudget
	halfShutdownBudget = 50 * time.Millisecond
	t.Cleanup(func() { halfShutdownBudget = saved })
	in, cut := make(chan struct{}), make(chan struct{})
	addr := freeTCP(t)
	p := &pages{
		web: addr, limits: webLimits(Config{}), starts: newStarter(t.Context(), newPartLedger(discard())), log: discard(),
		build: func(<-chan struct{}) (http.Handler, error) {
			return http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { close(in); <-r.Context().Done(); close(cut) }), nil
		},
	}
	if err := p.open(t.Context()); err != nil {
		t.Fatal(err)
	}
	go func() {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/", http.NoBody)
		if res, err := http.DefaultClient.Do(req); err == nil {
			_ = res.Body.Close()
		}
	}()
	<-in
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := p.stop(ctx); err != nil || ctx.Err() != nil {
		t.Fatalf("the stop: %v, its budget after it: %v", err, ctx.Err())
	}
	select {
	case <-cut:
	case <-ctx.Done():
		t.Fatal("the request goes on after the stop")
	}
}

// TestRegistryReadAgain: a read of nodes.json that fails for a passing reason is
// made again; one that lasts is not.
func TestRegistryReadAgain(t *testing.T) {
	quickRetries(t)
	saved := registryRead
	t.Cleanup(func() { registryRead = saved })
	for fail, want := range map[error]int{syscall.EMFILE: 3, syscall.EACCES: 1} {
		n := 0
		registryRead = func(string) ([]byte, error) {
			n++
			if n < 3 {
				return nil, fail
			}
			return []byte(`{}`), nil
		}
		if _, err := registryBytes("nodes.json"); n != want || (err == nil) != (want == 3) {
			t.Errorf("%v: %d reads, %v", fail, n, err)
		}
	}
}
