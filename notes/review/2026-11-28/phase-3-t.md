# Phase 3, unit T (arch and tests)

- **Baseline:** origin/main `9098388` (#99). The review worktree is at `652bfd5` on `review/p3`, which adds notes only (`git diff --stat 9098388 652bfd5`: 2 files under `notes/`), so every `file:line` below holds at `9098388`.
- **What I read:** the brief; README ("Aspects", "Method per phase", "Finding IDs", "Phase 3 units"); `decisions.md` 16, 18, 23, 26, 31; the three registers, including every standing-guard section; `CLAUDE.md` "Rules"; `internal/arch/arch_test.go` (all of it); `Makefile`; `.github/workflows/ci.yml` and `nightly.yml`; `script/coverfloor`; `test/compat`; `script/run.sh`. In the tests I read `t.Skip`, `time.Sleep`, the goroutine-leak and heap guards, the refusal tests of the decisions, and the fuzz targets. I also read the Home Assistant core `2026.11.0` call sites under `homeassistant/components/matter`.
- **What I ran:**
  - Arch mutations: four, all stayed green.
  - The `/bridge` token mutation against the whole `internal/daemon` package: green (`ok … 37.879s`).
  - Three red or probe tests.
  - A flake loop of four `bridgeapi` tests (`GOMAXPROCS=1`, `-cpu 1`, `-count 25` and 10).
  - `go test -cover` on four small packages.
  - An AST scan for tests without assertions.
  - The `/ws` command coverage of the compat job.
  - CI history: `gh run list --workflow ci.yml --branch main -L 40`, and the failed and coverage job logs.
  - Not run: no `make ci`, `make race` or whole-tree run (as the brief says).
- **Scratch tree:** `~/.cache/server-p3/t/tree`, detached at `652bfd5`. It holds three files, all uncommitted: `bridgeapi/p3_t_response_internal_test.go` (red), `internal/daemon/p3_t_bridgetoken_test.go` (a guard: green on the baseline, red under the mutation), and `controllerapi/p3_t_commission_test.go` (a probe, green). The mutations were reverted. Logs are in `~/.cache/server-p3/t/` (`mut-bridge-token.log`, `flake-sleep.log`, `stalled*.log`, `ci/*.log`).

## Findings

| ID | Sev. | `file:line` | Claim |
| --- | --- | --- | --- |
| SR-P3-test-01 | medium | `internal/daemon/gates_test.go:276`, `internal/daemon/http.go:117` | Nothing checks that `/bridge` sits behind the token (decision 16, SR-P0-auth-31). Moving `/bridge` out of `RequireToken` leaves `internal/daemon` green |
| SR-P3-test-02 | medium | `test/compat/test_python_client.py:101-108`, `:188-205`, whole file | The compat job runs 23 of 56 `/ws` commands. The integration's main path never runs against the pinned client: `send_device_command` (13 call sites), `write_attribute` and `attribute_updated`. Two assertions cannot fail |
| SR-P3-test-03 | low | `controllerapi/commands_test.go:399-400` | The skip fires on every run (since `e65f9ff`, S3), so the NotDiscovered and PasscodeMismatch refusals of `TestCommissionFailures` are never asserted. The skip names no issue |
| SR-P3-test-04 | low | `internal/arch/arch_test.go:114-122`, `:173-176`, `:23` | The layer rule judges only the packages listed in `layers`, and has no self-test. A new `protocol/wire` that imports `controllerapi` and go-fabric's `controller` passes. So does `ok := true`, a wrong `module` constant, or `controllerapi` importing go-fabric-ui |
| SR-P3-brdg-05 | low | `bridgeapi/kit.go:359-369` | `decodeResponse`, which reads a `/bridge` host's command response (untrusted), applies neither the duplicate-member rule (SR-P1-data-90) nor `MaxNesting` (SR-P2-bound-43). No fuzz target covers it |
| SR-P3-test-06 | low | `script/coverfloor/floors.txt:3-10` | The floors sit far below the measured coverage: `protocol/schema` 75 against 87.0, `internal/daemon` 84 against 90.1, `bridgeapi` 86 against 90.8. Phase 0 set them at "measured minus two" (SR-P0-test-02); nothing keeps that rule |
| SR-P3-test-07 | low | `bridgeapi/bounds_test.go:194-198` | `TestStalledClientClosed` bounds the process-wide `HeapInuse`, so the result depends on what ran before it. It failed 8 of 25 and 1 of 10 runs beside three neighbour tests at `GOMAXPROCS=1` |
| SR-P3-test-08 | low | `bridgeapi/inprocess_test.go:283`, `:304`, `bridgeapi/surface_test.go:391`, `bridgeapi/bounds_test.go:156` | A fixed sleep after `host.Close()` before the next client or write. This is the class `b48114f` fixed in two sites, and no guard stops it coming back |
| SR-P3-test-09 | low | `bridgeapi/leak_test.go:30`, `:96-101` | The `/bridge` goroutine-leak guard counts every goroutine in the process (`runtime.NumGoroutine`). The sibling in `controllerapi` was fixed to count only this repository's (`98cd3f7`, `a519418`) |
| SR-P3-test-10 | low | `script/run.sh:30-43` | The add-on half of decision 16 is untested: the token drawn under `/data`, its copy to `/config`, and the stop when no token can be drawn. No shellcheck runs in any workflow (unit D) |
| SR-P3-api-11 | note | `internal/daemon/http.go:27-44`, `internal/daemon/nodes.go:336`, `internal/arch/arch_test.go:125-128` | `Mux`, `MuxWith`, `MuxNodes` and `BridgeHalf` are exported with no production caller; they are test seams for `controllerapi` and `bridgeapi`. `testLayers` lets those tests import `internal/daemon`, and the harnesses bypass `apiHandler` |
| SR-P3-test-12 | note | `Makefile:83-98` | `fuzz-smoke` lists its targets by hand (15 of 15 today). Nothing fails when a new `Fuzz*` is missing from the list |
| SR-P3-test-13 | note | `internal/daemon/hostsecrets_test.go:28-31` | A leak guard (go-fabric-ui's host-secrets fixture) skips when `go list -m` fails. No issue is named, and it skips in CI as well |
| SR-P3-test-14 | note | `controllerapi/camera_events_internal_test.go:125-131` | `TestSignalRefusedIsNoEvent` asserts only that nothing panics (the AST scan found it as the one test without a single assertion call) |

Counts: 0 high, 2 medium, 8 low, 4 note.

## Details

### SR-P3-test-01 (medium): `/bridge` is not checked to sit behind the token

- **Claim:**
  - Decision 16 and SR-P0-auth-31 (status fixed, `8301b16`) say "`/bridge` needs the same token".
  - `TestTokenForms` (`internal/daemon/gates_test.go:254-291`) asks only `/health`, `/metrics`, `/schema` and `/ws` (`:276`). Its handler is built with `newBridgeRoutes()` with no half, and `muxRoutes` registers `/bridge` only when a default half exists (`internal/daemon/http.go:62`), so `/bridge` would be 404 there anyway.
  - The `bridgeapi` harnesses dial through `daemon.MuxWith(…, "", …)` with no token (`bridgeapi/harness_test.go:115`).
  - So no test asks `/bridge` or `/bridge/<key>` without the token. The token wrapper at `http.go:117` holds today only by construction.
- **Severity:** medium. A `/bridge` client declares devices into a commissioned fabric (threat model). A refactor that routes `/bridge` around the token would ship green, and the fixed row promises this guard.
- **Measured:**
  - In the scratch tree, `http.go:117` was replaced by a handler that serves `/bridge*` from the bare mux and everything else through `RequireToken`.
  - `go test -count=1 ./internal/daemon/` stayed green: `ok … 37.879s`, exit 0 (`mut-bridge-token.log`).
  - The guard `internal/daemon/p3_t_bridgetoken_test.go` (`TestP3TBridgeBehindTheToken`: two halves, `/bridge`, `/bridge/second`, `/bridge/default`, with no token and with a wrong one) went red under the mutation: `/bridge/default without the token: 503, want 401`. It is green on the baseline.
- **Fix:**
  - Copy the guard in.
  - Add `/bridge` to `TestTokenForms`' path list, with a served half.

### SR-P3-test-02 (medium): the compat job misses the integration's main path

- **Claim:**
  - The compat job is the one place where the client Home Assistant pins (`matter-python-client` 1.5.5) parses this server's frames.
  - It reaches 23 of the 56 commands in `controllerapi/dispatch.go`.
  - Home Assistant core `2026.11.0` (`git -C ../core show 2026.11.0:homeassistant/components/matter/*.py`) calls these, and the job runs none of them:
    - `send_device_command` (13 call sites, every entity action)
    - `write_attribute`
    - `get_diagnostics` and `node_diagnostics`
    - `commission_with_code`
    - `set_thread_operational_dataset`
    - `remove_matter_fabric`
    - `check_node_update`
    - `camera_provide_ice_candidates`
  - Nor does it wait for an `attribute_updated` event, which the entities subscribe to.
  - Two assertions cannot fail:
    - `test_discover` (`:101-108`) with `COMPAT_BRIDGE=1` loops over `found` and passes on an empty list.
    - `test_event_subscription` (`:188-205`) asserts only `data is not None`.
- **Severity:** medium. A shape drift in `device_command`'s arguments or in `attribute_updated` would break every Home Assistant user's device control while the compat job stays green. The Go side checks shapes against docs fixtures, but not against the client's own parsing.
- **Measured:**
  - CI run 47173213137, job 144491939509: `11 passed in 7.40s`, none skipped (all 11 tests ran, with the bridge).
  - The command coverage script (dispatch keys against `send_command` strings and client methods) printed the covered and not-covered lists.
  - The Home Assistant call-site counts are from the grep above.
- **Inferred:** the commissioned reference bridge makes these calls cheap (it has an OnOff light), so the gap is cost-free to close.
- **Fix:** after commissioning:
  - `send_device_command` On/Off, then wait for `ATTRIBUTE_UPDATED` on `*/6/0`.
  - `write_attribute` on a writable attribute.
  - `get_diagnostics` and `node_diagnostics` (the client parses `ServerDiagnostics`).
  - `commission_with_code` on the bridge's manual code (or after `remove_node`).
  - `set_thread_operational_dataset` and `remove_matter_fabric` on a missing node (the error shape).
  - `test_discover`: assert at least one result when `BRIDGE_DISCRIMINATOR` is set.

### SR-P3-test-03 (low): `TestCommissionFailures` skips on every run

- **Claim:**
  - The site device takes `fabrictest.DefaultDiscriminator` 3840 (go-fabric `v0.32.0` `fabrictest/device.go:37`, `:321`).
  - 3840 >> 8 == 15, so `if e.dev.Discriminator()>>8 == 15 { t.Skip(…) }` (`controllerapi/commands_test.go:399-400`) fires on every run.
  - Everything after it is dead: the `commission_with_code` NotDiscovered case (`:402-406`) and the PasscodeMismatch case (`:407-411`).
  - The skip came in with S3 (`git log -S'takes discriminator 15'`: `e65f9ff`, 2026-10-25) and names no issue.
  - `ReasonNotDiscovered` and `ReasonPasscodeMismatch` (`controllerapi/errors.go:76-78`) appear in no other test.
- **Measured:**
  - `go test -run '^TestCommissionFailures$' -v ./controllerapi/` → `commands_test.go:400: the site device takes discriminator 15 --- SKIP`.
  - With the skip removed, the code commissions the site device: `commands_test.go:401: want error 1, got <nil>`. The test's premise is wrong, not only its skip.
  - The probe `controllerapi/p3_t_commission_test.go` (the PasscodeMismatch case on its own) passes, so the server behaves and only the guard is missing.
- **Fix:**
  - Give this test's site device a discriminator whose short form is not 15 (an `envOptions` field), or use a manual code of another short discriminator.
  - Turn the skip into `t.Fatalf`, so a fixture change shows up as a failure.

### SR-P3-test-04 (low): the layer rule has gaps and no self-test

- **Claim:**
  - `CLAUDE.md` "Rules": `internal/arch` "fails the build on an import below" the facades, and its header (`arch_test.go:4-7`) says "the layers of the server keep their order".
  - The facade half holds: `TestGuardRefuses` covers it, and there is a `judged == 0` bite line.
  - The layer half is weaker:
    - It judges only the packages listed in `layers` (`:114-122`); `if !ruled { continue }` at `:174-176`.
    - A new package under `protocol/` is not judged at all, and `TestProtocolKnowsNoGoFabric` (`:271-292`) reads only the two named directories.
    - It has no counterpart of `TestGuardRefuses` and no bite line for the module path.
    - Imports of `thingfabric.dev/go-fabric-ui/…` are judged nowhere, though only `internal/daemon` uses them.
  - Smaller points:
    - `TestGuardRefuses` lists `{"controllerapi","tlv"}` twice (`:219`, `:232`) and the gone `internal/wire` (`:233`).
    - The go-fabric root package `thingfabric.dev/go-fabric` (doc-only, `doc.go`) falls outside the `goFabric` prefix with its trailing slash. It is harmless today.
- **Measured** (scratch tree, `go test -count=1 ./internal/arch/`, all `ok`):
  - (a) A new `protocol/wire/wire.go` importing `…/controllerapi` and `thingfabric.dev/go-fabric/controller` (it builds): ok.
  - (b) `controllerapi/p3_t_mut.go` importing `go-fabric-ui/fabricui/gofabric`: ok.
  - (c) `ok := dep == pkg` → `ok := true`: ok.
  - (d) `module = "example.com/moved"`: ok.
- **Fix:**
  - Judge every package of the module: an unlisted package is an error, and a prefix rule covers `protocol/...`.
  - Add a `TestLayersRefuse` with refused and allowed pairs, plus a `judgedLayers > 0` bite line.
  - A go-fabric-ui rule (only `internal/daemon`).
  - Drop the duplicate and dead cases.

### SR-P3-brdg-05 (low): `decodeResponse` lacks the duplicate-member and nesting rules

- **Claim:**
  - The threat model counts what a `/bridge` client can make the server do.
  - Declarations and patches go through `uniqueKeys` (`bridgeapi/declare.go:127`, `bridgeapi/kit.go:210`), which refuses a member given twice and a document nested deeper than `MaxNesting` 32.
  - A host's command response goes to `decodeResponse` (`bridgeapi/kit.go:342`, `:359-369`), plain `encoding/json` with `DisallowUnknownFields`. A member given twice is accepted (last wins), any depth up to the stdlib's limit is decoded, and no fuzz target reaches it.
  - This is the same defect class as data-90 and bound-43, missed on one parse site.
- **Measured:** the red test `bridgeapi/p3_t_response_internal_test.go`:
  - `a response giving a member twice was accepted (status 2)`
  - `a response nested 129 levels was accepted`
- **Fix:**
  - Run `uniqueKeys(raw, "response")` before the decoder.
  - Add `FuzzDecodeResponse` to `make fuzz-smoke`.

### SR-P3-test-06 (low): the coverage floors are not a ratchet

- **Claim:** `floors.txt` against the measured coverage at `9098388`:

  | Package | Floor | Measured | Slack (points) |
  | --- | --- | --- | --- |
  | `protocol/schema` | 75 | 87.0 | 12 |
  | `internal/daemon` | 84 | 90.1 | 6.1 |
  | `bridgeapi` | 86 | 90.8 | 4.8 |
  | `controllerapi` | 82 | 85.2 | 3.2 |
  | `protocol` | 93 | 96.0 | 3 |

  - Phase 0 set the floors at "measured minus two" (SR-P0-test-02), and `coverfloor`'s doc calls them a ratchet. Phase 1 and 2 added tests without raising them, and `coverfloor` does not report slack.
  - `-coverpkg=./...` also counts a package as covered by other packages' tests. Measured alone, `client` is at 5.4% and `protocol/schema` at 61.1%; their floors (81, 75) are met only through the integration tests of `controllerapi` and `bridgeapi`.
  - `script/coverfloor` itself has no test (0.0%).
- **Measured:**
  - CI coverage job 144491939303 (run 47173213137): `bridgeapi 90.8% floor 86.0%`, `internal/daemon 90.1% floor 84.0%`, `protocol/schema 87.0% floor 75.0%` and so on.
  - Locally: `go test -cover ./protocol/schema ./client` → 61.1% and 5.4%.
- **Fix:**
  - Raise the floors to measured minus two.
  - Make `coverfloor` fail (or warn in CI) when the slack exceeds three points, so the ratchet is kept by the tool.

### SR-P3-test-07 (low): `TestStalledClientClosed` bounds the whole process heap

- **Claim:** the test bounds `after.HeapInuse - before.HeapInuse` to 16 MiB (`bridgeapi/bounds_test.go:181-198`). That counts the heap of the whole process, including what earlier tests' environments (go-fabric goroutines, async cleanups) still allocate or free.
- **Measured** (scratch tree, `bridgeapi.test` built once):
  - `GOMAXPROCS=1 -test.run '^(TestBridgeOneClient|TestDeclareForgetRefusedAtCall|TestBridgeWrites|TestStalledClientClosed)$' -test.count 25 -test.cpu 1`: 8 of 25 `TestStalledClientClosed` failed ("the half holds 16…26 MiB more for one client that reads nothing").
  - The same four tests with `-test.count 10`: 1 of 10 failed.
  - Alone: 10 fresh runs at `GOMAXPROCS=1` and 10 with the default, 0 failures. With `TestBridgeWrites` only, ×10: 0.
  - CI has not failed on it (40 main runs).
- **Inferred:** a slow or loaded runner, or a new test before it, would make it flake. Phase 2's lesson on caps and slow CI applies.
- **Fix:** bound the half's own held bytes rather than the process heap: `protocol.MetricQueuedBytes` through the test's `counterSink`, or the half's reply-ceiling accounting. Otherwise settle first (wait for the earlier environments' goroutines to end) and keep `HeapInuse` as a secondary check.

### SR-P3-test-08 (low): fixed sleeps after a client's close

- **Claim:** `b48114f` replaced "sleep, then dial" after a client's close with `redialBridge`, because the half drops the old client asynchronously. That fixed the flake of `TestWindowCodesAcrossReconnectAndRestart`. Four sites of the same class remain:
  - `inprocess_test.go:283`: sleep 50 ms, then a write expected to be refused without a host.
  - `inprocess_test.go:304`: sleep 50 ms, then `dialBridge`.
  - `surface_test.go:391`: sleep 50 ms, then `dialBridge`.
  - `bounds_test.go:156`: sleep 200 ms, then a raw dial expected to be admitted.

  The README's "one standing guard per defect class" has no guard for this class.
- **Measured:** 25 runs at `GOMAXPROCS=1` of `TestBridgeOneClient`, `TestDeclareForgetRefusedAtCall` and `TestBridgeWrites` gave no failure of these sites (`flake-sleep.log`).
- **Inferred:** the risk is the one `b48114f` measured, on a slower runner.
- **Fix:**
  - Use `redialBridge` for the dials.
  - For `:283`, wait until the half has no client (`waitUntil` on `Health` or a `test_hold`-style seam).
  - A guard: a test in `internal/arch` or a lint grep that refuses `time.Sleep` on the line after a `Close()` in `_test.go` files of the halves.

### SR-P3-test-09 (low): the `/bridge` leak guard counts every goroutine

- **Claim:**
  - `bridgeapi`'s `TestNoGoroutineLeakPerClient` compares `runtime.NumGoroutine()` before and after, with a slack of 5 (`leak_test.go:30`, `:96-101`). That includes go-fabric's node and controller goroutines in the environment.
  - Phase 2 changed the `controllerapi` sibling to `serverGoroutines()`, which counts only this repository's frames and drops tests parked in `t.Parallel` (`controllerapi/goroutineleak_test.go:24-43`). The reason: foreign goroutines (go-fabric's abandoned establishments, about 11 s) had failed it on 386.
  - Foreign goroutines ending during the 30 rounds can also hide a small leak of the half.
