// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"thingfabric.dev/go-fabric/client/discovery"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/commissioner"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/protocol"
)

// maxDiscoveryTimeout is matterjs-server's MAX_DISCOVERY_TIMEOUT_S, 48
// hours (WebSocketControllerHandler.ts:253-255 at 0bd06f22).
const maxDiscoveryTimeout = 48 * time.Hour

// discoveryTimeout reads discovery_timeout_s: above 0, at most 48 hours,
// null as not given (docs/websockets_api.md:336-340), refused with
// matterjs-server's text (discoveryTimeoutOf,
// WebSocketControllerHandler.ts:257-267). The bound is checked on the
// number before it becomes a time.Duration, so no value wraps past it
// (SR-P1-data-02).
func discoveryTimeout(command string, raw json.RawMessage) (time.Duration, *protocol.Error) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, nil
	}
	var v float64
	if err := json.Unmarshal(raw, &v); err != nil || !(v > 0 && v <= maxDiscoveryTimeout.Seconds()) {
		return 0, invalidArgs(command, "discovery_timeout_s must be a number of seconds above 0 and at most %d, got %s",
			int(maxDiscoveryTimeout.Seconds()), raw)
	}
	return time.Duration(v * float64(time.Second)), nil
}

// parseCode decodes a pairing code with go-fabric's decoder
// (controller.ParsePairingCode, matter.js's PairingCodeSchema). A code it
// refuses is InvalidArguments with reason invalid-payload and the details
// matterjs-server gives (packages/ws-controller/src/controller/onboardingPayload.ts:40-52
// at 0bd06f22: "Invalid pairing code: <message>").
func parseCode(code string) (controller.PairingCode, *protocol.Error) {
	pc, err := controller.ParsePairingCode(code)
	if err != nil {
		return pc, protocol.Errorf(protocol.InvalidArguments, "Invalid pairing code: %v", err).WithReason(protocol.ReasonInvalidPayload)
	}
	return pc, nil
}

// commissionContext is a commissioning's context: it outlives the
// connection that asked for it (a half-done commissioning would leave the
// device with a fail-safe armed) and ends when Shutdown begins — given up
// as a caller's cancellation, for which go-fabric expires the device's
// fail-safe (at most 2 s) so the device rolls back. It has no deadline:
// discovery_timeout_s bounds the search only ([Server.searchTimeout]), as
// matterjs-server passes it as the commissioning's discoveryTimeout
// (WebSocketControllerHandler.ts:1313, :1351, :1404 at 0bd06f22), and the
// commissioning of a device that was found keeps go-fabric's own budgets
// and the fail-safe, as matter.js's commissionNode sets no overall
// deadline (controller.PairOptions.CommissionTimeout, go-fabric#554).
func (s *Server) commissionContext(ctx context.Context) (context.Context, context.CancelFunc) {
	dctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(s.life, cancel)
	return dctx, func() { stop(); cancel() }
}

// CommissionBackstop bounds every commissioning of the server — of the
// device commission_with_code finds, of the one commission_on_network
// found, and the pages' (PairOptions) — from PASE to the node's start
// (controller.PairOptions.CommissionTimeout, go-fabric#554). matter.js's
// commissionNode and matterjs-server set no such bound; a server that
// many clients share does (owner decisions 49 and 56): the device's
// MaxCumulativeFailsafeSeconds reaches about 18 h and an absent one sets
// no cumulative bound, so a slow or hostile device could hold a /ws
// in-flight slot that long. No real device's commissioning comes near it.
const CommissionBackstop = 15 * time.Minute

// pairOptions are the pairing options of the server's mode, the template
// of every commissioning: with --disable-auto-subscription a new node gets
// no subscription of the server's; the attestation policy is the server's
// (--enable-test-net-dcl accepts the findings of a test certificate,
// report S3 D4); the commissioning of the device found is bounded by
// CommissionBackstop.
func (s *Server) pairOptions() controller.PairOptions {
	o := controller.PairOptions{OnAttestationFailure: s.opts.Attestation, CommissionTimeout: CommissionBackstop}
	if s.opts.DisableAutoSubscription {
		off := false
		o.AutoSubscribe = &off
	}
	return o
}

