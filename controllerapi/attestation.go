// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"context"
	"log/slog"
	"strings"

	"thingfabric.dev/go-fabric/controller/attestation"
)

// testCertificateHint is matterjs-server's refusal of a device whose test
// certificate alone stops it
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:349-350,
// :390 at 8ceddf9a), naming this server's option.
const testCertificateHint = "This device uses a test/development certificate. To commission it, enable the test-net DCL option of the server (--enable-test-net-dcl, the add-on's enable_test_net_dcl) — only do this if you trust the vendor."

// attestationPolicy is matterjs-server's onAttestationFailure
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:2517-2534
// at 8ceddf9a): every finding is logged with its level, then
// attestationRefusalOf decides. A refusal rejects the commissioning with that
// text (the reason of attestation.Policy.Decide), which reaches the client as
// the error's details with reason attestation-rejected; none proceeds.
func attestationPolicy(log *slog.Logger) attestation.Policy {
	return attestation.Policy{Decide: func(ctx context.Context, findings []attestation.Finding) (bool, string, error) {
		for _, f := range findings {
			log.InfoContext(ctx, "fabricserver.attestation.finding", slog.String("level", string(f.Level)), slog.String("check", string(f.Check)), slog.String("message", f.Message))
		}
		if refusal := attestationRefusalOf(findings); refusal != "" {
			log.WarnContext(ctx, "fabricserver.attestation.refused", slog.String("refusal", refusal))
			return false, refusal, nil
		}
		log.InfoContext(ctx, "fabricserver.attestation.accepted", slog.Int("findings", len(findings)))
		return true, "", nil
	}}
}

// attestationRefusalOf is matterjs-server's attestationRefusalOf
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:378-393
// at 8ceddf9a): the text of a refusal, or "" to go on. A finding refuses at error
// level, and a test certificate the trust store does not accept at any; info
// and warning findings (a test Certification Declaration, a provisional one)
// do not. The text lists every refusing finding, each as its check and its
// message. Only when all of them are test certificates, which the test-net DCL
// option makes acceptable, it is testCertificateHint instead. matterjs-server's
// option also accepts a Certification Declaration it cannot check
// (isTestNetAcceptedError, :359-371), and its text names the option there too
// (:392); this server does neither: attestation stays strict with the test-net
// DCL (docs/by_design.md, B28).
func attestationRefusalOf(findings []attestation.Finding) string {
	var errs []string
	optionHelps := true
	for _, f := range findings {
		testCertificate := f.Check == attestation.TrustedAsTestCertificate
		if !testCertificate && f.Level != attestation.LevelError {
			continue
		}
		errs = append(errs, string(f.Check)+": "+f.Message)
		optionHelps = optionHelps && testCertificate
	}
	switch {
	case len(errs) == 0:
		return ""
	case optionHelps:
		return testCertificateHint
	}
	return "Device attestation refused: " + strings.Join(errs, "; ")
}
