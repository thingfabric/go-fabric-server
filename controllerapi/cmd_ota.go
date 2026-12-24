// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strconv"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/softwareupdate"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// The OTA commands run on go-fabric's update manager (controller/softwareupdate,
// v0.34.0) — matterjs-server's checkNodeUpdate and updateNode
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:3178-3287 at
// 8ceddf9a) and initiateOtaUpload
// (packages/ws-controller/src/controller/OtaUploadRegistry.ts:140-175). The
// differences are in docs/protocol.md, section OTA.

var (
	otaRequestor    = schema.ClusterByName("OtaSoftwareUpdateRequestor")
	attrUpdateState = otaRequestor.AttributeByName("UpdateState")
	updateStateIdle = enumValue(attrUpdateState, "Idle")
)

// The refusals of matterjs-server's text (ControllerCommandHandler.ts:3180,
// :3261 at 8ceddf9a).
const (
	otaDisabled      = "OTA is disabled"
	errNoUpdateFound = "No update available for this node"
)

// enumValue is the value of the enum member name of attribute a.
func enumValue(a *schema.Attribute, name string) uint64 {
	for _, v := range a.Type.Enum.Values {
		if v.Name == name {
			return v.Value
		}
	}
	panic("controllerapi: no enum value " + name + " in " + a.Name)
}

// otaCommands are the commands the OTA push answers; without one
// (Services.OTA nil) they answer as otaRefused names, and they are left
// out of capabilities.
var otaCommands = map[string]bool{"check_node_update": true, "update_node": true, "initiate_ota_upload": true}

// otaRefused are the OTA commands' answers with OTA off, as
// matterjs-server answers with OTA disabled: check_node_update with
// UpdateCheckError (ControllerCommandHandler.ts:3179-3180 at 8ceddf9a),
// update_node with UpdateError (:3231-3232), initiate_ota_upload with
// OtaUploadError (OtaUploadRegistry.ts:141-143), not InvalidCommand —
// Home Assistant's update entity catches the update errors only.
var otaRefused = map[string]protocol.ErrorCode{
	"check_node_update":   protocol.UpdateCheckError,
	"update_node":         protocol.UpdateError,
	"initiate_ota_upload": protocol.OtaUploadError,
}

// cmdCheckNodeUpdate is checkNodeUpdate (ControllerCommandHandler.ts:3178-3223):
// the cached update, else a check of the node over the ledgers and the stored
// images, a hit cached. A failed check answers null, logged at warning with the
// products whose check failed; an unknown node answers NodeNotExists, as
// matterjs-server's registry does
// (packages/ws-controller/src/controller/Nodes.ts:44-50).
func cmdCheckNodeUpdate(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	o := s.otaService()
	var a nodeArg
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, id, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	info, ok := o.check(ctx, n, id)
	if !ok {
		return nil, nil
	}
	return wireUpdate(info), nil
}

// check is the update of the node: the cached one, else the manager's
// check of the node (QueryUpdates with the stored images), its hit
// cached.
func (o *otaService) check(ctx context.Context, n *client.Node, nodeID datatype.NodeID) (softwareupdate.SoftwareUpdateInfo, bool) {
	if info, ok := o.cached(nodeID); ok {
		return info, true
	}
	p, ok := n.PeerAddress()
	if !ok {
		return softwareupdate.SoftwareUpdateInfo{}, false
	}
	gen := o.generation()
	updates, err := o.cfg.Manager.QueryUpdates(ctx, n, true)
	for _, u := range updates {
		if u.Peer == p {
			o.remember(nodeID, u.Info, gen)
			return u.Info, true
		}
	}
	if err != nil {
		attrs := []slog.Attr{slog.Uint64("node_id", uint64(nodeID)), slog.Any("error", err)}
		for _, pe := range softwareupdate.ProductCheckErrors(err) {
			attrs = append(attrs, slog.String("product", strconv.FormatUint(uint64(pe.VendorID), 16)+"-"+strconv.FormatUint(uint64(pe.ProductID), 16)),
				slog.Uint64("running", uint64(pe.SoftwareVersion)))
		}
		o.log.LogAttrs(ctx, slog.LevelWarn, "fabricserver.ota.check_failed", attrs...)
	}
	return softwareupdate.SoftwareUpdateInfo{}, false
}

