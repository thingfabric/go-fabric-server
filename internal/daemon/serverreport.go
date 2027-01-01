// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"thingfabric.dev/go-fabric/diagreport"

	"thingfabric.dev/go-fabric-ui/fabricui"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	"thingfabric.dev/go-fabric-server/internal/version"
	"thingfabric.dev/go-fabric-server/protocol"
)

// serverReports is the server's own diagnostic report, kind server
// (beside go-fabric's, docs/guides/diagnostic-reports.md): the protocol versions both halves speak,
// the consumers connected and the User-Agent each names, and how the
// connections of both halves ended — the drops a consumer sees as "the
// server went away". It hears the halves' connections
// (protocol.ConnObserver) and keeps its reports in memory, the newest
// keptServerReports of them: a WebSocket history does not outlive the
// process it describes. A report is cut on demand (diagnose, kind
// server) and when a connection drops or the server ends one, at most
// once per autoReportEvery.
//
// Its reports are go-fabric's frame (diagreport.Report, schema
// go-fabric.diagreport/v1) with the kind server and the role server: the
// content is in host sections, which go-fabric's public variant redacts
// as every host section — a client's address is hashed in its attribute
// and in every free text, the versions and counts stay. The diagnosis
// codes are the server's own (serverCode…).
//
// hostSection is the same view as a section of every report go-fabric
// keeps (Node/Controller.AddDiagnosticSection), so a
// failed pairing names the consumer and its version that asked for it.
type serverReports struct {
	log *slog.Logger
	// parts is where the daemon's parts stand, set once by Run; nil: nowhere.
	parts *partLedger
	now   func() time.Time

	mu       sync.Mutex
	started  time.Time
	open     map[string]protocol.ConnRecord // by half and id
	ends     []connEnded                    // newest last, at most keptConnEnds
	counts   map[string]int                 // ends by cause since the start
	reports  []*serverReport                // newest last, at most keptServerReports
	observer map[uint64]func(context.Context, fabricui.ReportSummary)
	obsSeq   uint64
	lastAuto time.Time
}

// connEnded is one connection's end.
type connEnded struct {
	rec protocol.ConnRecord
	end protocol.ConnEnd
}

// serverReport is one kept report with the trigger it was cut for.
type serverReport struct {
	r       *diagreport.Report
	trigger string
}

// The bounds of the server's report.
const (
	keptServerReports = 20
	keptConnEnds      = 64
	// shownConnEnds are the ends a report lists, the last ones.
	shownConnEnds = 32
	// autoReportEvery bounds the reports cut on a dropped or terminated
	// connection: a consumer that reconnects in a loop leaves one per
	// period, its ends counted in the next.
	autoReportEvery = 10 * time.Minute
	// recentEnds is the window the diagnosis weighs ends in.
	recentEnds = 24 * time.Hour
)

// The server's role and triggers.
const (
	serverRole            = "server"
	triggerConnectionLost = "connection-lost"
	// triggerParts: a part of the daemon does not serve, or the start found
	// a database missing.
	triggerParts = "part-not-serving"
)

// The server's diagnosis codes, with their guided steps.
const (
	serverCodeDropped      = "ws-connections-dropped"
	serverCodeUnresponsive = "ws-consumer-unresponsive"
	serverCodeParts        = "server-part-not-serving"
	serverCodeStore        = "server-store-missing"
)

func newServerReports(log *slog.Logger) *serverReports {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &serverReports{log: log, now: time.Now, open: map[string]protocol.ConnRecord{}, counts: map[string]int{}, observer: map[uint64]func(context.Context, fabricui.ReportSummary){}}
	s.started = s.now()
	return s
}

var _ protocol.ConnObserver = (*serverReports)(nil)

// ConnOpened implements protocol.ConnObserver.
func (s *serverReports) ConnOpened(_ context.Context, rec protocol.ConnRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open[rec.Half+" "+rec.ID] = rec
}

