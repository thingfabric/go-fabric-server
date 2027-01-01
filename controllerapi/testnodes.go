// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/controller/TestNodeCommandHandler.ts (matterjs-server) — pin lifts are followed function by function.

package controllerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/topology"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
)

// Test nodes are node dumps imported with import_test_node, answered from the
// server's memory without a network peer — matterjs-server's
// TestNodeCommandHandler
// (packages/ws-controller/src/controller/TestNodeCommandHandler.ts at
// 8e5c5ea4). go-fabric's registry has no import route, and a test node is not
// a node of our fabric, so they live here, in memory only, lost on a restart
// as there.

// The Temporary Local node id range test nodes take
// (packages/ws-client/src/models/model.ts:1934-1945).
const (
	testNodeStart uint64 = 0xFFFF_FFFE_0000_0000
	testNodeEnd   uint64 = testNodeStart + (1 << 32) - 1
)

func isTestNodeID(id uint64) bool { return id >= testNodeStart && id <= testNodeEnd }

// testNode is a stored dump node: MatterNodeData with the dump's values
// kept as they are. Once stored it is never written — a change stores a
// copy — so an answer may hold it past the server's lock.
type testNode struct {
	NodeID                 uint64                     `json:"node_id"`
	DateCommissioned       json.RawMessage            `json:"date_commissioned"`
	LastInterview          json.RawMessage            `json:"last_interview"`
	InterviewVersion       json.RawMessage            `json:"interview_version"`
	Available              json.RawMessage            `json:"available"`
	IsBridge               json.RawMessage            `json:"is_bridge"`
	Attributes             map[string]json.RawMessage `json:"attributes"`
	AttributeSubscriptions []any                      `json:"attribute_subscriptions"`
	EndpointParents        json.RawMessage            `json:"endpoint_parents,omitempty"`

	// size is what the node counts for maxTestNodeBytes.
	size int
}

// The bounds of what import_test_node keeps, which nothing but remove_node
// and a restart gives back: this server's judgement, well above the nodes of
// a home. The bytes are counted as the dump's text decoded
// (protocol.DecodedBytes).
const (
	maxTestNodes     = 1000
	maxTestNodeBytes = 128 << 20
)

// testNodeAddresses are the addresses matterjs-server answers for a test node
// (packages/ws-controller/src/controller/TestNodeCommandHandler.ts:238-248).
var testNodeAddresses = []string{"0.0.0.0", "0000:1111:2222:3333:4444"}

// maxDumpDepth is how deep the JSON of a dump's node may nest: a value of the
// depth the server renders itself, inside attributes, inside the node.
const maxDumpDepth = maxValueDepth + 2

// jsonNestsAtMost reports whether raw, valid JSON, nests at most limit deep.
func jsonNestsAtMost(raw []byte, limit int) bool {
	depth, inString := 0, false
	for i := 0; i < len(raw); i++ {
		switch b := raw[i]; {
		case inString && b == '\\':
			i++
		case b == '"':
			inString = !inString
		case inString:
		case b == '{' || b == '[':
			depth++
			if depth > limit {
				return false
			}
		case b == '}' || b == ']':
			depth--
		}
	}
	return true
}

