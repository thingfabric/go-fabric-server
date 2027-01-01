// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/diagreport"
	"thingfabric.dev/go-fabric/fabrictest"

	"thingfabric.dev/go-fabric-ui/fabricui"

	"thingfabric.dev/go-fabric-server/protocol"
)

// testServerReports is a recorder on a clock the test moves.
func testServerReports(now *time.Time) *serverReports {
	s := newServerReports(nil)
	s.now = func() time.Time { return *now }
	s.started = *now
	return s
}

// TestServerReportConnections: an open connection is listed with its
// User-Agent, a dropped one cuts a report at once and a second drop
// within autoReportEvery does not; the diagnosis names the drop.
func TestServerReportConnections(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s := testServerReports(&now)
	var heard []fabricui.ReportSummary
	stop := s.OnReport(func(_ context.Context, h fabricui.ReportSummary) { heard = append(heard, h) })
	defer stop()
	ha := protocol.ConnRecord{Half: "/ws", ID: "ws1", Remote: "192.168.1.20:51234", UserAgent: "Python/3.13 aiohttp/3.12", Opened: now}
	host := protocol.ConnRecord{Half: "/bridge/default", ID: "bridge1", Remote: "[fd00::5]:40000", UserAgent: "loom/1.2", Opened: now}
	s.ConnOpened(t.Context(), ha)
	s.ConnOpened(t.Context(), host)
	now = now.Add(time.Hour)
	s.ConnClosed(t.Context(), host, protocol.ConnEnd{Closed: now, Cause: protocol.EndDropped, Code: -1, Detail: "read tcp [fd00::1]:5580->[fd00::5]:40000: connection reset by peer"})
	if len(heard) != 1 || heard[0].Kind != protocol.ReportKindServer || heard[0].Trigger != triggerConnectionLost || heard[0].Code != serverCodeDropped || heard[0].Outcome != "failed" {
		t.Fatalf("heard %+v", heard)
	}
	now = now.Add(time.Minute)
	s.ConnClosed(t.Context(), host, protocol.ConnEnd{Closed: now, Cause: protocol.EndDropped, Code: -1})
	if len(heard) != 1 {
		t.Fatalf("a second drop within %s cut a report: %d", autoReportEvery, len(heard))
	}
	doc, ok := s.Report(heard[0].ID)
	if !ok {
		t.Fatal("the cut report is not kept")
	}
	full := doc.Markdown(fabricui.ReportFull)
	for _, want := range []string{"ws1 /ws since", "Python/3.13 aiohttp/3.12", "bridge1 /bridge dropped after 1h0m0s", "schema_version 15", "bridge_schema_version 5"} {
		if !strings.Contains(full, want) {
			t.Errorf("full variant lacks %q:\n%s", want, full)
		}
	}
	b, err := doc.JSON(fabricui.ReportPublic)
	if err != nil {
		t.Fatal(err)
	}
	pub := string(b)
	for _, leak := range []string{"192.168.1.20", "fd00::5", "fd00::1"} {
		if strings.Contains(pub, leak) {
			t.Errorf("the public variant names %s:\n%s", leak, pub)
		}
	}
	if !strings.Contains(pub, "Python/3.13 aiohttp/3.12") || !strings.Contains(pub, `"kind": "server"`) {
		t.Errorf("the public variant lost the consumer's version or the kind:\n%s", pub)
	}
	r, err := diagreport.Parse(b)
	if err != nil || r.Variant != diagreport.Public || len(r.Salt) != 0 {
		t.Fatalf("public report %v %+v", err, r)
	}
}

