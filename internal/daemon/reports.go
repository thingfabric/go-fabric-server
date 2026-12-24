// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/diagreport"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric-ui/fabricui/gofabric"

	"thingfabric.dev/go-fabric-server/protocol"
)

// The diagnostic reports the daemon serves (go-fabric
// docs/guides/diagnostic-reports.md). Each role has one source, in go-fabric-ui's port
// (fabricui.DiagnosticReportSource), and every surface reads that one:
//
//   - a device node: fabricui.NodeReports(n) — the node's kept reports
//     and its on-demand cuts with the refusals the node pages answer
//     (go-fabric-ui issue 132) — served on its /bridge/<key> path, and
//     over the node switch to the node pages (fabricui.NodeEntry.Reports,
//     Options.NodeReports, go-fabric-ui v0.25.0), so the pages list the
//     server's kind too;
//   - the controller: gofabric.ControllerReports(ctrl) — the keeper and
//     the on-demand cuts the controller pages serve (go-fabric-ui
//     v0.25.0) — served on /ws and, with --web, by the controller pages
//     (labelled.DiagnosticReports);
//
// each merged with the server's own kind (withServer, serverReports).
// wireReports is the port in the halves' terms (protocol.ReportSource):
// the halves import neither go-fabric-ui nor diagreport for it.

// reportKinds are go-fabric's report kinds, which the server's section is
// added to (hostSection).
var reportKinds = []diagreport.Kind{
	diagreport.KindPairing, diagreport.KindReachability, diagreport.KindComposition,
	diagreport.KindCommand, diagreport.KindOTA, diagreport.KindCamera, diagreport.KindStartup,
}

// keeper is go-fabric's report facade as the node and the controller
// both have it (node/diagreport.go, controller/diagreport_keep.go at
// v0.41.0).
type keeper interface {
	AddDiagnosticSection(kind diagreport.Kind, src diagreport.SectionSource) (remove func())
}

// addSections registers the server's section with every kind k keeps.
func (s *serverReports) addSections(k keeper) {
	if s == nil {
		return
	}
	for _, kind := range reportKinds {
		k.AddDiagnosticSection(kind, s.hostSection)
	}
}

// controllerReports is the controller's report source: the one the
// controller pages serve (gofabric.ControllerReports), merged with the
// server's kind, so /ws without --web answers the same kinds and refusals.
func controllerReports(ctrl *controller.Controller, srv *serverReports) fabricui.DiagnosticReportSource {
	return withServer{src: gofabric.ControllerReports(ctrl), srv: srv}
}

// nodeReports is a device node's report source, merged with the server's
// kind.
func nodeReports(n fabricui.NodeSource, srv *serverReports) fabricui.DiagnosticReportSource {
	return withServer{src: fabricui.NodeReports(n), srv: srv}
}

// withServer is src with the server's own kind: listed beside src's
// reports, read by id after them, cut by diagnose with kind server.
type withServer struct {
	src fabricui.DiagnosticReportSource
	srv *serverReports
}

var _ fabricui.DiagnosticReportSource = withServer{}

func (w withServer) Reports(kind string) []fabricui.ReportSummary {
	switch {
	case w.srv == nil:
		return w.src.Reports(kind)
	case kind == protocol.ReportKindServer:
		return w.srv.Reports(kind)
	case kind != "":
		return w.src.Reports(kind)
	}
	out := append(w.src.Reports(""), w.srv.Reports("")...)
	slices.SortStableFunc(out, func(a, b fabricui.ReportSummary) int { return b.Start.Compare(a.Start) })
	return out
}

func (w withServer) Report(id string) (fabricui.ReportDocument, bool) {
	if d, ok := w.src.Report(id); ok {
		return d, true
	}
	if w.srv == nil {
		return nil, false
	}
	return w.srv.Report(id)
}

func (w withServer) Diagnose(ctx context.Context, req fabricui.DiagnoseRequest) (fabricui.ReportDocument, error) {
	if req.Kind == protocol.ReportKindServer && w.srv != nil {
		return w.srv.Diagnose(ctx, req)
	}
	return w.src.Diagnose(ctx, req)
}

