// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from python-matter-server, Copyright 2022 Stefan Agner, Apache-2.0.

// Structure: parallel to packages/ws-client/src/client.ts (matterjs-server) — pin lifts are followed function by function.
//
// Structure: parallel to packages/ws-controller/src/server/WebSocketControllerHandler.ts (matterjs-server) — pin lifts are followed function by function.
//
// Structure: parallel to python_client/matter_server/client/client.py (matterjs-server) — pin lifts are followed function by function.

package client

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// GetNodes is get_nodes.
func (c *Client) GetNodes(ctx context.Context, onlyAvailable bool) ([]Node, error) {
	return call[[]Node](ctx, c, "get_nodes", map[string]any{"only_available": onlyAvailable})
}

// GetNode is get_node.
func (c *Client) GetNode(ctx context.Context, nodeID uint64) (Node, error) {
	return call[Node](ctx, c, "get_node", map[string]any{"node_id": nodeID})
}

// CommissionWithCode is commission_with_code.
func (c *Client) CommissionWithCode(ctx context.Context, code string, networkOnly bool) (Node, error) {
	return call[Node](ctx, c, "commission_with_code", map[string]any{"code": code, "network_only": networkOnly})
}

// Terms are the user's acknowledgement of a device's terms and conditions
// (tc_version and tc_acknowledgements): the version of the terms and the bits
// of the accepted ones. A device that requires them and gets none is refused
// with reason [protocol.ReasonTermsRequired], and [protocol.Error.Terms] has the
// lowest version it takes; the bits are the vendor's, no device states them.
type Terms struct {
	Version          uint16
	Acknowledgements uint16
}

// CommissionWithCodeAndTerms is commission_with_code with the user's
// acknowledgement of the device's terms and conditions.
func (c *Client) CommissionWithCodeAndTerms(ctx context.Context, code string, networkOnly bool, t Terms) (Node, error) {
	return call[Node](ctx, c, "commission_with_code", map[string]any{
		"code": code, "network_only": networkOnly, "tc_version": t.Version, "tc_acknowledgements": t.Acknowledgements,
	})
}

// CommissionOnNetwork is commission_on_network; filterType 0 is no filter.
func (c *Client) CommissionOnNetwork(ctx context.Context, pin uint32, filterType int, filter uint64, ip string) (Node, error) {
	return call[Node](ctx, c, "commission_on_network", onNetworkArgs(pin, filterType, filter, ip))
}

// CommissionOnNetworkWithTerms is commission_on_network with the user's
// acknowledgement of the device's terms and conditions.
func (c *Client) CommissionOnNetworkWithTerms(ctx context.Context, pin uint32, filterType int, filter uint64, ip string, t Terms) (Node, error) {
	args := onNetworkArgs(pin, filterType, filter, ip)
	args["tc_version"], args["tc_acknowledgements"] = t.Version, t.Acknowledgements
	return call[Node](ctx, c, "commission_on_network", args)
}

func onNetworkArgs(pin uint32, filterType int, filter uint64, ip string) map[string]any {
	args := map[string]any{"setup_pin_code": pin, "filter_type": filterType}
	if filterType != 0 {
		args["filter"] = filter
	}
	if ip != "" {
		args["ip_addr"] = ip
	}
	return args
}

// Discover is discover_commissionable_nodes.
func (c *Client) Discover(ctx context.Context) ([]map[string]any, error) {
	return call[[]map[string]any](ctx, c, "discover_commissionable_nodes", nil)
}

// ReadAttribute is read_attribute with one or more paths.
func (c *Client) ReadAttribute(ctx context.Context, nodeID uint64, paths ...string) (map[string]any, error) {
	var path any = paths
	if len(paths) == 1 {
		path = paths[0]
	}
	return call[map[string]any](ctx, c, "read_attribute", map[string]any{"node_id": nodeID, "attribute_path": path})
}

// WriteResult is one entry of a write_attribute result.
type WriteResult struct {
	Path struct {
		EndpointID  uint16 `json:"EndpointId"`
		ClusterID   uint32 `json:"ClusterId"`
		AttributeID uint32 `json:"AttributeId"`
	} `json:"Path"`
	Status        int  `json:"Status"`
	ClusterStatus *int `json:"ClusterStatus,omitempty"`
}

