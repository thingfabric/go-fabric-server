// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestGroupError: every error of go-fabric's Groups has its code, also
// wrapped, and names the group.
func TestGroupError(t *testing.T) {
	for _, c := range []struct {
		err  error
		code protocol.ErrorCode
	}{
		{controller.ErrGroupInvalidID, protocol.InvalidArguments},
		{controller.ErrGroupInvalidOperation, protocol.InvalidArguments},
		{controller.ErrConfiguration, protocol.InvalidArguments},
		{controller.ErrGroupNoKey, protocol.UnknownError},
		{controller.ErrGroupKeyNotStarted, protocol.UnknownError},
		{controller.ErrGroupNoInterface, protocol.UnknownError},
		{controller.ErrClosed, protocol.UnknownError},
		{context.DeadlineExceeded, protocol.UnknownError},
		{errors.New("the database is locked"), protocol.UnknownError},
	} {
		got := groupError("device_command", 257, fmt.Errorf("groups: %w", c.err))
		if got.ErrorCode != c.code || !strings.Contains(got.Details, "group 257") || !strings.Contains(got.Details, c.err.Error()) {
			t.Errorf("%v: %d %q, want %d", c.err, got.ErrorCode, got.Details, c.code)
		}
	}
}
