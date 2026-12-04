# Phase 4, convergence run 2 — register

Baseline `08072b3` (#108, phase 4 run 1; the four units and the verifier
read it, `review/p4-r2` carrying notes only until the fix brief
`50d2495`). Units and their reports: S, the security paths
(`phase-4-r2-S.md`, rows 200–206); C, the controller half
(`phase-4-r2-C.md`, rows 240–242); B, the bridge half and the wire
(`phase-4-r2-B.md`, rows 280–283); D, the daemon, the generator and the
tooling (`phase-4-r2-D.md`, rows 310–313); the verifier
(`phase-4-r2-verify.md`: verdicts, the duplicate seal-310, the
dispositions of the units' "not settled" items, the guard table, its new
rows wire-340 and bound-341; its verdicts win). Instead of a full run 3
(decision 66): the focused re-check and pre-merge read of the wave at
`7c58555` (`phase-4-r2-recheck.md`, rows 360–365) and the second re-check,
the pre-merge read of rounds 3 and 4 at `430d57f`
(`phase-4-r2-recheck-2.md`, rows 380–382). The owner's decisions 66–72
(`decisions.md`) set the fixes: 66 the scope (every confirmed row, the
verifier's guards, a go-fabric issue for bound-341, a focused re-check
instead of run 3), 67 the reader's small-frame lane and the keepalive
while parked, 68 the add-on owning the key rotation, 69 the systemd unit's
second state directory, 70 the source-mode info line, 71 the owner's root
run of the systemd recipe (`phase-4-r2-cfg205-root-run.md`), 72 the
registry's tombstones. Implementers: A, the Go code, tests, docs and
changelog (`phase-4-r2-fix-A.md`, rounds 1–6), B, the add-on, `run.sh`,
the tooling and the systemd unit (`phase-4-r2-fix-B.md`, round 1).

Counts: 0 high, 0 medium, 15 low, 14 note (29 rows as filed, the five
nits of the re-checks — test-361, doc-363, doc-364, test-381, wire-382 —
counted as notes; one struck as a duplicate: seal-310 into leak-203; 28
after verification: 1 medium, 13 low, 14 note). 26 fixed, 1 struck, 1
accepted (conc-360, decision 67), 0 open, 1 upstream (bound-341).
Re-rated by the verifier: seal-201 low → medium. As filed, the units had
S 0/6/1, C 0/1/2, B 0/2/2, D 0/3/1 (medium/low/note); the verifier added
1 low and 1 note, the first re-check 1 low, 3 notes and 2 nits counted
as notes, the second 1 low and 2 nits. The verifier's own summary line
("1 medium, 11 low, 6 note" among 17 rows, repeated in decision 66's
header) counts the struck seal-310 among the lows; the counts here are
recounted from the rows.

| Sev. | fixed | struck | accepted | open | upstream | rows |
| --- | --- | --- | --- | --- | --- | --- |
| high | 0 | 0 | 0 | 0 | 0 | 0 |
| medium | 1 | 0 | 0 | 0 | 0 | 1 |
| low | 11 | 1 | 1 | 0 | 1 | 14 |
| note | 14 | 0 | 0 | 0 | 0 | 14 |
| total | 26 | 1 | 1 | 0 | 1 | 29 |

The medium (seal-201, the add-on's second rotation over a kept previous
key) and every security row of this run (seal-200, leak-203, doc-204,
cfg-205, leak-206, seal-365, seal-380) are fixed by this branch; the one
upstream row is a cost, not an exploit path. So nothing stays held: the
unit reports, the verification, the two re-checks, the fix reports and
the root run are published with this pull request, unchanged (the earlier
phases' practice of keeping `~/.cache/…` and `$HOME/.cache/…` probe paths
kept; no absolute local path, no secret, no token in them).

## Register

`file:line` at `08072b3` for rows 200–341, at `7c58555` for 360–365, at
`430d57f` for 380–382 (the verifier's or re-checker's where it gave its
own). Commits on `review/p4-r2`; `git log 08072b3..a3b1488`.