// bleNetwork picks the stored credentials a BLE commissioning provisions:
// the ids given, else the default entries; an id given that is not stored
// is InvalidArguments (matterjs-server WebSocketControllerHandler.ts:1311-1358,
// "Unknown wifi_credentials_id: <id>").
func (s *Server) bleNetwork(command string, wifiID, threadID *string) (*commissioner.WiFiNetwork, *commissioner.ThreadNetwork, *protocol.Error) {
	w, t, missing := s.cfg.credentials(wifiID, threadID)
	if missing != "" {
		return nil, nil, invalidArgs(command, "%s", missing)
	}
	var wn *commissioner.WiFiNetwork
	if w != nil && w.SSID != "" {
		wn = &commissioner.WiFiNetwork{SSID: w.SSID, Credentials: w.Credentials}
	}
	var tn *commissioner.ThreadNetwork
	if t != nil && t.Dataset != "" {
		// A stored dataset that is not one (openSettings logs it) is
		// refused by its id, not dropped: commissioning without the
		// Thread network would fail later for a reason it does not name.
		b, err := t.bytes()
		if err != nil {
			return nil, nil, invalidArgs(command, "the stored Thread dataset %q is not a valid operational dataset: %v", t.ID, err)
		}
		tn = &commissioner.ThreadNetwork{OperationalDataset: b}
	}
	return wn, tn, nil
}

