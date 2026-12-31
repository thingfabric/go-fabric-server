// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/ble"
	"thingfabric.dev/go-fabric/surface"
	"thingfabric.dev/go-fabric/thread"

	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

// The secrets of the datasets below, 16 bytes each, readable so that a leak
// is found raw as well as encoded.
const (
	datasetNetworkKey = "network key here"
	datasetPSKc       = "the pskc is here"
)

// testDataset is a dataset of the network "HomeMesh", PAN ID 0xBEEF.
func testDataset(t *testing.T, extPANID string, channel uint16, seconds uint64) []byte {
	t.Helper()
	xp, err := hex.DecodeString(extPANID)
	if err != nil {
		t.Fatal(err)
	}
	b, err := thread.EncodeTLVs([]thread.TLV{
		{Type: thread.TLVActiveTimestamp, Value: binary.BigEndian.AppendUint64(nil, seconds<<16)},
		{Type: thread.TLVChannel, Value: []byte{0, byte(channel >> 8), byte(channel)}},
		{Type: thread.TLVPANID, Value: []byte{0xBE, 0xEF}},
		{Type: thread.TLVExtPANID, Value: xp},
		{Type: thread.TLVNetworkName, Value: []byte("HomeMesh")},
		{Type: thread.TLVNetworkKey, Value: []byte(datasetNetworkKey)},
		{Type: thread.TLVPSKc, Value: []byte(datasetPSKc)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// noKeyMaterial fails when text holds a key or a dataset: raw, in hex, in
// base64 at any alignment, or as Go prints a byte slice.
func noKeyMaterial(t *testing.T, where, text string, datasets ...[]byte) {
	t.Helper()
	lower := strings.ToLower(text)
	secrets := append([][]byte{[]byte(datasetNetworkKey), []byte(datasetPSKc)}, datasets...)
	for _, s := range secrets {
		if strings.Contains(lower, hex.EncodeToString(s)) || bytes.Contains([]byte(text), s) || strings.Contains(text, strings.Trim(fmt.Sprintf("%d", s), "[]")) {
			t.Errorf("%s holds %q", where, s)
		}
		for skip := range 3 {
			whole := s[skip : skip+(len(s)-skip)/3*3]
			for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
				if strings.Contains(text, enc.EncodeToString(whole)) {
					t.Errorf("%s holds %q in base64", where, s)
				}
			}
		}
	}
}

// logLines are the lines of a JSON log with the message.
func logLines(t *testing.T, logs *logBuffer, msg string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("log line %q: %v", l, err)
		}
		if m["msg"] == msg {
			out = append(out, m)
		}
	}
	return out
}

func wantFields(t *testing.T, where string, got, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if fmt.Sprint(got[k]) != fmt.Sprint(v) {
			t.Errorf("%s: %s = %v, want %v (%v)", where, k, got[k], v, got)
		}
	}
}

// silentCentral is a BLE central nothing is asked of: the pairings end in
// pairRecorder.
type silentCentral struct{ ble.Central }

const (
	meshID  = "1122334455667788"
	otherID = "8877665544332211"
)

