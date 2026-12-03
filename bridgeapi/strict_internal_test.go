// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi

import (
	"encoding/json"
	"testing"
)

// TestStrictRefusesTrailingData: a declaration with a stray closing
// bracket after its object is refused (SR-P1-data-86).
func TestStrictRefusesTrailingData(t *testing.T) {
	for _, in := range []string{`{"devices":[]}}`, `{"devices":[]}]`, `{"devices":[]} x`} {
		var doc struct {
			Devices []json.RawMessage `json:"devices"`
		}
		if err := strict(json.RawMessage(in), "declare", &doc); err == nil {
			t.Fatalf("%s accepted", in)
		}
	}
	var doc struct {
		Devices []json.RawMessage `json:"devices"`
	}
	if err := strict(json.RawMessage("{\"devices\":[]} \n"), "declare", &doc); err != nil {
		t.Fatalf("trailing white space: %v", err)
	}
}