// WriteAttribute is write_attribute.
func (c *Client) WriteAttribute(ctx context.Context, nodeID uint64, path string, value any) ([]WriteResult, error) {
	return call[[]WriteResult](ctx, c, "write_attribute", map[string]any{"node_id": nodeID, "attribute_path": path, "value": value})
}

// WriteAtomicOptions are write_atomic_attribute's options. Exactly one
// of DataVersion and SkipDataVersionCheck is given.
type WriteAtomicOptions struct {
	// DataVersion is the version the value was read at (data_versions of a
	// read). A cluster that has moved on answers 146, DATA_VERSION_MISMATCH.
	DataVersion *uint32
	// SkipDataVersionCheck writes whatever the cluster's version is.
	SkipDataVersionCheck bool
	// IgnoreDataVersionMismatch turns a 146 into a second attempt that
	// states no version; both are inside one atomic write.
	IgnoreDataVersionMismatch bool
	// TimedRequestTimeout sends the write timed; 0 is untimed (unless the
	// attribute requires timed writes). Sent in milliseconds, rounded up.
	TimedRequestTimeout time.Duration
	// AtomicTimeout is the time asked of the device to keep the write
	// pending; 0 is the server's default (30 s). Sent in milliseconds,
	// rounded up.
	AtomicTimeout time.Duration
}

// WriteAtomicAttribute is write_atomic_attribute (schema 15), for an attribute
// that only an atomic write may change: the server begins one, writes, and
// commits it or rolls it back. The one entry of the result has Status 0 when
// the commit succeeded.
func (c *Client) WriteAtomicAttribute(ctx context.Context, nodeID uint64, path string, value any, o WriteAtomicOptions) ([]WriteResult, error) {
	args := map[string]any{"node_id": nodeID, "attribute_path": path, "value": value}
	if o.DataVersion != nil {
		args["data_version"] = *o.DataVersion
	}
	if o.SkipDataVersionCheck {
		args["skip_data_version_check"] = true
	}
	if o.IgnoreDataVersionMismatch {
		args["ignore_data_version_mismatch"] = true
	}
	if o.TimedRequestTimeout > 0 {
		args["timed_request_timeout_ms"] = ceilMillis(o.TimedRequestTimeout)
	}
	if o.AtomicTimeout > 0 {
		args["atomic_timeout_ms"] = ceilMillis(o.AtomicTimeout)
	}
	return call[[]WriteResult](ctx, c, "write_atomic_attribute", args)
}

// ceilMillis is d in whole milliseconds, rounded up: a positive duration
// below a millisecond is 1, never the 0 the server reads as not given.
func ceilMillis(d time.Duration) int64 {
	return int64((d + time.Millisecond - 1) / time.Millisecond)
}

// DeviceCommand is device_command; the result is the response payload,
// null for a command answered with a status.
func (c *Client) DeviceCommand(ctx context.Context, nodeID uint64, endpoint uint16, cluster uint32, command string, payload any) (json.RawMessage, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	return c.CallRaw(ctx, "device_command", map[string]any{
		"node_id": nodeID, "endpoint_id": endpoint, "cluster_id": cluster, "command_name": command, "payload": payload,
	})
}

// Report is the result of read and subscribe, and a subscription_report.
type Report struct {
	SubscriptionID  uint32                    `json:"subscription_id,omitempty"`
	NodeID          uint64                    `json:"node_id,omitempty"`
	Attributes      map[string]any            `json:"attributes"`
	Events          []map[string]any          `json:"events"`
	AttributeStatus map[string]map[string]int `json:"attribute_status,omitempty"`
	EventStatus     map[string]map[string]int `json:"event_status,omitempty"`
	DataVersions    map[string]uint32         `json:"data_versions,omitempty"`
}

// Read is read.
func (c *Client) Read(ctx context.Context, nodeID uint64, attributePaths, eventPaths []string) (Report, error) {
	args := map[string]any{"node_id": nodeID}
	if len(attributePaths) > 0 {
		args["attribute_paths"] = attributePaths
	}
	if len(eventPaths) > 0 {
		ev := make([]map[string]any, len(eventPaths))
		for i, p := range eventPaths {
			ev[i] = map[string]any{"path": p}
		}
		args["event_paths"] = ev
	}
	return call[Report](ctx, c, "read", args)
}

