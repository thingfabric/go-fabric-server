// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric-server/protocol"
)

// fakeReports is a protocol.ReportSource over a fixed list.
type fakeReports struct {
	heads   []protocol.ReportSummary
	got     protocol.DiagnoseRequest
	refusal error
	fn      func(context.Context, protocol.ReportSummary)
}

type fakeDoc struct{ h protocol.ReportSummary }

func (d fakeDoc) Summary() protocol.ReportSummary { return d.h }
func (d fakeDoc) JSON(full bool) ([]byte, error) {
	return fmt.Appendf(nil, `{"id":%q,"variant":%q}`, d.h.ID, variantName(full)), nil
}
func (d fakeDoc) Markdown(full bool) string { return "## " + d.h.ID + " " + variantName(full) }

func variantName(full bool) string {
	if full {
		return "full"
	}
	return "public"
}

func (f *fakeReports) Reports(kind string) []protocol.ReportSummary {
	var out []protocol.ReportSummary
	for i := range f.heads {
		if kind == "" || f.heads[i].Kind == kind {
			out = append(out, f.heads[i])
		}
	}
	return out
}

func (f *fakeReports) Report(id string) (protocol.ReportDocument, bool) {
	for i := range f.heads {
		if f.heads[i].ID == id {
			return fakeDoc{f.heads[i]}, true
		}
	}
	return nil, false
}

func (f *fakeReports) Diagnose(_ context.Context, req protocol.DiagnoseRequest) (protocol.ReportDocument, error) {
	f.got = req
	if f.refusal != nil {
		return nil, f.refusal
	}
	return fakeDoc{protocol.ReportSummary{ID: "new", Kind: req.Kind}}, nil
}

func (f *fakeReports) OnReport(fn func(context.Context, protocol.ReportSummary)) func() {
	f.fn = fn
	return func() { f.fn = nil }
}

func reportHeads() []protocol.ReportSummary {
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	ep := uint16(3)
	return []protocol.ReportSummary{
		{ID: "a", Kind: "pairing", Start: t0},
		{ID: "b", Kind: "reachability", Start: t0.Add(2 * time.Minute), NodeID: 7, FabricIndex: 1},
		{ID: "c", Kind: "command", Start: t0.Add(time.Minute), Endpoint: &ep},
		{ID: "d", Kind: "server", Start: t0.Add(3 * time.Minute)},
	}
}

func ids(t *testing.T, v any) string {
	t.Helper()
	heads, ok := v.([]protocol.ReportSummary)
	if !ok {
		t.Fatalf("result %T", v)
	}
	out := make([]string, 0, len(heads))
	for i := range heads {
		out = append(out, heads[i].ID)
	}
	return strings.Join(out, ",")
}

// TestListReports: newest first, every filter, the limit; an empty list
// is [] on the wire, not null.
func TestListReports(t *testing.T) {
	src := &fakeReports{heads: reportHeads()}
	for _, tc := range []struct{ args, want string }{
		{``, "d,b,c,a"},
		{`{"kind":"server"}`, "d"},
		{`{"node_id":7}`, "b"},
		{`{"fabric_index":1}`, "b"},
		{`{"endpoint":3}`, "c"},
		{`{"limit":2}`, "d,b"},
		{`{"kind":"camera"}`, ""},
	} {
		got, perr := protocol.ListReports("get_diagnostic_reports", src, json.RawMessage(tc.args))
		if perr != nil {
			t.Fatalf("%s: %v", tc.args, perr)
		}
		if ids(t, got) != tc.want {
			t.Errorf("%s: %s, want %s", tc.args, ids(t, got), tc.want)
		}
	}
	got, _ := protocol.ListReports("get_diagnostic_reports", src, json.RawMessage(`{"kind":"camera"}`))
	if b := protocol.MustEncode(got); string(b) != "[]" {
		t.Errorf("empty list %s", b)
	}
	if _, perr := protocol.ListReports("get_diagnostic_reports", src, json.RawMessage(`{"limit":-1}`)); perr == nil || perr.ErrorCode != protocol.InvalidArguments {
		t.Errorf("negative limit: %v", perr)
	}
	if _, perr := protocol.ListReports("get_diagnostic_reports", src, json.RawMessage(`{"node_id":"7"}`)); perr == nil || perr.ErrorCode != protocol.InvalidArguments {
		t.Errorf("string node_id: %v", perr)
	}
}

// TestGetReport: the public variant as JSON by default, full and
// Markdown on request; a report not kept and a bad rendering are 8.
func TestGetReport(t *testing.T) {
	src := &fakeReports{heads: reportHeads()}
	render := func(args string) protocol.ReportResult {
		t.Helper()
		v, perr := protocol.GetReport("get_diagnostic_report", src, json.RawMessage(args))
		if perr != nil {
			t.Fatalf("%s: %v", args, perr)
		}
		return v.(protocol.ReportResult)
	}
	r := render(`{"report_id":"b"}`)
	if r.Variant != "public" || r.Format != "json" || string(r.Report) != `{"id":"b","variant":"public"}` || r.Summary.ID != "b" {
		t.Errorf("default %+v %s", r, r.Report)
	}
	r = render(`{"report_id":"b","variant":"full","format":"markdown"}`)
	if r.Variant != "full" || r.Format != "markdown" || string(r.Report) != `"## b full"` {
		t.Errorf("full markdown %+v %s", r, r.Report)
	}
	for _, args := range []string{`{}`, `{"report_id":"zz"}`, `{"report_id":"b","variant":"secret"}`, `{"report_id":"b","format":"html"}`} {
		if _, perr := protocol.GetReport("get_diagnostic_report", src, json.RawMessage(args)); perr == nil || perr.ErrorCode != protocol.InvalidArguments {
			t.Errorf("%s: %v", args, perr)
		}
	}
}

