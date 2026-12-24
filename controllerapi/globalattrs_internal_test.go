// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package controllerapi

import (
	"encoding/json"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller/client"
)

// TestGlobalAttributeChangeIsAttributeUpdated: a change of a global attribute
// (FeatureMap, AttributeList, the command lists, ClusterRevision) of a primed
// node goes out as attribute_updated, as matterjs-server's change bus forwards
// one by the id of matter.js's Global.attributes
// (packages/ws-controller/src/controller/PeerChangeBus.ts:27-28, :246-252 at
// 8ceddf9a). The cache keys every attribute by its id, globals included, so
// none is passed over.
func TestGlobalAttributeChangeIsAttributeUpdated(t *testing.T) {
	r := newCacheRig(t, false, client.Connected)
	globals := []string{"1/6/65528", "1/6/65529", "1/6/65531", "1/6/65532", "1/6/65533"}
	state := func(v string) *nodeState {
		st := r.entry(client.Connected)
		st.primed = true
		st.endpoints[1] = true
		for _, k := range globals {
			st.attrs[k] = json.RawMessage(v)
		}
		return st
	}
	st := state(`1`)
	r.s.mu.Lock()
	r.s.applyLocked("n", r.cur, st)
	r.s.mu.Unlock()
	r.cur = st
	r.drain()

	st = state(`2`)
	r.s.mu.Lock()
	r.s.applyLocked("n", r.cur, st)
	r.s.mu.Unlock()
	frames := strings.Join(r.drain(), "\n")
	for _, k := range globals {
		if !strings.Contains(frames, `"attribute_updated","data":[7,"`+k+`",2]`) {
			t.Errorf("no attribute_updated for %s in %s", k, frames)
		}
	}
}
