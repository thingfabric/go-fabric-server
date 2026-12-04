# Phase 4, convergence run 1 — verifier

- **Role:** verifier of run 1 (brief `notes/briefs/2026-12-04-p4-r1-verify.md`),
  Opus, no sub-agents, no commit. Review worktree read only except this file.
- **Baseline:** `fe322ae`. Probe tree: a scratch tree (detached
  worktree at `fe322ae`; probe files `*/p4v_*_test.go`, B's probes copied in
  as `bridgeapi/p4b_*`; `controllerapi/cmd_commission.go` and `backend.go`
  restored to `fe322ae` after the probes, `harness_test.go` carries one probe
  field `p4vTopoDebounce`).
- **Pins read:** go-fabric `v0.33.0` (module cache), matterjs-server
  `0bd06f22` (`git show`), home-assistant/supervisor tag `2026.12.0`
  (`8ee64eb9`, read only via `gh api`, copies in a scratch directory).
- **Input:** the four reports `held/phase-4-r1-{S,C,B,D}.md` (31 rows: 2
  medium, 15 low, 14 note), decisions 1–52, the registers of phases 0–3.

## Probes run

| # | Probe | Output line |
| --- | --- | --- |
| V1 | B's `TestP4BQueuedFramesHeld` re-run (`/bridge`, 16 `set` frames of 15 MiB behind `declMu`) | `base 243 MiB held 483 MiB answered 0` / `heap 240 MiB above the baseline (15.0 MiB per frame)` |
| V2 | `TestP4VWsQueuedFramesHeld` (`/ws`, 16 `commission_on_network` frames of 15 MiB, padding inside `args`, waiting on a 20 s discovery that finds nothing) | `/ws: 16 commission_on_network frames of 15 MiB waiting on discovery: heap 240 MiB above the baseline (15.0 MiB per frame)`; then `answered 16` |
| V3 | `TestP4VTopPadFrames` (V1 with the 15 MiB padding as a top-level member, outside `args`) | `heap 0 MiB above the baseline (0.0 MiB per frame)` — what a waiting call holds is `req.Args` (the copy `DecodeRequest` makes), not the frame |
| V4 | `TestP4VOnNetworkPasscodes` at `fe322ae` (registry path) | `passcode 11111111: error 1: Commissioning failed: handshake: PASE key confirmation does not match`; `passcode 20202022:` the same; right passcode `err <nil>` |
| V5 | `TestP4VPairDiscoveredBound` (`ctrl.PairDiscovered` on the harness device, result through `commissionError`) | `CommissionTimeout 1ms: err=context deadline exceeded -> code 1 reason timeout`; `passcode 11111111 CommissionTimeout 0s: err=controller: configuration: invalid passcode -> code 1 reason other` |
| V6 | `commission_on_network` switched to `PairDiscovered` + `CommissionBackstop` (scratch patch), whole package | `ok  thingfabric.dev/go-fabric-server/controllerapi 87.125s`; V4 then: `passcode 11111111: … controller: configuration: invalid passcode`, `20202022: … PASE key confirmation does not match`, right passcode `err <nil>` |
| V7 | `cmd_commission.go:169` (`opts.CommissionTimeout = CommissionBackstop`) deleted, `go test -skip TestP4V ./controllerapi/` | `ok  thingfabric.dev/go-fabric-server/controllerapi 48.973s` |
| V8 | B's `TestP4BStaleResponse`, `TestP4BAbsentResponse`, `TestP4BCaseDup` re-run | `stale DaysMask 1 from the refused first response` (FAIL); `result without response: err=<nil>` / `decoded: {WeekDayIndex:0 …}` vs `explicit {}: … WeekDayIndex is required`; `declare doc: uniqueKeys <nil>; strict <nil>; devices 0 (non-nil true)` |
| V9 | `TestP4VStaleConstraint` (brdg-80: is the refused out-of-range member kept?) | `after accepted second: DaysMask=0x… StartHour=<nil>` — only members accepted before the failing one stay; the refused value does not |
| V10 | `TestP4VTopologyRemovalUntold` (harness, `topology.Config{Debounce: 10 s}`: gate primed with an imported test node, real node commissioned, `get_network_topology`, `remove_node`) | `get_network_topology after commissioning: 2 nodes, has the real node true` / `no network_topology_updated within 40 s of remove_node: the client keeps node …` FAIL — conc-42 reproduced deterministically, no real node needed |
| V11 | `TestP4VLabelRace` (two concurrent `SetFabricLabel` per round, `server.json` vs fabric after each) | unwidened: `0 of 5000 concurrent pairs left server.json and the fabric on different labels`; with a random 0–30 ms gap after `cfg.setLabel` (scratch mutation): `27 of 200 …`, e.g. `round 15: server.json "X15", fabric "Y15"` |
| V12 | D's `TestProbeD_StopWaitsForErase` re-run (`internal/daemon`) | `h.stop under a 200ms teardown budget took 3.01s` |
| V13 | D's `check-protection.sh` fixture re-run (ci.yml + nameless `newguard:` job, stub `gh`) | `protection-check: every ci.yml job is a required check of main (9 jobs)`, `exit 0` |
| V14 | `python3 -I` over `protocol/schema/declaration.schema.json` for `aliroGroupResolvingKey` | `/$defs/patch.DoorLock/properties/aliroGroupResolvingKey {"anyOf": [{"contentEncoding": "base64", "type": "string"}, {"type": "null"}], "title": "AliroGroupResolvingKey"}` (no `x-secret`) |

