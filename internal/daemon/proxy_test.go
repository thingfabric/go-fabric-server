// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"thingfabric.dev/go-fabric/ble/esphome"
	"thingfabric.dev/go-fabric/ble/esphome/esphometest"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/ble"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/controllerapi"
)

// testKey is an API encryption key: base64 of 32 bytes.
var testKey = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))

// stubProxyCentral replaces newProxyCentral for one test and records the
// proxies it was asked for.
func stubProxyCentral(t *testing.T, c ble.Central, err error) *[][]esphome.Proxy {
	t.Helper()
	var asked [][]esphome.Proxy
	prev := newProxyCentral
	newProxyCentral = func(_ context.Context, proxies []esphome.Proxy, _ esphome.Options) (ble.Central, error) {
		asked = append(asked, proxies)
		return c, err
	}
	t.Cleanup(func() { newProxyCentral = prev })
	return &asked
}

// TestBluetoothProxyFlag: --bluetooth-proxy appends one proxy per use,
// host[:port][,key]; an empty address is refused; the flag's text names
// no key.
func TestBluetoothProxyFlag(t *testing.T) {
	c, err := ParseFlags([]string{"--bluetooth-proxy", "proxy-office.local"}, io.Discard)
	if err != nil || len(c.BluetoothProxies) != 1 || c.BluetoothProxies[0] != (esphome.Proxy{Addr: "proxy-office.local"}) {
		t.Fatalf("one: %+v %v", c.BluetoothProxies, err)
	}
	c, err = ParseFlags([]string{"--bluetooth-proxy", "proxy-office.local," + testKey, "--bluetooth-proxy", "10.0.0.42:6053"}, io.Discard)
	if err != nil || len(c.BluetoothProxies) != 2 ||
		c.BluetoothProxies[0] != (esphome.Proxy{Addr: "proxy-office.local", Key: testKey}) ||
		c.BluetoothProxies[1] != (esphome.Proxy{Addr: "10.0.0.42:6053"}) {
		t.Fatalf("several: %+v %v", c.BluetoothProxies, err)
	}
	if got := (*proxyList)(&c.BluetoothProxies).String(); got != "proxy-office.local 10.0.0.42:6053" || strings.Contains(got, testKey) {
		t.Fatalf("String %q", got)
	}
	if _, err := ParseFlags([]string{"--bluetooth-proxy", ",key"}, io.Discard); err == nil || !strings.Contains(err.Error(), "no address") {
		t.Fatalf("bad spec: %v", err)
	}
	// The environment supplies one proxy when the flag is not given.
	t.Setenv("FABRIC_SERVER_BLUETOOTH_PROXY", "proxy-env.local")
	c, err = ParseFlags(nil, io.Discard)
	if err != nil || len(c.BluetoothProxies) != 1 || c.BluetoothProxies[0].Addr != "proxy-env.local" {
		t.Fatalf("env: %+v %v", c.BluetoothProxies, err)
	}
}

