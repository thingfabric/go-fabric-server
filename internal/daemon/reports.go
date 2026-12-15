// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package daemon

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/diagreport"

	"thingfabric.dev/go-fabric-ui/fabricui"

	"thingfabric.dev/go-fabric-server/protocol"
)

// The diagnostic reports the daemon serves (go-fabric concept v14 §I.6,
// wave G). Each role has one source, in go-fabric-ui's port
// (fabricui.DiagnosticReportSource), and every surface reads that one:
//
//   - a device node: fabricui.NodeReports(n) — the node's kept reports
//     and its on-demand cuts with the refusals the node pages answer
//     (go-fabric-ui issue 132) — served on its /bridge/<key> path (the
//     node pages read the same port through the node switch);
//   - the controller: fabricui.DiagnosticReportsOf over the controller's
//     keeper with controllerDiagnose, served on /ws and, with --web, by
//     the controller pages (labelled.DiagnosticReports);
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

// controllerReports is the controller's report source: go-fabric's keeper
// with the on-demand cuts of controllerDiagnose, merged with the server's
// kind.
func controllerReports(ctrl *controller.Controller, srv *serverReports) fabricui.DiagnosticReportSource {
	return withServer{src: fabricui.DiagnosticReportsOf(ctrl, controllerDiagnose(ctrl)), srv: srv}
}

// nodeReports is a device node's report source, merged with the server's
// kind.
func nodeReports(n fabricui.NodeSource, srv *serverReports) fabricui.DiagnosticReportSource {
	return withServer{src: fabricui.NodeReports(n), srv: srv}
}

// controllerDiagnose cuts the controller's on-demand reports:
// Controller.DiagnoseStartup, and DiagnoseReachability and DiagnoseUpdate
// of a commissioned node (go-fabric v0.41.0
// controller/diagreport_startup.go:93,
// controller/diagreport_reach_report.go:41,
// controller/diagreport_ota.go:218); the node is looked up as /ws looks
// one up (Server.node).
//
// The kinds and refusals are those of go-fabric-ui's adapter (go-fabric-ui
// v0.24.1 fabricui/gofabric/reports.go:32-55), whose source the daemon
// builds only with --web, so /ws without the pages answers the same.
func controllerDiagnose(ctrl *controller.Controller) func(context.Context, fabricui.DiagnoseRequest) (*diagreport.Report, error) {
	return func(ctx context.Context, req fabricui.DiagnoseRequest) (*diagreport.Report, error) {
		if req.Kind == fabricui.DiagnoseStartup {
			return ctrl.DiagnoseStartup(ctx)
		}
		if req.Kind != fabricui.DiagnoseReachability && req.Kind != fabricui.DiagnoseUpdate {
			return nil, fmt.Errorf("%w: the controller does not cut %q on demand", fabricui.ErrInvalidArgument, req.Kind)
		}
		if req.Node == 0 {
			return nil, fmt.Errorf("%w: %s needs a node", fabricui.ErrInvalidArgument, req.Kind)
		}
		f, reg := ctrl.Fabric(), ctrl.Registry()
		var n *client.Node
		if f != nil && reg != nil {
			n = reg.GetByAddress(f.AddressOf(req.Node))
		}
		if n == nil || !n.IsCommissioned() {
			return nil, fmt.Errorf("%w: %d", fabricui.ErrNodeNotFound, uint64(req.Node))
		}
		var r *diagreport.Report
		var err error
		if req.Kind == fabricui.DiagnoseReachability {
			r, err = ctrl.DiagnoseReachability(ctx, n)
		} else {
			r, err = ctrl.DiagnoseUpdate(ctx, n)
		}
		if errors.Is(err, client.ErrNotCommissioned) {
			return nil, fmt.Errorf("%w: %w", fabricui.ErrNodeNotFound, err)
		}
		return r, err
	}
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

func (w withServer) OnReport(fn func(fabricui.ReportSummary)) (unsubscribe func()) {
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

func (w wireReports) OnReport(fn func(protocol.ReportSummary)) (unsubscribe func()) {
	return w.src.OnReport(func(h fabricui.ReportSummary) { fn(wireSummary(&h)) })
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
