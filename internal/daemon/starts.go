// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
)

// The daemon consists of parts that start on their own: the controller half,
// each device node, and what stands beside them (the constants below). A part
// that does not start takes no other down. partLedger holds where each stands
// and is the one source of GET /health, the pages' warnings and the server's
// diagnostic report; starter starts the parts and is the only one that tries
// again.
const (
	partController = "controller"
	// partBridge is the default device node and, when the bridge half as a
	// whole does not start, that half; a registry node is nodePart(key).
	partBridge = "bridge"
	// partRegistry is nodes.json.
	partRegistry = "nodes"
	// partBridgeFiles is what is written once the default node's store
	// opened: the drawn passcode, nodes.json sealed, the removals finished.
	partBridgeFiles = "bridge-files"
	partBluetooth   = "bluetooth"
	partPages       = "web"
	partOTA         = "ota"
	partBackup      = "backup"
)

// partState is where a part stands.
type partState string

const (
	// partPending: its first start has not ended.
	partPending partState = "pending"
	// partRetrying: it did not start for a reason that can pass, and is tried
	// again in the background.
	partRetrying partState = "retrying"
	partServing  partState = "serving"
	// partFailed: it did not start, and a further try would change nothing.
	partFailed partState = "failed"
)

// part is one part as the ledger tells it: while it does not serve, with the
// reason and the time it stopped serving or was first tried.
type part struct {
	ID     string    `json:"part"`
	State  partState `json:"state"`
	Reason string    `json:"reason,omitempty"`
	Since  time.Time `json:"since"`

	err error
	// logged is the last reason logged while the part did not serve.
	logged string
}

// isHalf reports whether the part is the controller half or a device node: the
// daemon runs while one of them serves or may yet.
func (p part) isHalf() bool {
	return p.ID == partController || p.ID == partBridge || strings.HasPrefix(p.ID, partBridge+"/")
}

// partLedger is the state of the parts, in the order they were named. A nil
// ledger records nothing.
type partLedger struct {
	log *slog.Logger

	mu    sync.Mutex
	parts []part
	// settled: the first start of every part that Run waits for ended; served:
	// a half served since the daemon's start.
	settled, served bool
	// notes are findings of the start that are no part's state (note).
	notes []fabricui.Warning
	// trouble, when set, is told of every part that stops serving or is
	// noted once settled.
	trouble func()
	// hopeless is closed once every half failed and none ever served.
	hopeless chan struct{}
}

func newPartLedger(log *slog.Logger) *partLedger {
	return &partLedger{log: log, hopeless: make(chan struct{})}
}

// expect names parts that are to start.
func (l *partLedger) expect(ids ...string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, id := range ids {
		l.at(id)
	}
}

// at is the part id, added as pending; l.mu is held.
func (l *partLedger) at(id string) *part {
	i := slices.IndexFunc(l.parts, func(p part) bool { return p.ID == id })
	if i < 0 {
		i = len(l.parts)
		l.parts = append(l.parts, part{ID: id, State: partPending, Since: time.Now()})
	}
	return &l.parts[i]
}

// set moves the part id to state for err (nil when it serves) and logs the
// change: a failure once per reason, so a part tried for hours fills no log.
func (l *partLedger) set(id string, state partState, err error) {
	if l == nil {
		return
	}
	reason := ""
	if err != nil {
		reason = err.Error()
	}
	l.mu.Lock()
	p := l.at(id)
	was := *p
	p.err = err
	if state == partServing {
		p.logged = ""
	} else if reason != "" {
		p.logged = string(state) + " " + reason
	}
	said := p.logged == was.logged
	if p.State == partServing || state == partServing {
		p.Since = time.Now()
	}
	p.State, p.Reason = state, reason
	l.served = l.served || state == partServing && p.isHalf()
	trouble := l.trouble
	if !l.settled || said {
		trouble = nil
	}
	l.checkLocked()
	l.mu.Unlock()
	log := l.log.With(slog.String("part", id))
	switch {
	case state == partServing && (was.State == partRetrying || was.State == partFailed):
		log.Info("fabricserver.part.recovered", slog.Duration("after", time.Since(was.Since).Round(time.Second)))
	case said:
	case state == partRetrying:
		log.Error("fabricserver.part.retrying", slog.Any("error", err), slog.String("hint", retryHint))
	case state == partFailed:
		log.Error("fabricserver.part.failed", slog.Any("error", err), slog.String("hint", wayOut(err)))
	}
	if trouble != nil {
		trouble()
	}
}

