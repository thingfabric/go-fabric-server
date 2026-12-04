# Phase 4, run 2 — focused re-check and pre-merge read

- **Role:** re-checker (decision 66), brief `notes/briefs/2026-12-04-p4-r2-recheck.md`. **Model:** Opus (also the Fable read of the reference statements, owner rule 2026-11-24).
- **Code:** `7c58555` (review worktree HEAD `2a542a0` = notes only), baseline `08072b3`.
  Scratch worktree `~/.cache/server-p4r2/r/tree` at `7c58555` (removed when done);
  probe sources kept in `~/.cache/server-p4r2/r/` (`probes-saved/`, `e2e/*.sh`,
  `mut.sh`, `muts_a.sh`, `muts_b.sh`, `muts_b2.sh`, `muts_*.log`).
- **Pins read:** matterjs-server `0bd06f22` (`WebSocketControllerHandler.ts:1393-1440`,
  `ControllerCommandHandler.ts:2056-2101`); go-fabric `v0.33.0` module cache
  (`contract/status.go:1-30`, `endpoint/dispatcher.go:1500-1515`,
  `cluster/spec/write.go:76-88`, `node/aggregator.go:455-463`, `:688-694`,
  `:886-925`, `:1198-1215`, `:1466-1506`).
- **Baseline guards at `7c58555`:** `go vet ./...` exit 0; `go run ./script/citecheck`
  exit 0; `make test-addon test-scripts` exit 0; `go test ./protocol ./bridgeapi
  ./controllerapi ./internal/daemon` exit 0; `go test -race ./protocol` ok,
  `-race` on the two bridgeapi guards ok. Not run: lint, full `make race`,
  `make cover-check`, docker (A ran them on this tree; disk).

## 1. The fix diff whole (`git diff 08072b3 7c58555 -- . ':!notes'`, 39 files)

Read every hunk against the aspects. What holds:

- **`protocol/serve.go` admission** (`:104-166`): `try` takes the main share
  (slots and bytes, one frame always admitted at `held == 0`) before the lane;
  `wait` captures `freed` before `try`, and `give` changes the state and closes
  `freed` under `mu`, so no wake-up is lost; a frame admitted after ctx ended
  is given back (`:85-89`). Lane memory ≤ 16 × 64 KiB = 1 MiB, goroutines ≤
  64 + 16 per connection. Arrival order kept (the reader never reads past a
  parked frame). `-race` clean.
- **Keepalive while parked** (`protocol/conn.go:290-296`, `:551`): `parked` set
  only around `a.wait`, read under `c.mu`. Replies never block a handler
  (`SendReliable` `conn.go:303-316` queues or terminates on the ceiling), so a
  park ends when a call returns: `/bridge` sets wait on `declMu` (bounded by the
  declaration, ≤ ~8 min at 8192 devices), `/ws` calls by go-fabric's interaction
  bounds and `CommissionBackstop` (15 min); a host-waiting handler is bounded by
  `ResultTimeout`. After the park the reader reads, a dead peer is then found by
  three unanswered pings. Bounded by the server's own calls: yes.
- **leak-203** (`guard.go:290-334`, `run.go:362-376`, `:633-648`): no write in
  `bridgePasscode`; one write after `startHalf`, under `seal.files()` (the key
  the store proved), clear only without a key; the `passcode_drawn` and
  `seal.sealed` lines follow the write. Measured end to end (e2e step 1:
  `passcode_drawn` then `seal.sealed file=…/bridge-credentials.json`).
- **seal-200** (`sealkey.go:308-339`): `os.ReadDir` + `.db` suffix; every store
  of the daemon is top-level (`nodes.go:57`, `:74`, `run.go:506`), as the glob was.
- **conc-240** (`api.go:302-309`, `:418-425`): nothing is bound between the CAS
  and `sealAtRest`, so the reset is safe. `Shutdown` may now return while the
  cache loop (`cache.go:334-353`) still runs a refresh; that is the ctx contract
  and the loop ends on `s.stop` — checked, no row.
