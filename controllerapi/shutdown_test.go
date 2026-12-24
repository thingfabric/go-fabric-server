// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-server/controllerapi"
)

// TestLabelAfterShutdownIsRefused: a host surface's label change after
// Shutdown starts no push on the closing controller — before, the push
// ran on a controller whose registry was gone and panicked the process.
func TestLabelAfterShutdownIsRefused(t *testing.T) {
	e := newEnv(t, envOptions{noDial: true})
	ctx, cancel := context.WithTimeout(e.ctx, 5*time.Second)
	defer cancel()
	e.api.Shutdown(ctx)
	before := e.api.LabelPushes()
	if err := e.api.SetFabricLabel(ctx, "after shutdown"); !errors.Is(err, controllerapi.ErrServerClosed) {
		t.Fatalf("SetFabricLabel after Shutdown: %v, want ErrServerClosed", err)
	}
	if after := e.api.LabelPushes(); after != before {
		t.Fatalf("pushes %d → %d: a push started after Shutdown", before, after)
	}
	if got := e.api.FabricLabel(); got == "after shutdown" {
		t.Fatal("the refused label was stored")
	}
}
