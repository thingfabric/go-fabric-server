// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"slices"
	"testing"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
)

// TestEndpointStatuses: one status per endpoint in the order of their first
// appearance, an endpoint's first failure with its own cluster status.
func TestEndpointStatuses(t *testing.T) {
	st := func(ep datatype.EndpointNumber, status contract.Status, cluster ...uint8) client.WriteStatus {
		s := client.WriteStatus{Path: client.AttributePath{Endpoint: ep, HasEndpoint: true}}
		s.Status = status
		if len(cluster) > 0 {
			s.ClusterStatus = &cluster[0]
		}
		return s
	}
	type entry struct{ ep, status, cluster int }
	for name, c := range map[string]struct {
		in   client.WriteStatuses
		want []entry
	}{
		"none":                     {nil, nil},
		"list accepted":            {client.WriteStatuses{st(1, 0), st(1, 0), st(1, 0)}, []entry{{1, 0, -1}}},
		"second element refused":   {client.WriteStatuses{st(1, 0), st(1, 0), st(1, 0x87, 3), st(1, 0x01, 4)}, []entry{{1, 0x87, 3}}},
		"emptying refused":         {client.WriteStatuses{st(1, 0x7e), st(1, 0)}, []entry{{1, 0x7e, -1}}},
		"several endpoints, mixed": {client.WriteStatuses{st(2, 0), st(1, 0x88), st(2, 0x87)}, []entry{{2, 0x87, -1}, {1, 0x88, -1}}},
	} {
		var got []entry
		for _, s := range endpointStatuses(c.in) {
			e := entry{int(s.Path.Endpoint), int(s.Status), -1}
			if s.ClusterStatus != nil {
				e.cluster = int(*s.ClusterStatus)
			}
			got = append(got, e)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
