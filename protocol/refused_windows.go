// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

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
