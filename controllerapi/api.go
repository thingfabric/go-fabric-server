// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

// Package controllerapi is the controller half of go-fabric-server: the
// WebSocket API at /ws, wire-compatible with matterjs-server's (schema 15,
// the python-matter-server contract Home Assistant's Matter integration
// speaks), over go-fabric's controller facade.
//
// The command set, the arguments, the results, the node data and the
// events have the shapes of matterjs-server's docs/websockets_api.md and
// of its packages/ws-controller/src/server/WebSocketControllerHandler.ts.
// The connection model is its too: server_info on connect, events only
// after start_listening has answered, the backpressure send path of
// protocol.Conn. Where a comment of this package names lines without a
// commit, they are matterjs-server's at 8e5c5ea4 (docs is its docs
// directory) or matter.js's at effbe2151.
//
// Lifecycle: [New] → build the controller with controller.Config's
// ManualStart → [Server.Observe] its registry → [Server.Start] → start the
// registry's nodes (client.Registry.Start) → serve [Server.ServeHTTP] at
// /ws → [Server.Shutdown]. The observers come before the nodes start: a
// registration sees a node's events from the moment it is made (go-fabric
// v0.36.0, controller/controller.go:138-145 at v0.36.0).
package controllerapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
	"thingfabric.dev/go-fabric/controller/ble"
	"thingfabric.dev/go-fabric/controller/camera"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/topology"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/node"
	model "thingfabric.dev/go-fabric/schema"

	"thingfabric.dev/go-fabric-server/internal/sealfile"
	"thingfabric.dev/go-fabric-server/protocol"
)

// Options configures a [Server].
type Options struct {
	// Version is go-fabric-server's version, for server_info's sdk_version.
	Version string
	// GoFabricVersion is the go-fabric module version, for sdk_version.
	GoFabricVersion string
	// MatterVersion is the Matter version of the controller Start gets, the
	// value of its controller.Config.Version (required): what is sent to a
	// group, whose members may differ, is written by it. A node's data and
	// what is sent to it go by the node's own version (client.Node.Version).
	MatterVersion controller.Version
	// StoragePath is the directory of the server's own settings
	// (server.json: credentials, the fabric label); "" keeps them in
	// memory.
	StoragePath string
	// DisableAutoSubscription is matterjs-server's
	// --disable-auto-subscription: new nodes are paired without the
	// server's own subscription, and subscribe/unsubscribe are available.
	DisableAutoSubscription bool
	// Sealer seals server.json at rest — the Wi-Fi passwords and Thread
	// datasets it holds — with the sealer of the controller's database
	// (controller.Config.Sealer, --seal-key-file, #85): a
	// file in clear is read and sealed when Start runs, after the
	// controller's database opened under the same key; one sealed under
	// another key fails New. PreviousSealer opens one sealed before a
	// rotation (--seal-key-previous-file), sealed again under Sealer at
	// Start. Without Sealer a sealed server.json fails New.
	Sealer, PreviousSealer node.Sealer
	// DefaultFabricLabel pins the fabric label; set_default_fabric_label
	// then succeeds without effect (--default-fabric-label).
	DefaultFabricLabel string
	// PairTimeout bounds a commissioning's search for the device when the
	// request names no discovery_timeout_s; 0 is
	// controller.DefaultPairTimeout, three minutes, matter.js's discovery
	// default. It does not bound the commissioning of a device that was
	// found (go-fabric#666).
	PairTimeout time.Duration
	// Logger receives the server's logs; nil discards them.
	Logger *slog.Logger
	// LogLevel is the level get_loglevel reports and set_loglevel changes;
	// nil is a fixed info.
	LogLevel *slog.LevelVar
	// Metrics receives the send path's metrics.
	Metrics protocol.Metrics
	// Conn overrides the backpressure defaults and the request budget of
	// each connection (tests).
	Conn protocol.ConnOptions
	// MaxInFlight bounds the requests a connection runs at once; 0 is 64.
	MaxInFlight int
	// MaxConnections bounds the /ws clients served at once; one more is
	// refused with 503 before the upgrade. 0 is DefaultMaxConnections.
	MaxConnections int
	// Vendors lists the vendor names of get_vendor_names; nil is the
	// production DCL's vendor records.
	Vendors VendorSource
	// Attestation decides a commissioning whose device attestation has
	// findings; the zero value is matterjs-server's rule (attestationPolicy):
	// a test certificate the trust store does not accept and any error-level
	// finding refuse, info and warning findings (a test Certification
	// Declaration) do not. An embedder that refuses every finding sets
	// Decide: attestation.Reject is the zero value.
	Attestation attestation.Policy
	// RegulatoryLocation and RegulatoryCountryCode are what every
	// commissioning tells a device with Wi-Fi or Thread about where it is
	// used (--regulatory-location, --country-code;
	// controller.PairOptions' fields of these names). nil is
	// [DefaultRegulatoryLocation] and "" [DefaultCountryCode]. New does not
	// check them.
	RegulatoryLocation    *controller.RegulatoryLocation
	RegulatoryCountryCode string
	// BLE is the Bluetooth LE central commission_with_code finds a device on
	// BLE through (--bluetooth-adapter or --bluetooth-proxy); nil commissions
	// over DNS-SD only, until SetBLE brings one.
	BLE ble.Central
	// Connections hears every /ws connection open and end, for the
	// server's own diagnostic report (kind server); nil hears none.
	Connections protocol.ConnObserver
}