// waits records that the part id serves but for something it waits for: one
// that is being tried again stays so until it has really started.
func (l *partLedger) waits(id string) {
	l.mu.Lock()
	retrying := l.at(id).State == partRetrying
	l.mu.Unlock()
	if !retrying {
		l.set(id, partServing, nil)
	}
}

// state is where the part id stands.
func (l *partLedger) state(id string) partState {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.at(id).State
}

// drop forgets the part id: a deleted node's.
func (l *partLedger) drop(id string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.parts = slices.DeleteFunc(l.parts, func(p part) bool { return p.ID == id })
}

// note records a finding of the start that stays until the daemon ends.
func (l *partLedger) note(w fabricui.Warning) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.notes = append(l.notes, w)
	l.mu.Unlock()
}

// found are the notes of the start.
func (l *partLedger) found() []fabricui.Warning {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.notes)
}

// settle ends the first round of starts: from now on no half that serves, is
// tried again or is pending closes hopeless, and every part that does not
// serve is told to trouble, nil for nobody.
func (l *partLedger) settle(trouble func()) {
	l.mu.Lock()
	l.settled, l.trouble = true, trouble
	l.checkLocked()
	if len(l.notes) == 0 && !slices.ContainsFunc(l.parts, func(p part) bool { return p.State == partRetrying || p.State == partFailed }) {
		trouble = nil
	}
	l.mu.Unlock()
	if trouble != nil {
		trouble()
	}
}

// checkLocked closes hopeless when it applies; l.mu is held.
func (l *partLedger) checkLocked() {
	if !l.settled || l.served || l.lastingLocked() == nil {
		return
	}
	select {
	case <-l.hopeless:
	default:
		close(l.hopeless)
	}
}

// lastingLocked is the joined reasons of the halves when every one of them
// failed; nil while one may serve, and without a half.
func (l *partLedger) lastingLocked() error {
	var errs []error
	for _, p := range l.parts {
		if !p.isHalf() {
			continue
		}
		if p.State != partFailed {
			return nil
		}
		errs = append(errs, p.err)
	}
	return errors.Join(errs...)
}

// lasting is lastingLocked's: the error the daemon ends with.
func (l *partLedger) lasting() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastingLocked()
}

// missing are the parts that do not serve.
func (l *partLedger) missing() []part {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(l.parts), func(p part) bool { return p.State == partServing })
}

// The pages' warning codes of a part that does not serve
// (fabricui.Warning.Code).
const (
	partRetryingCode = "part_retrying"
	partFailedCode   = "part_failed"
)

// warnings are the pages' warnings: the notes of the start, and each part that
// does not serve but those skip names, which have a warning of their own.
func (l *partLedger) warnings(skip func(id string) bool) []fabricui.Warning {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	out := slices.Clone(l.notes)
	l.mu.Unlock()
	for _, p := range l.missing() {
		switch {
		case skip(p.ID):
		case p.State == partRetrying:
			out = append(out, fabricui.Warning{Code: partRetryingCode, Message: p.ID + ": " + p.Reason + " (" + retryHint + ")", Since: p.Since})
		case p.State == partFailed:
			out = append(out, fabricui.Warning{Code: partFailedCode, Message: p.ID + ": " + p.Reason, Since: p.Since})
		}
	}
	return out
}

const retryHint = "the reason can pass: it is tried again in the background"

// starter starts the parts and tries those again whose reason can pass
// (passing), each with a growing, jittered pause, until it serves, fails for
// good, is gone or the daemon stops. A nil starter tries nothing again.
type starter struct {
	ctx  context.Context // ends with the daemon's stop
	halt context.CancelFunc
	// parts is told every outcome.
	parts *partLedger

	wg sync.WaitGroup
	// mu is held while an outcome is recorded, before partLedger.mu.
	mu sync.Mutex
	// running are the parts a retry runs for.
	running map[string]bool
	// tried counts each part's retries, for the pause: a part that came up
	// and fails again within triedFor goes on counting.
	tried map[string]tries
	// late counts the failures of parts that had come up (settle), which an
	// attempt that is just ending must not overwrite with its success.
	late map[string]int
	// ended counts how often a part was taken out (end): an attempt or a
	// retry from before says nothing about a part of the same name since.
	ended map[string]int
}

