// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

//go:build windows

package protocol

import (
	"errors"
	"syscall"
)

// wsaeconnrefused is Winsock's WSAECONNREFUSED: a dial to an AF_UNIX
// socket file nothing listens on fails with it, not with
// syscall.ECONNREFUSED (an invented value on Windows).
const wsaeconnrefused = syscall.Errno(10061)

// connRefused reports whether a dial was refused: nothing listens there.
func connRefused(err error) bool {
	return errors.Is(err, wsaeconnrefused) || errors.Is(err, syscall.ECONNREFUSED)
}

// privateDir is the check of the default socket's directory: Windows has
// no mode bits to read (see the daemon's readSealKey); $XDG_RUNTIME_DIR
// is the operator's there.
func privateDir(string) error { return nil }
