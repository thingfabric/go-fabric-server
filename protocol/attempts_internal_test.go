// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func tokenRequest(h http.Handler, remote, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/ws", http.NoBody)
	r.RemoteAddr = remote
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func throttled(log *slog.Logger) http.Handler {
	return RequireToken("right-token", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }), log)
}

// TestWrongTokensAreThrottled: a source with 5 wrong tokens in a minute is
// answered 429 until the minute ends, with the right token too; every other
// source is served, and requests without a token are not counted.
func TestWrongTokensAreThrottled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := throttled(slog.New(slog.DiscardHandler))
		for range 20 {
			if w := tokenRequest(h, "192.0.2.7:1", ""); w.Code != http.StatusUnauthorized {
				t.Fatalf("without a token: %d", w.Code)
			}
		}
		for i := range attemptLimit {
			if w := tokenRequest(h, fmt.Sprintf("192.0.2.7:%d", i+1), "wrong"); w.Code != http.StatusUnauthorized {
				t.Fatalf("wrong token %d: %d", i+1, w.Code)
			}
		}
		time.Sleep(20 * time.Second)
		for _, tok := range []string{"wrong", "right-token"} {
			w := tokenRequest(h, "[::ffff:192.0.2.7]:9", tok)
			if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "40" {
				t.Fatalf("%s beyond the limit: %d, Retry-After %q", tok, w.Code, w.Header().Get("Retry-After"))
			}
		}
		if w := tokenRequest(h, "192.0.2.8:1", "right-token"); w.Code != http.StatusNoContent {
			t.Fatalf("another source: %d", w.Code)
		}
		time.Sleep(40 * time.Second)
		if w := tokenRequest(h, "192.0.2.7:1", "right-token"); w.Code != http.StatusNoContent {
			t.Fatalf("after the minute: %d", w.Code)
		}
	})
}

// TestSharedSourceKeepsItsClients: on loopback and a Unix socket the right
// token passes whatever other programs of the host send, and a wrong one
// beyond the limit waits for its refusal.
func TestSharedSourceKeepsItsClients(t *testing.T) {
	for _, remote := range []string{"127.0.0.1:4000", "[::1]:4000", "@", ""} {
		synctest.Test(t, func(t *testing.T) {
			h := throttled(slog.New(slog.DiscardHandler))
			for range attemptLimit {
				tokenRequest(h, remote, "wrong")
			}
			start := time.Now()
			if w := tokenRequest(h, remote, "wrong"); w.Code != http.StatusTooManyRequests || time.Since(start) != attemptHold {
				t.Errorf("%q: a wrong token beyond the limit: %d after %v", remote, w.Code, time.Since(start))
			}
			start = time.Now()
			if w := tokenRequest(h, remote, "right-token"); w.Code != http.StatusNoContent || time.Since(start) != 0 {
				t.Errorf("%q: the right token: %d after %v", remote, w.Code, time.Since(start))
			}
		})
	}
}

// TestConcurrentTokens: requests sent at once get no more tries.
func TestConcurrentTokens(t *testing.T) {
	h := throttled(slog.New(slog.DiscardHandler))
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		refused int
	)
	for range 50 {
		wg.Go(func() {
			if tokenRequest(h, "192.0.2.7:1", "wrong").Code == http.StatusUnauthorized {
				mu.Lock()
				refused++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if refused != attemptLimit {
		t.Fatalf("%d of 50 were tried, want %d", refused, attemptLimit)
	}
}

// TestAttemptTableAndLog: many sources stay within the table's size and the
// log's lines, a new one takes the oldest's place, and no token is logged.
func TestAttemptTableAndLog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		l := newAttemptLimiter(slog.New(slog.NewTextHandler(&out, nil)))
		for i := range attemptSources + 10 {
			l.attempt(fmt.Sprintf("s%d", i), false, false)
		}
		if len(l.sources) != attemptSources || l.order.Len() != attemptSources || l.sources["s9"] != nil || l.sources["s10"] == nil {
			t.Fatalf("%d sources, %d in order", len(l.sources), l.order.Len())
		}
		if n := strings.Count(out.String(), "fabricserver.api.token_refused"); n != attemptLines {
			t.Fatalf("%d lines, want %d", n, attemptLines)
		}
		time.Sleep(attemptWindow)
		out.Reset()
		h := throttled(slog.New(slog.NewTextHandler(&out, nil)))
		for range attemptLimit + 3 {
			tokenRequest(h, "192.0.2.7:1", "a-wrong-token")
		}
		if s := out.String(); strings.Count(s, "\n") != 2 || !strings.Contains(s, "remote=192.0.2.7 attempts=1 throttled=false") ||
			!strings.Contains(s, "attempts=5 throttled=true") || strings.Contains(s, "a-wrong-token") {
			t.Fatalf("the log:\n%s", s)
		}
	})
}
