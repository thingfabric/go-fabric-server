// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"thingfabric.dev/go-fabric-server/controllerapi"
)

// The bounds of a plain HTTP listener, before a request is read and so before
// a token, a Host or a source is checked. The numbers are this module's
// judgement.
const (
	// maxConns is how many connections a listener holds at once. A browser
	// opens about six to one host, a page's event streams among them.
	maxConns = 256
	// maxConnsPerSource is one address's share of them, so that one host
	// leaves room for the others. An address many clients share has no
	// share of its own (connLimits.shared).
	maxConnsPerSource = 64
	// maxHeaderBytes bounds a request's headers, net/http's default being
	// 1 MiB. A browser's cookies behind a proxy fit well.
	maxHeaderBytes = 32 << 10
	// writeStall is how long writeChunk bytes may take to leave: a client
	// that does not read its answer loses the connection.
	writeStall = 30 * time.Second
	writeChunk = 64 << 10
	// refusedEvery is how often refused connections are logged at most.
	refusedEvery = time.Minute
)

// connLimits are the bounds of one listener.
type connLimits struct {
	total, perSource int
	stall            time.Duration
	// shared are the addresses many clients connect from (a proxy's): only
	// total bounds them, as it does loopback and a Unix socket's clients.
	shared []netip.Addr
}

// apiLimits are the API listener's: the /ws clients --max-connections admits
// come on top, so that raising it needs no second setting.
func apiLimits(c Config) connLimits {
	ws := c.MaxConnections
	if ws <= 0 {
		ws = controllerapi.DefaultMaxConnections
	}
	return connLimits{total: maxConns + ws, perSource: maxConnsPerSource + ws, stall: writeStall}
}

// webLimits are the pages' listener's; the proxies the flags name stand for
// many browsers.
func webLimits(c Config) connLimits {
	l := connLimits{total: maxConns, perSource: maxConnsPerSource, stall: writeStall}
	for _, v := range []string{c.WebAdminSource, c.WebProxySource} {
		if a, err := netip.ParseAddr(v); err == nil {
			l.shared = append(l.shared, a.Unmap().WithZone(""))
		}
	}
	return l
}

// limitListener bounds the connections of a listener ([connLimits]) and the
// time a write may stall. A connection beyond a bound is closed at once: left
// in the kernel's queue it would keep everybody else waiting too.
type limitListener struct {
	net.Listener
	limits connLimits
	log    *slog.Logger

	mu       sync.Mutex
	open     int
	bySource map[netip.Addr]int
	logged   time.Time
	quiet    int
}

func limitConns(ln net.Listener, l connLimits, log *slog.Logger) *limitListener {
	return &limitListener{Listener: ln, limits: l, log: log, bySource: map[netip.Addr]int{}}
}

func (l *limitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		src := sourceAddr(c.RemoteAddr())
		if l.admit(src) {
			return &limitedConn{Conn: c, stall: l.limits.stall, release: sync.OnceFunc(func() { l.release(src) })}, nil
		}
		_ = c.Close()
	}
}

// sourceAddr is a peer's IP address without its port and zone; the zero Addr
// for a Unix socket's client.
func sourceAddr(a net.Addr) netip.Addr {
	if t, ok := a.(*net.TCPAddr); ok {
		return t.AddrPort().Addr().Unmap().WithZone("")
	}
	return netip.Addr{}
}

func (l *limitListener) admit(src netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	own := src.IsValid() && !src.IsLoopback() && !slices.Contains(l.limits.shared, src)
	if l.open < l.limits.total && (!own || l.bySource[src] < l.limits.perSource) {
		l.open++
		l.bySource[src]++
		return true
	}
	l.quiet++
	if now := time.Now(); now.Sub(l.logged) >= refusedEvery {
		l.log.Warn("fabricserver.http.connection_refused", slog.String("listen", l.Addr().String()), slog.String("remote", src.String()),
			slog.Int("open", l.open), slog.Int("open_from_remote", l.bySource[src]), slog.Int("max", l.limits.total),
			slog.Int("max_per_remote", l.limits.perSource), slog.Int("refused", l.quiet))
		l.logged, l.quiet = now, 0
	}
	return false
}

func (l *limitListener) release(src netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open--
	l.bySource[src]--
	if l.bySource[src] <= 0 {
		delete(l.bySource, src)
	}
}

// limitedConn gives every writeChunk bytes written the time stall. The bound
// is on the write and not on the answer (http.Server.WriteTimeout), since an
// event stream stays open and a handler may work for minutes before it
// answers. A deadline the handler sets itself holds as well, whichever ends
// first.
type limitedConn struct {
	net.Conn
	stall   time.Duration
	release func()

	mu sync.Mutex
	// set is the write deadline set from outside, zero for none; unbound:
	// the connection is a WebSocket's, whose sender has a rule of its own
	// for a client that does not read (protocol's watchdog).
	set     time.Time
	unbound bool
}

func (c *limitedConn) Close() error {
	defer c.release()
	return c.Conn.Close()
}

func (c *limitedConn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.SetWriteDeadline(t)
}

func (c *limitedConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.set = t
	return c.Conn.SetWriteDeadline(t)
}

// hijacked takes the bound away.
func (c *limitedConn) hijacked() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unbound = true
	_ = c.Conn.SetWriteDeadline(c.set)
}

// arm sets the deadline of the next chunk; false when no bound applies.
func (c *limitedConn) arm() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.unbound {
		return false
	}
	t := time.Now().Add(c.stall)
	if !c.set.IsZero() && c.set.Before(t) {
		t = c.set
	}
	_ = c.Conn.SetWriteDeadline(t)
	return true
}

func (c *limitedConn) Write(p []byte) (int, error) {
	n := 0
	for {
		chunk := p[n:]
		if c.arm() && len(chunk) > writeChunk {
			chunk = chunk[:writeChunk]
		}
		m, err := c.Conn.Write(chunk)
		n += m
		if err != nil || n >= len(p) {
			return n, err
		}
	}
}

// connState is the servers' http.Server.ConnState: a WebSocket's connection
// leaves the write bound with its upgrade.
func connState(c net.Conn, s http.ConnState) {
	if lc, ok := c.(*limitedConn); ok && s == http.StateHijacked {
		lc.hijacked()
	}
}
