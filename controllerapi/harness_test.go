// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/camera"
	"thingfabric.dev/go-fabric/controller/camera/cameratest"
	"thingfabric.dev/go-fabric/controller/softwareupdate"
	"thingfabric.dev/go-fabric/controller/topology"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/surface"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/daemon"
	"thingfabric.dev/go-fabric-server/internal/otastore"
	"thingfabric.dev/go-fabric-server/protocol"
)

// env is one test's site, server and client.
type env struct {
	t     *testing.T
	site  *fabrictest.Site
	light *device.OnOffLight
	// thermostat is the site's thermostat with Presets, with
	// envOptions.thermostat.
	thermostat *device.Thermostat
	dev        *fabrictest.Device
	api        *controllerapi.Server
	url        string
	// httpURL is the API listener's (daemon.Mux).
	httpURL string
	ctx     context.Context
	// uploadDir is the uploads' staging directory, with envOptions.ota.
	uploadDir string
	// otaImages is the OTA push's image store, with envOptions.ota.
	otaImages *softwareupdate.Images
	client    *fsclient.Client
	ctrl      *controller.Controller
	cam       *camera.Service
	// camera is the site's camera and port, with envOptions.camera:
	// go-fabric's test camera (controller/camera/cameratest).
	camera *cameratest.Camera
	port   *cameratest.Port
	// subscribed: the server subscribes to a commissioned node itself
	// (Options.DisableAutoSubscription unset), so the node becomes
	// available on its own.
	subscribed bool
}

type envOptions struct {
	server controllerapi.Options
	token  string
	// noDial skips the client connection.
	noDial bool
	// configure edits the controller's configuration.
	configure func(*controller.Config)
	// camera adds a camera beside the light (cameratest): the site
	// runs on loopback sockets then, since the camera's offers need the
	// device's TCP.
	camera bool
	// noCameraService starts the server without its camera service.
	noCameraService bool
	// onEvicted, when set, runs on the eviction path before the server
	// hears of an evicted stream — before the start that evicted it
	// allocates again.
	onEvicted func(camera.StreamEvicted)
	// backend, when set, wraps the controller the server is started on.
	backend func(controllerapi.Backend) controllerapi.Backend
	// beforeStart, when set, runs right before the harness's Start, with
	// what that Start is given.
	beforeStart func(*controllerapi.Server, controllerapi.Backend, controllerapi.Services)
	// topologyDebounce is the topology service's debounce; 0 is its
	// default.
	topologyDebounce time.Duration
	// ota starts the server with the OTA push: the
	// controller's update manager over a file-backed image store under
	// otaDir (t.TempDir() when empty), test and local images allowed, no
	// ledger; otaConfig configures it further.
	ota       bool
	otaDir    string
	otaConfig func(*controllerapi.OTA)
	// otaProductionOnly runs the OTA push without test images
	// (AllowTestImages off: the daemon without --enable-test-net-dcl);
	// local images stay offered (AllowLocalImages).
	otaProductionOnly bool
	// httpServer edits the API listener's server before it starts (the
	// daemon's timeouts).
	httpServer func(*http.Server)
	// device edits the device's node configuration (an OTA requestor).
	device func(*node.Config)
	// surface are the surface policies the light is composed under; device
	// sets the node's to the same. Their version is the devices', 1.6 when
	// empty; the controller is at 1.6.
	surface surface.Policies
	// reports is Services.Reports: the diagnostic report source.
	reports protocol.ReportSource
	// thermostat adds a thermostat with Presets (PRES) beside the light:
	// a device that takes atomic writes (go-fabric cluster/thermo).
	thermostat bool
	// bridged adds a device beside the light.
	bridged node.Endpoint
}

