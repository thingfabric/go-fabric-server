// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package protocol_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestP2X1TokenAsGiven (SR-P2-auth-03, red): --token (and
// FABRIC_SERVER_TOKEN) is used as given: a token of white space only, or
// of one character, satisfies CheckListen for a listener on every
// interface, and RequireToken then admits it. --token-file trims white
// space and refuses an empty file; the flag has neither rule nor a
// minimum length.
func TestP2X1TokenAsGiven(t *testing.T) {
	wide, err := protocol.ParseListen("0.0.0.0:5580")
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{" ", "\t", "x"} {
		if protocol.CheckListen(wide, tok) == nil {
			h := protocol.RequireToken(tok, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			r := httptest.NewRequest(http.MethodGet, "http://192.168.1.5:5580/ws?token="+url.QueryEscape(tok), http.NoBody)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			t.Errorf("a token %q opens a listener on every interface (a guess with it: %d)", tok, w.Code)
		}
	}
}

// TestP2X1RuntimeDirNotChecked (SR-P2-auth-04, red): the default socket
// goes into $XDG_RUNTIME_DIR whatever that directory is: one every local
// user may write (an inherited or misset variable, /tmp) is used, so
// auth-33's case comes back through the environment — another user binds
// or replaces fabric-server.sock there. Expected: a directory that is not
// the daemon user's own with mode 0700 is refused, as auth-33 refused /tmp.
func TestP2X1RuntimeDirNotChecked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no modes")
	}
	dir := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o1777); err != nil { //nolint:gosec // the shared directory under test
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	l, err := protocol.DefaultListen()
	if err != nil {
		return // refused: the rule holds
	}
	ln, err := l.Open(context.Background())
	if err != nil {
		return
	}
	defer ln.Close()
	t.Errorf("the default socket opens in a directory every local user may write (mode 1777): %s", l)
}
