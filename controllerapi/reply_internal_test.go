// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-server/protocol"
)

// recordSocket is a protocol.Socket that keeps what it writes.
type recordSocket struct {
	mu     sync.Mutex
	frames []string
}

func (r *recordSocket) Write(_ context.Context, frame []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.frames = append(r.frames, string(frame))
	return nil
}
func (r *recordSocket) Ping(context.Context) error { return nil }
func (r *recordSocket) Abort(string)               {}

// TestReplyFallbackKeepsMessageID: a response that does not encode is replaced
// by an error frame under the request's message_id, so the caller's call
// resolves; an error answer carries the request's id as in matterjs-server
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:1150-1153
// at 8ceddf9a).
func TestReplyFallbackKeepsMessageID(t *testing.T) {
	sock := &recordSocket{}
	send := protocol.NewConn(t.Context(), sock, protocol.ConnOptions{})
	defer send.Close()
	c := &wsConn{send: send, s: &Server{log: slog.New(slog.DiscardHandler)}}
	c.reply(protocol.StringID("m-1"), protocol.Result{Result: func() {}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := send.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	sock.mu.Lock()
	defer sock.mu.Unlock()
	if len(sock.frames) != 1 || !strings.Contains(sock.frames[0], `"message_id":"m-1"`) || !strings.Contains(sock.frames[0], `"error_code":0`) {
		t.Fatalf("frames %q", sock.frames)
	}
}
