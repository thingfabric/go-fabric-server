// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/thread"
)

// TestDamagedDatasetShowsNothing: a network name whose length byte is too
// large reaches into the key behind it. Whatever the remaining bytes read as,
// neither the log attributes nor the summary holds a byte of the key.
func TestDamagedDatasetShowsNothing(t *testing.T) {
	const name = "Ab"
	for _, key := range []string{"KKKKKKKKKKKKKKKK", "\xf1\xf2\xf3\xf4\xf1\xf2\xf3\xf4\xf1\xf2\xf3\xf4\xf1\xf2\xf3\xf4", strings.Repeat("K\x00", 8), strings.Repeat("\x03\x01", 8)} {
		for _, typ := range []thread.TLVType{thread.TLVNetworkKey, thread.TLVPSKc} {
			for extra := 1; extra <= 14; extra++ {
				blob, err := thread.EncodeTLVs([]thread.TLV{
					{Type: thread.TLVExtPANID, Value: []byte{1, 2, 3, 4, 5, 6, 7, 8}},
					{Type: thread.TLVNetworkName, Value: []byte(name)},
					{Type: typ, Value: []byte(key)},
				})
				if err != nil {
					t.Fatal(err)
				}
				blob[11] += byte(extra) // the name's length, behind ten bytes of ExtPANID and its type
				d := datasetIdentity(blob)
				if d != (DatasetIdentity{Damaged: true}) && d != (DatasetIdentity{Unreadable: true}) {
					t.Errorf("%d too long before %v %q: %+v", extra, typ, key, d)
				}
				if got := threadSummary(threadCredential{ID: "x", Dataset: hex.EncodeToString(blob)}); len(got) != 2 || got["damaged"] == got["unreadable"] {
					t.Errorf("%d too long: summary %v", extra, got)
				}
				if got := d.attrs("thread_"); len(got) != 1 {
					t.Errorf("%d too long: log %v", extra, got)
				}
			}
		}
	}
}

func TestDatasetWellFormed(t *testing.T) {
	nameTLV := func(s string) thread.TLV { return thread.TLV{Type: thread.TLVNetworkName, Value: []byte(s)} }
	pan := thread.TLV{Type: thread.TLVPANID, Value: []byte{1, 2}}
	unknown := thread.TLV{Type: 200, Value: []byte{1}}
	for _, c := range []struct {
		name string
		tlvs []thread.TLV
		ok   bool
	}{
		{"a name with a space and an umlaut", []thread.TLV{nameTLV("K\u00fcche 2"), pan}, true},
		{"unknown TLVs twice", []thread.TLV{nameTLV("a"), unknown, unknown}, true},
		{"16 bytes", []thread.TLV{nameTLV(strings.Repeat("a", 16))}, true},
		{"17 bytes", []thread.TLV{nameTLV(strings.Repeat("a", 17))}, false},
		{"invalid UTF-8", []thread.TLV{nameTLV("a\xff")}, false},
		{"a control character", []thread.TLV{nameTLV("a\x05")}, false},
		{"a field twice", []thread.TLV{pan, nameTLV("a"), pan}, false},
		{"a short PSKc", []thread.TLV{{Type: thread.TLVPSKc, Value: []byte{1}}}, false},
	} {
		blob, err := thread.EncodeTLVs(c.tlvs)
		if err != nil {
			t.Fatal(err)
		}
		if d := datasetIdentity(blob); d.Unreadable || d.Damaged == c.ok {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
}

// TestNewerThan: the order of two datasets of a network, the invalid
// timestamp below every valid one, and what the warning says apart.
func TestNewerThan(t *testing.T) {
	at := func(ts uint64) DatasetIdentity { return DatasetIdentity{ExtPANID: "AA", ActiveTimestamp: &ts} }
	const second = 1 << 16
	for _, c := range []struct {
		older, newer uint64
		says         []string
	}{
		{second, 4 * second, []string{"active timestamp 1)", "active timestamp 4)"}},
		{4 * second, 4*second + 2, []string{"64-bit value 262144)", "64-bit value 262146)"}},
		{4 * second, 4*second + 1, []string{"64-bit value 262144)", "64-bit value 262145)"}},
		{math.MaxUint64, 0, []string{"no valid active timestamp)", "active timestamp 0)"}},
	} {
		o, n := at(c.older), at(c.newer)
		if !n.newerThan(o) || o.newerThan(n) || o.newerThan(o) {
			t.Errorf("order of %d and %d", c.older, c.newer)
		}
		got := (&staleDataset{id: "a", newerID: "b", dataset: o, newest: n}).String()
		for _, want := range append(c.says, "same Extended PAN ID AA") {
			if !strings.Contains(got, want) {
				t.Errorf("warning %q lacks %q", got, want)
			}
		}
	}
	m := map[string]any{}
	at(math.MaxUint64).addTo(m)
	if attrs := at(math.MaxUint64).attrs(""); len(m) != 0 || strings.Contains(fmt.Sprint(attrs), "timestamp") {
		t.Errorf("the invalid timestamp is shown: %v %v", m, attrs)
	}
}
