package controllerapi_test

// Unit X3 of the phase-2 review: life-cycle flows of the controller half
// across a restart. Carried item (a), #75's rest: a node that failed to
// load (fabrictest.FailNodeLoad, go-fabric v0.31.0) cannot be removed
// through /ws.

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/topology"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/daemon"
	"thingfabric.dev/go-fabric-server/protocol"
)

// lifeRig is one controller half on a site controller configuration that
// survives a restart: the same storage directory and controller DB.
type lifeRig struct {
	t       *testing.T
	ctx     context.Context
	site    *fabrictest.Site
	dev     *fabrictest.Device
	base    controller.Config
	storage string
}

func newLifeRig(t *testing.T) *lifeRig {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: logger()})
	light, err := device.NewOnOffLight(device.Options{StableKey: device.StringKey("light:1"), Name: "light"},
		onoffdef.Declare{Initial: onoffdef.Patch{OnOff: new(false)}})
	if err != nil {
		t.Fatal(err)
	}
	dev := site.AddDevice(fabrictest.Topology{Bridged: []node.Endpoint{light}})
	base := site.ControllerConfig(fabrictest.ControllerOptions{Logger: logger()})
	return &lifeRig{t: t, ctx: ctx, site: site, dev: dev, base: base, storage: t.TempDir()}
}

// lifeRun is one start of the half: the server, its controller and a
// listening client; stop ends them in the daemon's order.
type lifeRun struct {
	api    *controllerapi.Server
	ctrl   *controller.Controller
	client *fsclient.Client
	stop   func()
}

func (r *lifeRig) start() *lifeRun {
	r.t.Helper()
	api, err := controllerapi.New(controllerapi.Options{Version: "test", GoFabricVersion: "v-test", Logger: logger(), StoragePath: r.storage})
	if err != nil {
		r.t.Fatal(err)
	}
	cfg := r.base
	cfg.HooksFor = api.Hooks
	var changes topology.Changes
	changes.Install(&cfg)
	ctrl, err := controller.New(r.ctx, cfg)
	if err != nil {
		r.t.Fatal(err)
	}
	topo := topology.New(ctrl, topology.Config{Changes: &changes, Clock: cfg.Clock})
	if err := api.Start(r.ctx, ctrl, controllerapi.Services{Topology: topo}); err != nil {
		r.t.Fatal(err)
	}
	srv := httptest.NewServer(daemon.Mux(api, "", "test"))
	c, err := fsclient.Dial(r.ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", fsclient.Options{})
	if err != nil {
		r.t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = c.Close()
		sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer scancel()
		api.Shutdown(sctx)
		srv.Close()
		topo.Close()
		_ = ctrl.Close(sctx)
	}
	r.t.Cleanup(stop)
	return &lifeRun{api: api, ctrl: ctrl, client: c, stop: stop}
}

// TestP2X3RemoveLoadFailedNode (#75's rest, decision 11): a node whose
// stored record fails to load is kept by the registry (client.ErrLoadFailed,
// found by its address) and hidden on /ws (owner decision 2026-11-27);
// remove_node of its node id must drop it (Registry.Forget, the owner's
// decision on #75 once a test path exists — fabrictest.FailNodeLoad,
// go-fabric v0.31.0). At the baseline remove_node answers NodeNotExists
// and the node and its rows stay for good.
func TestP2X3RemoveLoadFailedNode(t *testing.T) {
	r := newLifeRig(t)
	first := r.start()
	payload, err := r.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	n, err := first.client.CommissionWithCode(r.ctx, payload.QR, true)
	if err != nil {
		t.Fatalf("commission_with_code: %v", err)
	}
	addr := first.ctrl.Fabric().AddressOf(n.NodeID)
	local := first.ctrl.Registry().GetByAddress(addr)
	if local == nil {
		t.Fatal("the commissioned node is not in the registry")
	}
	id := local.ID()
	first.stop()

	fabrictest.FailNodeLoad(t, r.base, id)

	again := r.start()
	failed := again.ctrl.Registry().GetByAddress(addr)
	if failed == nil || !errors.Is(failed.LoadError(), client.ErrLoadFailed) {
		t.Fatalf("the restart did not keep a load-failed node: %v", failed)
	}
	// Hidden on /ws, as decided (docs/protocol.md, S16).
	if nodes, err := again.client.GetNodes(r.ctx, false); err != nil || len(nodes) != 0 {
		t.Fatalf("get_nodes %+v %v", nodes, err)
	}
	err = again.client.RemoveNode(r.ctx, n.NodeID)
	var perr *protocol.Error
	if errors.As(err, &perr) && perr.ErrorCode == protocol.NodeNotExists {
		t.Errorf("remove_node of the load-failed node %d answers NodeNotExists: an operator cannot drop it through /ws (#75)", n.NodeID)
	} else if err != nil {
		t.Errorf("remove_node: %v", err)
	}
	if again.ctrl.Registry().GetByAddress(addr) != nil {
		t.Errorf("the load-failed node %s is still in the registry after remove_node", id)
	}
}

// TestP2X3ProbeUnfilteredReadLeavesTheCache (a probe, held): without the
// server's own subscription a read_attribute with the default
// fabric_filtered false does not reach the controller's image — go-fabric
// stores nothing from an interaction whose fabric filter differs from the
// cache's (controller/client/structure.go:368-370 at v0.32.0, matter.js
// #mutateAttribute) — so get_node keeps the old value. matterjs-server
// reads unfiltered by default too (ControllerCommandHandler.ts:1278-1292 at
// 0bd06f22) over the same matter.js rule: parity, not a finding. It logs.
func TestP2X3ProbeUnfilteredReadLeavesTheCache(t *testing.T) {
	e := newEnv(t, envOptions{server: controllerapi.Options{DisableAutoSubscription: true}})
	n := e.commission()
	ep := e.lightEndpoint()
	key := fmt.Sprintf("%d/6/0", ep)
	if got, err := e.client.GetNode(e.ctx, n.NodeID); err != nil || got.Attributes[key] != false {
		t.Fatalf("get_node before: %v %v", got.Attributes[key], err)
	}
	if err := e.dev.Act(func(*node.Node) error { return e.light.OnOff().Set(onoffdef.Patch{OnOff: new(true)}) }); err != nil {
		t.Fatal(err)
	}
	v, err := e.client.ReadAttribute(e.ctx, n.NodeID, key)
	if err != nil || v[key] != true {
		t.Fatalf("read_attribute %s: %v %v", key, v, err)
	}
	got, err := e.client.GetNode(e.ctx, n.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Attributes[key] != true {
		cn := e.ctrl.Registry().GetByAddress(e.ctrl.Fabric().AddressOf(n.NodeID))
		var image string
		for _, x := range cn.Endpoints() {
			if x.Number() == ep {
				c := x.Cluster(6)
				val, _ := c.Decoded(0)
				ver, has := c.Version()
				image = fmt.Sprintf("image OnOff.onOff=%v, data version %d (known %v)", val, ver, has)
			}
		}
		t.Logf("get_node %s = %v after read_attribute answered true; the controller's %s", key, got.Attributes[key], image)
	}
}
