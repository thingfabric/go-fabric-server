// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"testing"

	"thingfabric.dev/go-fabric/controller/attestation"
)

// attestationRefusalOf is matterjs-server's
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:378-393).
func TestAttestationRefusalOf(t *testing.T) {
	info := attestation.Finding{Level: attestation.LevelInfo, Check: attestation.CertificationTypeTest, Message: "Certification Declaration has certification_type=0 (test)"}
	warn := attestation.Finding{Level: attestation.LevelWarning, Check: attestation.CertificationTypeProvisional, Message: "provisional"}
	errA := attestation.Finding{Level: attestation.LevelError, Check: attestation.PaaNotTrusted, Message: "no PAA"}
	errB := attestation.Finding{Level: attestation.LevelError, Check: attestation.ValidationError, Message: "bad"}
	test := attestation.Finding{Level: attestation.LevelError, Check: attestation.TrustedAsTestCertificate, Message: "test root"}
	for _, c := range []struct {
		name     string
		findings []attestation.Finding
		want     string
	}{
		{"none", nil, ""},
		{"info and warning proceed", []attestation.Finding{info, warn}, ""},
		{"errors are named with their check", []attestation.Finding{info, errA, errB}, "Device attestation refused: PaaNotTrusted: no PAA; ValidationError: bad"},
		{"a test certificate alone gets the hint", []attestation.Finding{info, test, warn}, testCertificateHint},
		{"two test certificates get the hint", []attestation.Finding{test, test}, testCertificateHint},
		{"a test certificate after another finding", []attestation.Finding{errA, test}, "Device attestation refused: PaaNotTrusted: no PAA; TrustedAsTestCertificate: test root"},
		{"a test certificate before another finding", []attestation.Finding{test, errB}, "Device attestation refused: TrustedAsTestCertificate: test root; ValidationError: bad"},
		{"a test certificate refuses at any level", []attestation.Finding{{Level: attestation.LevelInfo, Check: attestation.TrustedAsTestCertificate, Message: "test root"}}, testCertificateHint},
	} {
		if got := attestationRefusalOf(c.findings); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
