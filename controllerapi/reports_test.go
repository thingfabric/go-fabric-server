// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

// stubReports is a report source with one report and a hand on its
// observer.
type stubReports struct {
	mu sync.Mutex
	fn func(context.Context, protocol.ReportSummary)
}

type stubDoc struct{}

func (stubDoc) Summary() protocol.ReportSummary {
	return protocol.ReportSummary{ID: "r1", Kind: "pairing", Role: "controller", Outcome: "failed", Code: "passcode-mismatch"}
}

func (stubDoc) JSON(full bool) ([]byte, error) {
	return json.Marshal(map[string]any{"schema": "go-fabric.diagreport/v1", "id": "r1", "full": full})
}
func (stubDoc) Markdown(bool) string { return "## r1" }

func (s *stubReports) Reports(kind string) []protocol.ReportSummary {
	if kind != "" && kind != "pairing" {
		return nil
	}
	return []protocol.ReportSummary{stubDoc{}.Summary()}
}

func (s *stubReports) Report(id string) (protocol.ReportDocument, bool) { return stubDoc{}, id == "r1" }

func (s *stubReports) Diagnose(_ context.Context, req protocol.DiagnoseRequest) (protocol.ReportDocument, error) {
	if req.NodeID == 99 {
		return nil, protocol.ErrReportNodeNotFound
	}
	return stubDoc{}, nil
}

func (s *stubReports) OnReport(fn func(context.Context, protocol.ReportSummary)) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fn = fn
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.fn = nil
	}
}

func (s *stubReports) keep(ctx context.Context, h protocol.ReportSummary) {
	s.mu.Lock()
	fn := s.fn
	s.mu.Unlock()
	if fn != nil {
		fn(ctx, h)
	}
}

// TestDiagnosticReportCommands: the three commands are capabilities with
// a source and answer from it; diagnostic_report reaches a connection
// that issued one, and an unknown node is NodeNotExists.
func TestDiagnosticReportCommands(t *testing.T) {
	src := &stubReports{}
	e := newEnv(t, envOptions{reports: src})
	for _, cmd := range protocol.ReportCommands {
		if !slices.Contains(e.client.ServerInfo().Capabilities, cmd) {
			t.Errorf("capabilities lack %s", cmd)
		}
	}
	var list []protocol.ReportSummary
	if err := e.client.Call(e.ctx, "get_diagnostic_reports", map[string]any{"kind": "pairing"}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "r1" || list[0].Code != "passcode-mismatch" {
		t.Fatalf("list %+v", list)
	}
	var got struct {
		Variant string          `json:"variant"`
		Format  string          `json:"format"`
		Report  json.RawMessage `json:"report"`
	}
	if err := e.client.Call(e.ctx, "get_diagnostic_report", map[string]any{"report_id": "r1", "variant": "full"}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Variant != "full" || got.Format != "json" || string(got.Report) != `{"full":true,"id":"r1","schema":"go-fabric.diagreport/v1"}` {
		t.Errorf("report %+v %s", got, got.Report)
	}
	err := e.client.Call(e.ctx, "diagnose", map[string]any{"kind": "reachability", "node_id": 99}, nil)
	var perr *protocol.Error
	if !errors.As(err, &perr) || perr.ErrorCode != protocol.NodeNotExists {
		t.Errorf("unknown node: %v", err)
	}
	// A second connection that never issued a report command: no event.
	quiet := e.dial(fsclient.Options{})
	if err := quiet.Call(e.ctx, "get_nodes", nil, nil); err != nil {
		t.Fatal(err)
	}
	src.keep(t.Context(), protocol.ReportSummary{ID: "r2", Kind: "reachability", NodeID: 5, Start: time.Now()})
	data := e.waitEvent(e.client, "diagnostic_report", nil)
	var h protocol.ReportSummary
	decode(t, data, &h)
	if h.ID != "r2" || h.NodeID != 5 {
		t.Errorf("event %+v", h)
	}
	noReportEvent(e.ctx, t, quiet)
}

// noReportEvent fails when c received diagnostic_report: a command
// after the report was kept answers after any event the server queued
// for c before it.
func noReportEvent(ctx context.Context, t *testing.T, c *fsclient.Client) {
	t.Helper()
	if err := c.Call(ctx, "get_nodes", nil, nil); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case ev := <-c.Events():
			if ev.Event == protocol.EventDiagnosticReport {
				t.Fatalf("a connection that issued no report command received %s: %s", ev.Event, ev.Data)
			}
		default:
			return
		}
	}
}

// connLog records the connections a half reports.
type connLog struct {
	mu     sync.Mutex
	opened []protocol.ConnRecord
	ended  []protocol.ConnEnd
}

func (l *connLog) ConnOpened(_ context.Context, r protocol.ConnRecord) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.opened = append(l.opened, r)
}

func (l *connLog) ConnClosed(_ context.Context, _ protocol.ConnRecord, e protocol.ConnEnd) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ended = append(l.ended, e)
}

// TestNoReportSource: without a source the commands are no capability and
// answer InvalidCommand; the connection observer hears a client open and
// close its connection.
func TestNoReportSource(t *testing.T) {
	conns := &connLog{}
	e := newEnv(t, envOptions{server: optionsWithConnections(conns)})
	if slices.Contains(e.client.ServerInfo().Capabilities, "diagnose") {
		t.Error("diagnose is a capability without a source")
	}
	err := e.client.Call(e.ctx, "get_diagnostic_reports", nil, nil)
	var perr *protocol.Error
	if !errors.As(err, &perr) || perr.ErrorCode != protocol.InvalidCommand {
		t.Errorf("no source: %v", err)
	}
	c := e.dial(fsclient.Options{})
	_ = c.Close()
	deadline := time.Now().Add(20 * time.Second)
	for {
		conns.mu.Lock()
		n, ended := len(conns.opened), slices.Clone(conns.ended)
		conns.mu.Unlock()
		if len(ended) > 0 {
			if n < 2 || ended[0].Cause != protocol.EndClosed {
				t.Fatalf("opened %d, ended %+v", n, ended)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the observer heard no end")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func optionsWithConnections(obs protocol.ConnObserver) (o controllerapi.Options) {
	o.Connections = obs
	return o
}
