// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/ble/esphome"
	"thingfabric.dev/go-fabric/client/discovery"
	"thingfabric.dev/go-fabric/client/handshake"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/commissioner"
	"thingfabric.dev/go-fabric/diagreport"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestCommissionErrorProxy: a pairing that fails at an ESPHome proxy
// surfaces as NodeCommissionFailed with the module's text as it is,
// reason other.
func TestCommissionErrorProxy(t *testing.T) {
	for _, cause := range []error{esphome.ErrProxyBusy, esphome.ErrNoActiveConnections, esphome.ErrInvalidKey} {
		e := commissionError(fmt.Errorf("controller: ble: %w", cause))
		if e.ErrorCode != protocol.NodeCommissionFailed || !strings.Contains(e.Details, cause.Error()) || e.Reason == nil || *e.Reason != protocol.ReasonOther {
			t.Fatalf("%v: %+v", cause, e)
		}
	}
}

// TestCommissionErrorReportID: a failure go-fabric kept a pairing report
// of (a diagreport.Error) names it in report_id, with the code and reason
// of the error it wraps; one without a report has no report_id key.
func TestCommissionErrorReportID(t *testing.T) {
	cases := []struct {
		err    error
		code   protocol.ErrorCode
		reason string
	}{
		{fmt.Errorf("pair: %w", handshake.ErrPasscodeMismatch), protocol.NodeCommissionFailed, protocol.ReasonPasscodeMismatch},
		{controller.ErrNoDevice, protocol.NodeCommissionFailed, protocol.ReasonNotDiscovered},
		{fmt.Errorf("decode: %w", controller.ErrPairingCode), protocol.InvalidArguments, protocol.ReasonInvalidPayload},
	}
	for _, c := range cases {
		e := commissionError(&diagreport.Error{ReportID: "pr-1", Err: c.err})
		if e.ErrorCode != c.code || e.Reason == nil || *e.Reason != c.reason || e.ReportID != "pr-1" {
			t.Errorf("%v: %+v", c.err, e)
		}
		b, err := json.Marshal(e)
		if err != nil || !strings.Contains(string(b), `"report_id":"pr-1"`) {
			t.Errorf("%v: frame %s (%v)", c.err, b, err)
		}
		bare := commissionError(c.err)
		if bare.ReportID != "" {
			t.Errorf("%v without a report: report_id %q", c.err, bare.ReportID)
		}
		if b, _ := json.Marshal(bare); strings.Contains(string(b), "report_id") {
			t.Errorf("%v without a report: frame %s", c.err, b)
		}
	}
}

// TestCommissionErrorTerms: a device that requires terms is terms-required
// with the version and the deadline it states, null when it states none; no
// other error has the key.
func TestCommissionErrorTerms(t *testing.T) {
	deadline := uint32(4_000_000_000)
	for want, terms := range map[string]*commissioner.TermsRequiredError{
		`"reason":"terms-required","report_id":"pr-1","terms":{"version":3,"deadline":4000000000}`: {Version: 3, Deadline: &deadline},
		`"reason":"terms-required","report_id":"pr-1","terms":{"version":0,"deadline":null}`:       {},
	} {
		e := commissionError(&diagreport.Error{ReportID: "pr-1", Err: fmt.Errorf("pair: %w", terms)})
		if b, err := json.Marshal(e); err != nil || e.ErrorCode != protocol.NodeCommissionFailed || !strings.Contains(string(b), want) {
			t.Errorf("%+v: frame %s (%v), want %s", terms, b, err, want)
		}
	}
	if b, _ := json.Marshal(commissionError(controller.ErrNoDevice)); strings.Contains(string(b), "terms") {
		t.Errorf("another error's frame %s", b)
	}
}

// TestCommissionErrorIncomplete: a search that ended while a device it found
// had not answered has reason timeout.
func TestCommissionErrorIncomplete(t *testing.T) {
	e := commissionError(fmt.Errorf("controller: %w", discovery.ErrDiscoveryIncomplete))
	if e.ErrorCode != protocol.NodeCommissionFailed || e.Reason == nil || *e.Reason != protocol.ReasonTimeout {
		t.Fatalf("%+v", e)
	}
}