// TestThreadDatasetIdentity: a stale default dataset is visible where it is
// listed, set and used, no log line and no answer holds key material, and
// nothing is refused for being stale.
func TestThreadDatasetIdentity(t *testing.T) {
	var logs logBuffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	rec := &pairRecorder{failing: func(int) error { return controller.ErrNoDevice }}
	e := newEnv(t, envOptions{
		server:    controllerapi.Options{Logger: log, BLE: silentCentral{}},
		configure: func(cfg *controller.Config) { cfg.Logger = log },
		backend: func(b controllerapi.Backend) controllerapi.Backend {
			rec.Backend = b
			return rec
		},
	})
	stale, current, other := testDataset(t, meshID, 11, 1), testDataset(t, meshID, 25, 4), testDataset(t, otherID, 15, 9)
	var answers strings.Builder
	call := func(command string, args map[string]any) map[string]any {
		t.Helper()
		var raw json.RawMessage
		if err := e.client.Call(e.ctx, command, args, &raw); err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		answers.Write(raw)
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	// Neither another network's newer dataset nor an older one of the same
	// network warns: the answer is matterjs-server's empty object.
	for _, set := range []struct {
		id string
		ds []byte
	}{{"other", other}, {"default", stale}, {"ha", current}} {
		if got := call("set_thread_dataset", map[string]any{"id": set.id, "dataset": hex.EncodeToString(set.ds)}); len(got) != 0 {
			t.Errorf("set %s answers %v", set.id, got)
		}
	}
	if got := logLines(t, &logs, "fabricserver.thread.stale"); len(got) != 0 {
		t.Errorf("warned without a reason: %v", got)
	}

	all := call("get_all_credentials", nil)["thread"].([]any)
	if len(all) != 3 {
		t.Fatalf("thread entries %v", all)
	}
	wantFields(t, "default", all[0].(map[string]any), map[string]any{
		"id": "default", "networkName": "HomeMesh", "extPanId": meshID, "channel": 11, "panId": "BEEF",
		"activeTimestamp": 65536, "activeTimestampSeconds": 1, "unreadable": nil,
	})
	wantFields(t, "ha", all[1].(map[string]any), map[string]any{"id": "ha", "channel": 25, "activeTimestamp": 262144, "activeTimestampSeconds": 4})

	// The pairing goes on over BLE with the stale dataset, and the log
	// names it and the newer one.
	const code = "34970112332"
	wantCode(t, e.client.Call(e.ctx, "commission_with_code", map[string]any{"code": code}, nil), protocol.NodeCommissionFailed, "")
	rec.mu.Lock()
	if len(rec.pair) != 1 || rec.pair[0].Thread == nil || !bytes.Equal(rec.pair[0].Thread.OperationalDataset, stale) {
		t.Errorf("Pair got %+v", rec.pair)
	}
	rec.mu.Unlock()
	used := logLines(t, &logs, "fabricserver.commission.ble")
	if len(used) != 1 {
		t.Fatalf("fabricserver.commission.ble lines: %v", used)
	}
	wantFields(t, "commission.ble", used[0], map[string]any{
		"network": "thread", "thread_id": "default", "thread_network_name": "HomeMesh", "thread_channel": 11,
		"thread_pan_id": "BEEF", "thread_ext_pan_id": meshID, "thread_active_timestamp": 65536, "thread_active_timestamp_seconds": 1,
	})
	warned := logLines(t, &logs, "fabricserver.thread.stale")
	if len(warned) != 1 {
		t.Fatalf("fabricserver.thread.stale lines: %v", warned)
	}
	wantFields(t, "stale", warned[0], map[string]any{
		"level": "WARN", "action": "commission", "thread_id": "default", "thread_channel": 11, "thread_active_timestamp_seconds": 1,
		"newer_id": "ha", "newer_channel": 25, "newer_active_timestamp_seconds": 4,
	})

	// The current one pairs without a warning.
	_ = e.client.Call(e.ctx, "commission_with_code", map[string]any{"code": code, "thread_dataset_id": "ha"}, nil)
	if got := logLines(t, &logs, "fabricserver.thread.stale"); len(got) != 1 {
		t.Errorf("the current dataset warned: %v", got)
	}

	// Setting an older one is stored and answered with the warning, over
	// another entry's dataset and over the entry's own.
	if got := fmt.Sprint(call("set_thread_dataset", map[string]any{"id": "x", "dataset": hex.EncodeToString(stale)})["warning"]); !strings.Contains(got, `stored dataset "ha"`) || !strings.Contains(got, "channel 25") || !strings.Contains(got, "Extended PAN ID "+meshID) || strings.Contains(got, "64-bit") {
		t.Errorf("warning %q", got)
	}
	if got := fmt.Sprint(call("set_thread_dataset", map[string]any{"id": "ha", "dataset": hex.EncodeToString(stale)})["warning"]); !strings.Contains(got, "the dataset it replaces") {
		t.Errorf("warning %q", got)
	}
	if ds, ok := e.api.ThreadDataset("ha"); !ok || !bytes.Equal(ds, stale) {
		t.Error("the older dataset was not stored")
	}
	if got := logLines(t, &logs, "fabricserver.thread.stale"); len(got) != 3 || got[2]["action"] != "set" {
		t.Errorf("stale lines %v", got)
	}

	// A dataset cut inside its last field is refused without quoting it.
	err := e.client.SetThreadDataset(e.ctx, hex.EncodeToString(stale[:len(stale)-1]))
	wantCode(t, err, protocol.InvalidArguments, "Invalid Thread operational dataset")
	answers.WriteString(err.Error())

	noKeyMaterial(t, "the log", logs.String(), stale, current, other)
	noKeyMaterial(t, "an answer", answers.String(), stale, current, other)
}

// TestUnreadableDatasetNamed: a damaged entry of server.json is listed as
// unreadable on both surfaces and logged as such, and nothing panics on it.
func TestUnreadableDatasetNamed(t *testing.T) {
	good := testDataset(t, meshID, 11, 1)
	dir := t.TempDir()
	doc := fmt.Sprintf(`{"thread":[{"id":"cut","dataset":%q},{"id":"nohex","dataset":"zz"},{"id":"short","dataset":"0e020001"}]}`, hex.EncodeToString(good[:len(good)-1]))
	if err := os.WriteFile(filepath.Join(dir, controllerapi.SettingsFile), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs logBuffer
	e := newEnv(t, envOptions{server: controllerapi.Options{StoragePath: dir, Logger: slog.New(slog.NewJSONHandler(&logs, nil))}})
	all, err := e.client.GetAllCredentials(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	entries := all["thread"].([]any)
	if len(entries) != 4 {
		t.Fatalf("thread entries %v", entries)
	}
	wantFields(t, "the unset default entry", entries[0].(map[string]any), map[string]any{"id": "default", "unreadable": nil})
	for _, en := range entries[1:] {
		wantFields(t, "a damaged entry", en.(map[string]any), map[string]any{"unreadable": true, "channel": nil})
	}
	for _, c := range e.api.Credentials() {
		if c.Dataset == nil || !c.Dataset.Unreadable {
			t.Errorf("credential %+v", c)
		}
	}
	if _, ok := e.api.CommissioningDataset(context.Background(), "cut"); !ok {
		t.Error("the entry's bytes are withheld")
	}
	if _, ok := e.api.CommissioningDataset(context.Background(), "none"); ok {
		t.Error("an unknown entry is found")
	}
	lines := logLines(t, &logs, "fabricserver.commission.thread_dataset")
	if len(lines) != 1 {
		t.Fatalf("fabricserver.commission.thread_dataset lines: %v", lines)
	}
	wantFields(t, "thread_dataset", lines[0], map[string]any{"thread_id": "cut", "thread_unreadable": true})
	noKeyMaterial(t, "the log", logs.String(), good, good[:len(good)-1])
	noKeyMaterial(t, "an answer", fmt.Sprint(all), good, good[:len(good)-1])
}

// TestCredentialDataset: the host surface carries the same identity, a name
// that is too long to be one is left out of it, and a commissioning a host
// starts logs it with the warning.
func TestCredentialDataset(t *testing.T) {
	var logs logBuffer
	s, err := controllerapi.New(controllerapi.Options{MatterVersion: surface.Matter16, Logger: slog.New(slog.NewJSONHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	for id, ds := range map[string][]byte{"": testDataset(t, meshID, 11, 1), "ha": testDataset(t, meshID, 25, 4)} {
		if _, err := s.SetThreadDataset(t.Context(), id, ds); err != nil {
			t.Fatal(err)
		}
	}
	long, err := thread.EncodeTLVs([]thread.TLV{{Type: thread.TLVNetworkName, Value: []byte("n" + datasetNetworkKey)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetThreadDataset(t.Context(), "long", long); err != nil {
		t.Fatal(err)
	}
	cs := s.Credentials()
	if len(cs) != 3 || !cs[2].Dataset.Damaged || cs[2].Dataset.NetworkName != "" || cs[2].Name != "" {
		t.Fatalf("credentials %+v", cs)
	}
	d := cs[0].Dataset
	if sec, ok := d.ActiveSeconds(); !ok || sec != 1 || *d.ActiveTimestamp != 1<<16 || *d.Channel != 11 || *d.PANID != 0xBEEF || d.ExtPANID != meshID || d.NetworkName != "HomeMesh" {
		t.Errorf("identity %+v", d)
	}
	before := len(logLines(t, &logs, "fabricserver.thread.stale"))
	for _, id := range []string{"", "long"} {
		if _, ok := s.CommissioningDataset(context.Background(), id); !ok {
			t.Fatalf("no dataset %q", id)
		}
	}
	lines := logLines(t, &logs, "fabricserver.commission.thread_dataset")
	if len(lines) != 2 {
		t.Fatalf("lines %v", lines)
	}
	wantFields(t, "thread_dataset", lines[0], map[string]any{"thread_id": "default", "thread_channel": 11, "thread_active_timestamp_seconds": 1})
	if got := logLines(t, &logs, "fabricserver.thread.stale"); len(got) != before+1 || got[before]["newer_id"] != "ha" {
		t.Errorf("stale lines %v", got)
	}
	noKeyMaterial(t, "the log", logs.String())
}
