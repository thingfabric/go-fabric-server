// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"bytes"
	"encoding/json"
	"fmt"

	"thingfabric.dev/go-fabric/datatype"
)

// The caps of what the half keeps of its client's input; the numbers are
// this module's judgement. A frame is bounded, but what a set leaves behind
// stays: the served state is therefore counted, by the JSON text each
// attribute was last given in, declaration and patches alike.
//
// MaxDeviceStateBytes bounds one device: every changed event carries the
// whole state of its cluster, and up to protocol's cap of them wait for a
// slow client. No cluster of a home device comes near it.
//
// MaxNodeStateBytes bounds the devices of a node together. It is the size of
// the largest frame, so a declaration that fits a frame leaves its host able
// to set every value to another of the same size.
//
// MaxNameBytes bounds a device's name and label, of which the node serves 32
// bytes at most (device.ComposeNodeLabel).
const (
	MaxDeviceStateBytes = 256 << 10
	MaxNodeStateBytes   = 16 << 20
	MaxNameBytes        = 4 << 10
)

// stateSizes is the counted size of each attribute a host stated of a
// device, by cluster.
type stateSizes map[datatype.ClusterID]map[datatype.AttributeID]int

// total is the counted size of the device.
func (z stateSizes) total() int {
	n := 0
	for _, attrs := range z {
		for _, size := range attrs {
			n += size
		}
	}
	return n
}

// growth is what the device's size changes by when the attributes of sizes
// replace the cluster's.
func (z stateSizes) growth(cluster datatype.ClusterID, sizes map[datatype.AttributeID]int) int {
	n := 0
	for id, size := range sizes {
		n += size - z[cluster][id]
	}
	return n
}

// store records the attributes of sizes as the cluster's.
func (z stateSizes) store(cluster datatype.ClusterID, sizes map[datatype.AttributeID]int) {
	if len(sizes) == 0 {
		return
	}
	if z[cluster] == nil {
		z[cluster] = make(map[datatype.AttributeID]int, len(sizes))
	}
	for id, size := range sizes {
		z[cluster][id] = size
	}
}

// patchSizes is the length of each attribute's value in a patch decodePatch
// accepted.
func patchSizes(k clusterKit, raw json.RawMessage) map[datatype.AttributeID]int {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil // an absent patch states nothing
	}
	sizes := make(map[datatype.AttributeID]int, len(m))
	for key, val := range m {
		if id, ok := k.attribute(key); ok {
			sizes[id] = len(bytes.TrimSpace(val))
		}
	}
	return sizes
}

// reserve counts growth more bytes for b, or refuses a growth past a cap; a
// patch that does not grow the state always passes. The caller holds b.setMu.
func (s *Server) reserve(b *bridged, growth int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if growth > 0 {
		if n := b.stateBytes + growth; n > MaxDeviceStateBytes {
			return fmt.Errorf("the device's state would be %d bytes, at most %d", n, MaxDeviceStateBytes)
		}
		if n := s.stateBytes + growth; n > MaxNodeStateBytes {
			return fmt.Errorf("the state of the node's devices would be %d bytes, at most %d", n, MaxNodeStateBytes)
		}
	}
	b.stateBytes += growth
	s.stateBytes += growth
	return nil
}

// unreserve gives back what reserve counted for a patch the cluster refused.
func (s *Server) unreserve(b *bridged, growth int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b.stateBytes -= growth
	s.stateBytes -= growth
}

// sumStateLocked counts the node's state anew after the declared devices
// changed; the caller holds s.mu.
func (s *Server) sumStateLocked() {
	s.stateBytes = 0
	for _, b := range s.devices {
		s.stateBytes += b.stateBytes
	}
}

// nameTooLong is the refusal of a name or label past MaxNameBytes, nil for one
// that fits.
func nameTooLong(member, name string) error {
	if len(name) > MaxNameBytes {
		return fmt.Errorf("%s: %d bytes, at most %d", member, len(name), MaxNameBytes)
	}
	return nil
}
