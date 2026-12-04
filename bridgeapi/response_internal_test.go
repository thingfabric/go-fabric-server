// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestDecodeResponseRulesAsPatch (SR-P3-brdg-05): a host's command
// response is untrusted /bridge input like a declaration or a patch, so
// decodeResponse applies the same rules: a member given twice is refused
// (SR-P1-data-90), and so is a document nested deeper than MaxNesting
// (SR-P2-bound-43). Before, encoding/json took the last member and
// walked any depth up to its own limit.
func TestDecodeResponseRulesAsPatch(t *testing.T) {
	var dst struct {
		Status int `json:"status"`
	}
	if err := decodeResponse(nil, json.RawMessage(`{"status":1,"status":2}`), &dst); err == nil || !strings.Contains(err.Error(), `response: member "status" is given twice`) {
		t.Errorf("a response giving a member twice: %v (status %d)", err, dst.Status)
	}
	var raw struct {
		Status json.RawMessage `json:"status"`
	}
	deep := `{"status":` + strings.Repeat("[", 4*MaxNesting) + strings.Repeat("]", 4*MaxNesting) + `}`
	if err := decodeResponse(nil, json.RawMessage(deep), &raw); err == nil || !strings.Contains(err.Error(), "nested deeper than") {
		t.Errorf("a response nested %d levels: %v", 4*MaxNesting+1, err)
	}
	// What stays accepted: a response at the cap, case-insensitive member
	// names, an empty or null response.
	atCap := `{"status":` + strings.Repeat("[", MaxNesting-1) + strings.Repeat("]", MaxNesting-1) + `}`
	for _, ok := range []string{atCap, `{"Status":1}`, ``, ` null `} {
		if err := decodeResponse(nil, json.RawMessage(ok), &raw); err != nil {
			t.Errorf("%.40s: %v", ok, err)
		}
	}
}

// fuzzResponse is a response type of the shapes a cluster's command
// response has: a scalar, a nested struct, a list of structs, a raw value.
type fuzzResponse struct {
	Status int `json:"status"`
	Inner  struct {
		Name string  `json:"name"`
		Code *uint16 `json:"code"`
	} `json:"inner"`
	Items []struct {
		ID int64 `json:"id"`
	} `json:"items"`
	Data json.RawMessage `json:"data"`
}

// FuzzDecodeResponse (SR-P3-brdg-05; decision 14: in make fuzz-smoke):
// decodeResponse never panics, and what it accepts holds the rules — no
// member twice, no nesting past MaxNesting.
func FuzzDecodeResponse(f *testing.F) {
	for _, s := range []string{
		``, `null`, `{}`, `{"status":1}`, `{"status":1,"status":2}`, `{"Status":1}`,
		`{"inner":{"name":"x","code":7},"items":[{"id":1},{"id":2}],"data":[[[]]]}`,
		`{"unknown":1}`, `{"status":"x"}`, `[`, `{"data":` + strings.Repeat("[", 40) + strings.Repeat("]", 40) + `}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		var dst fuzzResponse
		if decodeResponse(nil, json.RawMessage(b), &dst) != nil {
			return
		}
		if err := uniqueKeys(json.RawMessage(b), "response"); err != nil {
			t.Fatalf("accepted %q against the rules: %v", b, err)
		}
	})
}
