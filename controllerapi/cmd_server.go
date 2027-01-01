// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/server/WebSocketControllerHandler.ts (matterjs-server) — pin lifts are followed function by function.

package controllerapi

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"thingfabric.dev/go-fabric/controller/commissioner"
	"thingfabric.dev/go-fabric/thread"

	"thingfabric.dev/go-fabric-server/protocol"
)

func cmdServerInfo(_ context.Context, s *Server, _ *call) (any, *protocol.Error) {
	return s.serverInfo(), nil
}

// cmdDiagnostics is {info, nodes, events}
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:1055-1061).
func cmdDiagnostics(_ context.Context, s *Server, _ *call) (any, *protocol.Error) {
	info := s.serverInfo()
	s.mu.Lock()
	defer s.mu.Unlock()
	events := append([]any{}, s.history...)
	return map[string]any{"info": info, "nodes": s.nodeListLocked(false), "events": events}, nil
}

// The log level names of get_loglevel/set_loglevel (packages/ws-client/src/models/model.ts:1495-1511).
var levelNames = []struct {
	name  string
	level slog.Level
}{
	{"critical", slog.LevelError + 4},
	{"error", slog.LevelError},
	{"warning", slog.LevelWarn},
	{"notice", slog.LevelInfo + 2},
	{"info", slog.LevelInfo},
	{"debug", slog.LevelDebug},
}

func levelName(l slog.Level) string {
	for _, n := range levelNames {
		if l >= n.level {
			return n.name
		}
	}
	return "debug"
}

func parseLevel(s string) (slog.Level, bool) {
	switch strings.ToLower(s) {
	case "fatal":
		s = "critical"
	case "warn":
		s = "warning"
	}
	for _, n := range levelNames {
		if strings.EqualFold(n.name, s) {
			return n.level, true
		}
	}
	return 0, false
}

func (s *Server) logLevels() map[string]any {
	l := slog.LevelInfo
	if s.opts.LogLevel != nil {
		l = s.opts.LogLevel.Level()
	}
	// No file logging: the daemon logs to stderr (journald, docker logs).
	return map[string]any{"console_loglevel": levelName(l), "file_loglevel": nil}
}

func cmdGetLogLevel(_ context.Context, s *Server, _ *call) (any, *protocol.Error) {
	return s.logLevels(), nil
}

func cmdSetLogLevel(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Console *string `json:"console_loglevel"`
		File    *string `json:"file_loglevel"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.Console != nil {
		l, ok := parseLevel(*a.Console)
		if !ok {
			return nil, invalidArgs(c.req.Command, "console_loglevel %q is not one of critical, error, warning, notice, info, debug", *a.Console)
		}
		if s.opts.LogLevel != nil {
			s.opts.LogLevel.Set(l)
		}
	}
	if a.File != nil {
		if _, ok := parseLevel(*a.File); !ok {
			return nil, invalidArgs(c.req.Command, "file_loglevel %q is not one of critical, error, warning, notice, info, debug", *a.File)
		}
	}
	return s.logLevels(), nil
}

// --- credentials ---

// settingError is a store mutation's failure on the wire: a value the
// store refuses is InvalidArguments, anything else — a failed save of
// server.json, after which nothing changed — UnknownError.
func settingError(command string, err error) *protocol.Error {
	if isInvalidSetting(err) {
		return invalidArgs(command, "%v", err)
	}
	return protocol.Errorf(protocol.UnknownError, "%s: %v", command, err)
}

func cmdSetWifiCredentials(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		SSID        *string `json:"ssid"`
		Credentials *string `json:"credentials"`
		ID          *string `json:"id"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.SSID == nil || *a.SSID == "" {
		return nil, invalidArgs(c.req.Command, "ssid is required")
	}
	creds := ""
	if a.Credentials != nil {
		creds = *a.Credentials
	}
	if err := s.cfg.setWifi(credentialID(a.ID), *a.SSID, creds); err != nil {
		return nil, settingError(c.req.Command, err)
	}
	s.broadcastServerInfo()
	return struct{}{}, nil
}

