// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi

import (
	"context"

	"thingfabric.dev/go-fabric-server/protocol"
)

// The diagnostic report commands of /ws (go-fabric concept v14 §I.6, our
// extension; matterjs-server has none): get_diagnostic_reports,
// get_diagnostic_report and diagnose answer from Services.Reports in the
// wire shapes of package protocol, the same on /bridge. A connection
// that issued one of them gets diagnostic_report from then on — an
// opt-in, as get_network_topology's for network_topology_updated, so a
// client that does not know the event never receives it.

// reportSource is Services.Reports; nil before Start or without one.
func (s *Server) reportSource() protocol.ReportSource {
	if r := s.backend.Load(); r != nil {
		return r.reports
	}
	return nil
}

func cmdGetDiagnosticReports(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	return protocol.ListReports(c.req.Command, s.reportSource(), c.req.Args)
}

func cmdGetDiagnosticReport(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	return protocol.GetReport(c.req.Command, s.reportSource(), c.req.Args)
}

func cmdDiagnose(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	return protocol.Diagnose(ctx, c.req.Command, s.reportSource(), c.req.Args)
}

// reportKept sends diagnostic_report with the head of a report just kept
// to every connection that opted in.
func (s *Server) reportKept(_ context.Context, h protocol.ReportSummary) {
	frame, err := protocol.Encode(protocol.Event{Event: protocol.EventDiagnosticReport, Data: h})
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	for c := range s.conns {
		if c.reports.Load() {
			c.send.SendOrdered(frame, false)
		}
	}
}
