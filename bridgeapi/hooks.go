// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
)

// hooks are the host's hooks on one declared cluster of one device: the
// write veto when the host opted into writes, the command handlers it
// opted into. Each turns the kit's inline call into an event to the
// bridge client and waits for its result until the deadline.
type hooks struct {
	s        *Server
	device   string
	cluster  string
	writes   bool
	commands []datatype.CommandID
}

// Errors a hook answers the controller with. A refusal with the host's
// status and a missed deadline go to go-fabric as contract.StatusError
// (since v0.12.1; [asStatus]), which answers the controller with that status —
// TIMEOUT for the deadline — as matter.js answers a StatusResponseError, and
// status 0 FAILURE (contract/status.go:21-22 at v0.33.0: an error never
// answers Success); everything else is FAILURE.
var (
	// errNoHost: no bridge client is listening.
	errNoHost = errors.New("bridgeapi: no bridge client is listening")
	// errTimeout: the client did not answer before the deadline.
	errTimeout = errors.New("bridgeapi: the bridge client did not answer before the deadline")
)

// hostError is the client's refusal: the status it named, if any.
type hostError struct {
	status        *int
	clusterStatus *int
	gone          bool
}

func (e *hostError) Error() string {
	switch {
	case e.gone:
		return "bridgeapi: the bridge client went away before it answered"
	case e.status == nil:
		return "bridgeapi: the host refused"
	case e.clusterStatus != nil:
		return fmt.Sprintf("bridgeapi: the host answered status 0x%02X, cluster status 0x%02X", *e.status, *e.clusterStatus)
	default:
		return fmt.Sprintf("bridgeapi: the host answered status 0x%02X", *e.status)
	}
}

// asStatus is the error the kit answers the controller with: the host's
// status (and cluster status) or TIMEOUT as a contract.StatusError, other
// errors as they are (FAILURE).
func asStatus(err error) error {
	var he *hostError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errTimeout):
		return contract.StatusError{Status: contract.StatusTimeout, Message: err.Error()}
	case errors.As(err, &he) && he.status != nil && *he.status >= 0 && *he.status <= 0xFF:
		se := contract.StatusError{Status: contract.Status(*he.status), Message: he.Error()} //nolint:gosec // range checked
		if he.clusterStatus != nil && *he.clusterStatus >= 0 && *he.clusterStatus <= 0xFF {
			cs := uint8(*he.clusterStatus) //nolint:gosec // range checked
			se.ClusterStatus = &cs
		}
		return se
	}
	return err
}

// outcome is a client's result for one pending event: the refusal, or a
// command's response as decoded once, when the result arrived.
type outcome struct {
	err      *hostError
	response any
}

// pending is one write or command event waiting for its result.
type pending struct {
	correlation uint64
	device      string
	cluster     string
	what        string // "write" or "command"
	element     string // the attribute or command name
	// decode decodes a command's response into a value of its own; nil
	// for a write.
	decode func(json.RawMessage) (any, error)
	done   chan outcome
}

// write is the veto of a controller's write: the write event, and the
// client's result decides.
func (h *hooks) write(ctx context.Context, attrID datatype.AttributeID, value any) error {
	cl, err := h.s.kits.byName(h.cluster)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("0x%04X", attrID)
	if a := cl.cluster().Attribute(uint32(attrID)); a != nil {
		name = a.Property
	}
	p := &pending{device: h.device, cluster: h.cluster, what: "write", element: name, done: make(chan outcome, 1)}
	data := map[string]any{"device": h.device, "cluster": h.cluster, "attribute": name, "value": value}
	_, err = h.s.await(ctx, p, "write", data)
	return asStatus(err)
}

// command is a command handler: the command event, and the client's
// result is the answer — the response decode made of it.
func (h *hooks) command(ctx context.Context, cmdID datatype.CommandID, fields any, decode func(json.RawMessage) (any, error)) (any, error) {
	cl, err := h.s.kits.byName(h.cluster)
	if err != nil {
		return nil, err
	}
	name := fmt.Sprintf("0x%02X", cmdID)
	if c := cl.cluster().Command(uint32(cmdID)); c != nil {
		name = c.Name
	}
	p := &pending{device: h.device, cluster: h.cluster, what: "command", element: name, decode: decode, done: make(chan outcome, 1)}
	data := map[string]any{"device": h.device, "cluster": h.cluster, "command": name, "fields": fields}
	o, err := h.s.await(ctx, p, "command", data)
	if err != nil {
		return nil, asStatus(err)
	}
	// Decoded when the result arrived (cmdResult), once.
	return o.response, nil
}

// await registers p, sends the event to the listening client and waits
// for its result, the deadline or the end of ctx. While the client is silent
// ([silence]) it answers as for a missed deadline, at once.
func (s *Server) await(ctx context.Context, p *pending, event string, data map[string]any) (outcome, error) {
	timeout := s.opts.ResultTimeout
	deadline := time.Now().Add(timeout)
	s.mu.Lock()
	c := s.conn
	if c == nil || !c.listening || s.closing {
		s.mu.Unlock()
		s.log.Info("fabricserver.bridge.no_host", slog.String("event", event), slog.String("device", p.device), slog.String("cluster", p.cluster), slog.String("element", p.element))
		return outcome{}, errNoHost
	}
	if c.silence.holds(p.device, time.Now()) {
		s.mu.Unlock()
		s.log.Info("fabricserver.bridge.silent_host", slog.String("event", event), slog.String("device", p.device), slog.String("cluster", p.cluster), slog.String("element", p.element))
		return outcome{}, errTimeout
	}
	p.correlation = s.seq.Add(1)
	s.pending[p.correlation] = p
	data["correlation"] = p.correlation
	data["deadline"] = deadline.UTC().Format(time.RFC3339Nano)
	data["timeout_ms"] = timeout.Milliseconds()
	s.emitLocked(event, data)
	s.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	late := false
	select {
	case o := <-p.done:
		if o.err != nil {
			return o, o.err
		}
		return o, nil
	case <-timer.C:
		late = true
	case <-ctx.Done():
	}
	s.mu.Lock()
	_, still := s.pending[p.correlation]
	delete(s.pending, p.correlation)
	if still {
		if late {
			c.silence.missed(p.device, time.Now(), timeout)
		}
		s.emitLocked("result_timeout", map[string]any{
			"correlation": p.correlation, "device": p.device, "cluster": p.cluster, p.attributeOrCommand(): p.element,
		})
	}
	s.mu.Unlock()
	if !still {
		// The result arrived together with the deadline.
		o := <-p.done
		if o.err != nil {
			return o, o.err
		}
		return o, nil
	}
	s.log.Info("fabricserver.bridge.result_timeout", slog.Uint64("correlation", p.correlation), slog.String("device", p.device), slog.String("cluster", p.cluster), slog.String("element", p.element))
	return outcome{}, errTimeout
}

func (p *pending) attributeOrCommand() string {
	if p.what == "write" {
		return "attribute"
	}
	return "command"
}

// failPendingLocked answers every pending event of a client that went
// away: no result will come.
func (s *Server) failPendingLocked() {
	for id, p := range s.pending {
		delete(s.pending, id)
		p.done <- outcome{err: &hostError{gone: true}}
	}
}
