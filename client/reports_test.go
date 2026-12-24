// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package client

import (
	"context"
	"errors"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-server/protocol"
)

const (
	reportHead   = `{"id":"r1","kind":"pairing","role":"controller","start":"2026-12-16T10:00:00Z","end":"2026-12-16T10:00:05Z","outcome":"failed","code":"passcode-mismatch","node_id":7}`
	reportResult = `{"summary":` + reportHead + `,"variant":"full","format":"json","report":{"schema":"go-fabric.diagreport/v1"}}`
)

// reportCalls runs the three report methods against f through c and
// checks each command's arguments and decoded answer.
func reportCalls(ctx context.Context, t *testing.T, f *fake, c *Client) {
	t.Helper()
	check := func(command, args string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		sameJSON(t, command, f.last(t, command).Args, args)
	}
	list, err := c.GetDiagnosticReports(ctx, ReportFilter{})
	check("get_diagnostic_reports", `{}`, err)
	if len(list) != 1 || list[0].ID != "r1" || list[0].NodeID != 7 || list[0].Code != "passcode-mismatch" || !list[0].Start.Equal(time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("get_diagnostic_reports %+v", list)
	}
	node, fabric, ep := uint64(7), uint8(1), uint16(2)
	_, err = c.GetDiagnosticReports(ctx, ReportFilter{Kind: "pairing", NodeID: &node, FabricIndex: &fabric, Endpoint: &ep, Limit: 3})
	check("get_diagnostic_reports", `{"kind":"pairing","node_id":7,"fabric_index":1,"endpoint":2,"limit":3}`, err)

	r, err := c.GetDiagnosticReport(ctx, "r1", ReportRendering{})
	check("get_diagnostic_report", `{"report_id":"r1"}`, err)
	if r.Summary.ID != "r1" || r.Variant != "full" || r.Format != "json" || string(r.Report) != `{"schema":"go-fabric.diagreport/v1"}` {
		t.Errorf("get_diagnostic_report %+v %s", r, r.Report)
	}
	_, err = c.GetDiagnosticReport(ctx, "r1", ReportRendering{Variant: protocol.ReportVariantFull, Format: protocol.ReportFormatMD})
	check("get_diagnostic_report", `{"report_id":"r1","variant":"full","format":"markdown"}`, err)

	r, err = c.Diagnose(ctx, protocol.DiagnoseRequest{Kind: "server"}, ReportRendering{})
	check("diagnose", `{"kind":"server"}`, err)
	if r.Summary.Kind != "pairing" {
		t.Errorf("diagnose %+v", r)
	}
	since := time.Date(2026, 12, 16, 9, 30, 0, 500, time.UTC)
	_, err = c.Diagnose(ctx, protocol.DiagnoseRequest{Kind: "command", NodeID: 7, FabricIndex: 1, Endpoint: &ep, Since: since}, ReportRendering{Format: protocol.ReportFormatJSON})
	check("diagnose", `{"kind":"command","node_id":7,"fabric_index":1,"endpoint":2,"since":"2026-12-16T09:30:00.0000005Z","format":"json"}`, err)
}

// TestReportMethods: the report methods send their commands on /ws and,
// through the embedded Client, on /bridge; diagnostic_report decodes
// into its head; a failed commissioning's report_id reaches the caller.
func TestReportMethods(t *testing.T) {
	answers := func() map[string]string {
		return map[string]string{
			"start_listening":        `{"devices":[]}`,
			"get_diagnostic_reports": `[` + reportHead + `]`,
			"get_diagnostic_report":  reportResult,
			"diagnose":               reportResult,
		}
	}
	ctx := testCtx(t)

	f := &fake{
		first:   serverInfo,
		answers: answers(),
		fails:   map[string]string{"commission_with_code": `1,"details":"Commissioning failed","reason":"passcode-mismatch","report_id":"r1"`},
		events:  []string{`{"event":"diagnostic_report","data":` + reportHead + `}`},
	}
	f.answers["start_listening"] = `[]`
	c, err := Dial(ctx, serve(t, f)+"/ws", Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	reportCalls(ctx, t, f, c)
	select {
	case ev := <-c.Events():
		h, ok := ev.DiagnosticReport()
		if !ok || h.ID != "r1" || h.Outcome != "failed" {
			t.Errorf("diagnostic_report %+v (%v) from %s", h, ok, ev.Data)
		}
		if _, ok := (Event{Event: "node_updated", Data: ev.Data}).DiagnosticReport(); ok {
			t.Error("another event decoded as diagnostic_report")
		}
		if _, ok := (Event{Event: protocol.EventDiagnosticReport, Data: []byte(`[]`)}).DiagnosticReport(); ok {
			t.Error("data that is no head decoded")
		}
	case <-ctx.Done():
		t.Fatal("no event")
	}
	_, err = c.CommissionWithCode(ctx, "MT:X", false)
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.ErrorCode != protocol.NodeCommissionFailed || pe.ReportID != "r1" {
		t.Fatalf("commission_with_code: %v (%+v)", err, pe)
	}

	bf := &fake{first: `{"bridge_schema_version":2,"sdk_version":"v-test","capabilities":[],"node":"n1"}`, answers: answers()}
	b, err := DialBridge(ctx, serve(t, bf)+"/bridge", Options{Node: "n1"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	reportCalls(ctx, t, bf, b.Client)
}