- **Measured:** none. No mutation was run on this guard.
- **Inferred:** the same class as the fixed sibling.
- **Fix:** move `serverGoroutines` to a shared helper (or copy it) and count the half's frames (`go-fabric-server/bridgeapi.`, `protocol.`, `client.`).

### SR-P3-test-10 (low): `run.sh` is untested (unit D)

- **Claim:**
  - Decision 16's add-on half lives in `script/run.sh:14-43`: the token drawn into `/data/api_token` (64 hex digits, `umask 077`), the stop with "Could not draw an API token", and the copy to `/config/api_token`.
  - No test runs it. No workflow runs shellcheck on it. CI builds the add-on image (`ci.yml:172-173`) but never starts it.
  - P0-PM-11 (`4b9515c`) fixed the 64-hex check without a guard.
- **Measured:** `grep -rn 'script/run.sh\|shellcheck\|bats' .github/workflows Makefile`: no hit beyond `addon/Dockerfile`'s `COPY`.
- **Fix:**
  - A small `bash` test with a stub `bashio`: a missing token is drawn and copied, a malformed one is replaced, a failing `od` stops the add-on.
  - `shellcheck script/run.sh test/compat/run.sh` in the lint job.

### SR-P3-api-11 (note): exported test seams in `internal/daemon`

