// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
)

// fakePing answers the addresses in rtt and fails every other one as
// go-fabric's PingAddress fails a silent address, counting the attempts.
type fakePing struct {
	mu    sync.Mutex
	rtt   map[netip.AddrPort]time.Duration
	err   error // the error of an address not in rtt; ErrUnreachable when nil
	calls map[netip.AddrPort]int
}

func (f *fakePing) ping(_ context.Context, ap netip.AddrPort) (time.Duration, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[netip.AddrPort]int{}
	}
	f.calls[ap]++
	if d, ok := f.rtt[ap]; ok {
		return d, nil
	}
	if f.err != nil {
		return 0, f.err
	}
	return 0, fmt.Errorf("%w: %s", client.ErrUnreachable, ap)
}

func netAddr(s string) client.NetworkAddress {
	ap := netip.MustParseAddrPort(s)
	return client.NetworkAddress{IP: ap.Addr(), Port: ap.Port()}
}

// Two addresses, one silent: each answers its own outcome, the silent one
// after every attempt, the answering one after its first; a duplicate
// address is probed once.
func TestPingAddressesTwoAddressesOneSilent(t *testing.T) {
	live := netip.MustParseAddrPort("[fd00::2]:5540")
	silent := netip.MustParseAddrPort("[fd00::1]:5540")
	f := &fakePing{rtt: map[netip.AddrPort]time.Duration{live: 1500 * time.Microsecond}}
	addrs := []client.NetworkAddress{netAddr("[fd00::2]:5540"), netAddr("[fd00::1]:5540"), netAddr("[fd00::2]:5540")}
	res := pingAddresses(t.Context(), addrs, 3, time.Second, f.ping)
	if len(res) != 2 {
		t.Fatalf("results %+v, want one per distinct address", res)
	}
	s, l := res[0], res[1]
	if s.IP != "fd00::1" || s.Port != 5540 || s.Reachable || s.RoundTripMS != nil || s.Error == "" {
		t.Fatalf("silent %+v", s)
	}
	if l.IP != "fd00::2" || !l.Reachable || l.RoundTripMS == nil || *l.RoundTripMS != 1.5 || l.Error != "" {
		t.Fatalf("live %+v", l)
	}
	if f.calls[silent] != 3 || f.calls[live] != 1 {
		t.Fatalf("attempts %v, want 3 for the silent address and 1 for the live one", f.calls)
	}
	m := pingMap(res)
	if len(m) != 2 || m["fd00::1"] || !m["fd00::2"] {
		t.Fatalf("map %v", m)
	}
}

// An IP is reachable in the map when any of its ports answered.
func TestPingMapAnyPort(t *testing.T) {
	f := &fakePing{rtt: map[netip.AddrPort]time.Duration{netip.MustParseAddrPort("10.0.0.1:5541"): time.Millisecond}}
	res := pingAddresses(t.Context(), []client.NetworkAddress{netAddr("10.0.0.1:5540"), netAddr("10.0.0.1:5541")}, 1, time.Second, f.ping)
	if len(res) != 2 || res[0].Port != 5540 || res[0].Reachable || !res[1].Reachable {
		t.Fatalf("results %+v", res)
	}
	if m := pingMap(res); len(m) != 1 || !m["10.0.0.1"] {
		t.Fatalf("map %v", m)
	}
}

// A node without a session cannot answer a further attempt: one attempt,
// and the error names it.
func TestPingAddressesNoSession(t *testing.T) {
	f := &fakePing{err: client.ErrNoSession}
	ap := netip.MustParseAddrPort("[fd00::1]:5540")
	res := pingAddresses(t.Context(), []client.NetworkAddress{netAddr(ap.String())}, 5, time.Second, f.ping)
	if len(res) != 1 || res[0].Reachable || res[0].Error != client.ErrNoSession.Error() || f.calls[ap] != 1 {
		t.Fatalf("results %+v, attempts %v", res, f.calls)
	}
}

// No session: the session-opening read answers every address, reachable
// with its round trip when it succeeds, its error when it fails.
func TestPingFallbackNoSession(t *testing.T) {
	addrs := []client.NetworkAddress{netAddr("[fd00::1]:5540"), netAddr("10.0.0.1:5540")}
	reads := 0
	ok := func(context.Context) error { reads++; return nil }
	res := pingFallback(t.Context(), pingAddresses(t.Context(), addrs, 3, time.Second, (&fakePing{err: client.ErrNoSession}).ping), 3, time.Second, ok)
	if len(res) != 2 || reads != 1 {
		t.Fatalf("results %+v, reads %d, want 2 results from 1 read", res, reads)
	}
	for _, r := range res {
		if !r.Reachable || r.RoundTripMS == nil || *r.RoundTripMS < 0 || r.Error != "" || r.Port != 5540 {
			t.Fatalf("%+v: want reachable from the read", r)
		}
	}
	if m := pingMap(res); len(m) != 2 || !m["fd00::1"] || !m["10.0.0.1"] {
		t.Fatalf("map %v", m)
	}

	reads = 0
	failed := errors.New("read failed")
	bad := func(context.Context) error { reads++; return failed }
	res = pingFallback(t.Context(), pingAddresses(t.Context(), addrs, 2, time.Second, (&fakePing{err: client.ErrNoSession}).ping), 2, time.Second, bad)
	if reads != 2 {
		t.Fatalf("reads %d, want the attempts", reads)
	}
	for _, r := range res {
		if r.Reachable || r.RoundTripMS != nil || r.Error != failed.Error() {
			t.Fatalf("%+v: want the read's error", r)
		}
	}
	if m := pingMap(res); len(m) != 2 || m["fd00::1"] || m["10.0.0.1"] {
		t.Fatalf("map %v", m)
	}
}

// A silent address, a closed or an uncommissioned node is no missing
// session: no read, the results stay.
func TestPingFallbackOnlyForNoSession(t *testing.T) {
	addrs := []client.NetworkAddress{netAddr("[fd00::1]:5540")}
	for _, err := range []error{nil, client.ErrClosed, client.ErrNotCommissioned} {
		read := func(context.Context) error { t.Fatalf("read after %v", err); return nil }
		res := pingFallback(t.Context(), pingAddresses(t.Context(), addrs, 1, time.Second, (&fakePing{err: err}).ping), 1, time.Second, read)
		if len(res) != 1 || res[0].Reachable || res[0].Error == "" {
			t.Fatalf("%v: %+v", err, res)
		}
	}
}

// No address: an empty answer, as matterjs-server's for a node without one.
func TestPingAddressesNone(t *testing.T) {
	if res := pingAddresses(t.Context(), nil, 1, time.Second, (&fakePing{}).ping); len(res) != 0 {
		t.Fatalf("results %+v", res)
	}
	if m := pingMap(nil); len(m) != 0 {
		t.Fatalf("map %v", m)
	}
}

// The args: attempts 1 to 10, 1 when absent or not positive.
func TestPingArgsAttempts(t *testing.T) {
	for _, c := range []struct {
		in   *int
		want int
	}{{nil, 1}, {new(0), 1}, {new(-2), 1}, {new(3), 3}, {new(99), 10}} {
		if got := (pingArgs{Attempts: c.in}).attempts(); got != c.want {
			t.Fatalf("attempts(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}
