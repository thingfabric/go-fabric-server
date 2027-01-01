// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package controllerapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	csdef "thingfabric.dev/go-fabric/cluster/spec/cameraavstreammanagement"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	wpdef "thingfabric.dev/go-fabric/cluster/spec/webrtctransportprovider"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/camera"
	"thingfabric.dev/go-fabric/controller/camera/cameratest"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"

	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

// The offer of the tests: one H.264 video section the host only receives
// on (go-fabric's acceptance offer).
const testOffer = "v=0\r\no=- 0 0 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\nm=video 9 UDP/TLS/RTP/SAVPF 96\r\na=rtpmap:96 H264/90000\r\na=recvonly\r\n"

// rawFrame is one frame a raw connection read, in order.
type rawFrame struct {
	MessageID string          `json:"message_id"`
	Event     string          `json:"event"`
	Data      json.RawMessage `json:"data"`
	Result    json.RawMessage `json:"result"`
	ErrorCode *int            `json:"error_code"`
	Details   string          `json:"details"`
}

// rawConn is a connection that sees every frame in the order the server
// sent it: what a response-before-event rule is measured on.
type rawConn struct {
	t      *testing.T
	ws     *websocket.Conn
	frames chan rawFrame
	seq    atomic.Uint64
	// kept are the frames read and not matched yet, in order.
	kept []rawFrame
}

func (e *env) raw() *rawConn {
	e.t.Helper()
	ws, resp, err := websocket.Dial(e.ctx, e.url, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		e.t.Fatal(err)
	}
	ws.SetReadLimit(16 << 20)
	r := &rawConn{t: e.t, ws: ws, frames: make(chan rawFrame, 256)}
	if _, _, err := ws.Read(e.ctx); err != nil { // server_info
		e.t.Fatal(err)
	}
	go func() {
		for {
			_, b, err := ws.Read(context.Background())
			if err != nil {
				close(r.frames)
				return
			}
			var f rawFrame
			if json.Unmarshal(b, &f) == nil {
				r.frames <- f
			}
		}
	}()
	e.t.Cleanup(func() { _ = ws.CloseNow() })
	return r
}

// send sends a command and returns its message id.
func (r *rawConn) send(command string, args map[string]any) string {
	r.t.Helper()
	id := strconv.FormatUint(r.seq.Add(1), 10)
	b := protocol.MustEncode(map[string]any{"message_id": id, "command": command, "args": args})
	if err := r.ws.Write(context.Background(), websocket.MessageText, b); err != nil {
		r.t.Fatal(err)
	}
	return id
}

// sendPadded sends a command with pad bytes of whitespace in its
// arguments.
func (r *rawConn) sendPadded(command string, args map[string]any, pad int) string {
	r.t.Helper()
	id := strconv.FormatUint(r.seq.Add(1), 10)
	b := protocol.MustEncode(map[string]any{"message_id": id, "command": command, "args": args})
	// Inside args: the server's own decoding of the arguments reads it
	// again after the envelope's.
	b = []byte(strings.Replace(string(b), `"args":{`, `"args":{`+strings.Repeat(" ", pad), 1))
	if err := r.ws.Write(context.Background(), websocket.MessageText, b); err != nil {
		r.t.Fatal(err)
	}
	return id
}

// next is the first frame match accepts, the frames read before it
// returned too; those stay for a later next.
func (r *rawConn) next(match func(rawFrame) bool) (found rawFrame, before []rawFrame) {
	r.t.Helper()
	for i, f := range r.kept {
		if match(f) {
			before = append([]rawFrame(nil), r.kept[:i]...)
			r.kept = append(r.kept[:i], r.kept[i+1:]...)
			return f, before
		}
	}
	skipped := append([]rawFrame(nil), r.kept...)
	timeout := time.After(30 * time.Second)
	for {
		select {
		case f, ok := <-r.frames:
			if !ok {
				r.t.Fatal("the connection closed")
			}
			if match(f) {
				return f, skipped
			}
			skipped = append(skipped, f)
			r.kept = append(r.kept, f)
		case <-timeout:
			r.t.Fatalf("no such frame; read %+v", skipped)
		}
	}
}

func response(id string) func(rawFrame) bool {
	return func(f rawFrame) bool { return f.MessageID == id }
}

func eventOf(name string) func(rawFrame) bool {
	return func(f rawFrame) bool { return f.Event == name }
}

// quiet holds that no frame match accepts was read or arrives within a
// short while.
func (r *rawConn) quiet(match func(rawFrame) bool) {
	r.t.Helper()
	for _, f := range r.kept {
		if match(f) {
			r.t.Fatalf("unexpected frame %+v", f)
		}
	}
	timeout := time.After(300 * time.Millisecond)
	for {
		select {
		case f, ok := <-r.frames:
			if ok && match(f) {
				r.t.Fatalf("unexpected frame %+v", f)
			}
			if ok {
				r.kept = append(r.kept, f)
			}
		case <-timeout:
			return
		}
	}
}

// call sends a command and waits for its answer: the result, or the
// failure.
func (r *rawConn) call(command string, args map[string]any) rawFrame {
	r.t.Helper()
	f, _ := r.next(response(r.send(command, args)))
	return f
}

// signaller is the camera side of the device's WebRTC provider: the
// signals a camera sends to the controller's requestor (cameratest).
func (e *env) signaller() *cameratest.Camera { return e.camera }

// candidateNames are the candidate strings of what the camera got.
func candidateNames(cs []wpdef.ICECandidateStruct) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Candidate)
	}
	return out
}

