// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/server/WebSocketControllerHandler.ts (matterjs-server) — pin lifts are followed function by function.

package controllerapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"time"

	"thingfabric.dev/go-fabric/client/discovery"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/commissioner"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/diagreport"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/protocol"
)

// maxDiscoveryTimeout is matterjs-server's MAX_DISCOVERY_TIMEOUT_S, 48 hours
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:252-253 at
// 8e5c5ea4).
const maxDiscoveryTimeout = 48 * time.Hour

// discoveryTimeout reads discovery_timeout_s: above 0, at most 48 hours,
// null as not given (docs/websockets_api.md:338-342), refused with
// matterjs-server's text (discoveryTimeoutOf,
// WebSocketControllerHandler.ts:255-265). The bound is checked on the
// number before it becomes a time.Duration, so no value wraps past it.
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
// (controller.ParsePairingCode). A code it refuses is InvalidArguments with
// reason invalid-payload and the details matterjs-server gives
// (packages/ws-controller/src/controller/onboardingPayload.ts:40-52 at 8e5c5ea4:
// "Invalid pairing code: <message>").
func parseCode(code string) (controller.PairingCode, *protocol.Error) {
	pc, err := controller.ParsePairingCode(code)
	if err != nil {
		return pc, protocol.Errorf(protocol.InvalidArguments, "Invalid pairing code: %v", err).WithReason(protocol.ReasonInvalidPayload)
	}
	return pc, nil
}

// pair is Controller.Pair for a client's command. The search for the device
// and the attempts on its passcode end with ctx, the client's: nobody waits for
// a device that shows up later, and the call holds its connection's slot. Once
// a device took the passcode the commissioning outlives the client
// ([Server.commissionContext]). matterjs-server goes on in both cases
// (docs/by_design.md B44).
func (s *Server) pair(ctx context.Context, target controller.PairTarget, opts controller.PairOptions) (*client.Node, error) {
	pctx, cancel := s.commissionContext(ctx)
	defer cancel()
	follow := context.AfterFunc(ctx, cancel)
	defer follow()
	report := opts.Progress
	opts.Progress = func(ctx context.Context, step controller.PairingStep) {
		// go-fabric reports PASE as succeeded for the one device that took
		// the passcode, and every step of the commissioning after it.
		if step.Name != commissioner.StepDiscovery && (step.Name != commissioner.StepPASE || step.Phase == controller.PairingSucceeded) &&
			step.Name != controller.PairingStepDiscoveryIP && step.Name != controller.PairingStepDiscoveryBLE {
			follow()
		}
		if report != nil {
			report(ctx, step)
		}
	}
	return s.b().Pair(pctx, target, opts)
}

// commissionContext is a commissioning's context: it outlives the
// connection that asked for it (a half-done commissioning would leave the
// device with a fail-safe armed) and ends when Shutdown begins — given up
// as a caller's cancellation, for which go-fabric expires the device's
// fail-safe (at most 2 s) so the device rolls back. It has no deadline:
// discovery_timeout_s bounds the search only ([Server.searchTimeout]), and
// the commissioning of a device that was found keeps go-fabric's own
// budgets and the fail-safe (controller.PairOptions.CommissionTimeout,
// go-fabric#554). matterjs-server passes the argument as the
// commissioning's discoveryTimeout (WebSocketControllerHandler.ts:1318,
// :1356, :1409 at 8e5c5ea4), which covers the PASE session as well as the
// search; it puts no limit on the steps after PASE
// (docs/websockets_api.md:338-342).
func (s *Server) commissionContext(ctx context.Context) (context.Context, context.CancelFunc) {
	dctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(s.life, cancel)
	return dctx, func() { stop(); cancel() }
}

// CommissionBackstop bounds every commissioning of the server — of the
// device commission_with_code or commission_on_network finds, and the pages' (PairOptions) — from PASE to the node's start
// (controller.PairOptions.CommissionTimeout, go-fabric#554).
// matterjs-server states no limit for the steps after PASE
// (docs/websockets_api.md:338-342 at 8e5c5ea4); a server that many clients
// share needs one: the device's
// MaxCumulativeFailsafeSeconds reaches about 18 h and an absent one sets
// no cumulative bound, so a slow or hostile device could hold a /ws
// in-flight slot that long. No real device's commissioning comes near it.
const CommissionBackstop = 15 * time.Minute

// DefaultRegulatoryLocation and DefaultCountryCode are the regulatory
// configuration a commissioning sends without a setting: the two values
// matterjs-server gives matter.js for every commissioning
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:2513-2514
// at 8e5c5ea4), in place of go-fabric's own default location, Outdoor
// (commissioner.DefaultRegulatoryLocation). "XX" names no country.
const (
	DefaultRegulatoryLocation = node.RegulatoryIndoorOutdoor
	DefaultCountryCode        = commissioner.DefaultRegulatoryCountryCode
)

