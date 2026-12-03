// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi_test

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric-server/bridgeapi"
)

// TestDeclareDeepDocumentRefused (SR-P2-bound-43, end to end): one
// declare frame of about 200 KiB — objects nested 3 000 deep, member
// names of 64 bytes — is refused at the nesting cap within a bounded
// allocation. Before the cap and the linear walk it cost the process
// about 300 MB (1 488x the frame).
func TestDeclareDeepDocumentRefused(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	const depth, keyLen = 3000, 64
	key := `"` + strings.Repeat("k", keyLen) + `":`
	var b strings.Builder
	b.WriteString(`{"devices":[],"x":`)
	for range depth {
		b.WriteString("{" + key)
	}
	b.WriteString("{}" + strings.Repeat("}", depth) + "}")
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := e.host.Declare(e.ctx, json.RawMessage(b.String()))
	runtime.ReadMemStats(&after)
	alloc := after.TotalAlloc - before.TotalAlloc
	if err == nil || !strings.Contains(err.Error(), "nested deeper than 32 levels") {
		t.Fatalf("a declaration nested %d deep: %v", depth, err)
	}
	if alloc > 64*uint64(b.Len()) {
		t.Fatalf("a declare frame of %d bytes cost %d bytes (%.0fx)", b.Len(), alloc, float64(alloc)/float64(b.Len()))
	}
}
