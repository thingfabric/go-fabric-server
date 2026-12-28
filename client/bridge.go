// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package client

import (
	"context"
	"encoding/json"
	"fmt"
	neturl "net/url"
	"strings"
	"time"
)

// BridgeInfo is the bridge half's server_info.
type BridgeInfo struct {
	BridgeSchemaVersion int      `json:"bridge_schema_version"`
	SDKVersion          string   `json:"sdk_version"`
	Capabilities        []string `json:"capabilities"`
	// Node is the key of the device node this connection feeds
	// ("default" for the daemon's --bridge-* node).
	Node string `json:"node"`
}

// Bridge is a connection to the bridge half (/bridge).
type Bridge struct {
	*Client
	binfo   BridgeInfo
	devices []BridgedDevice
}

// BridgedDevice is a device of start_listening's dump.
type BridgedDevice struct {
	Key       string                    `json:"key"`
	Type      string                    `json:"type"`
	Endpoint  *uint16                   `json:"endpoint"`
	Reachable bool                      `json:"reachable"`
	Clusters  map[string]map[string]any `json:"clusters"`
}

// bridgeURL is the URL DialBridge dials and the path a "unix:" URL
// requests: the node's key, when set, is appended as one escaped path
// segment to the URL's path, never to its query.
func bridgeURL(url, node string) (dial, path string, err error) {
	path = "/bridge"
	if node == "" {
		return url, path, nil
	}
	seg := "/" + neturl.PathEscape(node)
	path += seg
	if strings.HasPrefix(url, "unix:") {
		return url, path, nil
	}
	u, err := neturl.Parse(url)
	if err != nil {
		return "", "", fmt.Errorf("client: %w", err)
	}
	// One segment even when the key holds a "/": the escaped form goes
	// into RawPath, which String prefers.
	u.RawPath = strings.TrimSuffix(u.EscapedPath(), "/") + seg
	u.Path = strings.TrimSuffix(u.Path, "/") + "/" + node
	return u.String(), path, nil
}

// DialBridge connects to the bridge half: url is "ws://host:port/bridge"
// or "unix:/path". Unless opts.NoListen, it sends start_listening, whose
// answer is [Bridge.Devices]. A second client while one is connected gets
// the server's refusal as a *protocol.Error.
func DialBridge(ctx context.Context, url string, opts Options) (*Bridge, error) {
	url, path, err := bridgeURL(url, opts.Node)
	if err != nil {
		return nil, err
	}
	c, first, err := open(ctx, url, path, opts)
	if err != nil {
		return nil, err
	}
	b := &Bridge{Client: c}
	if err := json.Unmarshal(first, &b.binfo); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("client: server_info: %w", err)
	}
	if !opts.NoListen {
		var dump struct {
			Devices []BridgedDevice `json:"devices"`
		}
		if err := c.Call(ctx, "start_listening", nil, &dump); err != nil {
			_ = c.Close()
			return nil, err
		}
		b.devices = dump.Devices
	}
	return b, nil
}

// Info is the server_info the bridge half sent on connect.
func (b *Bridge) Info() BridgeInfo { return b.binfo }

// Devices is the start_listening dump.
func (b *Bridge) Devices() []BridgedDevice { return b.devices }

// Declared is one device of declare's answer.
type Declared struct {
	Key      string  `json:"key"`
	Action   string  `json:"action"`
	Endpoint *uint16 `json:"endpoint"`
	Error    string  `json:"error"`
}

// WithheldDevice is a declared device the bridge node's specification
// level withholds: it is declared, serves no endpoint, and the node's
// surface report lists it as withheld.
type WithheldDevice struct {
	Key        string `json:"key"`
	DeviceType string `json:"device_type"`
	SpecLevel  string `json:"spec_level"`
}

// DeclareResult is declare's answer. Withheld is empty when the
// specification level withholds no declared device.
type DeclareResult struct {
	Devices  []Declared       `json:"devices"`
	Removed  []string         `json:"removed"`
	Withheld []WithheldDevice `json:"withheld"`
}

// Declare sends the declaration document (an object with "devices").
func (b *Bridge) Declare(ctx context.Context, doc any) (DeclareResult, error) {
	return call[DeclareResult](ctx, b.Client, "declare", doc)
}

// Set sends a patch of one cluster of a device.
func (b *Bridge) Set(ctx context.Context, device, cluster string, patch any) error {
	return b.Call(ctx, "set", map[string]any{"device": device, "cluster": cluster, "patch": patch}, nil)
}

