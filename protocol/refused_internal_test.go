// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol

import (
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"
)

// TestConnRefused: a refused dial, wrapped as net.Dial wraps it, counts
// as refused; another error does not.
func TestConnRefused(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "unix", Err: fmt.Errorf("connect: %w", syscall.ECONNREFUSED)}
	if !connRefused(refused) {
		t.Fatal("ECONNREFUSED is not refused")
	}
	if connRefused(errors.New("permission denied")) {
		t.Fatal("another error counts as refused")
	}
}
