# Phase 2, unit X3 — life cycle and flows

- **Unit:** X3 (life cycle and flows), IDs 80–119, Opus.
- **Baseline:** origin/main `4c76397` (#92); scratch tree at `review/p2`
  `849acc9` (= `4c76397` plus notes; no code difference, `git diff --stat
  4c76397 HEAD -- . ':!notes'` empty).
- **Scratch tree:** the reviewer's scratch tree (detached
  worktree, nothing committed). Red tests and probes:
  - `controllerapi/p2_x3_life_test.go` — #75 (a), the unfiltered-read probe
  - `controllerapi/p2_x3_leak_test.go` — `/ws` goroutine life cycle
  - `bridgeapi/p2_x3_flake_test.go` — the `TestBridgeEndToEnd` flake (c)
  - `bridgeapi/p2_x3_leak_test.go` — `/bridge` goroutine life cycle
  - `bridgeapi/p2_x3_bound_test.go` — answers to a non-reading client
  - `internal/daemon/p2_x3_window_test.go` — the lift's Q1 (b)
  - `internal/daemon/p2_x3_stall_test.go` — conc-80 on a whole daemon (d)
- **Flows and attacks run:** commission → restart → load failure →
  `remove_node` (`fabrictest.FailNodeLoad`); commission → host `set` →
  `attribute_updated` before and after priming; the pages' fresh window
  over each node's own (default and registry node, both orders, after a
  `discover`) → `commission_with_code`; `Run` with both halves on a token
  TCP listener, a `/ws` client and a `/bridge` client that stop reading,
  `node_added` flood, `start_listening` flood, new clients, `/health`,
  `/metrics`, the stop; 50 `/ws` clients (close and dropped socket
  mid-subscription), 30 `/bridge` rounds (refused second client, dropped
  socket mid-request) with goroutine counts; `TestBridgeEndToEnd` 30× on
  `GOARCH=386`, 20× on 386 under 2×nproc CPU burners, 30× on 386 `-cpu 1`
  under burners.

## Findings

| ID | Sev. | `file:line` at `4c76397` | Claim | Red test |
| --- | --- | --- | --- | --- |
| SR-P2-err-80 | low | `controllerapi/cmd_node.go:36`, `:85-94` | #75's rest: a node that failed to load (kept by the registry, `client.ErrLoadFailed`) cannot be removed through `/ws`: `remove_node` answers NodeNotExists and the node and its rows stay for good | `controllerapi/p2_x3_life_test.go` `TestP2X3RemoveLoadFailedNode` |
| SR-P2-test-81 | low | `bridgeapi/harness_test.go:138-155`; `bridgeapi/inprocess_test.go:165-173`; (by design) `controllerapi/cache.go:432`, `:450` | The `TestBridgeEndToEnd` flake: the bridge harness does not wait for the controller half's entry of the node to be primed (#78's `waitPrimed` covers only `controllerapi`'s harness); a host `set` reported before the first Connected is never sent as `attribute_updated` | `bridgeapi/p2_x3_flake_test.go` `TestP2X3SetBeforePrimedIsLost` |
| SR-P2-adpt-82 | low (upstream candidate) | here: `controllerapi/cmd_commission.go:153` (passes through); go-fabric v0.32.0: `node/commissioning.go:197-200`, `client/discovery/scanner.go:721-723`, `:889-893` | The lift's Q1: a fresh window the pages open over a node's own keeps the commissionable instance name and changes only the discriminator; a controller that has seen the instance before (any earlier discovery or commissioning) never finds the new discriminator — on the default node as on a registry node | `internal/daemon/p2_x3_window_test.go` `TestP2X3FreshWindowOnEachNode` |
| SR-P2-bound-83 | low (unit X2) | `protocol/conn.go:259-265`, `:25`; `bridgeapi/conn.go:61`, `:200-208`; same path `controllerapi/conn.go:107` | Answers bypass the outbox and its cap (`SendReliable`): a client that keeps sending requests and reads none of the answers grows the half's in-flight bytes without a bound until the 5-minute watchdog; its own messages reset the keepalive | `bridgeapi/p2_x3_bound_test.go` `TestP2X3StalledBridgeClientAnswersBounded` |

Counts: 0 high, 0 medium, 4 low, 0 note.

## Details

### SR-P2-err-80 — `remove_node` cannot drop a load-failed node (#75, carried item a)

- **Severity:** low. An operator (Home Assistant) cannot remove a node
  whose stored record no longer loads; its rows, its node id and its
  peer stay in the controller's database across every restart. No
  security effect; a broken node is invisible and unremovable on `/ws`.
