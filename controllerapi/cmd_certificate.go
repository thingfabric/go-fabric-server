// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"context"
	"errors"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/commissioner"

	"thingfabric.dev/go-fabric-server/protocol"
)

// cmdUpdateOperationalCertificate gives the node a new operational key pair
// and certificate, issued by the server's own certificate authority
// (client.Registry.UpdateOperationalCertificate); node id, fabric and data
// stay. It answers null once the node uses the new certificate. Our
// extension: matterjs-server has no such command (docs/by_design.md B36).
//
// It runs on [Server.commissionContext]: a client that goes away does not end
// an update half-way, the server's shutdown does.
func cmdUpdateOperationalCertificate(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	var a nodeArg
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, _, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	uctx, cancel := s.commissionContext(ctx)
	defer cancel()
	if err := s.b().Registry().UpdateOperationalCertificate(uctx, n, client.CertificateUpdateOptions{}); err != nil {
		return nil, nodeError(c.req.Command, err).WithCertificate(certificateState(err))
	}
	return nil, nil
}

// certificateState is what the node holds after the update failed with err.
// From the first read of the node on, go-fabric states it in a
// commissioner.CertificateUpdateError; an error before that left the node
// alone. client.ErrNotPersisted is the one error after a completed update: the
// node has the new certificate, only the fabric index it reported was not
// saved here.
func certificateState(err error) string {
	var ue *commissioner.CertificateUpdateError
	if !errors.As(err, &ue) {
		if errors.Is(err, client.ErrNotPersisted) {
			return protocol.CertificateNewInPlace
		}
		return protocol.CertificateNotTouched
	}
	switch ue.Outcome {
	case commissioner.CertificateUpdatePreviousKept:
		return protocol.CertificatePreviousKept
	case commissioner.CertificateUpdateReverted:
		return protocol.CertificateReverted
	case commissioner.CertificateUpdateNewInPlace:
		return protocol.CertificateNewInPlace
	case commissioner.CertificateUpdateUnknown:
	}
	return protocol.CertificateUnknown
}
