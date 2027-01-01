// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"context"
	"errors"

	"thingfabric.dev/go-fabric/client/discovery"
	"thingfabric.dev/go-fabric/client/exchange"
	"thingfabric.dev/go-fabric/client/handshake"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/commissioner"
	"thingfabric.dev/go-fabric/diagreport"

	"thingfabric.dev/go-fabric-server/protocol"
)

// statusOf is the Matter status a device answered with, when err is one —
// matterjs-server's statusResponseOf
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:236-248).
func statusOf(err error) (status int, cluster *int, ok bool) {
	var se *client.StatusError
	if !errors.As(err, &se) {
		return 0, nil, false
	}
	if se.ClusterStatus != nil {
		c := int(*se.ClusterStatus)
		cluster = &c
	}
	return int(se.Status), cluster, true
}

// unreachable reports whether err says the node could not be reached:
// a timeout, a failure of the exchange layer, or a sleeping device that did not
// wake while the interaction was held for it.
func unreachable(err error) bool {
	var asleep *client.ICDPeerAsleepError
	return errors.As(err, &asleep) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, exchange.ErrRetransmissionLimit) ||
		errors.Is(err, exchange.ErrNetwork) ||
		errors.Is(err, exchange.ErrTransient) ||
		errors.Is(err, exchange.ErrSessionClosed)
}

// nodeError maps an error of an interaction with a node: a device status is
// UnknownError with status and cluster_status (the error_code matterjs-server
// gives an error that is not one of its own,
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:1153-1168);
// a node not reached is NodeNotResolving; a node not (yet) commissioned
// NodeNotReady.
func nodeError(command string, err error) *protocol.Error {
	if status, cluster, ok := statusOf(err); ok {
		return protocol.Errorf(protocol.UnknownError, "%s: %v", command, err).WithStatus(status, cluster)
	}
	switch {
	case errors.Is(err, client.ErrNotCommissioned), errors.Is(err, client.ErrDisabled), errors.Is(err, client.ErrClosed):
		return protocol.Errorf(protocol.NodeNotReady, "%s: %v", command, err)
	case unreachable(err):
		return protocol.Errorf(protocol.NodeNotResolving, "%s: %v", command, err)
	}
	return protocol.Errorf(protocol.UnknownError, "%s: %v", command, err)
}

// commissionError maps a failed commissioning to NodeCommissionFailed with the
// reason (docs/websockets_api.md:66-74) — matterjs-server's
// commissionFailureOf
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:447-472
// at 8e5c5ea4): an attestation the policy rejects is attestation-rejected
// (commissioner.ErrAttestationRejected, go-fabric v0.12.1). A code the decoder
// refuses is InvalidArguments with invalid-payload, as its decodePairingCode
// answers (packages/ws-controller/src/controller/onboardingPayload.ts:40-52).
// not-discovered, passcode-mismatch and timeout are told apart as there
// (ControllerCommandHandler.ts:456-470); timeout here also takes a device that is not reached
// (unreachable), and a search that ended while a device it found had not
// answered yet is one too (discovery.ErrDiscoveryIncomplete, :462-463). A failure neither server classifies has reason other (:471) —
// here go-fabric's controller.ErrClosed for a closed controller and its
// controller.ErrConfiguration refusals among them (BLE without a
// network). The message texts are this
// server's. A passcode the setup codes refuse never gets
// here: commission_on_network refuses it before the search
// (controller.ValidatePasscode).
//
// A device that requires terms and conditions the request did not acknowledge
// is terms-required (our extension), with the minimum version and the deadline
// it states. go-fabric finds that out before it changes the device, so the
// client can show the terms and commission again.
//
// A failure go-fabric kept a pairing report of names it in report_id (our
// extension): Controller.Pair wraps its error in a
// diagreport.Error carrying the report's ID (go-fabric v0.41.1
// controller/controller.go:1483-1494, diagreport/error.go:26-34), the ID
// get_diagnostic_report serves the report under.
func commissionError(err error) *protocol.Error {
	e := commissionFailure(err)
	if id, ok := diagreport.ReportID(err); ok {
		e = e.WithReportID(id)
	}
	return e
}

// commissionFailure is commissionError's code, reason and status.
func commissionFailure(err error) *protocol.Error {
	if errors.Is(err, controller.ErrPairingCode) {
		return protocol.Errorf(protocol.InvalidArguments, "Invalid pairing code: %v", err).WithReason(protocol.ReasonInvalidPayload)
	}
	var terms *commissioner.TermsRequiredError
	if errors.As(err, &terms) {
		return protocol.Errorf(protocol.NodeCommissionFailed, "Commissioning failed: %v", err).
			WithReason(protocol.ReasonTermsRequired).WithTerms(protocol.Terms{Version: terms.Version, Deadline: terms.Deadline})
	}
	reason := protocol.ReasonOther
	switch {
	case errors.Is(err, commissioner.ErrAttestationRejected):
		reason = protocol.ReasonAttestationRejected
	case errors.Is(err, controller.ErrNoDevice):
		reason = protocol.ReasonNotDiscovered
	case errors.Is(err, handshake.ErrPasscodeMismatch):
		reason = protocol.ReasonPasscodeMismatch
	case errors.Is(err, commissioner.ErrCommissioningTimeout), errors.Is(err, context.DeadlineExceeded),
		errors.Is(err, discovery.ErrDiscoveryIncomplete), unreachable(err):
		reason = protocol.ReasonTimeout
	}
	e := protocol.Errorf(protocol.NodeCommissionFailed, "Commissioning failed: %v", err).WithReason(reason)
	if status, cluster, ok := statusOf(err); ok {
		e = e.WithStatus(status, cluster)
	}
	return e
}