// HostStatement are the host's statements of the host command; nil
// fields are left as they are.
type HostStatement struct {
	Device    string  `json:"device"`
	Name      *string `json:"name,omitempty"`
	Reachable *bool   `json:"reachable,omitempty"`
	Label     *string `json:"label,omitempty"`
}

// Host sends the host command.
func (b *Bridge) Host(ctx context.Context, st HostStatement) error {
	return b.Call(ctx, "host", st, nil)
}

// Remove removes a device; its endpoint number stays stored under its
// key, so a later Declare of the key gets it back.
func (b *Bridge) Remove(ctx context.Context, device string) error {
	return b.Call(ctx, "remove", map[string]any{"device": device}, nil)
}

// Forget removes a device if it is still declared and frees its endpoint
// number: a later Declare of the key gets a fresh one.
func (b *Bridge) Forget(ctx context.Context, device string) error {
	return b.Call(ctx, "forget", map[string]any{"device": device}, nil)
}

// ResultError is the error of a result: the status to answer with.
type ResultError struct {
	Status        *int `json:"status,omitempty"`
	ClusterStatus *int `json:"cluster_status,omitempty"`
}

// Result answers a write or command event: nil err accepts (with the
// command's response, when it has one).
func (b *Bridge) Result(ctx context.Context, correlation uint64, response any, err *ResultError) error {
	args := map[string]any{"correlation": correlation}
	if err != nil {
		args["error"] = err
	} else {
		args["ok"] = true
		if response != nil {
			args["response"] = response
		}
	}
	return b.Call(ctx, "result", args, nil)
}

// PairingWindow is pairing_codes' answer: the codes that pair with the
// node now, and the window they belong to.
type PairingWindow struct {
	// QR and Manual are the codes; nil while no window is open, and while an
	// administrator's enhanced window is, whose codes the node does not have.
	QR     *string `json:"qr_code"`
	Manual *string `json:"manual_code"`
	// Window is the open window's kind (go-fabric node.WindowKind: none,
	// own, basic, enhanced, administrator-basic), Generation its
	// generation (the last window's while none is open). The generation
	// counts within one run of the node and starts again after a daemon
	// restart: compare it only within one run, never across a new
	// server_info of a restarted daemon.
	Window     string `json:"window"`
	Generation uint64 `json:"generation"`
}

// Pairing is pairing_codes' whole answer.
func (b *Bridge) Pairing(ctx context.Context) (PairingWindow, error) {
	return call[PairingWindow](ctx, b.Client, "pairing_codes", nil)
}

// OpenPairingWindow opens the node's commissioning window on fresh
// credentials and returns its codes, which a controller pairs with until the
// window closes: after timeout (180 s to 900 s in whole seconds, 0 is 900 s),
// once a controller has paired, or with [Bridge.ClosePairingWindow]. It
// replaces a window of the node's own.
func (b *Bridge) OpenPairingWindow(ctx context.Context, timeout time.Duration) (PairingWindow, error) {
	var args map[string]any
	if timeout != 0 {
		args = map[string]any{"timeout": int(timeout / time.Second)}
	}
	return call[PairingWindow](ctx, b.Client, "open_pairing_window", args)
}

// ClosePairingWindow closes the node's open commissioning window; without
// one it does nothing.
func (b *Bridge) ClosePairingWindow(ctx context.Context) error {
	return b.Call(ctx, "close_pairing_window", nil, nil)
}

// PairingCodes are the node's QR payload and manual code; both "" while
// [Bridge.Pairing] has none.
func (b *Bridge) PairingCodes(ctx context.Context) (qr, manual string, err error) {
	r, err := b.Pairing(ctx)
	if r.QR != nil {
		qr = *r.QR
	}
	if r.Manual != nil {
		manual = *r.Manual
	}
	return qr, manual, err
}

// NodeInfo is node_info's answer.
func (b *Bridge) NodeInfo(ctx context.Context) (map[string]any, error) {
	return call[map[string]any](ctx, b.Client, "node_info", nil)
}

// BridgeEvent is a write or command event (Command or Attribute set), a
// changed event (Cluster, State, Attributes, Origin) or a result_timeout.
type BridgeEvent struct {
	Correlation uint64          `json:"correlation"`
	Device      string          `json:"device"`
	Endpoint    *uint16         `json:"endpoint"`
	Cluster     string          `json:"cluster"`
	Command     string          `json:"command"`
	Attribute   string          `json:"attribute"`
	Fields      json.RawMessage `json:"fields"`
	Value       json.RawMessage `json:"value"`
	Deadline    string          `json:"deadline"`
	TimeoutMS   int64           `json:"timeout_ms"`
	State       map[string]any  `json:"state"`
	Attributes  []string        `json:"attributes"`
	Origin      string          `json:"origin"`
}
