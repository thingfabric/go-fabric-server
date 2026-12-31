// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"errors"
	"testing"

	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-fabric-server/controllerapi"
)

// TestMatterVersionRequired: a server is not built without the controller's
// Matter version, nor with one go-fabric does not serve.
func TestMatterVersionRequired(t *testing.T) {
	if _, err := controllerapi.New(controllerapi.Options{}); !errors.Is(err, surface.ErrNoVersion) {
		t.Errorf("no version: %v", err)
	}
	if _, err := controllerapi.New(controllerapi.Options{MatterVersion: "9.9"}); !errors.Is(err, surface.ErrUnsupportedVersion) {
		t.Errorf("9.9: %v", err)
	}
}

// TestNodeReadByItsOwnVersion: a node's data is rendered by the Matter version
// the node states, whatever the controller's.
func TestNodeReadByItsOwnVersion(t *testing.T) {
	for _, v := range []surface.Version{surface.Matter16, surface.Matter17} {
		t.Run(string(v), func(t *testing.T) {
			e := newEnv(t, envOptions{surface: surface.Policies{Version: v}})
			node := e.commission()
			if got := e.api.RenderedVersion(datatype.NodeID(node.NodeID)); got != string(v) {
				t.Errorf("rendered at %q, want %s", got, v)
			}
			// What was rendered at another version is rendered anew.
			for _, before := range []surface.Version{surface.Matter16, surface.Matter17} {
				if got := e.api.KeepsRendering(e.ctrl.Nodes()[0], before); got != (before == v) {
					t.Errorf("values rendered at %s kept: %v", before, got)
				}
			}
		})
	}
}
