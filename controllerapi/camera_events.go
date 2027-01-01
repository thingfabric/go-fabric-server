// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/server/startingSessionSignalling.ts (matterjs-server) — the order of its steps is the behaviour, held by TestCameraStartHoldsUntilResponse.

package controllerapi

import (
	"context"
	"log/slog"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"thingfabric.dev/go-fabric/cluster/spec"
	wpdef "thingfabric.dev/go-fabric/cluster/spec/webrtctransportprovider"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/camera"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
)

// The camera's events: who receives them, and what waits for a
// camera_start_stream's response.
//
// A connection opts in by the commands it issues, before they are dispatched
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:822-827):
// any command of webrtcOptIn to the webrtc_callback of the sessions nobody
// owns (WebSocketControllerHandler.ts:154-161), any camera_* command to
// camera_session_ended and camera_stream_evicted
// (WebSocketControllerHandler.ts:163-175; send_webrtc_provider_command is
// schema 12 and does not count, docs/websockets_api.md:2399). The connection's
// id is the owner of the sessions it starts.
//
// A session's own signals are its Session.Signals channel, buffered by
// go-fabric from the camera's first signal and closed at the end
// (controller/camera/session.go:163-201 at go-fabric v0.32.0): the handler
// hands the session to a drain once the response is sent (call.after), so the
// response that names the session reaches its connection before the first
// webrtc_callback of it, and no other connection sees them
// (docs/websockets_api.md:1508, :2360-2364). What is left to hold is the table
// of each unanswered start: the camera_session_ended of its session, and the
// candidates queued by key.
var (
	webrtcOptIn = map[string]bool{
		"send_webrtc_provider_command": true, "camera_start_stream": true,
		"camera_provide_answer": true, "camera_provide_ice_candidates": true,
	}
	cameraOptIn = map[string]bool{
		"camera_get_capabilities": true, "camera_start_stream": true, "camera_stop_stream": true,
		"camera_snapshot": true, "camera_release_stream": true, "camera_provide_answer": true,
		"camera_provide_ice_candidates": true,
	}
)

// maxQueuedCandidates bounds the candidates that wait for one start's response
// (packages/ws-controller/src/server/startingSessionSignalling.ts:14-15,
// :165).
const maxQueuedCandidates = 64

// releaseTimeout bounds the EndSessions of a closing connection's
// sessions.
const releaseTimeout = 10 * time.Second

// The retries of an EndSession of the raw route that failed after its client
// went: go-fabric's own for a camera_start_stream (camera.Service.Release). The
// first follows the camera's next sign of life, the others keep the delay.
const maxRawEndRetries = 3

var rawEndRetryDelay = 30 * time.Second

// connCamera is one connection's part of the camera: its opt-ins, the
// sessions its starts were answered with, its starts not yet done.
type connCamera struct {
	webrtc, camera atomic.Bool

	mu       sync.Mutex
	starts   []*pendingStart
	sessions map[sessionAt]*ownedSession

	// released is set once cameraReleased took the connection's raw
	// sessions; the server's camMu guards it.
	released bool
}

// sessionAt names a session: the camera's node and endpoint, its id.
type sessionAt struct {
	node     datatype.NodeID
	endpoint datatype.EndpointNumber
	id       uint16
}

// pendingStart is a camera_start_stream from dispatch until the
// candidates queued for it are sent.
type pendingStart struct {
	node     datatype.NodeID
	endpoint datatype.EndpointNumber
	key      string
	// id is the session's id once StartStream returned (returned), before
	// the response is sent.
	id       uint16
	returned bool
	// answered: the response is sent; the start holds nothing more, and
	// stays only while its queue is sent.
	answered bool
	held     []camera.SessionEnd
	queue    []*queuedCandidates
	queued   int
}

// queuedCandidates is one camera_provide_ice_candidates waiting for its
// start; done carries its answer.
type queuedCandidates struct {
	list []wpdef.ICECandidateStruct
	done chan *protocol.Error
}

// ownedSession is a session handed out on this connection, until its end
// is delivered: drained once its Signals closed, end the end that
// arrived before.
type ownedSession struct {
	sess    *camera.Session
	drained bool
	end     *camera.SessionEnd
}