- **Claim:**
  - `Mux`, `MuxWith`, `MuxNodes` and `BridgeHalf` (`internal/daemon/http.go:27-44`, `nodes.go:336`) have no caller outside tests. `Run` composes the surface with `apiHandler` and `muxRoutes` (`guard.go:247-257`).
  - They exist for `controllerapi`'s and `bridgeapi`'s harnesses (`controllerapi/harness_test.go:167`, `bridgeapi/harness_test.go:115`). `internal/arch`'s `testLayers` (`:125-128`) admits that upward test dependency.
  - So the two halves' integration tests run the mux without `apiHandler`'s Host check, which is not the composition the daemon serves.
  - The halves' own seams use `export_test.go` (`controllerapi/export_test.go:13`, `bridgeapi/export_test.go`).
- **Fix:** either a `daemontest`-style internal package that builds the production handler (`apiHandler`) for the harnesses, or keep the seam and say in `CLAUDE.md`/`arch` why. Decide this with the architecture-standard question ("no convenience seam").

### SR-P3-test-12 (note): `fuzz-smoke` lists its targets by hand

- **Claim:** `Makefile:83-98` names 15 targets, and the tree has 15 `func Fuzz` (`grep -rhoE 'func Fuzz…' | sort -u | wc -l` → 15). A new target that is not added to the list is never run beyond its seeds.
- **Fix:** a test (in `internal/arch` or a script) that compares the `Fuzz*` functions with the Makefile's list, or a loop generated from `go test -list '^Fuzz'`.