// Server is the controller half. Its methods are safe for concurrent use.
type Server struct {
	opts Options
	// matter is Options.MatterVersion's profile.
	matter *model.VersionProfile
	log    *slog.Logger
	meter  *protocol.Meter
	cfg    *settingsStore

	backend atomic.Pointer[backendRef]
	// central is the BLE central in use (Options.BLE, SetBLE).
	central atomic.Pointer[ble.Central]

	// mu guards the node cache, the connections and their listening
	// flags; every event is emitted under it, so a start_listening that
	// holds it answers with a dump no event overtakes.
	mu    sync.Mutex
	nodes map[string]*nodeState // by the registry's local id
	// left are the nodes whose Decommissioned hook ran — the peer left our
	// fabric or a decommission removed it —, dropped from the cache at once,
	// as matterjs-server drops a node on its decommissioned event
	// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:1083-1089,
	// :2828-2849 at 8e5c5ea4): the registry deletes the node only after its
	// subscription ended (go-fabric client.Registry onLeave, deleteNode), and
	// no hook follows that deletion (#54). An entry goes once the registry no
	// longer holds the node.
	left    map[string]bool
	conns   map[*wsConn]struct{}
	history []any // the last node events, for diagnostics
	// nodeCount is len(nodes)+len(testNodes), kept by recountLocked: the
	// connections' cap reads it under their own lock, which a sender
	// takes while it holds mu (protocol.ConnOptions.Nodes).
	nodeCount atomic.Int64
	closing   bool

	// autoSubWaits are the enable_auto_subscription calls that wait for
	// their node's subscription (cmd_autosubscribe.go).
	autoSubMu    sync.Mutex
	autoSubWaits map[datatype.NodeID]map[autoSubscriptionWait]struct{}
	// autoSubIntents are the nodes whose subscription a command switches
	// now.
	autoSubIntents map[datatype.NodeID]*autoSubscriptionIntent

	dirtyMu  sync.Mutex
	dirty    map[string]bool
	wake     chan struct{}
	stop     chan struct{}
	loopDone chan struct{}
	started  atomic.Bool

	// testNodes are the nodes import_test_node imported, by node id
	// (testnodes.go); guarded by mu.
	testNodes map[uint64]*testNode

	// topoStop releases what Start registered on the services: the
	// subscribers of network_topology_updated, thread_diagnostics_updated and
	// diagnostic_report, and the test nodes' source; guarded by mu.
	topoStop []func()

	connSeq atomic.Uint64
	// active counts the /ws clients served, against MaxConnections.
	active  atomic.Int64
	labelMu sync.Mutex
	// atomicWrites are the server's open atomic writes (write_atomic_attribute).
	atomicWrites atomicLocks
	// applyMu serialises label changes (applyLabel): the store, the
	// fabric and the last push carry the label of the last change.
	applyMu sync.Mutex
	// labelOwner is the connection whose set_default_fabric_label owns
	// the label (docs/websockets_api.md:275-283).
	labelOwner *wsConn
	// labelCancel cancels the label push running (pushLabel); labelDone
	// is closed when it ended. Both guarded by labelMu.
	labelCancel context.CancelFunc
	labelDone   chan struct{}
	// labelPushes counts the pushes started (a test seam, export_test.go).
	labelPushes atomic.Int64
	// bg are the background pushes Shutdown waits for.
	bg sync.WaitGroup
	// life ends when Shutdown begins: work a call detaches from its
	// connection (a commissioning, resync_icd's restore) ends with it, so
	// the barrier's wait for the calls in flight is short (detached).
	life      context.Context
	endOfLife context.CancelFunc

	// camConns are the connections opted in for the camera's events, by
	// id (camera_events.go); camMu guards them, never under mu.
	camMu    sync.Mutex
	camConns map[string]*wsConn
	// rawSessions are the open sessions send_webrtc_provider_command and
	// device_command opened, by the connection each ends with (rawOpened); camMu guards
	// them.
	rawSessions map[sessionAt]*wsConn
	// rawLeftovers are the sessions of that kind whose connection went and
	// whose EndSession failed (retryRawEnds); camMu guards them.
	rawLeftovers map[sessionAt]rawLeftover
	// iceSends is the last camera_provide_ice_candidates of each open
	// session, closed when its sends are done (inSessionOrder); iceMu guards
	// it.
	iceMu    sync.Mutex
	iceSends map[sessionAt]chan struct{}
}

