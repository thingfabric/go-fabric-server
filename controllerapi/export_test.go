// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"context"
	"encoding/json"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/surface"
)

// OpenAtomicWrite takes the server's atomic write lock of the endpoint's
// cluster, as a write_atomic_attribute in flight holds it; the returned
// function releases it.
func (s *Server) OpenAtomicWrite(nodeID datatype.NodeID, cluster datatype.ClusterID, ep datatype.EndpointNumber) (release func()) {
	k := atomicKey{node: nodeID, cluster: cluster}
	if !s.atomicWrites.acquire(k, ep) {
		panic("OpenAtomicWrite: the lock is taken")
	}
	return func() { s.atomicWrites.release(k, ep) }
}

// LabelPushes is the number of fabric-label pushes started so far — a test
// seam for set_default_fabric_label's "unchanged label tells no node".
func (s *Server) LabelPushes() int64 { return s.labelPushes.Load() }

// Primed reports whether the node's cache entry is primed (it was
// Connected since the server started): from then on a change is sent as
// attribute_updated.
func (s *Server) Primed(nodeID datatype.NodeID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stateByNodeID(nodeID)
	return st != nil && st.primed
}

// SetLabelStored sets the seam between a label change's store and its
// fabric; the returned function restores it.
func SetLabelStored(f func()) (restore func()) {
	prev := labelStored
	labelStored = f
	return func() { labelStored = prev }
}

// StoredLabel is the label server.json holds.
func (s *Server) StoredLabel() string { return s.cfg.label() }

// SetTestNodeFound sets the seam between a test node's lookup and its
// command; the returned function restores it.
func SetTestNodeFound(f func(command string)) (restore func()) {
	prev := testNodeFound
	testNodeFound = f
	return func() { testNodeFound = prev }
}

// SetFabricIndexOnPeer sets what the server takes as its fabric index on
// a node (0: not known); the returned function restores it.
func SetFabricIndexOnPeer(f func(n *client.Node) datatype.FabricIndex) (restore func()) {
	prev := fabricIndexOnPeer
	fabricIndexOnPeer = f
	return func() { fabricIndexOnPeer = prev }
}

// SetWriteToNode replaces the write of write_attribute, set_acl_entry and
// set_node_binding; the returned function restores it.
func SetWriteToNode(f func(*client.Node, context.Context, []client.WriteRequest, client.WriteOptions) (client.WriteStatuses, error)) (restore func()) {
	prev := writeToNode
	writeToNode = f
	return func() { writeToNode = prev }
}

// SetForgetAttempt sets how long remove_node with forget tries the device; the
// returned function restores it.
func SetForgetAttempt(d time.Duration) (restore func()) {
	prev := forgetAttempt
	forgetAttempt = d
	return func() { forgetAttempt = prev }
}

// SetRawEndRetryDelay sets the least time between two retries of a failed
// EndSession of the raw route; the returned function restores it.
func SetRawEndRetryDelay(d time.Duration) (restore func()) {
	prev := rawEndRetryDelay
	rawEndRetryDelay = d
	return func() { rawEndRetryDelay = prev }
}

// RawLeftovers is the number of sessions whose end is to be tried again.
func (s *Server) RawLeftovers() int {
	s.camMu.Lock()
	defer s.camMu.Unlock()
	return len(s.rawLeftovers)
}

// RawSessions is the number of sessions of send_webrtc_provider_command that
// end with their connection.
func (s *Server) RawSessions() int {
	s.camMu.Lock()
	defer s.camMu.Unlock()
	return len(s.rawSessions)
}

// SetSubscribeNode replaces the subscribe of the subscribe command; the
// returned function restores it.
func SetSubscribeNode(f func(*client.Node, context.Context, client.SubscribeRequest) (*client.Subscription, error)) (restore func()) {
	prev := subscribeNode
	subscribeNode = f
	return func() { subscribeNode = prev }
}

// SetSubscribed sets what runs between a subscription's registration and the
// answer of subscribe; the returned function restores it.
func SetSubscribed(f func(*client.Subscription)) (restore func()) {
	prev := subscribed
	subscribed = f
	return func() { subscribed = prev }
}

// ActiveConnections is the number of connections being served.
func (s *Server) ActiveConnections() int { return int(s.active.Load()) }

// matter16 is the Matter version of the nodes the tests render for.
var matter16, _ = surface.Matter16.Profile()

// RenderedVersion is the Matter version the node's cache entry was rendered
// by, "" without an entry.
func (s *Server) RenderedVersion(nodeID datatype.NodeID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stateByNodeID(nodeID)
	if st == nil {
		return ""
	}
	return st.matter.Line()
}

// KeepsRendering reports whether the cache takes over the values of n it
// rendered while the node was at version, the values unchanged.
func (s *Server) KeepsRendering(n *client.Node, version surface.Version) bool {
	p, err := version.Profile()
	if err != nil {
		panic(err)
	}
	prev := s.snapshot(n, nil)
	prev.matter = p
	const stale = `"stale"`
	for k := range prev.rendered {
		prev.rendered[k] = rendering{value: prev.rendered[k].value, json: json.RawMessage(stale)}
	}
	kept := false
	for _, v := range s.snapshot(n, prev).attrs {
		kept = kept || string(v) == stale
	}
	return kept
}
