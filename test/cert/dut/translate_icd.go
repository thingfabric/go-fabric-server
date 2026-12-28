// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"time"

	"thingfabric.dev/go-fabric/icd/checkin"
)

// icdTranslator gives the suite the ICD lines go-fabric's log leaves a key out
// of, as matterjs-server writes them under MATTER_LOG_REDACTSECRETS=false: it
// reads the registration's key in the run's own store. A Check-In is encoded
// again from the counter go-fabric states it accepted. It works beside the
// log's writer, since the store has a key only after the line about it.
type icdTranslator struct {
	store string
	lines chan attrs
	write func(string)

	exchange map[string]string // node id: the last RegisterClient's exchange
	name     map[string]string // node id: the store's name of the node
	key      map[string][]byte
	n        int
}

func newICDTranslator(storage string, write func(string)) *icdTranslator {
	t := &icdTranslator{
		store: filepath.Join(storage, "fabric-server.db"), lines: make(chan attrs, 1024), write: write,
		exchange: map[string]string{}, name: map[string]string{}, key: map[string][]byte{},
	}
	go func() {
		for a := range t.lines {
			t.handle(a)
		}
	}()
	return t
}

func (t *icdTranslator) add(a attrs) {
	switch a["msg"] {
	case "matter.controller.interaction.invoke":
		if a.num("cluster") != 70 || a.num("command") != 0 {
			return
		}
	case "matter.controller.client.icd_registered", "matter.controller.client.icd_key_refreshed", "icd.peer.checkin_accepted",
		"icd.peer.replayed_checkin", "matter.controller.icd_checkin_unmatched":
	default:
		return
	}
	t.lines <- a
}

func (t *icdTranslator) stored(name string) []byte {
	u := url.URL{Scheme: "file", Path: t.store, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil
	}
	defer func() { _ = db.Close() }()
	var v []byte
	var sealed bool
	if err := db.QueryRow(`SELECT value, sealed FROM matter_client_entries WHERE node_id = ? AND entry = 'icd.keys' AND field = 0`, name).Scan(&v, &sealed); err != nil || sealed {
		return nil
	}
	if len(v) != 18 || v[0] != 0x10 || v[1] != 16 { // an anonymous octet string of 16 bytes
		return nil
	}
	return v[2:]
}

// newKey waits for a key in the store other than before.
func (t *icdTranslator) newKey(name string, before []byte) []byte {
	for range 100 {
		if k := t.stored(name); k != nil && !bytes.Equal(k, before) {
			return k
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

func (t *icdTranslator) handle(a attrs) {
	id := a["node_id"]
	switch a["msg"] {
	case "matter.controller.interaction.invoke":
		t.exchange[id] = a.exchange()
	case "matter.controller.client.icd_registered", "matter.controller.client.icd_key_refreshed":
		refresh := a["msg"] == "matter.controller.client.icd_key_refreshed"
		t.name[id] = a["node"]
		before := t.key[id]
		key := before
		if !refresh || t.n == 0 {
			key = t.newKey(a["node"], before)
		} else if k := t.newKey(a["node"], before); k != nil {
			key = k
		}
		if key == nil {
			t.write("dut: no ICD key of " + a["node"] + " in the store")
			return
		}
		t.n++
		t.key[id] = key
		verification := ""
		if refresh {
			verification = fmt.Sprintf(" verificationKey: %x", before)
		}
		t.write(fmt.Sprintf("ClientInteraction Invoke » %s 0.icdManagement.registerClient with checkInNodeId: %s monitoredSubject: %s key: %x%s clientType: %s",
			t.exchange[id], a["check_in_node_id"], a["monitored_subject"], key, verification, a["client_type"]))
		t.write(fmt.Sprintf("ClientInteraction Invoke « %s 0.icdManagement.registerClient icdCounter: %s", t.exchange[id], a["counter_start"]))
	case "icd.peer.checkin_accepted":
		key := t.key[id]
		if a["under_pending_key"] == "true" {
			t.write("dut: a Check-In under the pending key, not rendered")
			return
		}
		payload, err := checkin.EncodeICD(key, uint32(a.num("counter")), uint16(a.num("active_mode_threshold"))) //nolint:gosec // the log's own fields
		if err != nil {
			t.write("dut: Check-In: " + err.Error())
			return
		}
		t.n++
		t.write(fmt.Sprintf("Message « for: SC/IcdCheckInMessage id: •unsecured#%x⇵unstated✉unstated re-encoded from its counter payload: %x", t.n, payload))
		t.write(fmt.Sprintf("Session •unsecured#%x Session ended", t.n))
	case "icd.peer.replayed_checkin":
		t.write("FabricIcd Dropping replayed check-in from peer " + id)
	case "matter.controller.icd_checkin_unmatched":
		t.write("Ignoring ICD check-in matching no registered peer")
	}
}

// startICD adds the ICD lines to t.
func (t *translator) startICD(storage string) {
	t.icd = newICDTranslator(storage, func(l string) {
		t.mu.Lock()
		defer t.mu.Unlock()
		_, _ = io.WriteString(t.out, l+"\n")
	})
}
