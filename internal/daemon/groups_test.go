// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/protocol"
)

// TestGroupKeysStayInside: the key of a group the running daemon holds and
// sends with is in no answer, no diagnostic report and no line of its debug
// log.
func TestGroupKeysStayInside(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the daemon's controller half needs mDNS: not on windows")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	log := &lockedBuffer{}
	cfg := Config{Listen: "127.0.0.1:0", LogLevel: "debug", Controller: true, Trust: "production", DCLOffline: true, StoragePath: t.TempDir()}
	bound := make(chan net.Addr, 1)
	cfg.Ready = func(a net.Addr) { bound <- a }
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, log) }()
	var addr net.Addr
	select {
	case addr = <-bound:
	case err := <-done:
		t.Fatalf("Run ended: %v", err)
	}
	c, err := fsclient.Dial(ctx, "ws://"+addr.String()+"/ws", fsclient.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	key := bytes.Repeat([]byte{0xC0, 0xFF, 0xEE, 0x5A}, 4)
	if err := c.SetGroup(ctx, fsclient.Group{GroupID: 257, KeySetID: 5, Epochs: []fsclient.GroupEpoch{{Key: key, StartTime: 1}}}); err != nil {
		t.Fatal(err)
	}
	// Whether a machine without a multicast route sends it is not the
	// question here.
	_ = c.GroupCommand(ctx, 0xFFFF_FFFF_FFFF_0101, 6, "On", nil)
	shown := map[string]string{}
	for name, req := range map[string]struct {
		command string
		args    map[string]any
	}{
		"get_groups":     {"get_groups", nil},
		"diagnostics":    {"diagnostics", nil},
		"server report":  {"diagnose", map[string]any{"kind": protocol.ReportKindServer, "variant": protocol.ReportVariantFull}},
		"startup report": {"diagnose", map[string]any{"kind": "startup", "variant": protocol.ReportVariantFull}},
	} {
		raw, err := c.CallRaw(ctx, req.command, req.args)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		shown[name] = string(raw)
	}
	var groups []json.RawMessage
	if err := json.Unmarshal([]byte(shown["get_groups"]), &groups); err != nil || len(groups) != 1 {
		t.Fatalf("get_groups %s %v", shown["get_groups"], err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	shown["log"] = log.String()
	if !strings.Contains(shown["log"], "command=set_group") {
		t.Fatal("the debug log has no set_group request")
	}
	for name, text := range shown {
		for _, form := range []string{hex.EncodeToString(key[:6]), base64.StdEncoding.EncodeToString(key)[:8], strings.Trim(fmt.Sprintf("%d", key[:6]), "[]")} {
			if strings.Contains(strings.ToLower(text), strings.ToLower(form)) {
				t.Errorf("%s shows the key as %s", name, form)
			}
		}
	}
}
