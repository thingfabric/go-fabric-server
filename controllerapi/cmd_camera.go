// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/server/WebSocketControllerHandler.ts (matterjs-server) — pin lifts are followed function by function.

package controllerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	csdef "thingfabric.dev/go-fabric/cluster/spec/cameraavstreammanagement"
	wpdef "thingfabric.dev/go-fabric/cluster/spec/webrtctransportprovider"
	"thingfabric.dev/go-fabric/controller/camera"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	model "thingfabric.dev/go-fabric/schema"

	"thingfabric.dev/go-fabric-server/protocol"
)

// The camera commands of schema 14 and send_webrtc_provider_command, each one
// call of go-fabric's controller/camera. The keys each command takes, in
// matterjs-server's order:
// packages/ws-controller/src/camera/cameraCommands.ts:188-199 (video hints),
// :203-208 (audio hints), :212-220 (snapshot), :222-235 (start), :237-268
// (capabilities, stop, answer, ICE candidates, release), :271-279
// (CAMERA_ARG_KEYS); send_webrtc_provider_command's
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:178-183.
var (
	capabilitiesKeys  = []string{"node_id", "endpoint_id"}
	stopStreamKeys    = []string{"node_id", "endpoint_id", "webrtc_session_id", "client_session_key"}
	snapshotKeys      = []string{"node_id", "endpoint_id", "max_resolution", "resolution", "codec", "watermark_enabled", "osd_enabled"}
	releaseStreamKeys = []string{"node_id", "endpoint_id", "kind", "stream_id"}
	provideAnswerKeys = []string{"node_id", "endpoint_id", "webrtc_session_id", "sdp"}
	startStreamKeys   = []string{
		"node_id", "endpoint_id", "stream_usage", "sdp", "video", "audio", "ice_servers",
		"ice_transport_policy", "metadata_enabled", "allow_eviction", "talkback", "client_session_key",
	}
	videoHintKeys        = []string{"codecs", "min_resolution", "max_resolution", "min_frame_rate", "max_frame_rate", "min_bit_rate", "max_bit_rate", "watermark_enabled", "osd_enabled"}
	audioHintKeys        = []string{"codecs", "channel_count", "sample_rate", "bit_rate"}
	iceServerKeys        = []string{"urls", "username", "credential", "caid"}
	iceCandidatesKeys    = []string{"node_id", "endpoint_id", "webrtc_session_id", "client_session_key", "ice_candidates"}
	sendProviderKeys     = []string{"node_id", "endpoint_id", "command_name", "payload"}
	providerCommandNames = "ProvideOffer, SolicitOffer, ProvideAnswer, ProvideIceCandidates"
)

// cameraCommands are the commands the camera service answers; a backend
// without one does not offer them (gapOf).
var cameraCommands = map[string]bool{
	"camera_get_capabilities": true, "camera_snapshot": true, "camera_release_stream": true,
	"camera_stop_stream": true, "camera_provide_answer": true, "camera_start_stream": true,
	"camera_provide_ice_candidates": true, "send_webrtc_provider_command": true,
}

// cameraNode is the service and the node a camera command addresses,
// looked up once every argument is checked.
func (s *Server) cameraNode(command string, id *protocol.Uint64) (*camera.Service, *client.Node, *protocol.Error) {
	n, _, perr := s.node(command, id)
	if perr != nil {
		return nil, nil, perr
	}
	return s.cameraService(), n, nil
}

// sessionRef is how camera_stop_stream and camera_provide_ice_candidates
// name a session: exactly one of the id and the connection's key
// (docs/websockets_api.md:1783, :1813).
type sessionRef struct {
	id  uint16
	key string
}

