# Phase 4, convergence run 2 — unit B (bridge half and wire)

Reviewer: Opus (brief `notes/briefs/2026-12-04-p4-r2-review.md`). Read only;
probes under `$HOME/.cache/server-p4r2/B/` (overlays and a probe module,
nothing in the worktree). IDs SR-P4-<theme>-280..309.

## Header

- **Baseline:** code `08072b3` (worktree HEAD `c32c8d6` adds notes only;
  `git diff 08072b3 HEAD -- . ':!notes'` is empty).
- **Delta read first** (`git diff fe322ae 08072b3` in the unit, 19 files,
  +782/−104): `protocol/serve.go` (new, 119), `protocol/conn.go` (+3),
  `bridgeapi/conn.go`, `commands.go`, `declare.go`, `hooks.go`, `kit.go`,
  `api.go` (doc lines only), and the tests `serve_test.go`,
  `bounds_test.go`, `declare_test.go`, `dupkeys_internal_test.go`,
  `fuzz_internal_test.go`, `result_internal_test.go`, `export_test.go`,
  `kit_internal_test.go`; `docs/protocol.md` lines the delta added in
  this unit (`:316-323`, `:417-420`, `:785-811`).
- **Files read whole (lines):** `bridgeapi/commands.go` 828, `kit.go` 589,
  `declare.go` 437, `conn.go` 213, `hooks.go` 206, `surface.go` 83,
  `doc.go` 23; `protocol/conn.go` 637, `serve.go` 119, `codec.go` 159,
  `envelope.go` 174, `doc.go` 22; `client/client.go` 324, `bridge.go` 241,
  `commands.go` 229 (skimmed: test client, unchanged since run 1); tests
  `protocol/serve_test.go` 128, `bridgeapi/result_internal_test.go` 196
  (in part), the delta hunks of the other tests.
- **Pinned sources read:** go-fabric v0.33.0 (module cache):
  `cluster/spec/specjson/specjson.go:1-124`, `internal/valuejson/encode.go:26-170`,
  `cluster/spec/json.go:340-380`, `node/reserve.go:472-600`,
  `node/window_codes.go:30-54`, `node/surface.go:286-309`,
  `device/device.go:795,1012-1052`, `contract/status.go:8-22`;
  coder/websocket v1.8.15 `conn.go:216-231` (Ping); matterjs-server
  `0bd06f22` `packages/ws-controller/src/server/WebSocketConnection.ts:127-136`,
  `:328-338`.