// cmdCommissionWithCode pairs the device a QR or manual code names
// (controller.Controller.Pair) and answers its node data. Over DNS-SD by
// default; over BLE (controller.PairOptions.BLE, go-fabric v0.12.1) when
// bleChoice says so — matterjs-server takes BLE whenever it is enabled
// and network_only is false (ControllerCommandHandler.ts:1971-2121). The
// decision is logged, never silent (fabricserver.commission.ble or
// .ble_skipped), when the server has a central to decide about.
func cmdCommissionWithCode(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Code              *string         `json:"code"`
		NetworkOnly       bool            `json:"network_only"`
		WifiCredentialsID *string         `json:"wifi_credentials_id"`
		ThreadDatasetID   *string         `json:"thread_dataset_id"`
		DiscoveryTimeoutS json.RawMessage `json:"discovery_timeout_s"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.Code == nil {
		return nil, invalidArgs(c.req.Command, "code is required")
	}
	pc, perr := parseCode(*a.Code)
	if perr != nil {
		return nil, perr
	}
	timeout, perr := discoveryTimeout(c.req.Command, a.DiscoveryTimeoutS)
	if perr != nil {
		return nil, perr
	}
	wifi, thread, perr := s.bleNetwork(c.req.Command, a.WifiCredentialsID, a.ThreadDatasetID)
	if perr != nil {
		return nil, perr
	}
	opts := s.pairOptions()
	use, reason := bleChoice(s.opts.BLE != nil, pc, a.NetworkOnly, wifi, thread)
	switch {
	case use:
		opts.BLE, opts.WiFi, opts.Thread = s.opts.BLE, wifi, thread
		s.log.LogAttrs(ctx, slog.LevelInfo, "fabricserver.commission.ble", bleUsed(wifi, thread, a.WifiCredentialsID, a.ThreadDatasetID)...)
	case s.opts.BLE != nil:
		s.log.LogAttrs(ctx, slog.LevelInfo, "fabricserver.commission.ble_skipped", bleSkipped(reason)...)
	}
	opts.SearchTimeout = s.searchTimeout(timeout)
	pctx, cancel := s.commissionContext(ctx)
	defer cancel()
	n, err := s.b().Pair(pctx, *a.Code, opts)
	if err != nil {
		return nil, commissionError(err)
	}
	return s.commissioned(n)
}

// commissioned is the answer of a commissioning: the new node's data.
func (s *Server) commissioned(n *client.Node) (any, *protocol.Error) {
	d, ok := s.nodeDataOf(n)
	if !ok {
		return nil, protocol.Errorf(protocol.NodeCommissionFailed, "the commissioned node has no peer address").WithReason(protocol.ReasonOther)
	}
	return d, nil
}

// cmdCommissionOnNetwork finds the device on the network by filter
// (0 none, 1 short discriminator, 2 long discriminator, 3 vendor id, 4
// device type; docs/websockets_api.md:359-364) — with ip_addr, the one
// announcing that address, else, one search round after the filter's
// device answered without it, that device (SR-P4-wire-340, -wire-362) — then commissions it with setup_pin_code
// through the pairing pipeline of commission_with_code and the pages
// (controller.Controller.PairDiscovered): the server's attestation policy,
// the diagnostic trace, pair.failures, and CommissionBackstop. A passcode
// the setup codes refuse is InvalidArguments, before the search
// (decision 64).
func cmdCommissionOnNetwork(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		SetupPinCode      *uint32         `json:"setup_pin_code"`
		FilterType        *int            `json:"filter_type"`
		Filter            *uint64         `json:"filter"`
		IPAddr            *string         `json:"ip_addr"`
		DiscoveryTimeoutS json.RawMessage `json:"discovery_timeout_s"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.SetupPinCode == nil {
		return nil, invalidArgs(c.req.Command, "setup_pin_code is required")
	}
	// A passcode the setup codes refuse is the caller's argument, refused
	// before the search as an undecodable pairing code is (decision 64):
	// go-fabric's rule through its facade (node.ValidateSetupPIN, the
	// rule PairDiscovered applies). The value stays out of the answer.
	if err := node.ValidateSetupPIN(*a.SetupPinCode); err != nil {
		return nil, protocol.Errorf(protocol.InvalidArguments, "Invalid passcode: %v", err).WithReason(protocol.ReasonInvalidPayload)
	}
	id, perr := commissionFilter(c.req.Command, a.FilterType, a.Filter)
	if perr != nil {
		return nil, perr
	}
	var want netip.Addr
	if a.IPAddr != nil && *a.IPAddr != "" {
		ip, err := netip.ParseAddr(*a.IPAddr)
		if err != nil {
			return nil, invalidArgs(c.req.Command, "ip_addr %q is not an IP address", *a.IPAddr)
		}
		want = ip.WithZone("")
		// An IPv6 link-local address is ignored, the search is the
		// filter's alone: matterjs-server ignores an ip_addr starting
		// with fe80, "could be from mobile devices"
		// (WebSocketControllerHandler.ts:1405-1406 at 0bd06f22).
		if want.Is6() && want.IsLinkLocalUnicast() {
			want = netip.Addr{}
		}
	}
	timeout, perr := discoveryTimeout(c.req.Command, a.DiscoveryTimeoutS)
	if perr != nil {
		return nil, perr
	}
	pctx, cancel := s.commissionContext(ctx)
	defer cancel()
	found, err := s.discoverUntil(pctx, id, want, s.searchTimeout(timeout))
	if err != nil {
		return nil, commissionError(err)
	}
	var dev *client.Device
	for i := range found {
		if want.IsValid() && announces(&found[i], want) {
			dev = &found[i]
			break
		}
	}
	if dev == nil && len(found) > 0 {
		dev = &found[0]
	}
	if dev == nil {
		return nil, commissionError(controller.ErrNoDevice)
	}
	n, err := s.b().PairDiscovered(pctx, *dev, *a.SetupPinCode, s.pairOptions())
	if err != nil {
		if invalidPasscode(s, err, *a.SetupPinCode) {
			return nil, protocol.Errorf(protocol.InvalidArguments, "Commissioning refused: %v", err).WithReason(protocol.ReasonInvalidPayload)
		}
		return nil, commissionError(err)
	}
	return s.commissioned(n)
}

// invalidPasscode reports whether PairDiscovered's err is its refusal of
// the passcode, the caller's argument (SR-P4-adpt-40, -adpt-192): an
// ErrConfiguration of a server not closing for a passcode go-fabric's
// setup codes refuse (node.ValidateSetupPIN, the rule PairDiscovered
// applies, controller/controller.go:1298-1300 at v0.33.0). Its other
// ErrConfiguration refusals — a closed controller, a device without a
// usable address — answer as commissionError maps them. Since the check
// before the search (decision 64) it is dead: PairDiscovered's rule is
// node.ValidateSetupPIN's (SR-P4-err-241), so a passcode that reaches it
// passed the check, and the heuristic, which tests the same rule again,
// never holds. It stays until the lift that brings the typed
// controller.ErrInvalidPasscode (go-fabric#679, re-scoped), which
// replaces it.
func invalidPasscode(s *Server, err error, passcode uint32) bool {
	return errors.Is(err, controller.ErrConfiguration) && !s.isClosing() && node.ValidateSetupPIN(passcode) != nil
}

