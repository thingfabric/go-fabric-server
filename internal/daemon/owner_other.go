// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

//go:build !unix

package daemon

import "io/fs"

// fileOwner is the user id owning a file; ok false where the platform
// does not say, as here.
func fileOwner(fs.FileInfo) (uid int, ok bool) { return 0, false }
