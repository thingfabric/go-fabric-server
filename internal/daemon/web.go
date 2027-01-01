// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"thingfabric.dev/go-fabric-ui/fabricui"

	"thingfabric.dev/go-fabric/datatype"
)

// webHandler is the pages of go-fabric-ui (0.13.0, docs/embedding.md):
// the node family over the device nodes — the default node of the
// --bridge-* flags (Options.Node, its configuration block
// Options.NodeConfig) and the node registry beside it (Options.Registry:
// the nodes the pages create, rename and delete), each erased in place by
// life (Options.Erase, NodeEntry.Erase) and a failed restart after an
// erase its warning (Options.Warnings) —, with no Exposure and
// its reason (the client decides what is exposed over /bridge), the Operation page over
// the daemon's log ring (ops), the controller family over ctrl (its
// graph, /controller/topology, the topology service /ws's
// get_network_topology answers from, controllerSource), and the
// admin rule of the flags for both — a controller route marked admin
// follows the same Options.Admin as a node page that writes. No node or
// a nil ctrl serves that family as disabled, a nil ops no Operation page.
// The controller node's ping is go-fabric-ui's own (its gofabric
// adapter's ControllerNode.Ping); the daemon passes nothing for it.
//
// go-fabric-ui checks every request's Host: loopback names and IP
// addresses pass, a DNS name only when --web-allowed-hosts lists it
// (Options.AllowedHosts) — or, with --web-proxy-source, when the request
// comes from that address (Options.AllowHost). go-fabric-ui hands its
// host check to such a proxy (fabricui/options.go:333-343 at go-fabric-ui v0.17.0: it must answer
// from what only the proxy can produce; the proxy's authentication of the
// user and its server names are the check then), so the flag names an
// authenticating proxy that forwards the browser's Host, never an address
// a browser connects from itself; --web-admin-source alone keeps the
// check. done ends the event streams (Options.Done); nil never does.
func webHandler(c Config, life *nodeLifecycle, def *bridgeHalf, reg *nodeRegistry, ctrl fabricui.ControllerSource, ops fabricui.Operations, log *slog.Logger, done <-chan struct{}) (http.Handler, error) {
	o := fabricui.Options{
		Logger: log, Controller: ctrl, Operations: ops,
		ExposureReason: exposureReason, Done: done,
		IssueURL:     c.IssueURL,
		AllowedHosts: hostList(c.WebAllowedHosts),
		// A device node without a fabric opens its own window at start
		// and go-fabric reopens it after a fresh one closes, so "open a
		// window" would answer 409 for as long as the node is
		// uncommissioned: the page's window replaces the node's own
		// (go-fabric-ui 0.17.0, issue 99). A window the page opened that
		// still runs, and an administrator's, stay 409.
		ReplaceOwnWindow: true,
	}
	if def != nil {
		// The pages read the half's switch, never a bare *node.Node, so
		// they follow the node an erase brings back (fabricui.NodeSwitch).
		o.Node = def.sw
		o.NodeConfig = defaultNodeConfig(def.spec)
		o.Erase = life.eraser(def)
		o.NodeReports = life.pageReports(def)
		if reg != nil {
			o.Registry = reg
		}
	}
	o.Warnings = func(ctx context.Context) []fabricui.Warning {
		out := append(c.supervisor.warnings(), c.parts.warnings(life.has)...)
		if life != nil {
			out = append(out, life.warnings(ctx)...)
		}
		return out
	}
	o.HostSecrets = apiSecrets(c.Token, c.apiAddr)
	admin, err := webAdmin(c)
	if err != nil {
		return nil, err
	}
	o.Admin = admin
	if c.WebAdmin && c.Token != "" {
		// Token mode with the API token as the pages' admin secret
		// (go-fabric-ui 0.18.0, issue 102): one
		// credential for the API and the pages; a request that carries
		// it is an admin and reads HostSecrets and the onboarding codes.
		o.AdminSecret = c.Token
	}
	if c.WebProxySource != "" {
		proxy, err := netip.ParseAddr(c.WebProxySource)
		if err != nil {
			return nil, fmt.Errorf("--web-proxy-source %q: %w", c.WebProxySource, err)
		}
		o.AllowHost = func(r *http.Request) bool { return fromAddr(r, proxy) }
	}
	h, err := fabricui.NewHandler(o)
	if err != nil {
		if c.WebAllowedHosts != "" {
			return nil, fmt.Errorf("--web-allowed-hosts: %w", err)
		}
		return nil, err
	}
	if c.WebAdminSource == "" {
		return h, nil
	}
	// Behind an Ingress the proxy is the only client: with host networking
	// the listener is on the LAN too, and every other source is refused
	// (the add-on's form, go-ha2fabric's WEB_ALLOW).
	src, _ := netip.ParseAddr(c.WebAdminSource) // checked by webAdmin
	return livez(src, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !fromAddr(r, src) {
			http.Error(w, "the pages answer the Ingress proxy only", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})), nil
}

