# Phase 4, run-2 fix wave — implementer A

- **Role:** implementer A (brief `notes/briefs/2026-12-04-p4-r2-fix.md` §A). **Model:** Opus.
- **Branch** `review/p4-r2`, baseline `50d2495` (code `08072b3`); B's
  commits interleave (`7c19702`, `8ce25e9`, `f3c5569`, `9619223`).
- **A's commits:** `7da0e5d`, `b347e7a`, `9dbebdc`, `313a78c`, `d2a3fd8`,
  `0dd552c`, `c199a63`, `59fdc16`.
- **Red first:** each guard below was red at `08072b3` by the verifier's or
  the unit's measurement (V6, B's P5/P7, D's D1–D3/M1–M3, C's P5, S's P4/V2)
  and is red again with its fix part reverted (the bite tables). No probe
  was committed as-is; each is folded into the package's test files under
  a descriptive name.

## Rows

### SR-P4-conc-280, SR-P4-conc-281 — `7da0e5d`

`protocol.Conn.Serve`: one admission gate (`admission`: slots, byte
budget, and a small-frame lane past both — `SmallFrameLimit` 64 KiB,
`SmallFrameSlots` 16, keyed on the size only). The reader marks the
connection parked (`Conn.setParked`) while it waits for admission;
`onKeepalive` resets the count while parked, as in queued mode (pings
still go out, for proxies). Comments corrected: `serve.go` (Serve's doc),
`transport.go` Ping, `bridgeapi/conn.go` run, `controllerapi/api.go`
`DefaultMaxConnections` (≈ 65 MiB per client now); `docs/protocol.md`
backpressure paragraph and the keepalive sentence.

| Guard | Bite line |
| --- | --- |
| `protocol.TestServeSmallFrameLane` (slots full; budget full) | lane removed: `timed out waiting for a small frame answered behind the full share` |
| `protocol.TestServeParkedReaderKeepsConnection` (real WebSocket pair, Keepalive 100 ms, 1 slot, open after 2 s, serves after) | parked case removed from `onKeepalive`: `the connection was terminated while the reader was parked and the peer answered every ping` (0.40 s) |
| `bridgeapi.TestResultAnsweredBehindFullShare` (B's P5: slots full with `MaxInFlight: 2`; budget full with 600 KiB) | lane removed: both subtests `a result behind waiting sets: context deadline exceeded` |

| Part reverted alone | Red test |
| --- | --- |
| the small-frame lane (`try`'s second case) | `TestServeSmallFrameLane` (both), `TestResultAnsweredBehindFullShare` (both) |
| the lane's bound (`a.small < a.smallSlots`) | `TestServeSmallFrameLane`: `2 small frames answered with the lane full; want 1 (the lane is bounded)` |
| keepalive while parked (`case c.queued, c.parked`) | `TestServeParkedReaderKeepsConnection` |

### SR-P4-leak-203 (+ seal-310) — `b347e7a`

`bridgePasscode` no longer writes a drawn passcode; Run writes
`bridge-credentials.json` once, right after the default node's start
(`startHalf`, the store opened) — sealed under the key the store proved,
in clear only without a key; the `passcode_drawn` log moved there.
`docs/operations.md` (Sealing at rest) and the comments to match.

| Guard | Bite line |
| --- | --- |
| `internal/daemon.TestDrawnPasscodeWrittenOnceTheStoreOpened` (D1: sealed start, node's UDP port taken / `--vendor-id` refused → no file; sealed start that serves → sealed; keyless start that serves → clear) | write restored in `bridgePasscode`: `the node's port taken: bridge-credentials.json after a failed sealed start (sealed=false, <nil>)` |

| Part reverted alone | Red test |
| --- | --- |
| no write in `bridgePasscode` | `TestDrawnPasscodeWrittenOnceTheStoreOpened` (line above) |
| `passcodeDrawn` in Run's write condition | same test: `after a start without a key that served: … no such file or directory` |

### SR-P4-seal-200, SR-P4-doc-202 — `9dbebdc`

`unproven` lists `--storage-path` with `os.ReadDir` (suffix `.db`), no
glob. `docs/operations.md` rotation: one retire criterion —
`--seal-key-previous-remove` and `fabricserver.seal.previous_removed`;
`previous_kept` names what still needs the key; the per-store lines are
no criterion.

| Guard | Bite line |
| --- | --- |
| bracket case (`fabric[prod]`) in `TestSealKeyPreviousRemove` | glob restored: `a store under …/fabric[prod] that did not open: previous file stat …: no such file or directory, log … fabricserver.seal.previous_removed` |

One part (code) plus the docs; the docs half is review-only.

### SR-P4-conc-240 — `313a78c`

`Start` resets `started` when `sealAtRest` fails (nothing bound yet);
`Shutdown` waits for the loop only within ctx. Harness gets
`envOptions.beforeStart` (runs with the harness Start's arguments).

| Part reverted alone | Red test |
| --- | --- |
| `s.started.Store(false)` | `controllerapi.TestStartAgainAfterAFailedStart` (sealstart_test.go, C's P5 shape): `controllerapi: already started` |
| `select` on ctx around `<-s.loopDone` | `controllerapi.TestShutdownHonoursContext` (internal, started without a loop): `Shutdown still blocked 5 s after a context of 200 ms` |

### SR-P4-test-282, SR-P4-test-311, SR-P4-conc-313 — `d2a3fd8`

`bridgeapi.TestResultAnsweredOnce` (P7). `nodeLifecycle.stopped()`
(nil-safe); `erase`, `Delete` and `Create` refuse once stopping. Seam
`lifecycleCreated` in `run.go` for the Run-level check.

| Part reverted alone | Red test |
| --- | --- |
| bound-84's re-check `s.pending[id] != p` | `TestResultAnsweredOnce`: `two results for one event: 2 accepted, 2 outcomes sent; want 1 and 1` |
| M1: `Delete`'s `r.bounded` → plain 30 s timeout | `TestStopBoundedWhileADeleteRuns/a_reset_that_honours_its_context`: `the Delete the daemon's stop cancelled reset the node to its end` |
| M2: `stopAll`'s `lockWithin` → `r.mu.Lock()` | `TestStopBoundedWhileADeleteRuns/a_reset_that_hangs`: `stopAll under a 200ms teardown budget took 3.04s` |
| M3: Run's `life.stopping()` removed | `TestRunMarksTheLifecycleStopping` (serve failure, Background ctx): `Run's stop after a failed listener left the nodes' lifecycle running` |
| conc-313: `Delete`'s `stopped()` check | `TestRegistryRefusesAfterStopping` (D3): `Delete after the stop began: <nil>, 1 resets; want refused, none` |
| conc-313: `Create`'s `stopped()` check | same: `Create after the stop began: "hall" <nil>; want refused` |

(The erase half of conc-110 keeps `TestStopBoundedWhileAnEraseRuns`.)

### SR-P4-wire-340 — `0dd552c`

`discoverUntil` waits for a device announcing `ip_addr` within the
window and answers the last round's filter devices at its end; the
command takes the announcing one, else the first; an IPv6 link-local
`ip_addr` (fe80::/10) is ignored (matterjs-server: string prefix `fe80`,
`WebSocketControllerHandler.ts:1405-1406` at `0bd06f22`, read by me at
the pin). `docs/protocol.md` (row and difference line) and `by_design.md`
B16 (now "prefers, it does not dial").

| Part reverted alone | Red test |
| --- | --- |
| the fallback (seen devices / first found) | `TestCommissionOnNetworkAddressPreferred/an_address_no_device_announces`: `error 1: Commissioning failed: controller: no commissionable device answered` |
| the link-local ignore | `…/a_link-local_address_no_device_announces` (`fe80::99`, window 20 s): `commissioned after 20.21s, want within 10s` |

No positive "the announcing device wins over another" test: fabrictest
hands out only `fe80::<index>` addresses, which are now ignored.

### SR-P4-bound-341 — `c199a63`

`MaxDeclaredDevices`' comment: one go-fabric batch per declaration
(`Aggregator.Batch` → `Partition.Batch`, `node/aggregator.go:691` at
v0.33.0), quadratic (`Batch.Add` `:890`, `servesExceptAtLocked` `:1490`),
1024 ≈ 4 s, 2048 ≈ 18 s, 8192 ≈ 8 min under `declMu`. Issue draft below.

### Notes — `c199a63`

- **err-241:** `invalidPasscode`'s comment says it is dead since decision
  64 (one rule) and goes with go-fabric#679's lift.
- **doc-242:** `PairOptions`' doc names `CommissionBackstop`.
- **doc-283:** `docs/protocol.md` "The status of a refusal" and
  `bridgeapi/hooks.go`: status 1–255 as given, 0 → FAILURE
  (`contract/status.go:21-22` at v0.33.0).
- **leak-206:** `warnPlainToken` warns `fabricserver.web.plain_http` also
  for `--web-admin-source` with a token on a non-loopback `--web` (own
  reason text, `admin_source` attr). `TestWarnPlainToken` cases (source
  on `0.0.0.0` → warns; loopback; no token). Bite: branch removed →
  `web "0.0.0.0:8080" admin false: api false page false, want false true`.
  `docs/operations.md` (`--web-admin-source` paragraph).

### Paperwork — `59fdc16`, citations in `0dd552c`/`c199a63`

Changelog Unreleased: the sealing bullet (leak-203), the
`--seal-key-previous-remove` bullet (seal-200), the add-on rotation bullet
replaced with B's text, the decision-63 bullet (leak-206), the
request-budget bullet (lane, keepalive, new exported names); Changed:
wire-340 and B's systemd line; Fixed: conc-313, conc-240 (Go API), B's
check-protection line. `citecheck -update`: +`WebSocketControllerHandler.ts:1405-1406`,
`contract/status.go:21-22`, `node/aggregator.go:691`, `:890`.

### Item 9 (cfg-205 docs paragraph) — left out

`held/phase-4-r2-fix-B.md` reports the recipe **not run** on a systemd
host as root (only `systemd-analyze verify`); per decision 69 the
`docs/operations.md` paragraph is not written.

## Guards (HEAD `59fdc16` before and after)

- `exit 0 make ci` (incl. lint, citecheck, test-addon/test-scripts as the Makefile chains them)
- `exit 0 make race`
- `exit 0 make test-386`
- `exit 0 make cover-check`
- `exit 0 make fuzz-smoke`
- `exit 0 make vuln licenses secrets` (gitleaks: `no leaks found`)
- `exit 0 make compat-python COMPAT_BRIDGE=1 COMPAT_REQUIRE_HA_PATH=1 PYTHON=~/.cache/venv-server-compat/bin/python` — `13 passed in 22.06s`. (Without `PYTHON` it fails on `No module named 'matter_server'`; without `COMPAT_BRIDGE=1` the HA-path check fails as `commission_*` etc. are not exercised — the reference bridge is a `go install`, no docker.)

Not run: `make release`, `make docker`, `make addon-image` (disk, no
docker builds per the brief).

## Differences from the brief

1. **The lane keeps arrival order.** A small frame read *after* a large
   frame the reader holds parked waits behind it (the reader does not read
   ahead). B's P5 as written (two 600 KiB sets under a 1 MiB budget, then
   the result) parks on the second set, so the result stays behind it;
   the bridgeapi guard's "budget full" case therefore uses one set filling
   a 600 KiB budget. At the defaults the slots, not the bytes, are the
   reachable cause (verifier), and the slot case is covered as P5's form.
   Reading ahead would break "what a frame registers is in arrival order"
   (`/ws` preambles).
2. **Parked = waiting for admission only**, not the wait for `ready()`:
   that part had no test that could bite (both halves call `ready` at
   once or after a short preamble).
3. **The drawn passcode is written right after the default node's start**
   (`startHalf`), where the reseal write already was: go-fabric's
   `node.Start` opens the store and advertises in one call, so "before the
   node advertises" has no hook here. A write failure stops the start
   (the node stops in the deferred teardown) as before.
4. **Seam `lifecycleCreated`** in `run.go` for M3 (D's suggested shape);
   `stopping()` matters only on the serve-failure path (Run's ctx cancels
   the lifecycle otherwise).
5. **Harness field `envOptions.beforeStart`** in `controllerapi` for the
   conc-240 guard; plus an internal `TestShutdownHonoursContext` for the
   ctx part (unreachable through the API once the reset is in).
6. **`fe80` → fe80::/10** (`Is6() && IsLinkLocalUnicast()`), a superset of
   matterjs-server's string prefix.
7. **make ci per commit:** `make ci` ran on the cumulative tree before
   the first four commits (tests green; one gofumpt/lint round fixed) and
   again before `d2a3fd8`…`59fdc16`; the commits were split by hunk from
   those trees, not re-run one by one.

## For the other implementer / the coordinator

- **Reference statements written by Opus** (CLAUDE.md wants a Fable read):
  the `fe80` sentence (`docs/protocol.md` row and difference line,
  `by_design.md` B16, `cmd_commission.go`), the status-0 sentence
  (`docs/protocol.md`, `hooks.go`) and the `aggregator.go` lines in
  `declare.go`. Each restates the verifier's fact note and was read at the
  pin by me; a Fable read of those five places before merge.
- **leak-206 in the add-on:** the add-on's `--web` is `172.30.32.1:8099`
  or `0.0.0.0:8099` with `--web-admin-source 172.30.32.2` and a token, so
  every add-on start now logs `fabricserver.web.plain_http` (the proxy is
  on the host, as S noted). See Questions.
- **go-fabric issue draft (bound-341), for the coordinator to file:**

  > **Title:** node: a batch's commit is quadratic in its device count
  > (Aggregator.Batch)
  >
  > **Why (the server's need):** go-fabric-server's `/bridge` `declare`
  > puts a host's whole device set into one `node.Aggregator.Batch`
  > (`bridgeapi/commands.go:254`), capped at 8192 devices. The batch's cost
  > grows quadratically: 256 devices 0.7 s, 512 1.4 s, 1024 4.2 s, 2048
  > 17.6 s, 8192 8 min 9 s (measured through `/bridge` at the defaults,
  > go-fabric v0.33.0). The server holds its declaration lock that long,
  > so every `set` of the host waits, and a pipelining host parks the
  > connection's reader for minutes.
  >
  > **Verified sources (v0.33.0):** `node/aggregator.go:459-461`
  > (`Aggregator.Batch` → `Partition.Batch`), `:691` (`Partition.Batch`),
  > `:890` (`Batch.Add`: `findLocked` per add, `collidesLocked`),
  > `:1490-1504` (`servesExceptAtLocked`: every partition × every endpoint
  > × `surfaceEntries`), `:311` (`findLocked`, linear),
  > `node/surface.go:286` (`surfaceEntries` → `Device.Spec` per call).
  > pprof (`~/.cache/server-p4r2/v/decl.prof` of the benchmark below):
  > `Aggregator.Batch` 41.8 % cum; `Batch.Add` → `servesExceptAtLocked` →
  > `surfaceEntries` → `device.(*Device).Spec`, `findLocked`
  > (`slices.IndexFunc`), `refuseLateCollisionsLocked`; GC ≈ 50 %.
  >
  > **Scope / shape:** an index of the served keys (and endpoint
  > surfaces) per batch, built once at the batch's start and updated per
  > Add/Remove; the collision check once per commit instead of per Add.
  > No facade change.
  >
  > **Benchmark to port:** the server's V4 (`TestVDeclareTime`, a real
  > declaration of n `OnOffLight` devices with 200-byte keys), as a
  > go-fabric benchmark of `Aggregator.Batch` with n = 256…8192.
  >
  > **Acceptance:** a 1024-device batch commits under a stated bound
  > (proposal: 1 s on the CI runner) and the cost is near-linear from 256
  > to 8192; the existing batch semantics tests (decisions 585, 718, 727)
  > unchanged.
  >
  > **What stays in the server:** `MaxDeclaredDevices` (8192) and its
  > comment; after the lift, a server test that a 1024-device declaration
  > answers within the bound (server follow-up issue).
  >
  > **Open questions:** whether `surfaceEntries` can be cached per
  > endpoint (it calls `Device.Spec` each time); whether the per-Add
  > collision answer (an error at the call) must stay per Add or may move
  > to the commit.

## Questions

1. **leak-206 vs the add-on:** keep the warning on every add-on start
   (the brief's wording), or skip it for the add-on's case (an admin
   source on the hassio network)? Recommended: keep it in the daemon and
   let `run.sh` pass nothing new; if the noise matters, a daemon rule
   "no warning when `--web-admin-source` is on the same /24 as `--web`"
   is a guess, not a proof — the add-on could instead bind `--web` to
   `172.30.32.1` only (it already does where it can).
2. **cfg-205's paragraph** waits for the root run of B's recipe
   (B's question 1).

## Round 2 — leak-206 per decision 70

- **Commit:** `7c58555` (on `a122d4a`). In source mode (`--web-admin-source`)
  with a token on a non-loopback `--web`: one Info line
  `fabricserver.web.token_to_source` (`web`, `admin_source`, reason) instead
  of `fabricserver.web.plain_http`; the warning stays for token mode
  (`--web-admin`) beyond loopback. `docs/operations.md` (`--web-admin-source`
  paragraph) and the changelog's decision-63 bullet rewritten to match.
- **Guard:** `TestWarnPlainToken` — new `info` column; source-mode cases on
  `0.0.0.0:8080` and `172.30.32.1:8099` (the add-on's) expect the info
  line naming the source and no warning; loopback source and no token
  expect neither.

| Part reverted alone | Bite line |
| --- | --- |
| source branch back to the warning | `web "0.0.0.0:8080" admin false source "172.30.32.2": api false page true info false, want false false true` |
| source branch removed | `… source "172.30.32.2": api false page false info false, want false false true` |
| token-mode warning removed | `web "0.0.0.0:8080" admin true source "": api false page false info false, want false true false` |

- **Guards (HEAD `7c58555` tree):** `exit 0 make ci` (lint `0 issues.`),
  `exit 0 make race`.
- cfg-205's paragraph still not written (the coordinator sends the
  measured lines).

## Round 3 — the focused re-check's rows 360–365

Commits (on `2a542a0`): `5e8f227`, `b167958`, `9b4a3dc`, `9e82138`, `c8ab800`.

| ID | Commit | Change | Bite line |
| --- | --- | --- | --- |
| conc-360 | `b167958` | Design kept (decision 67; a command-keyed lane is its rejected alternative c, and no size-keyed shape can tell a `result` from a small `set`). The threshold is stated: `docs/protocol.md`, `bridgeapi/conn.go`, `serve.go` and the changelog bullet — at the defaults a host pipelining ≥ 79 `set`s behind a running `declare` (63 slots + 16 lane) parks the reader; the duration's root is go-fabric#694 (bound-341) | docs only (the re-check's `TestRLaneConsumedBySets` measured 79/80 with the declare holding no slot) |
| test-361 | `5e8f227` | `check-protection.sh`: the redundant `^unrecognised job line: ` marker dropped; `(awk failed)` is the one check (awk exits 2 on such a line). `run.sh`: the `.draw` comment says defensive, no guard (a `seal.key.new` is refused before any draw). B's two table rows corrected in `held/phase-4-r2-fix-B.md` | `(awk failed)` removed → `FAIL: unrecognised job line [  inline: {runs-on: ubuntu-latest}]: status 1, want 2`; `.draw`: no bite possible (claim removed) |
| wire-362 | `9b4a3dc` | `discoverUntil`: once a round found the filter's devices without `ip_addr`, one more round, then those devices; docs (`protocol.md` row and difference line, B16, changelog) | `TestCommissionOnNetworkAddressPreferred` now counts Discover rounds (window 60 s): fallback reverted → `ip_addr 192.0.2.7: commissioned after 30 search rounds (1m0.264s), want 2`; fe80 heeded → `ip_addr fe80::99: commissioned after 2 search rounds (4.211s), want 1` |
| doc-363 | `9b4a3dc` | "fe80::/10 here, as matterjs-server ignores one whose string starts with `fe80`" in `protocol.md` (row, difference line), B16, changelog | docs |
| doc-364 | `9e82138` | `addon/DOCS.md`: never by hand "except as a refusal of the add-on says" (its steps named) | docs |
| seal-365 | `c8ab800` (+ DOCS in `9e82138`) | `nodeRegistry.removeOrphanStores`, called by Run after the registry has its lifecycle, before any registry node starts: a `bridge-<key>.db` (+ `-wal`/`-shm`/`-journal`) whose key `nodes.json` does not name is removed (`fabricserver.registry.orphan_removed`; `orphan_kept` on failure). `docs/operations.md` (Deleting a node), `addon/DOCS.md`, changelog | Run call removed → `TestOrphanStoresRemovedAtStart`: `bridge-ghost.db after a start: <nil>; want removed`; key check removed → `TestOrphanStoresKeepNamedNodes`: `the store of kitchen, named in nodes.json: … no such file or directory` |

**seal-365, why removal and not "not counted" or an option.** A
`bridge-<key>.db` is created by the registry only (`registryStore`), and
it outlives its `nodes.json` entry only where the registry itself dropped
the node: a Delete whose `removeStore` failed after the save (the node was
reset first — Delete returns before the save when the reset fails), a
Create rolled back (`_ = r.removeStore`), or a Create whose node could not
stop (stranded, never saved). Each is a removal the registry started;
finishing it at the next start is the same decision, later. "Not counted"
would retire the only key of a file that still exists (an unreadable
store left behind, silently); an add-on option would ask the user to judge
a file they cannot see. The one case this does not prove safe is an
operator replacing `nodes.json` alone with an older copy (stand-alone; the
add-on's restore replaces `/data` whole): the node then has no entry, so
it could not start anyway, and its removal is logged with the file name.
The `previous_kept` reason already names the file (`bridge-x.db did not
open in this start`); the add-on's generic warning points to it.

**Guards (HEAD `c8ab800`):** `exit 0 make ci` (lint `0 issues.`), `exit 0 make race`, `exit 0 make cover-check`, `exit 0 make test-addon`, `exit 0 make test-scripts`. cfg-205 paragraph still waiting for the owner's root run.

## Round 4 — seal-365 redone per decision 72 (tombstones)

**Commit:** `430d57f` (on `be6ee5f`; `c8ab800`'s code reverted in it,
history linear). `c8ab800`'s `removeOrphanStores` removed every
`bridge-<key>.db` `nodes.json` does not name — with `nodes.json` missing
(an empty registry) that is every bridge store: irreversible, the class of
seal-190. Gone.

**Shape.** `nodes.json` gets `"removing": [key, …]` (omitempty; a file
without it loads; a tombstone that is empty, `.`/`..`, holds a path
separator, repeats or names an entry is refused naming the file).
- `Delete` saves the entry's removal **and** the tombstone in one save,
  then removes the files, then clears the tombstone (a failing clear is
  logged, `tombstone_kept`, and the next start clears it).
- A rolled-back `Create` (start failed; save failed) removes its store
  only through `removeRecorded` (tombstone → files → clear); nothing is
  recorded where no store file exists (so a failed start still writes no
  `nodes.json`, `TestRegistryRefuses`). A stranded Create records the
  tombstone (if that save works) so the next start removes its store.
- `allocKey` skips tombstoned keys (a new node never gets a key whose
  removal is pending).
- Run, after `reg.sealAtRest()` (the key `nodes.json` is written under is
  proven), before `startAll`: `finishRemovals()` (only tombstoned keys;
  `removal_finished` / `removal_failed`), then for each `unnamedStores()`
  file a `fabricserver.registry.unnamed_store` warning and
  `seal.keep("<file> is named by no node and no removal in nodes.json (kept)")`,
  so `previous_kept` names it. Never removed.
- Docs: `docs/operations.md` (Deleting a node; Files row of `nodes.json`),
  `addon/DOCS.md` (the rotation paragraph: `removal_finished`,
  `unnamed_store` and what to do), changelog bullet rewritten.

| Test | Part reverted alone | Red line |
| --- | --- | --- |
| `TestStoresKeptWithoutNodesJSON` (Run, no `nodes.json`, `bridge-a.db`, `bridge-b.db`+`-wal`) | unnamed stores removed (c8ab800's shape, in Run) | `bridge-a.db without nodes.json: stat …: no such file or directory; want kept` |
| `TestUnnamedStoreNamedInTheReason` (Run with a rotation and `--seal-key-previous-remove`) | `seal.keep(…)` for unnamed stores | `previous_kept does not name the unnamed store: …` |
| `TestTombstoneFinishedAtStart` (Run, `{"nodes":[],"removing":["ghost"]}`) | `reg.finishRemovals()` call | `bridge-ghost.db with a tombstone after a start: <nil>; want removed` |
| `TestDeleteLeavesTombstoneWhenRemovalFails` (store path a non-empty directory; registry opened again, `finishRemovals`) | Delete without the tombstone in its save | `nodes.json after the failed removal: {Nodes:[] Removing:[]}; want no entry and the tombstone "kitchen"` |
| `TestRegistryLoadsWithoutTombstones` (old file; written without the field; malformed tombstones refused) | load requiring the field | `an old nodes.json: no removing` |
| same | tombstone validation | `removing [""]: <nil>; want refused naming the file` |

**Guards (tree committed as `430d57f`):** `exit 0 make ci` (lint `0 issues.`), `exit 0 make race`, `exit 0 make cover-check`. cfg-205 paragraph still waiting.

## Round 5 (rows 380–382)

**seal-380.** A tombstone is `{"key", "at"}` (`removal`; `at` RFC 3339
with nanoseconds, set by `withRemoval` whenever the tombstone is saved, the
node already stopped). `finishRemovals` lists the existing store files
(`storeFiles`: base, `-wal`, `-shm`, `-journal`, by Lstat): any modified
after `at` → kept, tombstone cleared, Warn `fabricserver.registry.tombstone_stale`
with `node`, `file`, `reason`; a file whose Lstat fails → files and
tombstone kept (`removal_failed`). Round 4's plain-string form loads
(`removal.UnmarshalJSON`) as `at` zero: every file counts as newer, so its
files are kept with the reason "the tombstone has no time"; without files
it is cleared as finished. Load validation unchanged (key form, repeats,
entry clash), now also for the object form. One addition the row did not
name: a stranded Create's node writes its store after its tombstone, so
without more the next start would keep it as stale; `stopAll` re-stamps a
stranded key's tombstone once `bridgeHalf.stop` (now returning whether the
stop worked) stopped the node, so the next start removes it as in round 4.
A failed stop leaves the old time (file kept: fail closed).
Docs: `docs/operations.md` (Deleting a node; Files row `"removing": [{"key", "at"}, …]`),
`addon/DOCS.md` (rotation paragraph), changelog seal-365 bullet extended.

Identity: mtime is kept. The node is stopped before `at` is taken, so its
files are not modified after it, and a later node of the key writes after
it; errors (clock ahead on a network FS, coarse kernel timestamps, a copy
that does not keep mtimes) make a file look newer, i.e. kept. Inode /
Windows file index is reused after a delete (ext4 reuses freely) and is not
portable in `os.FileInfo`; birth time is not in `os.FileInfo` on Linux and
most copies do not keep it; a mark inside the store is go-fabric's to
write (a facade question, not worth it for this residual). No better
portable identity found.

**test-381.** New tests: `TestTombstonedKeyNotReused` (probe), 
`TestCreateRollbackRemovesTheStore` (start writes `bridge-<key>.db`, then
fails), `TestCreateRollbackAfterAFailedSave` (first save fails, the
rollback's stop makes saves work again), `TestStrandedCreateTombstoned`
(same with the stop failing; then `stopAll`, reopen, `finishRemovals`).
Helpers `storeWriting`, `failingSave`.

**wire-382.** Comment at `discoverUntil` and protocol.md / by_design.md B16 /
changelog Changed bullet now say: the next round that finds devices of the
filter answers them; a round that finds none searches on; at the window's
end the first round's devices are answered. Behaviour unchanged. These
reword our own behaviour only (no reference fact moved); the by_design /
protocol lines carry matterjs-server statements that were not touched.

| Test | Part reverted alone | Result |
| --- | --- | --- |
| `TestStaleTombstoneKeepsTheReusedStore` (probe folded in), `TestTombstoneWithoutTimeKeepsTheStore` | mtime check in `finishRemovals` (round 4's behaviour) | red: the reused key's store removed |
| `TestTombstoneWithoutTimeKeepsTheStore` | the "no time" reason | red (`tombstone_stale … want it … saying the time is unknown`) |
| `TestRegistryLoadsWithoutTombstones`, `TestTombstoneWithoutTimeKeepsTheStore` | plain-string form in `UnmarshalJSON` | red (load refused) |
| `TestDeleteLeavesTombstoneWhenRemovalFails` | `at` not written | red (tombstone without its time) |
| `TestTombstonedKeyNotReused` | `allocKey`'s tombstone skip | red (`the tombstoned key kitchen was given again`) |
| `TestCreateRollbackRemovesTheStore` | `removeRecorded` after a failed start (:354) | red (store left) |
| `TestCreateRollbackAfterAFailedSave` | `removeRecorded` after a failed save (:369) | red (store left) |
| `TestStrandedCreateTombstoned` | the stranded `tombstone` (:366) | red (no tombstone) |
| `TestStrandedCreateTombstoned` | `stopAll`'s re-stamp | red (store kept as stale) |

An earlier form of the mtime check had `m.At.IsZero() ||` in the
condition; its mutation was green (a zero time is before every mtime), so
it was dropped and the zero case is now carried by the reason alone.

**cfg-205** (coordinator's addition after round 5; the measured lines in
`held/phase-4-r2-cfg205-root-run.md`). `docs/operations.md` "systemd" gets
a paragraph:
- `Environment=FABRIC_SERVER_SEAL_KEY_FILE=/var/lib/fabric-server-seal/seal.key`
  via `systemctl edit`, in the second StateDirectory;
- the key is created 0600 and owned by the dynamic user (`key_created`);
- back it up as root from `/var/lib/private/fabric-server-seal/seal.key`;
- sealing is one-way;
- `LoadCredential=` is refused (the ACL reads as group bits);
- verified on systemd 259.

The unit comment now names the `/var/lib/private` path and decisions 69
and 71. The existing changelog bullet (Changed) is extended.

**Commits:**
- `1b62489` fix(daemon): seal-380 and test-381;
- `cc57c8b` docs(controllerapi): wire-382;
- `6cd19aa` docs(operations): cfg-205.

**Guards:** the first run, on the tree of `1b62489` and `cc57c8b`, gave
`make ci` exit 0, `make cover-check` exit 0 and `make race` exit 2. The
race failure was the single test `bridgeapi` `TestQueuedRequestsWithinBudget`
(`heap 25 MiB above the baseline, want at most 24 MiB`). It is in a
package round 5 did not touch, and it passed `-race -count=3` on its own.
The re-run at `6cd19aa` is below.

**Guards at `6cd19aa`:**
- `make ci` exit 0; `make cover-check` exit 0.
- `make race`: the first run exited 2, the second run exited 0.
- The failure in the first run was `protocol` `TestConnKeepaliveTerminatesSilentPeer`
  (`2 pings before the termination`).
  - It passed `-race -count=200` on its own.
  - Its cause is older than this wave. The ping is sent in a goroutine
    (`go c.ping`), so under the suite's load the third ping may not be
    counted before the fourth 5 ms tick terminates the connection.
- So two different race-only flakes in two runs: the `bridgeapi` heap bound
  and this one. Neither touches round 5's paths. Both are candidates for
  the follow-up, not fixed here.

## Round 6 (the two race flakes)

**`TestQueuedRequestsWithinBudget`.** The lane is not the cause. It
reserves no memory: it is a count of calls (`admission.small`), and the
test's 4 MiB frames are above `SmallFrameLimit`, so none goes into it.
Even run alone, the old heap measurement spread from 3 to 25 MiB over 15
`-race` runs, which is noise, not a fixed offset. Two causes:
- the leftovers of the previous run or test are collected between the
  baseline and the reading;
- transient copies (the ReadAll growth, the decode) are counted while the
  reader is not yet settled.

The fix bounds the bytes the server read instead of the heap:
- `newEnv` serves through a `countingListener`, and the count is in
  `env.received`.
- Every frame read is held, by its call or by the parked reader, until the
  release, so the bytes read bound what the connection holds. The count
  does not depend on anything else in the process.
- The test waits until the budget's share plus the parked frame are read
  (`(max(budget/size, 1) + 1) * size`). It then gives a reader that does
  not stop 500 ms to read on, and bounds the read at
  `budget + one frame + read-ahead`. The read-ahead is the two readers'
  4 KiB buffers. The 500 ms only matters when the budget is broken; it
  cannot make a correct tree fail.
- The frame is now 3 MiB, which does not divide the 8 MiB budget, so one
  frame past the share is over the bound.
- Every run reads exactly 9 437 548 bytes (3 frames).

**`TestConnKeepaliveTerminatesSilentPeer`.** Each tick sends its ping on a
goroutine of its own (`go c.ping`). After the termination, the test read
the ping count at once, and could miss the third ping, which was started
but had not reached the socket yet. No ping is sent after the termination:
`onKeepalive` returns once the connection is disposed, and the ticker ends
with the context. So the test now waits (`waitFor`) for the
MaxUnansweredPings pings the ticks before the termination sent. This is a
condition, not a longer sleep. The code is unchanged.

| Test | Mutation | Result |
| --- | --- | --- |
| `TestQueuedRequestsWithinBudget` | the budget off in `admission.try` | red: read 50 333 590 bytes, want at most 11 542 635 |
| same | one frame past the budget (`a.held <= a.limit`) | red: read 12 583 397 bytes |
| `TestConnKeepaliveTerminatesSilentPeer` | termination after 1 unanswered ping | red: `timed out waiting for the pings before the termination` |

**Commits:**
- `4e518d0` test(bridgeapi): the queued-requests bound;
- `a3b1488` test(protocol): the keepalive pings.

**Stability:**
- `go test -race -count=50` on each test alone: exit 0 both.
  `TestConnKeepaliveTerminatesSilentPeer` passed 50/50.
  `TestQueuedRequestsWithinBudget` read 9 437 547–9 437 549 bytes in every
  run, always 3 frames; the one byte is the message id's digits.
- **Guards at `a3b1488`:** `make ci` exit 0; then `make race` twice in a row, exit 0 both.
