// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric-ui/fabricui/gofabric"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/ble"
	"thingfabric.dev/go-fabric/controller/camera"
	"thingfabric.dev/go-fabric/controller/refresh"
	"thingfabric.dev/go-fabric/controller/topology"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/controllerapi"
)

// controllerHalf is the controller with its half of the API: one start's worth
// of it. open builds it whole or leaves nothing behind, so a start that failed
// for a reason that can pass is simply made again.
type controllerHalf struct {
	api     *controllerapi.Server
	ctrl    *controller.Controller
	topo    *topology.Service
	ota     *otaWiring
	reports fabricui.DiagnosticReportSource
	codes   bool
	log     *slog.Logger

	// hooks are the pages' event stream of the last source.
	mu    sync.Mutex
	hooks *gofabric.Hooks

	stops []stopStep
}

// stopStep is one stop of a half, in the order they were opened.
type stopStep struct {
	name string
	stop func(context.Context) error
}

// opened adds the stop of what was just opened.
func (h *controllerHalf) opened(name string, stop func(context.Context) error) {
	h.stops = append(h.stops, stopStep{name, stop})
}

// close ends everything in the reverse order of its opening, within td.
func (h *controllerHalf) close(td *teardown) {
	for _, s := range slices.Backward(h.stops) {
		td.step(s.name, s.stop)
	}
}

// noContext is a stop that takes no context.
func noContext(stop func()) func(context.Context) error {
	return func(context.Context) error { stop(); return nil }
}

// source is the controller pages' source, with its own event stream hooks in
// place of the one's before: what it takes at its making (the Bluetooth central)
// is the state now.
func (h *controllerHalf) source() fabricui.ControllerSource {
	h.mu.Lock()
	defer h.mu.Unlock()
	hooks := gofabric.NewHooks()
	src := controllerSource(h.ctrl, h.topo, h.api, hooks, h.ota.imageStore(), h.codes, h.reports, h.log)
	if h.hooks != nil {
		h.hooks.Close()
	}
	h.hooks = hooks
	return src
}

// closeHooks stops the hooks' node_updated timers and their topology
// subscription, before the controller goes (gofabric.Hooks.Close).
func (h *controllerHalf) closeHooks() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.hooks != nil {
		h.hooks.Close()
	}
}

// checkController checks the controller half's settings before anything opens.
func checkController(c Config) error {
	if c.VendorID > 0xFFFF {
		return fmt.Errorf("--vendor-id %d is above 0xFFFF", c.VendorID)
	}
	if err := errors.Join(checkRegulatory(c), checkPollInterval(c), checkProbePort(c), checkFabricLabel(c), checkOTAFlags(c)); err != nil {
		return err
	}
	if _, err := timeZone(c); err != nil {
		return err
	}
	if c.Controller || c.Trust != "" {
		if _, err := trustMode(c); err != nil {
			return err
		}
	}
	if err := checkInterfaces(c); err != nil && !passing(err) {
		return err
	}
	if c.MaxConnections < 0 {
		return fmt.Errorf("--max-connections %d is negative", c.MaxConnections)
	}
	if c.ControllerDiagnosticsCapacity < 0 {
		return fmt.Errorf("--controller-diagnostics-capacity %d is negative", c.ControllerDiagnosticsCapacity)
	}
	return nil
}

