// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wpdef "thingfabric.dev/go-fabric/cluster/spec/webrtctransportprovider"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/camera"

	"thingfabric.dev/go-fabric-server/protocol"
)

func candidates(n int) []wpdef.ICECandidateStruct {
	out := make([]wpdef.ICECandidateStruct, n)
	for i := range out {
		out[i].Candidate = "c"
	}
	return out
}

func noReady() {}

// waitQueued waits until st holds n queued candidates.
func waitQueued(t *testing.T, c *wsConn, st *pendingStart, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c.cam.mu.Lock()
		q := st.queued
		c.cam.mu.Unlock()
		if q == n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("not %d queued", n)
}

// TestQueuedCandidatesLimit: at most 64 candidates wait for one start
// (packages/ws-controller/src/server/startingSessionSignalling.ts:14-15,
// :165-170).
func TestQueuedCandidatesLimit(t *testing.T) {
	c := &wsConn{}
	if perr := c.candidatesByKey(context.Background(), 1, 1, "k", candidates(1), noReady); perr == nil || perr.ErrorCode != protocol.InvalidArguments {
		t.Fatalf("a key without a start or a session: %v", perr)
	}
	st := c.beginStart(1, 1, "k")
	if perr := c.candidatesByKey(context.Background(), 1, 1, "k", candidates(65), noReady); perr == nil || !strings.Contains(perr.Details, "at most 64") {
		t.Fatalf("65 at once: %v", perr)
	}
	done := make(chan *protocol.Error, 1)
	go func() { done <- c.candidatesByKey(context.Background(), 1, 1, "k", candidates(40), noReady) }()
	waitQueued(t, c, st, 40)
	if perr := c.candidatesByKey(context.Background(), 1, 1, "k", candidates(25), noReady); perr == nil || !strings.Contains(perr.Details, "at most 64") {
		t.Fatalf("40 + 25: %v", perr)
	}
	// The start fails: the queued command is error 8, the start is gone.
	c.startAnswered(context.Background(), st, nil)
	if perr := <-done; perr == nil || perr.ErrorCode != protocol.InvalidArguments || !strings.Contains(perr.Details, "names no session") {
		t.Fatalf("candidates of a failed start: %v", perr)
	}
	c.cam.mu.Lock()
	left := len(c.cam.starts)
	c.cam.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d starts left", left)
	}
}

// TestQueuedCandidatesCancelled: a command waiting for its start answers
// when its request's context ends.
func TestQueuedCandidatesCancelled(t *testing.T) {
	c := &wsConn{}
	c.beginStart(1, 1, "k")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *protocol.Error, 1)
	readied := make(chan struct{})
	go func() {
		var once sync.Once // ready is idempotent, as call.ready is
		done <- c.candidatesByKey(ctx, 1, 1, "k", candidates(1), func() { once.Do(func() { close(readied) }) })
	}()
	<-readied
	cancel()
	if perr := <-done; perr == nil {
		t.Fatal("a cancelled wait answered nil")
	}
}

// TestEndHeldByID: an end that arrives while starts are unanswered is
// held on the start whose StartStream returned its id, not on the newest
// start of the node and endpoint.
func TestEndHeldByID(t *testing.T) {
	c := &wsConn{}
	a := c.beginStart(1, 1, "")
	b := c.beginStart(1, 1, "")
	c.startReturned(a, 3)
	c.sessionEnded(camera.SessionEnd{NodeID: 1, Endpoint: 1, SessionID: 3, Cause: camera.EndPeer})
	if len(a.held) != 1 || len(b.held) != 0 {
		t.Fatalf("held on a %d, on b %d", len(a.held), len(b.held))
	}
	// An end no returned start names waits on the newest running one,
	// whose start it fails; it is dropped at the response.
	c.sessionEnded(camera.SessionEnd{NodeID: 1, Endpoint: 1, SessionID: 9, Cause: camera.EndPeer})
	if len(b.held) != 1 {
		t.Fatalf("held on b %d", len(b.held))
	}
	c.startAnswered(context.Background(), b, nil)
	c.cam.mu.Lock()
	defer c.cam.mu.Unlock()
	if len(c.cam.sessions) != 0 || len(c.cam.starts) != 1 {
		t.Fatalf("sessions %d starts %d", len(c.cam.sessions), len(c.cam.starts))
	}
}