// TestDiagnose: the request reaches the source as sent, and each refusal
// maps onto its code.
func TestDiagnose(t *testing.T) {
	src := &fakeReports{}
	v, perr := protocol.Diagnose(context.Background(), "diagnose", src, json.RawMessage(`{"kind":"command","node_id":18446744069414584320,"fabric_index":2,"endpoint":4,"since":"2026-12-15T10:00:00Z","variant":"full"}`))
	if perr != nil {
		t.Fatal(perr)
	}
	if got := src.got; got.Kind != "command" || got.NodeID != 18446744069414584320 || got.FabricIndex != 2 || got.Endpoint == nil || *got.Endpoint != 4 || !got.Since.Equal(time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("request %+v", got)
	}
	if r := v.(protocol.ReportResult); r.Variant != "full" || r.Summary.ID != "new" {
		t.Errorf("result %+v", r)
	}
	for _, args := range []string{`{}`, `{"kind":"startup","since":"yesterday"}`} {
		if _, perr := protocol.Diagnose(context.Background(), "diagnose", src, json.RawMessage(args)); perr == nil || perr.ErrorCode != protocol.InvalidArguments {
			t.Errorf("%s: %v", args, perr)
		}
	}
	for _, tc := range []struct {
		err  error
		code protocol.ErrorCode
	}{
		{protocol.ErrReportArgument, protocol.InvalidArguments},
		{protocol.ErrReportNodeNotFound, protocol.NodeNotExists},
		{protocol.ErrReportNotFound, protocol.InvalidArguments},
		{protocol.ErrReportNoRecord, protocol.InvalidArguments},
		{protocol.ErrReportNotImplemented, protocol.InvalidCommand},
		{errors.New("boom"), protocol.UnknownError},
	} {
		src.refusal = fmt.Errorf("wrapped: %w", tc.err)
		_, perr := protocol.Diagnose(context.Background(), "diagnose", src, json.RawMessage(`{"kind":"startup"}`))
		if perr == nil || perr.ErrorCode != tc.code || !strings.HasPrefix(perr.Details, "diagnose: ") {
			t.Errorf("%v: %+v", tc.err, perr)
		}
	}
}

// TestEndOf classifies a connection's end.
func TestEndOf(t *testing.T) {
	at := time.Now()
	for _, tc := range []struct {
		name       string
		err        error
		terminated string
		closing    bool
		cause      string
		code       int
	}{
		{"normal", websocket.CloseError{Code: websocket.StatusNormalClosure}, "", false, protocol.EndClosed, 1000},
		{"going away", websocket.CloseError{Code: websocket.StatusGoingAway}, "", false, protocol.EndClosed, 1001},
		{"policy", websocket.CloseError{Code: websocket.StatusPolicyViolation, Reason: "nope"}, "", false, protocol.EndClosedError, 1008},
		{"dropped", errors.New("read tcp: connection reset by peer"), "", false, protocol.EndDropped, -1},
		{"terminated", errors.New("aborted"), "no pong", false, protocol.EndTerminated, -1},
		{"server", errors.New("closed"), "", true, protocol.EndServer, -1},
	} {
		e := protocol.EndOf(at, tc.err, tc.terminated, tc.closing)
		if e.Cause != tc.cause || e.Code != tc.code || !e.Closed.Equal(at) {
			t.Errorf("%s: %+v", tc.name, e)
		}
	}
	// A client's close reason is its free text: only the code is kept.
	if e := protocol.EndOf(at, websocket.CloseError{Code: websocket.StatusPolicyViolation, Reason: "nope"}, "", false); e.Detail != "" {
		t.Errorf("close reason kept: %q", e.Detail)
	}
	// A dropped connection's read error names both ends: only the error
	// the *net.OpError wraps is kept.
	local := &net.TCPAddr{IP: net.IPv4(192, 168, 1, 10), Port: 5580}
	remote := &net.TCPAddr{IP: net.IPv4(192, 168, 1, 20), Port: 51234}
	op := &net.OpError{Op: "read", Net: "tcp", Source: local, Addr: remote, Err: os.NewSyscallError("read", syscall.ECONNRESET)}
	if !strings.Contains(op.Error(), "192.168.1.10:5580") {
		t.Fatalf("fixture %q", op.Error())
	}
	e := protocol.EndOf(at, fmt.Errorf("failed to get reader: %w", op), "", false)
	if e.Cause != protocol.EndDropped || strings.Contains(e.Detail, "192.168") || !strings.HasPrefix(e.Detail, "read: ") || !strings.Contains(e.Detail, syscall.ECONNRESET.Error()) {
		t.Errorf("dropped detail %q", e.Detail)
	}
}

// TestUserAgentOf keeps the product tokens only: control characters and
// comments in parentheses go, a long header is cut.
func TestUserAgentOf(t *testing.T) {
	if got := protocol.UserAgentOf(" Python/3.13\r\n aiohttp/3.12 "); got != "Python/3.13 aiohttp/3.12" {
		t.Errorf("%q", got)
	}
	if got := protocol.UserAgentOf("Mozilla/5.0 (X11; Linux x86_64 (host lab-7)) Chrome/140.0 (kiosk)"); got != "Mozilla/5.0 Chrome/140.0" {
		t.Errorf("comments kept: %q", got)
	}
	if got := protocol.UserAgentOf(strings.Repeat("x", 500)); !strings.HasPrefix(got, strings.Repeat("x", protocol.MaxUserAgent)) || len(got) > protocol.MaxUserAgent+20 {
		t.Errorf("long %d", len(got))
	}
}