// TestServerReportNodeKey: the key of a /bridge/<key> connection is the
// slug of the user's node label; the public variant names it nowhere,
// neither in the server's own report nor in the section every go-fabric
// report carries.
func TestServerReportNodeKey(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s := testServerReports(&now)
	key, err := testRegistry(t, 8, nodeSpec{Discriminator: 3840}).allocKey("Wohnzimmer Licht")
	if err != nil {
		t.Fatal(err)
	}
	if key != "wohnzimmer-licht" {
		t.Fatalf("key %q", key)
	}
	open := protocol.ConnRecord{Half: "/bridge/" + key, ID: "bridge1", Remote: "192.168.1.30:40000", UserAgent: "loom/1.2", Opened: now}
	gone := protocol.ConnRecord{Half: "/bridge/" + key, ID: "bridge2", Remote: "192.168.1.30:40001", UserAgent: "loom/1.2", Opened: now}
	s.ConnOpened(t.Context(), open)
	s.ConnOpened(t.Context(), gone)
	now = now.Add(time.Minute)
	s.ConnClosed(t.Context(), gone, protocol.ConnEnd{Closed: now, Cause: protocol.EndDropped, Code: -1, Detail: "read: connection reset by peer"})
	heads := s.Reports("")
	if len(heads) != 1 {
		t.Fatalf("heads %+v", heads)
	}
	doc, _ := s.Report(heads[0].ID)
	full, err := doc.JSON(fabricui.ReportFull)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(full), key) || !strings.Contains(string(full), "bridge1 /bridge since") {
		t.Errorf("the full variant lost the key or the half:\n%s", full)
	}
	pub, err := doc.JSON(fabricui.ReportPublic)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(pub)), "wohnzimmer") {
		t.Errorf("the public variant names the node's label:\n%s", pub)
	}
	r := &diagreport.Report{Schema: diagreport.SchemaID, ID: "x", Kind: diagreport.KindPairing, Salt: []byte("0123456789abcdef")}
	r.Sections = s.hostSection(context.Background(), r)
	section, err := json.Marshal(r.Public())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(section)), "wohnzimmer") {
		t.Errorf("the host section's public variant names the node's label:\n%s", section)
	}
}

// TestServerReportDiagnose: kind server on demand, nothing else; a quiet
// server succeeds without a diagnosis; the list is newest first and
// bounded.
func TestServerReportDiagnose(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s := testServerReports(&now)
	ctx := context.Background()
	if _, err := s.Diagnose(ctx, fabricui.DiagnoseRequest{Kind: "startup"}); !errors.Is(err, fabricui.ErrInvalidArgument) {
		t.Errorf("startup: %v", err)
	}
	if _, err := s.Diagnose(ctx, fabricui.DiagnoseRequest{Kind: protocol.ReportKindServer, Node: 1}); !errors.Is(err, fabricui.ErrInvalidArgument) {
		t.Errorf("with a node: %v", err)
	}
	var last string
	for range keptServerReports + 3 {
		now = now.Add(time.Second)
		d, err := s.Diagnose(ctx, fabricui.DiagnoseRequest{Kind: protocol.ReportKindServer})
		if err != nil {
			t.Fatal(err)
		}
		h := d.Summary()
		if h.Outcome != "succeeded" || h.Code != "" || h.Trigger != diagreport.TriggerOnDemand || h.Role != serverRole {
			t.Fatalf("quiet server %+v", h)
		}
		last = h.ID
	}
	heads := s.Reports("")
	if len(heads) != keptServerReports || heads[0].ID != last {
		t.Fatalf("%d reports, first %s, want %d and %s", len(heads), heads[0].ID, keptServerReports, last)
	}
	if len(s.Reports("pairing")) != 0 {
		t.Error("the server lists another kind")
	}
}

