# Phase 4, convergence run 2 — unit D (daemon, generator, tooling)

- **Unit:** D. **Model:** Opus. **Baseline:** `08072b3` (worktree `review/p4-r2`, HEAD `c32c8d6` = `08072b3` + the brief). Delta read first: `git diff fe322ae 08072b3 -- . ':!notes'`, every hunk in this unit's files.
- **Delta read whole (hunks and their context):** `internal/daemon/run.go` (1162: lines 300–720 whole, 1000–1030, 1150–1160), `registry.go` 570 (whole), `nodes.go` 458 (140–458), `teardown.go` 63 (whole), `daemon_test.go` (522–594), `teardown_test.go` 172 (whole), `registry_life_internal_test.go` (58–134); `internal/gen/bridge.go` (170–200) with `gen.go:375-440`; `internal/arch/arch_test.go` (exceptions, layers); `script/check-protection.sh` 65, `check-protection_test.sh` 103, `coverfloor/main.go` (100–200), `floors.txt` 22, `coverfloor/main_test.go` (delta), `citecheck/main.go` (660–750), `citations.txt` (delta), `citecheck/main_test.go` (delta); `test/addon/run_test.sh` 300 (whole) against `script/run.sh` (whole, S's); `Makefile` (delta), `.github/workflows/ci.yml` (job keys), `release.yml` (1–60, delta), `addon-image.yml` (20–170); `docs/operations.md`, `docs/protocol.md`, `changelog.md` (delta lines of this unit's claims); `go.mod` (ui `v0.18.0`).
- **Rest of the unit (unchanged since `fe322ae`, run 1 read it whole):** `operation.go` 85 (whole again), `surface.go` 118 (functions), `cmd/fabric-server/main.go` 46, `internal/version/version.go` 43 (whole again), `run.go` `ParseFlags` env loop (255–290); `guard.go:290-380` (S's file, for the passcode path of Run's start order); `sealkey.go:346-400` (S's, `removePrevious`/`explain`, for the start order).
- **Pinned sources:** go-fabric `v0.33.0` (`node/factory_reset.go:65-96`), go-fabric-ui `v0.18.0` (`go.mod`: requires go-fabric `v0.32.0`) from the module cache.
- **Scratch:** `$HOME/.cache/server-p4r2/D/` (overlays, probe tests, a copy of `check-protection.sh`); worktree untouched.

## Probes

| # | Command | Result line |
| --- | --- | --- |
| P1 | `go test -count=1 ./internal/daemon/ ./internal/gen/ ./internal/arch/ ./protocol/schema/ ./internal/sealfile/ ./cmd/... ./internal/version/ ./script/...` | all `ok` (daemon 49.4 s) |
| P2 | `go test -count=1 thingfabric.dev/go-fabric-ui/...` from this module (MVS: ui `v0.18.0` on go-fabric `v0.33.0`; its go.mod says `v0.32.0`) | `fabricui` ok, `fabricui/gofabric` ok, `internal/arch` ok, `internal/statusguard` ok |
| P3 | `golangci-lint run --enable-only staticcheck ./internal/... ./cmd/... ./protocol/schema/... ./script/...` | `0 issues.` (no SA1019) |
| M1 | overlay: `registry.go:399` `r.bounded(ctx, 30*time.Second)` → `context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)`; `go test ./internal/daemon/` | `ok … 52.883s` (no test red) |
| M2 | overlay: `registry.go:259` `lockWithin(ctx, &r.mu)` → `r.mu.Lock()` | `ok … 52.003s` |
| M3 | overlay: `run.go:677-679` `life.stopping()` removed | `ok … 49.112s` |
| M4 | overlay: `run.go` `reg.sealAtRest()` removed; `-run 'Seal|Rotation|Registry|Refuses'` | `--- FAIL: TestRunSealsBridgeCredentials` (row 193's guard bites) |
| M5 | overlay: `run.go:640-642` `seal.keep(...)` for a failed registry node removed | `ok` (redundant with `sealing.unproven`, no finding) |
| D1 | probe test (overlay): `Run` with `--bridge`, `--seal-key-file`, the default node's UDP port taken; then a second `Run` refused by `--vendor-id 65536` | `bridge-credentials.json sealed=false: {"passcode":35927687}`; `Run (vendor id refused): --vendor-id 65536 is above 0xFFFF` → `sealed=false: {"passcode":13549111}` |
| D2 | probe test: a registry `Delete` whose reset honours its context, `r.stopping()`, `stopAll` under a 200 ms teardown | at `08072b3`: `took 0s; Delete: … reset: context canceled`; with M1: `took 200ms; Delete: <nil>` (3.4 s run: the Delete finished after the stop gave up) |
| D3 | probe test, `-count=3`: `r.stopping()` first, then a page's `Delete` and `Create` | `Delete after stopping: <nil>; resets called 1`; `Create after stopping: hall <nil>` (3 of 3) |
| D4 | `check-protection.sh` copied, stub `gh` requiring `lint`,`other`; `ci.yml` with jobs `newguard` (named), `lint: # the linters` (named), `other` | `every ci.yml job is a required check of main (2 jobs)`, `exit 0` — `newguard` unrequired |

## Findings

| ID | Sev. | `file:line` at `08072b3` | Claim |
| --- | --- | --- | --- |
| SR-P4-seal-310 | low | `internal/daemon/run.go:367-377` (`:370`), `:457-459`, `:635-639`; `guard.go:325-330` (unit S); `docs/operations.md:329-330` | Under `--seal-key-file`, a drawn default-node passcode is written to `bridge-credentials.json` in clear (Run passes `sealfile.Keys{}`), before any start check that follows; sealed only after the default node's store opened. A start that fails in between leaves it in clear; the docs say it "is written sealed at once" |
| SR-P4-test-311 | low | `internal/daemon/registry.go:399`, `:259-262`; `run.go:677-679`; `teardown_test.go:96-151` | Three of SR-P4-conc-110's four fix parts are unguarded: `Delete`'s `bounded` context, `stopAll`'s `lockWithin` and Run's `life.stopping()` can each be reverted with `internal/daemon` green (M1–M3); only the erase half has a red test |
| SR-P4-test-312 | low | `script/check-protection.sh:29-30` | The SR-P3-sup-41 guard (as fixed by SR-P4-test-112) still passes with an unrequired job: a job key with a trailing comment is not recognised as a job, and its `name:` overwrites the previous job's (D4) |
| SR-P4-conc-313 | note | `internal/daemon/nodes.go:228-231`; `registry.go:317-318`, `:393-402` | `stopping()` says no erase or Delete "starts any more"; only `erase` checks `l.done`. A page's `Delete` or `Create` arriving after the stop began (the pages serve until the deferred web stop, up to ~10 s later) runs (D3) |

## Details

### SR-P4-seal-310 — low

- **Claim.** Decision 61 seals `bridge-credentials.json` with the `--seal-key-file` key. Run reads or draws the passcode at `run.go:367-377`, before `openSealing` (`:432`), with `bridgePasscode(c, sealfile.Keys{})` (`:370`). With no file yet, `bridgePasscode` draws and writes it under `keys.Current`, which is nil here (`guard.go:325-330`), so `sealfile.Seal` writes clear JSON. The file is sealed only at `:635-639` (`resealCredentials`, set at `:457-459`), after the default node's store opened. Every start check between `:370` and `:635` can stop the start and leave the drawn passcode in clear: `--vendor-id`, the node radio, the labels, trust, `checkBridgeConfig`, `nodes.json`, the listener, the seal key, the controller's database, the default node's start. A clear file is sealed by a later successful start. It stays in clear for good if the operator then switches to `--bridge-passcode`, because `passcodeKept` is false and nothing rewrites the file. `docs/operations.md:329-330` says "a passcode drawn under a key is written sealed at once". The comment at `guard.go:298-299`, "a drawn passcode is written under the current key", holds for the function but not for Run's call.
- **Reference.** Decision 61; `docs/operations.md:318-332`.
- **Measured.** D1: `bridge-credentials.json sealed=false: {"passcode":35927687}` after a start whose default node could not bind its port; `sealed=false: {"passcode":13549111}` after a start refused at `--vendor-id`, before the key was even read.
- **Inferred.** The window also opens on every successful first sealed start, including the add-on's first start with `seal_databases`, for the time until the node's store opens: mode 0600, under `--storage-path`, which the threat model counts as backed up. Decision 8 reach: a reader of the storage directory or of a backup taken in that state. The passcode commissions the default node while it has no fabric. Rated low: a secret at rest outside its sealing on a failed or interrupted start, with no network reach.
- **Why the order is deliberate, and the fix.** Writing the file sealed under a key created in this start would orphan it whenever `explain` removes that key again (`sealkey.go:387-393`). So the draw should not be written before the key is proven. Draw in memory. With a key, write the file once at `:635`, sealed, after the store opened. Without a key, write it at the draw as today. A start that fails before the node opened leaves no file, and the next start draws again; no node ran with that passcode, so nobody has commissioned it. Then correct `operations.md:329-330` (for example: "a passcode drawn under a key is written sealed once the first device node's store opened") and the comment at `guard.go:298`.
- **Red test.** D1's shape in `internal/daemon`: a sealed start whose default node fails leaves no `bridge-credentials.json` in clear (none, or `sealfile.IsSealed`).

### SR-P4-test-311 — low (a run-1 fix whose guard covers one part of four)

- **Claim.** SR-P4-conc-110 was fixed in four parts. (a) `h.stop` takes `h.mu` with `lockWithin` (`nodes.go:174`). (b) `erase` and `Delete` run under `l.bounded`, which `stopping()` cancels (`nodes.go:331`, `registry.go:399`). (c) `stopAll` takes `r.mu` with `lockWithin` (`registry.go:259`). (d) Run calls `life.stopping()` at the stop (`run.go:677-679`). The register names `TestStopBoundedWhileAnEraseRuns` and `TestLockWithin` as the guard. Both drive only the erase path, and the test calls `life.stopping()` itself. The Delete half (b, c) and Run's call (d) each revert with the package green.
- **Measured.** M1 (Delete's `bounded` → plain 30 s timeout): `ok`. M2 (`stopAll` → `r.mu.Lock()`): `ok`. M3 (Run without `life.stopping()`): `ok`. D2 shows the reverted M1 is observable: `stopAll` gives up at the 200 ms budget, and the Delete completes 3 s later, after the stop.
- **Inferred.** Reverting (d) leaves every erase and Delete in flight at the daemon's stop running on its own 30 s. That is the defect conc-110 fixed, with nothing red.
- **Fix.** (1) D2 as a test: a registry `Delete` with a reset that honours its context, `stopping()`, then `stopAll` under a 200 ms teardown. It must end within about the budget, with the Delete failing (red under M1 and M2). (2) A Run-level check that the stop cancels an erase in flight. For example, `TestRunServeFailureShutsDown`'s seam with an erase through `life`, or a seam counting `stopping()` (red under M3).

### SR-P4-test-312 — low (SR-P4-test-112's class, a form its fix does not cover)

- **Claim.** The awk at `check-protection.sh:29` recognises a job only when its key line is exactly `  <id>:` followed by optional white space. A key line with a trailing comment, such as `  lint: # the linters` (valid YAML), matches nothing. That job's `name:` (`:30`) then overwrites the name of the job before it, and the earlier job is never compared with the required checks. Any other job-key form the pattern misses (a quoted key, a flow mapping) is skipped the same way, silently. The guard therefore fails open, the same consequence as test-112, which the verifier rated low.
- **Measured.** D4: a `ci.yml` with `newguard` (named, not required), `lint: # the linters`, `other` → `every ci.yml job is a required check of main (2 jobs)`, exit 0.
- **Inferred.** Today no `ci.yml` job key carries a comment (all eleven keys at `:38-249` are bare), so nothing is unguarded now. The next edit that comments a key escapes the nightly check.
- **Fix.** Fail closed. Accept `^  [A-Za-z0-9_-]+:[[:space:]]*(#.*)?$` as a job key, and exit 2 on any other non-comment line at two-space indent inside `jobs:`, as the script already does for an unexpanded `${{`. Red test: D4's fixture as case 6 of `check-protection_test.sh`.

### SR-P4-conc-313 — note

- **Claim.** `nodes.go:228-230` says: "stopping marks the daemon's stop: an erase or a Delete in flight is cancelled, and none starts any more." Only `erase` refuses after it (`nodes.go:339-341`). `Delete` (`registry.go:393-402`) derives its context from `l.done`, which is already done. `context.AfterFunc` then cancels from its own goroutine, so the reset races the cancellation. With a fast reset it completes; with a real node it can stop between removing fabrics and erasing the store, leaving the entry `unreset`. `Create` (`registry.go:317`) does not look at `l.done` at all. The pages serve until their deferred stop, which runs after `shutdownHalves` and the API's `Shutdown` (`run.go:680-694`, up to ~10 s). In `TestRunServeFailureShutsDown`'s path (a failed listener), the daemon's `ctx` is never cancelled, so a `Create` there starts a node that `stopAll` must catch.
- **Measured.** D3: after `stopping()`, `Delete … <nil>; resets called 1` and `Create after stopping: hall <nil>` (3 of 3).
- **Inferred.** No exploit path (admin-only, and the stop follows). The outcome of a Delete in the stop window depends on a race. The comment overstates the fix.
- **Fix.** Check `l.done.Err()` first in `Delete` and `Create`, as `erase` does ("the daemon is stopping"), or correct the comment. Red test: D3 expecting both refused.

## Run-1 fixes and their red tests (this unit)

| Row | Fix at `08072b3` | Test that goes red when reverted |
| --- | --- | --- |
| SR-P4-conc-110 | `lockWithin`, `l.bounded`, `stopping()` | erase half: `TestStopBoundedWhileAnEraseRuns` (lock and stopping), `TestLockWithin`. **Delete half and Run's `stopping()` call: none** (M1–M3, test-311) |
| SR-P4-err-111 | `serveErr` through the shutdown, `serveAPI` seam | `TestRunServeFailureShutsDown` (server_shutdown expected; a return at once fails it; the pre-merge read bit it) |
| SR-P4-test-112 | awk falls back to the key, `key (os)` | `script/check-protection_test.sh` cases 2–3 (in `make ci` and the lint job); a commented key still escapes (test-312) |
| SR-P4-gen-113 | `secret(s, a.Effective.Secret)` in `declarationSchema` | `protocol/schema.TestSecretInJSONSchema` over both schemas; `TestCommittedOutputIsCurrent` holds the regenerated file |
| SR-P4-cite-114 | `modulePins` from `go list -m` | `TestResolveAtModulePin` (resolution and the pins against `go.mod`) |
| SR-P4-doc-115 | `operations.md:855-856` → `commissioning.ble.start` | citecheck (`go-fabric@v0.33.0:node/commissioning.go:399-400` in the table) |
| SR-P4-test-117 | no floor → fail; `cmd/fabric-server 0` | `coverfloor`'s `TestCheck` (the `has no floor` case) |
| SR-P4-test-193 (row of the pre-merge read, run.go half) | `reg.sealAtRest()` after the default node | `TestRunSealsBridgeCredentials` reads `nodes.json` (M4: red) |
| SR-P4-seal-199 (run.go order) | `seal.checkFile(server.json)` before `resealController` | `TestRunRefusesThirdKeySettings` (pre-merge bite table; not re-run here) |

## Clean

- `internal/daemon/registry.go` apart from conc-313: `unseal`/`load`/`sealAtRest`/`save` correct for clear, sealed, previous-key and missing files (`reseal` only with a current key; `publish` after `unseal`); `startAll`'s failed keys feed `seal.keep` (redundant with `unproven`, M5); lock order unchanged (`r.mu` → `h.mu`, erase `h.mu` → `l.mu`).
- `internal/daemon/nodes.go` apart from conc-313: `lockWithin` correct (both select arms of an abandoned attempt release the lock, `TestLockWithin`); `erase` after a cancelled reset does not restart (`err = ctx.Err()`).
- `internal/daemon/teardown.go`: the new reason text matches the behaviour.
- `internal/daemon/run.go` beyond test-311 and seal-310: the start order of sealing holds. `nodes.json` and a sealed credentials file open after `openSealing` and before any store, nothing is written under a key this start created before a store proved it (`explain`'s removal stays safe), `server.json` is checked before `resealController`, and `removePrevious` comes after every start that registers a store. The err-111 path works and returns `serveErr` after the shutdown. `warnPlainToken` and the flag/env mapping of `--seal-key-previous-remove` (needs-check at `sealkey.go:76`) are fine. `docs/operations.md` "Stopping" (5 + 5 + 5 + 30 ≈ 45 s, under the add-on's `timeout: 60`) agrees with `run.go:680-694`, `web.go:241-244` and `teardown.go`.
- `operation.go`, `surface.go`, `cmd/fabric-server/main.go` (exit 1 on a `Run` error, as the changelog says), `internal/version`: clean.
- `internal/gen` (the gen-113 hunk: the mark after the nullable wrap, as in `jsonSchema`); `protocol/schema/lookup.go`, `model.go` (unchanged): clean.
- `internal/arch`: the `cluster/spec` exception names exactly the symbols `bridgeapi/kit.go` uses (`Lookup`, `Cluster`, `Request`, `Response`, `AttributeField`, `CommandField`, `Field`, `DecodeAttribute`, `Convert`, `Stored`, `Encodable`); `internal/sealfile` layer entries are right.
- `script/coverfloor`: no-floor and floor-without-statements both fail; `cmd/fabric-server 0` is consistent with `ci.yml:176` running `--version`. `script/citecheck`: clean.
- `test/addon/run_test.sh`: all 17 cases assert status, files, modes, env and log absence; each `/data`/`/config` anchor is asserted; no case that cannot fail.
- `Makefile` (`test-scripts` in `ci` and `SHELL_SCRIPTS`, `FuzzFoldKey` in `fuzz-smoke`), `ci.yml` (lint job runs `make test-scripts`), `release.yml`/`addon-image.yml` `:latest` steps (full history fetched in both jobs, `vX.Y.Z` only, empty output line is no tag): clean as build/test logic.
- go-fabric / go-fabric-ui boundary after the ui `v0.18.0` lift: no SA1019 (P3); go-fabric-ui `v0.18.0`'s own tests pass on go-fabric `v0.33.0` (P2).

## Not settled

1. seal-310's realistic exposure window on a successful first sealed start (draw → the default node's store opened) was not timed; D1 measures only the failed-start residue.
2. conc-313 with a real node: whether `FactoryReset` under a context cancelled during its run (Delete in the stop window) leaves the fabrics removed and the store un-erased was not reproduced. The fabrictest node finished before the cancellation in 3 of 3 runs.
3. `TestRunRefusesThirdKeySettings` (seal-199) and the `:latest` steps (sup-09, CI only) were not re-bitten here; I relied on the pre-merge bite table.
