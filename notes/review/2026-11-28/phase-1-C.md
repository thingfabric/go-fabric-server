# Phase 1, unit C — the controller half (held)

- Unit: C, `controllerapi` without unit S's files. Reviewer: Opus.
- Baseline: `fc967a5` (worktree `review/p1` at `95c900e`, which adds only
  the brief; every file of this unit is byte-identical to `fc967a5`).
- Pins read: go-fabric `v0.29.0` (module cache), matterjs-server
  `0bd06f22` (`git archive` into `$HOME/.cache/server-p1/C/mjs`).
- Files read (lines): `dispatch.go` 238, `conn.go` 123, `errors.go` 87,
  `backend.go` 31, `cache.go` 517, `events.go` 140, `cmd_interact.go` 599,
  `cmd_node.go` 478, `cmd_server.go` 354, `cmd_subscribe.go` 239,
  `cmd_topology.go` 393, `cmd_icd.go` 210, `cmd_camera.go` 603,
  `camera_wire.go` 695 (results, signals, argument decoders; the
  capabilities struct mapping read, not compared key by key),
  `camera_events.go` 426, `camera_errors.go` 153, `values.go` 290,
  `paths.go` 104, `host.go` 172, `testnodes.go` 358 — 6 210 lines; with
  them `api.go` (S) for the lifecycle, `settings.go` (S) for the
  setters, the test harness and the test names of the package.
- Probes (all in a copy of the tree under `$HOME/.cache/server-p1/C/repo`,
  `PATH=$HOME/go/bin:$PATH GOTMPDIR=$HOME/.cache/gotmp-server`):
  - P1 `go test ./controllerapi -run TestProbeC40 -v` (internal:
    `interactionTimeout` with large values)
  - P2 `go test ./controllerapi -run TestProbeC42 -v -count=1` (external:
    `Shutdown`, then `SetFabricLabel`, then the harness closes the
    controller)
  - P3 `CGO_ENABLED=1 go test -race ./controllerapi -run TestProbeC44 -count=1`
    (external: a test node, `get_node` and `interview_node` concurrently)
  - P4 `go test ./controllerapi -run TestProbeC47 -v -count=1` (internal:
    `eventData` of an epoch event and a delta-epoch event after it)

## Findings

| ID | Sev. | Where (`fc967a5`) | Claim | M/I |
| --- | --- | --- | --- | --- |
| SR-P1-wire-40 | medium | `controllerapi/events.go:40-49` | A delta-timestamped event goes out as `timestamp` = the raw delta with `timestamp_type` 2 (POSIX ms); matterjs-server resolves deltas to absolute epoch/system times and times an unresolvable one at reception | M (P4) |
| SR-P1-conc-41 | low | `controllerapi/cmd_server.go:303-323`; `host.go:158-163`; `api.go:323-364` (S) | `Shutdown` neither waits for in-flight `/ws` handlers nor refuses later host mutations; a label push started after it runs on the closed controller, whose `Registry()` is nil, and panics the process | M (P2) |
| SR-P1-conc-42 | low | `controllerapi/testnodes.go:299-310`, `:206`; `cache.go:290-295`; `cmd_node.go:61-63` | `interview_node` on a test node writes `n.LastInterview` under `s.mu` while `get_node`/`get_nodes`/`diagnostics` encode the same `*testNode` after the lock is released: a data race | M (P3) |
| SR-P1-bound-43 | low | `controllerapi/cmd_interact.go:523-533` | `interaction_timeout_ms` accepts up to 2^53-1 and multiplies into a `time.Duration` that overflows above ~9.2e12 ms: negative or wrapped processing times reach go-fabric | M (P1) |
| SR-P1-err-44 | low | `controllerapi/cmd_icd.go:197-208` | `resync_icd` returns on a failed `SetAutoSubscribe(false)` without restoring `true`; go-fabric persists the `false` first, so the server's own subscription stays off across restarts, and without `--disable-auto-subscription` no command turns it back on | I |
| SR-P1-err-45 | low | `controllerapi/cmd_server.go:123-124`; `host.go:78-80`, `:95-97`; `settings.go:293-294`, `:300-301` (unit S) | A failed write of `server.json` in `set_wifi_credentials` is answered `InvalidArguments` (the host surface: `ErrInvalidCredential`), and the entry is already changed in memory, with no `server_info_updated` sent | I |
| SR-P1-wire-46 | note | `controllerapi/cmd_node.go:378-398` | `get_matter_fabrics` answers `[]` when the read returns no Fabrics value; matterjs-server throws `SDKStackError` | M (read) |
| SR-P1-err-47 | note | `controllerapi/conn.go:93-99` | A response that fails to encode is replaced by an error frame without the request's `message_id`; the caller's call never resolves | I |
| SR-P1-test-48 | note | `controllerapi/*_test.go` | No test bounds `interaction_timeout_ms`/`timed_request_timeout_ms`, none calls the server after `Shutdown`, none runs test-node commands concurrently, none checks a delta event timestamp | M (grep) |

