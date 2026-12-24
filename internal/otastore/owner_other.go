// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

//go:build !unix

package otastore

import "io/fs"

// fileOwner is the user id owning a file; ok false where the platform
// does not say, as here.
func fileOwner(fs.FileInfo) (uid int, ok bool) { return 0, false }

// isUnsupported reports a directory sync the platform does not offer:
// every failure, as a directory cannot be synced here.
func isUnsupported(error) bool { return true }