type tries struct {
	n  int
	at time.Time
}

const triedFor = 10 * time.Minute

func newStarter(ctx context.Context, parts *partLedger) *starter {
	ctx, halt := context.WithCancel(ctx)
	return &starter{ctx: ctx, halt: halt, parts: parts, running: map[string]bool{}, tried: map[string]tries{}, late: map[string]int{}, ended: map[string]int{}}
}

// errPartGone is an attempt's answer when its part is wanted no more: a
// deleted node, or a daemon that stops.
var errPartGone = errors.New("no longer wanted")

// errPartWaits is an attempt's answer when its part came up and has yet to
// start for good (partLedger.waits): a device node that waits for its client.
var errPartWaits = errors.New("waits")

// end takes the part id out, a deleted node's: an attempt still under way
// records nothing any more.
func (s *starter) end(id string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended[id]++
	delete(s.running, id)
	delete(s.tried, id)
	s.parts.drop(id)
}

// start makes the first attempt at the part id and, when it fails for a reason
// that can pass, leaves the rest to the background. The error is the first
// attempt's.
func (s *starter) start(id string, attempt func(context.Context) error) error {
	if s == nil {
		return attempt(context.Background())
	}
	s.parts.expect(id)
	err, _ := s.try(id, attempt)
	return err
}

// try makes one attempt and records its outcome; again is whether the part is
// to be tried again.
func (s *starter) try(id string, attempt func(context.Context) error) (err error, again bool) { //nolint:revive // err is the attempt's
	s.mu.Lock()
	before, ended := s.late[id], s.ended[id]
	s.mu.Unlock()
	err = attempt(s.ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended[id] != ended {
		return err, false
	}
	if s.late[id] != before && (err == nil || errors.Is(err, errPartWaits)) {
		// It came up and failed at once: settle recorded that.
		err, again = nil, s.running[id] && s.parts.state(id) == partRetrying
	} else {
		again = s.record(id, err, attempt)
	}
	if !again {
		delete(s.running, id)
	}
	if errors.Is(err, errPartWaits) {
		err = nil
	}
	return err, again
}

// startWithin is start beside the caller, which waits for the first attempt
// for at most d.
func (s *starter) startWithin(id string, d time.Duration, attempt func(context.Context) error) {
	s.parts.expect(id)
	done := make(chan struct{})
	s.wg.Go(func() {
		defer close(done)
		_, _ = s.try(id, attempt)
	})
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	case <-s.ctx.Done():
	}
}

// settle records what became of a part after it came up: it failed (and attempt
// brings it up again, when the error can pass), or it has really started. It
// returns whether the part is tried again.
func (s *starter) settle(id string, err error, attempt func(context.Context) error) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.late[id]++
	}
	return s.record(id, err, attempt)
}

// record moves the part to err's state and starts its retry; s.mu is held.
func (s *starter) record(id string, err error, attempt func(context.Context) error) bool {
	switch {
	case errors.Is(err, errPartGone) || s.ctx.Err() != nil && err != nil:
		return false
	case errors.Is(err, errPartWaits):
		s.parts.waits(id)
		return false
	case err == nil:
		s.parts.set(id, partServing, nil)
		return false
	case !passing(err):
		s.parts.set(id, partFailed, err)
		return false
	}
	s.parts.set(id, partRetrying, err)
	if !s.running[id] {
		s.running[id] = true
		ended := s.ended[id]
		s.wg.Go(func() { s.retry(id, ended, attempt) })
	}
	return true
}

