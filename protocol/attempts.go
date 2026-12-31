// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol

import (
	"container/list"
	"log/slog"
	"net/netip"
	"sync"
	"time"
)

// The throttle of wrong tokens, with the numbers of go-fabric-ui's admin
// secret: the pages take the same token (--web-admin), so the API must not be
// the faster place to try one.
const (
	// attemptWindow is the time a source's wrong tokens are counted in, from
	// its first.
	attemptWindow = time.Minute
	// attemptLimit is how many of them a source may send in it.
	attemptLimit = 5
	// attemptSources bounds the table; the oldest entry gives way.
	attemptSources = 1024
	// attemptHold is how long a wrong token beyond the limit waits for its
	// answer at a shared source, which is never refused unasked.
	attemptHold = time.Second
	// attemptLines bounds the log lines of a window, whatever the number of
	// sources.
	attemptLines = 20
)

// attemptLimiter counts wrong tokens per source. A source's count concerns
// that source alone: whatever others send, one without wrong tokens of its own
// is served.
type attemptLimiter struct {
	log *slog.Logger

	mu      sync.Mutex
	sources map[string]*attemptEntry
	// order holds the entries by start, the oldest first.
	order list.List
	// lines are the log lines since linesFrom, quiet the ones left out.
	lines, quiet int
	linesFrom    time.Time
}

type attemptEntry struct {
	source string
	start  time.Time
	fails  int
}

func newAttemptLimiter(log *slog.Logger) *attemptLimiter {
	return &attemptLimiter{log: log, sources: map[string]*attemptEntry{}}
}

// attempt is one token of source, right or wrong: ok says it is accepted,
// wait how long the source has to wait when it is over the limit. The test and
// the count are one step, so requests sent at once get no more tries than
// requests sent one after another.
//
// A source over the limit is refused with the right token too, else its answer
// would tell a right guess. At a shared source, an address every program of
// this host connects from, the right token is always accepted: refusing it
// would let one program shut out the others.
func (l *attemptLimiter) attempt(source string, shared, right bool) (ok bool, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for f := l.order.Front(); f != nil; f = l.order.Front() {
		if e, is := f.Value.(*attemptEntry); is && now.Before(e.start.Add(attemptWindow)) {
			break
		}
		l.drop(f)
	}
	e := l.sources[source]
	over := e != nil && e.fails >= attemptLimit
	if right && (shared || !over) {
		return true, 0
	}
	if over {
		return false, e.start.Add(attemptWindow).Sub(now)
	}
	if e == nil {
		if len(l.sources) >= attemptSources {
			l.drop(l.order.Front())
		}
		e = &attemptEntry{source: source, start: now}
		l.sources[source] = e
		l.order.PushBack(e)
	}
	e.fails++
	if e.fails == 1 || e.fails == attemptLimit {
		l.report(e, now)
	}
	return false, 0
}

// drop removes the entry f holds; l.mu is held.
func (l *attemptLimiter) drop(f *list.Element) {
	if e, ok := l.order.Remove(f).(*attemptEntry); ok {
		delete(l.sources, e.source)
	}
}

// report logs a source's first wrong token and the one that reaches the limit,
// never the token; l.mu is held.
func (l *attemptLimiter) report(e *attemptEntry, now time.Time) {
	if now.Sub(l.linesFrom) >= attemptWindow {
		l.lines, l.linesFrom = 0, now
	}
	if l.lines >= attemptLines {
		l.quiet++
		return
	}
	l.lines++
	l.log.Warn("fabricserver.api.token_refused", slog.String("remote", e.source), slog.Int("attempts", e.fails),
		slog.Bool("throttled", e.fails >= attemptLimit), slog.Int("not_logged", l.quiet))
	l.quiet = 0
}

// attemptSource is a request's source by its RemoteAddr: the address without
// port, and whether programs of this host share it (loopback, a Unix socket).
func attemptSource(remote string) (source string, shared bool) {
	ap, err := netip.ParseAddrPort(remote)
	if err != nil {
		return "local", true // a Unix socket's client has no address
	}
	a := ap.Addr().Unmap()
	return a.String(), a.IsLoopback()
}
