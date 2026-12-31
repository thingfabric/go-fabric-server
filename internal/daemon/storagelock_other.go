// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package daemon

import "os"

// lockFD locks nothing here: go-fabric's lock of each store refuses a second
// daemon at the store's open.
func lockFD(*os.File) (held bool, err error) { return false, nil }