// commissionFilter is the discovery filter of commission_on_network
// (WebSocketControllerHandler.ts:1409-1435 at 0bd06f22): 1 short
// discriminator, 2 long discriminator, 3 vendor id, 4 device type, each
// needing a filter; 0 and any other filter_type commission any device with
// the passcode, as matterjs-server's "case 0: default:" (SR-P1-wire-04). A
// filter beyond its field's width is refused, not truncated into another
// device's value (SR-P1-data-05).
func commissionFilter(command string, filterType *int, filter *uint64) (discovery.Identifier, *protocol.Error) {
	ft := 0
	if filterType != nil {
		ft = *filterType
	}
	limit, ok := filterLimits[ft]
	if !ok {
		return discovery.AnyCommissionable(), nil
	}
	if filter == nil {
		return discovery.Identifier{}, invalidArgs(command, "filter_type %d needs a filter", ft)
	}
	if *filter > limit {
		return discovery.Identifier{}, invalidArgs(command, "filter %d is out of range for filter_type %d (0 to %d)", *filter, ft, limit)
	}
	switch ft {
	case 1:
		return discovery.ByShortDiscriminator(uint8(*filter)), nil //nolint:gosec // bounded by filterLimits
	case 2:
		return discovery.ByLongDiscriminator(uint16(*filter)), nil //nolint:gosec // bounded by filterLimits
	case 3:
		return discovery.ByVendor(uint16(*filter)), nil //nolint:gosec // bounded by filterLimits
	default:
		return discovery.ByDeviceType(uint32(*filter)), nil //nolint:gosec // bounded by filterLimits
	}
}

// filterLimits is the largest filter of each filtering filter_type: the
// width of the field it searches (a 4-bit short and a 12-bit long
// discriminator, a 16-bit vendor id, a 32-bit device type).
var filterLimits = map[int]uint64{1: 0xF, 2: 0xFFF, 3: 0xFFFF, 4: 0xFFFF_FFFF}

func announces(d *client.Device, ip netip.Addr) bool {
	for _, a := range d.Addresses {
		if a.IP.WithZone("") == ip {
			return true
		}
	}
	return false
}

// searchTimeout bounds a commissioning's search for the device: the
// caller's discovery_timeout_s, else Options.PairTimeout — three minutes
// unless the daemon sets another, matter.js's default search
// (docs/websockets_api.md:338; controller.DefaultPairTimeout). It is
// controller.PairOptions.SearchTimeout for commission_with_code and the
// window of commission_on_network's discovery; neither bounds the
// commissioning of the device found (go-fabric#666).
func (s *Server) searchTimeout(timeout time.Duration) time.Duration {
	if timeout > 0 {
		return timeout
	}
	return s.opts.PairTimeout
}

// capabilityBLE is the BLE bit of a QR payload's discovery capabilities
// (controller.PairingCode.Capabilities: bit 0 SoftAP, bit 1 BLE, bit 2 on
// the IP network; go-fabric controller/code.go:40-42 at v0.18.0).
const capabilityBLE = 1 << 1

// The reasons commission_with_code leaves BLE out, in their precedence
// (the first that holds is the reason): the names and order of
// go-fabric-ui's BLESkipReason (fabricui/controller.go:613-616 at
// v0.7.1; its bleFor, fabricui/gofabric/gofabric.go:259-282), so the
// pages and /ws state one decision in one vocabulary (owner, 2026-11-08).
const (
	bleSkipNoCentral   = "no_central"
	bleSkipNetworkOnly = "network_only"
	bleSkipCode        = "code_without_ble"
	bleSkipNoNetwork   = "no_network"
)

// bleNoNetworkHint goes with reason no_network: the one reason the
// operator can act on from the log line alone.
const bleNoNetworkHint = "store a credential with set_wifi_credentials/set_thread_dataset without an id, or name one"

