# Phase 2 fix wave, implementer B

- **Role:** B — the daemon, the listener, node removal, the docs. Opus, no
  sub-agents. Brief `notes/briefs/2026-12-03-p2-fix.md`.
- **Branch:** `review/p2`, worktree shared with A; only B's paths staged.
- **Commits (B):**
  - `1e84c93` test(review): the red tests copied in unchanged (RED on purpose)
  - `8e391f1` fix(daemon): auth-01..04 (+ folding of the daemon and protocol tests)
  - `5c62d0c` fix(controllerapi): err-80 (+ folding of the controllerapi tests), closes #75
  - `da2b2d6` docs: changelog, operations, protocol
  - `98cd3f7` test(controllerapi): the goroutine leak guard without tests parked in `t.Parallel` (test-386)
  - Note: `8e391f1` also carries the three controllerapi `git mv` renames
    (R100, content unchanged); their content and names change in `5c62d0c`.

## Rows

| Row | Status | Commit | Red test → folded as | Standing guard |
| --- | --- | --- | --- | --- |
| SR-P2-auth-01 (decision 31) | fixed | `8e391f1` | `TestP2X1AdminSourceLoopback` → `internal/daemon/gates_test.go` `TestAdminSourceShared` (loopback v4/v6/mapped, `127.0.0.2`, unspecified v4/v6, a host address, mapped host address; override accepted; `172.30.32.2`, another LAN address, `fe80::2` accepted; unparsable; interface listing failing) | the same test; `TestWarnWebAdmin` (new rows); `TestRunHostSecrets` and the `Run` test at `daemon_test.go:205` (source `127.0.0.1`) now pass `WebAdminUnauthenticated`; short tokens in the daemon's tests raised to 16+ bytes |
| SR-P2-auth-02 (decision 31) | fixed | `8e391f1` | `TestP2X1ProxySourceLoopbackRebinding` → `TestProxySourceSharedRebinding` (refused with every admin mode, also with the override) | the same test |
| SR-P2-auth-03 | fixed | `8e391f1` | `protocol/p2_x1_auth_test.go` `TestP2X1TokenAsGiven` → `internal/daemon/gates_test.go` `TestTokenRules` (whole `Run` on `0.0.0.0:0` refuses `" "`, `"\t\n"`, `"x"`, 15 bytes padded; trims a 16-byte token; a 1-byte `--token-file`) and `protocol/transport_test.go` `TestCheckToken` | both tests |
| SR-P2-auth-04 | fixed | `8e391f1` | `TestP2X1RuntimeDirNotChecked` → `protocol/transport_test.go` `TestDefaultListenRefusesSharedRuntimeDir` (mode 1777, symlink, missing; the user's own 0700 accepted) | the same test |
| SR-P2-err-80 (decision 34) | fixed | `5c62d0c` | `TestP2X3RemoveLoadFailedNode` → `controllerapi/loadfailed_test.go` `TestRemoveLoadFailedNode` (plus: a second `remove_node` is `NodeNotExists`, gone after a restart) | the same test |
| SR-P2-adpt-82 (decision 36) | not fixed here (upstream, boundary rule) — issue drafts below; `docs/operations.md` workaround | `da2b2d6` | `TestP2X3FreshWindowOnEachNode` → `internal/daemon/freshwindow_test.go` `TestFreshWindowCodeOnEachNode`, **skipped** naming the go-fabric issue; `FABRIC_SERVER_TEST_FRESH_WINDOW=1` runs it | — (turns into the guard at the lift that carries the fix) |

Held guards folded (no `p2_`, no reviewer letters): `internal/daemon/gates_test.go`
`TestIngressSpoofedHeaders`, `TestAPIHostRules`, `TestTokenForms`,
`TestStartRefusalsFromEnvironment`; `internal/daemon/stalledpeers_test.go`
`TestWholeDaemonStalledPeers`; `controllerapi/browserorigin_test.go`
`TestBrowserOrigin`, `TestUnauthenticatedTakesNoSlot`;
`controllerapi/goroutineleak_test.go` `TestNoGoroutineLeakPerClient`;
`controllerapi/loadfailed_test.go` `TestUnfilteredReadLeavesTheCache` (probe, logs).

### Decisions taken in the fix

- **auth-01/-02, "host-local":** `net.InterfaceAddrs` at start, unmapped,
  zone dropped (`guard.go` `sharedSource`, `hostAddrs` a variable for the
  tests); a failure to list the addresses stops the start (fail closed).
  `--web-admin-unauthenticated` now needs `--web-admin` **or**
  `--web-admin-source` (message: "needs --web-admin or --web-admin-source");
  with a non-shared source it is accepted and only warns. The rule is a
  start rule (`checkWebAdmin`), as decision 26's; `webHandler` alone does
  not check (the tests' page harnesses use `127.0.0.1` directly).
- **auth-03, the minimum: 16 bytes** (`protocol.MinTokenLength`), for
  `--token` and `--token-file` alike, on every listener (one rule; with
  `--bridge` a loopback TCP listener needs the token too, decision 16).
  Why 16: 16 characters even of a hex alphabet are 64 bits — out of reach
  of an online guess against `RequireToken`'s constant-time compare — and
  short enough for a hand-chosen passphrase; the token `--token-file`
  creates is 64 hex digits, the add-on's `run.sh` checks 64 hex digits, so
  the add-on is unaffected. **Difference from the brief/X1:** the rule is
  in `protocol.CheckToken`, applied by the daemon's `apiToken` before
  `CheckListen`; `protocol.CheckListen` itself is unchanged, because
  `protocol/codec_test.go:123` (A's path) asserts `CheckListen(l, "t")`
  passes on `:5580` and `0.0.0.0:5580`. The red test's intent (a start on
  every interface with `" "`, `"\t"`, `"x"`) is guarded end to end by
  `TestTokenRules` through `Run`. If the coordinator wants `CheckListen` to
  call `CheckToken` as well: one line in `transport.go` plus `"t"` → a
  16-byte token in `codec_test.go:123`.
- **auth-04, the mode rule:** a directory (`Lstat`, no symlink), owned by
  the daemon's uid, not writable by others, and writable by group only when
  the group is the daemon's own gid. Why not "no group write" outright:
  the socket is 0660 by design (the daemon's group may connect to the API
  anyway), and on a user-private-group system with umask 0002 `t.TempDir()`
  subdirectories are 0775, which made `protocol/codec_test.go:101` (A's
  path) fail locally. Windows: no check (no mode bits), in
  `refused_windows.go`.
- **err-80:** no `node_removed` (the cache never held the node; `refresh`
  after `Forget` emits nothing).
- **`TestWholeDaemonStalledPeers`** (held, conc-80): the 8-second
  measurement loop of bound-83 dropped (A's row); about 12 s remain (the
  stop with stalled peers takes ~5 s by design), so it is gated by
  `testing.Short()` — `make test` runs without `-short`, so it still runs
  there. It now accepts a second `/bridge` client being **admitted** (the
  stalled one dropped by A's bound-83 cap) as well as refused; check at
  integration that A's cap leaves it green.

## Issue drafts

### go-fabric: discovery keeps a cached commissionable instance's old discriminator after the node opens a new window

- **Why (this server's need):** go-fabric-ui's `Options.ReplaceOwnWindow`
  (go-fabric-ui #99, adopted in go-fabric-server #91) lets the pages open a
  fresh window over a device node's own; the server's controller half then
  pairs with that window's code. A controller (`client/discovery.Scanner`)
  that saw the node's commissionable instance before — any earlier
  discovery or commissioning — never finds it under the new
  discriminator: a `ByLongDiscriminator` search times out.
- **Verified sources (go-fabric `v0.32.0`):**
  1. Node side: `node/commissioning.go:197-200` — `adv := h.advertisement()`,
     then `adv.Discriminator = basic.discriminator`: the instance name is
     kept, only the TXT's `D` (and `CM`) change.
  2. Controller side: `client/discovery/scanner.go:721-723` —
     `if s.cache.has(lower) { return }`: a known instance is not rebuilt;
     `:889-893` `refresh` re-reads only `Addresses` and `Hostname`
     ("Mirrors matter.js 0ceb202d CommissionableMdnsScanner.ts:525-531").
  3. Why a general `discover` after the open recovers it: to be confirmed
     in go-fabric (question 2).
- **Scope / shape (one of, go-fabric's call):** (a) the node draws a new
  commissionable instance name per window (as a CHIP SDK device does on a
  new window), or (b) the scanner's cached device follows its TXT record
  (`D`, `CM`, and the rest) on a changed record, and a waiter matching the
  new discriminator is notified. No facade change for this server.
- **Parity tests to port:** matter.js's commissionable scanner test of a
  record update for a cached instance, if one exists at the pinned
  matter.js commit; otherwise a go-fabric parity test: a cached instance
  whose TXT changes `D` is found by `ByLongDiscriminator` of the new value.
- **`by_design.md` row:** only if (a) — the node's instance name per
  window — differs from matter.js's node.
- **Acceptance:** a controller that discovered a node, after the node's
  `OpenBasicWindow` under a new discriminator, finds it by the new long
  discriminator within one search; reproduction: go-fabric-server
  `internal/daemon/freshwindow_test.go` `TestFreshWindowCodeOnEachNode`
  (`discover-first`, `FABRIC_SERVER_TEST_FRESH_WINDOW=1`) on `fabrictest`.
- **What stays here:** nothing in code (boundary rule, decision 14); the
  `docs/operations.md` workaround (run `discover` after the page opened the
  window and before pairing, or pair on the configured codes) until the
  lift; the skipped test is unskipped at that lift.
- **Open questions:** 1. (a) or (b)? 2. Why does a general `discover`
  after the open recover the record while a `ByLongDiscriminator` search
  does not?

### go-fabric-server follow-up: unskip `TestFreshWindowCodeOnEachNode` at the go-fabric lift that renews a cached instance's discriminator

- References the go-fabric issue above (decision 36, SR-P2-adpt-82).
- At the lift: drop the skip in `internal/daemon/freshwindow_test.go`, drop
  the workaround paragraph in `docs/operations.md` ("A controller that saw
  the node's commissionable record …"), a changelog line.
- Acceptance: the test passes in `make ci` with all three subtests.

## Guards (a clean `git archive` copy of HEAD, so A's uncommitted work is not in it)

HEAD before `da2b2d6`, after `da2b2d6`:

- `exit ci 0`
- `exit race 0`
- `exit test-386 2` — `TestNoGoroutineLeakPerClient` (held guard) counted
  the package's tests parked in `t.Parallel` as leaked; fixed in `98cd3f7`
- `exit cover-check 0`
- `exit fuzz-smoke 0`

Rerun after the fix, HEAD `f52ad29` (includes `98cd3f7` and A's commits up to then):

- `exit test-386 0`

Not rerun at `f52ad29`: ci, race, cover-check, fuzz-smoke (`98cd3f7`
changes one test helper only; `GOARCH=386 go test -count=3` of the test and
`golangci-lint` on `controllerapi` green). Not run: `make vuln licenses
secrets`, `release`, `docker`, `addon-image` (no dependency change, disk);
`make compat-python` (only `remove_node` of a load-failed node moved on
`/ws`, not a path the python client tests).

## Round 2 (coordinator's items)

### Commits

- `a519418` test(controllerapi): the leak guard counts the server's goroutines only
- `2d461a6` fix(protocol): `CheckListen` applies `CheckToken` on every listener (auth-03), `codec_test.go:122` token raised
- `bba490d` docs: A's changelog and `docs/protocol.md` lines

### 1. `TestNoGoroutineLeakPerClient` — a test artifact, not a server leak

- **Reproduced:** `go test -count=8 -failfast -run TestNoGoroutineLeakPerClient ./controllerapi`
  failed in 2 of 3 runs ("30 before, 37 after").
- **Evidence:** a temporary probe wrote the full goroutine dump at the
  base and after the 10 s wait; a diff grouped by top non-runtime frame and
  creator gives exactly one difference:
  `+11 go-fabric/client/exchange.(*Exchange).Next <- created by go-fabric/client/interaction.(*Interaction).subscribeOnce.func2`
  (stack: `subscribeOnce.func2.1` → `abandonSubscription` → `Exchange.Next`).
  These are the establishments the server cancels when a client drops its
  socket right after `subscribe`: go-fabric abandons them and awaits the
  device's report (go-fabric v0.32.0 `client/interaction/subscribe.go:270-279`,
  `:325-345`; mirrors matter.js `ClientInteraction.ts:1084-1097`), bounded by
  `Exchange.Next`'s default `MaxPeerResponseTime` (`client/exchange/exchange.go:1063-1080`).
  With the wait raised to 90 s, 40 runs: every slow case settled at the
  base after 10.9–11.1 s; the others within 200 ms. So they end on their
  own, just after the test's 10 s.
- **The coordinator's dump** ("one live `/ws` connection: `wsConn.run.func1`,
  `Conn.writer`, `Conn.keepaliver`, 2× pollWait"): that is the test env's
  own `e.client` connection (created in the env's goroutine, present at the
  base too). The old failure message printed only the goroutines with this
  repository's frames, which hid go-fabric's extra ones.
- **Fix:** the guard counts only goroutines with frames of this repository
  (controllerapi, protocol, client), not the test goroutine itself and not
  tests parked in `t.Parallel`, with slack 0: "the server's goroutines: 6
  before, 6 after". `-count=20` green on amd64 (20/20) and `GOARCH=386`
  (20/20). A leaked server connection adds at least three goroutines
  (`wsConn.run`, `writer`, `keepaliver`), so the guard still catches one.
- go-fabric's abandonment window is go-fabric's life cycle (boundary rule,
  decision 14) and is time-bounded: no issue needed.

### 2. auth-03 in `CheckListen`

`CheckListen` now refuses a token that fails `CheckToken`, on every
listener; `TestCheckToken` also covers `CheckListen` on `0.0.0.0`, loopback
and a Unix socket. `codec_test.go:122` (was `:123`) uses
`"token-of-the-test"`. The umask case at `codec_test.go:101` needs no
change: `t.TempDir()`'s `0775` under umask 0002 passes `privateDir`, as the
group is the daemon's own.

### 3. A's docs and changelog

All of A's lines are in. In `changelog.md` Unreleased, under Security: the
nesting cap and linear check, and the reply cap. Under Fixed: the bounded
log lines and the `/bridge` refusal cap.

In `docs/protocol.md`:
- Delivery to slow clients: responses are now bounded.
- A new difference item for the reply cap, citing `WebSocketConnection.ts:155-158`, `:68`.
- The `/bridge` "One bridge client at a time" item: the cap of four refusals.
- The nesting cap item after "Validation at the door".
- Decision 35's item after the endpoint number's lifetime, with "— within one run, see below" on the `Batch.Forget` sentence.
- doc-141 in the `pairing_codes` row and the `commissioning_window` row.

Deviation: decision 35's line says "waits for a go-fabric facade (decision 35)" instead of
"go-fabric#<n>", as the issue is not filed yet. Put in the number when it is.

### 4. Guards (a detached worktree at HEAD `bba490d`, removed afterwards)

HEAD before `bba490d`, after `bba490d`:

- `exit ci 0`
- `exit race 0`
- `exit test-386 0`
- `exit cover-check 0`
- `exit fuzz-smoke 0`
- `exit vuln 0`
- `exit licenses 0`
- `exit secrets 0`
- `exit release 0` (with `version-check`)

Skipped:
- `make docker` and `make addon-image`: no disk to spare.
- `make compat-python`: `/ws` wire shapes did not move. The two `/ws`
  changes are `remove_node` of a load-failed node answering success, which
  no compat path exercises, and A's reply cap closing a connection that
  leaves more than 16 MiB of replies unread, which Home Assistant's normal
  bursts and the python client never reach. No frame shape changed.

## Round 3 (pre-merge read, `phase-2-premerge.md`)

### Commits

- `6dd6e07` fix(daemon): auth-197; test-191 (the skip names go-fabric#669); test-192; auth-195 comment; the flag help says "16 bytes"
- `4fd853b` docs: test-191 (`docs/protocol.md` → go-fabric#668, `docs/operations.md` → #669), doc-193, doc-194, auth-195, auth-196, auth-197

### Rows

| Row | Status | Where |
| --- | --- | --- |
| SR-P2-test-191 (B's part) | fixed | `internal/daemon/freshwindow_test.go` skip names thingfabric/go-fabric#669; `docs/protocol.md` decision-35 line names thingfabric/go-fabric#668; the `docs/operations.md` workaround names #669. No changelog line carried "decision 35". The bridgeapi skips are A's (`71a9959`) |
| SR-P2-test-192 | fixed | `TestRemoveLoadFailedNode` drains the client's events for 1 s after `remove_node`; any `node_*` event fails it |
| SR-P2-doc-193 | fixed | "16 bytes" in `docs/operations.md` (`--token`, `--token-file`), `changelog.md`, the `--token` flag help. The `MinTokenLength` comment keeps "16 characters of even a hex alphabet are 64 bits": that is the entropy argument, and those characters are bytes |
| SR-P2-doc-194 | fixed | "unread" in `docs/protocol.md` (delivery to slow clients; it said "unwritten") and in the difference item and the changelog, which already said "unread" |
| SR-P2-auth-195 | documented, rule unchanged | `docs/operations.md` `--listen` row: a runtime dir the daemon's own group may write is accepted, the group may connect anyway and can also remove and replace the socket, keep it 0700; `protocol/refused_other.go` `privateDir` comment points there |
| SR-P2-auth-196 | documented | "as read at start" / "at start" in `docs/operations.md` (`--web-admin-unauthenticated` row, The pages) and the changelog line |
| SR-P2-auth-197 | fixed (warn, not refuse) | `warnWebAdmin`: the warning only for a shared source (reason names why: loopback, unspecified, host address); a proxy-only source logs `fabricserver.web.admin_unauthenticated_unused` (info, "has no effect"); `TestWarnWebAdmin` covers both, with the host addresses stubbed; docs and changelog say so |

- `1bbd090` test(daemon): `TestWholeDaemonStalledPeers` asks the new `/ws` client for `server_info`, not `get_nodes` (race flake, below)

### Guards

Run 1, detached worktree at HEAD `4fd853b` (includes A's round-2 commits `18f4acf`, `71a9959`; the tree was clean), before and after `4fd853b`:

- `exit ci 0`
- `exit race 2`. Two failures:
  - **B:** `internal/daemon` `TestWholeDaemonStalledPeers`, "a new /ws client's get_nodes did not return within 10s". It passes 3/3 alone under `-race`. The flood imports up to 120 test nodes of 256 KiB, so the `get_nodes` answer is about 30 MB, which the race build encodes slowly while every package's tests run at once. The check measured the encoder, not liveness. Fixed in `1bbd090`: it now calls `server_info`.
  - **A's path, not touched:** `bridgeapi` `TestStalledClientClosed`, `bounds_test.go:193: timed out waiting for a client that reads no answer closed by the send path`. It did not recur in 2 race runs of `./internal/daemon ./bridgeapi ./controllerapi ./protocol` at `1bbd090` (8/8 ok), nor in run 2.
- `exit test-386 0`
- `exit cover-check 0`
- `exit fuzz-smoke 0`
- `exit vuln 0`
- `exit licenses 0`
- `exit secrets 0`
- `exit release 0`

Run 2, detached worktree at HEAD `1bbd090` (after B's test-only change), before and after `1bbd090`:

- `exit ci 2`: only `bridgeapi` `TestWindowCodesAcrossReconnectAndRestart`, `window_test.go:108: error 200: the bridge half has a client; one bridge client at a time`. This is A's path and a rare reconnect race: `-count=20` of the test and a full `go test ./bridgeapi` pass right after. **For A / the coordinator:** the test reconnects before the half has let the old client go.
- `exit race 0`
- `exit test-386 0`
- `exit cover-check 0`

Not rerun at `1bbd090`: fuzz-smoke, vuln, licenses, secrets, release. `1bbd090` changes one test call and nothing they cover. Skipped: docker and addon-image (disk), compat-python (no `/ws` wire shape moved, as in round 2).