// CameraObserver is the observer the camera service reports to: pass it
// as camera.Config.Observer to camera.New, before Start binds the service
// (as Hooks goes into the controller's configuration before the
// controller exists). Its callbacks queue frames and never block
// (controller/camera/service.go:111-118 at go-fabric
// v0.32.0); none takes the server's lock.
func (s *Server) CameraObserver() camera.Observer {
	return camera.Observer{
		SessionEnded:  s.cameraSessionEnded,
		StreamEvicted: s.cameraStreamEvicted,
		Signal:        s.cameraSignal,
	}
}

// cameraOptIn opts conn in for the events of command; run before the
// command is dispatched.
func (s *Server) cameraOptIn(conn *wsConn, command string) {
	w, c := webrtcOptIn[command], cameraOptIn[command]
	if !w && !c {
		return
	}
	if w {
		conn.cam.webrtc.Store(true)
	}
	if c {
		conn.cam.camera.Store(true)
	}
	s.camMu.Lock()
	if !conn.closed.Load() {
		s.camConns[conn.id] = conn
	}
	s.camMu.Unlock()
}

// cameraConns are the opted-in connections that want.
func (s *Server) cameraConns(want func(*wsConn) bool) []*wsConn {
	s.camMu.Lock()
	defer s.camMu.Unlock()
	out := make([]*wsConn, 0, len(s.camConns))
	for _, c := range s.camConns {
		if want(c) {
			out = append(out, c)
		}
	}
	return out
}

// cameraReleased drops a closing connection from the camera's events and ends
// the sessions it owns
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:810-812;
// go-fabric controller/camera/service.go:481-490 at v0.32.0) and those it
// opened on the raw route (docs/by_design.md B41), within ctx and at most
// releaseTimeout: no event reaches it.
func (s *Server) cameraReleased(ctx context.Context, conn *wsConn) {
	s.camMu.Lock()
	_, opted := s.camConns[conn.id]
	delete(s.camConns, conn.id)
	conn.cam.released = true
	var raw []sessionAt
	for k, c := range s.rawSessions {
		if c == conn {
			raw = append(raw, k)
			delete(s.rawSessions, k)
		}
	}
	s.camMu.Unlock()
	// device_command opts a connection in for nothing.
	if svc := s.cameraService(); svc != nil && (opted || len(raw) > 0) {
		ctx, cancel := context.WithTimeout(ctx, releaseTimeout)
		defer cancel()
		var ends sync.WaitGroup
		defer ends.Wait()
		for _, k := range raw {
			ends.Go(func() { s.endRawSession(ctx, svc, k, rawLeftover{conn: conn.id}) })
		}
		// The EndSessions that failed come back joined. A session whose
		// EndSession failed may be open on the camera still, and in
		// go-fabric's registry (controller/camera/service.go:534-546 at
		// v0.51.0). Another try is the library's for these, which hears when the
		// camera answers again (for the raw ones: retryRawEnds); here the
		// failure is logged.
		if err := svc.Release(ctx, camera.OwnerOf(conn.id)); err != nil {
			s.log.Warn("fabricserver.camera.release_failed", slog.String("connection", conn.id), slog.Any("error", err))
		}
	}
}

// openingContext is the context of a command that opens a session. The camera may have opened it when its client goes, and only the
// response tells the id to end it by: so the command goes on for at most
// releaseTimeout after ctx, the client's, and no longer than the server.
func (s *Server) openingContext(ctx context.Context) (context.Context, context.CancelFunc) {
	octx, cancel := lingering(ctx, releaseTimeout)
	stop := context.AfterFunc(s.life, cancel)
	return octx, func() { stop(); cancel() }
}

// opensSession tells whether a WebRtcTransportProvider command opens a session:
// SolicitOffer does, and ProvideOffer without a session id; with one it is a
// new offer in a session that is open.
func opensSession(req client.CustomRequest) bool {
	switch req.Command {
	case wpdef.CmdSolicitOffer:
		return true
	case wpdef.CmdProvideOffer:
		id, err := sessionIDOf(req)
		return err == nil && id.Null
	}
	return false
}

// sessionIDOf is the WebRTCSessionID of a WebRtcTransportProvider command that
// has one, its field 0 in each of them; the rest is the camera's to judge.
func sessionIDOf(req client.CustomRequest) (id spec.Nullable[uint16], err error) {
	v, err := client.ValueOf(req.Fields)
	if err != nil {
		return id, err
	}
	err = spec.DecodeFields(v, "WebRtcTransportProvider", spec.Bind(0, "WebRtcSessionId", true, &id, spec.DecodeNullable(spec.DecodeUint[uint16](16))))
	return id, err
}