// bleChoice is commission_with_code's BLE decision (docs/by_design.md
// B20): BLE is handed to go-fabric when the server has a central
// (--bluetooth-adapter or --bluetooth-proxy), network_only is false, the
// code does not rule BLE out (a manual code names no capabilities and
// allows every transport; a QR code allows BLE with bit 1) and a stored
// Wi-Fi or Thread credential can put the device on its network — go-fabric
// refuses BLE without a network to provision. reason is the first
// condition that fails, "" when BLE is used.
func bleChoice(central bool, pc controller.PairingCode, networkOnly bool, wifi *commissioner.WiFiNetwork, thread *commissioner.ThreadNetwork) (use bool, reason string) {
	switch {
	case !central:
		return false, bleSkipNoCentral
	case networkOnly:
		return false, bleSkipNetworkOnly
	case !pc.Manual && pc.Capabilities&capabilityBLE == 0:
		return false, bleSkipCode
	case wifi == nil && thread == nil:
		return false, bleSkipNoNetwork
	}
	return true, ""
}

// bleUsed are fabricserver.commission.ble's attributes: the network kind
// (wifi, thread, wifi+thread) and the stored entries' ids as the request
// named them or "default" — ids only, never an SSID, a password or a
// dataset (TestSecretsNotLogged).
func bleUsed(wifi *commissioner.WiFiNetwork, thread *commissioner.ThreadNetwork, wifiID, threadID *string) []slog.Attr {
	var kinds []string
	attrs := make([]slog.Attr, 0, 3)
	if wifi != nil {
		kinds = append(kinds, "wifi")
		attrs = append(attrs, slog.String("wifi_id", credentialID(wifiID)))
	}
	if thread != nil {
		kinds = append(kinds, "thread")
		attrs = append(attrs, slog.String("thread_id", credentialID(threadID)))
	}
	return append([]slog.Attr{slog.String("network", strings.Join(kinds, "+"))}, attrs...)
}

// bleSkipped are fabricserver.commission.ble_skipped's attributes: the
// reason, and for no_network the hint.
func bleSkipped(reason string) []slog.Attr {
	attrs := []slog.Attr{slog.String("reason", reason)}
	if reason == bleSkipNoNetwork {
		attrs = append(attrs, slog.String("hint", bleNoNetworkHint))
	}
	return attrs
}

