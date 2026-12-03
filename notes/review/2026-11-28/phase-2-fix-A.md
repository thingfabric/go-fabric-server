# Phase 2 fix wave, implementer A (the wire half)

- **Model:** Opus, no sub-agents. Branch `review/p2`, worktree
  `go-fabric-server-review`; commits local only.
- **Baseline:** `026c9b7` (brief); B committed beside on disjoint paths.
- **Paths touched:** `protocol/clip.go`, `clip_test.go`, `conn.go`,
  `conn_test.go`; `bridgeapi/`; `client/bridge.go`;
  `controllerapi/dispatch.go`, `dispatch_test.go`, `hostiledata_test.go`.
- **Red tests adopted:** every `bridgeapi/p2_*` of x2, x3, v and
  `controllerapi/p2_x2_data_test.go`; each ran red at the baseline (output
  in the commits), then folded under a descriptive name; no `p2_` file is
  left.

## Rows

| Row | Status | Commit | Red test → folded name | Guard |
| --- | --- | --- | --- | --- |
| SR-P2-bound-43 (decision 32) | fixed | `91348c7` | `TestP2X2UniqueKeysQuadratic` (1 472x) → `TestUniqueKeysLinear`; `TestP2X2DecodeRequestDepth` → `TestNestingCapped`; `TestP2X2DeclareDeepDocumentOverTheWire` (1 488x) → `TestDeclareDeepDocumentRefused`; the verifier's `TestP2VUniqueKeysPeak` (probe) dropped, covered by `TestUniqueKeysLinear` | `FuzzDecodeDeclaration` and `FuzzDecodePatch` (in `make fuzz-smoke`) now assert nothing nested deeper than `MaxNesting` is accepted, a deep seed each; `TestUniqueKeysLinear` (same cost per byte at 2 and 32 levels, within 3x) |
| SR-P2-bound-42 | fixed, both halves | `fc1fa3d` | `TestP2X2BridgeErrorLogAmplifies` (8 388 743-byte line) → `bridgeapi` `TestRefusedRequestLogBounded` (2 151 bytes now); `/ws` twin `controllerapi` `TestRefusedRequestLogBounded` (red against the old `dispatch.go`: 8 388 735 bytes) | the two tests, `protocol.TestClip` |
| SR-P2-bound-83 (decision 33) | fixed, both halves (shared `protocol.Conn`) | `6ab1091` | `TestP2X3StalledBridgeClientAnswersBounded` (91 MiB after 10 s) → `TestStalledClientClosed` (red against the old `conn.go`: not closed in 20 s) | `TestConnClosesOnReplyOverflow`, `TestConnReplyCeilingRatchets`, `TestStalledClientClosed` |
| SR-P2-bound-140 | fixed | `2962bdd` | the verifier's probe `TestP2VRefusedClientsHeld` (logs only) → `TestRefusalsInProgressCapped` | the same test |
| SR-P2-test-81 | fixed | `c2ca07e` | `TestP2X3SetBeforePrimedIsLost` (6 of 10 runs lost the set) → `TestSetRightAfterCommissioning` (10 of 10 pass); `TestP2X3PrimedLatency` (probe) dropped | the same test, and every bridge test through `env.controller` |
| SR-P2-doc-141 | fixed (code comment); docs text below | `f52ad29` | `TestP2VWindowCodesAcrossReconnectAndRestart` → `TestWindowCodesAcrossReconnectAndRestart` (held parts asserted, generation not compared across the restart) | the same test |
| SR-P2-brdg-40, -bound-41 (decision 35) | not fixed here by decision: go-fabric facade gap, issue drafted below | `f52ad29` | `TestP2X2DeclareForgetsAcrossRestart`, `TestP2X2RemoveCyclesHoldNumbers` → `TestDeclareForgetsAcrossRestart`, `TestRemoveCyclesHoldNumbers`, **skipped** naming the go-fabric issue; unskip at the lift | — |
| held guards | kept | `f52ad29` | `TestP2X2DeclaredStringsReachController` → `TestDeclaredStringsReachControllerCapped`; `TestP2X3BridgeNoGoroutineLeak` → `TestNoGoroutineLeakPerClient` (now retries a round's first dial while the half lets the previous client go: the refusal cap changed the timing of its old wait loop); `TestP2X2HostileLabelReachesWsAsValidJSON`, `TestP2X2RefusedCodeNotEchoed` → `TestHostileLabelReachesWsAsValidJSON`, `TestRefusedCodeNotEchoed` | themselves |

### Notes per row

- **bound-43.** `uniqueKeys` walks with an explicit stack (one frame per
  open object or array: member set, member or index being read) and builds
  a path only for a refusal, member names in it cut to 64 bytes
  (`protocol.Clip`). `MaxNesting = 32`, the outer object level 1, refused
  before any decoder walks the document: `<path>: nested deeper than 32
  levels`, `InvalidArguments`. The deepest declaration member (devices, a
  device, clusters, a cluster, initial, the attribute, then the value's
  lists and structs) sits well inside it.
- **bound-83, sizing.** `ConnOptions.ReplyCeiling`, default
  `DefaultReplyCeiling` 16 MiB, ratcheting to twice the largest reply sent;
  a single reply always goes; only replies count (events stay bounded by
  the outbox). Why it never hits Home Assistant: a client that reads its
  answers holds about one reply in flight (bytes handed to the socket and
  not yet written; on loopback a multi-MiB frame is written in
  milliseconds); its largest reply is the `start_listening` / `get_nodes`
  dump, and the ratchet keeps that dump plus as much again behind it inside
  the bound whatever the install's size; small answers are KiB, so 16 MiB
  is thousands of them unread. Inferred, not measured on a live Home
  Assistant: the dump size of a large install. Overflow: `terminateLocked`
  logs `fabricserver.ws.terminate` with `reason="more than N bytes of
  replies waiting for the peer to read"` and counts `ws.closed_overflow`.
- **bound-42.** `protocol.LoggedInputBytes` 256; the command, message id
  and details of `fabricserver.bridge.error`, `fabricserver.ws.error` and
  both `*.request` debug lines are cut at a rune boundary with the
  original length. The error texts sent back to the client are unchanged
  (the client's own input, now under bound-83's ceiling; `/ws` answers
  stay as matterjs-server words them).
- **bound-140.** `MaxRefusing = 4` slots taken before the upgrade while a
  client holds the half; beyond, 503 `the bridge half has a client; one
  bridge client at a time`, logged `fabricserver.bridge.refused` (Warn) at
  most once per 10 s with `not_logged`. A client that takes the half
  between the check and `admit` is still refused by frame without a slot
  (a race window, not a loop).
- **test-81.** `env.waitPrimed` polls `get_node` (which refreshes the
  entry) while go-fabric's `controller.Nodes()` report every node
  `client.Connected`, before and after the call; no new seam in
  `controllerapi` (its `Primed` is test-only and not reachable here).

## Issue drafts

### go-fabric: `node: list (and forget) a bridge node's stored endpoint reservations`

**Why.** A host that serves a declarative bridge (go-fabric-server's
`/bridge`: "the document is the whole topology") must forget every key the
document no longer names. After a host restart it knows only the keys of
this run, so a key left out across the restart keeps its stored number for
good, and keys a client cycled through add/remove keep one reservation each,
which survive restarts and cannot be enumerated: the node then hands out
fresh numbers until the 16-bit range wraps (`endpoint/identity.go:80-97`:
not reissued until the wrap, held numbers skipped). The host cannot fix it
without a second key list beside the node's store, which would drift from
it (decision 35 of go-fabric-server's review).

**Verified sources (go-fabric `v0.32.0`).**
- `node/reserve.go:35` (`endpointReservedKeyRoot`, the settings rows),
  `:84-90` `reserveUnder`, `:93-104` `release` sets each row to `""`
  instead of deleting it (the store keeps one row per key ever reserved).
- `node/reserve.go:476` `Aggregator.Forget`, `:481` `Partition.Forget`,
  `:497` `Batch.Forget`: forget by a key the caller must already know.
- `endpoint/identity.go:98-114` `endpoint.Store` has
  `ListEndpoints(ctx, scope)` (`:106`), below the facade; nothing on
  `node.Aggregator` lists the keys with a stored number.
- matter.js at `parity/schema.json` → `matter.sourceCommit` `db91886c`:
  `ServerEndpointStores.ts` `assignNumber` / `erase` as go-fabric cites
  them at `endpoint/identity.go:86-97` — to be re-read there for whether
  matter.js lists its holders.
- Server side (go-fabric-server `review/p2`): `bridgeapi/commands.go:238`
  (`old := maps.Clone(s.devices)`, this run's keys only), `:263-276` (the
  forgets of a declaration).

**Scope and facade shape (proposal).** `func (a *Aggregator)
Reserved(ctx context.Context) ([]device.SourceKey, error)` (and the same on
`Partition`): the keys that hold a stored endpoint number and no endpoint
in the live tree, sorted; `release` deletes its rows rather than writing
`""`. The host's first declaration of a run then forgets
`Reserved() \ document`, through the existing `Batch.Forget`.

**Parity tests to port.** None known in matter.js (to be confirmed with the
re-read above); go-fabric's own: reserve, restart on the same store,
`Reserved` lists the key; `Forget` empties it; a released row is gone from
the store.

**`by_design.md` row.** If matter.js has no listing: "go-fabric lists a
bridge node's stored reservations (`Aggregator.Reserved`) for hosts with a
declarative topology; matter.js keeps them until its store is erased."

**Acceptance.** `Reserved` on Aggregator and Partition; rows deleted on
release; a restart test; go-fabric-server's
`TestDeclareForgetsAcrossRestart` and `TestRemoveCyclesHoldNumbers`
(skipped there, naming this issue) pass after the lift.

**Stays in go-fabric-server.** The policy: the first `declare` of a run
forgets the stored keys it does not name; whether `remove` keeps a number
beyond a cap of held keys; the `docs/protocol.md` rule.

**Open questions.** Per partition or per node; whether `Reserved` should
also return the number (for `node_info`); whether a bound on held
reservations belongs in go-fabric (the store's row count) or in the host.

### go-fabric-server follow-up: `bridgeapi: forget the keys of the last run on the first declaration (after go-fabric#<n>)`

At the lift that carries go-fabric#<n>: `cmdDeclare` forgets
`Aggregator.Reserved()` minus the document's keys on the first declaration
of a run; unskip `TestDeclareForgetsAcrossRestart` and
`TestRemoveCyclesHoldNumbers`; drop the `docs/protocol.md` restart
exception; decide a cap on keys held by `remove` (SR-P2-bound-41).

## For the coordinator

### `changelog.md`, `## [Unreleased]` (0.11.0)

Under `### Security`:

- `/bridge` refuses a declaration or patch nested deeper than 32 levels
  (`InvalidArguments` naming the cap), and its duplicate-member check is
  linear: one deep frame of a few MiB could take the daemon's memory, the
  controller half with it.
- Both halves close a connection that leaves more than 16 MiB of replies
  unread (twice its largest reply when that is larger), logged as
  `fabricserver.ws.terminate` and counted in `ws.closed_overflow`; a
  client that sent requests and read no answer held that memory until the
  5-minute watchdog.

Under `### Fixed`:

- A refused request's log line (`fabricserver.bridge.error`,
  `fabricserver.ws.error`, and the debug `*.request` lines) cuts the
  command, the message id and the details to 256 bytes.
- `/bridge` refuses at most four second clients at once with the error
  frame and status 4409; a further one gets HTTP 503 before the upgrade,
  logged as `fabricserver.bridge.refused` at most once per 10 seconds.

### `docs/protocol.md`

- *Delivery to slow clients* (`:290-305`), replace "Responses are never
  queued." with: "Responses are never queued, but they are bounded: a
  client that leaves more than 16 MiB of responses unwritten (twice its
  largest response, when that is larger) is disconnected
  (`ws.closed_overflow`); one response always goes."
- *Deliberate differences from matterjs-server*, a new item: "- A
  connection that leaves more than 16 MiB of responses unread (twice its
  largest response when that is larger) is closed; matterjs-server sends
  responses without a bound until its 5-minute watchdog
  (`WebSocketConnection.ts:155-158` `sendReliable` → `#directSend`,
  watchdog `:68`, at `0bd06f22`)." (the verifier's fact note,
  `phase-2-verify.md`, bound-83)
- *Connection* (`/bridge`), the "One bridge client at a time" item
  (`:543-547`), append: "At most four such refusals run at once; a further
  second client gets HTTP 503 before the upgrade (`fabricserver.bridge.refused`,
  logged at most once per 10 seconds with the count not logged)."
- *`declare`*, after "Validation at the door" (`:612-617`): "- A
  declaration or a patch nested deeper than 32 levels (the outer object is
  level 1) is refused with `InvalidArguments` naming the cap
  (`declare.x.…: nested deeper than 32 levels`), before any other check."
- *`declare`*, after the endpoint number's lifetime (`:603-611`), decision
  35: "- After a daemon restart the half knows no earlier declaration: the
  first `declare` of a run does not forget a key of the last run it leaves
  out, and the numbers `remove` kept stay stored; only `forget` by key frees
  them. A listing of the node's stored reservations, so the first
  declaration forgets them, waits for go-fabric (go-fabric#<n>)." The
  sentence "a key the document no longer names removed … and its endpoint
  number forgotten" (`:599-601`) then reads "…forgotten (within one run,
  see below)".
- doc-141, the `pairing_codes` row (`:564`, was `:557`): after "the last
  window's while none is open" insert "; it counts within one run of the
  node and starts again after a daemon restart, so a client compares it
  only within one run"; the `commissioning_window` row (`:739`, was
  `:732`): after "for this window" add "(the generation per run, as
  there)".