| ID | Sev. | Where | Claim | Status | Guard |
| --- | --- | --- | --- | --- | --- |
| SR-P4-seal-201 | medium (filed low) | `addon/DOCS.md:167-184`; `script/run.sh:93-119` | A second add-on rotation while the first kept `seal.key.previous` (bridge off) renames `seal.key` over it as the documented steps say: the bridge stores' only key is gone, irreversibly, nothing warns (V1) | fixed (decision 68): the add-on owns the rotation — the user places `seal.key.new`, `run.sh` renames `seal.key` → `seal.key.previous` and `seal.key.new` → `seal.key`, **refuses while `seal.key.previous` exists** (every file unchanged), warns on every later start while it does; a missing `seal.key` beside `seal.key.previous` refused, not drawn; an interrupted start between the renames finished; the steps in `addon/DOCS.md`, the translations, `addon/CHANGELOG.md` — `8ce25e9`; "never by hand, except as a refusal says" `9e82138` (doc-364) | `test/addon/run_test.sh` cases 14–15, 18–25 (`make test-addon`); the re-check's V1 through the real `run.sh` and daemon: `run.sh status 1`, files unchanged |
| SR-P4-seal-200 | low | `internal/daemon/sealkey.go:307` | `unproven` globs `*.db` under `--storage-path`: a path with `[…]` matches nothing, so `--seal-key-previous-remove` retires the old key while a store never opened under the new one (V2, V3; stand-alone only) | fixed: `os.ReadDir` and the `.db` suffix, no glob — `9dbebdc` | the `fabric[prod]` case in `TestSealKeyPreviousRemove` |
| SR-P4-doc-202 | low | `docs/operations.md:394-396` | The stand-alone rotation's retire criterion is the pre-seal-190 one ("every store logged one of the two") | fixed: one criterion, `fabricserver.seal.previous_removed`; `previous_kept` names what still needs the key — `9dbebdc` | — (docs; seal-200/201's guards for the class) |
| SR-P4-leak-203 | low | `internal/daemon/run.go:370`, `:635-640`; `guard.go:298-299`, `:326-331`; `docs/operations.md:329-330` | Under `--seal-key-file` the drawn bridge passcode is written in clear before the keys open and sealed only after the default node's store opened; a start that ends between leaves it in clear (V11 D1); the docs say "sealed at once" | fixed (D's shape): drawn in memory, written once after the default node's store opened, sealed under the key the store proved, in clear only without a key — `b347e7a` | `TestDrawnPasscodeWrittenOnceTheStoreOpened` |
| SR-P4-seal-310 | low | `internal/daemon/run.go:367-377`; `guard.go:325-330` | The same clear write (unit D) | struck: duplicate of leak-203 (its fix shape and red test moved there) | leak-203's |
| SR-P4-doc-204 | low | `addon/DOCS.md:143-145`; `script/run.sh:33` | "A copy of `/data` alone shows no secret": `api_token` and the Supervisor's `options.json` (the ESPHome keys) are in clear there | fixed — `7c19702` | — |
| SR-P4-cfg-205 | low | `deploy/systemd/fabric-server.service:34`, `:38-41`; `internal/daemon/sealkey.go:131-134` | The hardened unit has no working seal key: inside `StateDirectory` refused, elsewhere not creatable (`ProtectSystem=strict`); S's `LoadCredential=` recipe refuted (V8: the ACL reads as group bits) | fixed (decisions 69, 71): `StateDirectory=fabric-server fabric-server-seal`, the `Environment=` line commented out (sealing is one-way) — `9619223`; the `docs/operations.md` paragraph after the owner's root run on systemd 259 (`key_created`, 0600 by the dynamic user, second start without it) — `6cd19aa` | the root run (`phase-4-r2-cfg205-root-run.md`); no CI guard (a deploy recipe) |
| SR-P4-leak-206 | note | `internal/daemon/run.go:712-724` | `warnPlainToken` says nothing for `--web-admin-source` on a non-loopback `--web`, where the pages hand the API token to the proxy over plain HTTP | fixed: first a warning (`c199a63`), which every add-on start logged; then per decision 70 one Info line `fabricserver.web.token_to_source` naming the source in source mode, the warning kept for token mode — `7c58555` | `TestWarnPlainToken` (the `info` column; source on `0.0.0.0` and the add-on's `172.30.32.1`) |
| SR-P4-conc-240 | low | `controllerapi/api.go:298-305`, `:415-418` | A `Start` failing in `sealAtRest` leaves the server "started" without its loop; `Shutdown` blocks past its ctx (V9; the exported life cycle only, no product path) | fixed — `313a78c` | `TestStartAgainAfterAFailedStart`, `TestShutdownHonoursContext` |
| SR-P4-err-241 | note | `controllerapi/cmd_commission.go:217-219`, `:254-256` | `invalidPasscode` is dead since decision 64's check before the search | fixed, comment: says it is dead and goes with go-fabric#679's lift — `c199a63` | — (removed at the lift) |
| SR-P4-doc-242 | note | `controllerapi/host.go:177-179` | `PairOptions`' doc omits the `CommissionBackstop` it carries | fixed — `c199a63` | — |
| SR-P4-conc-280 | low | `protocol/serve.go:59-63`, `:98`; `bridgeapi/conn.go:38-42`; `hooks.go:143-189` | A parked reader (at the defaults through the 64 slots: 63 `set`s behind a running `declare`) does not read a host's `result`; the controller gets TIMEOUT (V6) | fixed (decision 67): a size-keyed small-frame lane past the budget and the slots (`SmallFrameLimit` 64 KiB, `SmallFrameSlots` 16) in `protocol.Conn.Serve` — `7da0e5d`; its residual threshold is conc-360 | `TestServeSmallFrameLane`, `TestResultAnsweredBehindFullShare` |
| SR-P4-conc-281 | low | `protocol/serve.go:22-26`, `:54-63`; `protocol/conn.go:531-549`; `docs/protocol.md:316-320`; `protocol/transport.go:32-34` | While the reader is parked no pong is read and the keepalive closes a live peer (V6: `terminate` 2 min into an 8192-device declaration); decision 54's "no close" false | fixed (decision 67): the keepalive count suspended while the reader waits for admission (pings still sent) — `7da0e5d` | `TestServeParkedReaderKeepsConnection` (real WebSocket pair) |
| SR-P4-test-282 | note | `bridgeapi/commands.go:685-691` | bound-84's re-check after the decode has no red test (V10) | fixed — `d2a3fd8` | `TestResultAnsweredOnce` |
| SR-P4-doc-283 | note | `docs/protocol.md:805-808`; `bridgeapi/hooks.go:29-33` | A host `status` 0 is answered FAILURE, not "with that status" (go-fabric `contract/status.go:21-22` at v0.33.0) | fixed — `c199a63` | citecheck (the citation) |
| SR-P4-test-311 | low | `internal/daemon/registry.go:399`, `:259`; `run.go:677-679` | Three of conc-110's four fix parts revert green (V11 M1–M3) | fixed — `d2a3fd8` | `TestStopBoundedWhileADeleteRuns` (two subtests), `TestRunMarksTheLifecycleStopping` |
| SR-P4-test-312 | low | `script/check-protection.sh:29-30` | The protection guard passes a job whose key carries a trailing comment (V12: `(2 jobs)`, exit 0) | fixed: the comment admitted, any other line at a job key's indent fails closed (exit 2) — `f3c5569`; the redundant marker dropped — `5e8f227` (test-361) | `script/check-protection_test.sh` cases 6–7 (`make test-scripts`) |
| SR-P4-conc-313 | note | `internal/daemon/nodes.go:228-231`; `registry.go:317`, `:393-402` | A page's `Delete` or `Create` after the stop began still runs (V11 D3) | fixed: both refuse once stopping — `d2a3fd8` | `TestRegistryRefusesAfterStopping` |
| SR-P4-wire-340 | note (verifier) | `controllerapi/cmd_commission.go:225-231`, `:238-248`; `docs/protocol.md:441-443` | `ip_addr` restricts the search to a device announcing it, `fe80` included; matterjs-server ignores `fe80` and falls back to discovery | fixed: `ip_addr` a preference, fe80::/10 ignored; `docs/protocol.md`, B16 — `0dd552c` | `TestCommissionOnNetworkAddressPreferred` |
| SR-P4-bound-341 | low (verifier) | `bridgeapi/commands.go:254`; `declare.go:115`; go-fabric `node/aggregator.go:691` at v0.33.0 | A declaration's cost is quadratic in go-fabric's `Aggregator.Batch` (1024 devices 4.2 s, 2048 17.6 s, 8192 8 min 9 s, V4/V7), all under `declMu`; it drives the length of 280/281's park | **upstream** (decision 66): go-fabric#694 (open), server #109 (open, a time bound on a 1024-device declaration after the lift); here `MaxDeclaredDevices`' comment states the cost — `c199a63` | none yet (go-fabric's benchmark; #109's test after the lift) |
| SR-P4-conc-360 | low (re-check) | `protocol/serve.go:131-133`; `bridgeapi/conn.go:40-43`; `changelog.md:310-312` | The lane is size-keyed, so the small `set`s that park the reader fill it too: behind a running `declare` a `result` waits again from 79 pipelined `set`s (measured 78 answered, 79 not) | **accepted** (decision 67's shape; a command-keyed lane is its rejected alternative c): the threshold stated in `docs/protocol.md`, `bridgeapi/conn.go`, `serve.go` and the changelog — `b167958`; the duration's root is bound-341 | — (the re-checks' probes `TestRLaneConsumedBySets`, `TestR2LaneWithDeclareInSlot`, not committed) |
| SR-P4-test-361 | nit (re-check) | `script/run.sh:136-142`; `script/check-protection.sh:45-48`; B's bite tables | Two of B's round-1 bite claims do not reproduce (re-check B11, C5) | fixed: the redundant marker dropped, `(awk failed)` the one check; `.draw` stated defensive; B's table corrected — `5e8f227` | `check-protection_test.sh` case 7 (re-check 2: `(awk failed)` removed → `status 1, want 2`) |
| SR-P4-wire-362 | note (re-check) | `controllerapi/cmd_commission.go:257-259`, `:527-531` | With an `ip_addr` no device announces, the fallback came only at the window's end (3 min) | fixed: one more 2-second round after a round found the filter's device without the address — `9b4a3dc` | `TestCommissionOnNetworkAddressPreferred` (counts `Discover` rounds) |
| SR-P4-doc-363 | nit (re-check) | `docs/protocol.md:453` | "ignored by both": matterjs-server ignores the string prefix `fe80`, the server fe80::/10 | fixed — `9b4a3dc` | citecheck (`WebSocketControllerHandler.ts:1405-1406`) |
| SR-P4-doc-364 | nit (re-check) | `addon/DOCS.md:189` | "Never rename or remove the key files by hand" while `run.sh`'s refusals ask for it | fixed — `9e82138` | — |
| SR-P4-seal-365 | note (re-check) | `internal/daemon/sealkey.go:313-321`; `registry.go:431-437`; `script/run.sh:109`, `:129`; `addon/DOCS.md:180-190` | A store no half names (a Delete whose removal failed after the save) keeps `seal.key.previous` on every start; the add-on user has no way out | fixed (decision 72): tombstones in `nodes.json` — a Delete or a rolled-back Create records the key as being removed before it removes the store, a start finishes only recorded removals; a store no entry and no tombstone names is never removed, `unnamed_store` and `previous_kept` name it — `430d57f` (reverts `c8ab800`, below), `be6ee5f` (decision), docs `9e82138`, `430d57f` | `TestStoresKeptWithoutNodesJSON`, `TestUnnamedStoreNamedInTheReason`, `TestTombstoneFinishedAtStart`, `TestDeleteLeavesTombstoneWhenRemovalFails`, `TestRegistryLoadsWithoutTombstones` |
| SR-P4-seal-380 | low (re-check 2) | `internal/daemon/registry.go:527-539`, `:632`; `docs/operations.md:171-174`; `addon/DOCS.md:190-193` | A tombstone bound to the key only: an older `nodes.json` restored alone after the key was reused removes the **new** node's store (measured `TestR2StaleTombstoneKeyReuse`: `removed=true`) | fixed: a tombstone is `{"key", "at"}`; a store file modified after `at` is kept and the tombstone cleared (`tombstone_stale`); a round-4 string tombstone loads with no time and keeps its files; `stopAll` re-stamps a stranded Create's tombstone — `1b62489`. Residual accepted as a note (below) | `TestStaleTombstoneKeepsTheReusedStore`, `TestTombstoneWithoutTimeKeepsTheStore`, `TestDeleteLeavesTombstoneWhenRemovalFails`, `TestRegistryLoadsWithoutTombstones`, `TestStrandedCreateTombstoned` |
| SR-P4-test-381 | nit (re-check 2) | `internal/daemon/registry.go:354`, `:366`, `:369`, `:632` | `allocKey`'s tombstone skip, the Create rollback's `removeRecorded` and the stranded tombstone revert green | fixed — `1b62489` | `TestTombstonedKeyNotReused`, `TestCreateRollbackRemovesTheStore`, `TestCreateRollbackAfterAFailedSave`, `TestStrandedCreateTombstoned` |
| SR-P4-wire-382 | nit (re-check 2) | `controllerapi/cmd_commission.go:516-521`, `:542-548`; `docs/protocol.md:456`; `by_design.md:86`; `changelog.md:98` | When the second round finds nothing the search goes on; the comment and docs described the intent | fixed, wording (behaviour unchanged): the next round that finds the filter's devices answers them, at the window's end the first round's — `cc57c8b` | — (wire-362's test holds the behaviour) |

Changelog `[Unreleased]`: `59fdc16` (A's and B's lines), amended in
`7c58555`, `b167958`, `9b4a3dc`, `430d57f`, `1b62489`, `6cd19aa`.

## seal-365: `c8ab800` reverted by `430d57f` (decision 72)

A's round 3 (`c8ab800`, the re-check's "better" fix) removed at start
every `bridge-<key>.db` that `nodes.json` does not name. But a missing
`nodes.json` is an empty registry (`registry.go:121`), so every bridge
store would have gone — irreversibly, seal-190's class. Found before
the second re-check, it was never on a pushed branch; decision 72
replaced it with tombstones and `430d57f` reverted the code (history
linear). Re-check 2 read every
case of the tombstone design (missing, wrong-key and previous-key
`nodes.json`, crash windows, a tombstone never created, rollback, key
reuse, backwards compatibility): no path removes a file no durable
tombstone names; its one residual was seal-380.

**Lesson:** the absence of an index is not a statement about the files.
A file is removed only on the registry's own durably recorded intent,
never because a list (which may be missing, older or partial) fails to
name it.

## seal-380: the accepted residual (coordinator, a note, not a finding)

The safe side of `1b62489` rests on the file system's modification time:
the node is stopped before `at` is taken, so its files are not modified
after it, and a later node of the key writes after it; clock or copy
errors make a file look newer, so kept. On a file system with coarse
mtimes (FAT: 2 s) a new file can look older than the tombstone, so the
safe-side claim holds only at the file system's mtime granularity.
Reaching it needs the key reused within that granularity of the
tombstone **and** a restore of only an older `nodes.json`. Accepted as a
note, not a finding. A's round 5 weighed the alternatives (inode or file
index reused after a delete and not portable; birth time not in
`os.FileInfo` on Linux and lost by most copies; a mark inside the store
is go-fabric's to write) and found no better portable identity.

## Round-1 bite failures (B11, C5) and how they were resolved

The re-check reverted every part of every multi-part fix alone (the
verifier's guard table asked for it). Two of B's round-1 claims did not
bite: **B11**, the drawn key through `seal.key.draw` instead of
`seal.key.new` — `run_test.sh` stayed green, because a `seal.key.new`
beside a missing `seal.key` is refused (`run.sh:119`) before any draw,
so the draw's name cannot be observed; **C5**, the `unrecognised job
line` marker in `check-protection.sh`'s final grep — green, because the
`(awk failed)` marker covers it (and the other alone was green too;
both removed → `status 1, want 2`). Filed as SR-P4-test-361 and fixed in
A's round 3 (`5e8f227`): one marker, `(awk failed)`, which re-check 2 bit
alone (`status 1, want 2`, both fixtures); the `.draw` name stated as
defensive with no guard possible; B's table rows struck through and
corrected in `phase-4-r2-fix-B.md`. Every other claimed bite of rounds 1–4
reproduced (re-check A1–A17, B1–B10, C1–C4; re-check 2 all of rounds 3
and 4).

## The two race flakes (round 6)

Round 5's guard runs hit two different `-race`-only failures, in code
round 5 did not touch, each passing alone:

- `bridgeapi.TestQueuedRequestsWithinBudget` (`heap 25 MiB above the
  baseline, want at most 24 MiB`): the heap reading spread 3–25 MiB over
  15 runs alone — noise (garbage of the previous test, transient copies),
  not the lane (which holds no memory and takes none of the test's
  frames). Fixed in `4e518d0`: the test bounds the bytes the server read
  (a counting listener) at budget + one frame + read-ahead, with a 3 MiB
  frame that does not divide the 8 MiB budget; every run reads 9 437 547–
  9 437 549 bytes. Bites: budget off → 50 333 590 bytes; one frame past
  the budget → 12 583 397.
- `protocol.TestConnKeepaliveTerminatesSilentPeer` (`2 pings before the
  termination`): older than this wave; each tick pings on its own
  goroutine, so the third ping could reach the socket after the test read
  the count. Fixed in `a3b1488`: the test waits for the pings sent before
  the termination (a condition, not a longer sleep); code unchanged. Bite:
  termination after one unanswered ping → `timed out waiting`.

Both `-race -count=50` alone, exit 0; `make race` twice in a row at
`a3b1488`, exit 0.

## cfg-205: the root run (decision 71)

The owner ran the recipe as root on systemd 259 (259.9-0ubuntu0.1), the
unit at `9619223` under test names (`fabric-server-p4r2*`), every
hardening line unchanged: start 1 `fabricserver.seal.key_created
path=/var/lib/fabric-server-p4r2-seal/seal.key`, the directory
`drwx------` and the key `-rw-------` owned by the dynamic user, the
store 0600; start 2 without `key_created`, the sealed store opened under
the same key; cleaned up. A first attempt failed with `203/EXEC` (the
coordinator's script put the binary into the unit's `RuntimeDirectory`,
not the recipe). B's own run had no root (`sudo` interactive) and only a
user-manager transient unit as partial evidence; `6cd19aa` wrote the
paragraph from the root run's lines.

## Not rows

- **The verifier's dispositions:** C 1 (the unchanged files) no finding,
  one boundary detail (`cmd_interact.go:202` drops a `data_versions`
  entry for DataVersion 0, go-fabric's "no version"; one in 2^32, loses
  only the filter hint); C 2 became wire-340; C 3 no finding (nothing
  Home Assistant sends waits on the bytes); S 1 re-rated seal-201; S 2
  refuted by V8, cfg-205's second state directory; S 3 no finding (a
  stale sealed `bridge-credentials.json` fails closed); D 1 folded into
  leak-203; D 2 no new row (conc-313's fix removes the race); D 3 settled
  (seal-199 bitten by S, sup-09 CI-only and read); B 1, B 2 measured or
  inferred into 280/281; B 3 no finding.
- **B's P5 as written stays red by design** (A's difference 1): the
  lane keeps arrival order, so a `result` read after a parked 600 KiB
  `set` waits behind it. Accepted by the re-check: at the defaults the
  slots, not the bytes, are the reachable cause.
- **The ready wait is not "parked"** (A's difference 2): every `ready()`
  follows an in-memory preamble; agreed by the re-check.
- **Overlaps kept as rows:** seal-200, seal-201, doc-202 (one consequence
  class, three causes, one guard set); conc-280 and conc-281 (one cause,
  one fix); err-241 and S's note on `invalidPasscode` (S filed none).
- **Reference statements:** the re-check read every new one at its pin
  (`fe80`, status 0, `aggregator.go`), all correct except doc-363.

## Guards (one per defect class)

| Class (rows) | Guard | Where |
| --- | --- | --- |
| The old seal key retired while a store needs it (seal-200, seal-201, doc-202, seal-365) | `TestSealKeyPreviousRemove` (bracket case); `test/addon/run_test.sh` (refusal while `seal.key.previous` exists, the renames, the states); `TestUnnamedStoreNamedInTheReason` | `make ci` (`test-addon` in it) |
| A store removed without the registry's recorded intent (seal-365's `c8ab800`, seal-380, test-381) | `TestStoresKeptWithoutNodesJSON`, `TestTombstoneFinishedAtStart`, `TestDeleteLeavesTombstoneWhenRemovalFails`, `TestStaleTombstoneKeepsTheReusedStore`, `TestTombstoneWithoutTimeKeepsTheStore`, `TestTombstonedKeyNotReused`, the rollback and stranded tests | `make ci` |
| A reader that stops reading (conc-280, conc-281) | `TestServeSmallFrameLane`, `TestServeParkedReaderKeepsConnection`, `TestResultAnsweredBehindFullShare` | `make ci`, `make race` |
| A secret written in clear under a seal key (leak-203, seal-310) | `TestDrawnPasscodeWrittenOnceTheStoreOpened` | `make ci` |
| A plain-transport token without a line (leak-206) | `TestWarnPlainToken` | `make ci` |
| A life cycle left half-started or running past stop (conc-240, conc-313) | `TestStartAgainAfterAFailedStart`, `TestShutdownHonoursContext`, `TestRegistryRefusesAfterStopping` | `make ci` |
| A fix whose guard cannot bite (test-282, test-311, test-312, test-361, test-381) | the red tests above; `check-protection_test.sh` cases 6–7; every part of a multi-part fix bitten alone in the re-checks | `make ci`, `make test-scripts`; the re-checks |
| `ip_addr` against matterjs-server (wire-340, wire-362) | `TestCommissionOnNetworkAddressPreferred` (rounds counted) | `make ci` |
| Tests flaky under `-race` (round 6) | the bytes-read bound; the wait on the pings | `make race` |
| A deploy recipe nobody ran (cfg-205) | the owner's root run, recorded | `phase-4-r2-cfg205-root-run.md` — one-time |
| Upstream cost (bound-341) | go-fabric#694's benchmark; server #109's time bound after the lift | not yet |
| Docs and comments against code (doc-202, -204, -242, -283, -363, -364, err-241, wire-382, conc-360's threshold) | No mechanical guard (doc-283's and doc-363's citations by citecheck); the re-checks read each sentence | — |

Guard runs: A round 1 at `59fdc16` (`make ci`, `race`, `test-386`,
`cover-check`, `fuzz-smoke`, `vuln licenses secrets` — gitleaks `no leaks
found` —, `compat-python` with the bridge and `COMPAT_REQUIRE_HA_PATH=1`
13 passed; all exit 0); round 2 at `7c58555` (`ci`, `race`); round 3 at
`c8ab800` (`ci`, `race`, `cover-check`, `test-addon`, `test-scripts`);
round 4 at `430d57f` (`ci`, `race`, `cover-check`); round 5 at `6cd19aa`
(`ci`, `cover-check` exit 0; `race` red twice from the two flakes above);
round 6 at `a3b1488` (`ci` exit 0, `race` twice exit 0). B at `9619223`
(`test-addon` 24 cases, `test-scripts` 7 cases, exit 0). The re-check at
`7c58555`: `go vet`, citecheck, `test-addon test-scripts`, the four
packages' tests, `-race` on `protocol` and the two bridge guards; every
A commit of rounds 1–2 builds and vets.

Not run locally: `make release`, `make docker`, `make addon-image`
(disk); `make shellcheck` (not installed; the lint job runs it); after
round 1, `test-386`, `fuzz-smoke`, `vuln licenses secrets` and
`compat-python` (after round 1, `/ws` behaviour moved only in `9b4a3dc`,
wire-362's extra discovery round; `cc57c8b` is wording). Rounds 5 and 6 (`1b62489`, `cc57c8b`, `6cd19aa`,
`4e518d0`, `a3b1488`) had no re-check: their bites are A's own
(`phase-4-r2-fix-A.md`); seal-380's design was the coordinator's read.

## Owner settings

None from this run.

## Issues

No issue closes with this wave. Opened by it: go-fabric#694 (bound-341)
and server #109 (its lift). Still open from run 1: server #106.

## Carried

- **Upstream:** go-fabric#694 (open) and server #109; go-fabric#676,
  #674 and #679 closed by go-fabric#677 and #681 on go-fabric's main, in
  no tag yet (latest `v0.33.0`): at that lift server #106, decision 48's
  `internal/arch` exception and the `invalidPasscode` heuristic
  (err-241). The final summary (`summary.md`) lists the next lift's work.
- **The s6-overlay note** (SR-P4-cfg-116): still a draft in
  `phase-4-r1-fix-B.md`, not filed; the owner's call.
- **CI-only guards never run locally:** the `:latest` steps (run 1,
  sup-09) on the next tag.
- `make docker`, `make addon-image`, `make release` and a local
  `make shellcheck` over the final `script/run.sh` did not run on this
  wave's tree.
- **Native systemd credentials** (`$CREDENTIALS_DIRECTORY`,
  `LoadCredentialEncrypted=`): a concept of its own (decision 69).
