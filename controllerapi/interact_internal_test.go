// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"encoding/json"
	"maps"
	"math"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
)

// TestInteractionTimeoutBound pins interaction_timeout_ms against the
// time.Duration conversion: every value the JSON bound
// 2^53-1 admits gives a positive wait at least as long as the one asked
// for, or the longest a time.Duration holds; none wraps.
func TestInteractionTimeoutBound(t *testing.T) {
	for _, v := range []string{"9007199254740991", "9223372036855", "10000000000000", "9223372036854", "1", "0"} {
		d, perr := interactionTimeout("device_command", (*json.Number)(&v))
		if perr != nil {
			t.Fatalf("%s: %v", v, perr)
		}
		n, _ := json.Number(v).Int64()
		switch {
		case n == 0 && d != 0:
			t.Errorf("%s -> %v, want 0", v, d)
		case n > 0 && d <= 0:
			t.Errorf("%s -> %v, wrapped", v, d)
		case n > 0 && n <= math.MaxInt64/int64(time.Millisecond) && d != time.Duration(n)*time.Millisecond:
			t.Errorf("%s -> %v, want %v", v, d, time.Duration(n)*time.Millisecond)
		case n > math.MaxInt64/int64(time.Millisecond) && d != time.Duration(math.MaxInt64):
			t.Errorf("%s -> %v, want the longest time.Duration", v, d)
		}
	}
	for _, v := range []string{"9007199254740992", "-1", "1.5"} {
		if _, perr := interactionTimeout("device_command", (*json.Number)(&v)); perr == nil {
			t.Errorf("%s accepted", v)
		}
	}
}

// TestTimedTimeoutBound pins timed_request_timeout_ms to its 16-bit range.
func TestTimedTimeoutBound(t *testing.T) {
	for v, want := range map[string]time.Duration{"0": 0, "65535": 65535 * time.Millisecond} {
		if d, perr := timedTimeout("write_attribute", (*json.Number)(&v)); perr != nil || d != want {
			t.Errorf("%s: %v %v, want %v", v, d, perr, want)
		}
	}
	for _, v := range []string{"65536", "-1", "1e3", "9007199254740991"} {
		if _, perr := timedTimeout("write_attribute", (*json.Number)(&v)); perr == nil {
			t.Errorf("%s accepted", v)
		}
	}
}

// TestReportDataVersions: data_versions names every version the device
// stated, 0 included, and leaves out only one it did not state. read and
// subscription_report build their answer with the same reportData.
func TestReportDataVersions(t *testing.T) {
	version := func(v datatype.DataVersion) *datatype.DataVersion { return &v }
	d := newReportData()
	d.add(matter16, 1, &client.Report{Attributes: []client.AttributeData{
		{Path: client.AttributePath{Endpoint: 1, Cluster: 6}, DataVersion: version(0)},
		{Path: client.AttributePath{Endpoint: 1, Cluster: 8}, DataVersion: version(7)},
		{Path: client.AttributePath{Endpoint: 1, Cluster: 29}},
	}})
	if want := map[string]uint32{"1/6": 0, "1/8": 7}; !maps.Equal(d.DataVersions, want) {
		t.Fatalf("data_versions %v, want %v", d.DataVersions, want)
	}
}