func (a *cameraArgs) sessionRef() (sessionRef, *protocol.Error) {
	if a.has("webrtc_session_id") == a.has("client_session_key") {
		return sessionRef{}, protocol.Errorf(protocol.InvalidArguments, "%s requires exactly one of webrtc_session_id and client_session_key", a.command)
	}
	if a.has("client_session_key") {
		key, perr := a.clientSessionKey()
		return sessionRef{key: key}, perr
	}
	id, ok := uintOfJSON(a.raw("webrtc_session_id"), 0xFFFF)
	if !ok {
		return sessionRef{}, protocol.Errorf(protocol.InvalidArguments, "%s webrtc_session_id must be an integer between 0 and 65535", a.command)
	}
	return sessionRef{id: uint16(id)}, nil //nolint:gosec // G115: checked above
}

// clientSessionKey reads a stated client_session_key: a string of at
// least one character (docs/websockets_api.md:1510); the ceiling is
// go-fabric's (controller/camera/session.go:22-26 at v0.32.0,
// clientSessionKeyMaxLength).
func (a *cameraArgs) clientSessionKey() (string, *protocol.Error) {
	k, perr := a.str("client_session_key", "client_session_key")
	if perr != nil || k == nil || *k == "" {
		return "", protocol.Errorf(protocol.InvalidArguments, "client_session_key must be a non-empty string")
	}
	return *k, nil
}

// payloadOf is the arguments without the target: the provider command's fields as
// the client named them, which providerRequest matches in any case, with or
// without separators.
func (a *cameraArgs) payloadOf() json.RawMessage {
	fields := map[string]json.RawMessage{}
	for k, v := range a.fields {
		if k != "node_id" && k != "endpoint_id" {
			fields[k] = v
		}
	}
	b, _ := json.Marshal(fields)
	return b
}

// cmdCameraGetCapabilities is svc.Capabilities (docs/websockets_api.md:1363-1376,
// :1286-1370).
func cmdCameraGetCapabilities(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	a, perr := decodeCameraArgs(c.req.Command, c.req.Args, capabilitiesKeys...)
	if perr != nil {
		return nil, perr
	}
	id, ep, perr := a.target()
	if perr != nil {
		return nil, perr
	}
	svc, n, perr := s.cameraNode(c.req.Command, id)
	if perr != nil {
		return nil, perr
	}
	caps, err := svc.Capabilities(ctx, n, ep)
	if err != nil {
		return nil, cameraError(c.req.Command, err)
	}
	return wireCapabilities(caps), nil
}

// cmdCameraSnapshot is svc.Snapshot (docs/websockets_api.md:1825-1900).
func cmdCameraSnapshot(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	a, perr := decodeCameraArgs(c.req.Command, c.req.Args, snapshotKeys...)
	if perr != nil {
		return nil, perr
	}
	id, ep, perr := a.target()
	if perr != nil {
		return nil, perr
	}
	req := camera.SnapshotRequest{Endpoint: ep}
	if req.MaxResolution, perr = a.resolution("max_resolution", "max_resolution"); perr != nil {
		return nil, perr
	}
	target, perr := a.object("resolution", "resolution", "resolution must be an object with a width, a height, or both", "width", "height")
	if perr != nil {
		return nil, perr
	}
	if target != nil {
		w, _, perr := target.number("width", "resolution.width", 0xFFFF)
		if perr != nil {
			return nil, perr
		}
		h, _, perr := target.number("height", "resolution.height", 0xFFFF)
		if perr != nil {
			return nil, perr
		}
		req.Resolution = &camera.ResolutionTarget{Width: uint16(w), Height: uint16(h)} //nolint:gosec // G115: checked above
	}
	if raw := a.raw("codec"); raw != nil {
		name, _ := a.str("codec", "codec")
		var codec csdef.ImageCodecEnum
		ok := false
		if name != nil {
			codec, ok = camera.ImageCodecByName(*name)
		}
		if !ok {
			return nil, protocol.Errorf(protocol.InvalidArguments, `camera_snapshot codec must be an image codec name such as "JPEG" or "HEIC", not %s`, raw)
		}
		req.Codec = &codec
	}
	if req.Overlays.Watermark, perr = a.boolean("watermark_enabled", "watermark_enabled"); perr != nil {
		return nil, perr
	}
	if req.Overlays.OSD, perr = a.boolean("osd_enabled", "osd_enabled"); perr != nil {
		return nil, perr
	}
	svc, n, perr := s.cameraNode(c.req.Command, id)
	if perr != nil {
		return nil, perr
	}
	req.Node = n
	snap, err := svc.Snapshot(ctx, req)
	if err != nil {
		return nil, cameraError(c.req.Command, err)
	}
	return wireSnapshot(snap), nil
}