## Guards (HEAD `f52ad29`, a clean detached worktree at HEAD)

HEAD before `f52ad29`, HEAD after `f52ad29`.

- `make ci` exit 0
- `make race` exit 0
- `make test-386` exit 2 — only `controllerapi` `TestNoGoroutineLeakPerClient`
  (B's `controllerapi/goroutineleak_test.go`, after B's `98cd3f7`):
  "goroutines 30 before, 38 after 50 clients came and went", the dump full
  of camera tests parked in `t.Parallel`; it fails again alone on 386
  (`GOARCH=386 go test -count=3 -run TestNoGoroutineLeakPerClient
  ./controllerapi`). Not an A path: for B / the coordinator. Every A
  package passes on 386 (`bridgeapi`, `client`, `protocol`).
- `make cover-check` exit 0
- `make fuzz-smoke` exit 0 (including the extended `FuzzDecodeDeclaration`
  and `FuzzDecodePatch`)

## Not done / notes

- `make ci` per commit was not possible in the shared worktree while B's
  edits were mid-way (`protocol.CheckToken` undefined, an unused variable
  in B's test for a while); each commit ran build, vet, gofumpt,
  golangci-lint and the tests of my packages instead, and the full set ran
  at HEAD below.
- `Makefile` is in neither path list: the bound-43 guard extends the two
  existing fuzz targets instead of adding one.

## Round 2 (pre-merge read, `phase-2-premerge.md`)

| Row | Status | Commit | Red test | Guard |
| --- | --- | --- | --- | --- |
| SR-P2-bound-190 | fixed | `18f4acf` | `TestAdmittedClientHoldsNoRefusalSlot` (`bridgeapi/refusal_internal_test.go`): red before the fix, "an admitted client holds 1 refusal slot(s) for its session" | the same test |
| SR-P2-test-191 (A's part) | fixed | `71a9959` | — | the two `t.Skip` in `bridgeapi/declare_test.go` (`:53`, `:86`) name `thingfabric/go-fabric#668` |

- bound-190: `ServeHTTP` keeps a `slot` flag; `release()` gives it back
  right after `admit` returned no holder (before the `connected` log); the
  deferred `release()` covers the refuse and shutdown paths. The test frees
  the half in `beforeAdmit`, a package variable between the upgrade and
  `admit` (the `batchForget` pattern), so the race is deterministic.

### Guards, round 2 (HEAD `71a9959`, clean detached worktree)

HEAD before `71a9959`, HEAD after `71a9959`.

- `make ci` exit 0
- `make race` (as `CGO_ENABLED=1 go test -race -count=1 ./...`) exit 0
- `make test-386` exit 0 (whole module; B's controllerapi leak test of
  round 1 passes now)
- `make fuzz-smoke` exit 0
