// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol_test

import (
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric-server/protocol"
)

// FuzzRequireToken: with a token set, a request passes only when it
// carries exactly that token — as "Authorization: Bearer <token>" (the
// scheme in any case), or as
// the token query parameter when no Bearer header is sent — and every
// other request is answered 401 without reaching the handler.
func FuzzRequireToken(f *testing.F) {
	for _, s := range [][3]string{
		{"s3cret", "Bearer s3cret", ""},
		{"s3cret", "", "s3cret"},
		{"s3cret", "Bearer wrong", "s3cret"},
		{"s3cret", "bearer s3cret", ""},
		{"s3cret", "Basic czNjcmV0", "s3cret"},
		{"s3cret", "Bearer  s3cret", ""},
		{"s3cret", "Bearer ", ""},
		{"x", "", "x&token=y"},
		{"", "", ""},
	} {
		f.Add(s[0], s[1], s[2])
	}
	f.Fuzz(func(t *testing.T, token, auth, query string) {
		reached := false
		h := protocol.RequireToken(token, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			reached = true
			w.WriteHeader(http.StatusNoContent)
		}), slog.New(slog.DiscardHandler))
		r := httptest.NewRequest(http.MethodGet, "/ws", http.NoBody)
		r.URL.RawQuery = "token=" + url.QueryEscape(query)
		if auth != "" {
			// A header value net/http would refuse on the wire is not
			// a request the server can see.
			if strings.ContainsAny(auth, "\r\n\x00") {
				return
			}
			r.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if token == "" {
			if !reached {
				t.Fatal("an empty token refused a request")
			}
			return
		}
		bearer := len(auth) >= 7 && strings.EqualFold(auth[:7], "Bearer ")
		viaHeader := bearer && auth[7:] == token
		viaQuery := !bearer && query == token
		switch {
		case reached && !viaHeader && !viaQuery:
			t.Fatalf("token %q: passed auth %q query %q", token, auth, query)
		case !reached && (viaHeader || viaQuery):
			t.Fatalf("token %q: refused auth %q query %q", token, auth, query)
		case !reached && w.Code != http.StatusUnauthorized:
			t.Fatalf("refused with %d", w.Code)
		}
	})
}

// FuzzParseListen: a --listen value parses or is refused without a
// panic; a parsed listener prints back to itself, and one that claims
// loopback (and so starts without a token, CheckListen) is a Unix socket
// or a TCP address whose host is "localhost" or a loopback IP.
func FuzzParseListen(f *testing.F) {
	for _, s := range []string{
		"", "unix:/run/x.sock", "unix:", "127.0.0.1:5580", ":5580", "[::1]:5580", "localhost:5580",
		"0.0.0.0:5580", "[fe80::1%eth0]:5580", "[::ffff:127.0.0.1]:1", "127.0.0.1", "host:port:x",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		l, err := protocol.ParseListen(s)
		if err != nil {
			return
		}
		if s != "" {
			back, err := protocol.ParseListen(l.String())
			if err != nil || back != l {
				t.Fatalf("%q: %+v prints as %q, which parses as %+v, %v", s, l, l.String(), back, err)
			}
		}
		if protocol.CheckListen(l, "") != nil || l.Network == "unix" {
			return
		}
		host, _, err := net.SplitHostPort(l.Address)
		if err != nil {
			t.Fatalf("%q: loopback without a host: %v", s, err)
		}
		if host == "localhost" {
			return
		}
		ip := net.ParseIP(strings.Split(host, "%")[0])
		if ip == nil || !ip.IsLoopback() {
			t.Fatalf("%q: %q starts without a token", s, host)
		}
	})
}
