// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package daemon

import (
	"fmt"
	"math/rand/v2"
	"time"

	"thingfabric.dev/go-fabric/cluster/spec/basicinformation"
	"thingfabric.dev/go-fabric/cluster/spec/electricalpowermeasurement"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/refresh"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/cluster/custom/eve"
)

// The default and the bounds of --custom-cluster-poll-interval in seconds,
// matterjs-server's for its option of that name
// (packages/matter-server/src/cli.ts:35-37 at 8ceddf9a). 0, which it refuses,
// turns the reads off here.
const (
	defaultPollInterval = 60
	minPollInterval     = 60
	maxPollInterval     = 86_400
)

// eveVendor is Eve's vendor id
// (packages/ws-controller/src/controller/CustomClusterPoller.ts:23 at
// 8ceddf9a).
const eveVendor datatype.VendorID = 4874

// eveEnergy are the attributes of an Eve plug's consumption
// (packages/ws-controller/src/controller/CustomClusterPoller.ts:29-34 at
// 8ceddf9a).
var eveEnergy = []datatype.AttributeID{eve.AttrWatt, eve.AttrWattAccumulated, eve.AttrVoltage, eve.AttrCurrent}

// checkPollInterval refuses a --custom-cluster-poll-interval that is neither 0
// nor within its bounds.
func checkPollInterval(c Config) error {
	if s := c.CustomClusterPollInterval; s != 0 && (s < minPollInterval || s > maxPollInterval) {
		return fmt.Errorf("--custom-cluster-poll-interval (%s) %d, want %d to %d seconds, or 0 for no reads", env("custom-cluster-poll-interval"), s, minPollInterval, maxPollInterval)
	}
	return nil
}

// refreshRules are the attributes the controller reads again on a schedule,
// as the flags have it.
func refreshRules(c Config) []refresh.Rule {
	var rules []refresh.Rule
	if c.CustomClusterPollInterval != 0 {
		// The first round is 30 to 60 s after the first node, by chance, so
		// that several controllers started together spread out
		// (packages/ws-controller/src/controller/CustomClusterPoller.ts:62-63,
		// :141 at 8ceddf9a).
		first := refresh.MinFirst + rand.N(refresh.MinFirst) //nolint:gosec // a schedule, no secret
		rules = append(rules, eveRule(time.Duration(c.CustomClusterPollInterval)*time.Second, first))
	}
	if !c.DisableThreadTableRefresh {
		rules = append(rules, refresh.ThreadTables())
	}
	return rules
}

// eveRule reads the consumption of an Eve plug, which its firmware does not
// report, until it has the standard cluster in its place: the node's vendor is
// Eve, no endpoint has ElectricalPowerMeasurement, and each attribute is one
// the node has. Another vendor's node with Eve's cluster is left alone, a
// bridge that copies it for one.
//
// Mirrors matterjs-server
// packages/ws-controller/src/controller/CustomClusterPoller.ts:76-128 at
// 8ceddf9a (checkPolledAttributes).
func eveRule(interval, first time.Duration) refresh.Rule {
	return refresh.Rule{Name: "eve energy", Interval: interval, First: first, Select: func(n *client.Node) (paths []client.AttributePath) {
		info, _ := basicinformation.StateFrom(n.Endpoint(0).Cluster(basicinformation.ClusterID))
		if info.VendorId != eveVendor {
			return nil
		}
		for _, ep := range n.Endpoints() {
			if ep.Cluster(electricalpowermeasurement.ClusterID) != nil {
				return nil
			}
			for _, id := range eveEnergy {
				if _, ok := ep.Cluster(eve.ClusterID).Value(id); ok {
					paths = append(paths, client.AttributeAt(ep.Number(), eve.ClusterID, id))
				}
			}
		}
		return paths
	}}
}