// requestorHolds waits until the controller's requestor holds the
// session: the camera's signals reach the controller from then on.
func (e *env) requestorHolds(id uint16) {
	e.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		for _, s := range e.ctrl.CameraRequestor().Sessions() {
			if s.Id == id {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatalf("the requestor does not hold session %d", id)
}

type startResult struct {
	WebRTCSessionID uint16 `json:"webrtc_session_id"`
	Mode            string `json:"mode"`
	Video           *struct {
		StreamID uint16 `json:"stream_id"`
	} `json:"video"`
}

type callbackData struct {
	EventType        string          `json:"event_type"`
	WebRTCSessionID  uint16          `json:"webrtc_session_id"`
	ClientSessionKey string          `json:"client_session_key"`
	Data             json.RawMessage `json:"data"`
}

type endedData struct {
	WebRTCSessionID  uint16 `json:"webrtc_session_id"`
	Cause            string `json:"cause"`
	ClientSessionKey string `json:"client_session_key"`
}

// cameraSite is a commissioned camera and the arguments addressing it.
func cameraSite(t *testing.T) (e *env, at func(map[string]any) map[string]any) {
	t.Helper()
	return cameraSiteWith(t, envOptions{})
}

// cameraSiteWith is cameraSite with the environment's options.
func cameraSiteWith(t *testing.T, o envOptions) (e *env, at func(map[string]any) map[string]any) {
	t.Helper()
	o.camera = true
	e = newEnv(t, o)
	n := e.commission()
	ep := e.cameraEndpoint()
	return e, func(more map[string]any) map[string]any {
		args := map[string]any{"node_id": n.NodeID, "endpoint_id": ep}
		for k, v := range more {
			args[k] = v
		}
		return args
	}
}

// TestCameraStartHoldsUntilResponse: the candidates a client sends by key
// while its start is unanswered wait, and reach the camera after the
// response in order; the response precedes the session's first event,
// which carries the key; a stop by key ends it without an event to the
// requester.
func TestCameraStartHoldsUntilResponse(t *testing.T) {
	t.Parallel()
	e, at := cameraSite(t)
	a := e.raw()

	cand := func(c string) map[string]any {
		return at(map[string]any{"client_session_key": "living-room", "ice_candidates": []map[string]any{{"candidate": c, "sdpMid": "0", "sdpMLineIndex": 0}}})
	}
	// The candidates follow the start at once, while its allocation and
	// its offer are still under way; the connection reads each frame once
	// the one before registered, so they queue in their order.
	start := a.send("camera_start_stream", at(map[string]any{"stream_usage": "LiveView", "sdp": testOffer, "client_session_key": "living-room"}))
	c1 := a.send("camera_provide_ice_candidates", cand("candidate:1"))
	c2 := a.send("camera_provide_ice_candidates", cand("candidate:2"))

	f, before := a.next(response(start))
	if f.ErrorCode != nil {
		t.Fatalf("start: %s", f.Details)
	}
	for _, b := range before {
		if b.MessageID == c1 || b.MessageID == c2 || b.Event != "" {
			t.Fatalf("%+v before the start's response", b)
		}
	}
	var res startResult
	if err := json.Unmarshal(f.Result, &res); err != nil || res.Mode != "provide_offer" || res.Video == nil {
		t.Fatalf("start %s %v", f.Result, err)
	}
	for _, id := range []string{c1, c2} {
		if f, _ := a.next(response(id)); f.ErrorCode != nil {
			t.Fatalf("candidates %s: %s", id, f.Details)
		}
	}
	got := candidateNames(e.port.Candidates(res.WebRTCSessionID))
	if len(got) != 2 || got[0] != "candidate:1" || got[1] != "candidate:2" {
		t.Fatalf("the camera got %v", got)
	}

	// The camera answers; the event carries the key.
	e.requestorHolds(res.WebRTCSessionID)
	if err := e.signaller().Answer(e.ctx, res.WebRTCSessionID, "v=0\r\nm=video 9 UDP/TLS/RTP/SAVPF 96\r\na=sendrecv\r\n"); err != nil {
		t.Fatal(err)
	}
	ev, _ := a.next(eventOf("webrtc_callback"))
	var cb callbackData
	if err := json.Unmarshal(ev.Data, &cb); err != nil || cb.EventType != "answer" || cb.WebRTCSessionID != res.WebRTCSessionID || cb.ClientSessionKey != "living-room" {
		t.Fatalf("callback %s", ev.Data)
	}

	// More candidates by key go straight to the open session.
	if f := a.call("camera_provide_ice_candidates", cand("candidate:3")); f.ErrorCode != nil {
		t.Fatalf("candidates after the start: %s", f.Details)
	}
	// A stop by key: ended, no camera_session_ended to the requester.
	f = a.call("camera_stop_stream", at(map[string]any{"client_session_key": "living-room"}))
	if string(f.Result) != `{"ended":true}` {
		t.Fatalf("stop %s %s", f.Result, f.Details)
	}
	a.quiet(eventOf("camera_session_ended"))
	// The key is free again; one that names nothing is error 8.
	if f := a.call("camera_provide_ice_candidates", cand("candidate:4")); f.ErrorCode == nil || *f.ErrorCode != int(protocol.InvalidArguments) {
		t.Fatalf("candidates for an ended key: %+v", f)
	}
}

// TestCameraOwnership: another connection stops the first's session — the
// owner hears other_connection, the requester nothing; a connection that
// issued no camera command hears nothing; the camera's end reaches the
// owner as webrtc_callback end and camera_session_ended peer; a closing
// connection's sessions end on the camera.
func TestCameraOwnership(t *testing.T) {
	t.Parallel()
	e, at := cameraSite(t)
	owner, other, bystander := e.raw(), e.raw(), e.raw()
	bystander.call("get_nodes", nil)

	startOn := func(c *rawConn, key string) startResult {
		t.Helper()
		f := c.call("camera_start_stream", at(map[string]any{"stream_usage": "LiveView", "sdp": testOffer, "client_session_key": key}))
		var res startResult
		if f.ErrorCode != nil || json.Unmarshal(f.Result, &res) != nil {
			t.Fatalf("start: %s %s", f.Result, f.Details)
		}
		return res
	}
	first := startOn(owner, "k")
	other.call("camera_get_capabilities", at(nil))
	if f := other.call("camera_stop_stream", at(map[string]any{"webrtc_session_id": first.WebRTCSessionID})); string(f.Result) != `{"ended":true}` {
		t.Fatalf("stop by id %s %s", f.Result, f.Details)
	}
	ev, _ := owner.next(eventOf("camera_session_ended"))
	var ended endedData
	if err := json.Unmarshal(ev.Data, &ended); err != nil || ended.Cause != "other_connection" || ended.WebRTCSessionID != first.WebRTCSessionID || ended.ClientSessionKey != "k" {
		t.Fatalf("ended %s", ev.Data)
	}
	other.quiet(eventOf("camera_session_ended"))

	// The same through device_command EndSession on another connection.
	second := startOn(owner, "k2")
	if f := other.call("device_command", at(map[string]any{
		"cluster_id": wpdef.ClusterID, "command_name": "EndSession",
		"payload": map[string]any{"webRtcSessionId": second.WebRTCSessionID, "reason": 2},
	})); f.ErrorCode != nil {
		t.Fatalf("device_command EndSession: %s", f.Details)
	}
	ev, _ = owner.next(eventOf("camera_session_ended"))
	if err := json.Unmarshal(ev.Data, &ended); err != nil || ended.Cause != "other_connection" || ended.WebRTCSessionID != second.WebRTCSessionID {
		t.Fatalf("ended by EndSession %s", ev.Data)
	}

	// The camera ends a session: end, then the peer's camera_session_ended.
	third := startOn(owner, "k3")
	e.requestorHolds(third.WebRTCSessionID)
	if err := e.signaller().End(e.ctx, third.WebRTCSessionID, 3); err != nil {
		t.Fatal(err)
	}
	ev, _ = owner.next(eventOf("webrtc_callback"))
	var cb callbackData
	if err := json.Unmarshal(ev.Data, &cb); err != nil || cb.EventType != "end" || cb.ClientSessionKey != "k3" {
		t.Fatalf("end %s", ev.Data)
	}
	ev, _ = owner.next(eventOf("camera_session_ended"))
	if err := json.Unmarshal(ev.Data, &ended); err != nil || ended.Cause != "peer" || ended.WebRTCSessionID != third.WebRTCSessionID {
		t.Fatalf("ended by the peer %s", ev.Data)
	}
	other.quiet(eventOf("webrtc_callback"))
	bystander.quiet(func(f rawFrame) bool { return f.Event == "webrtc_callback" || f.Event == "camera_session_ended" })

	// A closing connection's session ends on the camera.
	fourth := startOn(owner, "k4")
	_ = owner.ws.Close(websocket.StatusNormalClosure, "")
	deadline := time.Now().Add(30 * time.Second)
	for {
		_, ended := e.port.Ended(fourth.WebRTCSessionID)
		if ended {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the closed connection's session was not ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestCameraRawRoute: a session opened with send_webrtc_provider_command
// has no owner — the camera's answer reaches every connection opted in for
// WebRTC, not one that issued only a camera_* command; the solicited
// offer of a camera_start_stream without sdp is answered with
// camera_provide_answer.
func TestCameraRawRoute(t *testing.T) {
	t.Parallel()
	e, at := cameraSite(t)
	a, b, camOnly := e.raw(), e.raw(), e.raw()
	b.call("camera_provide_answer", at(map[string]any{"webrtc_session_id": 999, "sdp": "x"})) // opts b in; the camera refuses
	camOnly.call("camera_get_capabilities", at(nil))

	f := a.call("send_webrtc_provider_command", at(map[string]any{
		"command_name": "ProvideOffer",
		"payload":      map[string]any{"webRtcSessionId": nil, "sdp": testOffer, "streamUsage": 3, "videoStreams": []int{1}},
	}))
	var resp struct {
		WebRTCSessionID *uint16 `json:"webRtcSessionId"`
	}
	if f.ErrorCode != nil || json.Unmarshal(f.Result, &resp) != nil || resp.WebRTCSessionID == nil {
		t.Fatalf("ProvideOffer %s %s", f.Result, f.Details)
	}
	id := *resp.WebRTCSessionID
	e.requestorHolds(id)
	if err := e.signaller().Answer(e.ctx, id, "v=0\r\na=sendonly\r\n"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*rawConn{a, b} {
		ev, _ := c.next(eventOf("webrtc_callback"))
		var cb callbackData
		if err := json.Unmarshal(ev.Data, &cb); err != nil || cb.EventType != "answer" || cb.WebRTCSessionID != id || cb.ClientSessionKey != "" {
			t.Fatalf("broadcast %s", ev.Data)
		}
	}
	camOnly.quiet(eventOf("webrtc_callback"))

	// SolicitOffer: the camera's offer arrives, the answer goes back.
	f = a.call("camera_start_stream", at(map[string]any{"stream_usage": "LiveView"}))
	var res startResult
	if f.ErrorCode != nil || json.Unmarshal(f.Result, &res) != nil || res.Mode != "solicit_offer" {
		t.Fatalf("solicit %s %s", f.Result, f.Details)
	}
	e.requestorHolds(res.WebRTCSessionID)
	if err := e.signaller().Offer(e.ctx, res.WebRTCSessionID, "v=0 camera offer"); err != nil {
		t.Fatal(err)
	}
	ev, _ := a.next(eventOf("webrtc_callback"))
	var cb callbackData
	if err := json.Unmarshal(ev.Data, &cb); err != nil || cb.EventType != "offer" {
		t.Fatalf("offer %s", ev.Data)
	}
	if f := a.call("camera_provide_answer", at(map[string]any{"webrtc_session_id": res.WebRTCSessionID, "sdp": "v=0 host answer"})); f.ErrorCode != nil {
		t.Fatalf("answer: %s", f.Details)
	}
	answer, _ := e.port.Answered(res.WebRTCSessionID)
	if answer != "v=0 host answer" {
		t.Fatalf("the camera got %q", answer)
	}
	// By id, candidates go on the raw route.
	if f := a.call("camera_provide_ice_candidates", at(map[string]any{"webrtc_session_id": res.WebRTCSessionID, "ice_candidates": []map[string]any{{"candidate": "c", "sdpMid": nil, "sdpMLineIndex": nil}}})); f.ErrorCode != nil {
		t.Fatalf("candidates by id: %s", f.Details)
	}
}

// rawRoutes are the commands that open a session nobody owns, each with the
// arguments that name a command of the camera's WebRTC Transport Provider.
var rawRoutes = map[string]map[string]any{
	"send_webrtc_provider_command": {},
	"device_command":               {"cluster_id": wpdef.ClusterID},
}

// TestCameraRawSessionsEndWithTheirConnection: a session opened with
// send_webrtc_provider_command or with device_command ends on the camera when
// the connection that opened it closes. The sessions of other connections stay, one it offered
// anew included, and one that ended before is not ended again.
func TestCameraRawSessionsEndWithTheirConnection(t *testing.T) {
	t.Parallel()
	for command, more := range rawRoutes {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			rawSessionsEndWithTheirConnection(t, command, more)
		})
	}
}

func rawSessionsEndWithTheirConnection(t *testing.T, route string, more map[string]any) {
	t.Helper()
	e, at := cameraSite(t)
	a, b, watcher := e.raw(), e.raw(), e.raw()
	watcher.call("camera_get_capabilities", at(nil))

	open := func(c *rawConn, command string, payload map[string]any) uint16 {
		t.Helper()
		args := at(map[string]any{"command_name": command, "payload": payload})
		maps.Copy(args, more)
		f := c.call(route, args)
		var resp struct {
			WebRTCSessionID *uint16 `json:"webRtcSessionId"`
		}
		if f.ErrorCode != nil || json.Unmarshal(f.Result, &resp) != nil || resp.WebRTCSessionID == nil {
			t.Fatalf("%s %s %s", command, f.Result, f.Details)
		}
		return *resp.WebRTCSessionID
	}
	offer := map[string]any{"webRtcSessionId": nil, "sdp": testOffer, "streamUsage": 3, "videoStreams": []int{1}}
	provided := open(a, "ProvideOffer", offer)
	solicited := open(a, "SolicitOffer", map[string]any{"streamUsage": 3, "videoStreams": []int{1}})
	stopped := open(a, "ProvideOffer", offer)
	invoked := open(a, "ProvideOffer", offer)
	byCamera := open(a, "ProvideOffer", offer)
	others := open(b, "ProvideOffer", offer)
	// A new offer in b's session does not make it a's.
	open(a, "ProvideOffer", map[string]any{"webRtcSessionId": others, "sdp": testOffer, "videoStreams": []int{1}})

	// Three of a's end before it leaves.
	if f := a.call("camera_stop_stream", at(map[string]any{"webrtc_session_id": stopped})); string(f.Result) != `{"ended":true}` {
		t.Fatalf("stop %s %s", f.Result, f.Details)
	}
	end := map[string]any{"webRtcSessionId": invoked, "reason": 2}
	if route == "device_command" {
		// Without a reason it is sent as any other command.
		delete(end, "reason")
	}
	if f := a.call("device_command", at(map[string]any{"cluster_id": wpdef.ClusterID, "command_name": "EndSession", "payload": end})); f.ErrorCode != nil {
		t.Fatalf("EndSession: %s", f.Details)
	}
	// The controller's requestor hears a camera's signals for the sessions of
	// send_webrtc_provider_command alone: device_command sends a payload as it
	// is.
	left := 4
	if route == "send_webrtc_provider_command" {
		left = 3
		e.requestorHolds(byCamera)
		if err := e.signaller().End(e.ctx, byCamera, 3); err != nil {
			t.Fatal(err)
		}
		a.next(func(f rawFrame) bool {
			return f.Event == "webrtc_callback" && strings.Contains(string(f.Data), `"event_type":"end"`)
		})
	}

	// Left to end are a's open ones and b's.
	waitFor(t, func() bool { return e.api.RawSessions() == left })

	_ = a.ws.Close(websocket.StatusNormalClosure, "")
	ended := func(id uint16) bool { _, ok := e.port.Ended(id); return ok }
	waitFor(t, func() bool { return ended(provided) && ended(solicited) && ended(byCamera) == (left == 4) })
	// The end is told as any end of a session nobody owns.
	for _, id := range []uint16{provided, solicited} {
		watcher.next(func(f rawFrame) bool {
			var d endedData
			return f.Event == "camera_session_ended" && json.Unmarshal(f.Data, &d) == nil && d.WebRTCSessionID == id
		})
	}
	// b is served on, and its session closes with it.
	if f := b.call("camera_provide_answer", at(map[string]any{"webrtc_session_id": others, "sdp": "v=0"})); f.ErrorCode != nil {
		t.Fatalf("b's session: %s", f.Details)
	}
	if ended(others) || (left == 3 && ended(byCamera)) || e.api.RawSessions() != 1 {
		t.Errorf("b's session ended %v, the camera's own end answered %v, %d sessions left to end, want 1", ended(others), ended(byCamera), e.api.RawSessions())
	}
	_ = b.ws.Close(websocket.StatusNormalClosure, "")
	waitFor(t, func() bool { return ended(others) })
}

// gatedProvider is a camera's WebRTC Transport Provider that has taken an
// offer, and answers it once gate is closed.
type gatedProvider struct {
	contract.ClusterServer
	taken, gate chan struct{}
}

func (p *gatedProvider) MatterInvoke(ctx context.Context, id datatype.CommandID, fields any) (any, error) {
	resp, err := p.ClusterServer.MatterInvoke(ctx, id, fields)
	if id == wpdef.CmdProvideOffer {
		p.taken <- struct{}{}
		<-p.gate
	}
	return resp, err
}

// providerSite is a commissioned device with the stream management of a test
// camera and the WebRTC provider that provider makes of the camera's; at are its
// node and endpoint.
func providerSite(t *testing.T, provider func(contract.ClusterServer) contract.ClusterServer) (e *env, port *cameratest.Port, at map[string]any) {
	t.Helper()
	cam, err := cameratest.New(cameratest.Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := device.NewOnOffPlugInUnit(t.Context(), device.Options{Surface: matter16, StableKey: device.StringKey("gated:1"), Name: "gated"},
		onoffdef.Declare{}, device.HostServer(provider(cam.Device().Server(wpdef.ClusterID))), device.HostServer(cam.Device().Server(csdef.ClusterID)))
	if err != nil {
		t.Fatal(err)
	}
	e = newEnv(t, envOptions{bridged: d, camera: true})
	id := e.commission().NodeID
	ep, ok := e.dev.EndpointOf("gated:1")
	if !ok {
		t.Fatal("the device has no endpoint")
	}
	return e, cam.Port(), map[string]any{"node_id": id, "endpoint_id": ep}
}

// rawOffer are the arguments of a ProvideOffer on a raw route.
func rawOffer(at, more map[string]any) map[string]any {
	args := map[string]any{
		"command_name": "ProvideOffer",
		"payload":      map[string]any{"webRtcSessionId": nil, "sdp": testOffer, "streamUsage": 3, "videoStreams": []int{1}},
	}
	maps.Copy(args, at)
	maps.Copy(args, more)
	return args
}

// startOffer are the arguments of a camera_start_stream.
func startOffer(at map[string]any) map[string]any {
	args := map[string]any{"stream_usage": "LiveView", "sdp": testOffer, "audio": false}
	maps.Copy(args, at)
	return args
}

// TestCameraSessionOfAGoneConnection: a session whose id the camera tells after
// the connection that asked for it closed ends as well.
func TestCameraSessionOfAGoneConnection(t *testing.T) {
	t.Parallel()
	routes := map[string]func(at map[string]any) map[string]any{"camera_start_stream": startOffer}
	for command, more := range rawRoutes {
		routes[command] = func(at map[string]any) map[string]any { return rawOffer(at, more) }
	}
	for command, args := range routes {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			taken, gate := make(chan struct{}, 1), make(chan struct{})
			e, port, at := providerSite(t, func(p contract.ClusterServer) contract.ClusterServer {
				return &gatedProvider{ClusterServer: p, taken: taken, gate: gate}
			})
			a := e.raw()
			a.send(command, args(at))
			<-taken
			_ = a.ws.CloseNow()
			// Long enough for the server to see the close.
			time.Sleep(200 * time.Millisecond)
			close(gate)
			waitFor(t, func() bool {
				offers := port.Offers()
				_, ended := port.Ended(offers[0].SessionID)
				return ended
			})
			if n := e.api.RawSessions(); n != 0 {
				t.Errorf("%d sessions left to end", n)
			}
		})
	}
}

// refusingProvider is a camera's WebRTC Transport Provider that fails every
// EndSession while refuse is set, as one out of reach does, and counts them.
type refusingProvider struct {
	contract.ClusterServer
	refuse atomic.Bool
	failed atomic.Int32
}

func (p *refusingProvider) MatterInvoke(ctx context.Context, id datatype.CommandID, fields any) (any, error) {
	if id == wpdef.CmdEndSession && p.refuse.Load() {
		p.failed.Add(1)
		return nil, errors.New("out of reach")
	}
	return p.ClusterServer.MatterInvoke(ctx, id, fields)
}

// TestCameraRawEndIsRetried: the EndSession of a raw session whose client went
// is tried again after the camera's next reports, three times at most.
func TestCameraRawEndIsRetried(t *testing.T) {
	t.Cleanup(controllerapi.SetRawEndRetryDelay(0))
	for command, more := range rawRoutes {
		t.Run(command, func(t *testing.T) {
			p := &refusingProvider{}
			e, port, at := providerSite(t, func(own contract.ClusterServer) contract.ClusterServer {
				p.ClusterServer = own
				return p
			})
			b := e.raw()
			on := false
			report := func() {
				t.Helper()
				on = !on
				name := map[bool]string{true: "On", false: "Off"}[on]
				f := b.call("device_command", map[string]any{"node_id": at["node_id"], "endpoint_id": e.lightEndpoint(), "cluster_id": 6, "command_name": name, "payload": map[string]any{}})
				if f.ErrorCode != nil {
					t.Fatalf("%s: %s", name, f.Details)
				}
			}
			open := func() (session uint16) {
				t.Helper()
				a := e.raw()
				if f := a.call(command, rawOffer(at, more)); f.ErrorCode != nil {
					t.Fatalf("offer: %s", f.Details)
				}
				p.failed.Store(0)
				p.refuse.Store(true)
				_ = a.ws.Close(websocket.StatusNormalClosure, "")
				// More than one when a report of the camera itself made a retry.
				waitFor(t, func() bool { return p.failed.Load() >= 1 && e.api.RawLeftovers() == 1 })
				return port.LastOffer().SessionID
			}

			back := open()
			p.refuse.Store(false)
			report()
			waitFor(t, func() bool { _, ended := port.Ended(back); return ended })
			waitFor(t, func() bool { return e.api.RawLeftovers() == 0 })

			open()
			for retries := int32(1); retries <= 3; retries++ {
				waitFor(t, func() bool { return p.failed.Load() > retries || e.api.RawLeftovers() == 1 })
				report()
				waitFor(t, func() bool { return p.failed.Load() > retries })
			}
			waitFor(t, func() bool { return e.api.RawLeftovers() == 0 })
			report()
			time.Sleep(200 * time.Millisecond)
			if n := p.failed.Load(); n != 4 {
				t.Errorf("%d EndSessions, want the first and three more", n)
			}
		})
	}
}

// TestCameraSignalFlood: a camera that signals without end to a client that is
// behind ends its session with signal_overflow; the client's connection stays
// and its other session with it.
func TestCameraSignalFlood(t *testing.T) {
	t.Parallel()
	e, at := cameraSite(t)
	ws, resp, err := websocket.Dial(e.ctx, e.url, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(16 << 20)
	read := func(match func(rawFrame) bool) rawFrame {
		t.Helper()
		for {
			_, b, err := ws.Read(e.ctx)
			if err != nil {
				t.Fatalf("the connection ended: %v", err)
			}
			var f rawFrame
			if json.Unmarshal(b, &f) == nil && match(f) {
				return f
			}
		}
	}
	call := func(id, command string, args map[string]any) rawFrame {
		t.Helper()
		if err := ws.Write(e.ctx, websocket.MessageText, protocol.MustEncode(map[string]any{"message_id": id, "command": command, "args": args})); err != nil {
			t.Fatal(err)
		}
		return read(response(id))
	}
	start := func(key string) uint16 {
		t.Helper()
		f := call(key, "camera_start_stream", at(map[string]any{"stream_usage": "LiveView", "sdp": testOffer, "client_session_key": key}))
		var res startResult
		if f.ErrorCode != nil || json.Unmarshal(f.Result, &res) != nil {
			t.Fatalf("start: %s %s", f.Result, f.Details)
		}
		e.requestorHolds(res.WebRTCSessionID)
		return res.WebRTCSessionID
	}
	flooded, other := start("flooded"), start("other")

	// The client does not read; 400 signals of 60,000 bytes are well past the
	// socket's buffers, the connection's share and the session's.
	sdp := "v=0\r\n" + strings.Repeat("a=x\r\n", 10_000)
	sent := 0
	for ; sent < 400; sent++ {
		if _, ended := e.port.Ended(flooded); ended {
			break
		}
		if err := e.signaller().Answer(e.ctx, flooded, sdp); err != nil {
			break // the session is over: the requestor knows it no more
		}
	}
	waitFor(t, func() bool { _, ended := e.port.Ended(flooded); return ended })
	t.Logf("%d signals sent", sent)

	f := read(eventOf("camera_session_ended"))
	var d endedData
	if err := json.Unmarshal(f.Data, &d); err != nil || d.WebRTCSessionID != flooded || d.Cause != "signal_overflow" {
		t.Fatalf("ended %s", f.Data)
	}
	if f := call("after", "server_info", nil); f.ErrorCode != nil {
		t.Fatalf("server_info: %s", f.Details)
	}
	if _, ended := e.port.Ended(other); ended {
		t.Error("the other session ended too")
	}
}

// TestCameraStartRefusals: the start's argument checks and go-fabric's
// typed refusals.
func TestCameraStartRefusals(t *testing.T) {
	t.Parallel()
	e, at := cameraSite(t)
	a := e.raw()
	code := func(f rawFrame) int {
		if f.ErrorCode == nil {
			t.Fatalf("no error: %s", f.Result)
		}
		return *f.ErrorCode
	}
	for _, args := range []map[string]any{
		{"stream_usage": "Internal"},
		{"stream_usage": "Bogus"},
		{"stream_usage": "LiveView", "talkback": true},
		{"stream_usage": "LiveView", "video": true},
		{"stream_usage": "LiveView", "video": map[string]any{"frames": 1}},
		{"stream_usage": "LiveView", "video": map[string]any{"min_frame_rate": 70000}},
		// A stated 0 below the model's floor of 1 (go-fabric holds a stated
		// bound to its field's range, as matterjs-server's toOptionalNumber
		// does, packages/ws-controller/src/camera/cameraCommands.ts:115-118 at
		// 8e5c5ea4).
		{"stream_usage": "LiveView", "sdp": testOffer, "video": map[string]any{"min_frame_rate": 0}},
		{"stream_usage": "LiveView", "sdp": testOffer, "audio": map[string]any{"channel_count": 0}},
		// A codec name go-fabric's codec enums do not carry
		// (camera.VideoCodecByName, AudioCodecByName).
		{"stream_usage": "LiveView", "sdp": testOffer, "video": map[string]any{"codecs": []string{"VP8"}}},
		{"stream_usage": "LiveView", "sdp": testOffer, "audio": map[string]any{"codecs": []string{"MP3"}}},
		{"stream_usage": "LiveView", "ice_servers": []any{map[string]any{"urls": 1}}},
		{"stream_usage": "LiveView", "ice_transport_policy": ""},
		{"stream_usage": "LiveView", "client_session_key": ""},
		{"stream_usage": "LiveView", "metadata_enabled": "yes"},
	} {
		if c := code(a.call("camera_start_stream", at(args))); c != int(protocol.InvalidArguments) {
			t.Errorf("%v: %d", args, c)
		}
	}
	// A codec the H.264-only camera lacks is error 102 codec.
	f := a.call("camera_start_stream", at(map[string]any{"stream_usage": "LiveView", "sdp": testOffer, "video": map[string]any{"codecs": []string{"H265"}}}))
	if code(f) != int(protocol.CameraStreamIncompatible) || !json.Valid([]byte(f.Details)) {
		t.Fatalf("102: %s", f.Details)
	}
	var d struct {
		Reason string `json:"reason"`
	}
	if json.Unmarshal([]byte(f.Details), &d) != nil || d.Reason != "codec" {
		t.Fatalf("102 reason: %s", f.Details)
	}
	// A key in use on the connection is error 8.
	if f := a.call("camera_start_stream", at(map[string]any{"stream_usage": "LiveView", "sdp": testOffer, "client_session_key": "dup"})); f.ErrorCode != nil {
		t.Fatalf("start: %s", f.Details)
	}
	if c := code(a.call("camera_start_stream", at(map[string]any{"stream_usage": "LiveView", "sdp": testOffer, "client_session_key": "dup"}))); c != int(protocol.InvalidArguments) {
		t.Fatalf("a duplicate key: %d", c)
	}
	// The light has no camera clusters.
	if c := code(a.call("camera_start_stream", map[string]any{"node_id": at(nil)["node_id"], "endpoint_id": e.lightEndpoint(), "stream_usage": "LiveView"})); c != int(protocol.CameraNotSupported) {
		t.Fatalf("the light: %d", c)
	}
	// The ICE command's own checks.
	for _, args := range []map[string]any{
		{"ice_candidates": []any{}},
		{"client_session_key": "dup", "webrtc_session_id": 1, "ice_candidates": []any{map[string]any{"candidate": "c", "sdpMid": nil, "sdpMLineIndex": nil}}},
		{"client_session_key": "dup", "ice_candidates": []any{map[string]any{"candidate": "c"}}},
		{"client_session_key": "dup", "ice_candidates": []any{map[string]any{"candidate": "c", "sdpMid": nil, "sdpMLineIndex": nil, "x": 1}}},
		{"client_session_key": "none", "ice_candidates": []any{map[string]any{"candidate": "c", "sdp_mid": "0", "sdpMLineIndex": 0}}},
	} {
		if c := code(a.call("camera_provide_ice_candidates", at(args))); c != int(protocol.InvalidArguments) {
			t.Errorf("%v: %d", args, c)
		}
	}
	for _, args := range []map[string]any{{}, {"command_name": 3}, {"command_name": "EndSession", "payload": map[string]any{}}} {
		if c := code(a.call("send_webrtc_provider_command", at(args))); c != int(protocol.InvalidArguments) {
			t.Errorf("send %v: %d", args, c)
		}
	}
}

// TestCameraStreamEvicted: a start that has to make room evicts an idle
// stream; every connection opted in for the camera events hears of it,
// the requester included, and the response lists it.
func TestCameraStreamEvicted(t *testing.T) {
	t.Parallel()
	// The camera has no encoder free until a stream is evicted: it
	// refuses video allocations with RESOURCE_EXHAUSTED (0x89, Matter Core
	// §8.10.1) until then.
	var port *cameratest.Port
	e, at := cameraSiteWith(t, envOptions{onEvicted: func(camera.StreamEvicted) { port.Refuse(cameratest.OpVideoStreamAllocate, nil) }})
	port = e.port
	a, b := e.raw(), e.raw()
	b.call("camera_get_capabilities", at(nil))
	e.port.Refuse(cameratest.OpVideoStreamAllocate, contract.StatusError{Status: 0x89, Message: "no encoder free"})
	f := a.call("camera_start_stream", at(map[string]any{
		"stream_usage": "LiveView", "sdp": testOffer,
		"video": map[string]any{"min_resolution": map[string]any{"width": 1280, "height": 720}, "min_frame_rate": 30},
	}))
	if f.ErrorCode != nil {
		t.Fatalf("start: %s", f.Details)
	}
	var res struct {
		Video struct {
			EvictedStreamIDs []uint16 `json:"evicted_stream_ids"`
		} `json:"video"`
	}
	if json.Unmarshal(f.Result, &res) != nil || len(res.Video.EvictedStreamIDs) == 0 {
		t.Fatalf("no eviction: %s", f.Result)
	}
	for _, c := range []*rawConn{a, b} {
		ev, _ := c.next(eventOf("camera_stream_evicted"))
		var d struct {
			Kind     string `json:"kind"`
			StreamID uint16 `json:"stream_id"`
		}
		if json.Unmarshal(ev.Data, &d) != nil || d.Kind != "video" || d.StreamID != res.Video.EvictedStreamIDs[0] {
			t.Fatalf("evicted %s", ev.Data)
		}
	}
}

// TestCameraStartRegisteredInArrivalOrder: candidates by key sent right
// after camera_start_stream, before the camera has the offer, queue on
// the start: a connection reads its next frame once the start is
// registered.
func TestCameraStartRegisteredInArrivalOrder(t *testing.T) {
	t.Parallel()
	e, at := cameraSite(t)
	a := e.raw()
	// Whitespace inside the start's frame makes its decoding long — the
	// window a registration out of arrival order would fall into — and
	// leaves what the camera gets as it is.
	start := a.sendPadded("camera_start_stream", at(map[string]any{"stream_usage": "LiveView", "sdp": testOffer, "client_session_key": "early"}), 8<<20)
	ice := a.send("camera_provide_ice_candidates", at(map[string]any{"client_session_key": "early", "ice_candidates": []map[string]any{{"candidate": "candidate:early", "sdpMid": "0", "sdpMLineIndex": 0}}}))
	f, _ := a.next(response(start))
	var res startResult
	if f.ErrorCode != nil || json.Unmarshal(f.Result, &res) != nil {
		t.Fatalf("start: %s %s", f.Result, f.Details)
	}
	if g, _ := a.next(response(ice)); g.ErrorCode != nil {
		t.Fatalf("candidates: %s", g.Details)
	}
	got := candidateNames(e.port.Candidates(res.WebRTCSessionID))
	if len(got) != 1 || got[0] != "candidate:early" {
		t.Fatalf("the camera got %v", got)
	}
}

// TestCameraCandidatesInCommandOrder: the candidates of a later command for an
// open session reach the camera after every invoke of an earlier one, whose
// candidates do not fit one message
// (packages/ws-controller/test/WebSocketCredentialsApiTest.ts:1135-1152).
func TestCameraCandidatesInCommandOrder(t *testing.T) {
	t.Parallel()
	e, at := cameraSite(t)
	a := e.raw()
	f := a.call("camera_start_stream", at(map[string]any{"stream_usage": "LiveView", "sdp": testOffer, "client_session_key": "open"}))
	var res startResult
	if f.ErrorCode != nil || json.Unmarshal(f.Result, &res) != nil {
		t.Fatalf("start: %s %s", f.Result, f.Details)
	}
	provide := func(names ...string) string {
		list := make([]map[string]any, 0, len(names))
		for _, n := range names {
			list = append(list, map[string]any{"candidate": n, "sdpMid": "0", "sdpMLineIndex": 0})
		}
		return a.send("camera_provide_ice_candidates", at(map[string]any{"client_session_key": "open", "ice_candidates": list}))
	}
	want := make([]string, 0, 61)
	for i := range 60 {
		want = append(want, "candidate:"+strconv.Itoa(i)+strings.Repeat("x", 140))
	}
	first, later := provide(want...), provide("late")
	for _, id := range []string{first, later} {
		if g, _ := a.next(response(id)); g.ErrorCode != nil {
			t.Fatalf("candidates: %s", g.Details)
		}
	}
	got := candidateNames(e.port.Candidates(res.WebRTCSessionID))
	if want = append(want, "late"); !slices.Equal(got, want) {
		t.Errorf("the camera got %d candidates, \"late\" as number %d; want %d, \"late\" last", len(got), slices.Index(got, "late")+1, len(want))
	}
}

// TestCameraWithoutService: a backend without a camera service does not
// offer the camera commands.
func TestCameraWithoutService(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOptions{noCameraService: true})
	for _, cmd := range []string{"camera_snapshot", "camera_start_stream", "send_webrtc_provider_command"} {
		for _, c := range e.client.ServerInfo().Capabilities {
			if c == cmd {
				t.Fatalf("%s in capabilities", cmd)
			}
		}
		_, err := e.client.CallRaw(e.ctx, cmd, map[string]any{"node_id": 1, "endpoint_id": 1})
		wantCode(t, err, protocol.InvalidCommand, "camera service")
	}
}

// TestCameraProviderModelRefusals (go-fabric v0.37.0, #129): a
// provider command's JSON form is this server's (provider_payload.go),
// the cluster's model go-fabric's — a value of the right JSON type past
// its field's bounds is refused with go-fabric's text, which names the
// field by its matter.js property, as error 8; a JSON refusal keeps this
// server's wording.
func TestCameraProviderModelRefusals(t *testing.T) {
	t.Parallel()
	e, at := cameraSite(t)
	a := e.raw()
	for _, c := range []struct {
		command string
		args    map[string]any
		want    string
	}{
		{"send_webrtc_provider_command", map[string]any{"command_name": "ProvideOffer", "payload": map[string]any{"webRtcSessionId": nil, "sdp": testOffer, "streamUsage": 3, "videoStreams": []int{}}}, "videoStreams takes 1 to 16 entries"},
		{"send_webrtc_provider_command", map[string]any{"command_name": "ProvideOffer", "payload": map[string]any{"webRtcSessionId": nil, "sdp": testOffer, "ice_transport_policy": strings.Repeat("x", 17)}}, "iceTransportPolicy must be 1 to 16 characters"},
		{"camera_provide_ice_candidates", map[string]any{"webrtc_session_id": 1, "ice_candidates": []map[string]any{{"candidate": "c", "sdpMid": "", "sdpMLineIndex": 0}}}, "iceCandidates[0].sdpMid must be at least 1 characters"},
		{"camera_provide_ice_candidates", map[string]any{"webrtc_session_id": 1, "ice_candidates": []any{}}, "iceCandidates takes 1 or more entries"},
		{"send_webrtc_provider_command", map[string]any{"command_name": "ProvideOffer", "payload": map[string]any{"webRtcSessionId": nil, "sdp": testOffer, "metadataEnabled": "yes"}}, "metadataEnabled must be a boolean"},
		{"send_webrtc_provider_command", map[string]any{"command_name": "EndSession", "payload": map[string]any{}}, "command_name must be one of ProvideOffer, SolicitOffer, ProvideAnswer, ProvideIceCandidates"},
	} {
		f := a.call(c.command, at(c.args))
		if f.ErrorCode == nil || *f.ErrorCode != int(protocol.InvalidArguments) || f.Details != c.want {
			t.Errorf("%s %v: %v %q, want 8 %q", c.command, c.args, f.ErrorCode, f.Details, c.want)
		}
	}
}