Counts: 0 high, 1 medium, 5 low, 3 note.

## Details

### SR-P1-wire-40 (medium)

- Where: `controllerapi/events.go:40-49` (`eventData`), used by
  `node_event` (`events.go:66`), and by `read`/`subscribe` results and
  `subscription_report` (`cmd_interact.go:215`).
- Claim: the third branch sends `e.Timestamp` with type 2. go-fabric's
  `Timestamp` is "the lossy convenience … the epoch timestamp, else the
  system one, else the delta epoch one, else the delta system one, else 0"
  (`gf:client/interaction/report.go:45-48` at v0.29.0). For an event that
  carries only `DeltaEpochTimestamp` or `DeltaSystemTimestamp` the wire gets
  the delta (milliseconds since the previous event) as a POSIX time, i.e.
  a date in 1970; for an event without any timestamp it gets `0`.
  CHIP SDK devices send every event after the first of a report message
  as a delta on the same clock (the comment of
  `EventTimestampResolver.ts:19-23`), so a multi-press switch report
  (InitialPress, ShortRelease, MultiPressComplete in one message) hits it.
- Reference: matterjs-server at `0bd06f22` resolves deltas per peer
  (`packages/ws-controller/src/controller/EventTimestampResolver.ts:36-53`,
  fed in `PeerChangeBus.ts:259-289`: "An unresolved delta is left out: the
  WebSocket layer then times the event at reception"), and
  `Converters.ts:769-779` sends an epoch time as type 1, a system time as
  type 0 and only otherwise `Date.now()` as type 2. go-fabric already
  offers `EventData.ResolvedTimestamp` (`report.go:49-57`, "on the clock of
  whichever variant the event carried").
- Measured (P4): `{"event_number":10,…,"timestamp":1764700000000,"timestamp_type":1}`
  then `{"event_number":11,…,"timestamp":120,"timestamp_type":2}` for a
  delta-epoch event whose `ResolvedTimestamp` is 1764700000120.
- Inferred: Home Assistant's use of the field is not read here.
- Fix: a delta with `ResolvedTimestamp` set → that value with type 1
  (epoch delta) or 0 (system delta); otherwise (no timestamp, or an
  unresolved delta) the reception time in ms with type 2, as
  `Converters.ts:776-778`. Whether go-fabric's per-message resolution
  matches matterjs-server's per-peer, event-number-checked resolution is
  a reference read for the fix (cite note). Red test: an internal test of
  `eventData` with the P4 pair expecting `1764700000120`/1, and one with no
  timestamp expecting type 2 and a time within a second of now.

### SR-P1-conc-41 (low)

- Where: `controllerapi/cmd_server.go:303-323` (`pushLabel` starts a
  goroutine that calls `b.Registry().SetFabricLabel`), reached from
  `host.go:158-163` (`SetFabricLabel`, the pages) and from
  `cmdSetDefaultFabricLabel` (`cmd_server.go:230-260`); `api.go:323-364`
  (unit S) `Shutdown` cancels the running push and waits `s.bg`, but sets
  no guard for later ones and does not wait for the connections' handler
  goroutines (`c.close` runs while `run`'s `c.wg` may still hold
  handlers; only `run` itself waits, `conn.go:88-89`). Also
  `cmd_subscribe.go:199-201`: a `subscribe` that returns after its
  connection was closed by `Shutdown` registers into the already swapped
  `subs` map, so nothing closes that subscription.
- go-fabric: `Controller.Registry` is "Nil once Close has begun"
  (`gf:controller/controller.go:998-1004`, `:1031-1036` at v0.29.0); the
  daemon closes the controller in a defer after `api.Shutdown`, while the
  pages' server is shut down only after `api.Shutdown`
  (`internal/daemon/run.go:570-577`, `:478-494`, unit D).
- Measured (P2): after `Shutdown`, `SetFabricLabel` returns `err=<nil>`,
  the push counter goes 1 → 2 and the label changes; then
  `panic: runtime error: invalid memory address or nil pointer dereference …
  client.(*Registry).SetFabricLabel(0x0, …) … controllerapi.(*Server).pushLabel.func1()
  cmd_server.go:320` — the test binary dies (`FAIL … 0.663s`).
- Inferred: in the daemon the window is between `api.Shutdown` and the
  pages' shutdown (a page action) or a `/ws` `set_default_fabric_label`
  in flight at shutdown (Home Assistant sends it on every connect); the
  effect is a crash at exit with a non-zero status, possibly during
  `ctrl.Close`.
- Fix: `applyLabel`/`pushLabel` refuse once `s.closing` (checked under
  `s.mu`, the push registered under the same lock so `Shutdown`'s
  `bg.Wait` covers it); `Shutdown` waits for every connection's `run`
  (a `WaitGroup` over `ServeHTTP`, bounded by `ctx`); `cmdSubscribe`
  closes its new subscription when the connection is already closed. Red
  test: P2 as a test (`SetFabricLabel` after `Shutdown` is an error, no
  push, no panic after the controller closes).

### SR-P1-conc-42 (low)

- Where: `testnodes.go:299-310` writes `n.LastInterview` under `s.mu`;
  `testnodes.go:206` (`get_node`) returns the `*testNode` itself, and
  `cache.go:290-295` puts the same pointers into the `get_nodes` and
  `diagnostics` answers (`cmd_node.go:61-63`, `cmd_server.go:24-27`), which
  `conn.reply` encodes after `s.mu` is released (`conn.go:93-94`).
- Measured (P3): `WARNING: DATA RACE` between `testnodes.go:304` and the
  encoder under `conn.go:94` (`protocol/codec.go:23`), three reports in one
  run of 4×50 concurrent calls.
- Inferred: a torn slice header in `LastInterview` can encode a garbled
  value; only imported test nodes (a trusted client's diagnostics aid).
- Fix: copy the node under the lock (`get_node`, `nodeListLocked`) or
  replace `LastInterview` with a new `*testNode` copy-on-write. Red test:
  P3 under `make race`.

### SR-P1-bound-43 (low)

- Where: `cmd_interact.go:525-533`; the `//nolint:gosec // bounded above`
  holds for the `ParseUint(…, 53)` only, not for the product with
  `time.Millisecond`.
- Measured (P1): `9007199254740991 -> 1441151h52m50.729811392s`,
  `9223372036855 -> -2562047h47m16.854551616s`,
  `10000000000000 -> -2346317h47m53.709551616s`, each with `perr=<nil>`.
- Inferred: go-fabric takes a non-positive `ExpectedProcessingTime` as
  unset in the exchange (`gf:client/exchange/exchange.go:631-636`,
  `:1072-1075`), so the request silently gets the default wait instead of
  the long one asked for; a wrapped positive value gets an arbitrary one.
  The client is trusted (decision 8), hence low.
- Fix: refuse (or clamp to `math.MaxInt64/time.Millisecond`) a value
  above what a `time.Duration` holds, with the error naming the ceiling;
  the docs' 2^53-1 stays the JSON bound. Red test: the three P1 values.

### SR-P1-err-44 (low)

- Where: `cmd_icd.go:203-205` returns after `SetAutoSubscribe(ctx, false)`
  fails; `:206-207` is never reached.
- go-fabric: `Node.SetAutoSubscribe` sets and persists the choice before
  it syncs and returns the sync's error
  (`gf:controller/client/node.go:692-707` at v0.29.0).
- Reference: matterjs-server's `resyncIcd`
  (`ControllerCommandHandler.ts:2464-2483`) does the same two steps, but
  matter.js's `autoSubscribe` is not persisted
  (`ControllerCommandHandler.ts:2487-2488`, "not kept across a restart").
- Inferred: a failure of the first step (its context ending — the client
  disconnects mid-command — or a close error) leaves the node persisted
  with auto-subscribe off; in the default mode `enable_auto_subscription`
  is refused (`cmd_interact.go:545-547`), so only a host-side change
  brings the node back. Not probed (needs an ICD fixture and an injected
  failure).
- Fix: run both steps with `context.WithoutCancel(ctx)` and a bound, and
  on a failed first step still set `true` before answering. Red test: a
  node whose first `SetAutoSubscribe` fails (a cancelled context) ends with
  `AutoSubscribe() == true`.

### SR-P1-err-45 (low)

- Where: `cmd_server.go:123-124` maps every `setWifi` error to
  `InvalidArguments`, but `setWifi` also returns `saveLocked`'s write
  error (`settings.go:294`, `:301`, unit S); `host.go:78-80` wraps the
  same error as `ErrInvalidCredential`; `host.go:95-97` and
  `cmd_server.go:151-153` return a thread write error after
  `setThread` changed the entry (`settings.go:309-314`). In each case
  the in-memory entry is already replaced (`settings.go:293`, `:300`,
  `:309`, `:313`), so `server_info`, `get_all_credentials` and the next
  commissioning use a credential the store does not hold, and no
  `server_info_updated` is sent.
- Inferred (read; a probe needs a write failure under the storage path).
- Fix (with unit S): `settingsStore` changes a copy and swaps it in only
  after the save; the command maps a save error to `UnknownError`, the host
  surface returns it unwrapped. Red test: a read-only storage directory,
  `set_wifi_credentials` answers `UnknownError` and `get_all_credentials`
  is unchanged.

### SR-P1-wire-46 (note)

- Where: `cmd_node.go:378-398`.
- Reference: `ControllerCommandHandler.ts:2388-2420` (`getFabrics`) returns the first
  array value and otherwise throws
  `ServerError.sdkStackError("No or invalid response received while querying fabrics")`.
  (`vendor_name` is B9 in `docs/by_design.md:60-63`, not re-reported.)
- Fix: answer `SDKStackError` when no Fabrics value came back, as
  `read_attribute` does (`cmd_interact.go:109-111`); or record the
  difference in `docs/protocol.md`. Red test: a read answered with a
  status only.

### SR-P1-err-47 (note)

- Where: `conn.go:93-99`: the fallback `protocol.Errorf(…)` carries no
  `MessageID`; matterjs-server always answers `message_id: messageId ?? ""`
  of the request (`WebSocketControllerHandler.ts:1152-1155`).
- Inferred: no encodable-failure path found in the current results; the
  fallback exists for one.
- Fix: `reply` takes the message id (or `handle` encodes and falls back
  itself). Red test: an internal test replying with an unencodable value
  expects the request's id.

### SR-P1-test-48 (note)

- `grep -n 'interaction_timeout_ms\|timed_request_timeout_ms'` over
  `controllerapi/*_test.go`: no hit; no test calls the server after
  `Shutdown` (only `harness_test.go:171` shuts down); no test-node
  concurrency test; no `timestamp` assertion in any test. The red tests of
  bound-43, conc-41, conc-42 and wire-40 close the gap.

## Clean

`dispatch.go`, `errors.go`, `backend.go`, `paths.go`
(checked against `Converters.ts:675-729`), `values.go` (non-finite floats
are `null` in go-fabric, `gf:internal/valuejson/valuejson.go:178-188`),
`cmd_subscribe.go` (beyond conc-41's shutdown window), `cmd_topology.go`,
`cmd_camera.go`, `camera_events.go`, `camera_errors.go`, `camera_wire.go`
(as far as read), and `cache.go`/`cmd_interact.go`/`host.go` beyond the
rows above.

## Not settled

- wire-40: whether go-fabric's `ResolvedTimestamp` (resolution within one
  ReportData message) and matterjs-server's resolver (per peer, across
  messages, event number checked) give the same result for every report
  — a reference read before the fix.
- err-44: not probed; whether `syncAutoSubscribe(false)` can fail other
  than by its context was not read in go-fabric.
- `camera_wire.go`'s capabilities and allocation result keys against
  `packages/ws-client/src/models/model.ts:608-764`: not compared key by
  key (covered by `camera_wire_internal_test.go`).
- `write_attribute` (`cmd_interact.go:325`) treats an error with statuses
  as success; go-fabric v0.29.0 never returns both
  (`gf:client/interaction/write.go:143-221`), so no finding today.
