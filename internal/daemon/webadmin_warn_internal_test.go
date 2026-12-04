// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package daemon

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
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