- **Probes run** (commands abbreviated; `PATH`, `GOTMPDIR`, `TMPDIR` as the
  brief):
  - P1 `go test -run TestQueuedRequestsWithinBudget -v ./bridgeapi/` → `16 set requests of 4 MiB waiting: heap 8 MiB above the baseline`, PASS.
  - P2 mutation (overlay `serve_mut.go`: `b.take` skipped) → `TestServeRequestBudget` FAIL; `TestQueuedRequestsWithinBudget` FAIL `heap 64 MiB above the baseline, want at most 24 MiB`.
  - P3 probe module `probe/park_test.go` (protocol.Conn + coder/websocket, Keepalive 100 ms, RequestBudget 1000, three 1 KiB frames whose calls block, the client reading): `connection closed by the server 401.232278ms after the start, while the client answered pings`; control (`RequestBudget: 1<<20`): `still open after 3 s (30 keepalive intervals)`.
  - P4 overlay `zz_park_probe_test.go` in `bridgeapi_test` (real `/bridge`, `HoldDeclarations`, three 600 KiB `set`s, Keepalive 100 ms): `budget 1 MiB: the bridge client was closed 388ms after its requests parked the reader`; `budget 64 MiB: still open after 2 s (20 keepalive intervals)`.
  - P5 overlay `zz_stuck_probe_test.go` (real `/bridge`, two 600 KiB `set`s held behind `HoldDeclarations`, then a `result`): `budget 1 MiB: a result behind two waiting 600 KiB sets answered after 2s: context deadline exceeded`; `budget 64 MiB: … answered after 1ms: error 8: result: correlation 12345 is not pending …`.
  - P6 mutation (overlay `commands_mut1.go`: the re-check `s.pending[id] != p` after the decode removed) → `go test ./bridgeapi/` `ok 35.160s` (green).
  - P7 overlay `zz_probe_internal_test.go` (two concurrent `result`s for one correlation, `decodeResult` seam lets both pass the first lookup): HEAD `accepted 1 of 2 … outcomes sent 1` PASS; with P6's mutation `accepted 2 of 2 … outcomes sent 2` FAIL.
  - P8 overlay `zz_budget_probe_test.go` (P1 with the pad inside `patch`): `heap 12 MiB above the baseline` (budget 8 MiB, frames 4 MiB) — within the test's bound; no finding.
  - P9 `encoding/json` name matching on go1.27.4 (probe module `jsoncase`): `"DEVICES"` and `"Key"` match, `"de_vices"`, `"de-vices"`, `"channeladdress"` and `"İ"` do not — `foldKey`'s rule (EqualFold) holds for the decoder in use.
  - P10 `CGO_ENABLED=1 go test -race -count=3 -run TestServe ./protocol/` ok; `-race -count=2 -run 'TestResult|TestPending|TestQueuedRequestsWithinBudget|TestDuplicateKeys|TestFoldKey|TestRetained' ./bridgeapi/` ok.
  - P11 `go test -fuzz '^FuzzFoldKey$' -fuzztime 20s ./bridgeapi/` PASS; `-fuzz '^FuzzDecodeDeclaration$' -fuzztime 30s` PASS (no new corpus; worktree clean).

## Findings

| ID | Sev. | `file:line` at `08072b3` | Claim |
| --- | --- | --- | --- |
| SR-P4-conc-280 | low | `protocol/serve.go:63`, `:98`; `bridgeapi/conn.go:38-42`; `hooks.go:160-189` | With the request budget full of waiting calls, a host's `result` is not read until one of them returns: the controller's command gets TIMEOUT though the host answered in time; `conn.go`'s "a result is never stuck behind a declare" no longer holds (it did with the 64 slots alone) |
| SR-P4-conc-281 | low | `protocol/serve.go:22-26`, `:54-63`; `protocol/conn.go:538-546`; `docs/protocol.md:316-320`; `protocol/transport.go:32-34` (unit S) | While the reader is parked (budget, slots), coder/websocket reads no pong, so the keepalive closes a peer that answers every ping after ~3 intervals (~90–120 s at the defaults): decision 54's "the reader stops reading (no close)" and the docs' "nothing is closed" are false for a park that long |
| SR-P4-test-282 | note | `bridgeapi/commands.go:685-691` | bound-84's fix re-checks under the lock that the event is still pending after the decode; removing the re-check keeps the package green, and two concurrent `result`s are then both accepted |
| SR-P4-doc-283 | note | `docs/protocol.md:805-808`; `bridgeapi/hooks.go:29-33` | "the host's `error` with a `status` (0–255) is answered with that status": status 0 is answered FAILURE (go-fabric `contract/status.go:21-22` at v0.33.0) |

Counts: 0 high, 0 medium, 2 low, 2 note.

## Details

### SR-P4-conc-280 — low — a result stuck behind the request budget

- **Where:** `protocol/serve.go:63` (`!b.take(ctx, len(data))` blocks the
  reader), `:98` (`b.held == 0 || b.held+n <= b.limit`: no headroom for a
  small frame); `bridgeapi/conn.go:38-42` (the comment, rewritten in the
  delta, still says "so a result is never stuck behind a declare");
  `hooks.go:160-189` (the deadline turns into `errTimeout` → TIMEOUT,
  `asStatus` `:69-70`).