// openController starts the controller half. Its Bluetooth central comes on its
// own (controllerapi.Server.SetBLE).
func openController(ctx context.Context, c Config, seal *sealing, lvl *slog.LevelVar, log *slog.Logger) (_ *controllerHalf, err error) {
	if err := seal.usable(); err != nil {
		return nil, err
	}
	if err := checkInterfaces(c); err != nil {
		return nil, err
	}
	trust, err := trustStore(ctx, c, log)
	if err != nil {
		return nil, err
	}
	// server.json under the keys before the database is touched: one
	// under a third key is refused before Reseal rewrites
	// fabric-server.db; controllerapi.New opens it
	// again below.
	if err := seal.checkFile(filepath.Join(c.StoragePath, controllerapi.SettingsFile)); err != nil {
		return nil, seal.explain(err)
	}
	h := &controllerHalf{codes: c.ControllerKeepOnboardingCodes, log: log}
	defer func() {
		if err != nil {
			td := newTeardown(ctx, halfShutdownBudget, log)
			h.close(td) //nolint:contextcheck // the stop outlives ctx
			td.release()
		}
	}()
	// The controller's database through go-fabric's opener
	// (controller.OpenDB, since v0.12.1): no SQLite driver of our own.
	dbPath := filepath.Join(c.StoragePath, controllerStore)
	_, statErr := os.Stat(dbPath)
	db, err := controller.OpenDB(dbPath)
	if err != nil {
		return nil, err
	}
	h.opened("the controller's database", func(context.Context) error { return db.Close() })
	if err := seal.resealController(ctx, db, dbPath, statErr == nil, func(ctx context.Context, previous node.Sealer) error {
		old, err := controller.New(ctx, controller.Config{
			Version: matterVersion, DB: db, Attestation: trust, Listen: c.MatterListen,
			VendorID: datatype.VendorID(c.VendorID), Logger: log, ManualStart: true, Sealer: previous, //nolint:gosec // checkController
		})
		if err != nil {
			return err
		}
		return old.Close(ctx)
	}); err != nil {
		return nil, err
	}
	// server.json opens under the key; a success marks
	// nothing as opened, since a clear file proves no key.
	ledger := dclClient(c, log)
	apiOpts := controllerOptions(c, log, lvl, seal, ledger)
	apiOpts.Connections = connObserver(c.reports)
	if h.api, err = controllerapi.New(apiOpts); err != nil {
		return nil, seal.explain(err)
	}
	cfg := controller.Config{
		Version: matterVersion,
		DB:      db, Attestation: trust, Listen: c.MatterListen,
		VendorID: datatype.VendorID(c.VendorID), Label: h.api.StartLabel(), Logger: log, //nolint:gosec // checkController
		// The nodes start once every observer is registered on the
		// registry (Registry().Start below): a registration sees a
		// node's events from the moment it is made (go-fabric
		// controller/controller.go:138-145 at v0.36.1; before v0.36.1
		// that Start started no stored node, go-fabric #729).
		ManualStart:         true,
		KeepOnboardingCodes: c.ControllerKeepOnboardingCodes,
		Sealer:              seal.sealer(),
	}
	if err := controllerFlags(&cfg, c, log); err != nil {
		return nil, err
	}
	controllerTelemetry(&cfg, c)
	// The OTA push: the update manager and the provider
	// on the controller's own identity, over the file-backed image
	// store and the ledger client get_vendor_names shares. Images can be
	// fetched and uploaded again, so a store that does not open costs the
	// updates, not the devices.
	h.ota, err = openOTA(c, ledger, log)
	if err != nil {
		c.parts.set(partOTA, partFailed, fmt.Errorf("%w: the controller runs without updates, as with --disable-ota, until the daemon is restarted", err))
	} else if h.ota != nil {
		c.parts.set(partOTA, partServing, nil)
		cfg.OTA = h.ota.config
	}
	// The controller side of cameras, always on, as matterjs-server
	// composes its camera controller endpoint unconditionally
	// (packages/ws-controller/src/controller/ControllerNode.ts:147 at
	// 8e5c5ea4): the controller serves
	// the Camera Controller endpoint with its requestor, and opens
	// outgoing TCP, which camera.New requires and which falls back to
	// UDP for a peer without TCP (go-fabric
	// controller/controller.go:225-227, :236-240 at v0.32.0).
	cfg.Camera = &controller.CameraConfig{}
	cfg.TCP = controller.TCPConfig{Outgoing: true}
	controllerapi.RegisterClusters()
	h.ctrl, err = controller.New(ctx, cfg)
	if err := seal.explain(err); err != nil {
		return nil, fmt.Errorf("controller: %w", err)
	}
	h.opened("the controller", h.ctrl.Close)
	seal.storeOpened(dbPath)
	h.opened("the pages' event stream", noContext(h.closeHooks))
	// The half's observers first, so a node's changes reach /ws
	// before the services built below see them.
	h.opened("the controller's observers", noContext(h.api.Observe(h.ctrl.Registry())))
	// The network graph of the nodes (go-fabric controller/topology,
	// matterjs-server's packages/ws-controller/src/controller/
	// NetworkTopologyService.ts at 8e5c5ea4): built with or without
	// --web, get_network_topology needs it; topology.New observes the
	// controller's registry itself (go-fabric v0.36.0). Its Close detaches
	// it from the registry and cancels a refresh in flight.
	h.topo = topology.New(h.ctrl, topology.Config{})
	h.opened("the network graph", noContext(h.topo.Close))
	// The values the nodes do not report, read again on a schedule
	// (refreshRules).
	h.opened("the scheduled reads", refresh.New(h.ctrl, refresh.Config{Rules: refreshRules(c), Logger: log}).Close)
	cam, err := camera.New(ctx, h.ctrl, camera.Config{Observer: h.api.CameraObserver(), Logger: log})
	if err != nil {
		return nil, fmt.Errorf("camera: %w", err)
	}
	// The camera service ends the sessions the closing sockets did not
	// release (api.Shutdown closes every socket first).
	h.opened("the camera service", cam.Close)
	// The controller's diagnostic reports, one source for /ws and the
	// pages, with the server's section in each and its own kind.
	c.reports.addSections(h.ctrl)
	h.reports = controllerReports(h.ctrl, c.reports)
	if err := h.api.Start(ctx, h.ctrl, controllerapi.Services{Topology: h.topo, Camera: cam, OTA: h.ota.services(h.ctrl), Reports: wireReports{h.reports}}); err != nil {
		return nil, err
	}
	// The daemon's stop shuts it down before everything else (shutdownHalves);
	// this is a start's that fails below.
	h.opened("the controller half's clients", func(ctx context.Context) error { h.api.Shutdown(ctx); return nil })
	// Every observer is registered: the commissioned nodes start.
	if err := h.ctrl.Registry().Start(ctx); err != nil {
		return nil, fmt.Errorf("controller: %w", err)
	}
	return h, nil
}

