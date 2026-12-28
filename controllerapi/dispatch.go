// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"context"
	"fmt"
	"log/slog"
	"sort"

	"thingfabric.dev/go-fabric-server/protocol"
)

// call is one request being answered.
type call struct {
	conn *wsConn
	req  protocol.Request
	// after runs once the response is handed to the socket.
	after func()
	// ready lets the connection read its next frame: called by the
	// dispatcher before a handler runs, or by a handler of
	// preambleCommands once what it registers is registered; idempotent.
	ready func()
}

// preambleCommands register state a later frame of the connection names
// (a camera start, keyed candidates); their handlers call ready
// themselves.
var preambleCommands = map[string]bool{"camera_start_stream": true, "camera_provide_ice_candidates": true}

func (c *call) args(dst any) *protocol.Error {
	return protocol.DecodeArgs(c.req.Command, c.req.Args, dst)
}

type handler func(ctx context.Context, s *Server, c *call) (any, *protocol.Error)

// handlers is the command set — the dispatch of matterjs-server's
// #handleWebSocketRequest
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:944-1128),
// without the commands of planned. start_listening is answered by the
// dispatcher itself (it must hold the server's lock while it answers).
var handlers map[string]handler

func init() {
	handlers = map[string]handler{
		"server_info":                   cmdServerInfo,
		"diagnostics":                   cmdDiagnostics,
		"get_loglevel":                  cmdGetLogLevel,
		"set_loglevel":                  cmdSetLogLevel,
		"get_nodes":                     cmdGetNodes,
		"get_node":                      cmdGetNode,
		"commission_with_code":          cmdCommissionWithCode,
		"commission_on_network":         cmdCommissionOnNetwork,
		"parse_onboarding_payload":      cmdParseOnboardingPayload,
		"discover_commissionable_nodes": cmdDiscover,
		"discover":                      cmdDiscover,
		"read_attribute":                cmdReadAttribute,
		"read":                          cmdRead,
		"write_attribute":               cmdWriteAttribute,
		"write_atomic_attribute":        cmdWriteAtomicAttribute,
		"device_command":                cmdDeviceCommand,
		"batched_device_commands":       cmdBatchedDeviceCommands,
		"subscribe":                     cmdSubscribe,
		"unsubscribe":                   cmdUnsubscribe,
		"enable_auto_subscription":      cmdSetAutoSubscription,
		"disable_auto_subscription":     cmdSetAutoSubscription,
		"remove_node":                   cmdRemoveNode,
		"interview_node":                cmdInterviewNode,
		"ping_node":                     cmdPingNode,
		"get_node_ip_addresses":         cmdGetNodeIPAddresses,
		"open_commissioning_window":     cmdOpenCommissioningWindow,
		"set_wifi_credentials":          cmdSetWifiCredentials,
		"remove_wifi_credentials":       cmdRemoveWifiCredentials,
		"set_thread_dataset":            cmdSetThreadDataset,
		"remove_thread_dataset":         cmdRemoveThreadDataset,
		"get_all_credentials":           cmdGetAllCredentials,
		"set_group":                     cmdSetGroup,
		"remove_group":                  cmdRemoveGroup,
		"get_groups":                    cmdGetGroups,
		"set_default_fabric_label":      cmdSetDefaultFabricLabel,
		"get_fabric_label":              cmdGetFabricLabel,
		"get_matter_fabrics":            cmdGetMatterFabrics,
		"remove_matter_fabric":          cmdRemoveMatterFabric,
		"set_acl_entry":                 cmdSetACLEntry,
		"set_node_binding":              cmdSetNodeBinding,
		"get_vendor_names":              cmdGetVendorNames,
		"get_icd_state":                 cmdGetICDState,
		"register_icd":                  cmdRegisterICD,
		"unregister_icd":                cmdUnregisterICD,
		"resync_icd":                    cmdResyncICD,
		"get_network_topology":          cmdGetNetworkTopology,
		"import_test_node":              cmdImportTestNode,
		"camera_get_capabilities":       cmdCameraGetCapabilities,
		"camera_snapshot":               cmdCameraSnapshot,
		"camera_release_stream":         cmdCameraReleaseStream,
		"camera_stop_stream":            cmdCameraStopStream,
		"camera_provide_answer":         cmdCameraProvideAnswer,
		"camera_start_stream":           cmdCameraStartStream,
		"camera_provide_ice_candidates": cmdCameraProvideICECandidates,
		"send_webrtc_provider_command":  cmdSendWebRTCProviderCommand,
		"check_node_update":             cmdCheckNodeUpdate,
		"update_node":                   cmdUpdateNode,
		"initiate_ota_upload":           cmdInitiateOTAUpload,
		"get_diagnostic_reports":        cmdGetDiagnosticReports,
		"get_diagnostic_report":         cmdGetDiagnosticReport,
		"diagnose":                      cmdDiagnose,

		"update_operational_certificate": cmdUpdateOperationalCertificate,
	}
}

// planned names why a command of matterjs-server's dispatch is not
// answered: the work it waits for, in go-fabric or here.
var planned = map[string]string{
	"get_thread_border_routers": borderRouterRoute,
	"get_thread_diagnostics":    threadRoute,
}

// What the stubs wait for: routes of go-fabric. Its border-router registry
// (thread/brdiscovery/registry.go:79-95 at v0.46.0, Entry) has no addresses,
// sources, ports or the further TXT fields of matter.js's BorderRouterEntry
// (packages/thread-br-client/src/discovery/BorderRouterEntry.ts:15-54 at
// effbe2151), which get_thread_border_routers answers.
const (
	threadRoute       = "needs a Thread border router route in go-fabric (ADR 0027: the OTBR client and ThreadNetworkDiagnostics)"
	borderRouterRoute = "needs go-fabric's border-router registry carrying the whole entry (ADR 0027: addresses, sources, the meshcop and TREL ports, the TXT tv, sv, rv, dd/ai, sb, at, pt and dn)"
)

