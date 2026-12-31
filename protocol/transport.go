// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// WebSocket adapts a coder/websocket connection to the send path's
// [Socket]: text frames, Abort closes without a handshake.
func WebSocket(c *websocket.Conn) Socket { return wsSocket{c} }

type wsSocket struct{ c *websocket.Conn }

func (s wsSocket) Write(ctx context.Context, frame []byte) error {
	return s.c.Write(ctx, websocket.MessageText, frame)
}

// Ping sends a ping and waits for the pong; coder/websocket reads the pong
// only inside a Read, on the connection's reader ([Conn.Serve]). While
// that reader is parked no pong arrives, and the keepalive does not count
// the pings it sends then.
func (s wsSocket) Ping(ctx context.Context) error { return s.c.Ping(ctx) }

func (s wsSocket) Abort(string) { _ = s.c.CloseNow() }

// Listen is a parsed --listen value.
type Listen struct {
	// Network is "tcp" or "unix".
	Network string
	// Address is the TCP address or the socket path.
	Address string
	// Mode is a Unix socket's file mode; 0 is 0660.
	Mode fs.FileMode
}

// DefaultListen is the listener when --listen is not given: the Unix
// socket fabric-server.sock in $XDG_RUNTIME_DIR. Without that directory
// there is no default: a shared directory such as /tmp lets another
// local user bind the path first, so the operator names the socket. The
// variable is checked as well: a directory that is not the daemon user's own,
// or that group or others may write (an inherited or misset variable), is
// refused for the same reason.
func DefaultListen() (Listen, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		return Listen{}, errors.New("listen: no --listen and no $XDG_RUNTIME_DIR for the default socket: name a socket in a directory of the daemon's own (unix:/path) or a TCP address")
	}
	if err := privateDir(dir); err != nil {
		return Listen{}, fmt.Errorf("listen: no --listen, and $XDG_RUNTIME_DIR %s is no place for the default socket: %w; name a socket in a directory of the daemon's own (unix:/path) or a TCP address", dir, err)
	}
	return Listen{Network: "unix", Address: filepath.Join(dir, "fabric-server.sock")}, nil
}

// ParseListen parses "unix:/path" or a TCP address ("127.0.0.1:5580",
// ":5580", "[::1]:5580"); empty is [DefaultListen].
func ParseListen(s string) (Listen, error) {
	switch {
	case s == "":
		return DefaultListen()
	case strings.HasPrefix(s, "unix:"):
		p := strings.TrimPrefix(s, "unix:")
		if p == "" {
			return Listen{}, errors.New("listen: unix: needs a socket path")
		}
		return Listen{Network: "unix", Address: p}, nil
	}
	if _, _, err := net.SplitHostPort(s); err != nil {
		return Listen{}, fmt.Errorf("listen: %q is neither unix:/path nor host:port: %w", s, err)
	}
	return Listen{Network: "tcp", Address: s}, nil
}

// Loopback reports whether the listener is reachable from this host only:
// a Unix socket, or a TCP address on a loopback IP or "localhost".
func (l Listen) Loopback() bool {
	if l.Network == "unix" {
		return true
	}
	host, _, err := net.SplitHostPort(l.Address)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Split(host, "%")[0])
	return ip != nil && ip.IsLoopback()
}

func (l Listen) String() string {
	if l.Network == "unix" {
		return "unix:" + l.Address
	}
	return l.Address
}

// Open opens the listener. A Unix socket file already at the path is
// dialled first: a live one (another instance listens) is refused, a stale
// one (the dial is refused) is removed. The socket then gets Mode: with 0660
// the owner and the owner's group may connect.
func (l Listen) Open(ctx context.Context) (net.Listener, error) {
	if l.Network == "unix" {
		if err := clearStaleSocket(ctx, l.Address); err != nil {
			return nil, err
		}
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, l.Network, l.Address)
	if err != nil {
		return nil, err
	}
	if l.Network == "unix" {
		mode := l.Mode
		if mode == 0 {
			mode = 0o660 // the owner's group may connect, as to any daemon socket
		}
		if err := os.Chmod(l.Address, mode); err != nil {
			_ = ln.Close()
			return nil, fmt.Errorf("listen %s: %w", l, err)
		}
	}
	return ln, nil
}

// clearStaleSocket removes the socket file at path when nothing listens
// on it; a live socket is an error naming the path, and so is a dial that
// fails other than refused (the path is not the daemon's to take).
func clearStaleSocket(ctx context.Context, path string) error {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return nil //nolint:nilerr // nothing there, or not a socket: the bind reports it
	}
	dctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(dctx, "unix", path)
	if err == nil {
		_ = c.Close()
		return fmt.Errorf("listen unix:%s: the socket is in use by a running process (another instance?)", path)
	}
	if !connRefused(err) {
		return fmt.Errorf("listen unix:%s: an existing socket answers neither as live nor as stale: %w", path, err)
	}
	// An instance that binds the path between the refused dial and this
	// removal loses its socket file: accepted, the window is a few system
	// calls wide, and the code before removed every socket file
	// unconditionally. A lock file beside the socket would close it.
	return os.Remove(path)
}

// CheckBound is [CheckListen] on the address a listener is bound to: a
// tokenless TCP listener must be bound to a loopback IP. "localhost" in
// --listen binds whatever the resolver returns for it, which a hosts file
// or resolver may map beyond loopback.
func CheckBound(addr net.Addr, token string) error {
	if token != "" {
		return nil
	}
	tcp, ok := addr.(*net.TCPAddr)
	if !ok {
		return nil
	}
	if ip, ok := netip.AddrFromSlice(tcp.IP); ok && ip.Unmap().IsLoopback() {
		return nil
	}
	return fmt.Errorf("listen: bound to %s, which is not loopback: a listener beyond loopback needs --token (or FABRIC_SERVER_TOKEN)", addr)
}

