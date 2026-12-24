// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package client

import (
	"context"
	"encoding/json"
	"time"

	"thingfabric.dev/go-fabric-server/protocol"
)

// The diagnostic report commands and their event (docs/protocol.md
// §Diagnostic reports) are the same on both halves, so they are methods
// of [Client], which a [Bridge] embeds: on /ws they reach the
// controller's reports, on /bridge/<key> that device node's, on both the
// server's own kind. Issuing any of them opts the connection into the
// diagnostic_report event ([Event.DiagnosticReport]). A failed
// commissioning names its pairing report in the error's
// [protocol.Error.ReportID].

// ReportFilter narrows get_diagnostic_reports; a zero field (nil, "", 0)
// does not filter.
type ReportFilter struct {
	// Kind is a report kind (pairing, reachability, …, server).
	Kind        string
	NodeID      *uint64
	FabricIndex *uint8
	Endpoint    *uint16
	// Limit is the most heads answered, newest first.
	Limit int
}

// ReportRendering is how get_diagnostic_report and diagnose render a
// report: Variant [protocol.ReportVariantPublic] (the default) or
// [protocol.ReportVariantFull], Format [protocol.ReportFormatJSON] (the
// default) or [protocol.ReportFormatMD]; "" is the default.
type ReportRendering struct {
	Variant string
	Format  string
}

func (r ReportRendering) args(m map[string]any) map[string]any {
	if r.Variant != "" {
		m["variant"] = r.Variant
	}
	if r.Format != "" {
		m["format"] = r.Format
	}
	return m
}

// GetDiagnosticReports is get_diagnostic_reports: the kept reports'
// heads, newest first.
func (c *Client) GetDiagnosticReports(ctx context.Context, f ReportFilter) ([]protocol.ReportSummary, error) {
	args := map[string]any{}
	if f.Kind != "" {
		args["kind"] = f.Kind
	}
	if f.NodeID != nil {
		args["node_id"] = *f.NodeID
	}
	if f.FabricIndex != nil {
		args["fabric_index"] = *f.FabricIndex
	}
	if f.Endpoint != nil {
		args["endpoint"] = *f.Endpoint
	}
	if f.Limit > 0 {
		args["limit"] = f.Limit
	}
	return call[[]protocol.ReportSummary](ctx, c, protocol.CommandGetDiagnosticReports, args)
}

// GetDiagnosticReport is get_diagnostic_report: the kept report id in
// the rendering r. Report holds go-fabric's report object (format json)
// or the Markdown text as a JSON string (format markdown).
func (c *Client) GetDiagnosticReport(ctx context.Context, id string, r ReportRendering) (protocol.ReportResult, error) {
	return call[protocol.ReportResult](ctx, c, protocol.CommandGetDiagnosticReport, r.args(map[string]any{"report_id": id}))
}

// Diagnose is diagnose: the server cuts a report of req.Kind now, keeps
// it and answers it in the rendering r. A zero NodeID, FabricIndex or
// Since is not sent; which kinds and members a half takes is its role's
// (docs/protocol.md §Diagnostic reports).
func (c *Client) Diagnose(ctx context.Context, req protocol.DiagnoseRequest, r ReportRendering) (protocol.ReportResult, error) {
	args := map[string]any{"kind": req.Kind}
	if req.NodeID != 0 {
		args["node_id"] = req.NodeID
	}
	if req.FabricIndex != 0 {
		args["fabric_index"] = req.FabricIndex
	}
	if req.Endpoint != nil {
		args["endpoint"] = *req.Endpoint
	}
	if !req.Since.IsZero() {
		args["since"] = req.Since.Format(time.RFC3339Nano)
	}
	return call[protocol.ReportResult](ctx, c, protocol.CommandDiagnose, r.args(args))
}

// DiagnosticReport is the head a diagnostic_report event carries; false
// for another event or data that does not decode.
func (e Event) DiagnosticReport() (protocol.ReportSummary, bool) {
	var s protocol.ReportSummary
	if e.Event != protocol.EventDiagnosticReport || json.Unmarshal(e.Data, &s) != nil {
		return protocol.ReportSummary{}, false
	}
	return s, true
}