// TestServerReportTerminated: an end the server forced is diagnosed as an
// unresponsive consumer; one older than a day is not weighed.
func TestServerReportTerminated(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s := testServerReports(&now)
	rec := protocol.ConnRecord{Half: "/ws", ID: "ws1", Remote: "127.0.0.1:1", Opened: now}
	s.ConnOpened(t.Context(), rec)
	s.ConnClosed(t.Context(), rec, protocol.ConnEnd{Closed: now, Cause: protocol.EndTerminated, Code: -1, Detail: "no pong or message for 3 keepalive pings"})
	h := s.Reports("")[0]
	if h.Code != serverCodeUnresponsive {
		t.Fatalf("%+v", h)
	}
	now = now.Add(25 * time.Hour)
	d, err := s.Diagnose(context.Background(), fabricui.DiagnoseRequest{Kind: protocol.ReportKindServer})
	if err != nil || d.Summary().Code != "" {
		t.Fatalf("a day later: %v %+v", err, d.Summary())
	}
}

// TestHostSection: the server's section in a go-fabric report names the
// versions and the consumers connected, the address as an attribute.
func TestHostSection(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s := testServerReports(&now)
	s.ConnOpened(t.Context(), protocol.ConnRecord{Half: "/ws", ID: "ws4", Remote: "10.0.0.9:4444", UserAgent: "HomeAssistant/2026.12", Opened: now})
	secs := s.hostSection(context.Background(), &diagreport.Report{})
	if len(secs) != 1 || secs[0].Source != sectionSource || !strings.Contains(secs[0].Text, "HomeAssistant/2026.12") || !strings.Contains(secs[0].Text, "go-fabric-server ") {
		t.Fatalf("%+v", secs)
	}
	if len(secs[0].Attrs) != 1 || secs[0].Attrs[0] != (diagreport.Attr{Key: "ws4.address", Value: "10.0.0.9"}) {
		t.Errorf("attrs %+v", secs[0].Attrs)
	}
}

// fakeSource is a go-fabric-ui report source with one report.
type fakeSource struct {
	head    fabricui.ReportSummary
	refusal error
}

func (f fakeSource) Reports(kind string) []fabricui.ReportSummary {
	if kind != "" && kind != f.head.Kind {
		return nil
	}
	return []fabricui.ReportSummary{f.head}
}

func (f fakeSource) Report(id string) (fabricui.ReportDocument, bool) { return nil, false }

func (f fakeSource) Diagnose(context.Context, fabricui.DiagnoseRequest) (fabricui.ReportDocument, error) {
	return nil, f.refusal
}

func (f fakeSource) OnReport(func(context.Context, fabricui.ReportSummary)) func() { return func() {} }

// TestWithServer: the server's kind is merged into a role's list, newest
// first, cut by kind server and read by id; the wire maps the port's
// refusals and the head.
func TestWithServer(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	srv := testServerReports(&now)
	ep := datatype.EndpointNumber(3)
	src := fakeSource{head: fabricui.ReportSummary{ID: "r1", Kind: "command", Start: now.Add(-time.Hour), Node: 7, FabricIndex: 2, Endpoint: &ep}}
	w := withServer{src: src, srv: srv}
	d, err := w.Diagnose(context.Background(), fabricui.DiagnoseRequest{Kind: protocol.ReportKindServer})
	if err != nil {
		t.Fatal(err)
	}
	heads := w.Reports("")
	if len(heads) != 2 || heads[0].ID != d.Summary().ID || heads[1].ID != "r1" {
		t.Fatalf("merged %+v", heads)
	}
	if got := w.Reports("command"); len(got) != 1 || got[0].ID != "r1" {
		t.Errorf("by kind %+v", got)
	}
	if _, ok := w.Report(d.Summary().ID); !ok {
		t.Error("the server's report is not read by id")
	}
	wire := wireReports{w}.Reports("command")[0]
	if wire.NodeID != 7 || wire.FabricIndex != 2 || wire.Endpoint == nil || *wire.Endpoint != 3 {
		t.Errorf("wire head %+v", wire)
	}
	for _, tc := range []struct{ from, to error }{
		{fabricui.ErrInvalidArgument, protocol.ErrReportArgument},
		{fabricui.ErrNodeNotFound, protocol.ErrReportNodeNotFound},
		{fabricui.ErrEndpointNotFound, protocol.ErrReportNotFound},
		{fabricui.ErrNoRecord, protocol.ErrReportNoRecord},
		{fabricui.ErrNotImplemented, protocol.ErrReportNotImplemented},
	} {
		_, err := wireReports{withServer{src: fakeSource{refusal: tc.from}, srv: srv}}.Diagnose(context.Background(), protocol.DiagnoseRequest{Kind: "startup"})
		if !errors.Is(err, tc.to) {
			t.Errorf("%v: %v", tc.from, err)
		}
	}
	b, _ := json.Marshal(wire)
	if !strings.Contains(string(b), `"node_id":7`) {
		t.Errorf("%s", b)
	}
}

