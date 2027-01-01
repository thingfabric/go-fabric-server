// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Package client is a Go client of both halves of go-fabric-server. [Dial]
// connects to the controller half (/ws), reads server_info and, unless
// told otherwise, sends start_listening; the typed methods send its
// commands. [DialBridge] connects to the bridge half (/bridge) the same
// way; [Bridge] has the host's commands. Events arrive on
// [Client.Events]. The tests of this repository use it; a Go program that
// wants Matter embeds go-fabric instead.
//
// # Calls
//
// A call waits for its answer as long as its context allows, so give it a
// deadline: a command may take minutes (a commissioning), and only the caller
// knows how long is too long. A deadline that passes while the request itself is
// being written, to a server that does not read, ends the connection and with
// it every other call: a frame cut in half cannot be continued.
//
// What the server refused is a [*protocol.Error]. Any other error tells whether
// the command may have run: one that is [ErrUnanswered] was sent and has no
// answer, one that is not was never sent. A command that states what is to be
// (a [Bridge.Declare], a [Bridge.Set]) is then simply sent again. Before
// another one is repeated, look at what it did: the server goes on with a
// commissioning whose client went, so the node may be in [Client.GetNodes].
//
// # The end of a connection
//
// A connection ends with the server, with the network, when the server falls
// silent or when it sends what the protocol does not allow. [Client.Done] and
// [Client.Events] are closed then, [Client.Err] says why, and calls fail with
// [ErrClosed]. The client does not connect again: a host dials anew, with a
// growing pause, and starts from what the new connection tells it, as the
// example does. On /bridge it declares its devices again after every connect.
//
// # Dropped events
//
// A host that reads [Client.Events] too slowly misses the newest ones;
// [Client.Dropped] counts them. Its picture is then out of date: on /ws it reads
// the nodes again ([Client.GetNodes]), on /bridge it sends start_listening again
// ([Client.Call]), whose answer has every device with its values. A write or
// command that was among them is refused to its controller when the host's time
// to answer is over.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric-server/protocol"
)

// Options configure [Dial].
type Options struct {
	// Token is sent as "Authorization: Bearer <token>".
	Token string
	// NoListen skips start_listening: no events but subscription reports.
	NoListen bool
	// EventBuffer is the capacity of the event channel; 0 is 1024. An event
	// that finds it full, or that would bring the data of the events waiting
	// in it above [MaxEventBytes], is dropped and counted ([Client.Dropped]).
	EventBuffer int
	// HTTPClient dials the connection; nil is a client with Go's default
	// transport, which uses the proxy the environment names (or a Unix
	// socket client for a "unix:" URL). A redirect is not followed, since it
	// would take the token elsewhere: the dial fails. A client with a
	// CheckRedirect of its own decides that itself.
	HTTPClient *http.Client
	// Node is the key of the device node DialBridge connects to: the
	// daemon serves each node at /bridge/<key> and its default node at
	// /bridge as well. Set, "/<key>" is appended to the URL's path (to
	// /bridge for a "unix:" URL); empty connects to the URL as given.
	// Dial ignores it.
	Node string
}

// Event is a server push.
type Event struct {
	Event string
	Data  json.RawMessage
}

// ServerInfo is the server_info object.
type ServerInfo struct {
	FabricID                  uint64   `json:"fabric_id"`
	CompressedFabricID        uint64   `json:"compressed_fabric_id"`
	FabricIndex               *uint8   `json:"fabric_index,omitempty"`
	SchemaVersion             int      `json:"schema_version"`
	MinSupportedSchemaVersion int      `json:"min_supported_schema_version"`
	SDKVersion                string   `json:"sdk_version"`
	WifiCredentialsSet        bool     `json:"wifi_credentials_set"`
	WifiSSID                  *string  `json:"wifi_ssid,omitempty"`
	ThreadCredentialsSet      bool     `json:"thread_credentials_set"`
	BluetoothEnabled          bool     `json:"bluetooth_enabled"`
	BLEProxyEnabled           bool     `json:"ble_proxy_enabled"`
	ControllerNodeID          *uint64  `json:"controller_node_id,omitempty"`
	Capabilities              []string `json:"capabilities"`
}