// updateArgs are update_node's arguments; software_version is an integer
// or a string of decimal digits.
type updateArgs struct {
	NodeID          *protocol.Uint64 `json:"node_id"`
	SoftwareVersion json.RawMessage  `json:"software_version"`
}

// targetVersion is update_node's software_version: a JSON integer, or a string of
// decimal digits only, within uint32. matterjs-server's parseInt reads "1.2.3" as
// 1 (packages/ws-controller/src/server/WebSocketControllerHandler.ts:2511-2515);
// such a string is refused here, naming the value.
func targetVersion(command string, raw json.RawMessage) (uint32, *protocol.Error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return 0, invalidArgs(command, "software_version is required")
	}
	text := string(t)
	if t[0] == '"' {
		if err := json.Unmarshal(t, &text); err != nil {
			return 0, invalidArgs(command, "software_version %s is not a version", t)
		}
		for _, r := range text {
			if r < '0' || r > '9' {
				return 0, invalidArgs(command, "software_version %q is not a decimal version number", text)
			}
		}
	}
	v, err := strconv.ParseUint(text, 10, 32)
	if err != nil || v == 0 {
		return 0, invalidArgs(command, "software_version %s is not a version number from 1 to %d", t, uint32(1<<32-1))
	}
	return uint32(v), nil
}

// cmdUpdateNode is updateNode (ControllerCommandHandler.ts:3230-3287), in
// its order and codes: an unknown node NodeNotExists; a node not
// connected, one whose requestor reports an update under way (UpdateState
// not Idle, 0/42/2) or whose update the manager runs, a node without an
// update, and a refusal of the manager UpdateError with its text;
// matterjs-server answers matter.js's OtaUpdateError so and passes any
// other error on (:3279-3284). The update is forced to the version, which
// is the consent update_node gives, and the answer is the update found,
// without waiting for it.
func cmdUpdateNode(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	o := s.otaService()
	var a updateArgs
	if err := c.args(&a); err != nil {
		return nil, err
	}
	version, perr := targetVersion(c.req.Command, a.SoftwareVersion)
	if perr != nil {
		return nil, perr
	}
	n, id, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	if !s.nodeAvailable(n) {
		return nil, protocol.Errorf(protocol.UpdateError, "Node %d is not connected. Retry later", id)
	}
	if raw, ok := s.cachedValue(n, 0, datatype.ClusterID(otaRequestor.ID), datatype.AttributeID(attrUpdateState.ID)); ok {
		if st, ok := uintOf(raw); ok && st != updateStateIdle {
			return nil, protocol.Errorf(protocol.UpdateError, "Node %d is already in the process of updating (state: %d)", id, st)
		}
	}
	p, ok := n.PeerAddress()
	if !ok {
		return nil, protocol.Errorf(protocol.UpdateError, "Node %d is not connected. Retry later", id)
	}
	for _, q := range o.cfg.Manager.QueuedUpdates() {
		if q.Peer == p && q.Status == softwareupdate.PendingInProgress {
			return nil, protocol.Errorf(protocol.UpdateError, "Node %d is already in the process of updating (state: %s)", id, q.Status)
		}
	}
	info, ok := o.check(ctx, n, id)
	if !ok {
		return nil, protocol.Errorf(protocol.UpdateError, errNoUpdateFound)
	}
	s.log.Info("fabricserver.ota.update_requested", slog.Uint64("node_id", uint64(id)), slog.Uint64("version", uint64(version)))
	if err := o.cfg.Manager.ForceUpdate(ctx, p, softwareupdate.Target{VendorID: info.VendorID, ProductID: info.ProductID, TargetSoftwareVersion: version}); err != nil {
		return nil, protocol.Errorf(protocol.UpdateError, "%v", err)
	}
	return wireUpdate(info), nil
}

// cmdInitiateOTAUpload is initiateOtaUpload (OtaUploadRegistry.ts:140-175):
// an upload id bound to this connection's client.
func cmdInitiateOTAUpload(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	t, perr := s.otaService().initiate(c.conn.remote)
	if perr != nil {
		return nil, perr
	}
	return t, nil
}

// nodeAvailable is the node's availability as get_nodes reports it.
func (s *Server) nodeAvailable(n *client.Node) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.nodes[n.ID()]
	return st != nil && st.available
}