// TestCheckIssueURL: http(s) with a host and no credentials passes, the
// former default becomes the current one, off and blank offer none,
// anything else is refused without echoing a credential.
func TestCheckIssueURL(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{DefaultIssueURL, DefaultIssueURL},
		{legacyDefaultIssueURL, DefaultIssueURL},
		{" " + legacyDefaultIssueURL + " ", DefaultIssueURL},
		{" https://git.example/x/issues/new?t={title}&b={body} ", "https://git.example/x/issues/new?t={title}&b={body}"},
		{"off", ""},
		{"", ""},
	} {
		got, err := checkIssueURL(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("%q: %q %v", tc.in, got, err)
		}
	}
	for _, in := range []string{"ftp://example.org/x", "javascript:alert(1)", "https:///nohost", "https://user:hunter2@example.org/x", "::"} {
		_, err := checkIssueURL(in)
		if err == nil {
			t.Errorf("%q passed", in)
			continue
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("the refusal echoes the password: %v", err)
		}
	}
}

// TestDefaultIssueURLOpensTheBugForm: the default opens the bug form with
// the issue text in its report field, the one the issue guard accepts a
// generated report in, not a free body it closes.
func TestDefaultIssueURLOpensTheBugForm(t *testing.T) {
	u, err := url.Parse(DefaultIssueURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("template") != "bug_report.yml" || q.Get("report") != "{body}" || q.Get("title") != "{title}" || q.Has("body") {
		t.Errorf("default issue URL %s: want template=bug_report.yml, title={title}, report={body}, no body", DefaultIssueURL)
	}
	form, err := os.ReadFile(filepath.Join("..", "..", ".github", "ISSUE_TEMPLATE", "bug_report.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(form), "\n    id: report\n") {
		t.Error("bug_report.yml has no report field for the default issue URL to fill")
	}
}

// TestRemoveStoreLock: deleting a node whose store is known closed
// removes go-fabric's instance lock and its pid file with the store; one
// not known closed keeps both.
func TestRemoveStoreLock(t *testing.T) {
	r := testRegistry(t, 8, nodeSpec{Discriminator: 3840})
	base := filepath.Join(r.dir, registryStore("kitchen"))
	write := func() {
		for _, suffix := range []string{"", "-wal", ".lock", ".pid", snapshotSuffix} {
			if err := os.WriteFile(base+suffix, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	write()
	files, err := r.storeFiles("kitchen")
	if err != nil || len(files) != 4 {
		t.Fatalf("store files %v %v", files, err)
	}
	if err := r.removeStore("kitchen", false); err != nil {
		t.Fatal(err)
	}
	left, _ := filepath.Glob(base + "*")
	slices.Sort(left)
	if want := []string{base + ".lock", base + ".pid"}; !slices.Equal(left, want) {
		t.Errorf("not closed: left %v, want %v", left, want)
	}
	write()
	if err := r.removeStore("kitchen", true); err != nil {
		t.Fatal(err)
	}
	left, _ = filepath.Glob(base + "*")
	if len(left) != 0 {
		t.Errorf("closed: left %v", left)
	}
}

// TestControllerDiagnose cuts the controller's reports on a real keeper
// through controllerReports, which serves gofabric.ControllerReports (the
// controller pages' source, go-fabric-ui v0.25.0) with the server's kind:
// the startup self-test carries the server's section addSections hooked
// in, the merged source lists it, and a reachability or update without a
// commissioned node — node 0 included — is ErrNodeNotFound, a kind the
// controller does not cut ErrInvalidArgument, as the pages answer.
func TestControllerDiagnose(t *testing.T) {
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: discard()})
	r := &ctrlRig{t: t, site: site, path: filepath.Join(t.TempDir(), "fabric-server.db")}
	if err := r.open(nil, false, func(c *controller.Controller) {
		ctx := context.Background()
		srv := newServerReports(nil)
		srv.addSections(c)
		srv.ConnOpened(t.Context(), protocol.ConnRecord{Half: "/ws", ID: "ws1", Remote: "10.0.0.9:4444", UserAgent: "HomeAssistant/2026.12", Opened: time.Now()})
		src := controllerReports(c, srv)
		doc, err := src.Diagnose(ctx, fabricui.DiagnoseRequest{Kind: fabricui.DiagnoseStartup})
		if err != nil {
			t.Fatal(err)
		}
		full, err := doc.JSON(fabricui.ReportFull)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(full), sectionSource) || !strings.Contains(string(full), "HomeAssistant/2026.12") {
			t.Errorf("the startup report lacks the server's section: %s", full)
		}
		if !slices.ContainsFunc(src.Reports(string(diagreport.KindStartup)), func(h fabricui.ReportSummary) bool { return h.ID == doc.Summary().ID }) {
			t.Errorf("the merged source does not list %s", doc.Summary().ID)
		}
		for _, req := range []fabricui.DiagnoseRequest{
			{Kind: fabricui.DiagnoseReachability},
			{Kind: fabricui.DiagnoseReachability, Node: 77},
			{Kind: fabricui.DiagnoseUpdate, Node: 77},
		} {
			if _, err := src.Diagnose(ctx, req); !errors.Is(err, fabricui.ErrNodeNotFound) {
				t.Errorf("%s of node %d: %v", req.Kind, req.Node, err)
			}
		}
		if _, err := src.Diagnose(ctx, fabricui.DiagnoseRequest{Kind: fabricui.DiagnoseComposition}); !errors.Is(err, fabricui.ErrInvalidArgument) {
			t.Errorf("composition: %v", err)
		}
	}); err != nil {
		t.Fatal(err)
	}
}

// TestPageReports: a node's pages serve the node's reports through its
// switch with the server's kind (fabricui.NodeEntry.Reports, go-fabric-ui
// v0.25.0), so a server report cut on /bridge is listed on the node's
// pages; without the server's kind the pages serve the node's alone.
func TestPageReports(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	h := &bridgeHalf{sw: fabricui.NewPendingNodeSwitch(fabricui.NodePending{Reason: "waiting"})}
	if (*nodeLifecycle)(nil).pageReports(h) != nil || (&nodeLifecycle{}).pageReports(h) != nil {
		t.Fatal("a lifecycle without the server's kind gave the pages a source")
	}
	l := &nodeLifecycle{reports: testServerReports(&now)}
	src := l.pageReports(h)
	d, err := src.Diagnose(context.Background(), fabricui.DiagnoseRequest{Kind: protocol.ReportKindServer})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(src.Reports(""), func(s fabricui.ReportSummary) bool { return s.ID == d.Summary().ID }) {
		t.Errorf("the pages do not list the server's report %s", d.Summary().ID)
	}
	if _, ok := src.Report(d.Summary().ID); !ok {
		t.Error("the pages do not read the server's report by id")
	}
	hd, ok := src.(fabricui.HostDiagnoser)
	if !ok || !slices.Equal(hd.DiagnoseKinds(), []string{protocol.ReportKindServer}) {
		t.Errorf("the pages are not offered the server's kind to cut: %v", src)
	}
	if (withServer{src: src}).DiagnoseKinds() != nil {
		t.Error("a source without the server's kind declares it")
	}
}
