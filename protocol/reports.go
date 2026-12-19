// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// Diagnostic reports on both halves (go-fabric concept v14, wave G):
// the commands get_diagnostic_reports, get_diagnostic_report and
// diagnose, and the event diagnostic_report, the same on /ws and on
// /bridge. A half answers them from a [ReportSource]: the reports of its
// role that go-fabric keeps (schema go-fabric.diagreport/v1) and the
// server's own kind [ReportKindServer]. This package holds the wire
// shapes and the port only; the halves and the daemon bind it to
// go-fabric.

// The report commands and their event.
const (
	CommandGetDiagnosticReports = "get_diagnostic_reports"
	CommandGetDiagnosticReport  = "get_diagnostic_report"
	CommandDiagnose             = "diagnose"
	EventDiagnosticReport       = "diagnostic_report"
)

// ReportCommands are the report commands, for a half's capabilities and
// its opt-in of the event.
var ReportCommands = []string{CommandDiagnose, CommandGetDiagnosticReport, CommandGetDiagnosticReports}

// IsReportCommand reports whether command is one of [ReportCommands].
func IsReportCommand(command string) bool {
	switch command {
	case CommandGetDiagnosticReports, CommandGetDiagnosticReport, CommandDiagnose:
		return true
	}
	return false
}

// ReportKindServer is the server's own report kind: its protocol
// versions, its WebSocket connections and their ends, the consumers
// connected and the versions they name. go-fabric's kinds are go-fabric's
// (pairing, reachability, composition, command, ota, camera, startup).
const ReportKindServer = "server"