// Subscribe is subscribe on attribute paths.
func (c *Client) Subscribe(ctx context.Context, nodeID uint64, attributePaths []string, minInterval, maxInterval uint16) (Report, error) {
	return call[Report](ctx, c, "subscribe", map[string]any{
		"node_id": nodeID, "attribute_paths": attributePaths, "min_interval": minInterval, "max_interval": maxInterval,
	})
}

// Unsubscribe is unsubscribe.
func (c *Client) Unsubscribe(ctx context.Context, nodeID uint64, subscriptionID uint32) error {
	return c.Call(ctx, "unsubscribe", map[string]any{"node_id": nodeID, "subscription_id": subscriptionID}, nil)
}

// RemoveNode is remove_node: the device leaves the fabric and the server drops
// its node. A device that is not reached or refuses keeps its node, and the
// call fails; [Client.ForgetNode] removes such a one.
func (c *Client) RemoveNode(ctx context.Context, nodeID uint64) error {
	return c.Call(ctx, "remove_node", map[string]any{"node_id": nodeID}, nil)
}

// ForgetNode is remove_node with forget: the server asks the device once more to
// leave, for 30 s at most, and drops its node whatever comes of it. For a device
// that is broken, gone or was reset. One that did not leave keeps the fabric and
// needs a factory reset before it can be commissioned again. A server that does
// not know forget answers as for [Client.RemoveNode].
func (c *Client) ForgetNode(ctx context.Context, nodeID uint64) error {
	return c.Call(ctx, "remove_node", map[string]any{"node_id": nodeID, "forget": true}, nil)
}

// UpdateOperationalCertificate is update_operational_certificate: the node
// gets a new operational key pair and certificate and stays who it is. It
// returns once the node uses the new certificate. An error's
// [protocol.Error.Certificate] says which one the node holds.
func (c *Client) UpdateOperationalCertificate(ctx context.Context, nodeID uint64) error {
	return c.Call(ctx, "update_operational_certificate", map[string]any{"node_id": nodeID}, nil)
}

// InterviewNode is interview_node.
func (c *Client) InterviewNode(ctx context.Context, nodeID uint64) error {
	return c.Call(ctx, "interview_node", map[string]any{"node_id": nodeID}, nil)
}

// PingNode is ping_node.
func (c *Client) PingNode(ctx context.Context, nodeID uint64) (map[string]bool, error) {
	return call[map[string]bool](ctx, c, "ping_node", map[string]any{"node_id": nodeID})
}

// PingResult is one address's outcome of ping_node with details.
type PingResult struct {
	IP        string `json:"ip"`
	Port      uint16 `json:"port"`
	Reachable bool   `json:"reachable"`
	// RoundTripMS is the answered attempt's round trip in milliseconds,
	// nil when no attempt was answered.
	RoundTripMS *float64 `json:"round_trip_ms"`
	// Error is the last attempt's error, empty when reachable.
	Error string `json:"error"`
}

// PingNodeAddresses is ping_node with details: one result per address of
// the node, each probed up to attempts times (1 when attempts is 0).
func (c *Client) PingNodeAddresses(ctx context.Context, nodeID uint64, attempts int) ([]PingResult, error) {
	args := map[string]any{"node_id": nodeID, "details": true}
	if attempts > 0 {
		args["attempts"] = attempts
	}
	return call[[]PingResult](ctx, c, "ping_node", args)
}

// GetNodeIPAddresses is get_node_ip_addresses.
func (c *Client) GetNodeIPAddresses(ctx context.Context, nodeID uint64) ([]string, error) {
	return call[[]string](ctx, c, "get_node_ip_addresses", map[string]any{"node_id": nodeID})
}

// OpenCommissioningWindow is open_commissioning_window.
func (c *Client) OpenCommissioningWindow(ctx context.Context, nodeID uint64, timeout int) (map[string]any, error) {
	return call[map[string]any](ctx, c, "open_commissioning_window", map[string]any{"node_id": nodeID, "timeout": timeout})
}

