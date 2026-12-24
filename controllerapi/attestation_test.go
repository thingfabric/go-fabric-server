// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi_test

import (
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"

	"thingfabric.dev/go-fabric-server/protocol"
)

// productionStore is a trust store that knows the test roots and does not
// accept test certificates.
type productionStore struct{ *attestation.StaticStore }

func (productionStore) AcceptsTestCertificates() bool { return false }

// The server's policy is matterjs-server's: a test certificate the trust
// store does not accept is refused with the hint that names the option,
// as attestation-rejected; the site device's test Certification
// Declaration alone (every other test's commissioning) is accepted.
func TestAttestationRefusesUntrustedTestCertificate(t *testing.T) {
	e := newEnv(t, envOptions{configure: func(c *controller.Config) {
		c.Attestation = productionStore{attestation.TestStore()}
	}})
	payload, err := e.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	qr := payload.QR
	_, err = e.client.CommissionWithCode(e.ctx, qr, true)
	pe := wantCode(t, err, protocol.NodeCommissionFailed, "test/development certificate")
	if pe.Reason == nil || *pe.Reason != protocol.ReasonAttestationRejected {
		t.Fatalf("reason %v (%s)", pe.Reason, pe.Details)
	}
	if !strings.Contains(pe.Details, "enable_test_net_dcl") {
		t.Fatalf("the refusal names the option: %s", pe.Details)
	}
}