// cmdCameraReleaseStream is svc.ReleaseStream (docs/websockets_api.md:1910-1934).
func cmdCameraReleaseStream(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	a, perr := decodeCameraArgs(c.req.Command, c.req.Args, releaseStreamKeys...)
	if perr != nil {
		return nil, perr
	}
	id, ep, perr := a.target()
	if perr != nil {
		return nil, perr
	}
	kind, _ := a.str("kind", "kind")
	if kind == nil || *kind != string(camera.StreamVideo) && *kind != string(camera.StreamAudio) && *kind != string(camera.StreamSnapshot) {
		return nil, protocol.Errorf(protocol.InvalidArguments, `camera_release_stream requires kind to be "video", "audio", or "snapshot"`)
	}
	stream, ok := uintOfJSON(a.raw("stream_id"), 0xFFFF)
	if !ok {
		return nil, protocol.Errorf(protocol.InvalidArguments, "camera_release_stream stream_id must be an integer between 0 and 65535")
	}
	svc, n, perr := s.cameraNode(c.req.Command, id)
	if perr != nil {
		return nil, perr
	}
	if err := svc.ReleaseStream(ctx, n, ep, camera.StreamKind(*kind), uint16(stream)); err != nil { //nolint:gosec // G115: checked above
		return nil, cameraError(c.req.Command, err)
	}
	return nil, nil
}

// cmdCameraStopStream is svc.StopSession by id or svc.StopByKey by the
// connection's key, the connection the requester
// (docs/websockets_api.md:1793-1821).
func cmdCameraStopStream(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	a, perr := decodeCameraArgs(c.req.Command, c.req.Args, stopStreamKeys...)
	if perr != nil {
		return nil, perr
	}
	id, ep, perr := a.target()
	if perr != nil {
		return nil, perr
	}
	ref, perr := a.sessionRef()
	if perr != nil {
		return nil, perr
	}
	svc, n, perr := s.cameraNode(c.req.Command, id)
	if perr != nil {
		return nil, perr
	}
	var (
		ended bool
		err   error
	)
	if ref.key != "" {
		ended, err = svc.StopByKey(ctx, n, ep, camera.SessionRef{Owner: camera.OwnerOf(c.conn.id), Key: ref.key})
	} else {
		ended, err = svc.StopSession(ctx, n, ep, ref.id, camera.OwnerOf(c.conn.id))
	}
	if err != nil {
		return nil, cameraError(c.req.Command, err)
	}
	return cameraStopResult{Ended: ended}, nil
}

// cmdCameraProvideAnswer sends ProvideAnswer on the raw route: the session may be
// another controller's (docs/websockets_api.md:1736-1760).
func cmdCameraProvideAnswer(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	a, perr := decodeCameraArgs(c.req.Command, c.req.Args, provideAnswerKeys...)
	if perr != nil {
		return nil, perr
	}
	id, ep, perr := a.target()
	if perr != nil {
		return nil, perr
	}
	_, perr = s.providerSend(ctx, c, id, ep, cmdProvideAnswer, a.payloadOf())
	return nil, perr
}

