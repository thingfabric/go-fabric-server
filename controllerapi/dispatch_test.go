// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"log/slog"
	"strings"
	"sync"
	"testing"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
)

// lineLog records the length of the longest log line.
type lineLog struct {
	mu      sync.Mutex
	longest int
}

func (l *lineLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.longest = max(l.longest, len(p))
	return len(p), nil
}

// TestRefusedRequestLogBounded (the /ws half): a refused
// request's fabricserver.ws.error line cuts the command and the details,
// which quote the client's input ("Unknown command: <command>"), as on
// /bridge; a command of 1 MiB of control characters was a line of 8 MiB.
func TestRefusedRequestLogBounded(t *testing.T) {
	var sink lineLog
	e := newEnv(t, envOptions{server: controllerapi.Options{
		Logger: slog.New(slog.NewTextHandler(&sink, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}})
	c := e.dial(fsclient.Options{})
	if err := c.Call(e.ctx, strings.Repeat("\x01", 1<<20), nil, nil); err == nil {
		t.Fatal("an unknown command was answered")
	}
	sink.mu.Lock()
	longest := sink.longest
	sink.mu.Unlock()
	if longest > 4096 {
		t.Fatalf("one refused request of 1 MiB logged a line of %d bytes", longest)
	}
}