- **Flow:** commission the site's light through `commission_with_code`;
  stop the half and the controller; `fabrictest.FailNodeLoad(t, cfg, id)`
  (go-fabric v0.31.0, `fabrictest/fail_node_load.go:42`); start again on
  the same DB and storage. The registry keeps the node (`GetByAddress`
  finds it, `LoadError()` wraps `client.ErrLoadFailed`), `get_nodes`
  hides it (owner decision 2026-11-27, as decided). `remove_node` with its
  node id: `Server.node` refuses any node that is not commissioned
  (`cmd_node.go:36`), so `cmdRemoveNode` (`:85-94`) never reaches the
  registry.
- **Measured:** `go test ./controllerapi -run TestP2X3RemoveLoadFailedNode -count=1`
  → `p2_x3_life_test.go:147: remove_node of the load-failed node 6113277417900106278 answers NodeNotExists: an operator cannot drop it through /ws (#75)`
  and `:152: the load-failed node peer1 is still in the registry after remove_node`.
- **Disposition (decision 11):** the owner's decision on #75 of
  2026-11-27 put `remove_node` → `Registry.Forget` on hold until a test
  path exists; go-fabric v0.31.0's `FailNodeLoad` is that path and this
  test drives it with the facade and fabrictest only. Recommendation:
  fold it into the phase-2 fix wave (a few lines, a red test in hand), or
  keep #75 open with the test attached if the owner wants it outside the
  waves.
