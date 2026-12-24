// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

//go:build windows

package protocol

import (
	"net"
	"testing"
)

// TestConnRefusedWinsock: Winsock's WSAECONNREFUSED counts as refused, so
// a stale socket file is replaced on Windows too.
func TestConnRefusedWinsock(t *testing.T) {
	if !connRefused(&net.OpError{Op: "dial", Net: "unix", Err: wsaeconnrefused}) {
		t.Fatal("WSAECONNREFUSED is not refused")
	}
}