## Verdicts

| ID | Verdict | `file:line` at `fe322ae` | Probe → output | Reason |
| --- | --- | --- | --- | --- |
| SR-P4-bound-83 | **confirmed, medium** (`/bridge`; the `/ws` half a note in the same row) | `bridgeapi/conn.go:56-73` (read loop; `sem` `:63`, goroutine `:68-71` — B's `:162-179` is `handle`), `api.go:114-115` (64), `:279` (16 MiB); `controllerapi/conn.go:64-90` (`sem` `:71`), `api.go:203-204`, `:418`; the false product in `controllerapi/api.go:192-196` | V1 15.0 MiB/frame on `/bridge`; V2 15.0 MiB/frame on `/ws`; V3 0 MiB with the padding outside `args` | 65 × 16 MiB ≈ 1.04 GiB per connection, one `/bridge` connection per node; the `/bridge` client is untrusted (decision 8) behind the token (16), the same attacker and cost class SR-P2-bound-83 was rated medium for. Precisely: the call holds `req.Args`, which can be the whole frame. `/ws`: the client is trusted (decision 8), so a note there, as SR-P2-bound-83's `/ws` half; `DefaultMaxConnections`' comment ("well below what … a small host carry") is false at 32 × 64 × 16 MiB = 32 GiB |
| SR-P4-adpt-40 | **re-rated to low** (absorbs S adpt-01) | `controllerapi/cmd_commission.go:223-249` (registry path `:239-247`), `:82-83`; `backend.go:19-29`; `docs/protocol.md:108`; `changelog.md:218`; go-fabric `controller/controller.go:1142-1157`, `:1286-1310`, `:1343-1380` at v0.33.0 | V5 `CommissionTimeout 1ms … reason timeout`; V6 package `ok` with the switch | Confirmed: `PairDiscovered` + `PairOptions.CommissionTimeout` bounds the known-device path (`pair` runs `ForDevice`/`Commission` under `opts.commissionContext`, `:1364-1371`, `commissionContext` `:1385`), and the bound's error is `DeadlineExceeded` → `timeout`. Low, not medium: each stall needs the trusted client's own request, costs one of 64 slots and a goroutine with no growth, `Shutdown` cancels it, and decision 49 accepted the gap as interim; what makes it worth fixing is that the interim's premise (a facade gap) is false. Error mapping (S's not-settled 2): a wrong valid passcode maps the same (`passcode-mismatch`, V4/V6, `TestCommissionFailures` green); an **invalid** passcode changes from `passcode-mismatch` (V4) to `other` (V5/V6: `controller.ErrConfiguration`, `controller.go:1300`) — the fix must handle it (below) |
| SR-P4-adpt-01 | **duplicate of SR-P4-adpt-40** | — | — | Same defect, same lines |
| SR-P4-test-41 | **confirmed, low** (absorbs S test-05) | `controllerapi/commission_internal_test.go:162-169`; `cmd_commission.go:169` | V7 `ok … 48.973s` with the line deleted | The test pins the constant, not the wiring |
| SR-P4-test-05 | **duplicate of SR-P4-test-41** | — | — | Same mutation, same test |
| SR-P4-brdg-80 | **confirmed, low** | `bridgeapi/kit.go:378-385` (one `resp` per invocation, decoded into on every `result`), `commands.go:664-669`; `hooks.go:135` decodes again into the same value | V8 `stale DaysMask 1`; V9 the refused member itself is not kept | Host data only; constraints of the accepted members still hold; the controller treats device data as untrusted anyway. Not medium |
| SR-P4-brdg-81 | **confirmed, low** | `bridgeapi/kit.go:425-427`, `commands.go:664-669` | V8 `result without response: err=<nil>` / `WeekDayIndex:0` vs `explicit {}: … is required` | Lets the host send zero mandatory members (`WeekDayIndex` 0, outside `1..255`) past the response check, but only zeros and only of the host's own answer; a controller must tolerate a device's out-of-range value. Not medium |
| SR-P4-data-82 | **confirmed, low — SR-P1-data-90's fix does not hold for case variants** (not a regression: `uniqueKeys` never folded case) | `bridgeapi/declare.go:366` (exact-name compare), `:93-103` (`strict`, encoding/json, case-insensitive, last wins); `docs/protocol.md:574-577` | V8 `devices 0 (non-nil true)` | The rule the docs state ("a member given twice is refused", names "matched without regard to case") does not hold; the client could send `{"devices":[]}` itself, so no privilege gain — a smuggling seam between a validating proxy and the server |
| SR-P4-conc-42 | **confirmed, low** — cause of SR-P3-conc-144 | `controllerapi/cmd_topology.go:115-135`; go-fabric `controller/topology/service.go:235-245` (`Topology`: no gate move), `:470-500` (debounce, ≤ 5 bursts), `:502` (`rebuild`), `:508-529` (`emitIfChanged` vs `lastHash`) at v0.33.0 | V10 FAIL: no event within 40 s, client keeps the node | Gate mechanism confirmed at v0.33.0: what `get_network_topology` hands out never enters `lastHash`; a node removed before its commissioning's debounced rebuild is "no change". matterjs-server has the same gate (`NetworkTopologyService.ts:179-182`, `:279-285`). The facade has no call that builds, moves the gate and tells (`Changed`, `:328`, only schedules; `Refresh`, `:361`, re-reads the network): a go-fabric facade issue (owner question 3) |
| SR-P4-adpt-43 | **confirmed by reading, note, upstream** | go-fabric `controller/topology/service.go:142` (comment), `:502` (`rebuild() { s.emitIfChanged(s.Topology()) }`: the build before `emitMu`, taken at `:509`) | read only | Belongs in the same go-fabric issue as conc-42 |
| SR-P4-conc-44 | **re-rated to note** | `controllerapi/cmd_server.go:277-296`, `:322-350` | V11 0 of 5000 unwidened; 27 of 200 with a 0–30 ms gap | The interleaving is real (code order, V11 widened), but needs two label changes within the store's save time from two trusted surfaces (the label owner and an admin page) and heals at the next change or restart |
| SR-P4-conc-110 | **confirmed, low** | `internal/daemon/nodes.go:170-174`, `:277`; `registry.go:188-190`, `:325`; `teardown.go:43-46`; `docs/operations.md:506-514` | V12 `took 3.01s` under a 200 ms budget | The erase's and Delete's contexts are `WithoutCancel` + 30 s, so the stop waits on `h.mu`/`r.mu` past the budget while the log says the daemon does not wait |
| SR-P4-test-112 | **confirmed, low** | `script/check-protection.sh:23-37` (`flush` returns on `name == ""`, `:31`) | V13 `exit 0` with an unrequired nameless job | The SR-P3-sup-41 guard cannot see a job without `name:` |
| SR-P4-gen-113 | **confirmed, low** | `internal/gen/bridge.go:185-190` (no `secret(…)`, `gen.go:389` has it); `docs/protocol.md:329-331` | V14 no `x-secret` | The docs promise the mark in `GET /schema/declaration` |
| SR-P4-doc-06 | **confirmed, note** | `bridgeapi/api.go:241-244` vs `:335-346` | read | `refuse` names no holder since SR-P0-leak-83 |
| SR-P4-doc-10 | **confirmed, note** (unit C's file) | `controllerapi/cmd_server.go:196-199` vs `settings.go:424-442` | read | `threadSummary` answers `networkName` and `extPanId` |

Not sampled (taken as filed): B bound-84 (low), adpt-85 (low), doc-86 (low),
test-87 (note); C conc-45, test-46, api-47 (notes); S doc-07, cfg-08,
sup-09 (notes); D err-111 (low), cite-114, doc-115, cfg-116, test-117
(notes). Sample: B 4 of 8, C 5 of 8, S 4 of 7, D 3 of 8.

**After verification: 29 rows** (31 less the 2 duplicates): **1 medium**
(bound-83), 14 low, 14 note. Re-rated: adpt-40 medium → low, conc-44 low →
note.

## Overlaps

| Pair | Disposition |
| --- | --- |
| S adpt-01 ↔ C adpt-40 | **One row, SR-P4-adpt-40 (low)**; adpt-01 struck. S's part (b) — no pairing trace, no `pair.failures` — and S's not-settled 2 are in the row |
| S test-05 ↔ C test-41 | **One row, SR-P4-test-41 (low)**; test-05 struck |
| S doc-10 (unit C's file) | **Stays SR-P4-doc-10**, a C-file row; C did not report it |
| C api-47 ↔ adpt-40 / test-41 | Not a duplicate (the pages' template, a different surface); fixed together: `pairOptions()` carries `CommissionTimeout: CommissionBackstop`, so `commission_with_code`, `commission_on_network` and `PairOptions()` take it from one place, and the recording `Backend` of test-41 checks all three |
| B bound-83 ↔ its `/ws` half (unit C) | One row for both halves (one shared loop shape); C did not report it |
| B bound-84 ↔ brdg-80 | Not duplicates (lock hold vs stale value); one fix: decode outside `s.mu` into a fresh value, pass it through `outcome` |
| B test-87 ↔ brdg-80 / brdg-81 | test-87's second bullet is the test gap of brdg-80/81 and is closed by their red tests; the row keeps only the `forgetRetained` failure path |
| D cfg-116 ↔ S not-settled 1 ↔ carried `invalid number '--'` | One row, SR-P4-cfg-116 (D) |
| C conc-42 ↔ adpt-43 | Two rows (a missing event vs a gate that can move back), one go-fabric issue |

## Not-settled items

| From | Item | Disposition |
| --- | --- | --- |
| S 1 | `sh: invalid number '--'` at stop | **No new row**: settled by SR-P4-cfg-116 (D's P6/P7: s6-overlay 3.2.3.2 `CMDSIG` under BusyBox `kill`), not `run.sh` |
| S 2 | `PairDiscovered`'s passcode check and errors vs `commissionError` | **No new row; a requirement on adpt-40's fix**, measured (V4–V6): wrong valid passcode `passcode-mismatch` either way; invalid passcode `passcode-mismatch` today, `other` after the switch. The fix checks `setup.IsValidPasscode` with the arguments, before the search (`InvalidArguments`, a `docs/protocol.md` difference: matterjs-server lets PASE fail), and `commissionError` maps `controller.ErrConfiguration` to `InvalidArguments` as the backstop; red test: V4's 11111111 case |
| D 1 | conc-110 with a real `FactoryReset` (30 s) | **No new row**: conc-110's fix ties the erase's and Delete's contexts to the daemon's life, so the reset's duration no longer extends the stop |
| D 2 | err-111: `ctrl.Close` under a live half | **No new row**: err-111's fix (fall through to `shutdownHalves`) removes the path |
| B | numeric `message_id` echoed as the literal (`1.0`, `1e2`) | **No finding**: a documented, deliberate difference (`docs/protocol.md:45-48`, `protocol/envelope.go:71-76`); echoing the literal also keeps ids beyond 2^53 that matterjs-server's parse would round; the Home Assistant client sends string ids |
| B | `/ws` magnitude of bound-83 | **Measured** (V2): 15.0 MiB per waiting frame; in bound-83's row |
| C 1 | SR-P3-conc-144 for a long-lived node | **No new row**: V10 reproduces the short-lived cause without a real node; C's P6 (3/3 pass with the node 15 s old) leaves no second mechanism standing. The compat leg asserting `network_topology_updated` on `remove_node` after the go-fabric facade lands is the check; a red run there becomes a row then |
| C 2 | adpt-43 upstream | **Confirmed by reading** (row above); into conc-42's go-fabric issue |
| C 3 | conc-44 probe | **Probed** (V11); re-rated to note |

## New rows

None. Everything the verification found sits in an existing row
(bound-83's `/ws` measurement and the `req.Args` precision; the passcode
mapping as adpt-40's fix requirement; conc-42's deterministic harness
reproduction as its red test). Decision 51's restore fact below is a
design fact for the fix wave, not a defect at `fe322ae` (the option does not
exist yet).

## Guards (one per confirmed defect class)

| Class (rows) | Guard | Where |
| --- | --- | --- |
| Request bytes held in flight (bound-83) | A test per half: N calls waiting with padded `args` hold at most the budget plus one frame above the baseline (V1/V2's shape, with a small `Options` budget so it runs in a second) | `make ci` |
| A bound or option not reaching the facade (adpt-40, test-41, api-47) | A recording `Backend` in `controllerapi`'s tests asserting the `PairOptions` (`CommissionTimeout`, `SearchTimeout`) of `commission_with_code`, `commission_on_network` and `PairOptions()` | `make ci` |
| An interim that waits on an upstream issue (adpt-40's "follows with #675") | A lift-checklist step: every `go-fabric#NNN` / `go-fabric-ui#NNN` named in code, docs and decisions is re-read against the new tag; optionally a nightly job listing the referenced issues' state | lift checklist; nightly workflow (needs `gh`) |
| One response value across attempts; absent response (brdg-80, brdg-81) | A table test over every handled command with a response field (the 345 of B's `TestP4BRespFields`): an absent `response` is refused when a member is mandatory; a refused then accepted `result` carries no member of the first | `make ci` |
| Duplicate members by case (data-82) | `FuzzDecodeDeclaration` property: what `uniqueKeys` accepts has no two keys equal under `strings.EqualFold` in one object; the two documents of V8 as seeds | `make fuzz-smoke` (workflow job) |
| Work under `s.mu` (bound-84) | A decode seam that calls `s.mu.TryLock()` during the response decode and fails when it cannot take it — deterministic, no timing | `make ci` |
| A change the topology gate never saw (conc-42) | V10 as a regression (debounce shortened to keep it fast) once the go-fabric facade is lifted; the compat leg asserts the event on `remove_node` | `make ci`; `compat-python` job |
| Concurrent label changes (conc-44, conc-45) | A race test with a seam delay between store, fabric and push (V11's widening), asserting store = fabric = last push | `make race` |
| Stops past the teardown budget (conc-110, err-111) | V12 as a test: `h.stop` under a 200 ms budget with a hanging erase returns within the budget once the daemon context is cancelled; a `Serve` failure seam expecting `server_shutdown` | `make ci` |
| Guards that cannot bite (test-112, test-117) | Each guard script and tool carries a fixture test that shows it failing: `check-protection.sh` with a nameless job (V13), `coverfloor` with an unfloored package | `make ci` |
| Generator marks (gen-113) | `TestSecretInJSONSchema` over both schemas: every attribute and field whose effective quality is secret carries `x-secret` in `schema.json` and `declaration.schema.json` | `make ci` |
| Stale pins in tooling (cite-114) | citecheck reads go-fabric's and go-fabric-ui's versions from `go list -m`, with a `TestResolve` case for a file new at the current pin | `make ci` |
| Docs and comments against code (doc-06, -07, -10, -86, -115) | No mechanical guard; the review | — |
| `:latest` from an older tag (sup-09) | A step in `addon-image.yml` that tags `:latest` only when the tag is the highest `v*` | workflow |

## Decision 51's facts (#84): `backup_exclude`

Read at home-assistant/supervisor tag **`2026.12.0`** (`8ee64eb99ba0`);
add-ons are "apps" in this tree (`supervisor/apps/`).

- **Syntax.** `backup_exclude` is a list of strings in the manifest
  (`supervisor/apps/validate.py:534`, `model.py:513-515`). Each entry is a
  `pathlib.PurePath.match` pattern tested against the **Supervisor-side full
  path** of each item, `self.path_data / <relative item>`
  (`supervisor/apps/app.py:1791-1807`; the docstring: "against the full path
  of the file as Supervisor sees them … for legacy reasons"). Supervisor runs
  on Python 3.14 (`Dockerfile:1`, `base-python:3.14-…`), where `match` matches
  a relative pattern from the right, `*` does not cross `/`, and `**` is not
  recursive. So: a relative pattern such as `seal.key` (or `*.key`) excludes
  every item whose last component matches, at any depth; an absolute
  pattern written from the add-on's view (`/data/seal.key`) never matches,
  because Supervisor's path is its own data directory, not `/data`.
- **Cold backup.** Honoured. The filter is passed to `atomic_contents_add`
  for `data` and for the add-on config folder (`app.py:1855-1873`) inside
  `_app_backup`, which runs for hot and cold alike; `backup: cold` only stops
  the add-on first (`begin_backup`, `:1763-1765`). This add-on is
  `backup: cold` (`addon/config.yaml:45`).
- **Restore.** An excluded file on disk is **deleted**: `_restore_data`
  removes the whole data folder and the whole config folder (`rm -rf`,
  `app.py:2018-2024`, `remove_data` = `supervisor/apps/utils.py:100-113`),
  then copies the backup's `data` and `config` in (`:2026-2035`). Any restore
  of the add-on — also on the same host, also a partial backup — therefore
  leaves no key, and the add-on starts at once when it was running
  (`:2067-2068`).
- **For the fix wave.** (1) The pattern is relative (`seal.key`, not
  `/data/seal.key`). (2) After a restore the add-on finds sealed databases
  without a key: it must refuse to start with a clear log line, never draw a
  new key over them. (3) The user can put a saved key back only where they
  can reach files: `/data` is not reachable from File editor or Samba, the
  add-on config folder is (`addon_configs/<slug>/`, as the `api_token`
  copy of decision 22). Decision 51 says "generated under `/data`" — owner
  question 5.

## Questions for the owner wizard

1. **Scope of the run-1 fix wave.** *Recommended:* every confirmed row with a
   fix, lows and notes included, with the guard table above (as decisions
   20, 29, 37, 38), together with decisions 50–52 (#85, #84, #97); upstream
   rows become issues (conc-42 + adpt-43 one go-fabric issue; adpt-85 a
   comment widening go-fabric#674 or a sibling; cfg-116 an s6-overlay note);
   then run 2. *Other:* the medium and the lows only. *Best architecture:*
   yes — a convergence run is cheapest when each wave leaves no owed guard
   and no known row behind (phase 3's sup-41 showed the cost of an owed
   guard).
2. **bound-83's fix shape.** *Recommended:* a byte budget per connection in
   one read loop both halves share (today `bconn.run` and `wsConn.run` are
   two copies): before a call's goroutine starts the reader takes
   `len(frame)` from a weighted budget (default about 32 MiB, one frame
   always admitted) and the call returns it when its handler ends — not
   after the decode, since V3 shows the call holds `req.Args` for its whole
   run. Over the budget the reader stops reading (backpressure, nothing
   closed). Decision 33's reply ceiling bounds the other direction (unread
   replies, overflow closes); together a connection holds at most budget +
   reply ceiling. `/ws` gets the same rule with a `docs/protocol.md`
   difference line (matterjs-server has none), and `DefaultMaxConnections`'
   comment states the real product (32 × (budget + ceiling)). *Other:*
   (b) decode before queueing — does not bound: the decoded value is as
   large, and SR-P1-bound-84 moved `declare`'s decode under `declMu` for
   exactly this; (c) a smaller `MaxInFlight` or read limit — cuts
   legitimate concurrency and still multiplies. *Best architecture:* yes —
   one rule at the door in the one shared type, as decision 33 did for
   replies; a budget a well-behaved client never reaches costs Home
   Assistant nothing.
3. **conc-42 (SR-P3-conc-144's cause).** *Recommended:* a go-fabric issue —
   a facade read that builds the snapshot, moves the gate and tells the
   observers when it moved, under `emitMu`, returning the snapshot (with
   adpt-43: the build inside `emitMu`); `get_network_topology` answers
   through it, so what a client holds is what the gate compares against;
   ahead of matterjs-server (a `docs/protocol.md` line); a server follow-up
   issue; V10 the red test; the compat leg keeps `import_test_node` until
   the lift. *Other:* a server-side workaround (emit
   `network_topology_updated` from `remove_node` or after the answer).
   *Best architecture:* the go-fabric issue — the gate is go-fabric's; an
   event sent beside it races go-fabric's own emissions and leaves
   `lastHash` on a graph nobody was told, and `Changed()` alone cannot help
   (the rebuild still compares equal). Boundary rule (`CLAUDE.md`, decision
   14).
4. **Decision 49 and go-fabric#675 after adpt-40.** *Recommended:* amend
   decision 49: `commission_on_network` commissions through
   `Controller.PairDiscovered` with the backstop, the backstop lives in
   `pairOptions()` (so the pages' template carries it too, api-47), the
   passcode is checked with the arguments (`InvalidArguments`, a recorded
   difference) and `controller.ErrConfiguration` mapped; close go-fabric#675
   with a comment (its host need is met by `PairDiscovered` +
   `PairOptions.CommissionTimeout`, `controller.go:1142-1157`, `:1286-1310`
   at v0.33.0); no re-scope. *Other:* keep #675 open re-scoped to a doc line
   on `Registry.Commission` pointing at `PairDiscovered`; or keep the
   registry path and wait. *Best architecture:* yes — one pairing pipeline
   for `/ws` and the pages (attestation policy, trace, `pair.failures`, the
   bound), and an issue whose only host no longer needs it should not stay
   open.
5. **Decision 51: where the sealing key lives (from the Supervisor facts).**
   *Recommended:* the key in the add-on config folder (`/config/seal.key`,
   `addon_configs/<slug>/seal.key`), excluded with the relative pattern
   `seal.key`; the add-on refuses to start when sealed databases exist
   without the key; `DOCS.md`: save the key separately, and after any
   restore (same host included) copy it back into that folder before the
   add-on can start. *Other:* `/data` as decided — then a restored fabric
   can never be reopened by the user, since `/data` is out of their reach
   and every restore deletes it. *Best architecture:* the config folder —
   the exclusion is only useful if the user can put the key back, and the
   refusal keeps a missing key from silently forking the fabric.