// openedSession is the id of the session a camera's response names, false when
// it names none.
func openedSession(res client.Result) (id uint16, ok bool) {
	if !res.HasFields || res.Command != wpdef.CmdProvideOfferResponse && res.Command != wpdef.CmdSolicitOfferResponse {
		return 0, false
	}
	err := spec.DecodeFields(res.Fields, "WebRtcTransportProvider", spec.Bind(0, "WebRtcSessionId", true, &id, spec.DecodeUint[uint16](16)))
	return id, err == nil
}

// rawOpened records a session conn opened with send_webrtc_provider_command or
// device_command: it ends with the connection, at once when that is gone
// already.
func (s *Server) rawOpened(ctx context.Context, svc *camera.Service, conn *wsConn, k sessionAt) {
	s.camMu.Lock()
	gone := conn.cam.released
	if !gone {
		// The camera gives an id out anew only once its session is over.
		s.rawSessions[k] = conn
	}
	delete(s.rawLeftovers, k)
	s.camMu.Unlock()
	if gone {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
		defer cancel()
		s.endRawSession(ctx, svc, k, rawLeftover{conn: conn.id})
	}
}

// rawEnded forgets a session of the raw route: it ended, or its id names
// another session now.
func (s *Server) rawEnded(k sessionAt) {
	s.camMu.Lock()
	delete(s.rawSessions, k)
	delete(s.rawLeftovers, k)
	s.camMu.Unlock()
}

// rawLeftover is a session of the raw route whose connection went and whose
// EndSession failed.
type rawLeftover struct {
	// conn is the id of the connection that opened it.
	conn string
	// retries counts the further attempts made; the next is due at retryAt.
	retries int
	retryAt time.Time
}

// endRawSession ends the session k of a connection that went, opened on the raw
// route. The end is announced as any other of a session nobody owns, but not
// when the server shuts down. One that fails is left to retryRawEnds, unless l
// says that the retries are used up.
func (s *Server) endRawSession(ctx context.Context, svc *camera.Service, k sessionAt, l rawLeftover) {
	if s.b() == nil {
		return
	}
	id := protocol.Uint64(k.node)
	n, _, perr := s.node("send_webrtc_provider_command", &id)
	if perr != nil {
		return // the node left, its sessions with it
	}
	by := camera.OwnerOf(l.conn)
	if s.life.Err() != nil {
		by = camera.Owner{}
	}
	_, err := svc.StopSession(ctx, n, k.endpoint, k.id, by)
	if err == nil {
		return
	}
	again := l.retries < maxRawEndRetries && s.life.Err() == nil
	s.log.Warn("fabricserver.camera.release_failed", slog.String("connection", l.conn), slog.Uint64("node_id", uint64(k.node)),
		slog.Int("endpoint", int(k.endpoint)), slog.Int("webrtc_session_id", int(k.id)), slog.Bool("retry", again), slog.Any("error", err))
	if !again {
		return
	}
	s.camMu.Lock()
	// The camera can have ended it meanwhile and given the id to a session of
	// another connection.
	if s.rawSessions[k] == nil {
		s.rawLeftovers[k] = l
	}
	s.camMu.Unlock()
}

// retryRawEnds tries the EndSessions again that failed for a client that went.
// It runs when a node reported or came back: a camera that was out of reach
// answers from then on.
func (s *Server) retryRawEnds(ctx context.Context, n *client.Node) {
	addr, ok := n.PeerAddress()
	svc := s.cameraService()
	if !ok || svc == nil || n.ConnectionState() != client.Connected {
		return
	}
	now := time.Now()
	due := map[sessionAt]rawLeftover{}
	s.camMu.Lock()
	for k, l := range s.rawLeftovers {
		if k.node == addr.NodeID && !now.Before(l.retryAt) {
			due[k] = l
			delete(s.rawLeftovers, k)
		}
	}
	s.camMu.Unlock()
	for k, l := range due {
		if !s.beginBackground() {
			return
		}
		l.retries++
		l.retryAt = now.Add(rawEndRetryDelay)
		go func() {
			defer s.bg.Done()
			ctx, cancel := detachedFrom(ctx, s.life, releaseTimeout)
			defer cancel()
			s.endRawSession(ctx, svc, k, l)
		}()
	}
}