// ConnClosed implements protocol.ConnObserver: the end is recorded, and a
// connection the network dropped or the server ended cuts a report.
func (s *serverReports) ConnClosed(ctx context.Context, rec protocol.ConnRecord, end protocol.ConnEnd) {
	s.mu.Lock()
	delete(s.open, rec.Half+" "+rec.ID)
	s.ends = append(s.ends, connEnded{rec: rec, end: end})
	if len(s.ends) > keptConnEnds {
		s.ends = s.ends[len(s.ends)-keptConnEnds:]
	}
	s.counts[end.Cause]++
	auto := (end.Cause == protocol.EndDropped || end.Cause == protocol.EndTerminated) &&
		(s.lastAuto.IsZero() || end.Closed.Sub(s.lastAuto) >= autoReportEvery)
	if auto {
		s.lastAuto = end.Closed
	}
	s.mu.Unlock()
	if auto {
		s.cut(ctx, triggerConnectionLost)
	}
}

// cut builds a report now, keeps it and tells the observers.
func (s *serverReports) cut(ctx context.Context, trigger string) *serverReport {
	s.mu.Lock()
	rep := &serverReport{r: s.buildLocked(trigger), trigger: trigger}
	s.reports = append(s.reports, rep)
	if len(s.reports) > keptServerReports {
		s.reports = s.reports[len(s.reports)-keptServerReports:]
	}
	obs := make([]func(context.Context, fabricui.ReportSummary), 0, len(s.observer))
	for _, fn := range s.observer {
		obs = append(obs, fn)
	}
	s.mu.Unlock()
	head := rep.summary()
	for _, fn := range obs {
		s.notify(ctx, fn, head)
	}
	s.log.InfoContext(ctx, "fabricserver.diagreport.kept", slog.String("id", rep.r.ID), slog.String("trigger", trigger), slog.String("code", string(rep.r.Diagnosis.Code)))
	return rep
}

// notify calls one observer; a panicking one is logged.
func (s *serverReports) notify(ctx context.Context, fn func(context.Context, fabricui.ReportSummary), head fabricui.ReportSummary) {
	defer func() {
		if r := recover(); r != nil {
			s.log.ErrorContext(ctx, "fabricserver.diagreport.observer_panic", slog.Any("panic", r))
		}
	}()
	fn(ctx, head)
}

// buildLocked is the report of now; s.mu held.
func (s *serverReports) buildLocked(trigger string) *diagreport.Report {
	now := s.now()
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	r := &diagreport.Report{
		Schema: diagreport.SchemaID, Kind: protocol.ReportKindServer, Variant: diagreport.Full,
		ID: reportID(), Role: serverRole, Start: s.started, End: now, Outcome: diagreport.OutcomeSucceeded,
		Module: diagreport.Module{Version: version.GoFabric(), GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH},
		Steps:  []diagreport.Step{},
		Salt:   salt,
	}
	r.Sections = []diagreport.Section{
		s.serverSectionLocked(now, trigger),
		s.partsSection(),
		s.consumersSectionLocked(now),
		s.endsSectionLocked(),
	}
	r.Diagnosis = s.diagnoseLocked(now)
	if r.Diagnosis.Code != "" {
		r.Outcome = diagreport.OutcomeFailed
	}
	return r
}

// reportID is a new report id: "srv-" and 12 random hex digits.
func reportID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "srv-" + hex.EncodeToString(b)
}

// sectionSource names the server in its sections.
const sectionSource = "go-fabric-server"

// versionLines are the server's versions and the protocol numbers of both
// halves.
func versionLines() []string {
	return []string{
		fmt.Sprintf("go-fabric-server %s (go-fabric %s, go-fabric-ui %s, %s)", version.Version, version.GoFabric(), version.GoFabricUI(), runtime.Version()),
		fmt.Sprintf("/ws: schema_version %d, min_supported_schema_version %d (matterjs-server's contract); /bridge: bridge_schema_version %d",
			protocol.SchemaVersion, protocol.MinSupportedSchemaVersion, bridgeapi.BridgeSchemaVersion),
	}
}

func (s *serverReports) serverSectionLocked(now time.Time, trigger string) diagreport.Section {
	lines := versionLines()
	lines = append(lines,
		fmt.Sprintf("Running since %s (%s)", s.started.UTC().Format(time.RFC3339), now.Sub(s.started).Round(time.Second)),
		"Trigger: "+trigger,
	)
	return diagreport.Section{Source: sectionSource, Title: "Server", Text: strings.Join(lines, "\n")}
}