type backendRef struct {
	b       Backend
	topo    *topology.Service
	cam     *camera.Service
	ota     *otaService
	reports protocol.ReportSource
}

// Services are the controller's services the server answers from, each
// built over the same controller as the backend.
type Services struct {
	// Topology is the network graph of the controller's nodes (go-fabric
	// controller/topology, built with topology.New, its Changes installed
	// on the controller's configuration): get_network_topology answers
	// from it, and network_topology_updated follows it. Required.
	Topology *topology.Service
	// Camera is the controller side of cameras (go-fabric
	// controller/camera, built with camera.New over a controller with
	// controller.Config.Camera and TCP.Outgoing, its Reports installed and
	// its Observer the server's [Server.CameraObserver]): the camera_*
	// commands and send_webrtc_provider_command map onto it. A
	// backend without one does not offer those commands: they are left out
	// of capabilities and answered InvalidCommand naming the service.
	Camera *camera.Service
	// OTA is the controller's OTA push: check_node_update,
	// update_node and initiate_ota_upload map onto it, and the upload
	// route (OTAUploadHandler) stores into its image store. Nil is OTA
	// off (--disable-ota): the commands answer as matterjs-server with OTA
	// disabled. The server follows its manager (Manager.Observe) until
	// Shutdown.
	OTA *OTA
	// Reports are the diagnostic reports /ws serves : the controller's, which
	// go-fabric keeps, and the server's own kind; get_diagnostic_reports,
	// get_diagnostic_report and diagnose answer from it, and diagnostic_report
	// follows it. Nil leaves the three commands out of capabilities.
	Reports protocol.ReportSource
}

// DefaultMaxConnections is Options.MaxConnections' default: well above
// the clients a home runs (the Home Assistant integration, an admin page, a
// tool or two). Each client holds at most its request budget
// (protocol.DefaultRequestBudget, 32 MiB, its frames counted as decoded),
// the small-frame lane past it (protocol.SmallFrameSlots, 1 MiB of frames,
// decoded at most about 33 MiB), its reply ceiling
// (protocol.DefaultReplyCeiling, 16 MiB), a camera's signals
// (protocol.SignalCeiling, 1 MiB) and the frame its reader holds (up to 16
// MiB), so the cap bounds what /ws clients can hold to about
// 32 × 98 MiB ≈ 3 GiB; clients that send their requests one by one, as the
// Home Assistant integration does, hold a small part of it.
const DefaultMaxConnections = 32

