// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"testing"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
)

// TestEventDataTimestamp pins the event timestamp of the wire
// (matterjs-server's timestamp_type,
// packages/ws-controller/src/server/Converters.ts:768-779 at 8e5c5ea4): an
// absolute variant as it came, a resolved delta as the absolute time on its
// clock (epoch type 1, system type 0), anything else at reception time (type
// 2) — never a raw delta as a POSIX time.
func TestEventDataTimestamp(t *testing.T) {
	u := func(v uint64) *uint64 { return &v }
	cases := []struct {
		name     string
		e        client.EventData
		want     uint64
		wantType int
	}{
		{"epoch", client.EventData{EpochTimestamp: u(1764700000000), Timestamp: 1764700000000}, 1764700000000, 1},
		{"system", client.EventData{SystemTimestamp: u(5000), Timestamp: 5000}, 5000, 0},
		{
			"delta epoch resolved",
			client.EventData{DeltaEpochTimestamp: u(120), Timestamp: 120, ResolvedTimestamp: u(1764700000120)},
			1764700000120, 1,
		},
		{
			"delta system resolved",
			client.EventData{DeltaSystemTimestamp: u(30), Timestamp: 30, ResolvedTimestamp: u(5030)},
			5030, 0,
		},
	}
	for _, c := range cases {
		d := eventData(matter16, 1, &c.e)
		if d.Timestamp != c.want || d.TimestampType != c.wantType {
			t.Errorf("%s: timestamp %d type %d, want %d type %d", c.name, d.Timestamp, d.TimestampType, c.want, c.wantType)
		}
	}
	for _, e := range []client.EventData{
		{},
		{DeltaEpochTimestamp: u(120), Timestamp: 120},
		{DeltaSystemTimestamp: u(30), Timestamp: 30},
	} {
		before := uint64(time.Now().UnixMilli())
		d := eventData(matter16, 1, &e)
		after := uint64(time.Now().UnixMilli())
		if d.TimestampType != 2 || d.Timestamp < before || d.Timestamp > after {
			t.Errorf("unresolved %+v: timestamp %d type %d, want reception time in [%d, %d] type 2",
				e, d.Timestamp, d.TimestampType, before, after)
		}
	}
}