### SR-P3-test-13 (note): a leak guard that skips on a `go list` failure

- **Claim:** `uiSecretsFixture` skips when `go list -m … go-fabric-ui` fails (`hostsecrets_test.go:28-31`). The leak guard of the host secrets (the fixture parity with go-fabric-ui) then passes as skipped, in CI as well, and the skip names no issue.
- **Fix:** `t.Fatalf`, or read the module directory through `debug.ReadBuildInfo` and `GOMODCACHE`.

### SR-P3-test-14 (note): `TestSignalRefusedIsNoEvent` asserts only "no panic"

- **Claim:** `controllerapi/camera_events_internal_test.go:125-131` has no assertion call. It relies on a nil send path panicking. A change that drops the frame silently, or recovers the panic, passes.
- **Measured:** the AST scan (`~/.cache/server-p3/t/tools/weak`) found it as the only `Test*` function in the tree without a single `t.Error*` or `t.Fatal*` call and without a helper that takes `t`.
- **Fix:** give the connection a recording send path and assert that no frame was queued.

## Held

- **Facade guard:** the facade allowlist and `TestGuardRefuses` (the facade half refuses what it must, and the `judged == 0` bite line holds). Every entry in `facade` is imported somewhere; `exceptions` is empty, as `CLAUDE.md` requires.
- **Generated output:** `TestCommittedOutputIsCurrent` (`internal/gen/gen_test.go:16`) checks all four generated files, including `bridgeapi/clusters_gen.go`. CI's step "generated schema is current" diffs only `protocol/schema`, but the test covers the rest.
- **Register guards:** every test or fuzz name that the three registers' guard sections and rows promise exists (105 names). The 15 not found are red-test names that were renamed into an existing target.
- **Skips:** the `t.Skip` calls for #668 and #669 name their issue. The platform skips (Unix modes, symlinks, `host_network` Linux only, root) are justified.
- **Refusal tests of the decisions:** decisions 18, 23, 26 and 31 have their negative cases:
  - `TestRunRefusesExposure` and `TestStartRefusalsFromEnvironment` (18, 23, 26).
  - `TestAdminSourceShared` with a failed host-address listing, and `TestProxySourceSharedRebinding` (31).
  - The phase 2 pre-merge read reverted these fixes and saw the tests go red.