// dropRawLeftovers forgets the leftovers of a node that leaves, by its local id.
func (s *Server) dropRawLeftovers(id string) {
	s.mu.Lock()
	st := s.nodes[id]
	s.mu.Unlock()
	if st == nil {
		return
	}
	node := st.nodeID
	s.camMu.Lock()
	defer s.camMu.Unlock()
	maps.DeleteFunc(s.rawLeftovers, func(k sessionAt, _ rawLeftover) bool { return k.node == node })
}

// cameraSignal is a signal of a session nobody owns (the raw route): to every
// connection opted in for webrtc_callback, without a key
// (docs/websockets_api.md:2366-2374;
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:776-793).
// The requestor's refusal of a command for a session it does not hold
// (controller.CameraSignalRefused) is not an event: matterjs-server forwards
// the requestor's offer, answer, iceCandidates and end alone
// (packages/ws-controller/src/controller/WebRtcCallbackBridge.ts:51-122 at
// 8e5c5ea4), and go-fabric logs the refusal (camera.requestor.refused).
func (s *Server) cameraSignal(_ context.Context, sig controller.CameraSignal) {
	if sig.Kind == controller.CameraSignalRefused {
		return
	}
	// go-fabric keeps no such session's signals back, so a connection that
	// is behind misses some; the end, one per session, reaches it.
	send := (*protocol.Conn).TrySendSignal
	if sig.Kind == controller.CameraSignalEnd {
		s.rawEnded(sessionAt{sig.Session.PeerNodeId, sig.Session.PeerEndpointId, sig.Session.Id})
		send = (*protocol.Conn).SendReliable
	}
	frame := s.eventFrame("webrtc_callback", wireSignal(sig, ""))
	for _, c := range s.cameraConns(func(c *wsConn) bool { return c.cam.webrtc.Load() }) {
		send(c.send, frame)
	}
}

// cameraStreamEvicted goes to every connection opted in for the camera events,
// the requester included (docs/websockets_api.md:2431;
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:743-760).
func (s *Server) cameraStreamEvicted(_ context.Context, e camera.StreamEvicted) {
	frame := s.eventFrame("camera_stream_evicted", wireStreamEvicted(e))
	for _, c := range s.cameraConns(func(c *wsConn) bool { return c.cam.camera.Load() }) {
		c.send.SendReliable(frame)
	}
}

// cameraSessionEnded announces an end (docs/websockets_api.md:2401-2410;
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:717-728):
// never a release (the owner went away, or the server shuts down), never to
// the requester, whom its response tells; an owned session to its owner only,
// an ownerless one to every opted-in connection.
func (s *Server) cameraSessionEnded(_ context.Context, e camera.SessionEnd) {
	if e.Owner.IsZero() {
		s.rawEnded(sessionAt{e.NodeID, e.Endpoint, e.SessionID})
	}
	if e.Cause == camera.EndReleased {
		return
	}
	if e.Owner.IsZero() {
		frame := s.eventFrame("camera_session_ended", wireSessionEnded(e))
		for _, c := range s.cameraConns(func(c *wsConn) bool { return c.cam.camera.Load() && c.id != e.RequestedBy.Name() }) {
			c.send.SendReliable(frame)
		}
		return
	}
	s.camMu.Lock()
	c := s.camConns[e.Owner.Name()]
	s.camMu.Unlock()
	if c != nil {
		c.sessionEnded(e)
	}
}