// pairOptions are the pairing options of the server's mode, the template of
// every commissioning: with --disable-auto-subscription a new node gets no
// subscription of the server's; the attestation policy is the server's
// (--enable-test-net-dcl accepts the findings of a test certificate); the
// commissioning of the device found is bounded by CommissionBackstop; the
// regulatory configuration is the server's setting.
func (s *Server) pairOptions() controller.PairOptions {
	o := controller.PairOptions{OnAttestationFailure: s.opts.Attestation, CommissionTimeout: CommissionBackstop}
	location := DefaultRegulatoryLocation
	if s.opts.RegulatoryLocation != nil {
		location = *s.opts.RegulatoryLocation
	}
	o.RegulatoryLocation, o.RegulatoryCountryCode = &location, cmp.Or(s.opts.RegulatoryCountryCode, DefaultCountryCode)
	if s.opts.DisableAutoSubscription {
		o.AutoSubscribe = client.AutoSubscribeOff
	}
	return o
}

// termsArgs are the user's acknowledgement of a device's terms and
// conditions, on commission_with_code and commission_on_network (our
// extension): the version of the terms and the bits of the accepted ones.
type termsArgs struct {
	TCVersion          *uint16 `json:"tc_version"`
	TCAcknowledgements *uint16 `json:"tc_acknowledgements"`
}

// acknowledgement is what the commissioning sends the device
// (controller.PairOptions.TermsAndConditions): nil without the arguments,
// since the server accepts nothing on its own; one without the other is
// refused.
func (a termsArgs) acknowledgement(command string) (*controller.TermsAndConditionsAcknowledgement, *protocol.Error) {
	switch {
	case a.TCVersion == nil && a.TCAcknowledgements == nil:
		return nil, nil
	case a.TCVersion == nil || a.TCAcknowledgements == nil:
		return nil, invalidArgs(command, "tc_version and tc_acknowledgements are given together or not at all")
	}
	return &controller.TermsAndConditionsAcknowledgement{Version: *a.TCVersion, Acknowledgements: *a.TCAcknowledgements}, nil
}

// bleNetwork picks the stored credentials a BLE commissioning provisions:
// the ids given, else the default entries; an id given that is not stored
// is InvalidArguments (matterjs-server WebSocketControllerHandler.ts:1316-1363,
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
// (controller.Controller.Pair) and answers its node data. Over DNS-SD by default;
// over BLE (controller.PairOptions.BLE, go-fabric v0.12.1) when bleChoice says so
// — matterjs-server takes BLE whenever it is enabled and network_only is false
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:2447-2602).
// The decision is logged, never silent (fabricserver.commission.ble or
// .ble_skipped), when the server has a central to decide about.
func cmdCommissionWithCode(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Code              *string         `json:"code"`
		NetworkOnly       bool            `json:"network_only"`
		WifiCredentialsID *string         `json:"wifi_credentials_id"`
		ThreadDatasetID   *string         `json:"thread_dataset_id"`
		DiscoveryTimeoutS json.RawMessage `json:"discovery_timeout_s"`
		termsArgs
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
	terms, perr := a.acknowledgement(c.req.Command)
	if perr != nil {
		return nil, perr
	}
	wifi, thread, perr := s.bleNetwork(c.req.Command, a.WifiCredentialsID, a.ThreadDatasetID)
	if perr != nil {
		return nil, perr
	}
	opts := s.pairOptions()
	opts.TermsAndConditions = terms
	central := s.ble()
	use, reason := bleChoice(central != nil, pc, a.NetworkOnly, wifi, thread)
	switch {
	case use:
		opts.BLE, opts.WiFi, opts.Thread = central, wifi, thread
		attrs := bleUsed(wifi, thread, a.WifiCredentialsID, a.ThreadDatasetID)
		var stale *staleDataset
		if thread != nil {
			d := datasetIdentity(thread.OperationalDataset)
			attrs = append(attrs, d.attrs("thread_")...)
			stale = s.cfg.staleThread(credentialID(a.ThreadDatasetID), d)
		}
		s.log.LogAttrs(ctx, slog.LevelInfo, "fabricserver.commission.ble", attrs...)
		s.logStale(ctx, "commission", stale)
	case central != nil:
		s.log.LogAttrs(ctx, slog.LevelInfo, "fabricserver.commission.ble_skipped", bleSkipped(reason)...)
	}
	opts.SearchTimeout = s.searchTimeout(timeout)
	known := s.onFabric()
	n, err := s.pair(ctx, controller.ByCode(*a.Code), opts)
	return s.commissioned(ctx, known, n, err)
}

