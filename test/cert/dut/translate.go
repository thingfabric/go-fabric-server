// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package main

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"thingfabric.dev/go-fabric/bdx"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// translator passes the daemon's log on and adds, after a line that states a
// fact the suite reads, that fact in the suite's form. It adds nothing the
// line does not state: a value the suite's form has and the line has not is
// "unstated".
//
// Three forms the suite reads need bytes go-fabric keeps out of its log. They
// are derived from what it states: a BDX Init or Accept and a Check-In are
// encoded again from their fields, an update token is its fingerprint, filled up
// with zeros to its length. After each a line [derivedMark] says so, and
// script/certline counts a case with one as derived, not as passed.
type translator struct {
	mu  sync.Mutex
	out io.Writer
	buf []byte
	icd *icdTranslator
}

func (t *translator) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	for {
		i := bytes.IndexByte(t.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := t.buf[:i+1]
		if _, err := t.out.Write(line); err != nil {
			return 0, err
		}
		a := parseLine(string(line[:i]))
		if t.icd != nil && !t.icd.add(a) {
			if _, err := io.WriteString(t.out, "dut: an ICD line came too fast, not rendered\n"); err != nil {
				return 0, err
			}
		}
		for _, l := range translate(a) {
			if _, err := io.WriteString(t.out, l+"\n"); err != nil {
				return 0, err
			}
		}
		t.buf = t.buf[i+1:]
	}
}

// attrs are the attributes of one line of slog's text handler. Of a key that
// is there twice the last one counts.
type attrs map[string]string

func parseLine(s string) attrs {
	a := attrs{}
	for s = strings.TrimLeft(s, " "); s != ""; s = strings.TrimLeft(s, " ") {
		k, rest, ok := strings.Cut(s, "=")
		if !ok || strings.ContainsAny(k, " \"") {
			return a
		}
		if strings.HasPrefix(rest, `"`) {
			q, err := strconv.QuotedPrefix(rest)
			if err != nil {
				return a
			}
			v, _ := strconv.Unquote(q)
			a[k], s = v, rest[len(q):]
			continue
		}
		a[k], s, _ = strings.Cut(rest, " ")
	}
	return a
}

func (a attrs) num(k string) uint64 { return a.bits(k, 64) }

// bits is the number k states when it fits in size bits; 0 for one that does
// not, as for one that is not stated.
func (a attrs) bits(k string, size int) uint64 {
	n, err := strconv.ParseUint(a[k], 0, size)
	if err != nil {
		return 0
	}
	return n
}

func (a attrs) u8(k string) uint8 { return uint8(a.bits(k, 8)) } //nolint:gosec // bits holds it to 8

func (a attrs) u16(k string) uint16 { return uint16(a.bits(k, 16)) } //nolint:gosec // bits holds it to 16

func (a attrs) u32(k string) uint32 { return uint32(a.bits(k, 32)) } //nolint:gosec // bits holds it to 32

func (a attrs) has(k string) bool { _, ok := a[k]; return ok }

func (a attrs) opt(k string) *uint64 {
	if !a.has(k) {
		return nil
	}
	n := a.num(k)
	return &n
}

// exchange is "@fabric:node•session⇵exchange".
func (a attrs) exchange() string {
	return fmt.Sprintf("@%x:%x•%x⇵%x", a.num("fabric_index"), a.num("node_id"), a.num("session_id"), a.num("exchange_id"))
}

func (a attrs) message() string {
	if !a.has("message_id") {
		return a.exchange() + "✉unstated"
	}
	return a.exchange() + fmt.Sprintf("✉%x", a.num("message_id"))
}

