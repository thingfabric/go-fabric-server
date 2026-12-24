// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

// nodeReportStub is a node's report source with a hand on its observer.
type nodeReportStub struct {
	mu    sync.Mutex
	fn    func(context.Context, protocol.ReportSummary)
	bound *node.Node
	req   protocol.DiagnoseRequest
}

type nodeReportDoc struct{ kind string }

func (d nodeReportDoc) Summary() protocol.ReportSummary {
	return protocol.ReportSummary{ID: "n1", Kind: d.kind, Role: "device", Outcome: "succeeded"}
}
func (d nodeReportDoc) JSON(bool) ([]byte, error) { return []byte(`{"id":"n1"}`), nil }
func (d nodeReportDoc) Markdown(full bool) string {
	if full {
		return "full"
	}
	return "public"
}

func (s *nodeReportStub) Reports(string) []protocol.ReportSummary {
	return []protocol.ReportSummary{nodeReportDoc{"command"}.Summary()}
}

func (s *nodeReportStub) Report(id string) (protocol.ReportDocument, bool) {
	return nodeReportDoc{"command"}, id == "n1"
}

func (s *nodeReportStub) Diagnose(_ context.Context, req protocol.DiagnoseRequest) (protocol.ReportDocument, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.req = req
	if req.Kind == "update" {
		return nil, protocol.ErrReportNoRecord
	}
	return nodeReportDoc{req.Kind}, nil
}

func (s *nodeReportStub) OnReport(fn func(context.Context, protocol.ReportSummary)) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fn = fn
	return func() {}
}

// TestBridgeDiagnosticReports: the half binds its node's source at Start
// and answers the three commands from it; diagnostic_report reaches the
// client once it issued one.
func TestBridgeDiagnosticReports(t *testing.T) {
	stub := &nodeReportStub{}
	e := newEnv(t, bridgeapi.Options{Reports: func(n *node.Node) protocol.ReportSource {
		stub.mu.Lock()
		stub.bound = n
		stub.mu.Unlock()
		return stub
	}})
	b := e.host
	for _, cmd := range protocol.ReportCommands {
		if !slices.Contains(b.Info().Capabilities, cmd) {
			t.Errorf("capabilities lack %s", cmd)
		}
	}
	stub.mu.Lock()
	bound, fn := stub.bound, stub.fn
	stub.mu.Unlock()
	if bound == nil {
		t.Fatal("Start did not hand the node to Options.Reports")
	}
	// Before the client issued a report command: no event. server_info
	// after the report answers after any event queued before it.
	fn(t.Context(), protocol.ReportSummary{ID: "n0", Kind: "reachability", Start: time.Now()})
	if err := b.Call(e.ctx, "server_info", nil, nil); err != nil {
		t.Fatal(err)
	}
	for drained := false; !drained; {
		select {
		case ev := <-b.Events():
			if ev.Event == protocol.EventDiagnosticReport {
				t.Fatalf("a client that issued no report command received %s: %s", ev.Event, ev.Data)
			}
		default:
			drained = true
		}
	}
	var md struct {
		Report json.RawMessage `json:"report"`
	}
	if err := b.Call(e.ctx, "diagnose", map[string]any{"kind": "command", "endpoint": 2, "format": "markdown"}, &md); err != nil {
		t.Fatal(err)
	}
	stub.mu.Lock()
	req := stub.req
	stub.mu.Unlock()
	if string(md.Report) != `"public"` || req.Kind != "command" || req.Endpoint == nil || *req.Endpoint != 2 {
		t.Errorf("diagnose %s %+v", md.Report, req)
	}
	err := b.Call(e.ctx, "diagnose", map[string]any{"kind": "update"}, nil)
	var perr *protocol.Error
	if !errors.As(err, &perr) || perr.ErrorCode != protocol.InvalidArguments {
		t.Errorf("nothing recorded: %v", err)
	}
	fn(t.Context(), protocol.ReportSummary{ID: "n2", Kind: "reachability", FabricIndex: 1, Start: time.Now()})
	data := event(t, b.Client, "diagnostic_report", nil)
	var h protocol.ReportSummary
	decode(t, data, &h)
	if h.ID != "n2" || h.FabricIndex != 1 {
		t.Errorf("event %+v", h)
	}
}

// TestBridgeNoReports: a half without Options.Reports answers the
// commands InvalidCommand.
func TestBridgeNoReports(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	b := e.host
	err := b.Call(e.ctx, "get_diagnostic_reports", nil, nil)
	var perr *protocol.Error
	if !errors.As(err, &perr) || perr.ErrorCode != protocol.InvalidCommand {
		t.Errorf("no source: %v", err)
	}
}
