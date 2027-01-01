// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric-server/protocol"
)

// bconn is the bridge client's connection.
type bconn struct {
	s      *Server
	id     string
	remote string
	since  time.Time
	ws     *websocket.Conn
	send   *protocol.Conn

	// listening is set once start_listening has answered; the server's
	// lock guards it.
	listening bool
	// speaks is set once it spoke for the devices (present), under the
	// server's lock too.
	speaks bool
	// silence is what the client left unanswered; the server's lock guards
	// it.
	silence silence

	closed atomic.Bool
	// done is closed once run returned: no call of the client runs any
	// more.
	done chan struct{}

	// turns are the places of the commands that state something.
	turns turns

	// reports is set once the client issued a report command: it gets
	// diagnostic_report from then on (reports.go).
	reports atomic.Bool
	// lastRead is the error the last read returned, for the end of the
	// connection the server's report records.
	lastRead atomic.Pointer[error]
}

// run sends server_info, then reads requests until the connection ends
// (protocol.Conn.Serve): each request runs on its own goroutine, at most
// MaxInFlight at once and within the connection's request budget; the ones
// that state something take effect in arrival order (turns). A
// result is small, so when long calls — sets behind a running declare —
// hold the slots or the budget it goes into Serve's small-frame lane and
// is answered all the same. The lane is keyed on size, so small sets fill
// it too: behind a running declare, at the default 64 slots, a host that
// pipelines 79 or more sets (63 slots + 16 lane) parks the reader, and a
// result behind them waits for the declaration. How long that is, is
// go-fabric's batch cost (go-fabric#694).
func (c *bconn) run(ctx context.Context) {
	defer close(c.done)
	c.send.SendReliable(protocol.MustEncode(c.s.serverInfo()))
	c.send.Serve(ctx, c.read, c.s.opts.MaxInFlight, c.answer)
}

// answer answers one frame. It is decoded before ready lets the next one be
// read, so a command that states something takes its turn in arrival order.
func (c *bconn) answer(ctx context.Context, frame []byte, ready func()) {
	req, perr := protocol.DecodeRequest(frame)
	if perr != nil {
		c.reply(perr.MessageID, perr)
		return
	}
	t := c.turns.take(&req)
	defer t.end()
	ready()
	t.wait()
	c.s.handle(ctx, c, req)
}

func (c *bconn) read(ctx context.Context) ([]byte, error) {
	_, data, err := c.ws.Read(ctx)
	if err != nil {
		c.lastRead.Store(&err)
	}
	return data, err
}

// readErr is the error the last read returned, nil for none.
func (c *bconn) readErr() error {
	if p := c.lastRead.Load(); p != nil {
		return *p
	}
	return nil
}

// reply sends the response v to the request id; one that does not encode
// is replaced by an UnknownError under the same id, so the client's call
// resolves.
func (c *bconn) reply(id protocol.MessageID, v any) {
	b, err := protocol.Encode(v)
	if err != nil {
		c.s.log.Error("fabricserver.bridge.encode", slog.String("conn", c.id), slog.Any("err", err))
		e := protocol.Errorf(protocol.UnknownError, "the response could not be encoded: %v", err)
		e.MessageID = id
		b = protocol.MustEncode(e)
	}
	c.send.SendReliable(b)
}

// close ends the connection; its pending results are answered, so the
// controllers waiting on them get their answer at once.
func (c *bconn) close(ctx context.Context, code websocket.StatusCode, reason string) {
	if !c.closed.CompareAndSwap(false, true) {
		return
	}
	c.s.mu.Lock()
	if c.s.conn == c {
		c.s.conn = nil
		c.s.failPendingLocked()
	}
	if c.speaks {
		c.speaks = false
		c.s.expectLocked(ctx)
	}
	c.s.mu.Unlock()
	c.s.log.Info("fabricserver.bridge.disconnected", slog.String("conn", c.id))
	c.send.Close()
	_ = c.ws.Close(code, reason)
}

// call is one request being answered.
type call struct {
	conn *bconn
	req  protocol.Request
	// cause is the error behind the command's refusal (refuse), nil for a
	// refusal in words of the half's own.
	cause error
}

// refuse is the command's InvalidArguments for err, whose values the log
// leaves out (loggedDetails).
func (c *call) refuse(err error) *protocol.Error {
	c.cause = err
	return invalidArgs(c.req.Command, "%v", err)
}

func (c *call) args(dst any) *protocol.Error {
	return protocol.DecodeArgs(c.req.Command, c.req.Args, dst)
}

type handler func(ctx context.Context, s *Server, c *call) (any, *protocol.Error)

// handlers are the bridge half's commands; start_listening is answered by the
// dispatcher itself, under the server's lock.
var handlers map[string]handler

