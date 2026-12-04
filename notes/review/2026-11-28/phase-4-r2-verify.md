# Phase 4, convergence run 2 — verification

- **Role:** verifier (brief `notes/briefs/2026-12-04-p4-r2-verify.md`). **Model:** Opus.
- **Baseline:** `08072b3` (review worktree HEAD `4dcd34d` = notes only).
  Probes in a scratch worktree `~/.cache/server-p4r2/v/tree` at
  `08072b3` (removed when done); probe sources kept in
  `~/.cache/server-p4r2/v/` (`probes/`, `ov_*.json`, `d4/`, logs).
- **Read:** the four reports, the run-2 reviewer brief, README ("Phases",
  "Method per phase", "Finding IDs"), decisions 8, 50–65, the run-1
  register and pre-merge read; code at the lines cited below; go-fabric
  `v0.33.0` (`node/aggregator.go:655-700`, `contract/status.go:8-22`,
  `client/interaction/report.go:20-30`); matterjs-server `0bd06f22`
  (`WebSocketControllerHandler.ts:1393-1440`,
  `ControllerCommandHandler.ts:1436-1445`); systemd `v259`
  `src/core/exec-credential.c:316-353`, `:1040-1070` (GitHub, read only).

## Probes run by the verifier

| # | What | Output line |
| --- | --- | --- |
| V1 | S's P3 `TestP4R2SSecondRotation` re-run | `rotation 1 kept: true`; `second rotation with the bridge on: … bridge-credentials.json: the file is sealed under another key` |
| V2 | S's P4 `TestP4R2SGlobStoragePath` re-run | `fabric[prod]   unproven=[] previous file removed=true`; `plain … removed=false`; `a*b … removed=false` |
| V3 | new `TestVGlobRunRotation`: seal-200 end to end through `Run` (controller + bridge under K1, rotate to K2 with the bridge off and `--seal-key-previous-remove`, then the bridge on) | without `--bridge-passcode`: both paths `kept=true` (the sealed `bridge-credentials.json` is checked by path); **with `--bridge-passcode`**: `plain … previous_kept … reason="bridge.db did not open in this start"`; `fabric[prod] log: … msg=fabricserver.seal.previous_removed`, then `bridge on under k2 alone: bridge node: … the sealer does not open the database's seal canary` |
| V4 | new `TestVDeclareTime`: a real declaration through `/bridge` at the defaults, n devices | `256 devices … 719ms`; `512 … 1.371s`; `1024 … 4.219s` (and `5.705s`, `7.216s` in a first run with 1.7 KiB names); `2048 … 17.579s`; `8192 devices, 2.4 MiB … 1m46.537s, err=context deadline exceeded` (not finished; V7: 8m9s) |
| V5 | `go tool pprof` of V4 | `node.(*Aggregator).Batch` 41.8 % cum; `node.(*Batch).Add` → `servesExceptAtLocked` → `surfaceEntries` → `device.(*Device).Spec`, `findLocked` (`slices.IndexFunc`), `refuseLateCollisionsLocked`; GC ≈ 50 % |
| V6 | new `TestVParkDefaults` (defaults: Keepalive 30 s, budget 32 MiB, 64 slots; **no test seam**): an 8192-device `declare`, 2 s later 70 `set`s on a declared device | `level=WARN msg=fabricserver.ws.terminate conn=bridge1 reason="no pong or message for 3 keepalive pings"`; `host connection closed 2m0s after the declaration started` |
| V7 | V6 with 30 `set`s (the slots not full: control) | `30 sets sent`; `declaration answered after 8m9s (<nil>) and the connection stayed open` (the reader kept reading: no close; also the cost of one 8192-device declaration, partly beside V6) |
| V8 | a key file as `LoadCredential=` writes it (0400 + `user:<uid>:r` ACL on tmpfs, `exec-credential.c:337-349`), made with `setfacl` on `/dev/shm`, read by `readSealKey` | `getfacl`: `user:nobody:r--`, `mask::r--`; `stat`: `-r--r----- 440`; `readSealKey(credential with ACL): … is readable by group or others (mode -r--r-----): chmod 600 it` |
| V9 | C's P5 re-run | `Start again: controllerapi: already started`; `Shutdown still blocked after 3s (ctx 200ms)` |
| V10 | B's P7 at HEAD and with P6's mutation; P6 full package | HEAD `accepted 1 of 2 …`; mutated `accepted 2 of 2 … outcomes sent 2` FAIL; full `./bridgeapi` under the mutation `ok 28.338s` |
| V11 | D's D1, D2, D3 re-run; D2 under M1; M1, M2, M3 full `./internal/daemon` | D1 `bridge-credentials.json sealed=false: {"passcode":22032398}`, `… (vendor id refused) … sealed=false`; D2 `took 0s; Delete: … reset: context canceled`, under M1 `took 200ms; Delete: <nil>`; D3 `Delete after stopping: <nil>; resets called 1`, `Create after stopping: hall <nil>`; M1 `ok 59.251s`, M2 `ok 62.757s`, M3 `ok 49.610s` |
| V12 | D4 re-built from scratch (own fixture: `newguard` named, `lint: # the linters`, `other`; stub `gh` requiring `lint`, `other`) | `protection-check: every ci.yml job is a required check of main (2 jobs)`, `exit 0` |

