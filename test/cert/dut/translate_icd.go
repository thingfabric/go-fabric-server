// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package main

import (
	"bytes"
	"context"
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
	key      map[string][]byte
	n        int // the Check-Ins rendered, each in a session of its own
}

// newICDTranslator starts one that works until ctx ends.
func newICDTranslator(ctx context.Context, storage string, write func(string)) *icdTranslator {
	t := &icdTranslator{
		store: filepath.Join(storage, "fabric-server.db"), lines: make(chan attrs, 1024), write: write,
		exchange: map[string]string{}, key: map[string][]byte{},
	}
	go func() {
		for {
			select {
			case a := <-t.lines:
				t.handle(ctx, a)
			case <-ctx.Done():
				return
			}
		}
	}()
	return t
}

// add takes a line, and reports whether there was room for one of ours. It does
// not wait: the caller holds the lock t.write takes.
func (t *icdTranslator) add(a attrs) bool {
	switch a["msg"] {
	case "matter.controller.interaction.invoke":
		if a.num("cluster") != 70 || a.num("command") != 0 {
			return true
		}
	case "matter.controller.client.icd_registered", "matter.controller.client.icd_key_refreshed", "icd.peer.checkin_accepted",
		"icd.peer.replayed_checkin", "matter.controller.icd_checkin_unmatched":
	default:
		return true
	}
	select {
	case t.lines <- a:
		return true
	default:
		return false
	}
}

// stored is the key go-fabric's store has of the node it calls name, nil when
// it has none that can be read.
func (t *icdTranslator) stored(ctx context.Context, name string) []byte {
	// As go-fabric opens it (store/sqlite.go, openSQLite), so that a Windows path is one too.
	u := url.URL{Scheme: "file", OmitHost: true, Path: t.store, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil
	}
	defer func() { _ = db.Close() }()
	var v []byte
	var sealed bool
	if err := db.QueryRowContext(ctx, `SELECT value, sealed FROM matter_client_entries WHERE node_id = ? AND entry = 'icd.keys' AND field = 0`, name).Scan(&v, &sealed); err != nil || sealed {
		return nil
	}
	if len(v) != 18 || v[0] != 0x10 || v[1] != 16 { // an anonymous octet string of 16 bytes
		return nil
	}
	return v[2:]
}

// keyPoll is how often newKey looks, and keyTries how many times.
const (
	keyPoll  = 50 * time.Millisecond
	keyTries = 100
)

// newKey waits for a key in the store other than before; nil when none came.
func (t *icdTranslator) newKey(ctx context.Context, name string, before []byte) []byte {
	for range keyTries {
		if k := t.stored(ctx, name); k != nil && !bytes.Equal(k, before) {
			return k
		}
		select {
		case <-time.After(keyPoll):
		case <-ctx.Done():
			return nil
		}
	}
	return nil
}

func (t *icdTranslator) handle(ctx context.Context, a attrs) {
	id := a["node_id"]
	switch a["msg"] {
	case "matter.controller.interaction.invoke":
		t.exchange[id] = a.exchange()
	case "matter.controller.client.icd_registered", "matter.controller.client.icd_key_refreshed":
		refresh := a["msg"] == "matter.controller.client.icd_key_refreshed"
		before := t.key[id]
		key := t.newKey(ctx, a["node"], before)
		if key == nil {
			t.write("dut: no new ICD key of " + a["node"] + " in the store")
			return
		}
		t.key[id] = key
		verification := ""
		if refresh && before != nil {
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
		payload, err := checkin.EncodeICD(key, a.u32("counter"), a.u16("active_mode_threshold"))
		if err != nil {
			t.write("dut: Check-In: " + err.Error())
			return
		}
		t.n++
		t.write(fmt.Sprintf("Message « for: SC/IcdCheckInMessage id: •unsecured#%x⇵unstated✉unstated re-encoded from its counter payload: %x", t.n, payload))
		t.write(derivedMark + "the payload above is encoded again from the counter go-fabric accepted")
		t.write(fmt.Sprintf("Session •unsecured#%x Session ended", t.n))
	case "icd.peer.replayed_checkin":
		t.write("FabricIcd Dropping replayed check-in from peer " + id)
	case "matter.controller.icd_checkin_unmatched":
		t.write("Ignoring ICD check-in matching no registered peer")
	}
}

// startICD adds the ICD lines to t.
func (t *translator) startICD(ctx context.Context, storage string) {
	t.icd = newICDTranslator(ctx, storage, func(l string) {
		t.mu.Lock()
		defer t.mu.Unlock()
		_, _ = io.WriteString(t.out, l+"\n")
	})
}
