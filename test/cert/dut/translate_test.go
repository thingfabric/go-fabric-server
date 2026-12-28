// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"thingfabric.dev/go-fabric/bdx"
	"thingfabric.dev/go-fabric/icd/checkin"
)

// peer is the exchange the lines of these tests are of, in both forms.
const (
	peer     = " fabric_index=1 node_id=13806689651384705305 session_id=4087 exchange_id=48145"
	peerForm = "@1:bf9b371642d8e119•ff7⇵bc11"
)

// TestTranslate: a line of go-fabric's log, and what the suite reads after it.
func TestTranslate(t *testing.T) {
	ota := "ProtocolService Invoke %s ota-provider.otaSoftwareUpdateProvider."
	in, out := strings.Replace(ota, "%s", "«", 1), strings.Replace(ota, "%s", "»", 1)
	token := "c468bb40" + strings.Repeat("0", 56)
	mark := derivedMark + "the update token above is its fingerprint, filled up with zeros"
	for name, c := range map[string]struct {
		line string
		want []string
	}{
		"another line":  {"msg=fabricserver.listening listen=127.0.0.1:1", nil},
		"no log line":   {"panic: runtime error", nil},
		"discriminator": {`msg=matter.controller.discovery.initiating discovery="discovery of node with discriminator 1450" discriminator=1450`, []string{"Initiating discovery of node with discriminator 1450"}},
		"short one":     {"msg=matter.controller.discovery.initiating short_discriminator=14", nil},
		"revocation":    {`msg=fabricserver.trust.revocation_sets dir="/a b" files=1 entries=3 skipped=0`, []string{"Loaded revocation sets from /a b: 1 files, 3 entries"}},
		"attestation":   {"msg=fabricserver.attestation.finding check=CertificationTypeTest", []string{"attestation finding CertificationTypeTest"}},
		"camera":        {"msg=controller.serve.endpoints endpoints=3 camera_endpoint=1 ota_endpoint=2", []string{"camera-controller ready endpoint#: 1"}},
		"no camera":     {"msg=controller.serve.endpoints endpoints=2 ota_endpoint=2", nil},
		"fabric":        {"msg=controller.fabric.ready fabric_index=1 fabric_id=79 node_id=54", []string{"Installing operational certificate nodeId: 54 fabricId: 79"}},
		"group": {
			"msg=matter.groups.invoke group_id=1 address=ff35:40:fd::1 port=5540 fabric_index=1 fabric_id=16 session_id=8115 exchange_id=8090 cluster=Groups command=0x00",
			[]string{"ClientInteraction Invoke » •group#1fb3⇵1f9a group: 1 dest: [ff35:40:fd::1]:5540 *.groups.addGroup"},
		},
		"group, no such cluster": {
			"msg=matter.groups.invoke group_id=1 address=ff05::fa port=5540 session_id=1 exchange_id=2 cluster=Nope command=0",
			[]string{"ClientInteraction Invoke » •group#1⇵2 group: 1 dest: [ff05::fa]:5540 *.unknown.unknown"},
		},
		"group, no such command": {
			"msg=matter.groups.invoke group_id=1 address=ff05::fa port=5540 session_id=1 exchange_id=2 cluster=OnOff command=0xfe",
			[]string{"ClientInteraction Invoke » •group#1⇵2 group: 1 dest: [ff05::fa]:5540 *.onOff.unknown"},
		},
		"requestor session": {
			"msg=camera.requestor.session_added endpoint=1 webrtc_session_id=4 fabric_index=1 node_id=15 peer_endpoint=3",
			[]string{"WebRtcTransportRequestorServer session upserted webRtcSessionId=4 fabricIndex=1 peerNodeId=15 peerEndpointId=3 requestorEndpointId=1"},
		},
		"requestor session gone": {
			"msg=camera.requestor.session_removed endpoint=1 webrtc_session_id=4 fabric_index=1 node_id=15 peer_endpoint=3",
			[]string{"WebRtcTransportRequestorServer session removed webRtcSessionId=4 fabricIndex=1 peerNodeId=15 peerEndpointId=3 requestorEndpointId=1"},
		},
		"requestor refused": {
			"msg=camera.requestor.refused kind=iceCandidates webrtc_session_id=1 fabric_index=1 node_id=45 endpoint=1",
			[]string{"WebRtcTransportRequestorServer session refused signal=iceCandidates webRtcSessionId=1 fabricIndex=1 peerNodeId=45 requestorEndpointId=1"},
		},
		"served invoke": {
			"msg=matter.controller.interaction.server.invoke endpoint=2 cluster=41 command=0" + peer,
			[]string{"InteractionServer Invoke « " + peerForm + " invokes: 2.otaSoftwareUpdateProvider.queryImage"},
		},
		"served invoke, success": {"msg=matter.controller.interaction.server.invoke_response endpoint=2 cluster=41 command=0 status=SUCCESS" + peer, nil},
		"served invoke refused": {
			"msg=matter.controller.interaction.server.invoke_response endpoint=1 cluster=1364 command=2 status=CONSTRAINT_ERROR" + peer,
			[]string{"Invoke error " + peerForm + " 1.webRtcTransportRequestor.iceCandidates: Status=ConstraintError"},
		},
		"query": {
			"msg=ota.provider.query_image message_id=255 vendor_id=65521 protocols=[0] metadata_bytes=4" + peer,
			[]string{in + "queryImage " + peerForm + "✉ff vendorId: 65521 protocolsSupported: [0] metadataForProvider: 4-bytes-unstated"},
		},
		"query, no message id": {
			"msg=ota.provider.query_image vendor_id=65521" + peer,
			[]string{in + "queryImage " + peerForm + "✉unstated vendorId: 65521"},
		},
		"query answered": {
			"msg=ota.provider.query_image_response message_id=255 status=0 delay=2m0s token_id=c468bb40 token_bytes=32" + peer,
			[]string{out + "queryImage " + peerForm + "✉ff status: 0 delayedActionTime: 120 updateToken: " + token, mark},
		},
		"query, no update": {
			"msg=ota.provider.query_image_response message_id=255 status=2" + peer,
			[]string{out + "queryImage " + peerForm + "✉ff status: 2"},
		},
		"apply": {
			"msg=ota.provider.apply_update_request message_id=255 token_id=c468bb40 token_bytes=32 sw_version=2" + peer,
			[]string{in + "applyUpdateRequest " + peerForm + "✉ff updateToken: " + token + " newVersion: 2", mark},
		},
		"apply answered": {
			"msg=ota.provider.apply_update_response message_id=255 action=0 delay=0s" + peer,
			[]string{out + "applyUpdateRequest " + peerForm + "✉ff action: 0 delayedActionTime: 0"},
		},
		"applied": {
			"msg=ota.provider.notify_update_applied message_id=255 token_id=c468bb40 token_bytes=32 sw_version=2" + peer,
			[]string{in + "notifyUpdateApplied " + peerForm + "✉ff updateToken: " + token + " softwareVersion: 2", mark},
		},
		"block": {
			"msg=bdx.message direction=sent type=BlockEof block_counter=64 bytes=127" + peer,
			[]string{"Message » for: BDX/BlockEof cnt: 64 len: 127 id: " + peerForm + "✉unstated"},
		},
		"block ack": {
			"msg=bdx.message direction=received type=BlockAckEof block_counter=64" + peer,
			[]string{"Message « for: BDX/BlockAckEof id: " + peerForm + "✉unstated"},
		},
		"init with metadata": {
			"msg=bdx.message direction=received type=ReceiveInit version=0 drive=receiver max_block_size=1024 file_designator=ota/x metadata_bytes=3" + peer,
			[]string{"Message « for: BDX/ReceiveInit id: " + peerForm + "✉unstated fields only: metadata=3 err=<nil>"},
		},
	} {
		got := translate(parseLine("time=2026-12-28T07:31:32.842Z level=DEBUG " + c.line))
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

// TestTranslateBDXPayload: the payload says what the line says, and is marked.
func TestTranslateBDXPayload(t *testing.T) {
	payload := func(line, form string) []byte {
		t.Helper()
		got := translate(parseLine(line + peer))
		// matter.js support/chip-testing/src/cert/matter-server-ota.ts:522, :536 at 3724f2949.
		m := regexp.MustCompile("^" + form + " id: " + peerForm + `✉\S+ .* payload: ([0-9a-f]+)$`).FindStringSubmatch(got[0])
		if m == nil || len(got) != 2 || !strings.HasPrefix(got[1], derivedMark) {
			t.Fatalf("%q", got)
		}
		raw, err := hex.DecodeString(m[1])
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	init, err := bdx.DecodeInit(payload("msg=bdx.message direction=received type=ReceiveInit version=0 drive=sender,receiver,async max_block_size=1024 start_offset=5 max_length=70000 file_designator=ota/x metadata_bytes=0", "Message « for: BDX/ReceiveInit"))
	if err != nil {
		t.Fatal(err)
	}
	if c := init.TransferControl; !c.SenderDrive || !c.ReceiverDrive || !c.AsynchronousTransfer || init.MaxBlockSize != 1024 ||
		*init.StartOffset != 5 || *init.MaxLength != 70000 || string(init.FileDesignator) != "ota/x" {
		t.Errorf("%+v", init)
	}
	accept, err := bdx.DecodeReceiveAccept(payload("msg=bdx.message direction=sent type=ReceiveAccept version=0 drive=receiver max_block_size=512 length=9 metadata_bytes=0", "Message » for: BDX/ReceiveAccept"))
	if err != nil {
		t.Fatal(err)
	}
	if !accept.TransferControl.ReceiverDrive || accept.MaxBlockSize != 512 || *accept.Length != 9 {
		t.Errorf("%+v", accept)
	}
}

func TestParseLine(t *testing.T) {
	a := parseLine(`time=1 msg="a \"b\" c" err="" n=0x10 last=1 last=2`)
	if a["msg"] != `a "b" c` || !a.has("err") || a.num("n") != 16 || a["last"] != "2" || a.opt("none") != nil {
		t.Errorf("%q", a)
	}
	for _, s := range []string{"", "   ", "no attribute", `k="unclosed`} {
		if a := parseLine(s); len(a) != 0 {
			t.Errorf("%q: %q", s, a)
		}
	}
}

// TestTranslatorWrite: the daemon's lines pass unchanged, however they are
// cut, each before its translation.
func TestTranslatorWrite(t *testing.T) {
	line := "msg=controller.fabric.ready fabric_id=79 node_id=54\n"
	var out bytes.Buffer
	tr := &translator{out: &out}
	for _, p := range []string{line[:10], line[10:] + "msg=x\nmsg=", "y\n"} {
		if n, err := io.WriteString(tr, p); n != len(p) || err != nil {
			t.Fatal(n, err)
		}
	}
	if want := line + "Installing operational certificate nodeId: 54 fabricId: 79\nmsg=x\nmsg=y\n"; out.String() != want {
		t.Errorf("%q, want %q", out.String(), want)
	}
	if _, err := io.WriteString(&translator{out: brokenWriter{}}, line); err == nil {
		t.Error("no error of a broken log")
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// icdStore is a database with the table go-fabric keeps a node's ICD keys in,
// and the function that sets the key of the node "peer1".
func icdStore(t *testing.T) (dir string, set func(key string, sealed bool)) {
	t.Helper()
	dir = t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "fabric-server.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE matter_client_entries (node_id TEXT, entry TEXT, field INTEGER, value BLOB, sealed INTEGER)`)
	return dir, func(key string, sealed bool) {
		exec(`DELETE FROM matter_client_entries`)
		exec(`INSERT INTO matter_client_entries VALUES ('peer1', 'icd.keys', 0, ?, ?)`, append([]byte{0x10, 16}, key...), sealed)
	}
}

const (
	key1 = "an ICD key, 16 b"
	key2 = "another key 16 b"
)

func TestTranslateICD(t *testing.T) {
	dir, set := icdStore(t)
	set(key1, false)
	var got []string
	tr := newICDTranslator(t.Context(), dir, func(l string) { got = append(got, l) })
	// handle is called here, not by the goroutine: a line's result is there
	// when the call returns.
	feed := func(line string) []string {
		got = nil
		tr.handle(t.Context(), parseLine(line))
		return got
	}
	const node = " node=peer1 node_id=15"
	feed("msg=matter.controller.interaction.invoke endpoint=0 cluster=70 command=0 fabric_index=1 node_id=15 session_id=2 exchange_id=3")
	want := func(what string, got []string, want ...string) {
		t.Helper()
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s:\n got %q\nwant %q", what, got, want)
		}
	}
	k1, k2 := hex.EncodeToString([]byte(key1)), hex.EncodeToString([]byte(key2))
	want("registered", feed("msg=matter.controller.client.icd_registered check_in_node_id=7 monitored_subject=8 client_type=0 counter_start=9"+node),
		"ClientInteraction Invoke » @1:f•2⇵3 0.icdManagement.registerClient with checkInNodeId: 7 monitoredSubject: 8 key: "+k1+" clientType: 0",
		"ClientInteraction Invoke « @1:f•2⇵3 0.icdManagement.registerClient icdCounter: 9")

	// The Check-In says the counter the line says, and is marked.
	accepted := feed("msg=icd.peer.checkin_accepted counter=11 active_mode_threshold=300 under_pending_key=false" + node)
	if len(accepted) != 3 || !strings.HasPrefix(accepted[1], derivedMark) || accepted[2] != "Session •unsecured#1 Session ended" {
		t.Fatalf("%q", accepted)
	}
	// matter.js support/chip-testing/src/cert/matter-server-icd-client.ts:39-40 at 3724f2949.
	m := regexp.MustCompile(`^Message « for: SC/IcdCheckInMessage id: •unsecured#1⇵\S+ .* payload: ([0-9a-f]+)$`).FindStringSubmatch(accepted[0])
	if m == nil {
		t.Fatalf("%q", accepted[0])
	}
	raw, err := hex.DecodeString(m[1])
	if err != nil {
		t.Fatal(err)
	}
	counter, threshold, err := checkin.DecodeICD([]byte(key1), raw)
	if err != nil || counter != 11 || threshold != 300 {
		t.Errorf("counter %d, threshold %d, %v", counter, threshold, err)
	}
	want("under a pending key", feed("msg=icd.peer.checkin_accepted counter=12 under_pending_key=true"+node), "dut: a Check-In under the pending key, not rendered")

	set(key2, false)
	want("refreshed", feed("msg=matter.controller.client.icd_key_refreshed check_in_node_id=7 monitored_subject=8 client_type=0 counter_start=13"+node),
		"ClientInteraction Invoke » @1:f•2⇵3 0.icdManagement.registerClient with checkInNodeId: 7 monitoredSubject: 8 key: "+k2+" verificationKey: "+k1+" clientType: 0",
		"ClientInteraction Invoke « @1:f•2⇵3 0.icdManagement.registerClient icdCounter: 13")

	want("replayed", feed("msg=icd.peer.replayed_checkin"+node), "FabricIcd Dropping replayed check-in from peer 15")
	want("unmatched", feed("msg=matter.controller.icd_checkin_unmatched"), "Ignoring ICD check-in matching no registered peer")
	if l := feed("msg=icd.peer.checkin_accepted counter=1 node_id=99"); len(l) != 1 || !strings.HasPrefix(l[0], "dut: Check-In: ") {
		t.Errorf("no key: %q", l)
	}
}

// TestICDKeyNotReadable: a key that is sealed, and a store that is not there,
// give no key.
func TestICDKeyNotReadable(t *testing.T) {
	dir, set := icdStore(t)
	set(key1, true)
	for name, dir := range map[string]string{"sealed": dir, "no store": t.TempDir()} {
		if k := newICDTranslator(t.Context(), dir, nil).stored(t.Context(), "peer1"); k != nil {
			t.Errorf("%s: %q", name, k)
		}
	}
}

// TestNewKeyGivesUp: a key that does not change is waited for no longer than
// the tries, and not after the context ended.
func TestNewKeyGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := &icdTranslator{store: filepath.Join(t.TempDir(), "none.db")}
		start := time.Now()
		if k := tr.newKey(t.Context(), "peer1", nil); k != nil || time.Since(start) != keyTries*keyPoll {
			t.Errorf("%q after %s", k, time.Since(start))
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if k := tr.newKey(ctx, "peer1", nil); k != nil {
			t.Errorf("%q", k)
		}
	})
}

// TestICDLinesOfTheDaemon: the lines come through the daemon's log, and one too
// many is said, not waited for.
func TestICDLinesOfTheDaemon(t *testing.T) {
	seen := make(chan struct{}, 1)
	tr := &translator{out: writerFunc(func(p []byte) (int, error) {
		if bytes.Contains(p, []byte("Ignoring ICD check-in")) {
			seen <- struct{}{}
		}
		return len(p), nil
	})}
	tr.startICD(t.Context(), t.TempDir())
	line := "msg=matter.controller.icd_checkin_unmatched exchange_id=1\n"
	if _, err := io.WriteString(tr, line+"msg=matter.controller.interaction.invoke cluster=6 command=0\n"); err != nil {
		t.Fatal(err)
	}
	<-seen

	full := &icdTranslator{lines: make(chan attrs)}
	var out bytes.Buffer
	if _, err := io.WriteString(&translator{out: &out, icd: full}, line); err != nil || !strings.Contains(out.String(), "not rendered") {
		t.Errorf("%q, %v", out.String(), err)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// TestAttrsBits: a number too large for its field is 0, not cut to its size.
func TestAttrsBits(t *testing.T) {
	a := parseLine("a=255 b=256 c=65536 d=4294967296 e=-1")
	if a.u8("a") != 255 || a.u8("b") != 0 || a.u16("c") != 0 || a.u32("d") != 0 || a.num("d") != 1<<32 || a.num("e") != 0 || a.u8("none") != 0 {
		t.Errorf("%d %d %d %d %d %d", a.u8("a"), a.u8("b"), a.u16("c"), a.u32("d"), a.num("d"), a.num("e"))
	}
}