// cmdImportTestNode imports the nodes of a diagnostics dump: data.node (one
// node), data.server.nodes or data.nodes
// (packages/ws-controller/src/controller/TestNodeCommandHandler.ts:119-185),
// each under the next free test node id, node_added for each.
func cmdImportTestNode(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Dump *string `json:"dump"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.Dump == nil {
		return nil, invalidArgs(c.req.Command, "dump is required, a JSON string")
	}
	var dump struct {
		Data struct {
			Node   json.RawMessage `json:"node"`
			Server struct {
				Nodes json.RawMessage `json:"nodes"`
			} `json:"server"`
			Nodes json.RawMessage `json:"nodes"`
		} `json:"data"`
	}
	// Before the dump is decoded: what is refused is not built either.
	s.mu.Lock()
	perr := s.testNodeRoomLocked(c.req.Command, 0, protocol.DecodedBytes([]byte(*a.Dump)))
	s.mu.Unlock()
	if perr != nil {
		return nil, perr
	}
	dec := json.NewDecoder(strings.NewReader(*a.Dump))
	dec.UseNumber()
	if err := dec.Decode(&dump); err != nil {
		return nil, invalidArgs(c.req.Command, "Invalid dump format: %v", err)
	}
	var raws []json.RawMessage
	switch {
	case present(dump.Data.Node):
		raws = []json.RawMessage{dump.Data.Node}
	case present(dump.Data.Server.Nodes):
		raws = nodesOf(dump.Data.Server.Nodes)
	case present(dump.Data.Nodes):
		raws = nodesOf(dump.Data.Nodes)
	}
	if raws == nil {
		return nil, protocol.Errorf(protocol.InvalidArguments, "Invalid dump format: cannot find node data")
	}
	if len(raws) > maxTestNodes {
		return nil, tooManyTestNodes(c.req.Command)
	}
	nodes := make([]*testNode, 0, len(raws))
	size := 0
	for i, r := range raws {
		if !jsonNestsAtMost(r, maxDumpDepth) {
			return nil, invalidArgs(c.req.Command, "Invalid dump format: node %d nests deeper than %d levels", i, maxDumpDepth)
		}
		var n testNode
		d := json.NewDecoder(bytes.NewReader(r))
		d.UseNumber()
		if err := d.Decode(&n); err != nil {
			return nil, invalidArgs(c.req.Command, "Invalid dump format: node %d: %v", i, err)
		}
		if n.Attributes == nil {
			n.Attributes = map[string]json.RawMessage{}
		}
		n.AttributeSubscriptions = []any{}
		if string(n.EndpointParents) == "null" {
			n.EndpointParents = nil
		}
		n.size = protocol.DecodedBytes(r)
		size += n.size
		nodes = append(nodes, &n)
	}
	s.mu.Lock()
	if perr := s.testNodeRoomLocked(c.req.Command, len(nodes), size); perr != nil {
		s.mu.Unlock()
		return nil, perr
	}
	defer s.topologyNodesChanged() // after the unlock below
	defer s.mu.Unlock()
	next := testNodeStart
	for id := range s.testNodes {
		if id >= next {
			next = id + 1
		}
	}
	for _, n := range nodes {
		n.NodeID = next
		next++
		s.testNodes[n.NodeID] = n
		s.recountLocked()
		frame := s.eventFrame("node_added", n)
		s.emitLocked(func(c *wsConn) { c.send.SendOrdered(frame, false) })
		s.log.Info("fabricserver.test_node.imported", "node_id", n.NodeID, "attributes", len(n.Attributes))
	}
	return nil, nil
}

// testNodeRoomLocked refuses nodes more test nodes of size bytes where there
// is no room for all of them; the caller holds s.mu.
func (s *Server) testNodeRoomLocked(command string, nodes, size int) *protocol.Error {
	if len(s.testNodes)+nodes > maxTestNodes {
		return tooManyTestNodes(command)
	}
	for _, n := range s.testNodes {
		size += n.size
	}
	if size > maxTestNodeBytes {
		return invalidArgs(command, "the test nodes would hold more than %d MiB; remove_node makes room", maxTestNodeBytes>>20)
	}
	return nil
}

func tooManyTestNodes(command string) *protocol.Error {
	return invalidArgs(command, "the server keeps at most %d test nodes; remove_node makes room", maxTestNodes)
}

// testNodeSource is the imported test nodes as a source of the topology
// service (go-fabric topology.Source): matterjs-server's #testNodeSource,
// which its get_network_topology adds
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:305-309,
// :2420-2429 at 8e5c5ea4). Its images are build inputs only; Service.Refresh
// never reads a test node.
type testNodeSource struct{ s *Server }

// Images are the test nodes' images, by node id.
func (src testNodeSource) Images() []topology.Image {
	s := src.s
	s.mu.Lock()
	defer s.mu.Unlock()
	nodes := s.testNodeListLocked()
	out := make([]topology.Image, 0, len(nodes))
	for _, n := range nodes {
		var avail, bridge bool
		_ = json.Unmarshal(n.Available, &avail)
		_ = json.Unmarshal(n.IsBridge, &bridge)
		out = append(out, testNodeImage(n.NodeID, avail, bridge, n.Attributes))
	}
	return out
}

// topologyNodesChanged tells the topology service that the test nodes
// changed (Service.Changed: a debounced rebuild, matterjs-server's
// nodeAdded/nodeRemoved); the caller does not hold s.mu.
func (s *Server) topologyNodesChanged() {
	if t := s.topo(); t != nil {
		t.Changed()
	}
}

func present(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && string(t) != "null"
}

// nodesOf reads a dump's nodes: an object of nodes (Object.values) or an
// array; nil when raw is neither. It reads no more than one past maxTestNodes,
// which the caller refuses.
func nodesOf(raw json.RawMessage) []json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(raw))
	open, err := dec.Token()
	if err != nil || open != json.Delim('[') && open != json.Delim('{') {
		return nil
	}
	named := map[string]json.RawMessage{}
	out := []json.RawMessage{}
	for dec.More() && len(out)+len(named) <= maxTestNodes {
		key := ""
		if open == json.Delim('{') {
			t, err := dec.Token()
			if err != nil {
				return nil
			}
			key, _ = t.(string)
		}
		var n json.RawMessage
		if dec.Decode(&n) != nil {
			return nil
		}
		if open == json.Delim('{') {
			named[key] = n
		} else {
			out = append(out, n)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(named)) {
		out = append(out, named[k])
	}
	return out
}

// testNodeListLocked is the test nodes in node id order; the caller holds
// s.mu.
func (s *Server) testNodeListLocked() []*testNode {
	out := make([]*testNode, 0, len(s.testNodes))
	for _, n := range s.testNodes {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].NodeID < out[j].NodeID })
	return out
}

// testCommands are the node commands a test node answers itself
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:331-333
// #handlerFor and its callers); every other node command takes the registry's
// route, where the node does not exist.
var testCommands = map[string]func(ctx context.Context, s *Server, c *call, n *testNode) (any, *protocol.Error){
	"get_node": func(_ context.Context, _ *Server, _ *call, n *testNode) (any, *protocol.Error) { return n, nil },
	"read_attribute": func(ctx context.Context, _ *Server, c *call, n *testNode) (any, *protocol.Error) {
		var a struct {
			AttributePath json.RawMessage `json:"attribute_path"`
		}
		if err := c.args(&a); err != nil {
			return nil, err
		}
		paths, ok := stringOrList(a.AttributePath)
		if !ok || len(paths) == 0 {
			return nil, invalidArgs(c.req.Command, "attribute_path must be a path or a list of paths")
		}
		out := map[string]json.RawMessage{}
		for _, p := range paths {
			// A wildcard path goes over every attribute; the paths are as
			// many as the client likes, so it is held to its presence.
			if err := ctx.Err(); err != nil {
				return nil, nodeError(c.req.Command, err)
			}
			if !strings.Contains(p, "*") {
				out[p] = n.Attributes[p]
				continue
			}
			wp, err := parsePath(p, 3, false)
			if err != nil {
				return nil, invalidArgs(c.req.Command, "%v", err)
			}
			for k, v := range n.Attributes {
				if pathMatches(wp, k) {
					out[k] = v
				}
			}
		}
		return out, nil
	},
	"read":      refuseTestRead,
	"subscribe": refuseTestRead,
	"write_attribute": func(_ context.Context, _ *Server, c *call, _ *testNode) (any, *protocol.Error) {
		var a struct {
			AttributePath *string `json:"attribute_path"`
		}
		if err := c.args(&a); err != nil {
			return nil, err
		}
		if a.AttributePath == nil {
			return nil, invalidArgs(c.req.Command, "attribute_path is required")
		}
		wp, err := parsePath(*a.AttributePath, 3, true)
		if err != nil || wp.Cluster == nil || wp.Element == nil {
			return nil, invalidArgs(c.req.Command, `write_attribute needs attribute_path as endpoint/cluster/attribute, each a number or "*"`)
		}
		if wp.Endpoint == nil {
			return nil, protocol.Errorf(protocol.InvalidArguments, "write_attribute to a test node needs a specific endpoint")
		}
		// Not written: matterjs-server answers success
		// (packages/ws-controller/src/controller/TestNodeCommandHandler.ts:191-203).
		var r writeResult
		r.Path.EndpointID, r.Path.ClusterID, r.Path.AttributeID = *wp.Endpoint, *wp.Cluster, *wp.Element
		return []writeResult{r}, nil
	},
	// Checked as for a node, then not written: matterjs-server answers success
	// (packages/ws-controller/src/controller/TestNodeCommandHandler.ts:205-211
	// at 8e5c5ea4).
	"write_atomic_attribute": func(_ context.Context, _ *Server, c *call, _ *testNode) (any, *protocol.Error) {
		_, w, perr := atomicWriteOf(c)
		if perr != nil {
			return nil, perr
		}
		return []writeResult{w.result(contract.StatusSuccess, nil)}, nil
	},
	"device_command": func(context.Context, *Server, *call, *testNode) (any, *protocol.Error) { return nil, nil },
	"batched_device_commands": func(_ context.Context, _ *Server, c *call, _ *testNode) (any, *protocol.Error) {
		var a struct {
			Commands []json.RawMessage `json:"commands"`
		}
		if err := c.args(&a); err != nil {
			return nil, err
		}
		if len(a.Commands) == 0 {
			return nil, invalidArgs(c.req.Command, "requires a non-empty commands list")
		}
		out := make([]batchedResult, len(a.Commands))
		return out, nil
	},
	"get_node_ip_addresses": func(context.Context, *Server, *call, *testNode) (any, *protocol.Error) { return testNodeAddresses, nil },
	"ping_node": func(_ context.Context, _ *Server, c *call, _ *testNode) (any, *protocol.Error) {
		var a pingArgs
		if err := c.args(&a); err != nil {
			return nil, err
		}
		res := make([]pingResult, 0, len(testNodeAddresses))
		for _, ip := range testNodeAddresses {
			res = append(res, pingResult{IP: ip, Reachable: true})
		}
		if a.Details {
			return res, nil
		}
		return pingMap(res), nil
	},
	"remove_node": func(_ context.Context, s *Server, _ *call, n *testNode) (any, *protocol.Error) {
		s.mu.Lock()
		// The node is looked up again under the lock: a concurrent
		// remove_node took it meanwhile, and one node_removed is all a
		// client hears. An interview may have stored a
		// copy in its place; that is the same node.
		if _, ok := s.testNodes[n.NodeID]; !ok {
			s.mu.Unlock()
			return nil, protocol.Errorf(protocol.NodeNotExists, "Node %d does not exist", n.NodeID)
		}
		defer s.topologyNodesChanged() // after the unlock below
		defer s.mu.Unlock()
		delete(s.testNodes, n.NodeID)
		s.recountLocked()
		frame := s.eventFrame("node_removed", n.NodeID)
		s.emitLocked(func(c *wsConn) { c.send.SendOrdered(frame, false) })
		return nil, nil
	},
	"interview_node": func(_ context.Context, s *Server, _ *call, n *testNode) (any, *protocol.Error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		// A stored test node is never written: answers encode it after
		// the lock is released (get_node, get_nodes, diagnostics), so the
		// interview stores a copy in its place. A node removed meanwhile
		// stays removed.
		if s.testNodes[n.NodeID] != n {
			return nil, nil
		}
		cp := *n
		// matterjs-server's form: ISO time, "Z" replaced by "000"
		// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:2293).
		cp.LastInterview, _ = json.Marshal(strings.Replace(time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), "Z", "000", 1))
		n = &cp
		s.testNodes[n.NodeID] = n
		frame := s.eventFrame("node_updated", n)
		s.emitLocked(func(c *wsConn) {
			c.send.SendCoalescable(nodeKey(datatype.NodeID(n.NodeID)), func() []byte { return frame })
		})
		return nil, nil
	},
}

func refuseTestRead(context.Context, *Server, *call, *testNode) (any, *protocol.Error) {
	return nil, protocol.Errorf(protocol.InvalidArguments, "read and subscribe are not supported for test nodes")
}

// pathMatches reports whether the node data key k is on the path p.
func pathMatches(p wirePath, k string) bool {
	parts := strings.Split(k, "/")
	if len(parts) != 3 {
		return false
	}
	match := func(want *uint32, s string) bool {
		if want == nil {
			return true
		}
		v, err := strconv.ParseUint(s, 10, 32)
		return err == nil && v == uint64(*want)
	}
	if p.Endpoint != nil {
		v, err := strconv.ParseUint(parts[0], 10, 16)
		if err != nil || v != uint64(*p.Endpoint) {
			return false
		}
	}
	return match(p.Cluster, parts[1]) && match(p.Element, parts[2])
}

// testNodeFor is the test node a node command addresses, when it addresses
// one: a node_id in the test range the server holds. A test id it does
// not hold is NodeNotExists.
func (s *Server) testNodeFor(c *call) (*testNode, bool, *protocol.Error) {
	if _, routed := testCommands[c.req.Command]; !routed {
		return nil, false, nil
	}
	var a nodeArg
	if perr := protocol.DecodeArgs(c.req.Command, c.req.Args, &a); perr != nil || a.NodeID == nil || !isTestNodeID(uint64(*a.NodeID)) {
		return nil, false, nil //nolint:nilerr // the command's own handler answers bad arguments
	}
	id := uint64(*a.NodeID)
	s.mu.Lock()
	n := s.testNodes[id]
	s.mu.Unlock()
	if n == nil {
		return nil, true, protocol.Errorf(protocol.NodeNotExists, "Node %d does not exist", id)
	}
	testNodeFound(c.req.Command)
	return n, true, nil
}

// testNodeFound runs between a test node's lookup and its command (a
// seam: a test holds two removals there, so both found the node).
var testNodeFound = func(command string) {}