func init() {
	handlers = map[string]handler{
		"server_info":            cmdServerInfo,
		"declare":                cmdDeclare,
		"set":                    cmdSet,
		"host":                   cmdHost,
		"remove":                 cmdRemove,
		"forget":                 cmdForget,
		"result":                 cmdResult,
		"pairing_codes":          cmdPairingCodes,
		"open_pairing_window":    cmdOpenPairingWindow,
		"close_pairing_window":   cmdClosePairingWindow,
		"node_info":              cmdNodeInfo,
		"surface":                cmdSurface,
		"get_diagnostic_reports": cmdGetDiagnosticReports,
		"get_diagnostic_report":  cmdGetDiagnosticReport,
		"diagnose":               cmdDiagnose,
	}
}

// nodeCommands are the commands that act on the node itself; dispatch
// answers them NodeNotReady while the half is bound to none.
var nodeCommands = map[string]bool{
	"declare": true, "remove": true, "forget": true, "pairing_codes": true, "open_pairing_window": true, "close_pairing_window": true, "node_info": true, "surface": true,
	"get_diagnostic_reports": true, "get_diagnostic_report": true, "diagnose": true,
}

// Capabilities are the commands of the bridge half, sorted.
func Capabilities() []string {
	out := make([]string, 0, 1+len(handlers))
	out = append(out, "start_listening")
	for name := range handlers {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func (s *Server) handle(ctx context.Context, conn *bconn, req protocol.Request) {
	s.log.Debug("fabricserver.bridge.request", slog.String("conn", conn.id), slog.String("command", protocol.Clip(req.Command, protocol.LoggedInputBytes)), slog.String("message_id", protocol.Clip(req.MessageID.String(), protocol.LoggedInputBytes)))
	if statesDevices(req.Command) {
		s.present(ctx, conn, req.Command)
	}
	if req.Command == "start_listening" {
		s.startListening(ctx, conn, req)
		return
	}
	if protocol.IsReportCommand(req.Command) {
		conn.reports.Store(true)
	}
	c := &call{conn: conn, req: req}
	result, err := s.dispatch(ctx, c)
	if err != nil {
		err.MessageID = req.MessageID
		// The command and the details quote the client's input: cut, so a
		// refused frame of 16 MiB is not a log line of 128 MiB, and without
		// the values.
		s.log.Info("fabricserver.bridge.error", slog.String("conn", conn.id), slog.String("command", protocol.Clip(req.Command, protocol.LoggedInputBytes)), slog.Int("code", int(err.ErrorCode)), slog.String("details", protocol.Clip(loggedDetails(err.Details, c.cause), protocol.LoggedInputBytes)))
		conn.reply(req.MessageID, err)
		return
	}
	conn.reply(req.MessageID, protocol.Result{MessageID: req.MessageID, Result: result})
}

func (s *Server) dispatch(ctx context.Context, c *call) (result any, err *protocol.Error) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("fabricserver.bridge.panic", slog.String("command", c.req.Command), slog.Any("panic", r))
			result, err = nil, protocol.Errorf(protocol.UnknownError, "%s failed: %v", c.req.Command, r)
		}
	}()
	h, ok := handlers[c.req.Command]
	if !ok {
		return nil, protocol.Errorf(protocol.InvalidCommand, "Unknown command: %s", c.req.Command)
	}
	if nodeCommands[c.req.Command] && s.node.Load() == nil {
		return nil, protocol.Errorf(protocol.NodeNotReady, "%s: the bridge half is bound to no node yet", c.req.Command)
	}
	return h(ctx, s, c)
}

// startListening answers with the declared devices and their state and
// switches the events on once the answer is handed to the socket; the
// server's lock is held throughout, so no event comes between the dump
// and the switch.
func (s *Server) startListening(ctx context.Context, conn *bconn, req protocol.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := protocol.Encode(protocol.Result{MessageID: req.MessageID, Result: map[string]any{"devices": s.dumpLocked(ctx)}})
	if err != nil {
		b = protocol.MustEncode(&protocol.Error{MessageID: req.MessageID, ErrorCode: protocol.UnknownError, Details: err.Error()})
	}
	conn.send.SendReliable(b)
	conn.listening = true
}

// emit sends an event to the listening client.
func (s *Server) emit(event string, data any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emitLocked(event, data)
}

func (s *Server) emitLocked(event string, data any) {
	c := s.conn
	if c == nil || !c.listening {
		return
	}
	b, err := protocol.Encode(protocol.Event{Event: event, Data: data})
	if err != nil {
		s.log.Error("fabricserver.bridge.encode", slog.String("event", event), slog.Any("err", err))
		return
	}
	c.send.SendOrdered(b, false)
}

func invalidArgs(command, format string, args ...any) *protocol.Error {
	return protocol.Errorf(protocol.InvalidArguments, "%s: %s", command, fmt.Sprintf(format, args...))
}
