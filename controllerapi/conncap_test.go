// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
)

// TestConnectionCap: /ws serves at most Options.MaxConnections clients at
// once; one more is refused with 503 before the upgrade, naming the cap,
// and a slot freed by a client that leaves is served again.
func TestConnectionCap(t *testing.T) {
	e := newEnv(t, envOptions{server: controllerapi.Options{MaxConnections: 1}})
	ws, resp, err := websocket.Dial(e.ctx, e.url, nil)
	if err == nil {
		_ = ws.CloseNow()
		t.Fatal("a second client is served beyond the cap")
	}
	if resp == nil {
		t.Fatalf("a second client: %v, no response", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("a second client: %v, status %d", err, resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "at most 1") {
		t.Fatalf("the refusal does not name the cap: %q", body)
	}
	_ = e.client.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c, err := fsclient.Dial(e.ctx, e.url, fsclient.Options{})
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the freed slot is not served: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
