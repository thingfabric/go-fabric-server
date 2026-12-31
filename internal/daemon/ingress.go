// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
)

// The pages' administrator behind Home Assistant's Ingress
// (--web-admin-homeassistant): the rule and the shape of go-ha2fabric
// (internal/web/web.go IngressAdmin, cmd/ha2fabric/supervisor.go
// supervisorGate, at ea0b86f). The proxy's address says who sent a request,
// not who the user is; the user's groups say that.

// The header the Supervisor sets on every request it forwards through
// Ingress, the Home Assistant user's groups separated by commas, and the
// group of its administrators (supervisor supervisor/api/ingress.py lines
// 418-419, supervisor/const.py lines 113, 620 and 652-653 at 2026.10.4). One
// a client sends itself is dropped (ingress.py lines 406-409).
const (
	userGroupsHeader = "X-Remote-User-Groups"
	adminGroup       = "system-admin"
)

// supervisorInfoURL is the Supervisor's GET /info, which every add-on's
// token may read (supervisor supervisor/api/middleware/security.py lines
// 100-111 at 2026.10.4).
const supervisorInfoURL = "http://supervisor/info"

// minSupervisor is the first Supervisor that sets userGroupsHeader: 2026.10.3
// has no such header and forwards one the client sends.
var minSupervisor = [3]int{2026, 10, 4}

const minSupervisorText = "2026.10.4"

// supervisorRetry is how often the version is read until it is known,
// supervisorRecheck how often after: a Supervisor updates seldom, and an
// update opens the pages without a restart of the add-on.
const (
	supervisorRetry   = 30 * time.Second
	supervisorRecheck = 10 * time.Minute
)

// The gate's warnings on the pages.
const (
	warningSupervisorTooOld  = "supervisor_too_old"
	warningSupervisorUnknown = "supervisor_unknown"
)

// ingressAdmin reports whether r's user is a Home Assistant administrator, by
// the groups the Supervisor states. Its caller has checked that the request
// comes from the Ingress proxy, and that this Supervisor sets the header.
func ingressAdmin(r *http.Request) bool {
	for _, v := range r.Header.Values(userGroupsHeader) {
		for g := range strings.SplitSeq(v, ",") {
			if strings.TrimSpace(g) == adminGroup {
				return true
			}
		}
	}
	return false
}

// homeAssistantAdmin is Options.Admin with --web-admin-homeassistant: a
// request of the Ingress proxy at src whose user is an administrator, on a
// Supervisor gate knows to state the groups. Without a gate nobody is.
func homeAssistantAdmin(src netip.Addr, gate *supervisorGate) func(*http.Request) bool {
	return func(r *http.Request) bool {
		return gate.isOpen() && fromAddr(r, src) && ingressAdmin(r)
	}
}

// supervisorGate knows whether the Supervisor states the user's groups. run
// reads its version until ctx ends; until it is known, and below
// minSupervisor, the pages have no administrator and say why.
type supervisorGate struct {
	url, token     string
	client         *http.Client
	log            *slog.Logger
	retry, recheck time.Duration

	mu sync.Mutex
	// version is the last one read, "" for none; open: it is minSupervisor
	// or later; err: why the last read failed; since: the state's begin.
	version string
	open    bool
	err     error
	since   time.Time
}

// newSupervisorGate reaches the Supervisor as the add-on's environment says:
// over the socket SUPERVISOR_SOCKET names when it exists, else over TCP with
// SUPERVISOR_TOKEN.
func newSupervisorGate(log *slog.Logger) *supervisorGate {
	socket := os.Getenv("SUPERVISOR_SOCKET")
	if socket != "" {
		if _, err := os.Stat(socket); err != nil { //nolint:gosec // G703: the add-on's own environment
			socket = ""
		}
	}
	return &supervisorGate{
		url: supervisorInfoURL, token: os.Getenv("SUPERVISOR_TOKEN"), client: supervisorClient(socket), log: log,
		retry: supervisorRetry, recheck: supervisorRecheck, since: time.Now(),
	}
}

// supervisorClient sends the token to the Supervisor and nowhere else: no
// proxy of the environment, no redirect followed.
func supervisorClient(socket string) *http.Client {
	tr := &http.Transport{}
	if socket != "" {
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}
	}
	return &http.Client{Timeout: 10 * time.Second, Transport: tr, CheckRedirect: noRedirect}
}

// noRedirect makes a redirect the answer, so that a credential stays with the
// server it was meant for.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// isOpen reports whether the groups header can be relied on; never on a nil
// gate.
func (g *supervisorGate) isOpen() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.open
}

// run reads the version until ctx ends. A read that fails later keeps what is
// known: a Supervisor that restarts was not downgraded.
func (g *supervisorGate) run(ctx context.Context) {
	for {
		v, err := g.read(ctx)
		if ctx.Err() != nil {
			return
		}
		t := time.NewTimer(g.record(v, err))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// record takes a read's outcome, logs what changed, and says when to read
// again.
func (g *supervisorGate) record(version string, err error) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		if g.err == nil {
			g.log.Warn("fabricserver.supervisor.unreadable", slog.Any("error", err), slog.Bool("admin", g.open))
		}
		g.err = err
		if g.version == "" {
			return g.retry
		}
		return g.recheck
	}
	g.err = nil
	if version == g.version {
		return g.recheck
	}
	g.version, g.open, g.since = version, atLeast(version, minSupervisor), time.Now()
	if g.open {
		g.log.Info("fabricserver.supervisor", slog.String("version", version), slog.Bool("admin", true))
	} else {
		g.log.Warn("fabricserver.supervisor", slog.String("version", version), slog.Bool("admin", false),
			slog.String("reason", "the pages have an administrator only on Supervisor "+minSupervisorText+" or later, which states the Home Assistant user's groups; until it is updated they show the status only"))
	}
	return g.recheck
}

// read is GET /info's supervisor version.
func (g *supervisorGate) read(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.url, http.NoBody)
	if err != nil {
		return "", err
	}
	if g.token != "" {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	res, err := g.client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET /info answered %d", res.StatusCode)
	}
	var body struct {
		Data struct {
			Supervisor string `json:"supervisor"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("GET /info: %w", err)
	}
	if body.Data.Supervisor == "" {
		return "", errors.New("GET /info states no version")
	}
	return body.Data.Supervisor, nil
}

// warnings are the pages' while the gate is shut.
func (g *supervisorGate) warnings() []fabricui.Warning {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	const need = "the pages have an administrator only on Supervisor " + minSupervisorText + " or later; until then they show the status only"
	switch {
	case g.open:
		return nil
	case g.version != "":
		return []fabricui.Warning{{Code: warningSupervisorTooOld, Message: "the Supervisor is " + g.version + ": " + need, Since: g.since}}
	case g.err != nil:
		return []fabricui.Warning{{Code: warningSupervisorUnknown, Message: "the Supervisor's version could not be read (" + g.err.Error() + "): " + need, Since: g.since}}
	}
	return []fabricui.Warning{{Code: warningSupervisorUnknown, Message: "the Supervisor's version is not read yet: " + need, Since: g.since}}
}

// atLeast reports whether version v, year.month.patch, is floor or later. One
// with a suffix (".dev1", "b1") counts only above floor, as a build before a
// release may lack what the release brings; one that does not parse does not
// count.
func atLeast(v string, floor [3]int) bool {
	m := supervisorVersion.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	for i, want := range floor {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return false
		}
		if n != want {
			return n > want
		}
	}
	return m[4] == ""
}

var supervisorVersion = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(.*)$`)
