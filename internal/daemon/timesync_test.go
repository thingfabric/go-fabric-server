// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	tsdef "thingfabric.dev/go-fabric/cluster/spec/timesynchronization"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-fabric-server/internal/version"
)

// TestTimeSync: a device gets the time as it is commissioned with
// --enable-time-sync alone, and a time zone only where --time-zone names one.
func TestTimeSync(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		cfg  Config
		time bool
		zone string
	}{
		"default":             {Config{}, false, ""},
		"a zone alone":        {Config{TimeZone: "Europe/Berlin"}, false, ""},
		"the time":            {Config{EnableTimeSync: true}, true, ""},
		"the time and a zone": {Config{EnableTimeSync: true, TimeZone: "Europe/Berlin"}, true, "Europe/Berlin"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: slog.New(slog.DiscardHandler)})
			dev := site.AddDevice(fabrictest.Topology{Configure: func(cfg *node.Config) {
				cfg.TimeSynchronization = node.TimeSynchronizationFeatures{
					Features: tsdef.FeatureTimeZone,
					// The device has no time of its own.
					PlatformTime: func() (tsdef.TimeSourceEnum, tsdef.GranularityEnum) {
						return tsdef.TimeSourceNone, tsdef.GranularityNoTimeGranularity
					},
				}
				cfg.Surface = surface.Policies{Version: matterVersion, Extensions: surface.NewExtensions("BD-chip-TimeSynchronization-Features")}
			}})
			cfg := site.ControllerConfig(fabrictest.ControllerOptions{})
			if err := controllerFlags(&cfg, tc.cfg, slog.New(slog.DiscardHandler)); err != nil {
				t.Fatal(err)
			}
			ctrl, err := controller.New(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ctrl.Close(context.Background()) }()
			payload, err := dev.Node().SetupPayload()
			if err != nil {
				t.Fatal(err)
			}
			n, err := ctrl.Pair(ctx, controller.ByCode(payload.QR), controller.PairOptions{OnAttestationFailure: attestation.Policy{On: attestation.Accept}})
			if err != nil {
				t.Fatal(err)
			}
			paths := []client.AttributePath{client.AttributeAt(0, tsdef.ClusterID, tsdef.AttrGranularity), client.AttributeAt(0, tsdef.ClusterID, tsdef.AttrTimeZone)}
			if _, err := n.Read(ctx, client.ReadRequest{Attributes: paths, IncludeKnownVersions: true}); err != nil {
				t.Fatal(err)
			}
			st, _ := tsdef.StateFrom(n.Endpoint(0).Cluster(tsdef.ClusterID))
			if got := st.Granularity == tsdef.GranularityMillisecondsGranularity; got != tc.time {
				t.Errorf("the device has the time: %v (%v), want %v", got, st.Granularity, tc.time)
			}
			zone := ""
			if len(st.TimeZone) > 0 && st.TimeZone[0].Name != nil {
				zone = *st.TimeZone[0].Name
			}
			if zone != tc.zone {
				t.Errorf("the device's zone is %q, want %q", zone, tc.zone)
			}
		})
	}
}

// TestTimeConfig: the build's date is the floor, and a name that is no zone is
// refused, the host's own zone included.
func TestTimeConfig(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	was := version.BuildDate
	defer func() { version.BuildDate = was }()
	for date, want := range map[string]time.Time{"unknown": {}, "2026-12-01T10:00:00Z": time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)} {
		version.BuildDate = date
		got, err := timeConfig(Config{EnableTimeSync: true}, log)
		if err != nil || !got.Service || !got.Source.Floor.Equal(want) || got.Source.Location != nil {
			t.Errorf("built %s: %+v, %v, want the floor %v", date, got, err, want)
		}
	}
	for _, zone := range []string{"Local", "Europe/Nowhere", "null", "../etc/passwd"} {
		if _, err := timeConfig(Config{TimeZone: zone}, log); err == nil || !strings.Contains(err.Error(), "--time-zone (FABRIC_SERVER_TIME_ZONE)") {
			t.Errorf("%s: %v", zone, err)
		}
	}
}
