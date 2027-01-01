// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/cluster/spec"
	wpdef "thingfabric.dev/go-fabric/cluster/spec/webrtctransportprovider"

	"thingfabric.dev/go-fabric-server/protocol"
)

// The cases of matterjs-server's
// packages/ws-controller/test/WebRtcProviderArgumentsTest.ts at 8e5c5ea4 that
// hold the JSON form of a provider command — the 17 go-fabric's testparity
// register leaves to this server
// (script/testparity/matterjsserver_register.json at go-fabric v0.37.0,
// "host-server") — ported by meaning from go-fabric v0.36.1
// controller/camera/provider_arguments_parity_matterjsserver_test.go and
// ice_candidates_parity_matterjsserver_test.go, whose converter
// provider_payload.go now is. A payload is the JSON text a client sends, and
// the fields are the generated request it converts into, before go-fabric
// fills the originating endpoint. The model's own checks (a string's or a
// list's bounds, a number past its field's constraint) are go-fabric's, held
// by TestCameraProviderModelRefusals on the site.

// documentedIceServers are ice_servers as docs/websockets_api.md writes them,
// one with a single URL; clusterIceServers are the same servers as
// ICEServerStruct
// (packages/ws-controller/test/WebRtcProviderArgumentsTest.ts:15-25 at
// 8e5c5ea4).
const documentedIceServers = `[{"urls":"stun:stun.example:3478"},{"urls":["turn:turn.example:3478","turns:turn.example:5349"],"username":"u","credential":"p","caid":7}]`

var clusterIceServers = []wpdef.ICEServerStruct{
	{Urls: []string{"stun:stun.example:3478"}},
	{Urls: []string{"turn:turn.example:3478", "turns:turn.example:5349"}, Username: ptr("u"), Credential: ptr("p"), Caid: ptr(uint16(7))},
}

// convertProvider converts payload, failing the test on a refusal.
func convertProvider(t *testing.T, name, payload string) any {
	t.Helper()
	req, perr := providerRequest(matter16, name, json.RawMessage(payload), "")
	if perr != nil {
		t.Fatalf("%s %s: %s", name, payload, perr.Details)
	}
	return req
}

// providerRefusal is the text providerRequest refuses payload with, as
// error 8.
func providerRefusal(t *testing.T, name, payload string) string {
	t.Helper()
	_, perr := providerRequest(matter16, name, json.RawMessage(payload), "")
	if perr == nil || perr.ErrorCode != protocol.InvalidArguments {
		t.Fatalf("%s %s: %v, want error 8", name, payload, perr)
	}
	return perr.Details
}