// Node is a node's data (MatterNodeData). Attribute values keep their
// numbers exact (json.Number).
type Node struct {
	NodeID                 uint64            `json:"node_id"`
	DateCommissioned       string            `json:"date_commissioned"`
	LastInterview          string            `json:"last_interview"`
	InterviewVersion       int               `json:"interview_version"`
	Available              bool              `json:"available"`
	IsBridge               bool              `json:"is_bridge"`
	Attributes             map[string]any    `json:"attributes"`
	AttributeSubscriptions []any             `json:"attribute_subscriptions"`
	MatterVersion          *string           `json:"matter_version,omitempty"`
	EndpointParents        map[string]uint16 `json:"endpoint_parents"`
}

// Client is one connection. Its methods are safe for concurrent use.
type Client struct {
	ws      *websocket.Conn
	info    ServerInfo
	nodes   []Node
	events  chan Event
	dropped atomic.Uint64
	// waiting are the data sizes of the events in the channel and perhaps of
	// some already taken, oldest first, waitingBytes their sum; read owns
	// both.
	waiting      []int
	waitingBytes int
	// writing is held by the one request being written.
	writing chan struct{}

	seq     atomic.Uint64
	mu      sync.Mutex
	pending map[string]chan frame
	err     error
	done    chan struct{}
	cancel  context.CancelCauseFunc
	// silent ends the connection when it fires; every sign of life puts it
	// off.
	silent *time.Timer
}

type frame struct {
	result json.RawMessage
	err    *protocol.Error
}

// The bounds of a connection.
const (
	// maxFrameBytes is the largest frame read.
	maxFrameBytes = 64 << 20
	// MaxEventBytes bounds the data of the events that wait in the event
	// channel: the size of the largest frame, so no event is too large for an
	// empty channel.
	MaxEventBytes = maxFrameBytes
	// maxSilence is how long the server may send nothing at all, not even a
	// ping: the pings it leaves a silent client itself, at the interval it
	// sends them.
	maxSilence = protocol.MaxUnansweredPings * protocol.DefaultKeepalive
)

// Dial connects to url ("ws://host:port/ws", or "unix:/path" for the
// server's Unix socket).
func Dial(ctx context.Context, url string, opts Options) (*Client, error) {
	c, first, err := open(ctx, url, "/ws", opts)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(first, &c.info); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("client: server_info: %w", err)
	}
	if !opts.NoListen {
		if err := c.Call(ctx, "start_listening", nil, &c.nodes); err != nil {
			_ = c.Close()
			return nil, err
		}
	}
	return c, nil
}