- **Proposed fix:** `cmdRemoveNode` looks the node up by address itself;
  for a node with `errors.Is(n.LoadError(), client.ErrLoadFailed)` it
  calls `Registry().Forget(ctx, n)` (go-fabric
  `controller/client/registry.go:508-514`: "a node that failed to load,
  which no fabric operation touches") instead of `Decommission`, else as
  today; `node_removed` is not sent (the node was never listed). A
  `docs/protocol.md` line if matterjs-server answers differently for a
  node it could not load (not read here — a fact note is owed, see Not
  settled). Close #75 with it.

### SR-P2-test-81 — the `TestBridgeEndToEnd` flake (carried item c)

- **Severity:** low (a test defect, no server change; a red required
  check on `test (386)` costs a coordinator round).
- **Cause:** the controller half sends a node's attribute changes as
  `attribute_updated` only once its entry is primed — latched on the
  first refresh that sees the node Connected (`cache.go:432`; a change
  before it is folded into the `node_updated` the latch sends, `:450`),
  matterjs-server's change bus (cited at `cache.go:38-45`). The
  `controllerapi` harness waits for that after every commissioning
  (`waitPrimed`, the fix of #78, same symptom "no attribute_updated
  event"); the `bridgeapi` harness's `controller()`
  (`harness_test.go:138-155`) returns as soon as `commission_with_code`
  answers. `TestBridgeEndToEnd` then reads, writes and commands for about
  2 s (the `result_timeout` step holds 2 s) and expects the first
  controller-side `attribute_updated` after the host's `set`
  (`inprocess_test.go:165-173`). When the server's first subscription to
  the bridge node is not Connected by then, the set is primed into the
  node's entry silently and the event never comes: the 30 s wait fails
  (`--- FAIL: TestBridgeEndToEnd (32.30s)` in run 47092117685: 2.3 s of
  steps, then the 30 s timeout — the event was lost, not late).
- **Measured:** the mechanism — `go test ./bridgeapi -run TestP2X3SetBeforePrimedIsLost -count=10`
  fails 6 of 10: `p2_x3_flake_test.go:48: no attribute_updated for 2/144/8 within 5 s of the host's set (the node was not primed yet)`.
  The probe `TestP2X3PrimedLatency` (same file, logs only) shows the
  usual priming at about 10 ms after the commissioning answers and the
  first `attribute_updated` about 320 ms later.
- **Inferred:** the trigger on the runner — why priming took longer than
  about 2 s there — is not reproduced: 30× on 386, 20× on 386 under
  2×nproc CPU burners and 30× on 386 with `-cpu 1` under burners all
  passed, and the CI log has no server lines (the harness discards
  them). The mechanism holds for any delay of the first subscription.
- **Proposed fix:** the bridge harness waits for the primed entry after
  commissioning, as `controllerapi`'s `waitPrimed` does. `Primed` is in
  `controllerapi/export_test.go` and not visible to `bridgeapi`'s tests:
  either a small test-only hook both harnesses can reach, or a wire-only
  wait (poll `get_node` until available, then a probe `set` on a scratch
  attribute until its `attribute_updated` arrives) before the first
  assertion that needs `attribute_updated`. Keep
  `TestP2X3SetBeforePrimedIsLost` as a probe only (it shows a by-design
  drop, it is not a guard).

### SR-P2-adpt-82 — a fresh window's code after the node's own was seen (the lift's Q1, carried item b)

- **Severity:** low (upstream candidate). User-visible: an operator who
  opens a fresh window on the pages (go-fabric-ui `Options.ReplaceOwnWindow`,
  `internal/daemon/web.go:61`) and pairs its QR code through this
  server's controller — Home Assistant does — times out whenever the
  controller saw the node's own window before (a `discover`, or any
  earlier commissioning, which browses `_matterc._udp`). Workaround:
  close the fresh window and pair on the configured codes (what
  `TestTwoNodes` does), or a general `discover` first (measured, not
  explained).
- **Verdict on Q1:** not a server bug and not specific to registry nodes
  or to discriminator 2048. The server passes the code to go-fabric
  (`cmd_commission.go:153`). In go-fabric v0.32.0 the window path reuses
  the node's commissionable advertisement and swaps the discriminator
  (`node/commissioning.go:197-200`, `h.advertisement()` then
  `adv.Discriminator = basic.discriminator`), so the instance name stays
  (log: `instance=31BE36CB652D0E6C discriminator=3840`, then the same
  instance with `discriminator=1589`); the controller's scanner does not
  rebuild a device it has cached (`client/discovery/scanner.go:721-723`,
  `if s.cache.has(lower) { return }`) and refreshes only addresses and
  the host name (`:889-893`), so the cached device keeps the discriminator
  of its first TXT and a `ByLongDiscriminator` search never matches it.
  fabrictest's site answers queries from the advertiser's current records
  (`fabrictest/mdns.go:83-121`), so the site is not the cause.
- **Measured:** `go test ./internal/daemon -run TestP2X3FreshWindowOnEachNode -count=1`:
  `default-second` → `second: commission_with_code on the page's fresh window (…) after 30.001s: context deadline exceeded`;
  `second-default` → the same for `default` (the node paired second
  fails, whichever it is); `discover-first` (one node, a `discover` before
  the window) → `default: … after 30.001s: context deadline exceeded`.
  The first-paired node succeeds in both orders. With
  `P2X3_SECOND_DISCOVER=1` (a `discover` after the window opened) the
  `discover-first` case passes 3/3 in about 6.5 s; that `discover` still
  lists the instance with the old discriminator.
- **Inferred:** on a real network the device's announcement with the
  cache-flush bit updates the name's records, but the scanner's cached
  device is not rebuilt (`scanner.go:721`), so the same timeout until the
  instance expires (TTL 120 s, `fabrictest/mdns.go:27` mirrors the
  responder's) — not measured. Which side owns it (a new instance name per
  window on the node, or a cached device that follows its TXT in the
  scanner, matter.js `CommissionableMdnsScanner.ts:525-531` as go-fabric
  cites it) is go-fabric's call.
- **Proposed fix:** a go-fabric issue (this repository's follow-up
  references it): the steps of `TestP2X3FreshWindowOnEachNode/discover-first`
  as the reproduction, the three go-fabric lines above, the question which
  side changes. Here: nothing until the lift that carries it;
  `docs/operations.md` could tell the workaround meanwhile.

### SR-P2-bound-83 — answers unbounded for a client that does not read (unit X2's area)

- **Severity:** low. A `/bridge` client (untrusted, decision 8; it needs
  the token where one is set) or a `/ws` client keeps sending requests
  and reads nothing: every answer goes through `Conn.SendReliable`
  (`protocol/conn.go:259-265`), which hands it to the in-flight list with
  no cap, past the outbox and its cap (those bound events only). The
  keepalive cannot end the peer, since each of its messages resets the
  count (`bridgeapi/conn.go:61` → `Conn.Received`, `protocol/conn.go:250`);
  only the watchdog does, after 5 minutes without write progress
  (`protocol/conn.go:25`). Memory grows at the rate the half answers —
  about 10 MB/s with 100 declared devices and `start_listening` (each
  answer the whole dump, `bridgeapi/conn.go:200-208`) — so up to several
  GB before the watchdog; the process holds the controller too.
- **Reference:** matterjs-server does the same on `/ws`
  (`packages/ws-controller/src/server/WebSocketConnection.ts:155-158`
  `sendReliable` → `#directSend`, watchdog `:68` five minutes, at
  `0bd06f22`); `/bridge` is this server's own protocol, so nothing ties
  it there.
- **Measured:** `go test ./bridgeapi -run TestP2X3StalledBridgeClientAnswersBounded -count=3`
  → `p2_x3_bound_test.go:75: the half holds 92 MiB more after 10 s for one client that reads nothing …`
  (91–92 MiB, 3/3). On the whole daemon
  (`internal/daemon/p2_x3_stall_test.go`, logged, not asserted):
  `fabricserver.bridge.ws.queued_bytes` 16 MB at t+1 s, 84 MB at t+8 s,
  heap in use 54 → 174 MiB.
- **Proposed fix:** bound a connection's answers: while the in-flight
  bytes exceed the ceiling (`HighWaterCeiling`, 50 MiB), the read loop
  stops taking requests (the semaphore of `bconn.run`, `:62-65`, waits on
  the send path too), or the connection is terminated past it like a
  pinned overflow; at least on `/bridge`; on `/ws` a recorded difference
  from matterjs-server if taken there too.

## Held

- **conc-80 on a whole daemon (carried item d):**
  `internal/daemon/p2_x3_stall_test.go` `TestP2X3WholeDaemonStalledPeers`
  — `Run` with both halves on a token TCP listener; a `/ws` client that
  listens and stops reading, flooded with `node_added` of 256 KiB test
  nodes until `fabricserver.ws.backpressure` (queued, 1 MiB in flight);
  a `/bridge` client that stops reading and floods `start_listening`
  (`fabricserver.ws.backpressure conn=bridge1`). A new `/ws` client's
  `get_nodes`, a second `/bridge` client's refusal, `GET /health` and
  `GET /metrics` each answered within 10 s; `Run` returned 5.2–6.1 s after
  its context ended with both peers still stalled (conc-190's budget),
  exit nil. 4 runs, all green. The fix holds end to end.
- **Goroutine leaks:** `controllerapi/p2_x3_leak_test.go`
  `TestP2X3NoGoroutineLeakPerClient` — 50 rounds of a client that
  listens, reads, subscribes and closes, plus one that drops its socket
  right after `subscribe`: 30 goroutines before, 34 after.
  `bridgeapi/p2_x3_leak_test.go` `TestP2X3BridgeNoGoroutineLeak` — 30
  rounds of a client, a refused second client, a client dropping its
  socket mid-request: 21 before, 24 after.
- **Unfiltered read and the cache (parity):**
  `controllerapi/p2_x3_life_test.go`
  `TestP2X3ProbeUnfilteredReadLeavesTheCache` (logs) — with
  `--disable-auto-subscription` a default `read_attribute`
  (`fabric_filtered` false) answers the new value but leaves the image
  and `get_node` at the old one (go-fabric
  `controller/client/structure.go:368`, matter.js `#mutateAttribute`);
  matterjs-server reads unfiltered by default too
  (`ControllerCommandHandler.ts:1278-1292` at `0bd06f22`). Parity, no
  finding.
- **Existing life-cycle guards re-run green at the baseline:**
  `TestSealedControllerDatabase`, `TestSealedNodeStore`,
  `TestResealNeverSealed` (rotation at start), `TestTeardownBudget`,
  `TestShutdownHalvesBounded`, `TestCreateRollbackThatCannotStop`,
  `TestDeleteResetFailed` (registry failure mid-way),
  `TestPairingCodesFollowTheOpenWindow` (decision 30). Sealing and
  rotation (`internal/daemon/sealkey.go:144-225`) read; no new attack.

## Not settled

- **The flake's trigger on the runner** (SR-P2-test-81): why the first
  subscription was not Connected 2 s after the commissioning on `test
  (386)`; not reproduced locally under load, and the CI run has no server
  log. The fix does not depend on it.
- **Q1's side and recovery** (SR-P2-adpt-82): why a general `discover`
  after the window opened makes the pairing work although it still lists
  the old discriminator; whether a real network recovers after the
  120 s TTL. Both are go-fabric's to answer.
- **#75 against matterjs-server** (SR-P2-err-80): what matterjs-server
  answers for `remove_node` of a node it could not load was not read; a
  fact note is owed before a `docs/protocol.md` line.
- **Not run in this unit:** the camera session's end beyond the existing
  tests, decision 30's codes across a `/bridge` reconnect and a daemon
  restart, the cache under sustained subscription report load, and a
  `-race` run of the new tests (no CGO run on this disk budget).