func lower(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

func (a attrs) token() string {
	id := a["token_id"]
	if n := int(a.u8("token_bytes")) * 2; len(id) < n { // a token has at most 32 bytes
		id += strings.Repeat("0", n-len(id))
	}
	return id
}

// fields renders "name: value" for each stated attribute, in order.
func (a attrs) fields(pairs ...string) string {
	var b strings.Builder
	for pair := range slices.Chunk(pairs, 2) {
		key, name := pair[0], pair[1]
		if !a.has(key) {
			continue
		}
		v := a[key]
		switch key {
		case "token_id":
			v = a.token()
		case "delay":
			d, _ := time.ParseDuration(v)
			v = strconv.Itoa(int(d / time.Second))
		case "metadata_bytes":
			v += "-bytes-unstated"
		}
		b.WriteString(" " + name + ": " + v)
	}
	return b.String()
}

func path(a attrs) (cluster, command string) {
	c := schema.ClusterByID(a.u32("cluster"))
	if a["cluster"] != "" && c == nil {
		c = schema.ClusterByName(a["cluster"])
	}
	if c == nil {
		return "unknown", "unknown"
	}
	cmd := c.Command(a.u32("command"))
	if cmd == nil {
		cmd = c.Response(a.u32("command"))
	}
	if cmd == nil {
		return lower(c.Name), "unknown"
	}
	return lower(c.Name), lower(cmd.Name)
}

// derivedMark begins the line that follows a derived one. script/certline looks
// for it in the evidence.
const derivedMark = "dut: derived: "

// tokenLines is a line, and the mark when it has an update token.
func (a attrs) tokenLines(line string) []string {
	if !a.has("token_id") {
		return []string{line}
	}
	return []string{line, derivedMark + "the update token above is its fingerprint, filled up with zeros"}
}

func translate(a attrs) []string {
	one := func(format string, args ...any) []string { return []string{fmt.Sprintf(format, args...)} }
	const ota = "ProtocolService Invoke %s ota-provider.otaSoftwareUpdateProvider.%s %s%s"
	switch a["msg"] {
	case "fabricserver.attestation.finding":
		return one("attestation finding %s", a["check"])
	case "fabricserver.trust.revocation_sets":
		return one("Loaded revocation sets from %s: %s files, %s entries", a["dir"], a["files"], a["entries"])
	case "matter.controller.discovery.initiating":
		if a.has("discriminator") {
			return one("Initiating discovery of node with discriminator %s", a["discriminator"])
		}
	case "controller.serve.endpoints":
		if a.has("camera_endpoint") {
			return one("camera-controller ready endpoint#: %s", a["camera_endpoint"])
		}
	case "controller.fabric.ready":
		return one("Installing operational certificate nodeId: %s fabricId: %s", a["node_id"], a["fabric_id"])
	case "matter.groups.invoke":
		cluster, command := path(a)
		return one("ClientInteraction Invoke » •group#%x⇵%x group: %s dest: [%s]:%s *.%s.%s", a.num("session_id"), a.num("exchange_id"), a["group_id"], a["address"], a["port"], cluster, command)
	case "camera.requestor.session_added", "camera.requestor.session_removed":
		what := "upserted"
		if a["msg"] == "camera.requestor.session_removed" {
			what = "removed"
		}
		return one("WebRtcTransportRequestorServer session %s webRtcSessionId=%s fabricIndex=%s peerNodeId=%s peerEndpointId=%s requestorEndpointId=%s",
			what, a["webrtc_session_id"], a["fabric_index"], a["node_id"], a["peer_endpoint"], a["endpoint"])
	case "camera.requestor.refused":
		return one("WebRtcTransportRequestorServer session refused signal=%s webRtcSessionId=%s fabricIndex=%s peerNodeId=%s requestorEndpointId=%s",
			a["kind"], a["webrtc_session_id"], a["fabric_index"], a["node_id"], a["endpoint"])
	case "matter.controller.interaction.server.invoke":
		cluster, command := path(a)
		return one("InteractionServer Invoke « %s invokes: %s.%s.%s", a.exchange(), a["endpoint"], cluster, command)
	case "matter.controller.interaction.server.invoke_response":
		// matter.js writes the status names without a separator.
		if status := strings.NewReplacer("_", "", " ", "").Replace(a["status"]); a.has("cluster") && !strings.EqualFold(status, "success") {
			cluster, command := path(a)
			if strings.EqualFold(status, "ConstraintError") {
				status = "ConstraintError"
			}
			return one("Invoke error %s %s.%s.%s: Status=%s", a.exchange(), a["endpoint"], cluster, command, status)
		}
	case "ota.provider.query_image":
		return one(ota, "«", "queryImage", a.message(), a.fields("vendor_id", "vendorId", "product_id", "productId", "sw_version", "softwareVersion", "protocols", "protocolsSupported",
			"hw_version", "hardwareVersion", "location", "location", "can_consent", "requestorCanConsent", "metadata_bytes", "metadataForProvider"))
	case "ota.provider.query_image_response":
		return a.tokenLines(fmt.Sprintf(ota, "»", "queryImage", a.message(), a.fields("status", "status", "delay", "delayedActionTime", "image_uri", "imageUri", "sw_version", "softwareVersion",
			"sw_version_string", "softwareVersionString", "token_id", "updateToken", "user_consent_needed", "userConsentNeeded", "metadata_bytes", "metadataForRequestor")))
	case "ota.provider.apply_update_request":
		return a.tokenLines(fmt.Sprintf(ota, "«", "applyUpdateRequest", a.message(), a.fields("token_id", "updateToken", "sw_version", "newVersion")))
	case "ota.provider.apply_update_response":
		return one(ota, "»", "applyUpdateRequest", a.message(), a.fields("action", "action", "delay", "delayedActionTime"))
	case "ota.provider.notify_update_applied":
		return a.tokenLines(fmt.Sprintf(ota, "«", "notifyUpdateApplied", a.message(), a.fields("token_id", "updateToken", "sw_version", "softwareVersion")))
	case "bdx.message":
		return translateBDX(a)
	}
	return nil
}

func translateBDX(a attrs) []string {
	arrow := "«"
	if a["direction"] == "sent" {
		arrow = "»"
	}
	head := fmt.Sprintf("Message %s for: BDX/%s", arrow, a["type"])
	id := "id: " + a.exchange() + "✉unstated"
	drive := "," + a["drive"] + ","
	control := bdx.TransferControl{
		Version: a.u8("version"), SenderDrive: strings.Contains(drive, ",sender,"),
		ReceiverDrive: strings.Contains(drive, ",receiver,"), AsynchronousTransfer: strings.Contains(drive, ",async,"),
	}
	block := a.u16("max_block_size")
	var payload []byte
	var err error
	switch a["type"] {
	case "Block", "BlockEof":
		return []string{fmt.Sprintf("%s cnt: %s len: %s %s", head, a["block_counter"], a["bytes"], id)}
	case "ReceiveInit", "SendInit":
		payload, err = bdx.Init{
			TransferControl: control, MaxBlockSize: block, StartOffset: a.opt("start_offset"), MaxLength: a.opt("max_length"),
			FileDesignator: []byte(a["file_designator"]),
		}.Encode()
	case "ReceiveAccept":
		payload, err = bdx.ReceiveAccept{TransferControl: control, MaxBlockSize: block, Length: a.opt("length")}.Encode()
	default:
		return []string{head + " " + id}
	}
	if err != nil || a.num("metadata_bytes") != 0 {
		return []string{fmt.Sprintf("%s %s fields only: metadata=%s err=%v", head, id, a["metadata_bytes"], err)}
	}
	return []string{
		fmt.Sprintf("%s %s re-encoded from its fields payload: %x", head, id, payload),
		derivedMark + "the payload above is encoded again from the message's logged fields",
	}
}