// partsSection names the parts of the daemon that do not serve, with the
// reason, and what the start found. A node's key is a name of the user's home
// (halfOf).
func (s *serverReports) partsSection() diagreport.Section {
	missing, found := s.parts.missing(), s.parts.found()
	lines := make([]string, 0, len(missing)+len(found))
	var attrs []diagreport.Attr
	for i, p := range missing {
		id := p.ID
		if key, ok := strings.CutPrefix(id, partBridge+"/"); ok {
			id = fmt.Sprintf("%s (node %d)", partBridge, i+1)
			attrs = append(attrs, diagreport.Attr{Key: fmt.Sprintf("part-%d.name", i+1), Value: key})
		}
		line := fmt.Sprintf("%s %s since %s", id, p.State, p.Since.UTC().Format(time.RFC3339))
		if p.Reason != "" {
			line += ": " + p.Reason
		}
		lines = append(lines, line)
	}
	for _, w := range found {
		lines = append(lines, w.Message)
	}
	if len(lines) == 0 {
		lines = []string{"Every part serves."}
	}
	return diagreport.Section{Source: sectionSource, Title: "Parts", Text: strings.Join(lines, "\n"), Attrs: attrs}
}

// diagnoseParts is the diagnosis while a part does not serve or the start found
// a database missing: both outrank a lost connection.
func (s *serverReports) diagnoseParts() diagreport.Diagnosis {
	if len(s.parts.found()) > 0 {
		return diagreport.Diagnosis{
			Code: serverCodeStore, Responsibility: diagreport.ResponsibilityEnvironment, Shared: diagreport.ResponsibilityOpen,
			Summary: "A database was missing or empty beside other data of this installation, and a new one was started in its place.",
			Steps: []diagreport.StepHint{
				{ID: "store-storage", Text: "Check that the storage directory is the intended one, mounted and complete."},
				{ID: "store-restore", Text: "Stop the server and restore a backup, if the devices or the pairings are gone."},
			},
		}
	}
	down := slices.DeleteFunc(s.parts.missing(), func(p part) bool { return p.State == partPending })
	if len(down) == 0 {
		return diagreport.Diagnosis{}
	}
	return diagreport.Diagnosis{
		Code: serverCodeParts, Responsibility: diagreport.ResponsibilityEnvironment, Shared: diagreport.ResponsibilityOpen,
		Summary: "A part of the server did not start; the others serve.",
		Steps: []diagreport.StepHint{
			{ID: "part-reason", Text: "Read the section Parts: it names the part and the reason. One that is retrying starts by itself once the reason has passed; for one that failed, correct the reason and restart the server."},
		},
		Evidence: []string{fmt.Sprintf("%d part(s) did not serve when the report was cut.", len(down))},
	}
}

// consumerLines are the connections open now, oldest first, and their
// addresses as attributes (hashed in the public variant).
func (s *serverReports) consumerLinesLocked(now time.Time) ([]string, []diagreport.Attr) {
	recs := make([]protocol.ConnRecord, 0, len(s.open))
	for _, rec := range s.open {
		recs = append(recs, rec)
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].Opened.Before(recs[j].Opened) })
	lines := make([]string, 0, len(recs))
	attrs := make([]diagreport.Attr, 0, len(recs))
	for _, rec := range recs {
		half, named := halfOf(rec)
		lines = append(lines, fmt.Sprintf("%s %s since %s (%s), User-Agent: %s", rec.ID, half,
			rec.Opened.UTC().Format(time.RFC3339), now.Sub(rec.Opened).Round(time.Second), orNone(rec.UserAgent)))
		attrs = append(attrs, diagreport.Attr{Key: rec.ID + ".address", Value: remoteHost(rec.Remote)})
		attrs = append(attrs, named...)
	}
	return lines, attrs
}

// halfOf is rec's half as a report's text names it, and the attribute
// that carries the node key of a /bridge/<key> connection: the key is the
// slug of the node's label (allocKey), a name of the user's home, so the
// text says /bridge and the key is a "name" attribute, hashed in the
// public variant — and with it every mention of the key in free text.
func halfOf(rec protocol.ConnRecord) (string, []diagreport.Attr) {
	key, ok := strings.CutPrefix(rec.Half, "/bridge/")
	if !ok || key == "" {
		return rec.Half, nil
	}
	return "/bridge", []diagreport.Attr{{Key: rec.ID + ".name", Value: key}}
}

func (s *serverReports) consumersSectionLocked(now time.Time) diagreport.Section {
	lines, attrs := s.consumerLinesLocked(now)
	if len(lines) == 0 {
		lines = []string{"No consumer is connected."}
	}
	return diagreport.Section{Source: sectionSource, Title: "Connected consumers", Text: strings.Join(lines, "\n"), Attrs: attrs}
}