// open connects, reads the first frame (the bare server_info) and starts
// the reader; a "unix:" url dials the socket and asks for path.
func open(ctx context.Context, url, path string, opts Options) (*Client, []byte, error) {
	hc := opts.HTTPClient
	if p, ok := strings.CutPrefix(url, "unix:"); ok {
		if hc == nil {
			hc = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", p)
			}}}
		}
		url = "ws://localhost" + path
	}
	h := http.Header{}
	if opts.Token != "" {
		h.Set("Authorization", "Bearer "+opts.Token)
	}
	if hc == nil {
		hc = &http.Client{}
	}
	if hc.CheckRedirect == nil {
		own := *hc
		own.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		hc = &own
	}
	n := opts.EventBuffer
	if n <= 0 {
		n = 1024
	}
	c := &Client{events: make(chan Event, n), writing: make(chan struct{}, 1), pending: map[string]chan frame{}, done: make(chan struct{})}
	rctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	c.cancel = cancel
	// Armed by the first sign of life: until then ctx is the bound.
	c.silent = time.AfterFunc(maxSilence, func() { cancel(errSilent) })
	c.silent.Stop()
	ws, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPClient: hc, HTTPHeader: h,
		OnPingReceived: func(context.Context, []byte) bool { c.alive(); return true },
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		c.end()
		return nil, nil, dialError(url, err)
	}
	c.ws = ws
	ws.SetReadLimit(maxFrameBytes)
	_, first, err := ws.Read(ctx)
	if err != nil {
		c.end()
		_ = ws.CloseNow()
		return nil, nil, fmt.Errorf("client: server_info: %w", err)
	}
	var head struct {
		ErrorCode *int `json:"error_code"`
	}
	if json.Unmarshal(first, &head) == nil && head.ErrorCode != nil {
		// The server refused the connection (a second bridge client).
		c.end()
		_ = ws.CloseNow()
		var e protocol.Error
		_ = json.Unmarshal(first, &e)
		return nil, nil, &e
	}
	c.alive()
	go c.read(rctx)
	return c, first, nil
}

// ServerInfo is the server_info the server sent on connect.
func (c *Client) ServerInfo() ServerInfo { return c.info }

// Nodes is the start_listening dump.
func (c *Client) Nodes() []Node { return c.nodes }

// Events are the server's pushes, in arrival order. The channel is closed once
// the connection ended, after the last of them.
func (c *Client) Events() <-chan Event { return c.events }

// Dropped is the number of events dropped because Events was full. A host that
// sees it grow reads the state again (see the package comment).
func (c *Client) Dropped() uint64 { return c.dropped.Load() }

// Done is closed when the connection ended.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err is why the connection ended, an [ErrClosed]; nil while it is open.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		return nil
	}
	return c.closedLocked()
}

// Close closes the connection. It waits up to 5 s for a server that does not
// answer the close; calls in flight end with it.
func (c *Client) Close() error {
	err := c.ws.Close(websocket.StatusNormalClosure, "")
	c.end()
	return err
}

// end stops the reader.
func (c *Client) end() {
	c.silent.Stop()
	c.cancel(nil)
}

// alive records a sign of life of the server.
func (c *Client) alive() { c.silent.Reset(maxSilence) }

// lifeReader records a sign of life for whatever it reads: a large frame on a
// slow path is no silence, though no ping gets between its bytes.
type lifeReader struct {
	r io.Reader
	c *Client
}

func (l lifeReader) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	if n > 0 {
		l.c.alive()
	}
	return n, err
}

// frame reads the next frame.
func (c *Client) frame(ctx context.Context) ([]byte, error) {
	_, r, err := c.ws.Reader(ctx)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(lifeReader{r: r, c: c})
}

func (c *Client) read(ctx context.Context) {
	defer close(c.done)
	defer close(c.events)
	defer c.end()
	for {
		data, err := c.frame(ctx)
		if err != nil {
			if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
				err = cause
			}
			c.fail(err)
			return
		}
		var head struct {
			MessageID *protocol.MessageID `json:"message_id"`
			Event     *string             `json:"event"`
			Data      json.RawMessage     `json:"data"`
			Result    json.RawMessage     `json:"result"`
			ErrorCode *int                `json:"error_code"`
		}
		if err := json.Unmarshal(data, &head); err != nil {
			// Whose answer it is cannot be told, so no call is left waiting
			// for it.
			c.fail(errMalformed)
			_ = c.ws.CloseNow()
			return
		}
		switch {
		case head.Event != nil:
			c.push(Event{Event: *head.Event, Data: head.Data})
		case head.MessageID != nil:
			var f frame
			if head.ErrorCode != nil {
				var e protocol.Error
				_ = json.Unmarshal(data, &e)
				f.err = &e
			} else {
				f.result = head.Result
			}
			c.mu.Lock()
			// The client sends string ids; a numeric answer is matched by
			// its literal (protocol.MessageID).
			ch := c.pending[head.MessageID.String()]
			delete(c.pending, head.MessageID.String())
			c.mu.Unlock()
			if ch != nil {
				ch <- f
			}
		}
	}
}