- **conc-313 / test-311** (`nodes.go:229-235`, `registry.go:320-324`, `:408-410`,
  `run.go:621`, `:714-716`): checks under `r.mu`; the seam is swapped and
  restored as `serveAPI` is (no parallel test in the package touches it).
- **wire-340** (`cmd_commission.go:225-262`, `:524-549`): no behaviour change
  without `ip_addr` (`seen` stays empty when `want` is invalid); with it, the
  announcing device wins in any round, else `found[0]` of the last non-empty
  round at the window's end. See SR-P4-wire-362.
- **leak-206 round 2** (`run.go:714-746`): Info only in source mode beyond
  loopback; token mode keeps the warning; the token is in no line.
- **`script/run.sh`** and **`check-protection.sh`**: task 2 and the bite table.
- **Commits** (task 8): every A commit builds and vets.

New rows: below (360–365). No high, no medium.

## 2. The medium end to end (SR-P4-seal-201)

**V1 re-run through the real `run.sh` and the real daemon** (`e2e/v1.sh`: the
sed'ed `run.sh` of `run_test.sh`, a stub bashio, the daemon built from
`7c58555` run for 12 s per start, `seal_databases=true`):

| Step | Output line |
| --- | --- |
| 1 first sealed start, bridge on | `seal.key=90b5eab3`; `bridge.passcode_drawn`, `seal.sealed file=…bridge-credentials.json` |
| 2 `seal.key.new`=d, bridge off | `seal.rotated store=…fabric-server.db`; `seal.previous_kept`; `seal.key=dddddddd seal.key.previous=90b5eab3` |
| 3 later start, bridge off | `WARN: …seal.key.previous is still there…`; `previous_kept` |
| 4 **second rotation** (`seal.key.new`=e) | **`run.sh status 1`**, `NOK: The last rotation has not finished…`; files `seal.key=dddddddd seal.key.previous=90b5eab3 seal.key.new=eeeeeeee` (**unchanged**, no daemon) |
| 5 `seal.key.new` moved away, bridge on | `seal.rotated store=…bridge.db`, `seal.previous_removed` |
| 6 rotation to e, bridge on | both stores `rotated`, `previous_removed`; `seal.key=eeeeeeee` |
| 7 later start | `listening`, no seal line |

**The other states** (`e2e/v1b.sh`, same harness): an interrupted start between
the renames (no `seal.key`, `seal.key.previous`=d, `seal.key.new`=f) → `Finishing
an interrupted rotation`, both stores `rotated`, `previous_removed`,
`seal.key=ffffffff`. A **restore** of a backup taken mid-rotation (`rm -rf` of
`/data` and `/config`, then the copy, as Supervisor `2026.12.0` does), bridge
off → warning, `previous_kept`; bridge on → `previous_removed`. `seal.key` lost
beside `seal.key.previous` → `NOK: The seal key … is missing beside
seal.key.previous: put the saved key back…`, nothing drawn; key put back →
rotation finishes. `seal_databases` off with the mark → refused.

**Every state** (K = `seal.key`, P = `.previous`, N = `.new`, D = `.draw`; read
from `run.sh:97-158`):