// providerSend sends one WebRtcTransportProvider command on the raw route:
// the payload is converted into the command's generated request by this
// API's JSON form (providerRequest), and go-fabric's typed method holds it
// to the cluster's model, fills the originating endpoint and registers an
// offer's session (controller/camera/provider_route.go:40-85 at go-fabric
// v0.37.0); an offer's notices are logged. The result is the response
// as providerResponseJSON renders it, or nil.
func (s *Server) providerSend(ctx context.Context, c *call, id *protocol.Uint64, ep datatype.EndpointNumber, command string, payload json.RawMessage) (any, *protocol.Error) {
	svc, n, perr := s.cameraNode(c.req.Command, id)
	if perr != nil {
		return nil, perr
	}
	p, err := svc.Provider(n, ep)
	if err != nil {
		return nil, cameraError(c.req.Command, err)
	}
	req, perr := providerRequest(n.Version(), command, payload, "")
	if perr != nil {
		return nil, perr
	}
	var (
		result  any
		notices []string
	)
	switch r := req.(type) {
	case wpdef.ProvideOfferRequest:
		var resp wpdef.ProvideOfferResponse
		// With an id it is a new offer in a session that is open.
		opens := r.WebRtcSessionId.Null
		octx := ctx
		if opens {
			var cancel context.CancelFunc
			octx, cancel = s.openingContext(ctx)
			defer cancel()
		}
		resp, notices, err = p.ProvideOffer(octx, r)
		if result = resp; err == nil && opens {
			s.rawOpened(ctx, svc, c.conn, sessionAt{datatype.NodeID(*id), ep, resp.WebRtcSessionId})
		}
	case wpdef.SolicitOfferRequest:
		var resp wpdef.SolicitOfferResponse
		octx, cancel := s.openingContext(ctx)
		defer cancel()
		resp, err = p.SolicitOffer(octx, r)
		if result = resp; err == nil {
			s.rawOpened(ctx, svc, c.conn, sessionAt{datatype.NodeID(*id), ep, resp.WebRtcSessionId})
		}
	case wpdef.ProvideAnswerRequest:
		err = p.ProvideAnswer(ctx, r)
	case wpdef.ProvideIceCandidatesRequest:
		err = p.ProvideICECandidates(ctx, r)
	default:
		return nil, protocol.Errorf(protocol.UnknownError, "%s: no provider command for %T", c.req.Command, req)
	}
	for _, notice := range notices {
		s.log.Info("fabricserver.camera.notice", slog.String("conn", c.conn.id), slog.String("command", c.req.Command), slog.String("notice", notice))
	}
	if err != nil {
		return nil, cameraError(c.req.Command, err)
	}
	return providerResponseJSON(n.Version(), result), nil
}

// cmdCameraStartStream is svc.StartStream with the connection as the
// owner (docs/websockets_api.md:1476-1552). The session is handed to the
// connection's drain after the response (camera_events.go).
func cmdCameraStartStream(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	a, perr := decodeCameraArgs(c.req.Command, c.req.Args, startStreamKeys...)
	if perr != nil {
		return nil, perr
	}
	id, ep, perr := a.target()
	if perr != nil {
		return nil, perr
	}
	req, perr := a.startRequest(s.matter)
	if perr != nil {
		return nil, perr
	}
	svc, n, perr := s.cameraNode(c.req.Command, id)
	if perr != nil {
		return nil, perr
	}
	req.Node, req.Endpoint, req.Owner = n, ep, camera.OwnerOf(c.conn.id)
	st := c.conn.beginStart(datatype.NodeID(*id), ep, req.Key)
	c.ready()
	var sess *camera.Session
	// Set in a defer, so a panicking StartStream still leaves the start.
	defer func() { c.after = func() { c.conn.startAnswered(ctx, st, sess) } }()
	octx, cancel := s.openingContext(ctx)
	defer cancel()
	sess, err := svc.StartStream(octx, req)
	if err != nil {
		return nil, cameraError(c.req.Command, err)
	}
	s.rawEnded(sessionAt{datatype.NodeID(*id), ep, sess.ID})
	c.conn.startReturned(st, sess.ID)
	return wireStartResult(sess), nil
}

