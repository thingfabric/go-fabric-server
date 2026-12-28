// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/commissioner"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestCertificateState: every way an update can fail, and the node's state the
// error names.
func TestCertificateState(t *testing.T) {
	update := func(o commissioner.CertificateUpdateOutcome) error {
		return fmt.Errorf("update: %w", &commissioner.CertificateUpdateError{Outcome: o, Cause: errors.New("cause")})
	}
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"not reached", &client.PeerUnreachableError{}, "not-touched"},
		{"not commissioned", client.ErrNotCommissioned, "not-touched"},
		{"previous kept", update(commissioner.CertificateUpdatePreviousKept), "previous-kept"},
		{"reverted", update(commissioner.CertificateUpdateReverted), "reverted"},
		{"new in place", update(commissioner.CertificateUpdateNewInPlace), "new-in-place"},
		{"unknown", update(commissioner.CertificateUpdateUnknown), "unknown"},
		{"no outcome", update(commissioner.CertificateUpdateOutcome(0)), "unknown"},
		{"the fabric index not saved", fmt.Errorf("update: %w", client.ErrNotPersisted), "new-in-place"},
		{"not saved, and the update failed", errors.Join(update(commissioner.CertificateUpdateReverted), client.ErrNotPersisted), "reverted"},
	} {
		e := nodeError("update_operational_certificate", c.err).WithCertificate(certificateState(c.err))
		b, err := json.Marshal(e)
		if err != nil || !strings.Contains(string(b), `"certificate":"`+c.want+`"`) {
			t.Errorf("%s: frame %s (%v), want certificate %s", c.name, b, err, c.want)
		}
	}
	if b, _ := json.Marshal(protocol.Errorf(protocol.UnknownError, "x")); strings.Contains(string(b), "certificate") {
		t.Errorf("another error's frame %s", b)
	}
}