// TestProviderPayloadParityMatterjsServer is describe("one boundary for both
// routes") and describe("toProviderCommandFields")
// (packages/ws-controller/test/WebRtcProviderArgumentsTest.ts:43-96, :209-462
// at 8e5c5ea4), the cases of the JSON form.
func TestProviderPayloadParityMatterjsServer(t *testing.T) {
	t.Run("puts the documented ice_servers on the provider command from either route", func(t *testing.T) {
		start := &cameraArgs{command: "camera_start_stream", fields: map[string]json.RawMessage{"ice_servers": json.RawMessage(documentedIceServers)}}
		managed, perr := start.iceServers(matter16)
		if perr != nil {
			t.Fatal(perr.Details)
		}
		raw := convertProvider(t, cmdProvideOffer, `{"webRtcSessionId":null,"sdp":"v=0","stream_usage":3,"ice_servers":`+documentedIceServers+`,"ice_transport_policy":"relay"}`).(wpdef.ProvideOfferRequest)
		if !reflect.DeepEqual(managed, clusterIceServers) {
			t.Errorf("managed = %+v, want %+v", managed, clusterIceServers)
		}
		if raw.IceServers == nil || !reflect.DeepEqual(*raw.IceServers, clusterIceServers) {
			t.Errorf("raw iceServers = %+v, want %+v", raw.IceServers, clusterIceServers)
		}
		if raw.IceTransportPolicy == nil || *raw.IceTransportPolicy != "relay" {
			t.Errorf("raw iceTransportPolicy = %v, want relay", raw.IceTransportPolicy)
		}
		// One converter: a malformed entry is refused alike.
		entry := `[{"urls":"stun:a.example","turnServer":true}]`
		start.fields["ice_servers"] = json.RawMessage(entry)
		_, perr = start.iceServers(matter16)
		if perr == nil {
			t.Fatal("the managed route took an unknown ICE server key")
		}
		if got := providerRefusal(t, cmdProvideOffer, `{"webRtcSessionId":null,"sdp":"v=0","ice_servers":`+entry+`}`); got != perr.Details {
			t.Errorf("raw refusal %q, managed %q", got, perr.Details)
		}
	})
	t.Run("accepts every field the command states, and no other", func(t *testing.T) {
		expected := map[string][]string{
			cmdProvideOffer:         {"webRtcSessionId", "sdp", "streamUsage", "videoStreamId", "audioStreamId", "iceServers", "iceTransportPolicy", "metadataEnabled", "videoStreams", "audioStreams"},
			cmdSolicitOffer:         {"streamUsage", "videoStreamId", "audioStreamId", "iceServers", "iceTransportPolicy", "metadataEnabled", "videoStreams", "audioStreams"},
			cmdProvideAnswer:        {"webRtcSessionId", "sdp"},
			cmdProvideIceCandidates: {"webRtcSessionId", "iceCandidates"},
		}
		for _, r := range providerRequestTypes {
			msg := providerRefusal(t, r.name, `{"notAField":1}`)
			accepted := strings.Split(msg[strings.Index(msg, "Accepted: ")+len("Accepted: "):], ", ")
			if !slices.Equal(accepted, expected[r.name]) {
				t.Errorf("%s accepts %q, want %q", r.name, accepted, expected[r.name])
			}
			// The generated model has the same fields as the list above.
			var model []string
			for i := range providerModels[matter16].requestFields(r.name) {
				if p := propertyName(&providerModels[matter16].requestFields(r.name)[i]); p != "originatingEndpointId" {
					model = append(model, p)
				}
			}
			if !slices.Equal(accepted, model) {
				t.Errorf("%s accepts %q, the model states %q", r.name, accepted, model)
			}
		}
	})
	// The spelling of camera_start_stream's result.
	t.Run("resolves this API's own snake spelling of a field to it", func(t *testing.T) {
		got := convertProvider(t, cmdProvideIceCandidates, `{"webrtc_session_id":12,"ice_candidates":[{"candidate":"candidate:1","sdpMid":"0","sdpMLineIndex":0}]}`).(wpdef.ProvideIceCandidatesRequest)
		if got.WebRtcSessionId != 12 {
			t.Errorf("webRtcSessionId = %d, want 12", got.WebRtcSessionId)
		}
	})
	t.Run("refuses originatingEndpointId on a command that states no such field", func(t *testing.T) {
		msg := providerRefusal(t, cmdProvideIceCandidates, `{"webRtcSessionId":1,"ice_candidates":[{"candidate":"candidate:1","sdpMid":"0","sdpMLineIndex":0}],"originatingEndpointId":99}`)
		if !regexp.MustCompile(`^unknown ProvideIceCandidates payload key: originatingEndpointId\.`).MatchString(msg) {
			t.Errorf("refusal %q", msg)
		}
	})
	refusals := []struct {
		name    string
		command string
		payload string
		want    string
		pattern bool
	}{
		{"refuses an unknown key inside an ice_candidates entry", cmdProvideIceCandidates, `{"webRtcSessionId":1,"ice_candidates":[{"candidate":"candidate:1","sdpMid":"0","sdpMLineIndex":0,"priority":5}]}`, `^unknown ice_candidates\[0\] key: priority\.`, true},
		{"requires the members ICECandidateStruct states as mandatory", cmdProvideIceCandidates, `{"webRtcSessionId":1,"ice_candidates":[{"candidate":"candidate:1"}]}`, "ice_candidates[0] requires sdpMid", false},
		{"bounds an ice_candidates entry's members by the struct's own definition", cmdProvideIceCandidates, `{"webRtcSessionId":1,"ice_candidates":[{"candidate":"candidate:1","sdpMid":"0","sdpMLineIndex":65536}]}`, "ice_candidates[0].sdpMLineIndex must be an integer between 0 and 65535", false},
		{"refuses a payload that is not an object", cmdProvideOffer, ``, "ProvideOffer payload must be an object", false},
		{"refuses a key that names an Object prototype member", cmdProvideOffer, `{"webRtcSessionId":null,"sdp":"v=0","toString":1}`, `^unknown ProvideOffer payload key: toString\.`, true},
		{"refuses two spellings of the same field", cmdProvideOffer, `{"webRtcSessionId":null,"sdp":"v=0","ice_servers":[{"urls":"stun:a.example"}],"iceServers":[{"urls":"stun:b.example"}]}`, "ProvideOffer payload states iceServers twice, last as iceServers", false},
		{"refuses null for a mandatory field that is not nullable", cmdSolicitOffer, `{"streamUsage":null}`, "streamUsage must not be null", false},
		{"refuses a value whose type the field does not take", cmdProvideOffer, `{"webRtcSessionId":null,"sdp":"v=0","metadataEnabled":"yes"}`, "metadataEnabled must be a boolean", false},
		{"names the key the client sent in the refusal", cmdProvideOffer, `{"webRtcSessionId":null,"sdp":"v=0","ice_servers":[{"urls":5}]}`, "ice_servers[0].urls[0] must be a string of 1 to 2000 characters", false},
	}
	for _, c := range refusals {
		t.Run(c.name, func(t *testing.T) {
			msg := providerRefusal(t, c.command, c.payload)
			if c.pattern && !regexp.MustCompile(c.want).MatchString(msg) || !c.pattern && msg != c.want {
				t.Errorf("refusal %q, want %q", msg, c.want)
			}
		})
	}
	t.Run("resolves the Python Matter Server spelling to the field it names", func(t *testing.T) {
		got := convertProvider(t, cmdProvideOffer, `{"WebRTCSessionID":12,"SDP":"v=0"}`)
		want := wpdef.ProvideOfferRequest{WebRtcSessionId: spec.ValueOf[uint16](12), Sdp: "v=0"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("request = %+v, want %+v", got, want)
		}
	})
	// An unset null counts as a spelling too.
	t.Run("refuses two spellings of the same field whichever came first", func(t *testing.T) {
		for _, pair := range []string{`"metadataEnabled":null,"metadata_enabled":true`, `"metadata_enabled":true,"metadataEnabled":null`} {
			msg := providerRefusal(t, cmdProvideOffer, `{"webRtcSessionId":null,"sdp":"v=0",`+pair+`}`)
			if !strings.HasPrefix(msg, "ProvideOffer payload states metadataEnabled twice") {
				t.Errorf("%s: refusal %q", pair, msg)
			}
		}
	})
	t.Run("requires the fields the command states as mandatory", func(t *testing.T) {
		if msg := providerRefusal(t, cmdProvideOffer, `{"sdp":"v=0"}`); msg != "ProvideOffer payload requires webRtcSessionId" {
			t.Errorf("refusal %q", msg)
		}
		if msg := providerRefusal(t, cmdSolicitOffer, `{}`); msg != "SolicitOffer payload requires streamUsage" {
			t.Errorf("refusal %q", msg)
		}
	})
	t.Run("keeps null for a nullable field and drops it for an optional one", func(t *testing.T) {
		got := convertProvider(t, cmdProvideOffer, `{"webRtcSessionId":null,"sdp":"v=0","metadataEnabled":null}`)
		want := wpdef.ProvideOfferRequest{WebRtcSessionId: spec.NullOf[uint16](), Sdp: "v=0"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("request = %+v, want %+v", got, want)
		}
	})
	// Beyond the 17: a stated originatingEndpointId is dropped where the
	// command has the field (go-fabric states the requestor's), and a
	// number or string of the wrong JSON type is refused here in the
	// wording the model's bounds give it.
	t.Run("drops a client-supplied originatingEndpointId", func(t *testing.T) {
		got := convertProvider(t, cmdSolicitOffer, `{"streamUsage":3,"originatingEndpointId":99}`)
		if want := (wpdef.SolicitOfferRequest{StreamUsage: 3}); !reflect.DeepEqual(got, want) {
			t.Errorf("request = %+v, want %+v", got, want)
		}
	})
	t.Run("refuses a JSON value the field's Go type cannot hold", func(t *testing.T) {
		for payload, want := range map[string]string{
			`{"webRtcSessionId":65536,"sdp":"v=0"}`:                                             "webRtcSessionId must be an integer between 0 and 65535",
			`{"webRtcSessionId":1.5,"sdp":"v=0"}`:                                               "webRtcSessionId must be an integer between 0 and 65535",
			`{"webRtcSessionId":-1,"sdp":"v=0"}`:                                                "webRtcSessionId must be an integer between 0 and 65535",
			`{"webRtcSessionId":null,"sdp":"v=0","videoStreams":[65536]}`:                       "videoStreams[0] must be an integer between 0 and 65535",
			`{"webRtcSessionId":null,"sdp":"v=0","videoStreams":1}`:                             "videoStreams must be an array of 1 to 16 entries",
			`{"webRtcSessionId":null,"sdp":5}`:                                                  "sdp must be a string",
			`{"webRtcSessionId":null,"sdp":"v=0","iceTransportPolicy":true}`:                    "iceTransportPolicy must be a string of 1 to 16 characters",
			`{"webRtcSessionId":null,"sdp":"v=0","ice_servers":[{"urls":"stun:a","caid":"x"}]}`: "ice_servers[0].caid must be an integer between 0 and 65534",
		} {
			if got := providerRefusal(t, cmdProvideOffer, payload); got != want {
				t.Errorf("%s: refusal %q, want %q", payload, got, want)
			}
		}
	})
	t.Run("leaves a value of the right JSON type to the model", func(t *testing.T) {
		// Past its field's bounds, but go-fabric's to refuse.
		got := convertProvider(t, cmdProvideOffer, `{"webRtcSessionId":null,"sdp":"v=0","videoStreams":[],"iceTransportPolicy":"`+strings.Repeat("x", 17)+`"}`).(wpdef.ProvideOfferRequest)
		if got.VideoStreams == nil || len(*got.VideoStreams) != 0 || got.IceTransportPolicy == nil || len(*got.IceTransportPolicy) != 17 {
			t.Errorf("request = %+v", got)
		}
	})
	t.Run("refuses a command name the route does not send", func(t *testing.T) {
		if msg := providerRefusal(t, "EndSession", `{}`); msg != "command_name must be one of ProvideOffer, SolicitOffer, ProvideAnswer, ProvideIceCandidates" {
			t.Errorf("refusal %q", msg)
		}
	})
}