// startRequest reads camera_start_stream's arguments in matterjs-server's
// order (parseStartStreamArgs, cameraCommands.ts:439-481 at 8e5c5ea4);
// every range is go-fabric's.
func (a *cameraArgs) startRequest(version *model.VersionProfile) (camera.StartRequest, *protocol.Error) {
	var req camera.StartRequest
	usage, _ := a.str("stream_usage", "stream_usage")
	u, ok := csdef.StreamUsageEnum(0), false
	if usage != nil {
		u, ok = camera.StreamUsageByName(*usage)
	}
	if !ok || u == csdef.StreamUsageInternal {
		shown := "undefined"
		if usage != nil {
			shown = *usage
		} else if raw := a.raw("stream_usage"); raw != nil {
			shown = string(bytes.TrimSpace(raw))
		}
		return req, protocol.Errorf(protocol.InvalidArguments, "Unknown or device-only stream_usage %q", shown)
	}
	req.Usage = u
	var perr *protocol.Error
	if req.Offer, perr = a.str("sdp", "sdp"); perr != nil {
		return req, perr
	}
	if a.has("ice_servers") {
		if req.ICEServers, perr = a.iceServers(version); perr != nil {
			return req, perr
		}
	}
	if a.has("ice_transport_policy") {
		p, _ := a.str("ice_transport_policy", "ice_transport_policy")
		if p == nil || *p == "" {
			return req, protocol.Errorf(protocol.InvalidArguments, "ice_transport_policy must be a non-empty string")
		}
		req.ICETransportPolicy = camera.ICETransportPolicy(*p)
	}
	metadata, perr := a.boolean("metadata_enabled", "metadata_enabled")
	if perr != nil {
		return req, perr
	}
	req.MetadataEnabled = metadata != nil && *metadata
	if req.AllowEviction, perr = a.boolean("allow_eviction", "allow_eviction"); perr != nil {
		return req, perr
	}
	talkback, perr := a.boolean("talkback", "talkback")
	if perr != nil {
		return req, perr
	}
	req.Talkback = talkback != nil && *talkback
	if a.has("client_session_key") {
		if req.Key, perr = a.clientSessionKey(); perr != nil {
			return req, perr
		}
	}
	// docs/websockets_api.md:1634.
	if req.Talkback && req.Offer == nil {
		return req, protocol.Errorf(protocol.InvalidArguments, "talkback: true requires sdp; without it the answer decides talkback")
	}
	if string(bytes.TrimSpace(a.raw("video"))) == "false" {
		req.Video = camera.DeclineVideo()
	} else if b, perr := a.videoBounds(); perr != nil {
		return req, perr
	} else if b != nil {
		req.Video = camera.DemandVideo(*b)
	}
	if string(bytes.TrimSpace(a.raw("audio"))) == "false" {
		req.Audio = camera.DeclineAudio()
	} else if b, perr := a.audioBounds(); perr != nil {
		return req, perr
	} else if b != nil {
		req.Audio = camera.DemandAudio(*b)
	}
	return req, nil
}

// videoBounds reads the video hints, each fitting its go-fabric field.
func (a *cameraArgs) videoBounds() (*camera.VideoBounds, *protocol.Error) {
	h, perr := a.object("video", "video hint", "video hints must be an object", videoHintKeys...)
	if perr != nil || h == nil {
		return nil, perr
	}
	b := &camera.VideoBounds{}
	if b.Codecs, perr = codecs(h, "video.codecs", camera.VideoCodecByName); perr != nil {
		return nil, perr
	}
	if b.MinResolution, perr = h.resolution("min_resolution", "video.min_resolution"); perr != nil {
		return nil, perr
	}
	if b.MaxResolution, perr = h.resolution("max_resolution", "video.max_resolution"); perr != nil {
		return nil, perr
	}
	if b.MinFrameRate, perr = stated[uint16](h, "min_frame_rate", "video.min_frame_rate"); perr != nil {
		return nil, perr
	}
	if b.MaxFrameRate, perr = stated[uint16](h, "max_frame_rate", "video.max_frame_rate"); perr != nil {
		return nil, perr
	}
	if b.MinBitRate, perr = stated[uint32](h, "min_bit_rate", "video.min_bit_rate"); perr != nil {
		return nil, perr
	}
	if b.MaxBitRate, perr = stated[uint32](h, "max_bit_rate", "video.max_bit_rate"); perr != nil {
		return nil, perr
	}
	if b.Overlays.Watermark, perr = h.boolean("watermark_enabled", "video.watermark_enabled"); perr != nil {
		return nil, perr
	}
	if b.Overlays.OSD, perr = h.boolean("osd_enabled", "video.osd_enabled"); perr != nil {
		return nil, perr
	}
	return b, nil
}