// controllerPart is the controller half across its starts, and the Bluetooth
// central, which comes up on its own.
type controllerPart struct {
	open    func(context.Context) (*controllerHalf, error)
	surface *apiSurface
	// changed is told that source answers something else.
	changed func()

	// mu is held while the half opens, by the central's arrival and by a
	// backup of its store.
	mu      sync.Mutex
	half    atomic.Pointer[controllerHalf]
	central ble.Central
	ended   bool
}

// attempt opens the half and serves it: the part's attempt.
func (p *controllerPart) attempt(ctx context.Context) error {
	if err := p.bring(ctx); err != nil {
		return err
	}
	p.changed()
	return nil
}

func (p *controllerPart) bring(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ended {
		return errPartGone
	}
	h, err := p.open(ctx)
	if err != nil {
		return err
	}
	if p.central != nil {
		h.api.SetBLE(p.central)
	}
	p.half.Store(h)
	p.surface.api.Store(h.api)
	return nil
}

// setCentral hands the half its Bluetooth central, now or once it is up.
func (p *controllerPart) setCentral(central ble.Central) error {
	p.mu.Lock()
	if p.ended {
		p.mu.Unlock()
		_ = closeCentral(central)
		return errPartGone
	}
	p.central = central
	if h := p.half.Load(); h != nil {
		h.api.SetBLE(central)
	}
	p.mu.Unlock()
	p.changed()
	return nil
}

// source is the controller pages' source; nil while the half is not up.
func (p *controllerPart) source() fabricui.ControllerSource {
	if h := p.half.Load(); h != nil {
		return h.source()
	}
	return nil
}

// close closes the central, which the controller commissions over, before the
// half. One that still opens is left to its attempt, which the daemon's stop
// cancelled.
func (p *controllerPart) close(td *teardown) {
	td.step("the Bluetooth central", func(ctx context.Context) error {
		if !lockWithin(ctx, &p.mu) {
			return fmt.Errorf("the controller's start still runs: %w", ctx.Err())
		}
		p.ended = true
		central := p.central
		p.mu.Unlock()
		return closeCentral(central)
	})
	if h := p.half.Load(); h != nil {
		h.close(td)
	}
}

// closeCentral closes a Bluetooth central that can be closed.
func closeCentral(central ble.Central) error {
	if cl, ok := central.(io.Closer); ok {
		return cl.Close()
	}
	return nil
}