// LivePath is the pages' liveness route: 200 "ok" whenever the pages'
// server serves, whatever the controller, the API halves or the device
// nodes report. The add-on's Supervisor watchdog asks it
// (addon/config.yaml watchdog), so a controller that is not yet healthy
// does not restart the add-on; GET /health on the API keeps its meaning.
const LivePath = "/livez"

// livez answers GET and HEAD of LivePath with 200 "ok" to src (the
// --web-admin-source, the add-on's 172.30.32.2) under a Host that is the
// IP address the connection arrived at — what an HTTP client asking
// http://<address>:<port>/livez sends, the Supervisor's watchdog among
// them, and what the Ingress, which forwards the browser's Host, does
// not. Every other request goes to next unchanged, so another client is
// still refused and the Ingress gets the pages' answer.
func livez(src netip.Addr, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != LivePath || r.Method != http.MethodGet && r.Method != http.MethodHead || !fromAddr(r, src) || !localHost(r) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok\n")
	})
}

// localHost is go-ha2fabric's (internal/web/web.go, 67a3302), as livez
// follows its health there: it reports whether r's Host, its port stripped, is the IP literal
// of the local address the connection arrived at.
func localHost(r *http.Request) bool {
	local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok {
		return false
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap() == local.AddrPort().Addr().Unmap()
}

// apiSecrets is Options.HostSecrets (go-fabric-ui 0.17.0, issue
// 100): the API's integration URL with its token and the
// token itself, which go-fabric-ui hands to an admin's request in host
// mode (--web-admin-source) and to a request that carries the admin secret
// in token mode (0.18.0), and never logs. Nil — no host_secrets —
// without a token: nothing on the API is then a secret. On a Unix socket
// the URL is the socket's path, the token beside it.
func apiSecrets(token string, api net.Addr) func(context.Context) []fabricui.HostSecret {
	if token == "" || api == nil {
		return nil
	}
	tok := fabricui.HostSecret{
		Label: "API token", Value: token,
		Hint: "Clients send it as Authorization: Bearer <token> or ?token=<token>.",
	}
	var where fabricui.HostSecret
	switch a := api.(type) {
	case *net.TCPAddr:
		where = fabricui.HostSecret{
			Label: "API URL", Value: "ws://" + net.JoinHostPort(urlHost(a.IP), strconv.Itoa(a.Port)) + "/ws?token=" + url.QueryEscape(token),
			Hint: "Paste it into Home Assistant's Matter integration as the server URL.",
		}
	default:
		where = fabricui.HostSecret{
			Label: "API socket", Value: api.String(),
			Hint: "Clients on this host connect to this socket with the API token.",
		}
	}
	return func(context.Context) []fabricui.HostSecret { return []fabricui.HostSecret{where, tok} }
}

// urlHost is the host part of the integration URL for a listener bound
// to ip: localhost for a loopback or unspecified address (the add-on's
// 127.0.0.1, a stand-alone ":5580"; the client on this host reaches it
// there), else the address itself.
func urlHost(ip net.IP) string {
	if ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
		return "localhost"
	}
	return ip.String()
}

// hostList is --web-allowed-hosts as a list, each entry trimmed; nil for
// none. The entries are go-fabric-ui's to validate (NewHandler).
func hostList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	var out []string
	for name := range strings.SplitSeq(value, ",") {
		out = append(out, strings.TrimSpace(name))
	}
	return out
}

// defaultNodeConfig is the default node's configuration block on its
// status page: the --bridge-* flags.
func defaultNodeConfig(s nodeSpec) *fabricui.NodeConfigView {
	listen := s.Listen
	if listen == "" {
		listen = ":5540"
	}
	return &fabricui.NodeConfigView{
		Source: fabricui.NodeConfigSourceConfiguration, SourceNote: "the --bridge-* flags (FABRIC_SERVER_BRIDGE_*)",
		Label: s.Label, Listen: listen, Discriminator: uint16(s.Discriminator), //nolint:gosec // checked by bridgeConfig before the node starts
		VendorID: datatype.VendorID(s.VendorID), VendorName: bridgeVendorName, //nolint:gosec // as above
		ProductID: uint16(s.ProductID), ProductName: bridgeProductName, //nolint:gosec // as above
		Store: s.Store,
	}
}