- **Timing:** the remaining `time.Sleep` calls in tests are poll loops with a deadline. Timing assertions are upper bounds with seconds of slack, so Windows' coarse clock does not bite.
- **Fuzz:** `make fuzz-smoke` runs 15 of 15 targets, at 20000x in CI.
- **Compat in CI:** compat runs on every pull request with `COMPAT_BRIDGE=1`, and none of its tests skips.
- **Flakes on main:** 4 of 40 runs failed:
  - 3 were test failures, each from a class that has since been fixed: `TestNodeCommands` (#78, `waitPrimed`), `TestBridgeEndToEnd` on 386 (test-81), `TestTwoNodes` (rewritten).
  - 1 was a real govulncheck hit (GO-2026-6859), not a flake.

## Not settled

- **NotDiscovered case:** the case of SR-P3-test-03 was not probed. It needs a valid manual code for a short discriminator other than 15; only the PasscodeMismatch half was run.
- **`/bridge` leak guard:** the guard of SR-P3-test-09 was not mutated, so whether foreign goroutines mask a small leak of the half is inferred, not measured.
- **Heap neighbour:** the neighbour test that inflates the heap for SR-P3-test-07 was not isolated (three candidates, `GOMAXPROCS=1`).
- **Whole-tree runs:** no whole-tree `make race`, `make cover` or `make fuzz-smoke` was run locally (the brief's disk rule). Coverage and compat figures come from the CI logs of run 47173213137 at `9098388`.
