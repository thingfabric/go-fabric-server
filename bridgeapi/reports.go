// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi

import (
	"cmp"
	"context"

	"thingfabric.dev/go-fabric-server/protocol"
)

// The diagnostic report commands of /bridge (go-fabric concept v14 §I.6):
// the bound node's reports, which go-fabric keeps, and the server's own
// kind, in the wire shapes of package protocol, the same on /ws. A client
// that issued one of them gets diagnostic_report from then on (an
// opt-in: a client that does not know the event never receives it); the
// bridge half's schema number does not move.

// nodeKey is the key of the node the server binds to.
func (s *Server) nodeKey() string { return cmp.Or(s.opts.Node, "default") }

// reportSource is the bound node's report source; nil for none.
func (s *Server) reportSource() protocol.ReportSource {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reports
}

// noReports answers a report command of a half started without
// Options.Reports.
func noReports(command string) *protocol.Error {
	return protocol.Errorf(protocol.InvalidCommand, "%s: this bridge half serves no diagnostic reports (bridgeapi.Options.Reports)", command)
}

func cmdGetDiagnosticReports(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	src := s.reportSource()
	if src == nil {
		return nil, noReports(c.req.Command)
	}
	return protocol.ListReports(c.req.Command, src, c.req.Args)
}

func cmdGetDiagnosticReport(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	src := s.reportSource()
	if src == nil {
		return nil, noReports(c.req.Command)
	}
	return protocol.GetReport(c.req.Command, src, c.req.Args)
}

func cmdDiagnose(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	src := s.reportSource()
	if src == nil {
		return nil, noReports(c.req.Command)
	}
	return protocol.Diagnose(ctx, c.req.Command, src, c.req.Args)
}

// reportKept sends diagnostic_report with the head of a report just kept
// to the client when it opted in.
func (s *Server) reportKept(_ context.Context, h protocol.ReportSummary) {
	frame, err := protocol.Encode(protocol.Event{Event: protocol.EventDiagnosticReport, Data: h})
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.conn; c != nil && !s.closing && c.reports.Load() {
		c.send.SendOrdered(frame, false)
	}
}
