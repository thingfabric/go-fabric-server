// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"encoding/binary"
	"fmt"
	"log/slog"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	model "thingfabric.dev/go-fabric/schema"

	"thingfabric.dev/go-fabric-server/protocol"
)

// eventHistorySize is matterjs-server's EVENT_HISTORY_SIZE
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:113), the
// events diagnostics returns.
const eventHistorySize = 25

// nodeEventData is MatterNodeEvent
// (packages/ws-client/src/models/model.ts:1542-1552).
type nodeEventData struct {
	NodeID        uint64 `json:"node_id"`
	EndpointID    uint16 `json:"endpoint_id"`
	ClusterID     uint32 `json:"cluster_id"`
	EventID       uint32 `json:"event_id"`
	EventNumber   uint64 `json:"event_number"`
	Priority      uint8  `json:"priority"`
	Timestamp     uint64 `json:"timestamp"`
	TimestampType int    `json:"timestamp_type"`
	Data          any    `json:"data"`
}

// eventData converts an event of a report — matterjs-server's
// convertEventToWebSocket
// (packages/ws-controller/src/server/Converters.ts:761-795): the epoch
// timestamp (type 1), else the system timestamp (type 0), else the reception
// time (type 2). A delta the interaction layer resolved (ResolvedTimestamp,
// per ReportData message as matter.js) goes out as the absolute time on its
// clock: type 1 for a delta epoch, type 0 for a delta system timestamp;
// matterjs-server takes the clock from the resolved occurrence instead
// (packages/ws-controller/src/controller/eventTimestamps.ts:14-44;
// docs/protocol.md, "Event timestamps"). The raw delta never goes out as a
// POSIX time.
func eventData(version *model.VersionProfile, nodeID datatype.NodeID, e *client.EventData) nodeEventData {
	d := nodeEventData{
		NodeID: uint64(nodeID), EndpointID: uint16(e.Path.Endpoint), ClusterID: uint32(e.Path.Cluster), EventID: uint32(e.Path.Event),
		EventNumber: uint64(e.Number), Priority: uint8(e.Priority),
	}
	switch {
	case e.EpochTimestamp != nil:
		d.Timestamp, d.TimestampType = *e.EpochTimestamp, 1
	case e.SystemTimestamp != nil:
		d.Timestamp, d.TimestampType = *e.SystemTimestamp, 0
	case e.ResolvedTimestamp != nil && e.DeltaEpochTimestamp != nil:
		d.Timestamp, d.TimestampType = *e.ResolvedTimestamp, 1
	case e.ResolvedTimestamp != nil && e.DeltaSystemTimestamp != nil:
		d.Timestamp, d.TimestampType = *e.ResolvedTimestamp, 0
	default:
		d.Timestamp, d.TimestampType = uint64(time.Now().UnixMilli()), 2 //nolint:gosec // the wall clock is after 1970
	}
	if e.HasValue {
		d.Data = eventJSON(version, e.Path.Cluster, e.Path.Event, e.Value)
	}
	return d
}

// eventFrame is the frame of an event; nil, which the send path skips, when
// data does not encode. That is logged and costs the one event: the callers
// are callbacks and goroutines of the server's own, where nobody above would
// take a panic.
func (s *Server) eventFrame(event string, data any) []byte {
	b, err := protocol.Encode(protocol.Event{Event: event, Data: data})
	if err != nil {
		s.log.Error("fabricserver.ws.encode", slog.String("event", event), slog.Any("err", err))
		return nil
	}
	return b
}

// nodeEvent forwards an event the default subscription reported as
// node_event (droppable under backpressure) and keeps it for diagnostics.
func (s *Server) nodeEvent(version *model.VersionProfile, local string, e client.EventData) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.nodes[local]
	if st == nil || s.closing {
		return
	}
	d := eventData(version, st.nodeID, &e)
	if e.HasValue && !renderable(e.Value) {
		s.warnNested(st, slog.String("event", fmt.Sprintf("%d/%d/%d", e.Path.Endpoint, e.Path.Cluster, e.Path.Event)))
	}
	s.history = append(s.history, d)
	if len(s.history) > eventHistorySize {
		s.history = s.history[len(s.history)-eventHistorySize:]
	}
	frame := s.eventFrame("node_event", d)
	s.emitLocked(func(c *wsConn) { c.send.SendOrdered(frame, true) })
}

// serverInfoData is ServerInfoMessage
// (packages/ws-client/src/models/model.ts:1565-1582) with our
// capabilities extension.
type serverInfoData struct {
	FabricID                  uint64   `json:"fabric_id"`
	CompressedFabricID        uint64   `json:"compressed_fabric_id"`
	FabricIndex               *uint8   `json:"fabric_index,omitempty"`
	SchemaVersion             int      `json:"schema_version"`
	MinSupportedSchemaVersion int      `json:"min_supported_schema_version"`
	SDKVersion                string   `json:"sdk_version"`
	WifiCredentialsSet        bool     `json:"wifi_credentials_set"`
	WifiSSID                  *string  `json:"wifi_ssid,omitempty"`
	ThreadCredentialsSet      bool     `json:"thread_credentials_set"`
	BluetoothEnabled          bool     `json:"bluetooth_enabled"`
	BLEProxyEnabled           bool     `json:"ble_proxy_enabled"`
	ControllerNodeID          *uint64  `json:"controller_node_id,omitempty"`
	Capabilities              []string `json:"capabilities"`
}

// serverInfo builds server_info —
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:1163-1183.
// sdk_version has matterjs-server's form, "<server>/<version>
// (<stack>/<version>)".
func (s *Server) serverInfo() serverInfoData {
	info := serverInfoData{
		SchemaVersion:             protocol.SchemaVersion,
		MinSupportedSchemaVersion: protocol.MinSupportedSchemaVersion,
		SDKVersion:                fmt.Sprintf("go-fabric-server/%s (go-fabric/%s)", s.opts.Version, s.opts.GoFabricVersion),
		Capabilities:              s.Capabilities(),
		// matterjs-server's commandHandler.bleEnabled: a BLE backend is
		// configured
		// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:1180).
		// ble_proxy_enabled stays false: it is matterjs-server's /ble
		// endpoint, not ours.
		BluetoothEnabled: s.opts.BLE != nil,
	}
	if b := s.b(); b != nil {
		if f := b.Fabric(); f != nil {
			info.FabricID = uint64(f.FabricID)
			if f.Identity != nil {
				info.CompressedFabricID = binary.BigEndian.Uint64(f.Identity.CompressedFabricID[:])
			}
			if f.FabricIndex != 0 {
				idx := uint8(f.FabricIndex)
				info.FabricIndex = &idx
			}
			nodeID := uint64(f.RootNodeID)
			info.ControllerNodeID = &nodeID
		}
	}
	wifi, thread := s.cfg.defaults()
	if wifi != nil && wifi.SSID != "" && wifi.Credentials != "" {
		info.WifiCredentialsSet = true
		ssid := wifi.SSID
		info.WifiSSID = &ssid
	}
	info.ThreadCredentialsSet = thread != nil && thread.Dataset != ""
	return info
}

// broadcastServerInfo sends server_info_updated to every connection
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:1189-1216;
// reliable, not only to the listening ones).
func (s *Server) broadcastServerInfo() {
	frame := s.eventFrame("server_info_updated", s.serverInfo())
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		c.send.SendReliable(frame)
	}
}