// TestICECandidatesParityMatterjsServer ports the ice_candidates cases of
// packages/ws-controller/test/WebRtcProviderArgumentsTest.ts:262-323 at
// 8e5c5ea4 onto iceCandidatesOf, the converter camera_provide_ice_candidates
// runs on its list
// (packages/ws-controller/src/camera/cameraCommands.ts:342-366): the JSON form
// here, the bounds of the model (an sdpMid below its floor, the empty list)
// go-fabric's.
func TestICECandidatesParityMatterjsServer(t *testing.T) {
	t.Parallel()
	accepted := []struct {
		name, json string
		want       []wpdef.ICECandidateStruct
	}{
		{
			"a candidate object in the list", `[{"candidate":"candidate:1","sdpMid":"0","sdpMLineIndex":0}]`,
			[]wpdef.ICECandidateStruct{{Candidate: "candidate:1", SdpMid: spec.ValueOf("0"), SdpmLineIndex: spec.ValueOf[uint16](0)}},
		},
		{
			"the list, keys spelled as the client spells them", `[{"candidate":"candidate:1","sdp_mid":"0","sdp_m_line_index":null},{"Candidate":"candidate:2","SDPMid":null,"sdpMLineIndex":1}]`,
			[]wpdef.ICECandidateStruct{
				{Candidate: "candidate:1", SdpMid: spec.ValueOf("0"), SdpmLineIndex: spec.Nullable[uint16]{Null: true}},
				{Candidate: "candidate:2", SdpMid: spec.Nullable[string]{Null: true}, SdpmLineIndex: spec.ValueOf[uint16](1)},
			},
		},
		{
			"an empty candidate string", `[{"candidate":"","sdpMid":"0","sdpMLineIndex":0}]`,
			[]wpdef.ICECandidateStruct{{Candidate: "", SdpMid: spec.ValueOf("0"), SdpmLineIndex: spec.ValueOf[uint16](0)}},
		},
		// The model's to refuse (go-fabric: "iceCandidates[0].sdpMid must
		// be at least 1 characters", "iceCandidates takes 1 or more
		// entries").
		{
			"a string below its floor", `[{"candidate":"candidate:1","sdpMid":"","sdpMLineIndex":0}]`,
			[]wpdef.ICECandidateStruct{{Candidate: "candidate:1", SdpMid: spec.ValueOf(""), SdpmLineIndex: spec.ValueOf[uint16](0)}},
		},
		{"the empty list", `[]`, []wpdef.ICECandidateStruct{}},
	}
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, perr := iceCandidatesOf(matter16, json.RawMessage(tc.json))
			if perr != nil {
				t.Fatal(perr.Details)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("iceCandidatesOf(matter16, %s) = %+v, want %+v", tc.json, got, tc.want)
			}
		})
	}
	refused := []struct {
		name, json, want string
	}{
		{"a wrong key", `[{"candidate":"candidate:1","sdpMid":"0","sdpMLineIndex":0,"priority":5}]`, `^unknown ice_candidates\[0\] key: priority\.`},
		{"a missing mandatory member", `[{"candidate":"candidate:1"}]`, `^ice_candidates\[0\] requires sdpMid$`},
		{"a member past its bounds", `[{"candidate":"candidate:1","sdpMid":"0","sdpMLineIndex":65536}]`, `^ice_candidates\[0\]\.sdpMLineIndex must be an integer between 0 and 65535$`},
		{"a candidate object, not a list", `{"candidate":"candidate:1","sdpMid":"0"}`, `^ice_candidates must be an array of 1 or more entries$`},
		{"null", `null`, `^ice_candidates must be an array of 1 or more entries$`},
		{"absent", ``, `^ice_candidates must be an array of 1 or more entries$`},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, perr := iceCandidatesOf(matter16, json.RawMessage(tc.json))
			if perr == nil {
				t.Fatalf("iceCandidatesOf(matter16, %s) = %+v, want refused", tc.json, got)
			}
			if perr.ErrorCode != protocol.InvalidArguments || !regexp.MustCompile(tc.want).MatchString(perr.Details) {
				t.Errorf("refusal %d %q, want 8 %s", perr.ErrorCode, perr.Details, tc.want)
			}
		})
	}
}
