// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

//go:build !windows

package protocol

import (
	"errors"
	"syscall"
)

// connRefused reports whether a dial was refused: nothing listens there.
func connRefused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }
