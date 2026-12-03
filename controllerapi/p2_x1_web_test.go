// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi_test

import (
	"net/http"
	"testing"

	"github.com/coder/websocket"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
)

// TestP2X1BrowserOrigin (held): on a tokenless listener a browser page
// of another origin — a site, the "null" origin of a sandboxed frame or a
// file, Home Assistant's own frontend on another port of the same host —
// is refused at the upgrade (coder/websocket's origin rule: Origin host
// equal to Host, ws:accept.go); a client without Origin (the python
// client) passes.
func TestP2X1BrowserOrigin(t *testing.T) {
	e := newEnv(t, envOptions{noDial: true})
	for _, origin := range []string{"http://evil.example", "null", "http://localhost:8123", "http://127.0.0.1:8123", "https://homeassistant.local:8123", "file://"} {
		ws, resp, err := websocket.Dial(e.ctx, e.url, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}}})
		if err == nil {
			_ = ws.CloseNow()
			t.Errorf("Origin %q: upgraded", origin)
			continue
		}
		if resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Errorf("Origin %q: %v (%v), want 403", origin, err, resp)
		}
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	c, err := fsclient.Dial(e.ctx, e.url, fsclient.Options{})
	if err != nil {
		t.Fatalf("a client without Origin: %v", err)
	}
	_ = c.Close()
}

// TestP2X1UnauthenticatedTakesNoSlot (held): on a token listener an
// unauthenticated peer is answered 401 before /ws's connection cap, so
// it cannot hold the slots Home Assistant needs; the token's client is
// served, and the cap still holds for it.
func TestP2X1UnauthenticatedTakesNoSlot(t *testing.T) {
	const token = "tok"
	e := newEnv(t, envOptions{noDial: true, token: token, server: controllerapi.Options{MaxConnections: 1}})
	var held []*websocket.Conn
	for range 20 {
		ws, resp, err := websocket.Dial(e.ctx, e.url, nil)
		if err == nil {
			held = append(held, ws)
			continue
		}
		if resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauthenticated: %v (%v), want 401", err, resp)
		}
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	for _, ws := range held {
		_ = ws.CloseNow()
	}
	if len(held) > 0 {
		t.Fatalf("%d unauthenticated upgrades", len(held))
	}
	c, err := fsclient.Dial(e.ctx, e.url, fsclient.Options{Token: token})
	if err != nil {
		t.Fatalf("the token's client after 20 refusals: %v", err)
	}
	defer c.Close()
	ws, resp, err := websocket.Dial(e.ctx, e.url+"?token="+token, nil)
	if err == nil {
		_ = ws.CloseNow()
		t.Fatal("a second client beyond the cap")
	}
	if resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("a second client: %v, want 503", err)
	}
	_ = resp.Body.Close()
}