// BasicWindow is the answer of open_commissioning_window with basic: the
// node's own code commissions it, and the server does not know that code.
type BasicWindow struct {
	// VendorID and ProductID are nil when the server does not know them.
	VendorID  *uint16 `json:"vendor_id"`
	ProductID *uint16 `json:"product_id"`
	// CommissioningTimeout is in seconds.
	CommissioningTimeout int64 `json:"commissioning_timeout"`
}

// OpenBasicCommissioningWindow is open_commissioning_window with basic: the
// node takes its own code for timeout seconds. A node without this kind of
// window is refused with [protocol.InvalidArguments]. A server that does not
// know basic opens an enhanced window, with a code of its own: that is an error
// here, and the window stays open until its timeout.
func (c *Client) OpenBasicCommissioningWindow(ctx context.Context, nodeID uint64, timeout int) (BasicWindow, error) {
	w, err := call[struct {
		BasicWindow
		SetupPinCode *uint32 `json:"setup_pin_code"`
	}](ctx, c, "open_commissioning_window", map[string]any{"node_id": nodeID, "timeout": timeout, "basic": true})
	if err != nil {
		return BasicWindow{}, err
	}
	if w.SetupPinCode != nil {
		return BasicWindow{}, fmt.Errorf("client: the server (%s) does not know the basic commissioning window and opened an enhanced one, which the node's own code does not open", c.info.SDKVersion)
	}
	return w.BasicWindow, nil
}

// GetMatterFabrics is get_matter_fabrics.
func (c *Client) GetMatterFabrics(ctx context.Context, nodeID uint64) ([]map[string]any, error) {
	return call[[]map[string]any](ctx, c, "get_matter_fabrics", map[string]any{"node_id": nodeID})
}

// RemoveMatterFabric is remove_matter_fabric.
func (c *Client) RemoveMatterFabric(ctx context.Context, nodeID uint64, fabricIndex uint8) error {
	return c.Call(ctx, "remove_matter_fabric", map[string]any{"node_id": nodeID, "fabric_index": fabricIndex}, nil)
}

// SetWifiCredentials is set_wifi_credentials for the default entry.
func (c *Client) SetWifiCredentials(ctx context.Context, ssid, credentials string) error {
	return c.Call(ctx, "set_wifi_credentials", map[string]any{"ssid": ssid, "credentials": credentials}, nil)
}

// SetThreadDataset is set_thread_dataset for the default entry.
func (c *Client) SetThreadDataset(ctx context.Context, dataset string) error {
	return c.Call(ctx, "set_thread_dataset", map[string]any{"dataset": dataset}, nil)
}

// GetAllCredentials is get_all_credentials.
func (c *Client) GetAllCredentials(ctx context.Context) (map[string]any, error) {
	return call[map[string]any](ctx, c, "get_all_credentials", nil)
}

// SetDefaultFabricLabel is set_default_fabric_label.
func (c *Client) SetDefaultFabricLabel(ctx context.Context, label string) error {
	return c.Call(ctx, "set_default_fabric_label", map[string]any{"label": label}, nil)
}

// GetFabricLabel is get_fabric_label.
func (c *Client) GetFabricLabel(ctx context.Context) (string, error) {
	out, err := call[struct {
		Label string `json:"fabric_label"`
	}](ctx, c, "get_fabric_label", nil)
	return out.Label, err
}

// LogLevels is the result of get_loglevel and set_loglevel.
type LogLevels struct {
	Console string  `json:"console_loglevel"`
	File    *string `json:"file_loglevel"`
}

// GetLogLevel is get_loglevel.
func (c *Client) GetLogLevel(ctx context.Context) (LogLevels, error) {
	return call[LogLevels](ctx, c, "get_loglevel", nil)
}

// SetLogLevel is set_loglevel for the console.
func (c *Client) SetLogLevel(ctx context.Context, console string) (LogLevels, error) {
	return call[LogLevels](ctx, c, "set_loglevel", map[string]any{"console_loglevel": console})
}

// Diagnostics is diagnostics.
func (c *Client) Diagnostics(ctx context.Context) (map[string]json.RawMessage, error) {
	return call[map[string]json.RawMessage](ctx, c, "diagnostics", nil)
}

// call is a [Client.Call] decoding into a T.
func call[T any](ctx context.Context, c *Client, command string, args any) (T, error) {
	var out T
	err := c.Call(ctx, command, args, &out)
	return out, err
}