func cmdSetThreadDataset(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Dataset *string `json:"dataset"`
		ID      *string `json:"id"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.Dataset == nil {
		return nil, invalidArgs(c.req.Command, "requires dataset to be a hex string")
	}
	if *a.Dataset == "" || !isHex(*a.Dataset) {
		return nil, invalidArgs(c.req.Command, "Invalid Thread operational dataset: must be a non-empty hex string with even length (each byte is two hex characters)")
	}
	// The dataset must also read as MeshCoP TLVs (go-fabric's thread
	// package): matterjs-server checks the hex only (#assertValidDatasetHex,
	// WebSocketControllerHandler.ts:2471-2485 at 8e5c5ea4), a dataset no
	// device could join is refused here.
	if _, err := thread.DecodeDatasetHex(*a.Dataset); err != nil {
		return nil, invalidArgs(c.req.Command, "Invalid Thread operational dataset: %v", err)
	}
	stale, err := s.storeThread(ctx, credentialID(a.ID), *a.Dataset)
	if err != nil {
		return nil, settingError(c.req.Command, err)
	}
	s.broadcastServerInfo()
	if stale != nil {
		return map[string]any{"warning": stale.String()}, nil
	}
	return struct{}{}, nil
}

func cmdRemoveWifiCredentials(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		ID *string `json:"id"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if err := s.cfg.removeWifi(credentialID(a.ID)); err != nil {
		return nil, protocol.Errorf(protocol.UnknownError, "%s: %v", c.req.Command, err)
	}
	s.broadcastServerInfo()
	return struct{}{}, nil
}