// onFabric are the nodes commissioned now.
func (s *Server) onFabric() map[*client.Node]bool {
	nodes := map[*client.Node]bool{}
	for _, n := range s.b().Registry().Commissioned() {
		nodes[n] = true
	}
	return nodes
}

// commissioned is the answer of a commissioning that ended with n and err: the
// new node's data when the device joined our fabric, whatever failed after that
// — the node's first read, a save —, for a client told of a failure would pair a
// device that no longer takes its code. The failure is logged, with the report
// that holds it. An error of a node that was on our fabric before (known), or
// that another command commissions, is this command's: it commissioned nothing.
// matterjs-server answers such a failure
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:2549-2553,
// :2593-2598 at 8e5c5ea4; docs/protocol.md).
func (s *Server) commissioned(ctx context.Context, known map[*client.Node]bool, n *client.Node, err error) (any, *protocol.Error) {
	if err != nil && (!joined(n) || known[n] || errors.Is(err, client.ErrFabricOperationInProgress)) {
		return nil, commissionError(err)
	}
	d, ok := s.nodeDataOf(n)
	switch {
	case !ok && err != nil:
		return nil, commissionError(err)
	case err != nil:
		report, _ := diagreport.ReportID(err)
		s.log.ErrorContext(ctx, "fabricserver.commission.incomplete", slog.Uint64("node_id", d.NodeID), slog.String("report", report), slog.Any("error", err))
	case !ok:
		return nil, protocol.Errorf(protocol.NodeCommissionFailed, "the commissioned node has no peer address").WithReason(protocol.ReasonOther)
	}
	return d, nil
}

// cmdCommissionOnNetwork finds the device on the network by filter
// (0 none, 1 short discriminator, 2 long discriminator, 3 vendor id, 4
// device type; docs/websockets_api.md:361-366) and commissions it with
// setup_pin_code through the pairing pipeline of commission_with_code and
// the pages (controller.ByPasscode): every device the filter selects gets
// the passcode tried on it, and the first to accept it is commissioned.
// With ip_addr the device at that address is tried first
// ([Server.pairOnNetwork]). A passcode the setup codes refuse is
// InvalidArguments, before the search.
func cmdCommissionOnNetwork(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		SetupPinCode      *uint32         `json:"setup_pin_code"`
		FilterType        *int            `json:"filter_type"`
		Filter            *uint64         `json:"filter"`
		IPAddr            *string         `json:"ip_addr"`
		DiscoveryTimeoutS json.RawMessage `json:"discovery_timeout_s"`
		termsArgs
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.SetupPinCode == nil {
		return nil, invalidArgs(c.req.Command, "setup_pin_code is required")
	}
	// A passcode the setup codes refuse is the caller's argument, refused
	// before the search as an undecodable pairing code is:
	// go-fabric's rule through its facade (controller.ValidatePasscode,
	// the check controller.ByPasscode applies, go-fabric#679). The value stays
	// out of the answer.
	if err := controller.ValidatePasscode(*a.SetupPinCode); err != nil {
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
		// filter's alone: matterjs-server too takes no ip_addr starting
		// with fe80 (WebSocketControllerHandler.ts:1410-1411 at 8e5c5ea4).
		if want.Is6() && want.IsLinkLocalUnicast() {
			want = netip.Addr{}
		}
	}
	timeout, perr := discoveryTimeout(c.req.Command, a.DiscoveryTimeoutS)
	if perr != nil {
		return nil, perr
	}
	terms, perr := a.acknowledgement(c.req.Command)
	if perr != nil {
		return nil, perr
	}
	opts := s.pairOptions()
	opts.TermsAndConditions = terms
	known := s.onFabric()
	n, err := s.pairOnNetwork(ctx, controller.ByPasscode(id, *a.SetupPinCode), want, s.searchTimeout(timeout), opts)
	return s.commissioned(ctx, known, n, err)
}

// commissionFilter is the discovery filter of commission_on_network
// (WebSocketControllerHandler.ts:1414-1440 at 8e5c5ea4): 1 short
// discriminator, 2 long discriminator, 3 vendor id, 4 device type, each
// needing a filter; 0 and any other filter_type commission any device with
// the passcode, as in matterjs-server (:1435-1439). A filter beyond its
// field's width is refused, not truncated into another device's value.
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
		return discovery.ByVendor(datatype.VendorID(*filter)), nil //nolint:gosec // bounded by filterLimits
	default:
		return discovery.ByDeviceType(datatype.DeviceTypeID(*filter)), nil //nolint:gosec // bounded by filterLimits
	}
}

