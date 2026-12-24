// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package client

import "testing"

// TestBridgeURL: the node's key is one path segment of the URL's path,
// whatever the URL's query or trailing slash.
func TestBridgeURL(t *testing.T) {
	for _, c := range []struct{ url, node, dial, path string }{
		{"ws://h/bridge", "", "ws://h/bridge", "/bridge"},
		{"ws://h/bridge", "n1", "ws://h/bridge/n1", "/bridge/n1"},
		{"ws://h/bridge/", "n1", "ws://h/bridge/n1", "/bridge/n1"},
		{"ws://h/bridge?token=x", "n1", "ws://h/bridge/n1?token=x", "/bridge/n1"},
		{"ws://h/bridge", "a b/c", "ws://h/bridge/a%20b%2Fc", "/bridge/a%20b%2Fc"},
		{"unix:/run/s.sock", "n1", "unix:/run/s.sock", "/bridge/n1"},
	} {
		dial, path, err := bridgeURL(c.url, c.node)
		if err != nil || dial != c.dial || path != c.path {
			t.Errorf("%s + %q: %s %s %v, want %s %s", c.url, c.node, dial, path, err, c.dial, c.path)
		}
	}
}