// audioBounds reads the audio hints.
func (a *cameraArgs) audioBounds() (*camera.AudioBounds, *protocol.Error) {
	h, perr := a.object("audio", "audio hint", "audio hints must be an object", audioHintKeys...)
	if perr != nil || h == nil {
		return nil, perr
	}
	b := &camera.AudioBounds{}
	if b.Codecs, perr = codecs(h, "audio.codecs", camera.AudioCodecByName); perr != nil {
		return nil, perr
	}
	if b.ChannelCount, perr = stated[uint8](h, "channel_count", "audio.channel_count"); perr != nil {
		return nil, perr
	}
	if b.SampleRate, perr = stated[uint32](h, "sample_rate", "audio.sample_rate"); perr != nil {
		return nil, perr
	}
	if b.BitRate, perr = stated[uint32](h, "bit_rate", "audio.bit_rate"); perr != nil {
		return nil, perr
	}
	return b, nil
}

// stated reads a hint number fitting T, nil when the hint does not state
// it: go-fabric holds a stated value to its field's range, so a stated 0
// below a floor of 1 is refused there (controller/camera VideoBounds,
// AudioBounds).
func stated[T uint8 | uint16 | uint32](h *cameraArgs, key, field string) (*T, *protocol.Error) {
	v, ok, perr := h.number(key, field, uint64(^T(0)))
	if perr != nil || !ok {
		return nil, perr
	}
	t := T(v)
	return &t, nil
}

// iceServers reads ice_servers: entries {urls (one or a list), username?,
// credential?, caid?}, keys matched exactly, each by the converter the raw
// route's iceServers field has (toIceServer), so one ICE server reads the
// same on either route, as matterjs-server's toIceServers serves both
// (packages/ws-controller/src/camera/webRtcProviderArguments.ts:102-108 at
// 8e5c5ea4); the limits are go-fabric's.
func (a *cameraArgs) iceServers(version *model.VersionProfile) ([]wpdef.ICEServerStruct, *protocol.Error) {
	entries, ok := jsonArray(a.raw("ice_servers"))
	if !ok {
		return nil, protocol.Errorf(protocol.InvalidArguments, "ice_servers must be an array")
	}
	out := make([]wpdef.ICEServerStruct, 0, len(entries))
	for i, raw := range entries {
		s, perr := toIceServer(providerModels[version], raw, fmt.Sprintf("ice_servers[%d]", i))
		if perr != nil {
			return nil, perr
		}
		out = append(out, s)
	}
	return out, nil
}

// iceCandidates reads ice_candidates by the converter ProvideIceCandidates'
// iceCandidates field has (iceCandidatesOf; matterjs-server
// cameraCommands.ts:342-366 at 8e5c5ea4): a list of {candidate, sdpMid,
// sdpMLineIndex}, keys matched in any case, with or without separators
// (docs/websockets_api.md:1762-1791). The model's bounds (at least one candidate,
// a non-null sdpMid of at least one character) are go-fabric's to hold the
// command to.
func (a *cameraArgs) iceCandidates(version *model.VersionProfile) ([]wpdef.ICECandidateStruct, *protocol.Error) {
	return iceCandidatesOf(version, a.raw("ice_candidates"))
}