| State | Result | Loss? | Way out named? |
| --- | --- | --- | --- |
| N, K, no P | validated (N 64 hex, K 64 hex, N ≠ K), `mv K P`, `mv N K`, rotate | no | — |
| N, K, P | refused, all unchanged (`:109`) | no | yes (message + DOCS) |
| N, no K, P (interrupted) | `mv N K`, rotate (`:114-117`) | no | — |
| N, no K, no P | refused (`:119`) | no | yes ("name it seal.key") |
| N malformed / N = K / N = P | refused before any rename (`:107`, `:111`, `:116`) | no | yes |
| no N, P, K | warning, rotation continues (`:124-131`, `:147-151`) | no | yes |
| no N, P, no K | refused, nothing drawn (`:127`, B's addition) | no (a draw would orphan the rotated stores) | yes ("put the saved key back"; a new key via `seal.key.new` also leads out) |
| no N, no P, no K, mark | refused (`:133-134`) | no | yes |
| no N, no P, no K, no mark | drawn via D, `mv D K` (`:136-143`) | no | — |
| leftover D | overwritten by the next draw (`>`), never read | no | — |
| option off, mark | refused (`:156-157`) | no | yes |
| bridge off during a rotation | `previous_kept` (`bridge.db did not open`), P kept | no | yes |
| a crash between the two `mv`s | rename(2) atomic in one folder; each persisted state is one of the rows above | no | — |

B's additions judged: the refusal of a missing K beside P is right (a draw would
seal the rest under a key the rotated stores are not under); the resume is right
and reachable only from an interrupted start (or a user who deleted K, where the
daemon then refuses the stores under neither key — no further loss); `.draw` is
correct but unobservable (see SR-P4-test-361).

**No path loses the only key of a store.** One path sticks with no way out the
docs name: SR-P4-seal-365 (note).

## 3. V2/V3, V6, B's P5 at `7c58555`

