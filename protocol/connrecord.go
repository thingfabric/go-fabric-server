// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// ConnRecord is one client connection of a half, as the server's own
// diagnostic report (kind server) records it.
type ConnRecord struct {
	// Half is the path the client connected to: "/ws", or "/bridge/<key>".
	Half string
	// ID is the half's connection id (ws3, bridge2).
	ID string
	// Remote is the client's address (http.Request.RemoteAddr).
	Remote string
	// UserAgent is the client's User-Agent header, the version a consumer
	// names of itself; cut to [MaxUserAgent] bytes, control characters
	// dropped.
	UserAgent string
	Opened    time.Time
}

// MaxUserAgent bounds a recorded User-Agent.
const MaxUserAgent = 160

// UserAgentOf is a User-Agent header as [ConnRecord] keeps it: its
// product tokens (name/version) only. A comment in parentheses — the
// platform, the device, a build — is dropped (RFC 9110 §10.1.5), and so
// are control characters.
func UserAgentOf(h string) string {
	var b strings.Builder
	depth := 0
	for _, r := range h {
		switch {
		case r == '(':
			depth++
		case r == ')' && depth > 0:
			depth--
		case depth > 0, r < 0x20, r == 0x7f:
		default:
			b.WriteRune(r)
		}
	}
	return Clip(strings.Join(strings.Fields(b.String()), " "), MaxUserAgent)
}

// How a connection ended ([ConnEnd].Cause).
const (
	// EndClosed: the client closed it with a normal or going-away status.
	EndClosed = "closed"
	// EndClosedError: the client closed it with another status.
	EndClosedError = "closed-error"
	// EndDropped: the connection broke without a close frame — a network
	// failure, a client that died, a proxy that cut it.
	EndDropped = "dropped"
	// EndTerminated: the server ended it — a client that read too slowly
	// or answered no ping ([Conn.Terminated]).
	EndTerminated = "terminated"
	// EndServer: the server shut the half down or replaced its node.
	EndServer = "server"
)

// ConnEnd is how a connection ended.
type ConnEnd struct {
	Closed time.Time
	Cause  string
	// Code is the WebSocket close status the client sent, -1 for none.
	Code int
	// Detail is the server's reason for a terminated connection, or the
	// innermost read error of a dropped one, without its addresses
	// (readDetail), cut. A client's close reason is not kept: it is the
	// client's free text; Code is.
	Detail string
}

// ConnObserver hears every client connection of a half open and end. Its
// methods run on the connection's goroutine and must not block. ctx is
// the connection's request context; ConnClosed's is without its
// cancellation.
type ConnObserver interface {
	ConnOpened(ctx context.Context, rec ConnRecord)
	ConnClosed(ctx context.Context, rec ConnRecord, end ConnEnd)
}

// EndOf classifies a connection's end: terminated is [Conn.Terminated],
// serverClosing whether the half was shutting down or closed the
// connection itself, readErr the error the last read returned.
func EndOf(at time.Time, readErr error, terminated string, serverClosing bool) ConnEnd {
	e := ConnEnd{Closed: at, Code: -1}
	code := websocket.CloseStatus(readErr)
	if code >= 0 {
		e.Code = int(code)
	}
	switch {
	case terminated != "":
		e.Cause, e.Detail = EndTerminated, terminated
	case serverClosing:
		e.Cause = EndServer
	case code == websocket.StatusNormalClosure || code == websocket.StatusGoingAway:
		e.Cause = EndClosed
	case code >= 0:
		e.Cause = EndClosedError
	default:
		e.Cause = EndDropped
		e.Detail = Clip(readDetail(readErr), LoggedInputBytes)
	}
	return e
}

// readDetail is a read error's text without the connection's addresses:
// a *net.OpError's text names both ends ("read tcp 192.0.2.1:5580->…"),
// so only the error it wraps is kept ("connection reset by peer").
func readDetail(err error) string {
	if err == nil {
		return ""
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		inner := op.Err
		var sys *os.SyscallError
		if errors.As(inner, &sys) && sys.Err != nil {
			inner = sys.Err
		}
		return op.Op + ": " + inner.Error()
	}
	return err.Error()
}