func (s *serverReports) endsSectionLocked() diagreport.Section {
	causes := []string{protocol.EndClosed, protocol.EndClosedError, protocol.EndDropped, protocol.EndTerminated, protocol.EndServer}
	counts := make([]string, 0, len(causes))
	for _, c := range causes {
		counts = append(counts, fmt.Sprintf("%s %d", c, s.counts[c]))
	}
	ends := s.ends
	if len(ends) > shownConnEnds {
		ends = ends[len(ends)-shownConnEnds:]
	}
	lines := make([]string, 0, 1+len(ends))
	lines = append(lines, "Since the start: "+strings.Join(counts, ", "))
	attrs := make([]diagreport.Attr, 0, len(ends))
	for i := range ends {
		e := &ends[i]
		half, named := halfOf(e.rec)
		line := fmt.Sprintf("%s %s %s %s after %s", e.end.Closed.UTC().Format(time.RFC3339), e.rec.ID, half, e.end.Cause,
			e.end.Closed.Sub(e.rec.Opened).Round(time.Second))
		if e.end.Code >= 0 {
			line += fmt.Sprintf(", close status %d", e.end.Code)
		}
		if e.end.Detail != "" {
			line += ", " + e.end.Detail
		}
		line += ", User-Agent: " + orNone(e.rec.UserAgent)
		lines = append(lines, line)
		attrs = append(attrs, diagreport.Attr{Key: e.rec.ID + ".address", Value: remoteHost(e.rec.Remote)})
		attrs = append(attrs, named...)
	}
	return diagreport.Section{Source: sectionSource, Title: "Connection ends", Text: strings.Join(lines, "\n"), Attrs: attrs}
}

// diagnoseLocked reads the ends of the last recentEnds: a connection the
// network dropped first, then one the server ended for its client.
func (s *serverReports) diagnoseLocked(now time.Time) diagreport.Diagnosis {
	if d := s.diagnoseParts(); d.Code != "" {
		return d
	}
	var dropped, terminated int
	var lastDropped, lastTerminated time.Time
	for i := range s.ends {
		e := &s.ends[i]
		if now.Sub(e.end.Closed) > recentEnds {
			continue
		}
		switch e.end.Cause {
		case protocol.EndDropped:
			dropped++
			lastDropped = e.end.Closed
		case protocol.EndTerminated:
			terminated++
			lastTerminated = e.end.Closed
		}
	}
	switch {
	case dropped > 0:
		return diagreport.Diagnosis{
			Code: serverCodeDropped, Responsibility: diagreport.ResponsibilityEnvironment, Shared: diagreport.ResponsibilityOpen,
			Summary: "WebSocket connections broke without a close frame: the network, a proxy or the consumer ended them.",
			Steps: []diagreport.StepHint{
				{ID: "ws-proxy-timeout", Text: "If a reverse proxy or an Ingress sits between the consumer and the server, raise its idle timeout above 90 seconds (the server pings every connection every 30 seconds)."},
				{ID: "ws-network", Text: "Check the network between the consumer and this host at the times listed (Wi-Fi power saving, a restarting router or VPN)."},
				{ID: "ws-consumer-log", Text: "Read the consumer's log at the times listed: a consumer that crashed or restarted ends its connection without a close frame."},
			},
			Evidence: []string{fmt.Sprintf("%d connection(s) dropped in the last 24 hours, the last at %s.", dropped, lastDropped.UTC().Format(time.RFC3339))},
			Likely:   true,
		}
	case terminated > 0:
		return diagreport.Diagnosis{
			Code: serverCodeUnresponsive, Responsibility: diagreport.ResponsibilityOpen, Shared: diagreport.ResponsibilityEnvironment,
			Summary: "The server ended connections whose consumer did not read its messages or answer its pings in time.",
			Steps: []diagreport.StepHint{
				{ID: "ws-consumer-load", Text: "Check the consumer's load at the times listed: a consumer that stops reading lets the server's queue fill until it closes the connection."},
				{ID: "ws-network", Text: "Check the network between the consumer and this host at the times listed (Wi-Fi power saving, a restarting router or VPN)."},
			},
			Evidence: []string{fmt.Sprintf("%d connection(s) ended by the server in the last 24 hours, the last at %s.", terminated, lastTerminated.UTC().Format(time.RFC3339))},
		}
	}
	return diagreport.Diagnosis{}
}