func cmdRemoveThreadDataset(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		ID *string `json:"id"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if err := s.cfg.removeThread(credentialID(a.ID)); err != nil {
		return nil, protocol.Errorf(protocol.UnknownError, "%s: %v", c.req.Command, err)
	}
	s.broadcastServerInfo()
	return struct{}{}, nil
}

// cmdGetAllCredentials returns the summaries, never a secret: a Wi-Fi
// entry's id and SSID, a Thread entry's id with the networkName and
// extPanId its operational dataset carries (threadSummary, through
// go-fabric's thread.DecodeDatasetHex).
func cmdGetAllCredentials(_ context.Context, s *Server, _ *call) (any, *protocol.Error) {
	wifi, threads := s.cfg.summaries()
	return map[string]any{"wifi": wifi, "thread": threads}, nil
}

func credentialID(id *string) string {
	if id == nil || *id == "" {
		return defaultCredentialID
	}
	return *id
}

func isHex(s string) bool {
	if len(s)%2 != 0 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// --- fabric label ---

// cmdSetDefaultFabricLabel stores the label (null or empty resets it to
// "HomeAssistant"; the argument itself is required, docs/websockets_api.md:2623).
// The first connection that sets it owns it until it disconnects; a pinned
// --default-fabric-label ignores every request. The label is stored for the next
// start, set on our fabric, and pushed to every connected node in the background
// (client.Registry.SetFabricLabel; a node that is not connected then, but was
// since this server started, keeps the old label until it starts again:
// go-fabric compares it once per start, at the node's first live subscription,
// controller/client/label.go:16-27 at v0.52.0), as matterjs-server pushes it
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:1704-1773 at
// 8e5c5ea4); a newer label cancels the push of an older one, and the answer does
// not wait for it. A label the store and the fabric already hold tells no node
// (matterjs-server #1227, :1707-1709): Home Assistant sends its label on every
// connect.
func cmdSetDefaultFabricLabel(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a struct {
		Label *string `json:"label"`
	}
	raw := map[string]any{}
	if err := c.args(&raw); err != nil {
		return nil, err
	}
	if _, ok := raw["label"]; !ok {
		return nil, invalidArgs(c.req.Command, "label is required (null resets it)")
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if s.opts.DefaultFabricLabel != "" {
		s.log.Info("fabricserver.label.pinned", slog.String("label", s.opts.DefaultFabricLabel))
		return nil, nil
	}
	if !s.claimLabel(c.conn) {
		s.log.Info("fabricserver.label.owned_elsewhere", slog.String("conn", c.conn.id))
		return nil, nil
	}
	label := ""
	if a.Label != nil {
		label = *a.Label
	}
	if err := s.applyLabel(ctx, label); err != nil {
		return nil, protocol.Errorf(protocol.UnknownError, "%s: %v", c.req.Command, err)
	}
	return nil, nil
}

// applyLabel is the shared half of set_default_fabric_label and
// [Server.SetFabricLabel]: a label the store and our fabric already hold changes
// nothing and tells no node; otherwise it is stored, set on the fabric at once
// (so a repeat during the push is seen as held), and pushed in the background to
// the nodes that are connected. Changes run one at a time (applyMu): two
// concurrent ones, from the label owner and a page, could otherwise leave the
// store on one label and the fabric and the nodes on the other. A change first
// ends the push still running and waits for it: go-fabric's
// Registry.SetFabricLabel sets the fabric's label before it reaches the nodes
// (go-fabric controller/client/label.go:128-133 at v0.34.0), so a push of the
// earlier label could otherwise land after this change's f.SetLabel (#113).
func (s *Server) applyLabel(ctx context.Context, label string) error {
	want := normalizeLabel(label)
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	if want == s.cfg.label() && s.fabricHolds(want) {
		s.log.Debug("fabricserver.label.unchanged", slog.String("label", want))
		return nil
	}
	if s.isClosing() {
		return ErrServerClosed
	}
	s.endLabelPush()
	if err := s.cfg.setLabel(want); err != nil {
		return err
	}
	labelStored()
	if b := s.b(); b != nil {
		if f := b.Fabric(); f != nil {
			if err := f.SetLabel(ctx, want); err != nil {
				return err
			}
		}
	}
	return s.pushLabel(context.WithoutCancel(ctx), want)
}

// labelStored runs between a label change's store and its fabric (a
// seam: a test widens the window two concurrent changes race in).
var labelStored = func() {}

// isClosing reports whether Shutdown began.
func (s *Server) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing
}

// fabricHolds reports whether our fabric carries label; without a backend
// or a fabric nothing holds it.
func (s *Server) fabricHolds(label string) bool {
	b := s.b()
	if b == nil {
		return false
	}
	f := b.Fabric()
	return f != nil && f.CurrentLabel() == label
}

// labelPushTimeout bounds one background label push.
const labelPushTimeout = 2 * time.Minute

// endLabelPush cancels the label push running, if any, and waits until
// it ended: no write of its label follows. The caller holds applyMu, so
// no push starts meanwhile.
func (s *Server) endLabelPush() {
	s.labelMu.Lock()
	cancel, done := s.labelCancel, s.labelDone
	s.labelMu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
}

// beginBackground counts work Shutdown waits for, which ends with bg.Done; false
// once Shutdown began.
func (s *Server) beginBackground() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return false
	}
	s.bg.Add(1)
	return true
}

// pushLabel sets our fabric's label and brings it in the background to the nodes
// that are connected, ending a push still running first ([Server.endLabelPush]);
// the caller holds applyMu. Once Shutdown began it starts none and returns
// [ErrServerClosed]: the push is registered with Shutdown's wait under the lock
// Shutdown sets closing under.
func (s *Server) pushLabel(parent context.Context, label string) error {
	b := s.b()
	if b == nil {
		return nil
	}
	if !s.beginBackground() {
		return ErrServerClosed
	}
	s.endLabelPush()
	s.labelPushes.Add(1)
	ctx, cancel := context.WithTimeout(parent, labelPushTimeout)
	done := make(chan struct{})
	s.labelMu.Lock()
	s.labelCancel, s.labelDone = cancel, done
	s.labelMu.Unlock()
	go func() {
		defer s.bg.Done()
		defer close(done)
		defer cancel()
		if err := b.Registry().SetFabricLabel(ctx, label); err != nil {
			s.log.Warn("fabricserver.label.push", slog.String("label", label), slog.Any("error", err))
		}
	}()
	return nil
}

func cmdGetFabricLabel(_ context.Context, s *Server, _ *call) (any, *protocol.Error) {
	return map[string]any{"fabric_label": s.FabricLabel()}, nil
}

// FabricLabel is the effective fabric label: the pinned one, else the
// stored one.
func (s *Server) FabricLabel() string {
	if s.opts.DefaultFabricLabel != "" {
		return s.opts.DefaultFabricLabel
	}
	return s.cfg.label()
}

// StartLabel is the label to give the controller Start is called with
// (controller.Config.Label): the effective one, or "" where nobody chose one
// and server.json is missing, which leaves a fabric the controller already has
// its own. Start then takes that label over.
func (s *Server) StartLabel() string {
	if s.opts.DefaultFabricLabel == "" && s.cfg.labelUnset() {
		return ""
	}
	return s.FabricLabel()
}

// adoptLabel stores the fabric's own label where server.json is missing: the
// file was lost beside a controller database that was not, and the default
// would rename the fabric on every node.
func (s *Server) adoptLabel(f *commissioner.Fabric) {
	label := f.CurrentLabel()
	if s.StartLabel() != "" || label == "" || label == s.FabricLabel() {
		return
	}
	s.log.Warn("fabricserver.label.adopted", slog.String("label", label),
		slog.String("reason", SettingsFile+" is missing: the label the fabric has is kept; the stored Wi-Fi and Thread credentials have to be entered again"))
	if err := s.cfg.setLabel(label); err != nil {
		s.log.Warn("fabricserver.settings.unsaved", slog.Any("err", err))
	}
}

func (s *Server) claimLabel(c *wsConn) bool {
	s.labelMu.Lock()
	defer s.labelMu.Unlock()
	if s.labelOwner == nil || s.labelOwner.closed.Load() {
		s.labelOwner = c
	}
	return s.labelOwner == c
}

func (s *Server) releaseLabel(c *wsConn) {
	s.labelMu.Lock()
	defer s.labelMu.Unlock()
	if s.labelOwner == c {
		s.labelOwner = nil
	}
}