// DiagnoseKinds declares the server's kind as one the pages cut on demand
// (fabricui.HostDiagnoser, go-fabric-ui v0.26.0, contract 0.25.0), so a
// node's and the controller's Diagnostics pages offer it; serverReports'
// Diagnose refuses the members it does not take.
func (w withServer) DiagnoseKinds() []string {
	if w.srv == nil {
		return nil
	}
	return []string{protocol.ReportKindServer}
}

var _ fabricui.HostDiagnoser = withServer{}

func (w withServer) OnReport(fn func(context.Context, fabricui.ReportSummary)) (unsubscribe func()) {
	stop := w.src.OnReport(fn)
	if w.srv == nil {
		return stop
	}
	stopServer := w.srv.OnReport(fn)
	return func() { stop(); stopServer() }
}

// wireReports is a report source in the halves' terms.
type wireReports struct {
	src fabricui.DiagnosticReportSource
}

var _ protocol.ReportSource = wireReports{}

func (w wireReports) Reports(kind string) []protocol.ReportSummary {
	heads := w.src.Reports(kind)
	out := make([]protocol.ReportSummary, 0, len(heads))
	for i := range heads {
		out = append(out, wireSummary(&heads[i]))
	}
	return out
}

func (w wireReports) Report(id string) (protocol.ReportDocument, bool) {
	d, ok := w.src.Report(id)
	if !ok {
		return nil, false
	}
	return wireDoc{d}, true
}

func (w wireReports) Diagnose(ctx context.Context, req protocol.DiagnoseRequest) (protocol.ReportDocument, error) {
	r := fabricui.DiagnoseRequest{
		Kind: req.Kind, Node: datatype.NodeID(req.NodeID), FabricIndex: datatype.FabricIndex(req.FabricIndex), Since: req.Since,
	}
	if req.Endpoint != nil {
		ep := datatype.EndpointNumber(*req.Endpoint)
		r.Endpoint = &ep
	}
	d, err := w.src.Diagnose(ctx, r)
	if err != nil {
		return nil, wireError(err)
	}
	return wireDoc{d}, nil
}

func (w wireReports) OnReport(fn func(context.Context, protocol.ReportSummary)) (unsubscribe func()) {
	return w.src.OnReport(func(ctx context.Context, h fabricui.ReportSummary) { fn(ctx, wireSummary(&h)) })
}

// wireError is a refusal of go-fabric-ui's port as the halves' refusal.
func wireError(err error) error {
	var to error
	switch {
	case errors.Is(err, fabricui.ErrInvalidArgument):
		to = protocol.ErrReportArgument
	case errors.Is(err, fabricui.ErrNodeNotFound):
		to = protocol.ErrReportNodeNotFound
	case errors.Is(err, fabricui.ErrEndpointNotFound):
		to = protocol.ErrReportNotFound
	case errors.Is(err, fabricui.ErrNoRecord):
		to = protocol.ErrReportNoRecord
	case errors.Is(err, fabricui.ErrNotImplemented):
		to = protocol.ErrReportNotImplemented
	default:
		return err
	}
	return fmt.Errorf("%w (%w)", to, err)
}

// wireDoc is a report document in the halves' terms.
type wireDoc struct{ d fabricui.ReportDocument }

func (w wireDoc) Summary() protocol.ReportSummary {
	h := w.d.Summary()
	return wireSummary(&h)
}

func (w wireDoc) JSON(full bool) ([]byte, error) { return w.d.JSON(variant(full)) }

func (w wireDoc) Markdown(full bool) string { return w.d.Markdown(variant(full)) }

func variant(full bool) fabricui.ReportVariant {
	if full {
		return fabricui.ReportFull
	}
	return fabricui.ReportPublic
}

// wireSummary is a head in the halves' terms.
func wireSummary(h *fabricui.ReportSummary) protocol.ReportSummary {
	out := protocol.ReportSummary{
		ID: h.ID, Kind: h.Kind, Role: h.Role, Start: h.Start, End: h.End, Outcome: h.Outcome,
		Code: h.Code, Responsibility: h.Responsibility, Summary: h.Summary, Trigger: h.Trigger,
		VendorID: h.VendorID, ProductID: h.ProductID, NodeID: uint64(h.Node), FabricIndex: uint8(h.FabricIndex),
	}
	if h.Endpoint != nil {
		ep := uint16(*h.Endpoint)
		out.Endpoint = &ep
	}
	return out
}