// TestBluetoothProxyWired: --bluetooth-proxy opens the proxies' central and
// the controller half's Options.BLE carries it; both backends is a start-up
// error; a proxy's refusal names the flag.
func TestBluetoothProxyWired(t *testing.T) {
	fake := &fakeCentral{}
	asked := stubProxyCentral(t, fake, nil)
	adapters := stubCentral(t, &fakeCentral{}, nil)
	log := slog.New(slog.DiscardHandler)
	proxies := []esphome.Proxy{{Addr: "a.local", Key: testKey}, {Addr: "b.local:6054"}}

	c, err := bleCentral(t.Context(), Config{BluetoothProxies: proxies}, log)
	if err != nil || c != fake {
		t.Fatalf("proxies: %v %v", c, err)
	}
	if len(*asked) != 1 || len((*asked)[0]) != 2 || (*asked)[0][0] != proxies[0] || len(*adapters) != 0 {
		t.Fatalf("asked %v, adapters %v", *asked, *adapters)
	}
	api, err := controllerapi.New(controllerOptions(Config{StoragePath: t.TempDir()}, log, new(slog.LevelVar), nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := api.PairOptions().BLE; got != nil {
		t.Fatalf("a central before one opened: %v", got)
	}
	api.SetBLE(c)
	if api.PairOptions().BLE != fake {
		t.Fatalf("the pairings' central %v, want the proxies'", api.PairOptions().BLE)
	}

	if _, err := bleCentral(t.Context(), Config{BluetoothProxies: proxies, BluetoothAdapter: "0"}, log); err == nil || !strings.Contains(err.Error(), "one BLE backend") {
		t.Fatalf("both backends: %v", err)
	}
	if len(*asked) != 1 || len(*adapters) != 0 {
		t.Fatalf("both backends opened %v %v", *asked, *adapters)
	}

	stubProxyCentral(t, nil, esphome.ErrInvalidKey)
	if _, err := bleCentral(t.Context(), Config{BluetoothProxies: proxies}, log); !errors.Is(err, esphome.ErrInvalidKey) || !strings.HasPrefix(err.Error(), "--bluetooth-proxy: ") {
		t.Fatalf("refusal: %v", err)
	}
}

// TestRunWithBothBackends: with both BLE backends given neither opens, and the
// controller serves without Bluetooth.
func TestRunWithBothBackends(t *testing.T) {
	asked := stubProxyCentral(t, &fakeCentral{}, nil)
	r := startDaemon(t, Config{Controller: true, BluetoothAdapter: "0", BluetoothProxies: []esphome.Proxy{{Addr: "a.local"}}})
	if p := r.part(partBluetooth); p.State != partFailed || !strings.Contains(p.Reason, "one BLE backend") || len(*asked) != 0 {
		t.Fatalf("%+v (opened %v)", p, *asked)
	}
}

// wifiDriver is a Wi-Fi driver that joins every network it is given.
type wifiDriver struct {
	mu       sync.Mutex
	connects []string
}

func (w *wifiDriver) ScanNetworks(_ context.Context, ssid []byte) (status uint8, debugText string, results []contract.WiFiScanResult) {
	return 0, "", []contract.WiFiScanResult{{SSID: bytes.Clone(ssid), BSSID: make([]byte, 6), Channel: 6}}
}

func (w *wifiDriver) ConnectNetwork(_ context.Context, ssid, credentials []byte) (status uint8, debugText string, errorValue int32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.connects = append(w.connects, string(ssid)+"/"+string(credentials))
	return 0, "", 0
}

// proxyCentral is the daemon's central (esphome.NewCentral, as
// newProxyCentral opens it) over go-fabric's fake proxy, with the
// encryption key, in front of the site device's BLE side
// (fabrictest.Device.BLE: its BTP sessions are served by the device's
// bridge; go-fabric ble/esphome's commission_test.go is the pattern).
func proxyCentral(t *testing.T, dev *fabrictest.Device) ble.Central {
	t.Helper()
	p := dev.BLE()
	f, err := esphometest.New(esphometest.Options{Key: testKey}, p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	c, err := newProxyCentral(t.Context(), []esphome.Proxy{{Addr: f.Addr(), Key: testKey}}, esphome.Options{Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.(io.Closer).Close() })
	return c
}

// TestCommissionThroughProxy: the daemon's composition with the proxies'
// central — server_info and the pages' status report BLE, and
// commission_with_code pairs a Wi-Fi device over BLE through the proxy
// (PASE over BTP, the network provisioned, CASE on the site's network).
func TestCommissionThroughProxy(t *testing.T) {
	drv := &wifiDriver{}
	e := newPagesEnvWith(t, Config{WebAdmin: true}, func(cfg *node.Config) {
		cfg.Network.WiFi = &node.WiFi{Driver: drv}
	}, func(dev *fabrictest.Device) ble.Central { return proxyCentral(t, dev) })

	var info struct {
		BluetoothEnabled bool `json:"bluetooth_enabled"`
		BLEProxyEnabled  bool `json:"ble_proxy_enabled"`
	}
	if err := e.ws.Call(e.ctx, "server_info", nil, &info); err != nil || !info.BluetoothEnabled || info.BLEProxyEnabled {
		t.Fatalf("server_info %+v, %v", info, err)
	}
	var st struct {
		Capabilities struct {
			BLE bool `json:"ble"`
		} `json:"capabilities"`
	}
	e.json(http.MethodGet, "/controller/status", "", http.StatusOK, &st)
	if !st.Capabilities.BLE {
		t.Fatalf("status %+v", st)
	}

	if err := e.ws.Call(e.ctx, "set_wifi_credentials", map[string]any{"ssid": "lab", "credentials": "secret12"}, nil); err != nil {
		t.Fatal(err)
	}
	payload, err := e.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	code := payload.Manual
	n, err := e.ws.CommissionWithCode(e.ctx, code, false)
	if err != nil {
		t.Fatalf("commission_with_code through the proxy: %v", err)
	}
	waitWSEvent(t, e.ws, "node_added")
	drv.mu.Lock()
	if len(drv.connects) != 1 || drv.connects[0] != "lab/secret12" || n.NodeID == 0 {
		drv.mu.Unlock()
		t.Fatalf("driver connects %q, node %d", drv.connects, n.NodeID)
	}
	drv.mu.Unlock()

	// The decision is in the log: the pairing above said
	// BLE with the default Wi-Fi entry, by id only. Two more attempts on
	// the commissioned device (its window is closed; a second's timeout
	// ends each): network_only leaves BLE out, and the node's QR code
	// names BLE beside the IP network for a node with a BLE radio
	// (go-fabric node/credentials.go:88-106 at v0.22.0), so it says BLE
	// again. A QR code without the BLE bit (code_without_ble) is held by
	// controllerapi's TestBLEChoice table.
	_ = e.ws.Call(e.ctx, "commission_with_code", map[string]any{"code": code, "network_only": true, "discovery_timeout_s": 1}, nil)
	_ = e.ws.Call(e.ctx, "commission_with_code", map[string]any{"code": payload.QR, "discovery_timeout_s": 1}, nil)
	var log struct {
		Records []struct {
			Msg   string            `json:"msg"`
			Attrs map[string]string `json:"attrs"`
		} `json:"records"`
	}
	e.json(http.MethodGet, "/operation/log?limit=1000", "", http.StatusOK, &log)
	var used []map[string]string
	var skipped []string
	for _, r := range log.Records {
		switch r.Msg {
		case "fabricserver.commission.ble":
			used = append(used, r.Attrs)
		case "fabricserver.commission.ble_skipped":
			skipped = append(skipped, r.Attrs["reason"])
		}
		for k, v := range r.Attrs {
			if strings.Contains(k, "ssid") || v == "lab" || v == "secret12" {
				t.Errorf("%s carries the credential: %s=%q", r.Msg, k, v)
			}
		}
	}
	if len(used) != 2 {
		t.Fatalf("fabricserver.commission.ble records: %v", used)
	}
	for _, u := range used {
		if u["network"] != "wifi" || u["wifi_id"] != "default" || u["thread_id"] != "" {
			t.Fatalf("fabricserver.commission.ble records: %v", used)
		}
	}
	if strings.Join(skipped, ",") != "network_only" {
		t.Fatalf("fabricserver.commission.ble_skipped reasons: %v", skipped)
	}
}