// retry tries the part id until it needs no further try; ended is its count when
// the retries began.
func (s *starter) retry(id string, ended int, attempt func(context.Context) error) {
	for {
		t := time.NewTimer(retryPause(s.count(id)))
		select {
		case <-s.ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		s.mu.Lock()
		gone := s.ended[id] != ended
		s.mu.Unlock()
		if gone {
			return
		}
		if _, again := s.try(id, attempt); !again {
			return
		}
	}
}

// count is the number of retries of the part id before this one.
func (s *starter) count(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tried[id]
	if time.Since(t.at) > triedFor {
		t.n = 0
	}
	s.tried[id] = tries{n: t.n + 1, at: time.Now()}
	return t.n
}

// stop ends the retries, and waits for one under way until ctx ends.
func (s *starter) stop(ctx context.Context) error {
	s.mu.Lock() // no retry begins after this (record)
	s.halt()
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// errStopped is await's answer when the daemon's stop ended the wait.
var errStopped = errors.New("stopped while waiting")

// await repeats step until it answers nil or an error that does not pass, or
// ctx ends (errStopped): what every part needs first, the storage directory and the API's
// listener. Nothing serves meanwhile, so the log alone tells of it.
func await(ctx context.Context, log *slog.Logger, step func() error) error {
	last := ""
	for n := 0; ; n++ {
		err := step()
		if err == nil || !passing(err) {
			return err
		}
		if err.Error() != last {
			last = err.Error()
			log.Error("fabricserver.start.waiting", slog.Any("error", err), slog.String("hint", retryHint+"; nothing serves until it has passed"))
		}
		t := time.NewTimer(retryPause(n))
		select {
		case <-ctx.Done():
			t.Stop()
			return errStopped
		case <-t.C:
		}
	}
}

// retryPause is the pause before the retry n: from one second, doubled up to a
// minute, and between half and all of that, so that daemons which start
// together do not ask together. A variable so a test can shorten it.
var retryPause = func(n int) time.Duration {
	d := time.Minute
	if n < 6 {
		d = time.Second << n
	}
	return d/2 + rand.N(d/2) //nolint:gosec // G404: a pause, no secret
}

// passingError marks an error whose source knows that the reason can pass,
// where the error itself does not tell.
type passingError struct{ error }

func (e passingError) Unwrap() error { return e.error }

// passing reports whether the reason of a failed start can pass without
// anybody changing a setting or a file: an address, an interface or a port
// that is not there or not free yet, a peer that does not answer, a full or
// read-only disk, a store that is busy, a clock that is not set. It knows the
// errors that say so; any other lasts.
func passing(err error) bool {
	var (
		marked passingError
		dns    *net.DNSError
		op     *net.OpError
		db     interface{ Code() int }
	)
	switch {
	case err == nil:
		return false
	case errors.As(err, &marked), errors.As(err, &dns), errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded), errors.Is(err, driver.ErrBadConn):
		return true
	case errors.As(err, &op) && (op.Timeout() || op.Op == "route"): // net.InterfaceByName's, which no errno names
		return true
	case errors.As(err, &db) && slices.Contains(passingSQLite, db.Code()&0xff):
		return true
	case time.Now().Year() <= 2000:
		// A host without a battery-backed clock before its first time
		// synchronisation: no certificate can be dated before 2000
		// (go-fabric controller/ca/encode.go:40-43 at v0.52.0).
		return true
	}
	return slices.ContainsFunc(passingErrnos, func(e syscall.Errno) bool { return errors.Is(err, e) })
}

var passingErrnos = []syscall.Errno{
	syscall.EADDRINUSE, syscall.EADDRNOTAVAIL, syscall.ENODEV, syscall.ENETDOWN, syscall.ENETUNREACH,
	syscall.EHOSTUNREACH, syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.ETIMEDOUT,
	syscall.ENOSPC, syscall.EDQUOT, syscall.EROFS, syscall.EIO, syscall.EMFILE, syscall.ENFILE, syscall.ENOMEM, syscall.EAGAIN,
}

// passingSQLite are SQLite's primary result codes of a state that can pass
// (https://www.sqlite.org/rescode.html): BUSY, LOCKED, NOMEM, IOERR, FULL,
// CANTOPEN (a directory without space for the file, or no free descriptor) and
// PROTOCOL.
var passingSQLite = []int{5, 6, 7, 10, 13, 14, 15}

// wayOut is what to do about an error that does not pass.
func wayOut(err error) string {
	const keep = "nothing is changed in the meantime"
	var (
		db     interface{ Code() int }
		syntax *json.SyntaxError
	)
	switch {
	case errors.As(err, &db) && (db.Code()&0xff == 11 || db.Code()&0xff == 26): // CORRUPT, NOTADB
		return "the database is damaged: stop the daemon, put the file aside and restore it from a backup; " + keep
	case errors.As(err, &syntax), errors.Is(err, io.ErrUnexpectedEOF):
		return "the file is damaged: restore it from a backup, or correct it, and restart the daemon; " + keep
	}
	return fmt.Sprintf("correct what the error names and restart the daemon; %s", keep)
}