// webAdmin is Options.Admin: with --web-admin-source an admin is a request
// from that address (the proxy vouches for its user), with
// --web-admin-homeassistant only one whose user Home Assistant calls an
// administrator (homeAssistantAdmin), with
// --web-admin nil (the page's token mode, with the API token as its
// secret when there is one, webHandler), else nobody (read-only). With
// --web-admin-source the pages answer that address only (webHandler).
func webAdmin(c Config) (func(*http.Request) bool, error) {
	switch {
	case c.WebAdminSource != "":
		src, err := netip.ParseAddr(c.WebAdminSource)
		if err != nil {
			return nil, fmt.Errorf("--web-admin-source %q: %w", c.WebAdminSource, err)
		}
		if c.WebAdminHomeAssistant {
			return homeAssistantAdmin(src, c.supervisor), nil
		}
		return func(r *http.Request) bool { return fromAddr(r, src) }, nil
	case c.WebAdmin:
		return nil, nil
	}
	return func(*http.Request) bool { return false }, nil
}

// fromAddr reports whether the request's peer is src.
func fromAddr(r *http.Request, src netip.Addr) bool {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	return ap.Addr().Unmap() == src.Unmap()
}

// pages serve go-fabric-ui on --web. The listener is a part of its own: an
// address that is not there yet, or a listener that fails while it serves, is
// opened again, always on exactly --web. The handler is built anew when what it
// shows came up later (rebuild).
type pages struct {
	web   string
	admin bool
	// build makes the handler of the state now; done ends its event streams.
	build  func(done <-chan struct{}) (http.Handler, error)
	limits connLimits
	starts *starter
	log    *slog.Logger

	cur atomic.Pointer[builtPages]
	// mu guards srv and ended, and serialises the builds.
	mu    sync.Mutex
	srv   *http.Server
	ended bool
}

// builtPages is one build of the pages' handler; end ends its event streams.
type builtPages struct {
	http.Handler
	end func()
}

func (p *pages) ServeHTTP(w http.ResponseWriter, r *http.Request) { p.cur.Load().ServeHTTP(w, r) }

// rebuild replaces the handler by one of the state now. The open event streams
// end, and a page that follows one connects again.
func (p *pages) rebuild() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.rebuildLocked()
}

// refresh is rebuild for a handler that stands already.
func (p *pages) refresh() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur.Load() == nil {
		return
	}
	if err := p.rebuildLocked(); err != nil {
		p.log.Error("fabricserver.web.rebuild_failed", slog.Any("error", err))
	}
}

func (p *pages) rebuildLocked() error {
	if p.ended {
		return nil
	}
	done := make(chan struct{})
	h, err := p.build(done)
	if err != nil {
		return err
	}
	if old := p.cur.Swap(&builtPages{Handler: h, end: sync.OnceFunc(func() { close(done) })}); old != nil {
		old.end()
	}
	return nil
}

// open builds the handler, opens the listener and serves: the part's attempt.
func (p *pages) open(ctx context.Context) error {
	if p.cur.Load() == nil {
		if err := p.rebuild(); err != nil {
			return err
		}
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", p.web)
	if err != nil {
		return fmt.Errorf("--web: %w", err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ended {
		_ = ln.Close()
		return errPartGone
	}
	srv := newHTTPServer(p)
	p.srv = srv
	limited := limitConns(ln, p.limits, p.log)
	go func() {
		if err := servePages(srv, limited); err != nil && !errors.Is(err, http.ErrServerClosed) {
			_ = srv.Close()
			_ = ln.Close()
			p.starts.settle(partPages, passingError{fmt.Errorf("--web: the listener ended: %w", err)}, p.open)
		}
	}()
	p.log.Info("fabricserver.web.listening", slog.String("listen", ln.Addr().String()), slog.Bool("admin", p.admin))
	return nil
}

// servePages is the pages' server's Serve; a variable so a test can make the
// listener fail.
var servePages = func(srv *http.Server, ln net.Listener) error { return srv.Serve(ln) }

// stop ends the event streams first (Options.Done), so the server's shutdown
// does not wait for them, and then the server: a request in flight, which may be
// a commissioning of minutes, gets halfShutdownBudget before its connection is
// closed and its context ends with it.
func (p *pages) stop(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ended = true
	if b := p.cur.Load(); b != nil {
		b.end()
	}
	if p.srv == nil {
		return nil
	}
	sctx, cancel := context.WithTimeout(ctx, halfShutdownBudget)
	defer cancel()
	err := p.srv.Shutdown(sctx)
	if errors.Is(err, context.DeadlineExceeded) {
		p.log.Warn("fabricserver.web.request_cut", slog.String("reason", "a request of a page did not end within "+halfShutdownBudget.String()+" of the stop"))
		return p.srv.Close()
	}
	return err
}
