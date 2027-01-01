// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	fixedlabeldef "thingfabric.dev/go-fabric/cluster/spec/fixedlabel"
	"thingfabric.dev/go-fabric/device"

	"thingfabric.dev/go-fabric-server/protocol"
)

// labels is a FixedLabel patch whose list is about size bytes of JSON.
func labels(size int) string {
	const entry = `{"label":"abcdefgh","value":"abcdefgh"}`
	return `{"labelList":[` + strings.TrimSuffix(strings.Repeat(entry+",", max(1, size/(len(entry)+1))), ",") + `]}`
}

// declareLocal builds the devices of document into s without a node.
func declareLocal(t *testing.T, s *Server, document string) {
	t.Helper()
	devs, err := s.decodeDeclaration(t.Context(), json.RawMessage(document))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range devs {
		if b.refused != nil {
			t.Fatal(b.refused)
		}
		s.devices[b.key] = b
		s.order = append(s.order, b.key)
		t.Cleanup(b.release)
	}
	s.sumStateLocked()
}

func set(t *testing.T, s *Server, key, patch string) *protocol.Error {
	t.Helper()
	args := fmt.Sprintf(`{"device":%q,"cluster":"FixedLabel","patch":%s}`, key, patch)
	_, err := cmdSet(t.Context(), s, &call{req: protocol.Request{Command: "set", Args: json.RawMessage(args)}})
	return err
}

func entries(t *testing.T, s *Server, key string) int {
	t.Helper()
	srv, err := device.ServerOf[fixedlabeldef.Server](s.devices[key].dev)
	if err != nil {
		t.Fatal(err)
	}
	return len(srv.Get(t.Context()).LabelList)
}

// TestStateBytesCapped: the state a host sets is bounded per device and per
// node; a refused patch stores nothing and counts nothing, and one that
// replaces a value by another of its size always passes.
func TestStateBytesCapped(t *testing.T) {
	s := New(Options{Surface: matter16})
	const n = MaxNodeStateBytes/MaxDeviceStateBytes + 2
	devs := make([]string, 0, n)
	for i := range n {
		devs = append(devs, fmt.Sprintf(`{"key":"d%d","type":"OnOffLight","clusters":{"FixedLabel":{"initial":%s}}}`, i, labels(1)))
	}
	declareLocal(t, s, `{"devices":[`+strings.Join(devs, ",")+`]}`)
	if err := set(t, s, "d0", labels(MaxDeviceStateBytes+4096)); err == nil || err.ErrorCode != protocol.InvalidArguments || !strings.Contains(err.Details, "at most 262144") {
		t.Fatalf("a list past the device's cap: %+v", err)
	}
	if got := entries(t, s, "d0"); got != 1 {
		t.Fatalf("the refused list was stored: %d entries", got)
	}
	// A value the cluster refuses counts nothing either.
	before := s.stateBytes
	if err := set(t, s, "d0", `{"labelList":[{"label":"`+strings.Repeat("x", 99)+`","value":""}]}`); err == nil {
		t.Fatal("a label of 99 bytes was taken")
	}
	if s.stateBytes != before || s.devices["d0"].stateBytes != before/n {
		t.Fatalf("a refused patch was counted: %d, %d before", s.stateBytes, before)
	}
	full, refused := labels(MaxDeviceStateBytes-4096), 0
	for i := range n {
		if err := set(t, s, fmt.Sprintf("d%d", i), full); err != nil {
			refused++
			if !strings.Contains(err.Details, "the node's devices") {
				t.Fatalf("d%d: %+v", i, err)
			}
		}
	}
	if refused == 0 || s.stateBytes > MaxNodeStateBytes {
		t.Fatalf("%d refused, %d bytes kept, at most %d", refused, s.stateBytes, MaxNodeStateBytes)
	}
	for range 3 {
		if err := set(t, s, "d0", full); err != nil {
			t.Fatalf("a value of the same size: %+v", err)
		}
	}
	sum := 0
	for _, b := range s.devices {
		if got := b.sizes.total(); got != b.stateBytes {
			t.Fatalf("%s: %d counted, %d by attribute", b.key, b.stateBytes, got)
		}
		sum += b.stateBytes
	}
	if sum != s.stateBytes {
		t.Fatalf("the node's total is %d, the devices' %d", s.stateBytes, sum)
	}
	// A device that goes gives its share back.
	share := s.devices["d0"].stateBytes
	s.drop("d0")
	if s.stateBytes != sum-share {
		t.Fatalf("%d bytes after d0 went, want %d", s.stateBytes, sum-share)
	}
}

// TestDeclarationKeepsBounded: what a declaration states of a device is
// bounded as a set is, its name too, and a command or feature named twice is
// kept once.
func TestDeclarationKeepsBounded(t *testing.T) {
	s := New(Options{Surface: matter16})
	for document, want := range map[string]string{
		`{"devices":[{"key":"a","type":"OnOffLight","clusters":{"FixedLabel":{"initial":` + labels(MaxDeviceStateBytes+4096) + `}}}]}`: "devices[0]: the declared state is",
		`{"devices":[{"key":"a","type":"OnOffLight","name":"` + strings.Repeat("n", MaxNameBytes+1) + `"}]}`:                           "devices[0].name: 4097 bytes, at most 4096",
		`{"devices":{}}`: "member devices",
		`{"devices":[` + strings.Repeat("0,", MaxDeclaredDevices+9) + `0]}`: "8202 devices, at most 8192 per declaration",
	} {
		devs, err := s.decodeDeclaration(t.Context(), json.RawMessage(document))
		if err == nil {
			err = devs[0].refused
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.80s: %v, want %q", document, err, want)
		}
	}
	k, err := kits.byName("OnOff")
	if err != nil {
		t.Fatal(err)
	}
	_, canon, _, err := s.clusterDeclaration(k, json.RawMessage(`{"handle_commands":["Toggle","toggle",`+strings.Repeat(`"Toggle",`, 100)+`"On"]}`), "c", "a")
	if err != nil || len(canon.HandleCommands) != 2 {
		t.Fatalf("handle_commands %v %v, want Toggle and On", canon.HandleCommands, err)
	}
	for _, member := range []string{"name", "label"} {
		_, perr := cmdHost(t.Context(), s, &call{req: protocol.Request{Command: "host", Args: json.RawMessage(fmt.Sprintf(`{"device":"a",%q:%q}`, member, strings.Repeat("n", MaxNameBytes+1)))}})
		if perr == nil || !strings.Contains(perr.Details, member+": 4097 bytes") {
			t.Errorf("host with a long %s: %+v", member, perr)
		}
	}
}