// cmdParseOnboardingPayload decodes a QR or manual pairing code without
// contacting a device (controller.ParsePairingCode) — matterjs-server's
// #handleParseOnboardingPayload (WebSocketControllerHandler.ts:1360-1390):
// a QR code is {type: "qr", payloads: [{version, vendor_id, product_id,
// flow_type, discovery_capabilities, discriminator, setup_pin_code}]}, a
// manual code {type: "manual", short_discriminator, setup_pin_code,
// vendor_id, product_id}; vendor_id and product_id are left out where the
// code says 0 (docs/websockets_api.md, python client models.py:912-944).
// go-fabric's decoder reads one QR payload; a concatenated QR code ("*"
// between payloads) is refused as matter.js's single-payload decode
// refuses it.
func cmdParseOnboardingPayload(_ context.Context, _ *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Code *string `json:"code"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.Code == nil {
		return nil, invalidArgs(c.req.Command, "requires code as a string")
	}
	pc, perr := parseCode(*a.Code)
	if perr != nil {
		return nil, perr
	}
	if pc.Manual {
		return manualPayload{
			Type: "manual", ShortDiscriminator: pc.Discriminator, SetupPinCode: pc.Passcode,
			VendorID: nonZero(pc.VendorID), ProductID: nonZero(pc.ProductID),
		}, nil
	}
	return qrResult{Type: "qr", Payloads: []qrPayload{{
		Version: pc.Version, VendorID: nonZero(pc.VendorID), ProductID: nonZero(pc.ProductID),
		FlowType: pc.Flow, DiscoveryCapabilities: pc.Capabilities, Discriminator: pc.Discriminator, SetupPinCode: pc.Passcode,
	}}}, nil
}

// qrResult and manualPayload are QrOnboardingPayloadResult and
// ManualOnboardingPayloadResult (python client models.py:912-944).
type qrResult struct {
	Type     string      `json:"type"`
	Payloads []qrPayload `json:"payloads"`
}

type qrPayload struct {
	Version               uint8   `json:"version"`
	VendorID              *uint16 `json:"vendor_id,omitempty"`
	ProductID             *uint16 `json:"product_id,omitempty"`
	FlowType              uint8   `json:"flow_type"`
	DiscoveryCapabilities uint8   `json:"discovery_capabilities"`
	Discriminator         uint16  `json:"discriminator"`
	SetupPinCode          uint32  `json:"setup_pin_code"`
}

type manualPayload struct {
	Type               string  `json:"type"`
	ShortDiscriminator uint16  `json:"short_discriminator"`
	SetupPinCode       uint32  `json:"setup_pin_code"`
	VendorID           *uint16 `json:"vendor_id,omitempty"`
	ProductID          *uint16 `json:"product_id,omitempty"`
}

func nonZero(v uint16) *uint16 {
	if v == 0 {
		return nil
	}
	return &v
}

// discoverWindowList is how long discover listens before it answers:
// matterjs-server's 3 seconds (ControllerCommandHandler.ts:2141-2191).
const discoverWindowList = 3 * time.Second

// cmdDiscover lists the commissionable devices that answer within the
// window (controller.Controller.Discover) — CommissionableNodeData
// (packages/ws-client/src/models/model.ts:1825-1842), each
// device once.
func cmdDiscover(ctx context.Context, s *Server, _ *call) (any, *protocol.Error) {
	found, err := s.b().Discover(ctx, discovery.AnyCommissionable(), discoverWindowList)
	if err != nil {
		return nil, protocol.Errorf(protocol.UnknownError, "discover: %v", err)
	}
	out := make([]map[string]any, 0, len(found))
	for i := range found {
		out = append(out, commissionableData(&found[i]))
	}
	return out, nil
}

// discoverRound is one search of discoverUntil.
const discoverRound = 2 * time.Second

// discoverUntil searches for the device id selects in rounds until one
// answers or window passes; when want is valid, until one that announces
// want answers — ip_addr is a preference (SR-P4-wire-340): once a round
// found devices of id without want, the next round that finds devices of
// id answers them, so the fallback costs one round, not the window, which
// may be a commissioning window that closes meanwhile (SR-P4-wire-362); a
// round that finds none searches on, and when the window passes first the
// devices of the first round are answered (SR-P4-wire-382):
// controller.Controller.Discover returns what a whole search
// found, while matter.js's search for one device ends with the first
// answer (CommissioningController.commissionNode,
// CommissioningController.ts:462-500 at 862ad75f), so the server searches
// in short rounds (report S3, Q21).
func (s *Server) discoverUntil(ctx context.Context, id discovery.Identifier, want netip.Addr, window time.Duration) ([]client.Device, error) {
	deadline := time.Now().Add(window)
	var seen []client.Device
	for {
		round := min(discoverRound, time.Until(deadline))
		if round <= 0 {
			return seen, nil
		}
		found, err := s.b().Discover(ctx, id, round)
		if err != nil {
			return nil, err
		}
		for i := range found {
			if !want.IsValid() || announces(&found[i], want) {
				return found, nil
			}
		}
		if len(found) > 0 {
			if seen != nil {
				return found, nil
			}
			seen = found
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
}

func commissionableData(d *client.Device) map[string]any {
	m := map[string]any{
		"instance_name":      d.InstanceID,
		"long_discriminator": d.D,
		"commissioning_mode": d.CM,
	}
	if d.Hostname != "" {
		m["host_name"] = d.Hostname
	}
	addrs := make([]string, 0, len(d.Addresses))
	for _, a := range d.Addresses {
		addrs = append(addrs, a.IP.String())
		if _, ok := m["port"]; !ok && a.Port != 0 {
			m["port"] = a.Port
		}
	}
	m["addresses"] = addrs
	if d.VP != nil {
		parts := strings.SplitN(*d.VP, "+", 2)
		if v, ok := discovery.ParseTxtDecimal(parts[0], 0xFFFF); ok {
			m["vendor_id"] = v
		}
		if len(parts) == 2 {
			if p, ok := discovery.ParseTxtDecimal(parts[1], 0xFFFF); ok {
				m["product_id"] = p
			}
		}
	}
	if d.DT != nil {
		m["device_type"] = *d.DT
	}
	if d.DN != nil {
		m["device_name"] = *d.DN
	}
	if d.PI != nil {
		m["pairing_instruction"] = *d.PI
	}
	if d.PH != nil {
		m["pairing_hint"] = *d.PH
	}
	if d.SII != nil {
		m["mrp_retry_interval_idle"] = d.SII.Milliseconds()
	}
	if d.SAI != nil {
		m["mrp_retry_interval_active"] = d.SAI.Milliseconds()
	}
	if d.RI != nil {
		m["rotating_id"] = *d.RI
	}
	return m
}