// New returns a server; it loads the settings under opts.StoragePath.
func New(opts Options) (*Server, error) {
	matter, err := opts.MatterVersion.Profile()
	if err != nil {
		return nil, fmt.Errorf("controllerapi: Options.MatterVersion: %w", err)
	}
	if opts.PairTimeout <= 0 {
		opts.PairTimeout = controller.DefaultPairTimeout
	}
	if opts.MaxInFlight <= 0 {
		opts.MaxInFlight = 64
	}
	if opts.MaxConnections <= 0 {
		opts.MaxConnections = DefaultMaxConnections
	}
	if opts.Vendors == nil {
		opts.Vendors = dclVendors()
	}
	if opts.Attestation.Decide == nil && opts.Attestation.On == attestation.Reject {
		l := opts.Logger
		if l == nil {
			l = slog.New(slog.DiscardHandler)
		}
		opts.Attestation = attestationPolicy(l)
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	cfg, err := openSettings(opts.StoragePath, log, sealfile.Keys{Current: opts.Sealer, Previous: opts.PreviousSealer})
	if err != nil {
		return nil, err
	}
	life, endOfLife := context.WithCancel(context.Background())
	s := &Server{
		life: life, endOfLife: endOfLife,
		opts: opts, matter: matter, log: log, meter: protocol.NewMeter(opts.Metrics), cfg: cfg,
		nodes: map[string]*nodeState{}, left: map[string]bool{}, conns: map[*wsConn]struct{}{}, testNodes: map[uint64]*testNode{}, camConns: map[string]*wsConn{}, rawSessions: map[sessionAt]*wsConn{}, rawLeftovers: map[sessionAt]rawLeftover{}, iceSends: map[sessionAt]chan struct{}{},
		dirty: map[string]bool{}, wake: make(chan struct{}, 1), stop: make(chan struct{}), loopDone: make(chan struct{}),
	}
	s.central.Store(&opts.BLE)
	return s, nil
}

// SetBLE replaces the BLE central of the commissionings that start from now
// on, for a host whose radio comes up after the server: nil commissions over
// DNS-SD only. Every connection is told (server_info_updated,
// bluetooth_enabled). The central stays the caller's to close, once no
// commissioning uses it.
func (s *Server) SetBLE(central ble.Central) {
	s.central.Store(&central)
	s.broadcastServerInfo()
}

// ble is the BLE central in use; nil without one.
func (s *Server) ble() ble.Central { return *s.central.Load() }

// Observe registers the server's observers on the controller's node
// registry, one per event (go-fabric v0.36.0 replaced the per-node hook
// set, client.Hooks, by client.Registry's OnNode… registrations): a
// change refreshes the node's cache entry, a node event is forwarded as
// node_event, a decommission or a delete drops the node. stop ends them all; the
// registry's Close ends them too.
func (s *Server) Observe(reg *client.Registry) (stop func()) {
	mark := func(_ context.Context, n *client.Node) { s.markDirty(n.ID()) }
	heard := func(ctx context.Context, n *client.Node) {
		mark(ctx, n)
		s.retryRawEnds(ctx, n)
	}
	stops := []func(){
		reg.OnNodeEndpointInstalled(func(ctx context.Context, n *client.Node, _ *client.Endpoint) { mark(ctx, n) }),
		reg.OnNodeClusterInstalled(func(ctx context.Context, n *client.Node, _ *client.Endpoint, _ *client.Cluster) { mark(ctx, n) }),
		reg.OnNodeClusterReplaced(func(ctx context.Context, n *client.Node, _ *client.Endpoint, _ *client.Cluster) { mark(ctx, n) }),
		reg.OnNodeClusterDeleted(func(ctx context.Context, n *client.Node, _ *client.Endpoint, _ *client.Cluster) { mark(ctx, n) }),
		reg.OnNodeChanged(heard),
		reg.OnNodeConnectionStateChanged(func(ctx context.Context, n *client.Node, _ client.ConnectionState) { heard(ctx, n) }),
		reg.OnNodeSeeded(mark),
		reg.OnNodeCommissioned(mark),
		reg.OnNodeDecommissioned(func(_ context.Context, n *client.Node) {
			s.dropRawLeftovers(n.ID())
			s.decommissioned(n.ID())
		}),
		// A node forgotten on the web UI's pages is deleted, not decommissioned.
		reg.OnNodeDeleted(func(ctx context.Context, n *client.Node) {
			s.dropRawLeftovers(n.ID())
			mark(ctx, n)
		}),
		reg.OnNodeEvent(func(_ context.Context, n *client.Node, e client.RecordedEvent) {
			s.nodeEvent(n.Version(), n.ID(), e.EventData)
		}),
	}
	return func() {
		for _, f := range stops {
			f()
		}
	}
}

// Start binds the server to its controller and to its services (see
// [Services]): the node cache is built from the registry's nodes (no
// events for them), and changes are followed from then on. The server
// adds the imported test nodes to the topology as a source and sends its
// changes as network_topology_updated until Shutdown. The services stay
// the caller's to close, after Shutdown: the camera first (its Close ends
// the sessions the closing sockets did not release), then the topology.
func (s *Server) Start(ctx context.Context, b Backend, svc Services) error {
	if b == nil {
		return errors.New("controllerapi: Start needs a backend")
	}
	topo := svc.Topology
	if topo == nil {
		return errors.New("controllerapi: Start needs a topology service")
	}
	if svc.OTA != nil && (svc.OTA.Manager == nil || svc.OTA.Images == nil) {
		return errors.New("controllerapi: Services.OTA needs Manager and Images")
	}
	if !s.started.CompareAndSwap(false, true) {
		return errors.New("controllerapi: already started")
	}
	// The controller's database opened under Options.Sealer's key: a
	// server.json in clear, or under the previous key, is sealed now.
	if err := s.cfg.sealAtRest(); err != nil {
		// Nothing is bound yet: the server stays startable, and a
		// Shutdown does not wait for a loop that never ran.
		s.started.Store(false)
		return err
	}
	ref := &backendRef{b: b, topo: topo, cam: svc.Camera, reports: svc.Reports}
	if svc.OTA != nil {
		ref.ota = newOTAService(*svc.OTA, s.log)
	}
	s.backend.Store(ref)
	s.mu.Lock()
	for _, n := range b.Registry().Commissioned() {
		if st := s.snapshot(n, &nodeState{restored: true}); st != nil {
			s.nodes[n.ID()] = st
		}
	}
	s.recountLocked()
	threads := b.ThreadDiagnostics()
	s.topoStop = []func(){
		topo.OnChanged(s.topologyChanged), topo.AddSource(testNodeSource{s}),
		threads.OnBatch(func(batch controller.ThreadDiagnosticsBatch) { s.threadBatchChanged(threads, batch) }),
	}
	if svc.Reports != nil {
		// Released with the topology's at Shutdown: no diagnostic_report
		// after server_shutdown.
		s.topoStop = append(s.topoStop, svc.Reports.OnReport(s.reportKept))
	}
	s.mu.Unlock()
	if !s.opts.DisableAutoSubscription {
		s.switchStoredNodesOn(ctx, b.Registry().Commissioned())
	}
	go s.loop()
	s.applyMu.Lock()
	f := b.Fabric()
	if f != nil {
		s.adoptLabel(f)
	}
	if f != nil && f.CurrentLabel() != s.FabricLabel() {
		_ = s.pushLabel(context.WithoutCancel(ctx), s.FabricLabel())
	}
	s.applyMu.Unlock()
	return nil
}

func (s *Server) b() Backend {
	if r := s.backend.Load(); r != nil {
		return r.b
	}
	return nil
}

// topo is the topology service Start bound; nil before.
func (s *Server) topo() *topology.Service {
	if r := s.backend.Load(); r != nil {
		return r.topo
	}
	return nil
}

// cameraService is the camera service Start bound; nil before, and for
// a backend without one.
func (s *Server) cameraService() *camera.Service {
	if r := s.backend.Load(); r != nil {
		return r.cam
	}
	return nil
}

// NodeCount is the number of commissioned nodes the server knows, the
// imported test nodes included. It takes no lock.
func (s *Server) NodeCount() int { return int(s.nodeCount.Load()) }

// recountLocked updates nodeCount after nodes or testNodes changed; the
// caller holds s.mu.
func (s *Server) recountLocked() { s.nodeCount.Store(int64(len(s.nodes) + len(s.testNodes))) }

// Health is the controller half's state for GET /health: healthy once
// started and until shut down.
func (s *Server) Health() (healthy bool, nodes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started.Load() && !s.closing, len(s.nodes)
}

// Shutdown sends server_shutdown to every connection, waits until it is
// written (or ctx ends) and closes them; then the server stops following
// the controller. The controller itself is the caller's to close.
//
// It is a barrier: no connection is registered after it began, the calls
// in flight have ended when it returns (within ctx), and a label change
// after it is refused with [ErrServerClosed], so no push starts on a
// closing controller. Work a call detached from its connection — a
// commissioning, resync_icd's restore — is cancelled first, so the wait
// for the calls is short. A commissioning cut off here is given up as a
// caller's cancellation (go-fabric PairOptions.CommissionTimeout's doc):
// go-fabric expires the device's fail-safe, waiting at most 2 s, so the
// device rolls back and can be commissioned again; one past
// CommissioningComplete finishes. A removal in flight goes on until the registry
// closes, so the node's record says that it is unfinished.
func (s *Server) Shutdown(ctx context.Context) {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	s.closing = true
	s.endOfLife()
	stops := s.topoStop
	s.topoStop = nil
	frame := s.eventFrame("server_shutdown", struct{}{})
	conns := make([]*wsConn, 0, len(s.conns))
	for c := range s.conns {
		c.send.SendReliable(frame)
		conns = append(conns, c)
	}
	s.mu.Unlock()
	// The topology subscriber and the test nodes' source go first: no
	// network_topology_updated after server_shutdown.
	for _, stop := range stops {
		stop()
	}
	// The connections close at once: each ends its camera sessions
	// within ctx (cameraReleased).
	var closing sync.WaitGroup
	for _, c := range conns {
		closing.Go(func() {
			_ = c.send.Flush(ctx)
			c.close(ctx, websocket.StatusGoingAway, "server shutting down")
		})
	}
	closing.Wait()
	// The OTA push: no event followed and no upload reservation after
	// the sockets closed; the manager is the controller's to close.
	if o := s.otaService(); o != nil {
		o.close()
	}
	s.labelMu.Lock()
	if s.labelCancel != nil {
		s.labelCancel()
	}
	s.labelMu.Unlock()
	s.bg.Wait()
	s.atomicWrites.close()
	if s.started.Load() {
		close(s.stop)
		select {
		case <-s.loopDone:
		case <-ctx.Done():
		}
	}
}

// ServeHTTP serves one WebSocket connection of the controller half.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	closing := s.closing
	s.mu.Unlock()
	if closing || !s.started.Load() {
		http.Error(w, "server is not running", http.StatusServiceUnavailable)
		return
	}
	// A slot is taken before the upgrade and given back when the
	// connection ends; one beyond the cap costs no WebSocket.
	if n := s.active.Add(1); n > int64(s.opts.MaxConnections) {
		s.active.Add(-1)
		s.log.Warn("fabricserver.ws.refused", slog.String("remote", r.RemoteAddr), slog.Int("max_connections", s.opts.MaxConnections))
		http.Error(w, "too many connections: at most "+strconv.Itoa(s.opts.MaxConnections)+" clients at once", http.StatusServiceUnavailable)
		return
	}
	defer s.active.Add(-1)
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(16 << 20)
	c := s.newConn(r.Context(), ws, r.RemoteAddr)
	if c == nil {
		// Shutdown began after the check above: no connection is served
		// after it.
		_ = ws.Close(websocket.StatusGoingAway, "server shutting down")
		return
	}
	// The request's context ends with the connection; the release of its
	// camera sessions keeps its values, not its end.
	defer c.closeSubs()
	defer c.close(context.WithoutCancel(r.Context()), websocket.StatusNormalClosure, "")
	rec := protocol.ConnRecord{Half: "/ws", ID: c.id, Remote: r.RemoteAddr, UserAgent: protocol.UserAgentOf(r.Header.Get("User-Agent")), Opened: time.Now()}
	if obs := s.opts.Connections; obs != nil {
		obs.ConnOpened(r.Context(), rec)
		defer func(ctx context.Context) {
			// The server closed it when close ran before run returned
			// (Shutdown) or the half is shutting down.
			s.mu.Lock()
			closing := s.closing
			s.mu.Unlock()
			obs.ConnClosed(ctx, rec, protocol.EndOf(time.Now(), c.readErr(), c.send.Terminated(), closing || c.closed.Load()))
		}(context.WithoutCancel(r.Context()))
	}
	c.run(r.Context())
}

// newConn registers a connection over ws; nil once Shutdown began, which
// closes only the connections registered before it.
func (s *Server) newConn(ctx context.Context, ws *websocket.Conn, remote string) *wsConn {
	id := "ws" + strconv.FormatUint(s.connSeq.Add(1), 10)
	opts := s.opts.Conn
	opts.ID, opts.Meter, opts.Logger, opts.Nodes = id, s.meter, s.log, &s.nodeCount
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil
	}
	c := &wsConn{
		s: s, id: id, ws: ws, remote: remote, send: protocol.NewConn(ctx, protocol.WebSocket(ws), opts),
		subs: map[subKey]*ownedSub{}, done: make(chan struct{}),
	}
	s.conns[c] = struct{}{}
	return c
}

// lingering is ctx's values on a context that ends d after ctx does.
func lingering(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	lctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(d, cancel) })
	return lctx, func() { stop(); cancel() }
}

// detachedFrom is ctx's values on a context that ends after timeout or
// with life.
func detachedFrom(ctx, life context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	stop := context.AfterFunc(life, cancel)
	return dctx, func() { stop(); cancel() }
}

func (s *Server) vendors(ctx context.Context) (map[datatype.VendorID]string, error) {
	return s.opts.Vendors(ctx)
}