## Verdicts per row

| ID | Verdict | Verifier `file:line` | Probe → line | Reason |
| --- | --- | --- | --- | --- |
| SR-P4-seal-200 | **confirmed, low** (same consequence class as seal-201, other cause) | `internal/daemon/sealkey.go:307` | V2, V3 → `fabric[prod] … previous_removed`, then the bridge store opens under neither key | End to end the loss needs a bracket in `--storage-path` **and** no settings file left under the old key (here `--bridge-passcode`: the sealed `bridge-credentials.json` is checked by path, `sealkey.go:318-331`, and keeps the key otherwise — V3 without the flag); stand-alone only (the add-on is `/data`, the unit `/var/lib/fabric-server`, the image `/data`). Rare input, irreversible result: low, fixed in the wave with seal-201's guard |
| SR-P4-seal-201 | **re-rated to medium** | `addon/DOCS.md:167-184`; `script/run.sh:93-119` | V1 → `rotation 1 kept: true`, then the bridge stores under neither key | Reachable by an operator who follows the add-on's own steps: a rotation with `bridge` off keeps `seal.key.previous` and **the add-on serves** (`:177` "until that start has succeeded" is then met, so the copy of K1 may go); a later rotation's step 2 renames `seal.key` over `seal.key.previous` — nothing in steps 1–3, `run.sh` or the daemon checks for or can see the overwrite (`run.sh:93` only validates the file it finds). Loss of the bridge's fabric (every bridged device paired again in every ecosystem), irreversible, no warning at the destructive step; the add-on then refuses to start with the bridge on (V1). The two conditions (a rotation with `bridge` off, a second rotation later) are ordinary operation that the docs describe, not misuse; seal-190 was a blocker for the same loss through the daemon |
| SR-P4-doc-202 | confirmed, low | `docs/operations.md:394-396` | read | The retire criterion is the pre-seal-190 one; with the flag table (`:72`) and the help (`run.go:241`) correct, an operator must misread "every store" to lose a key — low, fixed with seal-201's one criterion (`previous_removed`) |
| SR-P4-leak-203 | confirmed, low (**owner row of the duplicate pair; seal-310 struck into it**) | `internal/daemon/run.go:370`, `:635-640`; `guard.go:298-299`, `:326-331`; `docs/operations.md:329-330` | V11 D1 → `sealed=false: {"passcode":…}` after a failed and a refused start | `bridgePasscode(c, sealfile.Keys{})` draws and writes in clear before `openSealing`. Take **D's fix**, not S's: writing sealed under a key this start created would orphan the file whenever `explain` removes that key (`sealkey.go:385-393`); draw in memory, write once after the default node's store opened (before the node advertises), in clear only without a key |
| SR-P4-doc-204 | confirmed, low | `addon/DOCS.md:143-145`; `script/run.sh:33` | read | `/data/api_token` and `/data/options.json` are in clear in `/data` |
| SR-P4-cfg-205 | **confirmed, low; the proposed recipe refuted** | `deploy/systemd/fabric-server.service:34`, `:38-41`; `internal/daemon/sealkey.go:131-134` | V8 → `readable by group or others (mode -r--r-----)` | systemd v259 writes a credential 0400 owned by root with an ACL entry for the service user on its tmpfs (`exec-credential.c:337-349`; the `fchown` fallback only where ACLs fail, e.g. ramfs); the ACL mask shows as the group bits, so `readSealKey` refuses the `LoadCredential=` file. A recipe that holds: a second state directory (`StateDirectory=fabric-server fabric-server-seal`, `FABRIC_SERVER_SEAL_KEY_FILE=/var/lib/fabric-server-seal/seal.key`): created by the daemon 0600 as the dynamic user, outside `--storage-path`, removable at rotation (inferred from systemd.exec; to be run on a systemd host before it is documented). Or the daemon learns `$CREDENTIALS_DIRECTORY` (owner question 4) |
| SR-P4-leak-206 | confirmed, note | `internal/daemon/run.go:712-724` | read | as reported |
| SR-P4-conc-240 | confirmed, low | `controllerapi/api.go:298-305`, `:415-418`; `internal/daemon/run.go:596-598` | V9 → `already started`; `Shutdown still blocked after 3s (ctx 200ms)` | `sealAtRest` is the first failure after the CAS; the daemon returns without `Shutdown` (`run.go` has no `api.Shutdown` on that path), so no product path — the exported life cycle only |
| SR-P4-err-241 | confirmed, note | `controllerapi/cmd_commission.go:217-219`, `:254-256` | read (C's P1) | dead until #679's lift removes it |
| SR-P4-doc-242 | confirmed, note | `controllerapi/host.go:177-179` | read | as reported |
| SR-P4-conc-280 | **confirmed, stays low** | `protocol/serve.go:59-63`, `:98`; `bridgeapi/conn.go:38-42`; `bridgeapi/hooks.go:143-189` | V6 (the park at the defaults lasts until the declaration answers: ≫ `ResultTimeout` 5 s); B's P5 (a `result` behind the park is not read) | At the defaults the **byte** budget is not the reachable cause: declarations are ~300 B per device (V4: 8192 devices 2.4 MiB), so 32 MiB of waiting frames is ≥13 near-limit frames. The **slots** are: 63 `set`s behind a running `declare` (`declMu`, `commands.go:239`, `:467`) park the reader, and a declaration of ≥ ~1000 devices runs ≥ 4–7 s (V4), so a `result` behind them misses the 5 s deadline. Needs a host that pipelines ≥63 requests during a large declaration; the host's own devices answer TIMEOUT, nothing is lost: low. The slot park predates run 1 (`fe322ae:bridgeapi/conn.go:61-64`); the comment `conn.go:38-42` is false for both |
| SR-P4-conc-281 | **confirmed at the defaults, stays low** | `protocol/serve.go:22-26`, `:54-63`; `protocol/conn.go:531-549`; `docs/protocol.md:316-320`; `protocol/transport.go:32-34` | V6 → `fabricserver.ws.terminate … "no pong or message for 3 keepalive pings"`, `closed 2m0s after the declaration started`; V7 control | Measured with production code and defaults, no seam: decision 54's "no close" and `docs/protocol.md:320` "nothing is closed" are false. Reach: a park ≥ ~90 s needs a declaration of ≥ ~4000 devices (V4: quadratic, 2048 → 17.6 s) with ≥63 pipelined requests, or (on `/ws`) 64 calls pending ≥90 s; the peer reconnects, nothing is lost. Low; the driver of the duration is SR-P4-bound-341 (upstream) |
| SR-P4-test-282 | confirmed, note | `bridgeapi/commands.go:685-691` | V10 → mutated `accepted 2 of 2`; package `ok` | as reported |
| SR-P4-doc-283 | confirmed, note | `docs/protocol.md:805-808`; `bridgeapi/hooks.go:29-33`, `:71-75` | read: go-fabric `contract/status.go:21-22` at v0.33.0 "status 0 (Success) answers FAILURE" | as reported |
| SR-P4-seal-310 | **duplicate of SR-P4-leak-203** (struck; its fix and red test move into 203) | — | V11 D1 | same lines, same cause |
| SR-P4-test-311 | confirmed, low | `internal/daemon/registry.go:399`, `:259`; `run.go:677-679` | V11 → M1/M2/M3 `ok`; D2 under M1 `took 200ms; Delete: <nil>` | three of conc-110's four parts revert green |
| SR-P4-test-312 | confirmed, low | `script/check-protection.sh:29-30` | V12 → `(2 jobs)`, `exit 0` | fails open on a commented job key |
| SR-P4-conc-313 | confirmed, note | `internal/daemon/nodes.go:228-231`; `registry.go:317`, `:393-402` | V11 D3 → `Delete after stopping: <nil>`, `Create after stopping: hall <nil>` | as reported |

Counts after verification: **0 high, 1 medium (seal-201), 11 low, 6
note** among the reported rows (18 rows − 1 duplicate = 17), plus the new
rows below.

## Do 280 and 281 share one fix?

One cause — the reader stops calling `Read` (`serve.go:54-63`), and
coder/websocket handles a pong only inside a `Read` (v1.8.15
`conn.go:216-220`) — but neither proposed half fixes both alone:

- a **small-frame lane** (a frame of at most a few KiB admitted past the
  budget and past the 64 slots, into a reserve of its own, e.g. 16 × 64
  KiB) keeps `result`, `server_info`, `pairing_codes` flowing (280) and
  keeps the reader reading while only small frames arrive; it cannot keep
  reading once the reserve is full too;
- **keepalive suspended while parked** (`Serve` marks `Conn.parked`;
  `onKeepalive` resets the count while parked, as in queued mode,
  `conn.go:538-539`) makes decision 54's "no close" true (281); a peer
  that died during a park is found by the first `Read` after it, the park
  being bounded by the server's own calls.

The wave should build both in `protocol.Conn.Serve` (one place, both
halves), correct `serve.go:22-26`, `bridgeapi/conn.go:38-42`,
`transport.go:32-34`, `docs/protocol.md:316-323`, and hand the duration
to go-fabric (bound-341). A lane keyed on size, not on the command,
keeps `protocol` free of the halves' commands.

## Duplicates

- **SR-P4-seal-310 → SR-P4-leak-203** (unit S owns `run.go`'s sealing
  order). D's fix shape and red test go with the row.
- SR-P4-seal-200, -seal-201 and -doc-202: one consequence class (the old
  key retired while a store still needs it), three causes (the daemon's
  glob, the add-on's rename, the stand-alone docs' criterion): **three
  rows, one guard** (below), not duplicates.
- SR-P4-conc-280 and -conc-281: one cause, two consequences; two rows,
  one fix (above).
- SR-P4-err-241 (C) and S's note on `invalidPasscode` in "Clean": the
  same observation; S filed none, so no strike.

## Not-settled dispositions

| From | Item | Disposition |
| --- | --- | --- |
| C 1 | the unchanged files not read line by line | **No finding.** Read `cmd_interact.go` (606) and `cmd_subscribe.go` (239) line by line: path parsing strict, batching as matterjs-server (`readBatch` 9), `CommandByName` nil-safe for an unknown cluster (`schema/lookup.go:142-145`), `interaction_timeout_ms` clamped (bound-43), timed writes, the subscription life cycle (priming → pending → sent after the response via `c.after`; `onClosed` idempotent; `endNodeSubscriptions` outside the conn lock). One boundary detail, not a finding: `cmd_interact.go:202` drops a `data_versions` entry for DataVersion 0, because go-fabric's facade encodes "no version" as 0 (`client/interaction/report.go:25-27` at v0.33.0) where matterjs-server prints `entry.version` (`ControllerCommandHandler.ts:1443-1444`); a genuine 0 is one in 2^32 and only loses the filter hint. The other unchanged files carry no delta and were read whole in phases 1–3 |
| C 2 | `ip_addr` vs `knownAddress` | Recorded: `docs/protocol.md:441-443` and `docs/by_design.md` B16 ("selects, it does not dial"). Not recorded: matterjs-server **ignores an `fe80` address** and has a discovery fallback, so an `ip_addr` the device does not announce commissions there and fails here after the whole search window. New row **SR-P4-wire-340** (note) |
| C 3 | `/ws` head-of-line in the budget | **No finding.** A frame waits for others only when `held + n > 32 MiB` (`serve.go:98`); Home Assistant's frames are KiB and a commissioning holds its few hundred bytes, so with the 16 MiB read limit (`controllerapi/api.go:443`) nothing HA sends waits on the bytes. The slot park on `/ws` is conc-281's |
| S 1 | seal-201's rating | **Re-rated to medium** (above) |
| S 2 | cfg-205's recipe | **Refuted by V8** (the ACL shows as group bits); a second `StateDirectory` instead, or owner question 4 |
| S 3 | `--bridge-passcode` over a stale sealed `bridge-credentials.json` | **No finding.** Fails closed: `unproven` names the file (`sealkey.go:318-331`) and the previous key is kept with that reason on every start; stand-alone only (the add-on has no passcode option). Goes into doc-202's corrected text ("retire after `previous_removed`") |
| D 1 | seal-310's window on a successful first start | **No separate row**: D's fix (write once, sealed, after the store opened) removes the window and the residue together (leak-203) |
| D 2 | conc-313 with a real node | **No new row.** Refusing `Delete`/`Create` once `l.done` is closed (the proposed fix) removes the race whatever `FactoryReset` does under a cancelled context; stays a note |
| D 3 | seal-199 and sup-09 not re-bitten | **Settled**: S's mutation table bit seal-199 (`TestRunRefusesThirdKeySettings` red); sup-09 is CI-only and read (`addon-image.yml:73-76`, `release.yml` full history) |
| B 1 | conc-280 at the defaults | Measured through the slots (V4, V6), not the bytes; stays low (above) |
| B 2 | conc-281 on `/ws` | **Inferred, no measurement**: 64 calls pending ≥ ~90 s needs Home Assistant to fire ≥64 concurrent commands at devices that do not answer for that long (the python client sends concurrently; go-fabric's own invoke bounds decide the duration). Possible in an outage of a large Thread network, not in normal use; the same fix covers it |
| B 3 | "about 64 MiB" at full size | **No finding.** The bound is arithmetic (budget 32 + one frame 16 + reply ceiling 16, `serve.go:30-32`); the tests measure the factor (P1/P8 within budget + one frame); a full-size measurement is test cost, not a doubt |

## New rows

| ID | Sev. | `file:line` at `08072b3` | Claim | Measured / inferred | Fix |
| --- | --- | --- | --- | --- | --- |
| SR-P4-bound-341 | low, **upstream candidate** (go-fabric) | `bridgeapi/commands.go:254` (`n.Aggregator().Batch`); `bridgeapi/declare.go:115` (`MaxDeclaredDevices = 8192`); go-fabric v0.33.0 `node/aggregator.go:691` | A declaration's cost is quadratic in its device count inside go-fabric's `Aggregator.Batch`: 1024 devices 4.2 s, 2048 17.6 s, 8192 8m9s (V7), all under `declMu`, so every `set`/`host` of the host waits that long; with a pipelining host it drives conc-280/281 | V4, V5 (pprof: `Batch.Add` → `servesExceptAtLocked` → `surfaceEntries` → `Device.Spec` per add, `findLocked` linear) | go-fabric issue (an index of served keys and endpoints per batch, the collision check once per commit), with V4 as its benchmark; here a test that a 1024-device declaration answers within a bound once the lift lands; until then `MaxDeclaredDevices`' comment ("far above a large home") should say what 8192 costs |
| SR-P4-wire-340 | note | `controllerapi/cmd_commission.go:225-231`, `:238-248`; `docs/protocol.md:441-443` | `ip_addr` restricts the search to a device that announces it, an `fe80` one included; matterjs-server ignores `fe80` and falls back to discovery (`WebSocketControllerHandler.ts:1405-1406` at `0bd06f22`; B16), so an address the device does not announce fails here after the whole search window where matterjs-server commissions | read | either record both sub-cases in `docs/protocol.md:441-443` (the `fe80` rule and "no fallback"), or — better, forward-looking — treat `ip_addr` as a preference: the device announcing it if one answers in the window, else the filter's device, and ignore `fe80` as matterjs-server does; red test with a fake discovery that never announces the address |

## Guards (one standing guard per confirmed class)

| Class | Rows | Guard | Where |
| --- | --- | --- | --- |
| The old seal key retired while a store needs it | seal-200, seal-201, doc-202 | (1) `unproven` lists the directory (`os.ReadDir`), with V2/V3's bracket case in `TestSealKeyPreviousRemove`; (2) the add-on performs the rename itself and refuses while `seal.key.previous` exists (owner question 3): a `test/addon/run_test.sh` case "new key requested while seal.key.previous exists → refused, both files unchanged"; (3) one retire criterion (`previous_removed`) in `addon/DOCS.md` and `docs/operations.md` | `make ci` (`go test`, `test-addon`) |
| A reader that stops reading | conc-280, conc-281 | `protocol.TestServeParkedReaderKeepsConnection` (real WebSocket pair, Keepalive 100 ms, slots full, open after 2 s) and `TestServeSmallFrameLane` (a small frame answered while the budget and slots are full); the `bridgeapi` form of B's P5 | `make ci`, `make race` |
| A secret written in clear under a seal key | leak-203 (+ seal-310) | D1's shape: a sealed first start that fails after the draw leaves no clear `bridge-credentials.json` | `make ci` |
| A life cycle left half-started | conc-240 | P5's shape in `sealstart_test.go`: `Start` fails, `Start` again succeeds after the cause is gone, `Shutdown(ctx)` returns within ctx | `make ci` |
| A fix whose guard cannot bite | test-282, test-311, test-312 | the missing red tests (P7 as `TestResultAnsweredOnce`; D2 and a Run-level `stopping()` check; D4 as `check-protection_test.sh` case 6, with the awk failing closed on any unrecognised job line); and the pre-merge bite table extended to every part of a multi-part fix | `make ci`, `make test-scripts`; the pre-merge read |
| Docs claims against code | doc-204, doc-283, doc-242, err-241, conc-313, leak-206, wire-340 | review-only (no mechanical guard); the fix wave's pre-merge read checks each sentence against its line | pre-merge read |
| A deploy recipe nobody ran | cfg-205 | the recipe run once on a systemd host and the output line in the report; optionally `systemd-analyze verify deploy/systemd/fabric-server.service` in the lint job | report; `ci.yml` lint (optional) |
| Upstream cost | bound-341 | go-fabric's benchmark (V4) in the issue; here a time bound on a 1024-device declaration after the lift | go-fabric; `make ci` after the lift |

## Convergence verdict

Run 2 has **one confirmed medium: SR-P4-seal-201** (irreversible loss of
the bridge stores' key through the add-on's documented rotation steps).
No high. conc-280 and conc-281 are confirmed at the defaults but stay low
(reach needs a large declaration and a pipelining host; nothing is lost);
seal-200 stays low (a bracket in a stand-alone path and no settings file
under the old key).

By the README's rule ("repeated until a run yields no new high or
medium") run 2 does not close phase 4. **A focused re-check suffices
after the fix**, not a full run 3: the medium is confined to the rotation
procedure (`script/run.sh`, `addon/DOCS.md`, `docs/operations.md`,
`internal/daemon/sealkey.go`), it is not a regression of run 1's code
but a gap in its procedure, and every other row is low or note. The
re-check: one verifier reads the fix wave's diff whole, bites each new
guard by mutation, re-runs V1–V3 and V6 against the fix, and reads the
rotation paths of the add-on and the stand-alone docs end to end (owner
question 5). Should that re-check find a new high or medium, a run 3
follows.

## Questions for the owner (wizard), recommendation first

1. **Scope of the fix wave.** *Recommended: every confirmed row with a fix
   (as decision 53), the go-fabric issue for bound-341, and the guards
   above.* Best architecture: yes — the lows are cheap and in the files
   the medium's fix touches anyway (sealing order, docs); leaving them
   re-reports them in every later review. Alternative: medium only
   (seal-201) plus the 280/281 fix — faster, leaves 11 lows open.
2. **Shape of the 280/281 fix.** *Recommended: both halves in
   `protocol.Conn.Serve` — a small-frame lane past the budget and the
   slots (size-keyed, bounded) and the keepalive suspended while the
   reader is parked — plus the go-fabric issue for the declaration's
   cost.* Best architecture: yes — the reader stays the one place both
   halves share, decision 54's "no close" becomes true, the protocol
   package stays free of command names, and the root of the long park is
   fixed where it lives. Alternatives: (b) keepalive only (281 fixed,
   280 stays: results still wait); (c) a `result` lane keyed on the
   command (needs a decode in the reader and `/bridge` knowledge in
   `protocol`); (d) amend decision 54 to "a park past three keepalive
   intervals closes" and document it (no code; copies a limitation
   matterjs-server does not have).
3. **Shape of seal-201's fix.** *Recommended: the add-on owns the
   rotation — the user puts the new key as `seal.key.new` (or switches an
   option), `run.sh` renames `seal.key` → `seal.key.previous` itself and
   **refuses while `seal.key.previous` exists** ("the last rotation has
   not finished: …, the log's `fabricserver.seal.previous_kept` says
   why"); `run.sh` warns on every start while `seal.key.previous` exists;
   the docs never ask for a rename.* Best architecture: yes — the
   invariant "a key is retired only on the daemon's proof" is then
   enforced by the software at the one step that destroys, not by a
   sentence; it fits decision 60 (one previous key, go-fabric's `Reseal`
   takes one previous sealer). Alternative: a key ring (every
   `seal.key.previous*` kept and tried) — no loss even on repeated
   rotations, but it hides unfinished rotations, grows without bound,
   needs a daemon change to try N keys per store and the docs to say when
   to clean up; better only if rotations are expected to overlap, which
   they are not. Minimal alternative: a docs step 0 and the warning only
   (the loss stays one careless rename away).
4. **Sealing under the shipped systemd unit (cfg-205).** *Recommended
   now: a second state directory (`StateDirectory=fabric-server
   fabric-server-seal`) in the unit, commented, and a systemd paragraph
   in "Sealing at rest", run once on a systemd host before it is
   documented.* Best architecture for later: the daemon reads systemd
   credentials natively (`$CREDENTIALS_DIRECTORY/seal.key`, accepting the
   read-only credentials file whose ACL the mode check now refuses),
   which allows `LoadCredentialEncrypted=` (a TPM-bound key: stronger than
   a file); a concept of its own, not this wave.
5. **After the fix: focused re-check or full run 3?** *Recommended: the
   focused re-check above.* Best architecture of the process: yes — the
   rule's intent (no unread high or medium) is met by reading the fix
   whole and the rotation paths end to end; a full run 3 re-reads ~6k
   unchanged lines for a fix of ~200. Alternative: the README's rule
   literally — a full run 3 over the fix wave's HEAD.
