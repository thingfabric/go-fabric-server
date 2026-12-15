// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package protocol

import (
	"errors"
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

// UserAgentOf is a User-Agent header as [ConnRecord] keeps it.
func UserAgentOf(h string) string {
	h = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(h))
	return Clip(h, MaxUserAgent)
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
	// Detail is the server's reason or the read error, cut.
	Detail string
}

// ConnObserver hears every client connection of a half open and end. Its
// methods run on the connection's goroutine and must not block.
type ConnObserver interface {
	ConnOpened(ConnRecord)
	ConnClosed(ConnRecord, ConnEnd)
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
		var ce websocket.CloseError
		if errors.As(readErr, &ce) {
			e.Detail = Clip(ce.Reason, LoggedInputBytes)
		}
	default:
		e.Cause = EndDropped
		if readErr != nil {
			e.Detail = Clip(readErr.Error(), LoggedInputBytes)
		}
	}
	return e
}
