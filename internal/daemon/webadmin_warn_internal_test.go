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
	for _, c := range []struct {
		cfg  Config
		warn bool
	}{
		{Config{WebAdmin: true}, false},
		{Config{Web: "127.0.0.1:8080", WebAdmin: true, WebAdminUnauthenticated: true}, true},
		{Config{Web: "127.0.0.1:8080"}, false},
		// A shared --web-admin-source the override accepted (decision 31).
		{Config{Web: "127.0.0.1:8080", WebAdminSource: "127.0.0.1", WebAdminUnauthenticated: true}, true},
		{Config{Web: "127.0.0.1:8080", WebAdminSource: "172.30.32.2"}, false},
	} {
		var b bytes.Buffer
		warnWebAdmin(c.cfg, slog.New(slog.NewTextHandler(&b, nil)))
		if got := strings.Contains(b.String(), "fabricserver.web.admin_unauthenticated"); got != c.warn {
			t.Errorf("web %q admin %v: warned %v", c.cfg.Web, c.cfg.WebAdmin, got)
		}
	}
}
