// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// TestCommittedOutputIsCurrent fails when protocol/schema does not match
// what the generator writes from the go-fabric module this build uses — a
// go-fabric bump without `go run ./internal/gen`, or a hand edit.
func TestCommittedOutputIsCurrent(t *testing.T) {
	files, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if v := goFabricVersion(); v == "unknown" || v == "" {
		t.Fatalf("go-fabric version %q: the build carries no module information", v)
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		// A checkout that converted line endings is not stale.
		if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
			t.Errorf("%s is stale: run go run ./internal/gen and commit the output", name)
		}
	}
}

func TestCamelize(t *testing.T) {
	for in, want := range map[string]string{
		"OnOff": "onOff", "DSTOffset": "dstOffset", "PINCode": "pinCode", "VendorID": "vendorId",
		"NOCs": "nocs", "IPv6Addresses": "iPv6Addresses", "MeasuredValue100ths": "measuredValue100ths",
		"PIROccupiedToUnoccupiedDelay": "pirOccupiedToUnoccupiedDelay", "FabricIndex": "fabricIndex", "ACL": "acl",
	} {
		if got := camelize(in); got != want {
			t.Errorf("camelize(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestBitmapBitsMatchTables pins schema.json's bitmap members to the
// tables (SR-P1-gen-111): every member's x-bitmap-bits is its first bit
// and its x-bitmap-widths its width, as BitmapMember gives them — a member
// given by a range of bits no longer shows its field index.
func TestBitmapBitsMatchTables(t *testing.T) {
	bitmaps := map[string][]*schema.Bitmap{}
	var walk func(ty *schema.Type)
	walk = func(ty *schema.Type) {
		switch {
		case ty == nil:
		case ty.Bitmap != nil:
			bitmaps[ty.Bitmap.Name] = append(bitmaps[ty.Bitmap.Name], ty.Bitmap)
		case ty.Struct != nil:
			for i := range ty.Struct.Fields {
				walk(&ty.Struct.Fields[i].Type)
			}
		case ty.Entry != nil:
			walk(ty.Entry)
		}
	}
	for _, c := range schema.Clusters() {
		for i := range c.Attributes {
			walk(&c.Attributes[i].Type)
		}
		for i := range c.Commands {
			for j := range c.Commands[i].Fields {
				walk(&c.Commands[i].Fields[j].Type)
			}
		}
		for i := range c.Events {
			for j := range c.Events[i].Fields {
				walk(&c.Events[i].Fields[j].Type)
			}
		}
	}
	var doc struct {
		Defs map[string]struct {
			Title  string         `json:"title"`
			Bits   map[string]int `json:"x-bitmap-bits"`
			Widths map[string]int `json:"x-bitmap-widths"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(schema.JSONSchema(), &doc); err != nil {
		t.Fatal(err)
	}
	checked, multi := 0, 0
	for key, d := range doc.Defs {
		if d.Bits == nil {
			continue
		}
		cands := bitmaps[d.Title]
		if len(cands) == 0 {
			t.Errorf("%s: no bitmap %q in the tables", key, d.Title)
			continue
		}
		match := false
		for _, bm := range cands {
			ok := len(bm.Members) == len(d.Bits)
			for _, m := range bm.Members {
				bit, has := d.Bits[m.Name]
				ok = ok && has && bit == m.Bit && d.Widths[m.Name] == m.Width
			}
			match = match || ok
		}
		if !match {
			t.Errorf("%s: bits %v widths %v, want one of the tables' %q", key, d.Bits, d.Widths, d.Title)
		}
		checked++
		for _, w := range d.Widths {
			if w > 1 {
				multi++
			}
		}
	}
	if checked == 0 || multi == 0 {
		t.Fatalf("%d bitmaps, %d multi-bit members checked: the walk found nothing to hold", checked, multi)
	}
}

// TestDeclarationSchemaCaps pins the declaration schema to the decoder's
// caps (SR-P1-gen-116): devices' maxItems is bridgeapi.MaxDeclaredDevices,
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
	if doc.Properties.Devices.MaxItems != bridgeapi.MaxDeclaredDevices || maxDeclaredDevices != bridgeapi.MaxDeclaredDevices {
		t.Errorf("devices maxItems %d (generator %d), want bridgeapi.MaxDeclaredDevices %d", doc.Properties.Devices.MaxItems, maxDeclaredDevices, bridgeapi.MaxDeclaredDevices)
	}
	if want := fmt.Sprintf("at most %d bytes", bridgeapi.MaxKeyBytes); !strings.Contains(doc.Defs.Device.Properties.Key.Description, want) || maxKeyBytes != bridgeapi.MaxKeyBytes {
		t.Errorf("key description %q (generator %d), want %q", doc.Defs.Device.Properties.Key.Description, maxKeyBytes, want)
	}
}
