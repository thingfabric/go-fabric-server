// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"fmt"
	"strconv"
	"strings"

	"thingfabric.dev/go-fabric/datatype"
)

// wirePath is a parsed "endpoint/cluster/element" path; a nil part is a
// wildcard.
type wirePath struct {
	Endpoint *uint16
	Cluster  *uint32
	Element  *uint32
}

// The ids that also act as wildcards — matterjs-server's pathNumbersOf
// (packages/ws-controller/src/server/Converters.ts:675-690): 65535 as the
// endpoint, 4294967295 as the cluster or the element.
const (
	wildcardEndpoint = 0xFFFF
	wildcardID       = 0xFFFFFFFF
)

// parsePath parses an attribute or event path. Lenient is read_attribute's
// rule (packages/ws-controller/src/server/Converters.ts:675-725): a part that
// is not a decimal number reads as a wildcard. Strict is the rule of read,
// subscribe and write_attribute (docs/websockets_api.md:727-746): the path has
// segments parts, and each is "*" or decimal digits. A number outside the id
// range is an error either way.
func parsePath(path string, segments int, strict bool) (wirePath, error) {
	parts := strings.Split(path, "/")
	if strict {
		if len(parts) != segments {
			return wirePath{}, fmt.Errorf("path %q: want %d parts, each a number or \"*\"", path, segments)
		}
		for _, p := range parts {
			if p != "*" && !isDigits(p) {
				return wirePath{}, fmt.Errorf("path %q: %q is neither a number nor \"*\"", path, p)
			}
		}
	}
	var out wirePath
	for i := 0; i < segments && i < len(parts); i++ {
		p := parts[i]
		if !isDigits(p) {
			continue
		}
		v, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return wirePath{}, fmt.Errorf("invalid id in path %q: %s", path, p)
		}
		if i == 0 {
			switch {
			case v == wildcardEndpoint:
			case v > wildcardEndpoint:
				return wirePath{}, fmt.Errorf("invalid id in path %q: endpoint %d is out of range", path, v)
			default:
				e := uint16(v)
				out.Endpoint = &e
			}
			continue
		}
		switch {
		case v == wildcardID:
		case v > wildcardID:
			return wirePath{}, fmt.Errorf("invalid id in path %q: %d is out of range", path, v)
		default:
			id := uint32(v)
			if i == 1 {
				out.Cluster = &id
			} else {
				out.Element = &id
			}
		}
	}
	return out, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// attrKey is the node data key of an attribute: "endpoint/cluster/attribute",
// decimal (packages/ws-controller/src/server/Converters.ts:670-672).
func attrKey(endpoint datatype.EndpointNumber, cluster datatype.ClusterID, attribute datatype.AttributeID) string {
	return pathKey(endpoint, cluster, uint32(attribute))
}

// eventKey is the key of an event path, "endpoint/cluster/event", in
// attrKey's form.
func eventKey(endpoint datatype.EndpointNumber, cluster datatype.ClusterID, event datatype.EventID) string {
	return pathKey(endpoint, cluster, uint32(event))
}

func pathKey(endpoint datatype.EndpointNumber, cluster datatype.ClusterID, element uint32) string {
	return strconv.FormatUint(uint64(endpoint), 10) + "/" + strconv.FormatUint(uint64(cluster), 10) + "/" + strconv.FormatUint(uint64(element), 10)
}

// clusterKey is "endpoint/cluster", the key of a data version.
func clusterKey(endpoint datatype.EndpointNumber, cluster datatype.ClusterID) string {
	return strconv.FormatUint(uint64(endpoint), 10) + "/" + strconv.FormatUint(uint64(cluster), 10)
}