// gap is the answer of a command whose route the backend does not offer:
// InvalidCommand naming what is missing. Such a command is not in
// capabilities. go-fabric's controller facade has no gap left since
// v0.12.1; a backend started without a camera service
// (Services.Camera) does not offer the camera commands.
type gap struct {
	needs string
}

func (s *Server) gapOf(command string) *gap {
	if cameraCommands[command] && s.cameraService() == nil {
		return &gap{needs: "a camera service (controllerapi.Services.Camera), which this backend was started without"}
	}
	if protocol.IsReportCommand(command) && s.reportSource() == nil {
		return &gap{needs: "a diagnostic report source (controllerapi.Services.Reports), which this backend was started without"}
	}
	return nil
}

// Capabilities are the commands this server answers, sorted — the
// capabilities list of server_info (our extension).
func (s *Server) Capabilities() []string {
	out := []string{"start_listening"}
	for name := range handlers {
		if otaCommands[name] && s.otaService() == nil {
			continue
		}
		if s.gapOf(name) == nil {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// handle answers one frame; ready is called once the frame's preamble
// ran (call.ready), at the latest when it is answered.
func (s *Server) handle(ctx context.Context, conn *wsConn, frame []byte, release func()) {
	defer release()
	req, perr := protocol.DecodeRequest(frame)
	if perr != nil {
		conn.reply(perr.MessageID, perr)
		return
	}
	if s.log.Enabled(ctx, slog.LevelDebug) {
		attrs := []slog.Attr{slog.String("conn", conn.id), slog.String("command", protocol.Clip(req.Command, protocol.LoggedInputBytes)), slog.String("message_id", protocol.Clip(req.MessageID.String(), protocol.LoggedInputBytes))}
		if args, ok := loggedArgs(req.Command, req.Args); ok {
			attrs = append(attrs, slog.Any("args", args))
		}
		s.log.LogAttrs(ctx, slog.LevelDebug, "fabricserver.ws.request", attrs...)
	}
	if req.Command == "start_listening" {
		s.startListening(conn, req)
		return
	}
	// The connection hears the camera's events from here on, not from the
	// answer on: a command can raise them while it runs.
	s.cameraOptIn(conn, req.Command)
	if protocol.IsReportCommand(req.Command) {
		conn.reports.Store(true)
	}
	c := &call{conn: conn, req: req, ready: release}
	if !preambleCommands[req.Command] {
		release()
	}
	result, err := s.dispatch(ctx, c)
	if err != nil {
		err.MessageID = req.MessageID
		// The command and the details quote the client's input: cut, as
		// on /bridge.
		s.log.Info("fabricserver.ws.error", slog.String("conn", conn.id), slog.String("command", protocol.Clip(req.Command, protocol.LoggedInputBytes)), slog.Int("code", int(err.ErrorCode)), slog.String("details", protocol.Clip(loggedDetails(req.Command, req.Args, err.Details), protocol.LoggedInputBytes)))
		conn.reply(req.MessageID, err)
	} else {
		conn.reply(req.MessageID, protocol.Result{MessageID: req.MessageID, Result: result})
	}
	if c.after != nil {
		c.after()
	}
}

func (s *Server) dispatch(ctx context.Context, c *call) (result any, err *protocol.Error) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("fabricserver.ws.panic", slog.String("command", c.req.Command), slog.Any("panic", r))
			result, err = nil, protocol.Errorf(protocol.UnknownError, "%s failed: %v", c.req.Command, r)
		}
	}()
	h, ok := handlers[c.req.Command]
	if !ok {
		if why, ok := planned[c.req.Command]; ok {
			return nil, protocol.Errorf(protocol.InvalidCommand, "not implemented in go-fabric-server %s; %s", s.opts.Version, why)
		}
		return nil, protocol.Errorf(protocol.InvalidCommand, "Unknown command: %s", c.req.Command)
	}
	if otaCommands[c.req.Command] && s.otaService() == nil {
		return nil, protocol.Errorf(otaRefused[c.req.Command], otaDisabled)
	}
	if g := s.gapOf(c.req.Command); g != nil {
		return nil, protocol.Errorf(protocol.InvalidCommand, "not implemented in go-fabric-server %s; needs %s", s.opts.Version, g.needs)
	}
	if tn, ok, perr := s.testNodeFor(c); ok {
		if perr != nil {
			return nil, perr
		}
		return testCommands[c.req.Command](s, c, tn)
	}
	return h(ctx, s, c)
}

// startListening answers start_listening with every node and switches the
// connection's events on once the answer is handed to the socket
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:834-847,
// :1218-1223). It holds the server's lock throughout, so no event is emitted
// between the dump and the switch.
func (s *Server) startListening(conn *wsConn, req protocol.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	nodes := s.nodeListLocked(false)
	b, err := protocol.Encode(protocol.Result{MessageID: req.MessageID, Result: nodes})
	if err != nil {
		b = protocol.MustEncode(&protocol.Error{MessageID: req.MessageID, ErrorCode: protocol.UnknownError, Details: err.Error()})
	}
	conn.send.SendReliable(b)
	conn.listening = true
}

func invalidArgs(command, format string, args ...any) *protocol.Error {
	return protocol.Errorf(protocol.InvalidArguments, "%s: %s", command, fmt.Sprintf(format, args...))
}