// sessionEnded routes the end of a session c owns: after the session's last
// signal, held while its start is unanswered
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:741), and
// dropped for an id this connection was never handed (a failed start can end).
func (c *wsConn) sessionEnded(e camera.SessionEnd) {
	k := sessionAt{e.NodeID, e.Endpoint, e.SessionID}
	c.cam.mu.Lock()
	if o := c.cam.sessions[k]; o != nil {
		if !o.drained {
			o.end = &e
			c.cam.mu.Unlock()
			return
		}
		delete(c.cam.sessions, k)
		c.cam.mu.Unlock()
		c.sendSessionEnded(e)
		return
	}
	// An end held for an unanswered start: the start whose StartStream
	// returned the id first, else the newest one still
	// running with the end's key — a session that ends before its start
	// returns fails that start, so such an end is dropped at the response.
	var held *pendingStart
	for i := len(c.cam.starts) - 1; i >= 0 && held == nil; i-- {
		if st := c.cam.starts[i]; !st.answered && st.returned && st.node == e.NodeID && st.endpoint == e.Endpoint && st.id == e.SessionID {
			held = st
		}
	}
	for i := len(c.cam.starts) - 1; i >= 0 && held == nil; i-- {
		if st := c.cam.starts[i]; !st.answered && !st.returned && st.node == e.NodeID && st.endpoint == e.Endpoint && st.key == e.Key {
			held = st
		}
	}
	if held != nil {
		held.held = append(held.held, e)
	}
	c.cam.mu.Unlock()
}

// startReturned records the id StartStream returned for st, before its
// response is sent.
func (c *wsConn) startReturned(st *pendingStart, id uint16) {
	c.cam.mu.Lock()
	st.id, st.returned = id, true
	c.cam.mu.Unlock()
}

func (c *wsConn) sendSessionEnded(e camera.SessionEnd) {
	if e.RequestedBy.Name() == c.id {
		return
	}
	c.send.SendReliable(c.s.eventFrame("camera_session_ended", wireSessionEnded(e)))
}

// beginStart records a camera_start_stream before it is dispatched to
// the camera.
func (c *wsConn) beginStart(node datatype.NodeID, endpoint datatype.EndpointNumber, key string) *pendingStart {
	st := &pendingStart{node: node, endpoint: endpoint, key: key}
	c.cam.mu.Lock()
	c.cam.starts = append(c.cam.starts, st)
	c.cam.mu.Unlock()
	return st
}

// startAnswered runs once the start's response is sent: the session (nil for a
// failed start) is handed to its drain, the end held for it follows its
// signals, the other held ends are dropped (no id of them was handed out),
// then the queued candidates go to the camera, in order, in one
// Session.ProvideICECandidates
// (packages/ws-controller/src/server/startingSessionSignalling.ts:106-112,
// :178-227; go-fabric splits them per message,
// controller/camera/session.go:215-230 with the budget :262-267, at v0.32.0).
func (c *wsConn) startAnswered(ctx context.Context, st *pendingStart, sess *camera.Session) {
	c.cam.mu.Lock()
	st.answered = true
	var (
		k sessionAt
		o *ownedSession
	)
	if sess != nil {
		k = sessionAt{st.node, st.endpoint, sess.ID}
		o = &ownedSession{sess: sess}
		for _, e := range st.held {
			if e.SessionID == sess.ID {
				end := e
				o.end = &end
			}
		}
		if c.cam.sessions == nil {
			c.cam.sessions = map[sessionAt]*ownedSession{}
		}
		c.cam.sessions[k] = o
	}
	st.held = nil
	c.cam.mu.Unlock()
	if o != nil {
		go c.drain(k, o)
	}
	for {
		c.cam.mu.Lock()
		batch := st.queue
		st.queue, st.queued = nil, 0
		if len(batch) == 0 {
			c.removeStartLocked(st)
			c.cam.mu.Unlock()
			return
		}
		open := o != nil && c.cam.sessions[k] == o && !o.drained
		c.cam.mu.Unlock()
		var perr *protocol.Error
		if open {
			var all []wpdef.ICECandidateStruct
			for _, q := range batch {
				all = append(all, q.list...)
			}
			if err := sess.ProvideICECandidates(ctx, all); err != nil {
				perr = cameraError("camera_provide_ice_candidates", err)
			}
		} else {
			perr = unknownSessionKey(st.key, st.node, st.endpoint)
		}
		for _, q := range batch {
			q.done <- perr
		}
	}
}

func (c *wsConn) removeStartLocked(st *pendingStart) {
	for i, s := range c.cam.starts {
		if s == st {
			c.cam.starts = append(c.cam.starts[:i], c.cam.starts[i+1:]...)
			return
		}
	}
}