- **Claim:** run 1's budget (decision 54) parks the reader while the
  calls in flight hold the budget. On `/bridge` the calls that wait are
  `declare`, `remove`, `forget` (`declMu.Lock`), `set` and `host`
  (`declMu.RLock`) — so two near-16 MiB `declare`s (the second waiting on
  the first; 32 MiB, `held+n > limit` for any further frame) hold every
  frame behind them, the host's `result` included. A `command` or `write`
  event waiting on that result (`ResultTimeout` 5 s) answers the
  controller TIMEOUT and the host's late result is refused "not pending".
  Before run 1 only the 64 slots parked the reader, which two declares
  never filled; the delta made the stall reachable with two frames.
- **Reference:** matterjs-server never parks its reader (`ws.on("message")`,
  `WebSocketConnection.ts:134-136` at `0bd06f22`); the budget is this
  server's own (`docs/protocol.md:417-420`).
- **Measured:** P5 — a `result` behind two waiting 600 KiB `set`s with a
  1 MiB budget: no answer in 2 s (`context deadline exceeded`); with a
  64 MiB budget answered in 1 ms. P2 shows the budget is what parks.
- **Inferred:** at the defaults it needs ≥32 MiB of waiting frames, i.e.
  two near-limit frames at once while the first runs ≥ the result
  deadline; run 1 measured 4.66 s to decode one 15 MiB response
  (SR-P4-bound-84), so a 16 MiB declare under `declMu` is in that range.
  Not measured at the defaults (Not settled 1). The host harms only its
  own devices' answers (its own frames fill its own budget): low.
- **Proposed fix:** keep a reserve for small frames — e.g. a frame of at
  most a few KiB (a `result`, `server_info`, `pairing_codes`) is admitted
  beyond the budget, bounded by the slots (64 × the reserve size) — and
  correct `conn.go:38-42` to state the rule. Red test: P5 as a
  `bridgeapi` test (budget 1 MiB, `HoldDeclarations`, two padded `set`s,
  a `result` answered within 1 s).

### SR-P4-conc-281 — low — a parked reader reads no pong; the keepalive closes the connection

