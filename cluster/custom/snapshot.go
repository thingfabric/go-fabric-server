// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package custom //nolint:revive // the package comment is in custom_gen.go

import (
	_ "embed"
	"slices"
)

//go:embed custom.json
var snapshot []byte

// SnapshotJSON returns custom.json, the snapshot the packages below are
// generated from, for the generator of the protocol's tables. Each call
// returns a new slice.
func SnapshotJSON() []byte { return slices.Clone(snapshot) }