func logger() *slog.Logger {
	if os.Getenv("FABRIC_SERVER_TEST_LOG") != "" {
		return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	return slog.New(slog.DiscardHandler)
}

func newEnv(t *testing.T, o envOptions) *env {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	siteLog := watchStall(t)
	if o.surface.Version == "" {
		o.surface.Version = surface.Matter16
	}
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: siteLog, Loopback: o.camera, Version: o.surface.Version})
	light, err := device.NewOnOffLight(ctx, device.Options{StableKey: device.StringKey("light:1"), Name: "light", Surface: o.surface},
		onoffdef.Declare{Initial: onoffdef.Patch{OnOff: new(false)}})
	if err != nil {
		t.Fatal(err)
	}
	top := fabrictest.Topology{Bridged: []node.Endpoint{light}}
	var thermostat *device.Thermostat
	if o.thermostat {
		thermostat = presetThermostat(ctx, t)
		top.Bridged = append(top.Bridged, thermostat)
	}
	if o.bridged != nil {
		top.Bridged = append(top.Bridged, o.bridged)
	}
	var (
		cam  *cameratest.Camera
		port *cameratest.Port
	)
	if o.camera {
		if cam, err = cameratest.New(cameratest.Options{}); err != nil {
			t.Fatal(err)
		}
		port = cam.Port()
		top.Bridged = append(top.Bridged, cam.Device())
		top.Configure = func(cfg *node.Config) { cfg.Network.TCP = node.TCPConfig{Incoming: true} }
	}
	if edit := o.device; edit != nil {
		prev := top.Configure
		top.Configure = func(cfg *node.Config) {
			if prev != nil {
				prev(cfg)
			}
			edit(cfg)
		}
	}
	dev := site.AddDevice(top)
	if o.server.Version == "" {
		o.server.Version = "test"
	}
	if o.server.GoFabricVersion == "" {
		o.server.GoFabricVersion = "v-test"
	}
	if o.server.Logger == nil {
		o.server.Logger = logger()
	}
	// The site's devices carry test certificates, which the site's trust
	// store accepts; their test Certification Declaration is an info
	// finding the server's policy proceeds on.
	if o.server.StoragePath == "" {
		o.server.StoragePath = t.TempDir()
	}
	o.server.MatterVersion = surface.Matter16
	api, err := controllerapi.New(o.server)
	if err != nil {
		t.Fatal(err)
	}
	// The daemon's own composition on the site (go-fabric v0.12.1,
	// Site.ControllerConfig): controller.New with the site's network,
	// DNS-SD and clock, the server's observers on the registry before the
	// nodes start (ManualStart, Registry().Start after api.Start), the
	// camera side with outgoing TCP.
	cfg := site.ControllerConfig(fabrictest.ControllerOptions{Logger: siteLog})
	cfg.ManualStart, cfg.Version, cfg.Label = true, surface.Matter16, api.StartLabel()
	if o.configure != nil {
		o.configure(&cfg)
	}
	cfg.Camera = &controller.CameraConfig{}
	cfg.TCP = controller.TCPConfig{Outgoing: true}
	var (
		otaStore  *otastore.Store
		otaImages *softwareupdate.Images
	)
	if o.ota {
		if o.otaDir == "" {
			o.otaDir = filepath.Join(t.TempDir(), "ota")
		}
		if otaStore, err = otastore.Open(o.otaDir); err != nil {
			t.Fatal(err)
		}
		otaImages = softwareupdate.NewImages(softwareupdate.ImagesConfig{Blobs: otaStore, Logger: logger()})
		cfg.OTA = &controller.OTAConfig{Images: otaImages, AllowTestImages: !o.otaProductionOnly, AllowLocalImages: true}
	}
	controllerapi.RegisterClusters()
	ctrl, err := controller.New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	api.Observe(ctrl.Registry())
	topo := topology.New(ctrl, topology.Config{Clock: cfg.Clock, Debounce: o.topologyDebounce})
	observer := api.CameraObserver()
	if hook, forward := o.onEvicted, observer.StreamEvicted; hook != nil {
		observer.StreamEvicted = func(ctx context.Context, ev camera.StreamEvicted) {
			hook(ev)
			forward(ctx, ev)
		}
	}
	svc, err := camera.New(ctx, ctrl, camera.Config{Observer: observer, Logger: logger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		_ = svc.Close(cctx)
		topo.Close()
		_ = ctrl.Close(cctx)
	})
	services := controllerapi.Services{Topology: topo, Camera: svc, Reports: o.reports}
	if o.noCameraService {
		services.Camera = nil
	}
	if o.ota {
		services.OTA = &controllerapi.OTA{Manager: ctrl.SoftwareUpdates(), Images: otaImages, UploadDir: otaStore.UploadDir()}
		if o.otaConfig != nil {
			o.otaConfig(services.OTA)
		}
	}
	var backend controllerapi.Backend = ctrl
	if o.backend != nil {
		backend = o.backend(ctrl)
	}
	if o.beforeStart != nil {
		o.beforeStart(api, backend, services)
	}
	if err := api.Start(ctx, backend, services); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.Registry().Start(ctx); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(daemon.Mux(api, nil, o.token))
	if o.httpServer != nil {
		o.httpServer(srv.Config)
	}
	srv.Start()
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		api.Shutdown(sctx)
		srv.Close()
	})
	e := &env{t: t, site: site, light: light, thermostat: thermostat, dev: dev, api: api, ctrl: ctrl, cam: svc, camera: cam, port: port, url: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws", httpURL: srv.URL, ctx: ctx, subscribed: !o.server.DisableAutoSubscription, otaImages: otaImages}
	if otaStore != nil {
		e.uploadDir = otaStore.UploadDir()
	}
	if !o.noDial {
		e.client = e.dial(fsclient.Options{Token: o.token})
	}
	return e
}