// cmdCameraProvideICECandidates sends ProvideIceCandidates: by id on the
// provider's raw route, by key to the connection's session, queued while
// its start is unanswered (docs/websockets_api.md:1762-1791).
func cmdCameraProvideICECandidates(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	a, perr := decodeCameraArgs(c.req.Command, c.req.Args, iceCandidatesKeys...)
	if perr != nil {
		return nil, perr
	}
	id, ep, perr := a.target()
	if perr != nil {
		return nil, perr
	}
	ref, perr := a.sessionRef()
	if perr != nil {
		return nil, perr
	}
	list, perr := a.iceCandidates(s.matter)
	if perr != nil {
		return nil, perr
	}
	if ref.key == "" {
		return nil, s.inSessionOrder(ctx, sessionAt{datatype.NodeID(*id), ep, ref.id}, c.ready, func() *protocol.Error {
			_, perr := s.providerSend(ctx, c, id, ep, cmdProvideIceCandidates, a.payloadOf())
			return perr
		})
	}
	if _, _, perr := s.cameraNode(c.req.Command, id); perr != nil {
		return nil, perr
	}
	return nil, c.conn.candidatesByKey(ctx, datatype.NodeID(*id), ep, ref.key, list, c.ready)
}

// cmdSendWebRTCProviderCommand is the provider's raw route
// (docs/websockets_api.md:1971-2008; WebSocketControllerHandler.ts:1992-2058):
// the payload is matched to the command's fields here (providerRequest),
// and go-fabric checks the request against the model, fills the
// originating endpoint and registers an offer's session with the
// requestor (controller/camera/provider_route.go:40-85 at go-fabric v0.37.0).
func cmdSendWebRTCProviderCommand(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	a, perr := decodeCameraArgs(c.req.Command, c.req.Args, sendProviderKeys...)
	if perr != nil {
		return nil, perr
	}
	if !a.has("command_name") {
		return nil, protocol.Errorf(protocol.InvalidArguments, "send_webrtc_provider_command requires command_name, one of %s", providerCommandNames)
	}
	name, _ := a.str("command_name", "command_name")
	if name == nil {
		return nil, protocol.Errorf(protocol.InvalidArguments, "Unsupported WebRTC provider command %s; expected one of %s", a.raw("command_name"), providerCommandNames)
	}
	id, ep, perr := a.target()
	if perr != nil {
		return nil, perr
	}
	result, perr := s.providerSend(ctx, c, id, ep, *name, a.raw("payload"))
	if perr != nil {
		return nil, perr
	}
	return result, nil
}

// providerResponseJSON renders the generated ProvideOfferResponse or
// SolicitOfferResponse as device_command renders a response, through
// go-fabric's client.ValueOf: by the schema's property names, an absent
// optional field left out, a null one null. nil (ProvideAnswer,
// ProvideIceCandidates) is null.
func providerResponseJSON(version *model.VersionProfile, v any) any {
	r, ok := v.(interface {
		client.Encodable
		ResponseCommand() (clusterID datatype.ClusterID, commandID datatype.CommandID)
	})
	if !ok {
		return nil
	}
	value, err := client.ValueOf(r)
	if err != nil {
		return nil
	}
	cluster, command := r.ResponseCommand()
	return responseJSON(version, cluster, command, value)
}

// codecs reads a hint's codec names into go-fabric's codec enum through
// byName (camera.VideoCodecByName, camera.AudioCodecByName): a member name
// in any case or a decimal; another name is refused, as the typed bounds
// cannot carry it. nil when the hint states no codecs.
func codecs[E any](h *cameraArgs, field string, byName func(string) (E, bool)) ([]E, *protocol.Error) {
	names, perr := h.strings("codecs", field)
	if perr != nil || names == nil {
		return nil, perr
	}
	out := make([]E, 0, len(names))
	for _, n := range names {
		c, ok := byName(n)
		if !ok {
			return nil, protocol.Errorf(protocol.InvalidArguments, "%s: unknown codec %q", field, n)
		}
		out = append(out, c)
	}
	return out, nil
}