- **Where:** `protocol/serve.go:22-26` ("backpressure on the client,
  nothing is closed"), `:54-63` (no `read` while waiting on the slots or
  the budget); `protocol/conn.go:538-546` (`unanswered >=
  MaxUnansweredPings` terminates; reset only by `Received` and a pong);
  `docs/protocol.md:316-320` ("backpressure; nothing is closed");
  `protocol/transport.go:32-34` (unit S: "coder/websocket reads the pong
  on the connection's reader, which the controller and bridge halves run
  for the connection's whole life").
- **Claim:** coder/websocket processes a pong only inside a `Read`
  (`conn.go:216-220` at v1.8.15: "Ping must be called concurrently with
  Reader as it does not read from the connection but instead waits for a
  Reader call to read the pong"). While `Serve` waits in `b.take` or on
  the slots, no `Read` runs: each keepalive tick counts an unanswered ping
  and the fourth terminates the connection (`fabricserver.ws.terminate`,
  `ws.closed_overflow`), although the peer answered every ping. Decision
  54 states "over budget the reader stops reading (no close)".
- **Reference:** matterjs-server marks the peer alive on `ws.on("pong")`
  independently of message handling (`WebSocketConnection.ts:134-136`,
  `#onKeepalive` `:328-338` at `0bd06f22`), so its keepalive never closes
  a peer that pongs.
- **Measured:** P3 (Conn level): closed 401 ms after the start at a
  100 ms keepalive; control with a large budget open after 30 intervals.
  P4 (real `/bridge`): closed after 388 ms with a 1 MiB budget, open
  after 20 intervals with 64 MiB.
- **Inferred:** at the 30 s default a park of ~90–120 s closes the
  connection. On `/bridge` that needs waiting calls holding ≥32 MiB (or 64
  calls) for that long; on `/ws` (unit C's half, the trusted client) 64
  slow calls. The peer reconnects (pending events answered as gone); no
  data loss. Low.
- **Proposed fix:** treat a parked reader as the queued mode treats a
  backlog — `Serve` marks the connection parked while it waits
  (`Conn.parked`), and `onKeepalive` resets the count while parked, as it
  does while queued (`conn.go:538-539`); correct `transport.go:32-34`
  (unit S) and keep `docs/protocol.md:320`'s "nothing is closed" true.
  Red test: P3 as `protocol.TestServeParkedReaderKeepsConnection` (real
  WebSocket pair, Keepalive 100 ms, RequestBudget 1000, three blocking
  frames, the connection open after 2 s).

### SR-P4-test-282 — note — bound-84's re-check has no red test

- **Where:** `bridgeapi/commands.go:685-691` (`if s.pending[id] != p {
  … return nil, notPending() }` after `decodeResult`).
- **Claim:** bound-84 moved the decode out of `s.mu`; the event may be
  answered by a concurrent result or the deadline meanwhile, which the
  re-check catches. `TestResultDecodedOutsideTheLock` guards the lock
  (`TryLock`) and the single decode, not the re-check.
- **Measured:** P6 — re-check removed: `go test ./bridgeapi/` green. P7 —
  two concurrent results for one correlation: HEAD accepts one; mutated
  accepts both and sends two outcomes.
- **Inferred:** with the re-check gone the second `result` answers `{}`
  instead of "not pending" and its outcome sits unread in `p.done`
  (buffer 1); the controller still gets the first. No hang (the buffer
  takes it once `await` read the first). A guard gap of a run-1 fix, so a
  note.
- **Proposed fix:** commit P7 as `TestResultAnsweredOnce` (the seam
  `decodeResult` holds both results past the first lookup; exactly one
  `nil` answer, one outcome).

### SR-P4-doc-283 — note — status 0 is not "answered with that status"

- **Where:** `docs/protocol.md:805-808` (rewritten by run 1's doc-86 fix);
  `bridgeapi/hooks.go:29-33`.
- **Claim:** `cmdResult` accepts `error.status` 0 (`commands.go:651-656`
  checks 0–255) and `asStatus` (`hooks.go:71-75`) hands go-fabric
  `contract.StatusError{Status: 0}`; go-fabric answers that FAILURE ("A
  StatusError with status 0 (Success) answers FAILURE: an error never
  answers Success", `contract/status.go:21-22` at v0.33.0). The docs say
  every status 0–255 is answered as given.
- **Measured:** none (the controller-side status was not probed).
  **Inferred:** from the go-fabric contract line.
- **Proposed fix:** `docs/protocol.md:806`: "a `status` of 1–255 is
  answered with that status …; status 0 is FAILURE (an error never
  answers SUCCESS)", the same in `hooks.go:29-33`. No guard needed beyond
  the review (or a `TestResultStatusZeroIsFailure` through the harness
  controller, if wanted).

## Run-1 fixes and their red tests

| Row | Fix in this unit | Red test if reverted | Checked |
| --- | --- | --- | --- |
| SR-P4-bound-83 (decision 54) | `protocol.Conn.Serve` budget; `bridgeapi/conn.go` on it | `protocol.TestServeRequestBudget`; `bridgeapi.TestQueuedRequestsWithinBudget` | P2: both red with the take skipped |
| SR-P4-doc-198 | `docs/protocol.md:316-323` "about 64 MiB" | — (docs) | P1/P8 measured within the test's bound; see conc-281 for "nothing is closed" |
| SR-P4-brdg-80 | `kit.responseDecoder`, a value per attempt | `TestResultResponseFreshPerAttempt` | read (asserts DaysMask/StartHour nil after a refused first answer); pre-merge bite table |
| SR-P4-brdg-81 | absent / null / `{}` alike | `TestResultAbsentResponse` (every handled command, with a non-empty-table guard) | read |
| SR-P4-data-82, -data-196 | `foldKey` in `uniqueKeys` | `TestDuplicateKeysRefused` (case-variant rows), `TestFoldKeyAgreesWithEqualFold`, `FuzzFoldKey`, `FuzzDecodeDeclaration`'s `foldedTwice` property | P9 (EqualFold is the decoder's rule on go1.27.4), P11 fuzz green |
| SR-P4-bound-84 | decode outside `s.mu`, one decode | `TestResultDecodedOutsideTheLock` (lock, one decode) | the re-check part has none: **SR-P4-test-282** |
| SR-P4-test-87 | `aggregatorRetained` / `aggregatorForget` seams | `TestRetainedForgetFailures` (both faults, UnknownError, retry removes `b`) | read |
| SR-P4-adpt-85 | `internal/arch` names every `cluster/spec` symbol | the arch exception list | every `spec.*` symbol `bridgeapi` uses (11) is named there (`arch_test.go:102-120`) |
| SR-P4-doc-86 | `docs/protocol.md:805-811` | — | holds except status 0: **SR-P4-doc-283** |
| SR-P4-doc-06 | `bridgeapi/api.go:242-246` | — | matches `refuse` (no holder in the frame) |

## Clean

- `protocol/serve.go` apart from conc-280/281: the slot and budget are
  released in order (`give`, then the slot; `ready` idempotent through
  `sync.Once`), a frame larger than the budget runs alone, cancellation
  through `c.done` ends the reader and every call (`TestServeEndsWithTheSendPath`),
  no leak of a slot on the break paths (the loop ends). Race runs P10 clean.
- `protocol/conn.go` (+3 lines, the option), `codec.go`, `envelope.go`,
  `doc.go`: clean.
- `bridgeapi/commands.go` `cmdResult` after bound-84: no lost wake-up
  (`p.done` buffered 1; the deadline path reads the outcome when the
  result won, `hooks.go:179-186`); `forgetRetained` against
  `node.Aggregator.Retained`/`Forget` (v0.33.0 `reserve.go:472-560`): the
  half never adds parts (`AddPart` unused), so the part-key ordering rule
  cannot bite; named keys (withheld included) skipped.
- `windowCodes` against `node.Node.WindowCodes` (`window_codes.go:30-54`):
  generation and kind compared as go-fabric documents.
- `kit.go` (`responseDecoder`, `decodeResponse`, `decodeAttribute`,
  `wireFields`, `attributeValue`): specjson's struct members are matched
  with `strings.EqualFold` or the decimal id (`valuejson/encode.go:160-170`,
  `spec/json.go:373-380`); two keys naming one member are refused there
  ("Unexpected field name"), so no silent last-wins below `uniqueKeys`.
  Patches resolve members by `strings.ToLower` (`kit.go:212-215`) but
  refuse an attribute given twice by id (`:243-245`), so the İ/ToLower
  divergence from `foldKey` cannot double a member.
- `declare.go`: `foldKey` and `uniqueKeys` (the walk stays linear;
  `strings.ToUpper` returns an upper-case ASCII key without copying).
- `hooks.go`, `surface.go`, `doc.go`, `bridgeapi/api.go`'s delta lines.
- `client/`: unchanged since run 1; clean.

## Not settled

1. conc-280 at the defaults: how long a 16 MiB `declare` holds `declMu`
   with the current tree (run 1 measured 4.66 s for a 15 MiB response
   decode, not a declaration); if ≥5 s, two such frames make a host's
   answered command time out without any test knob. Not probed (two
   16 MiB documents of valid devices exceed `MaxDeclaredDevices`-sized
   fixtures here).
2. conc-281 on `/ws` (unit C's half): whether Home Assistant ever keeps
   64 calls in flight for ~90 s (slow `device_command`s to unreachable
   devices); not probed — the mechanism is the same `Serve`.
3. The memory bound "about 64 MiB" (`docs/protocol.md:321-323`): P1/P8
   stayed within budget + one frame at an 8 MiB budget; not measured at
   the 32 MiB default with 16 MiB frames (disk/time), so the factor for
   decoded copies at full size is inferred, not measured.
