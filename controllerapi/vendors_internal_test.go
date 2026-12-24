// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"context"
	"errors"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/datatype"
)

// TestCachedVendorsBackoff pins get_vendor_names offline: a failed ledger
// fetch is remembered for vendorsRetry, so calls in between answer from the
// snapshot without fetching again; after it the ledger is asked again, and its
// answer is kept for vendorsTTL.
func TestCachedVendorsBackoff(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	fetches := 0
	fail := true
	src := cachedVendors(map[datatype.VendorID]string{0xFFF1: "Test"}, func(context.Context) (map[datatype.VendorID]string, error) {
		fetches++
		if fail {
			return nil, errors.New("offline")
		}
		return map[datatype.VendorID]string{4874: "Ledger"}, nil
	}, func() time.Time { return now })
	ctx := context.Background()
	for range 3 {
		if m, err := src(ctx); err != nil || m[0xFFF1] != "Test" {
			t.Fatalf("offline: %v %v", m, err)
		}
	}
	if fetches != 1 {
		t.Fatalf("%d fetches while the ledger is offline, want 1 per %v", fetches, vendorsRetry)
	}
	now = now.Add(vendorsRetry)
	fail = false
	if m, err := src(ctx); err != nil || m[4874] != "Ledger" || m[0xFFF1] != "Test" || fetches != 2 {
		t.Fatalf("after the retry interval: %v %v, %d fetches", m, err, fetches)
	}
	now = now.Add(vendorsTTL - time.Second)
	if _, err := src(ctx); err != nil || fetches != 2 {
		t.Fatalf("within the TTL: %v, %d fetches", err, fetches)
	}
	// Without a snapshot the failure is the answer, still fetched once.
	fetches = 0
	empty := cachedVendors(map[datatype.VendorID]string{}, func(context.Context) (map[datatype.VendorID]string, error) {
		fetches++
		return nil, errors.New("offline")
	}, func() time.Time { return now })
	for range 2 {
		if _, err := empty(ctx); err == nil {
			t.Fatal("no vendors and no error")
		}
	}
	if fetches != 1 {
		t.Fatalf("%d fetches without a snapshot, want 1", fetches)
	}
}