// filterLimits is the largest filter of each filtering filter_type: the
// width of the field it searches (a 4-bit short and a 12-bit long
// discriminator, a 16-bit vendor id, a 32-bit device type).
var filterLimits = map[int]uint64{1: 0xF, 2: 0xFFF, 3: 0xFFFF, 4: 0xFFFF_FFFF}

// operationalPort is the port commission_on_network dials at ip_addr, as
// matterjs-server does
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:1411 at
// 8e5c5ea4).
const operationalPort = 5540

// pairOnNetwork commissions target: at addr first when it is valid, without
// a search and with go-fabric's own time for PASE, then, when no device was
// commissioned there, by the search. matterjs-server does the same
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:2539-2589
// at 8e5c5ea4), but also searches after a refused attestation; here that
// refusal is the answer (docs/by_design.md B16), and so is a device there that
// requires terms opts does not acknowledge. A closed controller, an
// option go-fabric refuses, the server's shutdown and the client's end stop the
// command too: a search would fail for the same reason, or for nobody.
func (s *Server) pairOnNetwork(ctx context.Context, target controller.PairTarget, addr netip.Addr, search time.Duration, opts controller.PairOptions) (*client.Node, error) {
	if addr.IsValid() {
		direct := opts
		direct.Address = net.UDPAddrFromAddrPort(netip.AddrPortFrom(addr, operationalPort))
		n, err := s.pair(ctx, target, direct)
		var terms *commissioner.TermsRequiredError
		if err == nil || ctx.Err() != nil || s.life.Err() != nil || joined(n) ||
			errors.Is(err, commissioner.ErrAttestationRejected) || errors.As(err, &terms) ||
			errors.Is(err, controller.ErrConfiguration) || errors.Is(err, controller.ErrClosed) {
			return n, err
		}
		s.log.LogAttrs(ctx, slog.LevelInfo, "fabricserver.commission.address_failed",
			slog.String("address", addr.String()), slog.String("error", err.Error()))
	}
	opts.SearchTimeout = search
	return s.pair(ctx, target, opts)
}

// joined reports whether the node a failed pairing returned is on our
// fabric all the same: the failure came after the commissioning, and
// another attempt would meet a commissioned device.
func joined(n *client.Node) bool {
	return n != nil && n.IsCommissioned()
}

// searchTimeout bounds a commissioning's search for the device: the
// caller's discovery_timeout_s, else Options.PairTimeout — three minutes
// unless the daemon sets another, matter.js's default search
// (docs/websockets_api.md:340; controller.DefaultPairTimeout). It is
// controller.PairOptions.SearchTimeout on both commands, which also bounds
// the PASE sessions of the devices found; it does not bound the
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
// pages and /ws state one decision in one vocabulary.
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

// cmdParseOnboardingPayload decodes a QR or manual pairing code, with no device
// involved (controller.ParsePairingCode) — matterjs-server's
// #handleParseOnboardingPayload (WebSocketControllerHandler.ts:1365-1395): a QR
// code is {type: "qr", payloads: [{version, vendor_id, product_id, flow_type,
// discovery_capabilities, discriminator, setup_pin_code}]}, a manual code {type:
// "manual", short_discriminator, setup_pin_code, vendor_id, product_id}; a
// vendor_id or product_id of 0 in the code is omitted (docs/websockets_api.md,
// python_client/matter_server/common/models.py:913-945). go-fabric's decoder
// reads one QR payload and refuses a code of several with "*" between them;
// matterjs-server answers one entry for each, as matter.js splits such a code
// (packages/types/src/schema/PairingCodeSchema.ts:330-345 at effbe2151).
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
			VendorID: nonZero(uint16(pc.VendorID)), ProductID: nonZero(pc.ProductID),
		}, nil
	}
	return qrResult{Type: "qr", Payloads: []qrPayload{{
		Version: pc.Version, VendorID: nonZero(uint16(pc.VendorID)), ProductID: nonZero(pc.ProductID),
		FlowType: pc.Flow, DiscoveryCapabilities: pc.Capabilities, Discriminator: pc.Discriminator, SetupPinCode: pc.Passcode,
	}}}, nil
}

// qrResult and manualPayload are QrOnboardingPayloadResult and
// ManualOnboardingPayloadResult (python client models.py:913-945).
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
// matterjs-server's 3 seconds (ControllerCommandHandler.ts:2622-2672).
const discoverWindowList = 3 * time.Second

// cmdDiscover lists the commissionable devices that answer within the
// window (controller.Controller.Discover) — CommissionableNodeData
// (packages/ws-client/src/models/model.ts:1863-1880), each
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