// TestSignalRefusedIsNoEvent: the requestor's refusal of a command for a
// session it does not hold (controller.CameraSignalRefused, go-fabric v0.19.1)
// reaches no connection — matterjs-server forwards the requestor's offer,
// answer, iceCandidates and end alone
// (packages/ws-controller/src/controller/WebRtcCallbackBridge.ts:51-122 at
// 8e5c5ea4). The opted-in connection records its frames: the refusal queues
// none, and the end signal sent after it queues one, so the absence is not
// that of a dead send path.
func TestSignalRefusedIsNoEvent(t *testing.T) {
	sock := &recordSocket{}
	send := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{})
	defer send.Close()
	c := &wsConn{id: "c", send: send}
	c.cam.webrtc.Store(true)
	s := &Server{camConns: map[string]*wsConn{"c": c}}
	frames := func() []string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := send.Flush(ctx); err != nil {
			t.Fatal(err)
		}
		sock.mu.Lock()
		defer sock.mu.Unlock()
		return slices.Clone(sock.frames)
	}
	s.cameraSignal(t.Context(), controller.CameraSignal{Kind: controller.CameraSignalRefused})
	if f := frames(); len(f) != 0 {
		t.Fatalf("the refusal reached the connection: %q", f)
	}
	s.cameraSignal(t.Context(), controller.CameraSignal{Kind: controller.CameraSignalEnd})
	if f := frames(); len(f) != 1 || !strings.Contains(f[0], `"webrtc_callback"`) {
		t.Fatalf("the end signal: %q", f)
	}
}

// blockedSocket writes nothing until the connection ends.
type blockedSocket struct{ aborted chan string }

func (b *blockedSocket) Write(ctx context.Context, _ []byte) error { <-ctx.Done(); return ctx.Err() }

func (b *blockedSocket) Ping(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
func (b *blockedSocket) Abort(reason string)            { b.aborted <- reason }

// TestUnownedSignalsDropped: the signals of a session nobody owns do not end a
// connection that is behind, however many come; past the ceiling they are
// dropped.
func TestUnownedSignalsDropped(t *testing.T) {
	sock := &blockedSocket{aborted: make(chan string, 1)}
	send := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{})
	defer send.Close()
	c := &wsConn{id: "c", send: send}
	c.cam.webrtc.Store(true)
	s := &Server{camConns: map[string]*wsConn{"c": c}}
	for range 500 {
		s.cameraSignal(t.Context(), controller.CameraSignal{Kind: controller.CameraSignalAnswer, SDP: strings.Repeat("a", 60_000)})
	}
	if reason := send.Terminated(); reason != "" {
		t.Fatalf("the connection ended: %s", reason)
	}
}

// TestInSessionOrder: a command whose context ends while it waits sends
// nothing and does not let the one after it pass the one before; a failed one
// does not fail the next; nothing is kept when all are done.
func TestInSessionOrder(t *testing.T) {
	t.Parallel()
	s := &Server{iceSends: map[sessionAt]chan struct{}{}}
	k := sessionAt{node: 1, endpoint: 2, id: 3}
	gate, sending := make(chan struct{}), make(chan struct{})
	refused := protocol.Errorf(protocol.UnknownError, "refused")
	first := make(chan *protocol.Error, 1)
	go func() {
		first <- s.inSessionOrder(t.Context(), k, noReady, func() *protocol.Error {
			close(sending)
			<-gate
			return refused
		})
	}()
	<-sending

	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if perr := s.inSessionOrder(gone, k, noReady, func() *protocol.Error { t.Error("a cancelled command sent"); return nil }); perr == nil {
		t.Error("a cancelled command answered success")
	}

	queued, last := make(chan struct{}), make(chan *protocol.Error, 1)
	var sent atomic.Bool
	go func() {
		last <- s.inSessionOrder(t.Context(), k, func() { close(queued) }, func() *protocol.Error { sent.Store(true); return nil })
	}()
	<-queued
	// Another session is not held.
	if perr := s.inSessionOrder(t.Context(), sessionAt{node: 1, endpoint: 2, id: 4}, noReady, func() *protocol.Error { return nil }); perr != nil {
		t.Error(perr)
	}
	time.Sleep(50 * time.Millisecond)
	if sent.Load() {
		t.Error("the last command passed the first")
	}
	close(gate)
	if perr := <-first; perr != refused {
		t.Errorf("the first answered %v", perr)
	}
	if perr := <-last; perr != nil {
		t.Errorf("the last answered %v", perr)
	}
	s.iceMu.Lock()
	defer s.iceMu.Unlock()
	if len(s.iceSends) != 0 {
		t.Errorf("%d sessions kept", len(s.iceSends))
	}
}