| Probe | Output line | Verdict |
| --- | --- | --- |
| V2 (S's P4) | `plain`, `fabric[prod]`, `a*b`: `unproven=["bridge.db did not open in this start"] previous file removed=false` | fixed (was `unproven=[] removed=true` for the bracket) |
| V3 (`TestVGlobRunRotation`) | `plain: kept=true removed-line=false k1 gone=false`; `fabric[prod]: kept=true removed-line=false k1 gone=false` | fixed |
| V1 daemon form (S's P3) | `rotation 1 kept: true`; second rotation refused by the daemon only as before — the guard is `run.sh` (§2) | as designed |
| V6 short (`TestRParkShort`: Keepalive 200 ms, a real 1024-device declaration, 90 sets) | `declaration answered after 6.913s (<nil>), 90 sets answered (0 errors); connection open` (park ≈ 6.6 s ≫ 3 × 200 ms) | 281 fixed |
| B's P5 as written (budget 1 MiB, two 600 KiB sets, then `result`) | `budget 1 MiB: … answered after 2.001s: context deadline exceeded`; `budget 64 MiB: … after 1ms` | stays red **by design** (A's difference 1: the result is behind the parked second set; arrival order). Accepted: at the defaults the bytes are not the reachable cause (verifier, C 3) |
| 280 at the defaults (`TestRLaneConsumedBySets`, 64 slots, held `declMu`) | `63 … answered=true`, `64 … true`, `79 … true`, **`80 … answered=false after 2s`**, `100 … false` | fixed for the stated case; see SR-P4-conc-360 |

## 4. Bite table (each part reverted alone in the scratch tree)

| # | Part reverted | Test | Result (line) |
| --- | --- | --- | --- |
| A1 | lane (`try`'s second case) | `TestServeSmallFrameLane` | RED both subtests, `timed out waiting for a small frame answered behind the full share` |
| A1b | lane | `TestResultAnsweredBehindFullShare` | RED both, `context deadline exceeded` |
| A2 | lane bound `a.small < a.smallSlots` | `TestServeSmallFrameLane` | RED `2 small frames answered with the lane full; want 1` |
| A3 | `case c.queued, c.parked` → `c.queued` | `TestServeParkedReaderKeepsConnection` | RED `the connection was terminated while the reader was parked…` |
| A3b | `c.setParked(true)` removed (mine) | same | RED (same line) |
| A4 | write restored in `bridgePasscode` | `TestDrawnPasscodeWrittenOnceTheStoreOpened` | RED `the node's port taken: … (sealed=false, <nil>)` |
| A5 | `passcodeDrawn` out of Run's condition | same | RED `after a start without a key that served: … no such file or directory` |
| A6 | glob restored in `unproven` | `TestSealKeyPreviousRemove` | RED `a store under …/fabric[prod] that did not open: previous file stat …: no such file` |
| A7 | `s.started.Store(false)` | `TestStartAgainAfterAFailedStart` | RED `controllerapi: already started` |
| A8 | `select` on ctx in `Shutdown` | `TestShutdownHonoursContext` | RED `Shutdown still blocked 5 s after a context of 200 ms` |
| A9 | re-check `s.pending[id] != p` | `TestResultAnsweredOnce` | RED `2 accepted, 2 outcomes sent; want 1 and 1` |
| A10 | M1 `r.bounded` → plain 30 s | `TestStopBoundedWhileADeleteRuns` | RED `…/a_reset_that_honours_its_context: the Delete the daemon's stop cancelled reset the node to its end` |
| A11 | M2 `lockWithin` → `r.mu.Lock()` | same | RED `…/a_reset_that_hangs: stopAll under a 200ms teardown budget took 3.04s` |
| A12 | M3 Run's `life.stopping()` | `TestRunMarksTheLifecycleStopping` | RED `Run's stop after a failed listener left the nodes' lifecycle running` |
| A13 | `Delete`'s `stopped()` | `TestRegistryRefusesAfterStopping` | RED `Delete after the stop began: <nil>, 1 resets` |
| A14 | `Create`'s `stopped()` | same | RED `Create after the stop began: "hall" <nil>` |
| A15a | `return seen` → `nil` | `TestCommissionOnNetworkAddressPreferred` | RED `ip_addr 192.0.2.7: error 1: … no commissionable device answered` |
| A15b | `dev = &found[0]` fallback | same | RED (same line) |
| A16 | link-local ignore | same | RED `ip_addr fe80::99: commissioned after 20.236s, want within 10s` |
| A17a | source branch → warning | `TestWarnPlainToken` | RED `… source "172.30.32.2": api false page true info false, want false false true` |
| A17b | source branch removed | same | RED `… page false info false, want false false true` |
| A17c | token-mode warning removed | same | RED `… admin true source "": … want false true false` |
| B1 | refusal while P exists | `run_test.sh` | RED `sealnew, second rotation: run.sh went on over a kept seal.key.previous` |
| B2 | the warning | same | RED `sealrotate: no warning…`, `sealnew, second start: no warning` |
| B3 | `mv K P` | same | RED `sealnew: seal.key.previous does not hold key b` |
| B4 | `mv N K` → `cp` | same | RED `sealnew: seal.key.new is there, want absent` |
| B5 | N validated | same | RED `sealnewbad: no refusal line` |
| B6 | N ≠ K | same | RED `sealnewsame: no refusal line` |
| B7 | N without K refused | same | RED `sealnewnokey: run.sh went on` |
| B8 | resume branch | same | RED `sealnewresume: status 1` |
| B9 | no draw beside P | same | RED `sealrotatedraw: no refusal line` |
| B10 | `rotated` flag | same | RED `sealnew: a warning in the rotating start` |
| **B11** | draw through `.draw` → `.new` (also → `${seal_new}`) | same | **GREEN** — claimed `case 7 … not 64 hex digits` does not reproduce |
| C1 | comment in the key pattern | `check-protection_test.sh` | RED `commented job key: status 2, want 1` |
| C2 | fail-closed rule | same | RED `unrecognised job line [  inline: …]: status 0, want 2` |
| C3 | `name:` comment strip | same | RED `commented job key, all required: status 1` |
| C4 | awk status `\|\| jobs=…` | same | RED `unrecognised job line […]: not shown` |
| **C5** | `^unrecognised job line: ` marker in the grep | same | **GREEN** — claimed `status 1, want 2` does not reproduce; the `(awk failed)` marker covers it (and vice versa: that one alone GREEN too; both removed → RED `status 1, want 2`) |

Every multi-part fix sampled whole by its parts above (lane: 3 parts + mine;
leak-203: 2; conc-240: 2; conc-110/313: 5; wire-340: 3; leak-206: 3; seal-201:
11; test-312: 5). **Failed bites: B11, C5** → SR-P4-test-361.

## 5. The lane (decision 67)

- **280 for the reachable case** (63 `set`s behind a running `declare`, then a
  `result`): **fixed** — measured with the defaults (`63 … answered=true after
  2ms`). The lane is size-keyed and the `set`s are small too, so the sets that
  cause the park also take the lane: with a running declare (one slot) a result
  waits again behind **79** pipelined sets (`80 sets behind a held declaration …
  answered=false after 2s`). The threshold moves from 63 to 79, the class stays:
  SR-P4-conc-360.
- **The reserve is bounded:** 16 calls of ≤ 64 KiB, ≤ 1 MiB per connection
  (`serve.go:20-31`, `:131-133`); with the 32-connection cap ≈ 32 MiB more in
  all; `DefaultMaxConnections`' comment says 65 MiB per client (correct).
- **Keepalive suspension cannot keep a dead peer forever:** `parked` covers only
  `a.wait`; a park ends when one of the server's own calls returns (§1), each
  bounded; the first read after it and three pings find a dead peer. The ready
  wait is not covered (A's difference 2): every `ready()` comes after an
  in-memory preamble (`cmd_camera.go:297-316`, `:530-547`,
  `camera_events.go:384-417`), so not reachable for ≥ 3 intervals. Agreed.

## 6. Reference statements (read at the pins)

| Place | Statement | Verdict |
| --- | --- | --- |
| `docs/protocol.md:108` | "an IPv6 link-local `ip_addr` is ignored, as matterjs-server ignores one starting with `fe80` (`WebSocketControllerHandler.ts:1405-1406` at `0bd06f22`)" | **correct** — `:1405` the comment "Ignore fe80 addresses and better do generic discovery because could be from mobile devices", `:1406` `knownAddress: ip_addr && !ip_addr.startsWith("fe80") ? {ip, port: 5540} : undefined` |
| `docs/protocol.md:449-453` (difference line) | "matterjs-server commissions at the address first and falls back to discovery at once. An IPv6 link-local address is ignored by both." | first sentence **correct** (`ControllerCommandHandler.ts:2088-2101`: `#commissionAtAddress`, on `UnreachedAddressError` "discovering the device instead"; "at once" = after the failed attempt, no search window); second **imprecise**: matterjs-server ignores the string prefix `fe80` (`:1406`, case-sensitive, not `fe81…febf`), here fe80::/10 (`cmd_commission.go:236`) — SR-P4-doc-363 (nit) |
| `docs/by_design.md` B16 (`:83-92`) | the `fe80` rule (same cite) and "commissions at the address first and falls back to discovery (clone `ControllerCommandHandler.ts:2058-2101`)" | **correct** (`:2058-2081` `#commissionAtAddress`, `:2083-2101` the fallback) |
| `controllerapi/cmd_commission.go:232-238` | "matterjs-server ignores an ip_addr starting with fe80, 'could be from mobile devices' (…:1405-1406 at 0bd06f22)" | **correct** |
| `docs/protocol.md:815-822` | "a `status` of 0 is answered FAILURE, as go-fabric answers every error (`contract/status.go:21-22` at v0.33.0: an error never answers Success)" | **correct** — `status.go:21-22` "A StatusError with status / 0 (Success) answers FAILURE: an error never answers Success."; implemented at `endpoint/dispatcher.go:1509-1511` and `cluster/spec/write.go:83-85` |
| `bridgeapi/hooks.go:30-34` | "status 0 FAILURE (contract/status.go:21-22 at v0.33.0 …)" | **correct** (same lines; `hooks.go:72` passes 0–255 on as `StatusError`) |
| `bridgeapi/declare.go:114-123` | `node.Aggregator.Batch → Partition.Batch, node/aggregator.go:691`; `Batch.Add (:890)` looks the key up linearly and checks every served endpoint's surface (`servesExceptAtLocked, :1490`) | **correct** — `:459-461` Aggregator.Batch → Partition(Scope).Batch; `:691` `func (p *Partition) Batch`; `:890` `func (b *Batch) Add`, which calls `findLocked` (`:311-313`, `slices.IndexFunc`) and `collidesLocked` (`:1198`) → `servedOfLocked` (`:1476-1478`) → `servesExceptAtLocked` (`:1490`, every partition × endpoint × `surfaceEntries`). The timings are V4/V7's (measured); "quadratically" fits 1024 → 2048 (×4.2) |
| citecheck | `go run ./script/citecheck` | **exit 0** |

## 7. Docs and changelog (every added sentence)

- `docs/operations.md:326-334` (drawn passcode held in memory, written once
  the store opened, sealed, clear only without a key) — matches `run.go:633-648`. ✓
- `docs/operations.md:397-406` (one retire criterion `previous_removed`;
  `previous_kept` names the reason; per-store lines no criterion, "a store of a
  half that is off logs neither") — matches `sealkey.go:346-373`; measured (e2e
  step 2 logs nothing for `bridge.db`). ✓
- `docs/operations.md:709-714` (source mode: one info line
  `fabricserver.web.token_to_source`) — matches `run.go:735-745`. ✓
- `docs/protocol.md:305-309`, `:317-331` (keepalive, lane, 65 MiB) — match the
  code; "while the server does not read" also covers the ready wait, unreachable
  (§5). ✓
- `docs/protocol.md:108`, `:449-453`, `docs/by_design.md` B16 — §6 (nit 363).
- `addon/DOCS.md:143-148` (`api_token`, `options.json` in clear) ✓;
  `:168-190` rotation steps — match `run.sh`; "Never rename or remove the key
  files by hand" contradicts the refusal texts (SR-P4-doc-364, nit); the stuck
  case of 365 not named.
- `addon/translations/{en,de}.yaml` ✓; `addon/CHANGELOG.md` Unreleased line ✓.
- `deploy/systemd/fabric-server.service:34-47` comment ✓ (V8 for
  `LoadCredential=`; the key creation measured by B in a user unit).
- `changelog.md` (all in `[Unreleased]`, `:7`): ✓ except `:306-312` "so a
  bridge host's `result` is answered while its `set`s wait for a `declare`" —
  unconditional, true only below 79 waiting sets (SR-P4-conc-360's fix).
- No historical record edited: `docs/reports/` untouched, `changelog.md`
  released sections (`:606` on) untouched, `notes/` only the decisions append.
- **Open: cfg-205's `docs/operations.md` paragraph** (decision 71) is not in
  `7c58555` — it waits for the owner's root run (A's Round 2).

## 8. Commits

`go build ./... && go vet ./...` per commit in the scratch tree: `7da0e5d`,
`b347e7a`, `9dbebdc`, `313a78c`, `d2a3fd8`, `0dd552c`, `c199a63`, `59fdc16`,
`7c58555` — **all build=0 vet=0**. (B's commits change no Go.)

## New rows

| ID | Sev. | Class | `file:line` at `7c58555` | Claim | Measured / inferred | Fix |
| --- | --- | --- | --- | --- | --- | --- |
| SR-P4-conc-360 | **low** (should-fix; as 280) | residual of 280 | `protocol/serve.go:131-133`; `bridgeapi/conn.go:40-43`; `changelog.md:310-312` | The lane is keyed on size, so the small `set`s that park the reader also fill it: behind a running declare a `result` waits again once 79 `set`s are pipelined (64 slots − the declare + 16 lane). 280's reach moves from ≥ 63 to ≥ 79 pipelined requests; the class (a pipelining host during a long declaration) stays; nothing lost (TIMEOUT to the controller) | **measured** `TestRLaneConsumedBySets`: `79 … answered=true`, `80 … answered=false after 2s` | Accept the threshold as decision 67's shape and state it: the changelog bullet conditional ("while fewer than 16 small requests wait past the slots"), `docs/protocol.md` and `bridgeapi/conn.go` name the 79; the duration's root is bound-341 (go-fabric). A half-side classifier would be decision 67's rejected alternative (c) — owner question only if the threshold is not accepted |
| SR-P4-test-361 | nit | a guard that cannot bite | `script/run.sh:136-142`; `script/check-protection.sh:45-48`; `held/phase-4-r2-fix-B.md` bite tables | Two of B's per-part bite claims do not reproduce: `.draw → .new` keeps `run_test.sh` green (a `seal.key.new` beside a missing `seal.key` is refused at `:119` before the draw, so the draw's name is unobservable); the `unrecognised job line` marker alone keeps `check-protection_test.sh` green (the `(awk failed)` marker covers it, and vice versa) | **measured** (B11, C5, C5b green; C5c both → `status 1, want 2`) | Correct the report's table: `.draw` = defensive, no bite possible; the two markers = one part ("both markers") |
| SR-P4-wire-362 | note | wire / UX | `controllerapi/cmd_commission.go:257-259`, `:527-531` | With an `ip_addr` the filter's device does not announce, the fallback comes only at the window's end — 3 min by default (`PairTimeout`, `api.go:221-222`), the length of a 180 s commissioning window another admin opened, which may close meanwhile; matterjs-server falls back right after the failed attempt at the address | inferred | Bound the preference: fall back once a round found the filter's device without the address (one more round, ≈ 4 s), not at the window's end; the docs' "at the window's end" to match |
| SR-P4-doc-363 | nit | docs vs pin | `docs/protocol.md:453` | "An IPv6 link-local address is ignored by both": matterjs-server ignores the string prefix `fe80` (`WebSocketControllerHandler.ts:1406` at `0bd06f22`), the server fe80::/10 (`cmd_commission.go:236`; A's difference 6) | read | "ignored here (fe80::/10), as matterjs-server ignores one starting with `fe80`" |
| SR-P4-doc-364 | nit | docs vs code | `addon/DOCS.md:189` | "Never rename or remove the key files by hand" while `run.sh`'s refusals ask for exactly that (`:109` move `seal.key.new` away, `:116` rename `seal.key.previous` back, `:148` remove `seal.key.previous`) | read | "…by hand, except as a refusal of the add-on says" |
| SR-P4-seal-365 | note | rotation stuck, no way out | `internal/daemon/sealkey.go:313-321`; `registry.go:431-437`; `script/run.sh:109`, `:129`; `addon/DOCS.md:180-190` | A store no half names (an orphan `bridge-<key>.db`, e.g. a registry Delete whose `removeStore` failed after `nodes.json` was saved) keeps `seal.key.previous` on every start; an add-on user cannot remove files in `/data`, so every start warns and every new rotation is refused, and neither the warning nor DOCS names a way out. No key is lost (the refusal is the safe side) | **measured** (`e2e/v1c.sh`: an orphan store → `previous_kept` on every start, the next rotation `NOK: The last rotation has not finished`) | DOCS names the case (the `previous_kept` reason names the file) and the way out; better: the registry removes a deleted node's store again at start (an orphan `bridge-*.db` without a `nodes.json` entry), so the rotation can finish |

## Convergence verdict

**Phase 4 can close after the wave.** The medium **SR-P4-seal-201 is fixed**:
`run.sh` refuses a rotation over a kept `seal.key.previous` (V1 through the real
`run.sh` and daemon: `status 1`, every file unchanged), every state of the four
key files × bridge on/off × `seal_databases` on/off, an interrupted start and a
restore keep every store's key; its guard bites (B1, and B2–B10). Every other
row of run 2 is fixed with a guard that bites (A1–A17), or justified (B's P5 as
written: arrival order, accepted). The wave introduced **no high and no
medium**: one low (conc-360, the lane's residual threshold), one nit on the bite
tables (test-361), and four notes/nits (362–365).

What remains, none of it high or medium: cfg-205's `docs/operations.md`
paragraph (decision 71, after the owner's root run); the rows 360–365 (fix in
a follow-up or accept on record); bound-341 upstream (go-fabric issue).
