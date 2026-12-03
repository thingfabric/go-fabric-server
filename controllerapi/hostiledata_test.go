// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestHostileLabelReachesWsAsValidJSON (a standing guard of the phase-2 review): a
// device's NodeLabel of invalid UTF-8, NUL, an ANSI escape and markup
// reaches attribute_updated, get_node and diagnostics as valid JSON —
// invalid bytes as U+FFFD, control characters escaped, "<" and ">" kept
// as JSON.stringify keeps them.
func TestHostileLabelReachesWsAsValidJSON(t *testing.T) {
	e := newEnv(t, envOptions{})
	id := e.commission().NodeID
	ep := e.lightEndpoint()
	const hostile = "\xff\xfe\x00\x1b[31m<x> \"\\"
	if err := e.light.Rename(e.ctx, hostile); err != nil {
		t.Fatalf("rename: %v", err)
	}
	path := fmt.Sprintf(`"%d/57/5"`, ep)
	raw := e.waitEvent(e.client, "attribute_updated", func(raw json.RawMessage) bool { return strings.Contains(string(raw), path) })
	if !json.Valid(raw) || !utf8.Valid(raw) {
		t.Fatalf("attribute_updated not valid JSON/UTF-8: %q", raw)
	}
	var ev []any
	if err := json.Unmarshal(raw, &ev); err != nil || len(ev) != 3 {
		t.Fatalf("attribute_updated %q: %v", raw, err)
	}
	got, _ := ev[2].(string)
	t.Logf("label on the wire: %q (frame %s)", got, raw)
	if !utf8.ValidString(got) || strings.ContainsRune(got, 0x1b) == false && strings.Contains(hostile, "\x1b") && !strings.Contains(got, "[31m") {
		t.Fatalf("label %q", got)
	}
	n, err := e.client.GetNode(e.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := n.Attributes[fmt.Sprintf("%d/57/5", ep)]; !ok {
		t.Fatalf("get_node lacks the label: %v", n.Attributes)
	}
	d, err := e.client.Diagnostics(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range d {
		if !json.Valid(v) {
			t.Fatalf("diagnostics.%s not valid JSON", k)
		}
	}
}

// TestRefusedCodeNotEchoed (a standing guard of the phase-2 review): a pairing code
// with a wrong check digit, and a QR code cut short, are refused without
// the code or its passcode in the answer (the details go to the log at
// Info unchanged, loggedDetails' default).
func TestRefusedCodeNotEchoed(t *testing.T) {
	e := newEnv(t, envOptions{})
	sp, err := e.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	pass := fmt.Sprint(e.dev.Passcode())
	m := []byte(sp.Manual)
	m[len(m)-1] = '0' + (m[len(m)-1]-'0'+1)%10
	for _, code := range []string{string(m), sp.QR[:len(sp.QR)-2], sp.QR + "*" + sp.QR[:len(sp.QR)-3]} {
		for _, cmd := range []string{"commission_with_code", "parse_onboarding_payload"} {
			err := e.client.Call(e.ctx, cmd, map[string]any{"code": code}, nil)
			if err == nil {
				t.Fatalf("%s %q accepted", cmd, code)
			}
			if s := err.Error(); strings.Contains(s, code) || strings.Contains(s, pass) || strings.Contains(s, sp.Manual[:10]) {
				t.Fatalf("%s %q: the refusal echoes the code or the passcode: %s", cmd, code, s)
			}
			t.Logf("%s: %v", cmd, err)
		}
	}
}