// drain sends the session's signals as webrtc_callback, none dropped
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:763-770),
// then the session's end if it arrived meanwhile. While the client is behind
// it takes no further signal, so go-fabric's bound on the unread ones applies
// (camera.EndSignalOverflow): that ends this session and nothing else.
func (c *wsConn) drain(k sessionAt, o *ownedSession) {
	for sig := range o.sess.Signals() {
		c.send.SendSignal(c.s.eventFrame("webrtc_callback", wireSignal(sig, o.sess.Key)))
	}
	c.cam.mu.Lock()
	o.drained = true
	end := o.end
	if end != nil && c.cam.sessions[k] == o {
		delete(c.cam.sessions, k)
	}
	c.cam.mu.Unlock()
	if end != nil {
		c.sendSessionEnded(*end)
	}
}

// candidatesByKey sends candidates to the session the connection named
// key on the node and endpoint: queued while its start is not done, else
// to the open session; a key naming neither is error 8
// (docs/websockets_api.md:1784-1787).
//
// ready is called once the candidates are queued or the session chosen,
// so the connection's next frame queues behind them; the candidates for an
// open session go out in the order of the commands (inSessionOrder).
func (c *wsConn) candidatesByKey(ctx context.Context, node datatype.NodeID, endpoint datatype.EndpointNumber, key string, list []wpdef.ICECandidateStruct, ready func()) *protocol.Error {
	defer ready()
	c.cam.mu.Lock()
	for i := len(c.cam.starts) - 1; i >= 0; i-- {
		st := c.cam.starts[i]
		if st.node != node || st.endpoint != endpoint || st.key != key {
			continue
		}
		// packages/ws-controller/src/server/startingSessionSignalling.ts:165-170.
		if st.queued+len(list) > maxQueuedCandidates {
			c.cam.mu.Unlock()
			return protocol.Errorf(protocol.InvalidArguments, "client_session_key %q: at most %d ICE candidates wait for a session that is still starting", key, maxQueuedCandidates)
		}
		q := &queuedCandidates{list: list, done: make(chan *protocol.Error, 1)}
		st.queue = append(st.queue, q)
		st.queued += len(list)
		c.cam.mu.Unlock()
		ready()
		select {
		case perr := <-q.done:
			return perr
		case <-ctx.Done():
			return nodeError("camera_provide_ice_candidates", ctx.Err())
		}
	}
	var (
		k    sessionAt
		open *ownedSession
	)
	for at, o := range c.cam.sessions {
		if at.node == node && at.endpoint == endpoint && o.sess.Key == key && !o.drained {
			k, open = at, o
			break
		}
	}
	c.cam.mu.Unlock()
	if open == nil {
		return unknownSessionKey(key, node, endpoint)
	}
	return c.s.inSessionOrder(ctx, k, ready, func() *protocol.Error {
		// The session can have ended while the command waited for its turn.
		c.cam.mu.Lock()
		still := c.cam.sessions[k] == open && !open.drained
		c.cam.mu.Unlock()
		if !still {
			return unknownSessionKey(key, node, endpoint)
		}
		if err := open.sess.ProvideICECandidates(ctx, list); err != nil {
			return cameraError("camera_provide_ice_candidates", err)
		}
		return nil
	})
}

// inSessionOrder runs send after the sends of the camera_provide_ice_candidates
// before it for the same open session, of any connection and however they
// ended, so candidates reach the camera in the order the commands came
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:2168-2186).
// Other sessions are not held. ready is called once the turn is taken, so the
// connection's next frame takes a later one. A command whose ctx ends while it
// waits does not send, and the one after it still waits for those before.
func (s *Server) inSessionOrder(ctx context.Context, k sessionAt, ready func(), send func() *protocol.Error) *protocol.Error {
	done := make(chan struct{})
	s.iceMu.Lock()
	before := s.iceSends[k]
	s.iceSends[k] = done
	s.iceMu.Unlock()
	ready()
	leave := func() {
		s.iceMu.Lock()
		if s.iceSends[k] == done {
			delete(s.iceSends, k)
		}
		s.iceMu.Unlock()
		close(done)
	}
	if before != nil {
		select {
		case <-before:
		case <-ctx.Done():
			go func() {
				<-before
				leave()
			}()
			return nodeError("camera_provide_ice_candidates", ctx.Err())
		}
	}
	defer leave()
	return send()
}

func unknownSessionKey(key string, node datatype.NodeID, endpoint datatype.EndpointNumber) *protocol.Error {
	return protocol.Errorf(protocol.InvalidArguments, "client_session_key %q names no session of this connection that is starting or open on node %d endpoint %d", key, node, endpoint)
}
