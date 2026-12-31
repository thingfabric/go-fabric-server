// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/commissioner"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-fabric-server/internal/sealfile"
	"thingfabric.dev/go-fabric-server/protocol"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// stringLeaves appends every string in v, a decodeAny value.
func stringLeaves(v any, out []string) []string {
	switch x := v.(type) {
	case string:
		out = append(out, x)
	case map[string]any:
		for k, e := range x {
			out = append(out, k)
			out = stringLeaves(e, out)
		}
	case []any:
		for _, e := range x {
			out = stringLeaves(e, out)
		}
	}
	return out
}

// sameSecret reports whether s, as a client may spell it, is the secret
// value want: the string itself, or for octets any base64 spelling of the
// same bytes.
func sameSecret(meta schema.Meta, want json.RawMessage, s string) bool {
	var w string
	if json.Unmarshal(want, &w) != nil {
		return false
	}
	if meta != schema.MetaBytes {
		return s == w
	}
	wb, err := base64.StdEncoding.DecodeString(w)
	if err != nil {
		return s == w
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && bytes.Equal(b, wb) {
			return true
		}
	}
	return false
}

// FuzzLoggedArgs: the Debug argument log of device_command never shows a
// value the encoder sends in a field the model marks secret. The oracle
// is the encoder itself: the args are decoded as cmdDeviceCommand decodes
// them, the payload encoded by encodeCommand and rendered back by name;
// a secret field's value found in the log is a leak — unless the client
// stated the same value twice, once in a member that is not secret.
func FuzzLoggedArgs(f *testing.F) {
	for _, s := range []string{
		`{"node_id":1,"endpoint_id":0,"cluster_id":49,"command_name":"AddOrUpdateWiFiNetwork","payload":{"ssid":"aG9tZQ==","credentials":"c2VjcmV0c2VjcmV0","breadcrumb":1}}`,
		`{"cluster_id":49,"command_name":"AddOrUpdateWiFiNetwork","Payload":{"Ssid":"aG9tZQ==","1":"c2VjcmV0c2VjcmV0"}}`,
		`{"cluster_id":49,"command_name":"AddOrUpdateThreadNetwork","payload":{"operationalDataset":"c2VjcmV0c2VjcmV0"}}`,
		`{"cluster_id":257,"command_name":"LockDoor","payload":{"pinCode":"MTIzNDU2"}}`,
		`{"cluster_id":257,"command_name":"LockDoor","payload":{"PINCODE":"MTIzNDU2"},"payload":null}`,
		`{"cluster_id":49,"command_name":"AddOrUpdateWiFiNetwork","payload":{"ssid":"aG9tZQ==","credentials":"c2VjcmV0c2VjcmV0"},"node_id":"c2VjcmV0c2VjcmV0"}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if !json.Valid(raw) || len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '{' {
			return
		}
		out, ok := loggedArgs("device_command", raw)
		if !ok {
			t.Fatal("device_command logs no args")
		}
		var a struct {
			ClusterID   *uint32         `json:"cluster_id"`
			CommandName *string         `json:"command_name"`
			Payload     json.RawMessage `json:"payload"`
		}
		if protocol.DecodeArgs("device_command", raw, &a) != nil || a.ClusterID == nil || a.CommandName == nil {
			return
		}
		cmd := schema.ClusterByID(*a.ClusterID).CommandByName(*a.CommandName)
		if cmd == nil {
			return
		}
		enc, err := encodeCommand(matter16, datatype.ClusterID(*a.ClusterID), datatype.CommandID(cmd.ID), a.Payload)
		if err != nil {
			return
		}
		v, err := client.ValueOf(enc)
		if err != nil {
			return
		}
		rendered, err := client.DecodeJSON(client.CommandField(matter16, datatype.ClusterID(*a.ClusterID), datatype.CommandID(cmd.ID)), v, client.NameBased)
		if err != nil {
			return
		}
		var sent map[string]json.RawMessage
		if json.Unmarshal(rendered, &sent) != nil {
			return
		}
		logged := stringLeaves(decodeAny(mustJSON(t, out)), nil)
		stated := stringLeaves(decodeAny(raw), nil)
		for i := range cmd.Fields {
			fd := &cmd.Fields[i]
			want, ok := sent[fd.Property]
			if !fd.Secret || !ok || string(want) == "null" || string(want) == `""` {
				continue
			}
			n := 0
			for _, s := range stated {
				if sameSecret(fd.Type.Meta, want, s) {
					n++
				}
			}
			if n != 1 {
				continue // stated twice or more: the other spelling may be a non-secret member
			}
			for _, s := range logged {
				if sameSecret(fd.Type.Meta, want, s) {
					t.Fatalf("%s: the secret %s %s is in the log: %s", raw, fd.Name, want, mustJSON(t, out))
				}
			}
		}
	})
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// FuzzOpenSettings: server.json of any content opens or is refused
// without a panic; a store it opens has a fabric label that is not empty
// and within commissioner.MaxLabelLength bytes, and a label it cut was
// saved back, so the next start reads the same.
func FuzzOpenSettings(f *testing.F) {
	for _, s := range []string{
		`{"fabric_label":"Home","wifi":[{"id":"default","ssid":"x","credentials":"y"}],"thread":[{"id":"t","dataset":"0e08"}]}`,
		`{"fabric_label":"` + strings.Repeat("ä", 20) + `"}`,
		`{"fabric_label":""}`, `{"fabric_label":null,"wifi":null}`, `{"fabric_label":"\udc00\udc00"}`,
		`[]`, `null`, `{`, ``,
	} {
		f.Add([]byte(s))
	}
	dir := f.TempDir() // one directory per worker, the file rewritten per input
	f.Fuzz(func(t *testing.T, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, "server.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := openSettings(dir, slog.New(slog.DiscardHandler), sealfile.Keys{})
		if err != nil {
			return
		}
		label := s.data.FabricLabel
		if label == "" || len(label) > commissioner.MaxLabelLength || !utf8.ValidString(label) && utf8.ValidString(string(b)) {
			t.Fatalf("%s: label %q", b, label)
		}
		again, err := openSettings(dir, slog.New(slog.DiscardHandler), sealfile.Keys{})
		if err != nil || again.data.FabricLabel != label {
			t.Fatalf("%s: reopened as %v, %v", b, again, err)
		}
	})
}

// FuzzCameraArgs: the strict camera argument decoder takes any args
// without a panic, and every number it reads is integral and within the
// bound its reader names.
func FuzzCameraArgs(f *testing.F) {
	for _, s := range []string{
		`{"node_id":1,"endpoint_id":1,"stream_usage":3,"sdp":"v=0","video":{"codecs":["H264"],"min_resolution":{"width":640,"height":480},"max_frame_rate":30},"audio":{"channel_count":1,"sample_rate":48000},"ice_servers":[{"urls":"stun:x","caid":1},{"urls":["turn:y"],"username":"u","credential":"c"}],"ice_transport_policy":"all","metadata_enabled":false,"allow_eviction":true,"talkback":false,"client_session_key":"k"}`,
		`{"node_id":"18446744073709551615","endpoint_id":65534.0,"video":{"max_bit_rate":4294967295}}`,
		`{"node_id":1,"endpoint_id":1e400}`, `{"node_id":1,"endpoint_id":-0}`, `{"node_id":1,"node_id":2}`,
		`{"node_id":1,"endpoint_id":1,"webrtc_session_id":65535,"ice_candidates":[{"candidate":"c","sdpMid":null,"sdpMLineIndex":0}]}`,
		`null`, `[]`, `{"x":1}`,
	} {
		f.Add([]byte(s))
	}
	keys := append(append([]string{}, startStreamKeys...), "webrtc_session_id", "ice_candidates", "stream_id", "kind")
	f.Fuzz(func(t *testing.T, raw []byte) {
		a, perr := decodeCameraArgs("camera_start_stream", raw, keys...)
		if perr != nil {
			return
		}
		_, _, _ = a.target()
		_, _ = a.startRequest(matter16)
		_, _ = a.sessionRef()
		_, _ = a.clientSessionKey()
		_, _ = a.iceCandidates(matter16)
		for _, k := range []string{"endpoint_id", "stream_id", "webrtc_session_id", "stream_usage"} {
			for _, bound := range []uint64{0xFF, 0xFFFE, 0xFFFF, 0xFFFF_FFFF} {
				v, ok := uintOfJSON(a.raw(k), bound)
				if ok && v > bound {
					t.Fatalf("%s: %s read as %d above %d", raw, k, v, bound)
				}
			}
		}
	})
}

// FuzzImportTestNode: import_test_node takes any dump without a panic;
// every node it imports gets an id of the test range, and the topology's
// images of the imported nodes build.
func FuzzImportTestNode(f *testing.F) {
	for _, s := range []string{
		`{"data":{"node":{"node_id":5,"available":true,"is_bridge":false,"attributes":{"0/49/65532":2,"0/49/1":[{"0":"AAE=","1":true}],"0/53/7":[{"0":"1","1":2,"2":3,"3":-60,"4":-70,"6":true}]}}}}`,
		`{"data":{"server":{"nodes":{"b":{"attributes":{}},"a":{"attributes":null}}}}}`,
		`{"data":{"nodes":[{"attributes":{"0/40/5":"x"},"endpoint_parents":null}]}}`,
		`{"data":{"nodes":[1]}}`, `{"data":{}}`, `{}`, `x`,
	} {
		f.Add(s)
	}
	// One server for every input (a New per input ran at about 25
	// inputs a second); each input starts without test nodes.
	s, err := New(Options{MatterVersion: surface.Matter16})
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, dump string) {
		s.mu.Lock()
		clear(s.testNodes)
		s.mu.Unlock()
		args, err := json.Marshal(map[string]string{"dump": dump})
		if err != nil {
			return
		}
		if _, perr := cmdImportTestNode(context.Background(), s, &call{req: protocol.Request{Command: "import_test_node", Args: args}}); perr != nil {
			return
		}
		s.mu.Lock()
		for id := range s.testNodes {
			if !isTestNodeID(id) {
				t.Fatalf("%s: node id %d outside the test range", dump, id)
			}
		}
		s.mu.Unlock()
		if got := (testNodeSource{s}).Images(); len(got) != len(s.testNodes) {
			t.Fatalf("%d images of %d nodes", len(got), len(s.testNodes))
		}
	})
}
