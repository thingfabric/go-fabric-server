// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// TestDeclarationSchemaCaps pins the declaration schema GET
// /schema/declaration serves to the decoder's caps: devices' maxItems is bridgeapi.MaxDeclaredDevices,
// and key's description states bridgeapi.MaxKeyBytes.
func TestDeclarationSchemaCaps(t *testing.T) {
	var doc struct {
		Properties struct {
			Devices struct {
				MaxItems int `json:"maxItems"`
			} `json:"devices"`
		} `json:"properties"`
		Defs struct {
			Device struct {
				Properties struct {
					Key struct {
						Description string `json:"description"`
					} `json:"key"`
				} `json:"properties"`
			} `json:"device"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(schema.DeclarationSchema(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Properties.Devices.MaxItems != bridgeapi.MaxDeclaredDevices {
		t.Errorf("devices maxItems %d, want bridgeapi.MaxDeclaredDevices %d", doc.Properties.Devices.MaxItems, bridgeapi.MaxDeclaredDevices)
	}
	if want := fmt.Sprintf("at most %d bytes", bridgeapi.MaxKeyBytes); !strings.Contains(doc.Defs.Device.Properties.Key.Description, want) {
		t.Errorf("key description %q, want %q", doc.Defs.Device.Properties.Key.Description, want)
	}
}