func (e *env) dial(o fsclient.Options) *fsclient.Client {
	e.t.Helper()
	c, err := fsclient.Dial(e.ctx, e.url, o)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = c.Close() })
	return c
}

// commission pairs the site's light through commission_with_code with its
// QR code and returns the node data the command answered — with the
// server's own subscription, once the node is primed (waitPrimed).
func (e *env) commission() fsclient.Node {
	e.t.Helper()
	payload, err := e.dev.Node().SetupPayload()
	if err != nil {
		e.t.Fatal(err)
	}
	qr := payload.QR
	n, err := e.client.CommissionWithCode(e.ctx, qr, true)
	if err != nil {
		e.t.Fatalf("commission_with_code: %v", err)
	}
	if e.subscribed {
		e.waitPrimed(n.NodeID)
	}
	return n
}

// waitPrimed waits until the server's entry of the node is primed. The
// commissioning answers before the node's subscription is up: the node is
// already available then (Reconnecting counts, #81), but a change it
// reports before the server saw it Connected is sent as node_updated only,
// never as attribute_updated (cache.go nodeState.primed,
// docs/websockets_api.md:2170), so a test that waits for attribute_updated
// first waits for this (#78). get_node refreshes the node's entry, so the
// poll also primes it.
func (e *env) waitPrimed(nodeID uint64) {
	e.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		got, err := e.client.GetNode(e.ctx, nodeID)
		if err == nil && got.Available && e.api.Primed(datatype.NodeID(nodeID)) {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("node %d not primed: %+v %v", nodeID, got, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// thermostatEndpoint is the thermostat's endpoint number on the site
// device.
func (e *env) thermostatEndpoint() uint16 {
	ep, ok := e.thermostat.EndpointNumber()
	if !ok {
		e.t.Fatal("the thermostat has no endpoint")
	}
	return uint16(ep)
}

// lightEndpoint is the light's endpoint number on the site device.
func (e *env) lightEndpoint() uint16 {
	ep, ok := e.light.EndpointNumber()
	if !ok {
		e.t.Fatal("the light has no endpoint")
	}
	return uint16(ep)
}

// waitEvent waits for an event of name that match accepts.
func (e *env) waitEvent(c *fsclient.Client, name string, match func(json.RawMessage) bool) json.RawMessage {
	e.t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case ev := <-c.Events():
			if ev.Event == name && (match == nil || match(ev.Data)) {
				return ev.Data
			}
		case <-timeout:
			e.t.Fatalf("no %s event", name)
			return nil
		}
	}
}

func decode(t *testing.T, raw json.RawMessage, v any) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

// stallDump is how long an environment may live before watchStall writes every
// goroutine and the site's debug log to stderr. A test on the simulated site
// takes seconds; in CI a commissioning occasionally runs into the
// environment's two-minute deadline (#140). The dump is taken while the
// stalled goroutines still wait, before the deadline unwinds them.
var stallDump = 60 * time.Second

// watchStall arms the stall dump for t's environment and returns the
// logger the environment's site and controller log to: at debug level
// into a buffer the dump prints, so a stalled commissioning shows what
// discovery and the device did, while a passing test prints nothing.
// FABRIC_SERVER_TEST_LOG keeps logger's live output. t's end disarms it.
func watchStall(t *testing.T) *slog.Logger {
	t.Helper()
	if os.Getenv("FABRIC_SERVER_TEST_LOG") != "" {
		return logger()
	}
	name := t.Name()
	buf := &lockedBuffer{}
	timer := time.AfterFunc(stallDump, func() {
		_, _ = os.Stderr.WriteString("=== stall dump " + name + " begin\n")
		_ = pprof.Lookup("goroutine").WriteTo(os.Stderr, 2)
		_, _ = os.Stderr.WriteString("=== stall log " + name + "\n")
		buf.writeTo(os.Stderr)
		_, _ = os.Stderr.WriteString("=== stall dump " + name + " end\n")
	})
	t.Cleanup(func() { timer.Stop() })
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// lockedBuffer is a log buffer several goroutines write to.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) writeTo(w io.Writer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, _ = b.buf.WriteTo(w)
}

// matter16 are the policies the devices of the tests are composed under.
var matter16 = surface.Policies{Version: surface.Matter16}
