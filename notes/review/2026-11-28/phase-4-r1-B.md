# Phase 4, convergence run 1, unit B (bridge half and wire)

- **Unit:** B, `bridgeapi` (without `api.go`, `clusters_gen.go`), `client/`,
  `protocol/codec.go`, `envelope.go`, `conn.go`, `doc.go`; the lift's
  `specjson` (decision 48), `WindowCodes`, `Retained` (decision 47) against
  go-fabric `v0.33.0`. Reviewer: Opus, read only.
- **Baseline:** `fe322ae` (branch `review/p4`, HEAD `edb543e` = brief only).
  Delta read with priority: `git diff 8c76dbe fe322ae` over the unit (37
  files, +3790/−305).
- **Production files read whole (lines):** `bridgeapi/commands.go` 803,
  `kit.go` 562, `declare.go` 400, `conn.go` 236, `hooks.go` 204,
  `surface.go` 83, `doc.go` 23; `client/client.go` 324, `bridge.go` 241,
  `commands.go` 229 (signatures; no delta); `protocol/conn.go` 634,
  `envelope.go` 174, `codec.go` 159, `doc.go` 22. `bridgeapi/api.go` read
  for the life cycle only (unit S's file).
- **Tests read (targeted):** `declare_test.go`, `result_internal_test.go`,
  `kit_internal_test.go` (`TestEveryKitReads`), `export_test.go`,
  `harness_test.go` (env), `client/bridge_internal_test.go`; the test
  inventory of `bridgeapi`, `client`, `protocol`.
- **go-fabric v0.33.0 read (module cache):** `node/reserve.go:472-560`
  (`Forget`, `RetainedEndpoint`, `Retained`, `servedKeys`),
  `node/window_codes.go:30-87`, `node/served.go:41-50`,
  `cluster/spec/specjson/specjson.go:1-120`, `cluster/spec/codec.go:371-420`
  (`Bind`, `DecodeFields`), `cluster/spec/doorlock/definition_gen.go:992-1029`,
  `:1452-1465`, `node/observers.go:422` (queued window hook).
  thingfabric/go-fabric#674 (body). matterjs-server `0bd06f22`:
  `WebSocketControllerHandler.ts:114`, `:119`, `:930-945`, `:1140-1153`;
  `WebSocketConnection.ts:44-50`, `:64-71`, `:127-136`, `:155-158`,
  `:328-339` (all citations of `protocol/` hold).
- **Probes** (copy of the tree in a scratch tree, files
  `bridgeapi/p4b_*_test.go`; `GOTMPDIR`/`TMPDIR` as the brief):
  - `go test ./bridgeapi ./client ./protocol -count=1` → `ok` ×3, `exit 0`.
  - `TestP4BStaleResponse` (brdg-80), `TestP4BAbsentResponse` (brdg-81),
    `TestP4BCaseDup` (data-82), `TestP4BQueuedFramesHeld` (bound-83, with
    the seam `P4BLockDecl` in `p4b_export_test.go`), `TestP4BDecodeUnderLock`
    (bound-84), `TestP4BRespFields` (clean check: 345 handled commands, every
    response field matches its Go response type).

## Findings

| ID | Sev. | `file:line` at `fe322ae` | Claim |
| --- | --- | --- | --- |
| SR-P4-bound-83 | medium | `bridgeapi/conn.go:162-179` | Each request waiting for a slot of work (`declMu`, a slow command) keeps its whole frame; 64 in flight + the reader's next = about 1 GiB per `/bridge` client (per node); measured 15.0 MiB held per queued 15 MiB frame. SR-P1-bound-84's fix moved only the decode under `declMu`. Same shape on `/ws` (unit C) |
| SR-P4-brdg-80 | low | `bridgeapi/kit.go:376-385`, `commands.go:664-668` | A `result` whose `response` is refused leaves the members it decoded in the invocation's one response value; a later accepted `result` that omits them sends the stale optional members to the controller |
| SR-P4-brdg-81 | low | `bridgeapi/commands.go:664-670`, `kit.go:424-427` | `result` with `ok` and no `response` for a command whose response has mandatory members is accepted: the controller gets a zero-valued response that breaks its constraints, while `"response": {}` is refused |
| SR-P4-data-82 | low | `bridgeapi/declare.go:93-103`, `:366` | A member given twice under names that differ only in case passes `uniqueKeys`; `strict` (encoding/json) matches without regard to case, the last wins: `{"devices":[…],"Devices":[]}` removes every device. SR-P1-data-90's fix does not hold for case variants |
| SR-P4-bound-84 | low | `bridgeapi/commands.go:652-672`, `hooks.go:135` | `cmdResult` decodes the host's response under `s.mu` (15 MiB response: lock held 4.66 s, blocking every event, every hook, `Health`), and the hook decodes the same response a second time |
| SR-P4-adpt-85 | low | `internal/arch/arch_test.go:101-109`; `bridgeapi/kit.go:281`, `:285`, `:517`, `:537` | Decision 48's exception is said to end with thingfabric/go-fabric#674 (a field lookup by id), but `bridgeapi` also uses `cluster/spec` value operations #674 does not cover (`DecodeAttribute`, `Convert`, `Stored`, `Encodable`); the exception's comment omits `Stored` and `Encodable` |
| SR-P4-doc-86 | low | `docs/protocol.md:786-791` | "every refusal … reaches the controller as FAILURE (Q15)… the `status` and `cluster_status` … are logged": the code answers the host's status and TIMEOUT (`hooks.go:29-33`, `:64-80`) and logs no status |
| SR-P4-test-87 | note | `bridgeapi/commands.go:375-381`, `:413-432`; `result_internal_test.go:49-71` | No test for the `forgetRetained` failure path `docs/protocol.md:622-623` promises (UnknownError, the next `declare` retries); `TestResultWithResponse` refuses then accepts into the same value with a one-member response, so it cannot see brdg-80 |

Counts: 0 high, 1 medium, 6 low, 1 note.

## Details

### SR-P4-bound-83 (medium) — queued requests hold their frames

- **Claim.** `bconn.run` reads a frame (`ws.SetReadLimit(16 << 20)`,
  `api.go`), then starts a goroutine for it once a slot of `sem`
  (`MaxInFlight`, 64) is free (`conn.go:162-179`). The goroutine keeps the
  frame (and `req.Args`, a copy, `protocol/codec.go:47-54`) while the
  handler waits: `cmdDeclare`, `cmdRemove`, `cmdForget` on `declMu.Lock`,
  `cmdSet`, `cmdHost` on `declMu.RLock` (`commands.go:231`, `:459`, `:507`,
  `:560`, `:594`). One client sends one long `declare` and 63 more frames
  of up to 16 MiB (a 65th waits in the reader on `sem`): about 1 GiB of heap
  per `/bridge` connection, and the daemon serves one per node
  (`/bridge/<key>`). SR-P1-bound-84 (fixed) named this term ("64 × (frame +
  decoded document + built devices)"); its fix moved the decode and build
  under `declMu`, the frame term stays.
- **Measured.** `TestP4BQueuedFramesHeld` (in-process env, `declMu` held by
  the seam, 16 `set` frames of 15 MiB with an unknown `pad` member, which
  `DecodeArgs` ignores): `base 243 MiB held 483 MiB answered 0` — `16 set
  frames of 15 MiB queued behind declMu: heap 240 MiB above the baseline
  (15.0 MiB per frame)`; the goroutine dump shows the 16 handlers in
  `cmdSet` at `commands.go:459` (`RWMutex.RLock`).
- **Inferred.** At 64 + 1 frames of 16 MiB: ≈ 1.04 GiB per connection —
  above what a Home Assistant host of 2–4 GiB carries beside core. The
  client needs the API token (decisions 8, 16), as for SR-P2-bound-83, which
  the verifier rated medium on `/bridge` for the same trust; the verifier
  may re-rate. **(unit C)** `/ws` has the same shape (`controllerapi/conn.go:71`,
  `MaxInFlight` 64, read limit 16 MiB, `api.go:418`), and the comment of
  `DefaultMaxConnections` (`controllerapi/api.go:191-196`: "well below what
  the descriptors and memory of a small host carry when each client may
  hold MaxInFlight requests of up to 16 MiB") does not hold: 32 × 64 × 16 MiB
  = 32 GiB.
- **Fix.** A byte budget for the frames a connection holds in flight in
  the shared read loop (a weighted semaphore taken by `len(data)` before the
  goroutine starts, released when it ends; e.g. 32 MiB, a single frame
  always admitted), so the reader stops reading while the budget is spent;
  both halves. **Red test:** the probe above asserting the heap above the
  baseline stays within the budget (plus one frame).

### SR-P4-brdg-80 (low) — a refused response leaves stale members

- **Claim.** The command hook makes one response value per invocation
  (`resp := reflect.New(respType)`, `kit.go:378`) and its `decode` closure
  decodes into it (`:383-385`). `cmdResult` runs `p.decode` for every
  `result`; a refusal keeps the event pending (`commands.go:664-668`), so the
  host may answer again. go-fabric's generated decoders do not reset the
  value: `spec.DecodeFields` assigns each member present and leaves an
  absent optional one as it is (`cluster/spec/codec.go:389-414` at v0.33.0),
  and a decode that fails at a later member has already assigned the earlier
  ones. The accepted answer then carries members the host never sent in it.
- **Measured.** `TestP4BStaleResponse` (DoorLock `GetWeekDayScheduleResponse`,
  `definition_gen.go:992-1029`): first `{"weekDayIndex":1,"userIndex":1,"status":0,"daysMask":1,"startHour":99}`
  → `response: GetWeekDayScheduleResponse.StartHour: 99 outside 0..23`;
  second `{"weekDayIndex":1,"userIndex":1,"status":139}` → `<nil>`; then
  `stale DaysMask 1 from the refused first response` (FAIL).
- **Inferred.** The controller receives NOT_FOUND with a `DaysMask` of the
  refused attempt. Data of the host only, so low.
- **Fix.** Decode each attempt into a fresh value and copy it into the
  answer only on success (or hand the decoded value through `outcome`, which
  also serves bound-84). **Red test:** the probe through `cmdResult` (refused
  result, accepted result without the optional member, assert it absent).

### SR-P4-brdg-81 (low) — an absent response passes as a zero response

- **Claim.** `decodeResponse` returns nil for an empty or `null` raw before
  any decoder (`kit.go:425-427`); `cmdResult` passes `a.Response` (nil when
  the host leaves it out) to it (`commands.go:664-670`). For a command whose
  response has mandatory members the hook returns the zero value, which the
  node sends: mandatory members zero, constraints unchecked. specjson's own
  rule is "a mandatory member left out is refused (no fallback is filled
  in)" (`specjson.go:75-80` at v0.33.0); `docs/protocol.md:775` calls the
  response optional without that exception.
- **Measured.** `TestP4BAbsentResponse`: `{"correlation":7,"ok":true}` →
  `err=<nil>`, `decoded: {WeekDayIndex:0 UserIndex:0 Status:0 …}`
  (`WeekDayIndex` is `1..255`, `definition_gen.go:1020`); the same through
  `"response": {}` → `WeekDayIndex is required`.
- **Fix.** When the command has a response field (`f != nil`), decode an
  absent response as `{}` (refused while a member is mandatory); keep `nil`
  only for a status-only command; say so at `docs/protocol.md:775`. **Red
  test:** the probe asserting `InvalidArguments` and the event still
  pending.

### SR-P4-data-82 (low) — duplicate members by case

- **Claim.** `uniqueKeys` compares member names exactly
  (`declare.go:366`); `strict` decodes with encoding/json
  (`declare.go:93-103`), which matches a member to a field without regard
  to case and keeps the last. `docs/protocol.md:574-577`: "every name is
  matched without regard to case … a member given twice in an object is
  refused". The objects `strict` reads (the document, a device, a cluster
  entry) take two spellings of one member silently. Patch attributes
  (`seen[id]`, `kit.go:239-242`) and response members (go-fabric refuses
  them) are safe. Not a regression: SR-P1-data-90 ("a member given twice in
  a declaration or patch is refused") does not hold for case variants.
- **Measured.** `TestP4BCaseDup`: `{"key":"a","KEY":"b",…}` → `uniqueKeys:
  <nil>; strict: <nil> key="b"`; `{"devices":[{"key":"a",…}],"Devices":[]}`
  → `uniqueKeys <nil>; strict <nil>; devices 0 (non-nil true)` — a
  document that reads as one device removes every device.
- **Fix.** Fold the member name in `uniqueKeys` (`strings.ToLower`, as
  `kit.attribute` does), so one rule holds for every object the half reads
  strictly. **Red test:** both documents above refused with `member … is
  given twice`; a `FuzzDecodeDeclaration` seed.

### SR-P4-bound-84 (low) — the response decode under the server's lock

- **Claim.** `cmdResult` takes `s.mu` (`commands.go:652`) and runs
  `p.decode(a.Response)` before releasing it (`:664-672`). `s.mu` guards
  every event (`emit`), every hook (`await`), `Health` (GET `/health`), the
  device lookups. The hook then decodes the same raw response again
  (`hooks.go:135`).
- **Measured.** `TestP4BDecodeUnderLock` (DoorLock `GetUserResponse`, a
  15 MiB `credentials` list): `cmdResult 15728660 bytes: err=<nil> took
  4.84s; another s.mu.Lock waited 4.66s`.
- **Inferred.** One host answer stalls the half's events and every other
  hook's event for seconds, and the second decode doubles the cost before
  the controller is answered.
- **Fix.** Look `p` up under the lock, decode outside it into a fresh value
  (brdg-80), re-take the lock, check the correlation is still pending,
  delete and answer; pass the decoded value in `outcome` so the hook does not
  decode again. **Red test:** the probe asserting a concurrent `s.mu.Lock`
  waits under, say, 50 ms.

### SR-P4-adpt-85 (low) — decision 48's exception outlives #674

- **Claim.** Decision 48 and the exception (`arch_test.go:101-109`) name
  thingfabric/go-fabric#674 as the end of `bridgeapi → cluster/spec`. #674's
  scope is "a lookup by ids that returns the `*spec.Field`", and its
  acceptance "`bridgeapi` encodes and decodes through `specjson` without
  importing `cluster/spec`". `kit.go` also uses value operations of
  `cluster/spec` that no field lookup replaces: `spec.DecodeAttribute`
  (`:281`) and `spec.Convert` (`:285`) to turn the node into the Patch
  field's type, `spec.Stored` (`:517`) for the stored form
  `node.AttributeValue.JSON` renders, `spec.Encodable` (`:537`), and the
  definition walk (`:101`, `:402-409`). The exception's comment lists
  `Lookup`, `AttributeField`, `CommandField`, `DecodeAttribute`, `Convert`,
  not `Stored` or `Encodable` (CLAUDE.md "Rules": a facade gap names each
  go-fabric symbol).
- **Measured.** `grep -n "spec\.\(DecodeAttribute\|Convert\|Stored\|Encodable\|Lookup\|…\)" bridgeapi/kit.go`
  → lines 101, 277, 281, 285, 402, 406, 408, 409, 517, 537;
  `gh issue view 674 -R thingfabric/go-fabric` (OPEN, scope as quoted).
- **Fix.** Widen #674 (comment) or file a sibling issue: a by-id attribute
  value codec for hosts (JSON ↔ the Patch's element type and the State's
  value ↔ JSON, e.g. `specjson.UnmarshalAttribute(cluster, attr, data, dst)`
  / `MarshalAttribute`), so the acceptance can be met; list every symbol in
  the exception's comment.

### SR-P4-doc-86 (low) — the status of a refusal

- **Claim.** `docs/protocol.md:786-791` states go-fabric's facade has no
  error that carries an IM status, so every refusal reaches the controller
  as FAILURE (report S2, Q15), and the host's `status` and `cluster_status`
  are logged. The code answers the host's status and cluster status and
  TIMEOUT for a missed deadline through `contract.StatusError` ("v0.12.1, Q15
  closed", `hooks.go:29-33`, `asStatus` `:64-80`); no log line carries the
  status (`grep -n "status" bridgeapi/hooks.go bridgeapi/commands.go`).
  Only "no host" (`errNoHost`) and a plain refusal (`ok: false`, an `error`
  without status) are FAILURE.
- **Fix.** Rewrite the paragraph: the host's status (0–255) and cluster
  status reach the controller, a missed deadline is TIMEOUT, no host and a
  refusal without status FAILURE; drop "logged".

### SR-P4-test-87 (note) — missing negative cases

- `forgetRetained` (`commands.go:413-432`) is called only when the batch
  committed whole (`:375-381`); its error answers `UnknownError` after the
  devices are applied. `docs/protocol.md:622-623` promises that and a retry
  by the next `declare`; no test reaches the path and there is no seam for
  `Retained` or the `Aggregator.Forget` it calls (`grep -rn "forgetRetained\|Retained" bridgeapi/*_test.go`
  → one comment).
- `TestResultWithResponse` (`result_internal_test.go:49-71`) refuses and
  then accepts into the same `got`, but `GetSetupPinResponse` has one
  mandatory member, so the stale-member class (brdg-80) and the absent
  response (brdg-81) stay unseen.
- **Fix.** A seam `aggregatorRetained` / `aggregatorForget` like
  `batchForget` (`commands.go:122`) and a test of both failures (answer,
  `s.devices`, retry); the probes of brdg-80 and brdg-81 as regressions.

## Clean

- `protocol/codec.go`, `envelope.go`, `doc.go`: clean; `End`, `compact`,
  `MessageID` (the phase-1 fixes) hold; citations hold at `0bd06f22`.
- `protocol/conn.go`: clean; the reply ceiling (decision 33) and
  `Nodes *atomic.Int64` (SR-P1-conc-80) hold; keepalive and constants match
  `WebSocketConnection.ts:44-50`, `:64-71`, `:127-136`, `:328-339`.
- `client/`: clean; `bridgeURL` (SR-P1-api-91) and the numeric-id read hold.
- `bridgeapi/surface.go`, `doc.go`: clean.
- `bridgeapi/hooks.go` code: clean (doc-86 is the docs' claim).
- `WindowCodes` adoption (`commands.go:700-714`, `:790-803`): clean against
  `node/window_codes.go:54-87`; the window hook is queued
  (`node/observers.go:422`), so `windowData` calling `WindowCodes` cannot
  deadlock.
- `Retained` adoption (decision 47, `commands.go:375-432`): clean against
  `node/reserve.go:499-560` (served keys excluded, keys compared by
  `Key.String()`, after the Adds, under `declMu`); only the test gap (test-87).
- `specjson` adoption: every one of the 345 handled commands has request and
  response fields that match its Go response type (`TestP4BRespFields`);
  the response path's duplicate and nesting rules (SR-P3-brdg-05) hold, also
  for aliases (go-fabric refuses `status` beside `Status` or `2`).

## Not settled

- The `/ws` magnitude of bound-83 (unit C): not measured here; the shape and
  the `DefaultMaxConnections` comment are cited above.
- A numeric `message_id` that is not a canonical literal (`1.0`, `1e2`) is
  echoed as sent; matterjs-server echoes its parsed value (`1`, `100`,
  `WebSocketControllerHandler.ts:1142` at `0bd06f22`). Not checked whether
  any client sends such ids; no row filed.