// ReportSummary is a kept report's head, as get_diagnostic_reports lists
// it and diagnostic_report carries it: go-fabric's diagreport.Summary
// with what the report concerns in this protocol's terms — node_id an
// integer, as every node id on /ws.
type ReportSummary struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Role    string    `json:"role"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Outcome string    `json:"outcome"`
	// Code, Responsibility and Summary are the diagnosis: its stable
	// code, who acts first, its English sentence; absent when nothing
	// needs explaining.
	Code           string `json:"code,omitempty"`
	Responsibility string `json:"responsibility,omitempty"`
	Summary        string `json:"summary,omitempty"`
	// Trigger is why the report was cut (on-demand, offline, start, …).
	Trigger   string  `json:"trigger,omitempty"`
	VendorID  *uint16 `json:"vendor_id,omitempty"`
	ProductID *uint16 `json:"product_id,omitempty"`
	// NodeID is the peer the report is about: on /ws the commissioned
	// node, on /bridge the requestor of the node's OTA provider; 0
	// (absent) for none.
	NodeID      uint64  `json:"node_id,omitempty"`
	FabricIndex uint8   `json:"fabric_index,omitempty"`
	Endpoint    *uint16 `json:"endpoint,omitempty"`
}

// ReportDocument is one kept report: its head and its renderings in
// go-fabric's formats, the full variant (every identifier, no secret) or
// the public one (every identifier replaced by a salted hash).
type ReportDocument interface {
	Summary() ReportSummary
	JSON(full bool) ([]byte, error)
	Markdown(full bool) string
}

// DiagnoseRequest is an on-demand diagnosis. Kind is reachability,
// composition, command, update, startup or server; which of them a half
// cuts is its role's.
type DiagnoseRequest struct {
	Kind        string
	NodeID      uint64
	FabricIndex uint8
	Endpoint    *uint16
	Since       time.Time
}

// ReportSource is the port a half answers the report commands from.
type ReportSource interface {
	// Reports lists the kept reports' heads, newest first; kind "" is
	// every kind.
	Reports(kind string) []ReportSummary
	// Report is the kept report id; false for an id not kept.
	Report(id string) (ReportDocument, bool)
	// Diagnose cuts a report now, keeps it and returns it. Refusals wrap
	// [ErrReportArgument], [ErrReportNodeNotFound], [ErrReportNotFound],
	// [ErrReportNoRecord] or [ErrReportNotImplemented].
	Diagnose(ctx context.Context, req DiagnoseRequest) (ReportDocument, error)
	// OnReport registers fn for every report kept from now on; fn must
	// not block. fn receives the context of the work that kept the report.
	OnReport(fn func(ctx context.Context, s ReportSummary)) (unsubscribe func())
}

// The refusals of a [ReportSource].
var (
	// ErrReportArgument: a kind the side does not cut, or a request that
	// misses what its kind needs.
	ErrReportArgument = errors.New("invalid diagnosis request")
	// ErrReportNodeNotFound: a node the side does not hold.
	ErrReportNodeNotFound = errors.New("node not found")
	// ErrReportNotFound: an endpoint or fabric the side does not know.
	ErrReportNotFound = errors.New("not found")
	// ErrReportNoRecord: nothing recorded to cut a report from.
	ErrReportNoRecord = errors.New("nothing recorded")
	// ErrReportNotImplemented: the side keeps no recorder for the kind.
	ErrReportNotImplemented = errors.New("not recorded on this side")
)

// The renderings of get_diagnostic_report and diagnose.
const (
	ReportVariantPublic = "public"
	ReportVariantFull   = "full"
	ReportFormatJSON    = "json"
	ReportFormatMD      = "markdown"
)

// ReportResult is a rendered report: report is go-fabric's JSON object
// (format json) or the Markdown issue text as a string (format
// markdown).
type ReportResult struct {
	Summary ReportSummary   `json:"summary"`
	Variant string          `json:"variant"`
	Format  string          `json:"format"`
	Report  json.RawMessage `json:"report"`
}

// listArgs are get_diagnostic_reports' arguments, every one a filter.
type listArgs struct {
	Kind        string  `json:"kind"`
	NodeID      *Uint64 `json:"node_id"`
	FabricIndex *uint8  `json:"fabric_index"`
	Endpoint    *uint16 `json:"endpoint"`
	Limit       *int    `json:"limit"`
}

// renderArgs are the rendering of get_diagnostic_report and diagnose.
type renderArgs struct {
	Variant string `json:"variant"`
	Format  string `json:"format"`
}

// ListReports answers get_diagnostic_reports: the heads of the kept
// reports, newest first, narrowed by kind, node_id, fabric_index and
// endpoint, at most limit of them.
func ListReports(command string, src ReportSource, args json.RawMessage) (any, *Error) {
	var a listArgs
	if err := DecodeArgs(command, args, &a); err != nil {
		return nil, err
	}
	if a.Limit != nil && *a.Limit < 0 {
		return nil, Errorf(InvalidArguments, "%s: limit must not be negative", command)
	}
	out := []ReportSummary{}
	heads := src.Reports(strings.TrimSpace(a.Kind))
	for i := range heads {
		s := &heads[i]
		switch {
		case a.NodeID != nil && s.NodeID != uint64(*a.NodeID),
			a.FabricIndex != nil && s.FabricIndex != *a.FabricIndex,
			a.Endpoint != nil && (s.Endpoint == nil || *s.Endpoint != *a.Endpoint):
			continue
		}
		out = append(out, *s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.After(out[j].Start) })
	if a.Limit != nil && *a.Limit > 0 && len(out) > *a.Limit {
		out = out[:*a.Limit]
	}
	return out, nil
}

// GetReport answers get_diagnostic_report: {report_id, variant?,
// format?}, the public variant as JSON by default.
func GetReport(command string, src ReportSource, args json.RawMessage) (any, *Error) {
	var a struct {
		ReportID string `json:"report_id"`
		renderArgs
	}
	if err := DecodeArgs(command, args, &a); err != nil {
		return nil, err
	}
	if a.ReportID == "" {
		return nil, Errorf(InvalidArguments, "%s: report_id is required", command)
	}
	full, format, perr := a.check(command)
	if perr != nil {
		return nil, perr
	}
	doc, ok := src.Report(a.ReportID)
	if !ok {
		return nil, Errorf(InvalidArguments, "%s: no report %s is kept", command, Clip(a.ReportID, LoggedInputBytes))
	}
	return render(command, doc, full, format)
}

// Diagnose answers diagnose: {kind, node_id?, fabric_index?, endpoint?,
// since?, variant?, format?}; the new report is kept and rendered as
// get_diagnostic_report renders one.
func Diagnose(ctx context.Context, command string, src ReportSource, args json.RawMessage) (any, *Error) {
	var a struct {
		Kind        string  `json:"kind"`
		NodeID      *Uint64 `json:"node_id"`
		FabricIndex *uint8  `json:"fabric_index"`
		Endpoint    *uint16 `json:"endpoint"`
		Since       string  `json:"since"`
		renderArgs
	}
	if err := DecodeArgs(command, args, &a); err != nil {
		return nil, err
	}
	if a.Kind == "" {
		return nil, Errorf(InvalidArguments, "%s: kind is required", command)
	}
	full, format, perr := a.check(command)
	if perr != nil {
		return nil, perr
	}
	req := DiagnoseRequest{Kind: a.Kind, Endpoint: a.Endpoint}
	if a.NodeID != nil {
		req.NodeID = uint64(*a.NodeID)
	}
	if a.FabricIndex != nil {
		req.FabricIndex = *a.FabricIndex
	}
	if a.Since != "" {
		t, err := time.Parse(time.RFC3339Nano, a.Since)
		if err != nil {
			return nil, Errorf(InvalidArguments, "%s: since must be an RFC 3339 time", command)
		}
		req.Since = t
	}
	doc, err := src.Diagnose(ctx, req)
	if err != nil {
		return nil, ReportError(command, err)
	}
	return render(command, doc, full, format)
}

// check validates the rendering: public and json by default.
func (a renderArgs) check(command string) (full bool, format string, err *Error) {
	switch a.Variant {
	case "", ReportVariantPublic:
	case ReportVariantFull:
		full = true
	default:
		return false, "", Errorf(InvalidArguments, "%s: variant must be public or full", command)
	}
	switch a.Format {
	case "", ReportFormatJSON:
		format = ReportFormatJSON
	case ReportFormatMD:
		format = ReportFormatMD
	default:
		return false, "", Errorf(InvalidArguments, "%s: format must be json or markdown", command)
	}
	return full, format, nil
}

// render is doc in the rendering asked for.
func render(command string, doc ReportDocument, full bool, format string) (any, *Error) {
	out := ReportResult{Summary: doc.Summary(), Variant: ReportVariantPublic, Format: format}
	if full {
		out.Variant = ReportVariantFull
	}
	if format == ReportFormatMD {
		b, err := json.Marshal(doc.Markdown(full))
		if err != nil {
			return nil, Errorf(UnknownError, "%s: %v", command, err)
		}
		out.Report = b
		return out, nil
	}
	b, err := doc.JSON(full)
	if err != nil {
		return nil, Errorf(UnknownError, "%s: the report does not render: %v", command, err)
	}
	out.Report = b
	return out, nil
}

// ReportError is a source's refusal in the protocol's codes: an argument
// the side does not take is InvalidArguments (8), a node it does not hold
// NodeNotExists (5), an endpoint or fabric it does not know and a
// diagnosis with nothing recorded InvalidArguments (8), a kind the side
// keeps no recorder for InvalidCommand (9); any other error UnknownError
// (0).
func ReportError(command string, err error) *Error {
	switch {
	case errors.Is(err, ErrReportNodeNotFound):
		return Errorf(NodeNotExists, "%s: %v", command, err)
	case errors.Is(err, ErrReportArgument), errors.Is(err, ErrReportNotFound), errors.Is(err, ErrReportNoRecord):
		return Errorf(InvalidArguments, "%s: %v", command, err)
	case errors.Is(err, ErrReportNotImplemented):
		return Errorf(InvalidCommand, "%s: %v", command, err)
	}
	return Errorf(UnknownError, "%s: %v", command, err)
}