// push hands an event to the channel, or drops and counts it when its entries
// or its bytes are taken. Only read sends, so the events still in the channel
// are the newest len(c.events) of those counted.
func (c *Client) push(ev Event) {
	for len(c.waiting) > len(c.events) {
		c.waitingBytes -= c.waiting[0]
		c.waiting = c.waiting[1:]
	}
	size := len(ev.Data)
	if c.waitingBytes+size > MaxEventBytes {
		c.dropped.Add(1)
		return
	}
	select {
	case c.events <- ev:
		c.waiting = append(c.waiting, size)
		c.waitingBytes += size
	default:
		c.dropped.Add(1)
	}
}

func (c *Client) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.err = err
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
}

var (
	// ErrClosed is a call on a connection that ended, before the call or during
	// it; the error wraps it together with why the connection ended.
	ErrClosed = errors.New("client: connection closed")
	// ErrUnanswered is a call whose request went out, or may have, and whose
	// answer did not come: the connection ended (the error is an ErrClosed too)
	// or the call's context did. The server may have carried the command out. An
	// error that is neither this nor a [*protocol.Error] is of a command the
	// server never got.
	ErrUnanswered = errors.New("client: the request was sent and has no answer")
)

var (
	errSilent    = fmt.Errorf("the server sent nothing for %s", maxSilence)
	errMalformed = errors.New("the server sent a frame that is no message of the protocol")
)

// closedLocked is the error of a connection that ended; c.mu is held.
func (c *Client) closedLocked() error { return fmt.Errorf("%w: %w", ErrClosed, c.err) }

// Call sends command with args (nil for none) and decodes the result into
// result (nil to discard). A failure the server answered is a
// *protocol.Error; for the others see [ErrUnanswered].
func (c *Client) Call(ctx context.Context, command string, args, result any) error {
	raw, err := c.CallRaw(ctx, command, args)
	if err != nil || result == nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(result)
}

// CallRaw is [Client.Call] returning the raw result.
func (c *Client) CallRaw(ctx context.Context, command string, args any) (json.RawMessage, error) {
	id := strconv.FormatUint(c.seq.Add(1), 10)
	req := map[string]any{"message_id": id, "command": command}
	if args != nil {
		req["args"] = args
	}
	b, err := protocol.Encode(req)
	if err != nil {
		return nil, err
	}
	return c.SendRaw(ctx, id, b)
}

// SendRaw sends a frame as is and waits for the answer to id — for tests
// of malformed requests.
func (c *Client) SendRaw(ctx context.Context, id string, b []byte) (json.RawMessage, error) {
	ch := make(chan frame, 1)
	c.mu.Lock()
	if c.err != nil {
		defer c.mu.Unlock()
		return nil, c.closedLocked()
	}
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.write(ctx, b); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case f, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("%w: %w", ErrUnanswered, c.Err())
		}
		if f.err != nil {
			return nil, f.err
		}
		return f.result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("%w: %w", ErrUnanswered, ctx.Err())
	}
}

// write sends one request, after those before it. An error without
// [ErrUnanswered] is of a request that did not begin to go out.
func (c *Client) write(ctx context.Context, b []byte) error {
	select {
	case c.writing <- struct{}{}:
		defer func() { <-c.writing }()
	case <-c.done:
		return c.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
	// A select with several ready cases takes any.
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.Err(); err != nil {
		return err
	}
	err := c.ws.Write(ctx, websocket.MessageText, b)
	if err == nil {
		return nil
	}
	// The frame is not whole, so nothing can follow it.
	_ = c.ws.CloseNow()
	<-c.done
	return fmt.Errorf("%w: %w: %w", ErrUnanswered, ErrClosed, err)
}
