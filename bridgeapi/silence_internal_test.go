// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"thingfabric.dev/go-fabric-server/protocol"
)

// sink is a socket that takes every frame.
type sink struct{ frames chan string }

func (k sink) Write(_ context.Context, b []byte) error { k.frames <- string(b); return nil }
func (k sink) Ping(context.Context) error              { return nil }
func (k sink) Abort(string)                            {}

// listening gives s a client that listens; its frames arrive on the channel.
func listening(t *testing.T, s *Server) sink {
	t.Helper()
	k := sink{frames: make(chan string, 256)}
	c := &bconn{s: s, id: "test", send: protocol.NewConn(t.Context(), k, protocol.ConnOptions{}), listening: true}
	s.conn = c
	t.Cleanup(c.send.Close)
	return k
}

// ask runs one command event of device through await and returns how long the
// controller waited.
func ask(t *testing.T, s *Server, device string) (time.Duration, error) {
	t.Helper()
	start := time.Now()
	p := &pending{device: device, cluster: "OnOff", what: "command", element: "Toggle", done: make(chan outcome, 1)}
	_, err := s.await(t.Context(), p, "command", map[string]any{"device": device})
	return time.Since(start), err
}

// commandEvents drains the frames sent and returns the devices asked for.
func commandEvents(t *testing.T, k sink) []string {
	t.Helper()
	synctest.Wait()
	var out []string
	for {
		select {
		case f := <-k.frames:
			var ev struct {
				Event string `json:"event"`
				Data  struct {
					Device string `json:"device"`
				} `json:"data"`
			}
			if err := json.Unmarshal([]byte(f), &ev); err != nil {
				t.Fatal(err)
			}
			if ev.Event == "command" {
				out = append(out, ev.Data.Device)
			}
		default:
			return out
		}
	}
}

// TestSilentClientIsNotAskedAgainAtOnce: after a missed deadline the events
// behind it are answered at once — the device's own, and every device's after
// a second one in a row — so a session's queued commands are not handed on long
// after they arrived. A result, or the end of the pause, asks again.
func TestSilentClientIsNotAskedAgainAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Options{Surface: matter16})
		k := listening(t, s)
		deadline := s.opts.ResultTimeout
		start := time.Now()
		// One session's commands, one after the other.
		for i := range 20 {
			took, err := ask(t, s, fmt.Sprintf("d%d", i%4))
			if !errors.Is(err, errTimeout) {
				t.Fatalf("command %d: %v", i, err)
			}
			if i >= silentAfter && took != 0 {
				t.Fatalf("command %d waited %s", i, took)
			}
		}
		if took := time.Since(start); took != silentAfter*deadline {
			t.Fatalf("the queue took %s, want %s", took, silentAfter*deadline)
		}
		if got := commandEvents(t, k); len(got) != silentAfter {
			t.Fatalf("asked for %v, want %d events", got, silentAfter)
		}
		// Past the pause the client is asked again, and its result ends the
		// silence for every device.
		time.Sleep(deadline)
		done := make(chan error, 1)
		go func() { _, err := ask(t, s, "d3"); done <- err }()
		if got := commandEvents(t, k); len(got) != 1 {
			t.Fatalf("asked for %v after the pause", got)
		}
		if err := result(s, fmt.Sprintf(`{"correlation":%d,"ok":true}`, s.seq.Load())); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

// TestOneSilentDeviceLeavesTheOthers: a device whose events go unanswered
// pauses alone while the client answers for others, or has not been asked.
func TestOneSilentDeviceLeavesTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Options{Surface: matter16})
		k := listening(t, s)
		for round := range 3 {
			if took, _ := ask(t, s, "dead"); took != s.opts.ResultTimeout {
				t.Fatalf("round %d: the dead device waited %s", round, took)
			}
			if took, err := ask(t, s, "dead"); took != 0 || !errors.Is(err, errTimeout) {
				t.Fatalf("round %d: asked again after %s: %v", round, took, err)
			}
			done := make(chan error, 1)
			go func() { _, err := ask(t, s, "alive"); done <- err }()
			if got := strings.Join(commandEvents(t, k), " "); got != "dead alive" {
				t.Fatalf("round %d: asked for %q", round, got)
			}
			if err := result(s, fmt.Sprintf(`{"correlation":%d,"ok":true}`, s.seq.Load())); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			time.Sleep(s.opts.ResultTimeout)
		}
	})
}
