// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package daemon

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestWarnWebAdmin: the unauthenticated admin is announced only where
// pages are served (--web), where checkWebAdmin has made sure
// --web-admin-unauthenticated was given; --web-admin without --web serves
// no page and names no flag that was not given (SR-P1-cfg-196).
func TestWarnWebAdmin(t *testing.T) {
	stubHostAddrs(t)
	for _, c := range []struct {
		cfg  Config
		warn bool
	}{
		{Config{WebAdmin: true}, false},
		{Config{Web: "127.0.0.1:8080", WebAdmin: true, WebAdminUnauthenticated: true}, true},
		// With the API token the pages ask for it (decision 52): no
		// warning, with or without the override.
		{Config{Web: "127.0.0.1:8080", WebAdmin: true, Token: "t0k3nt0k3nt0k3nt0k3n"}, false},
		{Config{Web: "127.0.0.1:8080", WebAdmin: true, Token: "t0k3nt0k3nt0k3nt0k3n", WebAdminUnauthenticated: true}, false},
		{Config{Web: "127.0.0.1:8080"}, false},
		// A shared --web-admin-source the override accepted (decision 31).
		{Config{Web: "127.0.0.1:8080", WebAdminSource: "127.0.0.1", WebAdminUnauthenticated: true}, true},
		{Config{Web: "127.0.0.1:8080", WebAdminSource: "172.30.32.2"}, false},
		// The override with a source only a proxy produces does nothing:
		// no warning (SR-P2-auth-197), an info line instead.
		{Config{Web: "127.0.0.1:8080", WebAdminSource: "172.30.32.2", WebAdminUnauthenticated: true}, false},
		// A host address, as read at start, is shared.
		{Config{Web: "127.0.0.1:8080", WebAdminSource: "192.0.2.7", WebAdminUnauthenticated: true}, true},
	} {
		var b bytes.Buffer
		warnWebAdmin(c.cfg, slog.New(slog.NewTextHandler(&b, nil)))
		if got := strings.Contains(b.String(), "fabricserver.web.admin_unauthenticated "); got != c.warn {
			t.Errorf("web %q admin %v source %q: warned %v", c.cfg.Web, c.cfg.WebAdmin, c.cfg.WebAdminSource, got)
		}
	}
	var b bytes.Buffer
	warnWebAdmin(Config{Web: "127.0.0.1:8080", WebAdminSource: "172.30.32.2", WebAdminUnauthenticated: true}, slog.New(slog.NewTextHandler(&b, nil)))
	if !strings.Contains(b.String(), "fabricserver.web.admin_unauthenticated_unused") || !strings.Contains(b.String(), "no effect") {
		t.Errorf("the override with a proxy-only source: %q, want the no-effect line", b.String())
	}
}

// TestWarnPlainToken is decision 63's "the start warns" (SR-P4-auth-191):
// the API token crossing plain HTTP beyond loopback — the /ws listener on
// a non-loopback TCP address, the pages beyond loopback with the token as
// their admin secret — is a warning advising a TLS proxy; loopback, a
// Unix socket, no token or no token mode is none, and the token is in no
// line. In source mode the pages hand the token to the named source
// only: one info line naming it, never the warning (SR-P4-leak-206,
// decision 70).
func TestWarnPlainToken(t *testing.T) {
	const token = "t0k3nt0k3nt0k3nt0k3n"
	tcp := func(a string) protocol.Listen { return protocol.Listen{Network: "tcp", Address: a} }
	for _, c := range []struct {
		cfg             Config
		listen          protocol.Listen
		api, page, info bool
	}{
		{Config{Token: token}, tcp("0.0.0.0:5580"), true, false, false},
		{Config{Token: token}, tcp("192.0.2.7:5580"), true, false, false},
		{Config{Token: token}, tcp("127.0.0.1:5580"), false, false, false},
		{Config{Token: token}, protocol.Listen{Network: "unix", Address: "/run/fs.sock"}, false, false, false},
		{Config{}, tcp("127.0.0.1:5580"), false, false, false},
		{Config{Token: token, Web: "0.0.0.0:8080", WebAdmin: true}, tcp("127.0.0.1:5580"), false, true, false},
		{Config{Token: token, Web: "[::]:8080", WebAdmin: true}, tcp("0.0.0.0:5580"), true, true, false},
		{Config{Token: token, Web: "127.0.0.1:8080", WebAdmin: true}, tcp("127.0.0.1:5580"), false, false, false},
		// Not the token mode: the pages do not carry the token.
		{Config{Token: token, Web: "0.0.0.0:8080"}, tcp("127.0.0.1:5580"), false, false, false},
		// Source mode: the info line naming the source, not the warning.
		{Config{Token: token, Web: "0.0.0.0:8080", WebAdminSource: "172.30.32.2"}, tcp("127.0.0.1:5580"), false, false, true},
		{Config{Token: token, Web: "172.30.32.1:8099", WebAdminSource: "172.30.32.2"}, tcp("127.0.0.1:5580"), false, false, true},
		{Config{Token: token, Web: "127.0.0.1:8080", WebAdminSource: "127.0.0.1", WebAdminUnauthenticated: true}, tcp("127.0.0.1:5580"), false, false, false},
		{Config{Web: "0.0.0.0:8080", WebAdminSource: "172.30.32.2"}, tcp("127.0.0.1:5580"), false, false, false},
	} {
		var b bytes.Buffer
		warnPlainToken(c.cfg, c.listen, slog.New(slog.NewTextHandler(&b, nil)))
		out := b.String()
		api := strings.Contains(out, "level=WARN msg=fabricserver.api.plain_ws ")
		page := strings.Contains(out, "level=WARN msg=fabricserver.web.plain_http ")
		info := strings.Contains(out, "level=INFO msg=fabricserver.web.token_to_source ")
		if api != c.api || page != c.page || info != c.info {
			t.Errorf("listen %s web %q admin %v source %q: api %v page %v info %v, want %v %v %v", c.listen, c.cfg.Web, c.cfg.WebAdmin, c.cfg.WebAdminSource, api, page, info, c.api, c.page, c.info)
		}
		if (api || page) && !strings.Contains(out, "TLS") {
			t.Errorf("listen %s web %q: no TLS proxy advised: %s", c.listen, c.cfg.Web, out)
		}
		if info && !strings.Contains(out, "admin_source="+c.cfg.WebAdminSource) {
			t.Errorf("web %q: the info line does not name the source: %s", c.cfg.Web, out)
		}
		if strings.Contains(out, token) {
			t.Errorf("the token in the warning: %s", out)
		}
	}
}