// AllowHosts wraps h for a tokenless TCP listener: a request is served
// only when its Host is a loopback IP literal, "localhost", a name under
// ".localhost", or one of names (host names, compared case-insensitively,
// a trailing dot ignored); every other request, on every route, is
// answered 403. A page in a browser on this host whose name was rebound
// to 127.0.0.1 still sends its own name as Host and is refused. It
// refuses a names entry that is not a bare host name.
func AllowHosts(names []string, h http.Handler) (http.Handler, error) {
	allowed := map[string]bool{}
	for _, n := range names {
		if !validHostName(n) {
			return nil, fmt.Errorf("allowed host %q: want a host name only (no scheme, port, path, wildcard or white space)", n)
		}
		allowed[strings.TrimSuffix(strings.ToLower(n), ".")] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostAllowed(r.Host, allowed) {
			http.Error(w, "host not allowed: this listener answers loopback names only", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	}), nil
}

// hostAllowed is AllowHosts' rule for one Host header. Brackets are the
// IPv6 literal's only, taken as written ("[::1]", "[::1]:5580"): an
// unbalanced bracket, a bracketed name or IPv4 address, or a trailing dot
// inside the brackets is refused, not trimmed into a loopback one
// (FuzzAllowHosts' hits).
func hostAllowed(hostport string, allowed map[string]bool) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	} else if len(hostport) > 1 && hostport[0] == '[' && hostport[len(hostport)-1] == ']' {
		host = hostport[1 : len(hostport)-1]
	}
	if strings.ContainsAny(host, "[]") {
		return false
	}
	if strings.HasPrefix(hostport, "[") {
		ip, err := netip.ParseAddr(host)
		return err == nil && ip.Is6() && ip.Unmap().IsLoopback()
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Unmap().IsLoopback()
	}
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || allowed[host]
}

// validHostName reports whether n is a DNS host name: labels of letters,
// digits and hyphens, separated by dots, a trailing dot allowed.
func validHostName(n string) bool {
	n = strings.TrimSuffix(n, ".")
	if n == "" || len(n) > 253 {
		return false
	}
	for label := range strings.SplitSeq(n, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for _, c := range label {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

// MinTokenLength is the shortest token the server accepts, in bytes: 16
// characters of even a hex alphabet are 64 bits, out of reach of an online
// guess against the constant-time compare of [RequireToken], which throttles
// as well; the token --token-file creates is 64 hex digits.
const MinTokenLength = 16

// CheckToken is the rule of a given token, from --token as from
// --token-file: no leading or trailing white space (the daemon trims
// both sources first) and at least [MinTokenLength] bytes.
func CheckToken(token string) error {
	if strings.TrimSpace(token) != token {
		return errors.New("the token has leading or trailing white space")
	}
	if len(token) < MinTokenLength {
		return fmt.Errorf("the token has %d bytes, fewer than %d", len(token), MinTokenLength)
	}
	return nil
}

// CheckListen enforces the authentication rule of the server: a TCP
// listener that is not loopback needs a token, and a token given follows
// [CheckToken] on every listener. It returns the error the daemon refuses to
// start with.
func CheckListen(l Listen, token string) error {
	if token == "" {
		if !l.Loopback() {
			return fmt.Errorf("listen %s: a listener beyond loopback needs --token (or FABRIC_SERVER_TOKEN)", l)
		}
		return nil
	}
	if err := CheckToken(token); err != nil {
		return fmt.Errorf("listen %s: %w", l, err)
	}
	return nil
}

// RequireToken wraps h: with a token, a request must carry it as
// "Authorization: Bearer <token>" (the scheme in any case, RFC 9110
// §11.1) or as the query parameter token, else it is answered 401. An empty
// token lets every request through (a loopback or Unix-socket listener).
//
// Wrong tokens are throttled per source address and logged to log (nil:
// slog.Default()), the token never: after 5 within a minute the source is
// answered 429 with Retry-After until the minute ends, with the right token
// too. Loopback and a Unix socket are shared by every program of the host:
// there the right token always passes, and a wrong one beyond the limit is
// answered 429 a second late. A request without a token is not counted.
func RequireToken(token string, h http.Handler, log *slog.Logger) http.Handler {
	const bearer = "Bearer "
	if token == "" {
		return h
	}
	if log == nil {
		log = slog.Default()
	}
	want := []byte(token)
	attempts := newAttemptLimiter(log)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.URL.Query().Get("token")
		if a := r.Header.Get("Authorization"); len(a) >= len(bearer) && strings.EqualFold(a[:len(bearer)], bearer) {
			got = a[len(bearer):]
		}
		if got != "" {
			source, shared := attemptSource(r.RemoteAddr)
			ok, wait := attempts.attempt(source, shared, subtle.ConstantTimeCompare([]byte(got), want) == 1)
			if ok {
				h.ServeHTTP(w, r)
				return
			}
			if wait > 0 {
				if shared {
					select {
					case <-time.After(attemptHold):
					case <-r.Context().Done():
					}
				}
				w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
				http.Error(w, "too many wrong tokens from this address; try again later", http.StatusTooManyRequests)
				return
			}
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="fabric-server"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
}