// hostSection is the server's section of a report go-fabric keeps: its
// versions and the consumers connected when the report was cut
// (diagreport.SectionSource).
func (s *serverReports) hostSection(_ context.Context, _ *diagreport.Report) []diagreport.Section {
	s.mu.Lock()
	lines, attrs := s.consumerLinesLocked(s.now())
	s.mu.Unlock()
	if len(lines) == 0 {
		lines = []string{"No consumer is connected."}
	}
	text := strings.Join(versionLines(), "\n") + "\n\nConnected consumers:\n" + strings.Join(lines, "\n")
	return []diagreport.Section{{Source: sectionSource, Title: "Server and consumers", Text: text, Attrs: attrs}}
}

// remoteHost is a RemoteAddr without its port: the port of a client is
// drawn per connection and says nothing about the consumer.
func remoteHost(remote string) string {
	if h, _, err := net.SplitHostPort(remote); err == nil {
		return h
	}
	return remote
}

func orNone(v string) string {
	if v == "" {
		return "(none)"
	}
	return v
}

// The server's reports as go-fabric-ui's port (withServer merges them).

var _ fabricui.DiagnosticReportSource = (*serverReports)(nil)

// Reports lists the kept reports, newest first; kind "" or server.
func (s *serverReports) Reports(kind string) []fabricui.ReportSummary {
	if kind != "" && kind != protocol.ReportKindServer {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]fabricui.ReportSummary, 0, len(s.reports))
	for i := len(s.reports) - 1; i >= 0; i-- {
		out = append(out, s.reports[i].summary())
	}
	return out
}

// Report is the kept report id.
func (s *serverReports) Report(id string) (fabricui.ReportDocument, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rep := range s.reports {
		if rep.r.ID == id {
			return rep, true
		}
	}
	return nil, false
}

// Diagnose cuts a server report now; another kind is not the server's.
func (s *serverReports) Diagnose(ctx context.Context, req fabricui.DiagnoseRequest) (fabricui.ReportDocument, error) {
	if req.Kind != protocol.ReportKindServer {
		return nil, fmt.Errorf("%w: the server cuts kind %s, not %q", fabricui.ErrInvalidArgument, protocol.ReportKindServer, req.Kind)
	}
	if req.Node != 0 || req.FabricIndex != 0 || req.Endpoint != nil || !req.Since.IsZero() {
		return nil, fmt.Errorf("%w: kind %s takes no node, fabric, endpoint or since", fabricui.ErrInvalidArgument, protocol.ReportKindServer)
	}
	return s.cut(ctx, diagreport.TriggerOnDemand), nil
}

// OnReport registers fn for every report kept from now on.
func (s *serverReports) OnReport(fn func(context.Context, fabricui.ReportSummary)) (unsubscribe func()) {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.obsSeq++
	id := s.obsSeq
	s.observer[id] = fn
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.observer, id)
	}
}

var _ fabricui.ReportDocument = (*serverReport)(nil)

// Summary is the report's head with its trigger, which go-fabric's
// Summary takes from the kinds it knows only.
func (rep *serverReport) summary() fabricui.ReportSummary {
	h := rep.r.Summary()
	return fabricui.ReportSummary{
		ID: h.ID, Kind: string(h.Kind), Role: string(h.Role), Start: h.Start, End: h.End, Outcome: string(h.Outcome),
		Code: string(h.Code), Responsibility: string(h.Responsibility), Summary: h.Summary, Trigger: rep.trigger,
	}
}

// Summary implements fabricui.ReportDocument.
func (rep *serverReport) Summary() fabricui.ReportSummary { return rep.summary() }

// JSON implements fabricui.ReportDocument: go-fabric's rendering.
func (rep *serverReport) JSON(v fabricui.ReportVariant) ([]byte, error) {
	return rep.r.JSON(diagreport.Variant(v))
}

// Markdown implements fabricui.ReportDocument: go-fabric's rendering.
func (rep *serverReport) Markdown(v fabricui.ReportVariant) string {
	return rep.r.Markdown(diagreport.Variant(v))
}

// connObserver is s as a half's protocol.ConnObserver; nil for none.
func connObserver(s *serverReports) protocol.ConnObserver {
	if s == nil {
		return nil
	}
	return s
}
