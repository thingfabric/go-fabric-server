# Phase 3 fix wave, implementer A (Go code, tests, Go-side guards)

- **Brief:** `notes/briefs/2026-12-03-p3-fix.md` (A). Opus, no sub-agents.
- **Branch:** `review/p3`, local commits only, from `6bdde60` (B's commits interleaved). Nothing pushed, no pull request, no tag, no GitHub change.
- **Read:** decisions 12, 14, 21, 24, 38–44; `held/phase-3-verify.md` (verdicts, guard table, owner calls); `held/phase-3-{t,d,c}.md` (my rows); `CLAUDE.md`.
- **Pins used:** go-fabric v0.32.0 (module cache) and the older tags (`../go-fabric`); go-fabric-ui v0.17.0; matterjs-server `0bd06f22` (`../matterjs-server`); core 2026.11.0 (`../core`); matter.js (`../matter.js`). The python client 1.5.5 is read as matterjs-server's `python_client/` at the pin, which unit C measured as byte-identical.

## Rows

| Row | Commit | Red test, or why none | Guard |
| --- | --- | --- | --- |
| SR-P3-test-01 | `aa4decd` | T's guard, folded in as `TestEveryRouteBehindTheToken`. It is green on the baseline because the gate holds. Under the mutation that serves `/bridge*` from the bare mux it is red: `GET /bridge/nosuch?token=wrong … 404, past the gate true`. | `muxRoutes` registers `apiRoutes`, a route table. The test asks every pattern of that table, with both halves served (controller plus two bridge halves): no token, a wrong token in the query and in the header (401), the right token (past the gate). `/bridge/{key}` is asked for each node's key and for an unknown key. A bite line requires `/ws`, `/bridge` and `/bridge/{key}` to be in the table. |
| SR-P3-api-11 | `aa4decd` | none (an API shape) | **Decision:** the seam cannot become internal, because the halves' harnesses are external test packages, and an internal helper package would still need `daemon` to export the composition. So there is now one seam, `daemon.Mux(api, br, token)`, with a "test seam … why" doc comment. It builds what `Run` serves (`apiHandler` on a loopback TCP listener, so the Host check runs as well). `MuxWith` and `MuxNodes` are gone; `BridgeHalf` is now `routeHalf`, unexported. |
| SR-P3-test-03 | `70b12c2` | The verifier's probe is the NotDiscovered case, as a literal QR code (`MT:Y.K90Q1212-10648G00`, discriminator 1234). The skip is gone; a site device on 1234 is `t.Fatalf`. Both refusals run and are green: the server behaves, and only the guard had been dead. | the test itself |
| SR-P3-test-04 | `63685fd` | All four of T's mutations go red: (a) an unruled `protocol/wire` (unruled, outside the layers, and caught by `TestProtocolKnowsNoGoFabric`, which now walks `protocol/...`); (b) `controllerapi` importing go-fabric-ui; (c) `ok := true` (caught by `TestLayersRefuse`); (d) a wrong module constant (checked against `go.mod`). | Every package must be in `layers`, and every `layers` entry must have files. go-fabric-ui may be imported by the daemon only (`uiUsers`). The go-fabric root package is judged. Bite lines `judgedLayers` and `judgedUI`. `TestLayersRefuse`. The duplicate and dead cases are dropped. |
| SR-P3-brdg-05 | `cd32471` | T's red test, folded in as `TestDecodeResponseRulesAsPatch`. Red before the fix (`<nil> (status 2)`, `nested 129 levels: <nil>`). | `decodeResponse` runs `uniqueKeys` first. `FuzzDecodeResponse` is in `make fuzz-smoke` (B's Makefile line, `46b034b`). Observation, not fixed: duplicates are exact-name, so a case variant (`status` and `Status`) still gives the last one to the case-insensitive decoder, as in patches. |
| SR-P3-test-06 | `a7ec849` | `client`'s own coverage was 5.4 %. | `coverfloor` fails when a package is more than 3 points above its floor, and names the floor to raise to. It also checks an `own <pct>` floor against the package's own tests: it runs `go test -coverprofile` on that package. New floors are measured minus 2–3: bridgeapi 88, client 96 own 96, controllerapi 83, internal/daemon 88, internal/gen 89, internal/version 68, protocol 94, protocol/schema 85, script/citecheck 61, script/coverfloor 65. `client/client_test.go` is a scripted server with every typed method; client is at 98.2 % own coverage. coverfloor has its own tests. |
| SR-P3-test-07 | `4fcfbf2` | The flake is not reproduced here; the verifier measured 3 of 12. | The bound is now the half's own `protocol.MetricQueuedBytes`: the peak must stay ≤ 2 × the ceiling (measured about 1 MiB against a 1 MiB ceiling), and the count must fall to 0 after the close. The process heap is no longer used. |
| SR-P3-test-08 | `4fcfbf2` (fixes), `63685fd` (guard) | The guard is red on the baseline at five sites: T's four plus `bridgeapi/leak_test.go:29`. | `TestNoSleepAfterClose` (AST) in `internal/arch`, over the tests of `controllerapi`, `bridgeapi` and `internal/daemon`, with its self-test `TestSleepAfterCloseFound`. The sites now use `redialBridge`, or `waitUntil` on the export_test seam `Server.HasClient`. |
| SR-P3-test-09 | `4fcfbf2` | Mutation (one goroutine leaked per 10th `ServeHTTP`): `goroutines 2 before, 11 after`, red. | It counts only this repository's goroutines (`serverGoroutines`, copied from controllerapi; the two are separate test packages). |
| SR-P3-test-12 | `63685fd` | none | `TestFuzzSmokeListsEveryTarget`: the `Fuzz*` functions per package against the Makefile's fuzz-smoke recipe. It reads the Makefile and does not edit it. |
| SR-P3-test-13 | `70b12c2` | none | Skips only outside CI; with `CI` set it fails. |
| SR-P3-test-14 | `70b12c2` | Mutation (the refusal not dropped): red. | A recording send path. The refusal queues no frame; the end signal after it queues exactly one. |
| SR-P3-cfg-54 | `7e88fc4` | none (a new test) | `actionFlags`: version and health-check are not read from the environment. Test: `TestActionFlagsNotFromEnvironment`. |
| SR-P3-doc-44 (code half) | `7e88fc4`, `b4b475c` | `TestOperationsDocsNameGoFabricExtensions` was red before B's docs fix (docs named 4 of 7) and is green after it. | The help comes from go-fabric (`extensionHelp`): the active IDs are listed as known, the retired ones as retired. Tests: `TestExtensionHelpFromGoFabric`, and the docs test, which compares against `node.AheadRows` with the retired IDs included. |
| SR-P3-cite-80 … -84, -87, -88 (Go files) | `8bac0c7` | none (comments) | By C's tables. Each changed go-fabric camera, controller and go-fabric-ui range was read at its pin. Beyond the rows: all 8 `model.ts` citations without a legend now name `packages/ws-client/src/models/model.ts` (three files of that name exist at the pin), and the version-less go-fabric and matter.js citations state the version C read them at. |
| SR-P3-cite-90 | `53fcdf4`, `b2902a6` | The tool's first run refused 115 citations, including all of cite-80/-81/-82/-88. | `script/citecheck` plus `citations.txt` (454 ranges, 107 files). `TestTreeCitations` runs in `make test`. In CI it needs no clone: it refuses a citation with no row, a range past its file's recorded length, a go-fabric or go-fabric-ui citation without a version, and an ambiguous file name. `-update` reads the pins and `-verify` re-hashes (`454 rows hold at their pins`). Written after B's `2d84028`. |
| teardown end line (B's hand-off) | `b4b475c` | With the line removed, `TestWholeDaemonStalledPeers` is red. | **`fabricserver.teardown.done`** is logged by `teardown.close` (deferred first in `Run`, so it runs last) and is the daemon's last line, after `fabricserver.stopped`. |

## Not fixed

- **SR-P3-cite-91:** no row. The verifier found no such row on file ("Not on file … it is not verified and gets no row").
- **SR-P3-test-09's shared helper:** `serverGoroutines` is copied, not shared. The two harnesses are separate external test packages, and a shared helper would need an importable test-support package.

## For the other implementer / the coordinator

- **Changelog (B's line, Unreleased):** "`--bridge-extensions`' help lists the IDs go-fabric serves, without the retired one; `docs/operations.md` lists the same six." The help does name the retired ID, in its own clause. Correct it to: "`--bridge-extensions`' help lists go-fabric's register IDs from go-fabric itself: the six that select a feature as known, the retired `BD-chip-Thermostat-Schedules` apart as accepted and selecting nothing; `docs/operations.md` names the same IDs." The cfg-54 line matches the code.
- **CI stop step:** grep `fabricserver.teardown.done` (the line in `ci.yml`).
- **Citation convention:** the guard reads a citation's version as the first version token after it ("file:a-b at v0.32.0"), else the nearest one before it. A new or moved citation needs `go run ./script/citecheck -update`, run with the pins present.
- **Floors:** `script/citecheck` and `script/coverfloor` now have floors, so a change there moves its coverage and may need a floor change.
- **Cleanup:** the reviewers' probe files in `~/.cache/server-p3/{t,v}/tree` were only copied, never moved. Scratch files are under `~/.cache/server-p3/fixA/`.

## Guards

The guards ran in the background with summary logs (`~/.cache/server-p3/fixA/`).

- **`make ci`:** exit 0. The run was at `2d84028` with this work's last three commits as working-tree changes.
- **First run (`race`, `test-386`, `cover-check` at `b4b475c`):** all three were red, for the same single cause. Once committed, `TestTreeCitations` read the example citations in the tool's own test file. Fixed in `b2902a6`, which skips `script/citecheck/` in the scan.
- **At `b2902a6`:**
  - `make race`: exit 0.
  - `make test-386`: exit 0.
  - `make cover-check`: exit 0. Every package is within 3 points of its floor; `client (own)` is 98.2 % against 96.
  - `make fuzz-smoke`: exit 0, 16 targets including `FuzzDecodeResponse`. It ran across `b4b475c` → `b2902a6`; between them only `script/citecheck` changed.
- **`citecheck`:**
  - `go run ./script/citecheck`: 560 citations read; every citation of a pinned source is in the table (454 ranges).
  - `-verify`: 454 rows hold at their pins.
- **Late commit:** the coordinator's `6b87eca` (nightly.yml, notes) landed during the last run. It changes no Go code.

## Round 2 (pre-merge, `held/phase-3-premerge.md`)

| Row | Commit | Red test, or why none | Guard / change |
| --- | --- | --- | --- |
| SR-P3-test-190 (blocker) | `f27cb84` | The pre-merge run was already red: bridgeapi 91.1 against floor 88. | **Choice:** a floor is the measured coverage minus 2, with a slack of 4. That leaves 2 points of room on each side. The same code measures a few tenths apart from run to run (bridgeapi 90.8, 90.9 and 91.1), and a floor at minus 3 with a slack of 3 left no upward room. The floor named in "raise it to at least" is now rounded up (`math.Ceil`). `script/citecheck`'s floor goes to 62 (measured 64.8). The other floors already were measured minus 2. `make cover-check` ran twice: exit 0 both times (bridgeapi 90.9 and 91.1). |
| SR-P3-cite-192 (nit) | `cf061c1` | New `TestResolve` cases: a citation that lost its version, with the next citation near and far → "without a version". | `pinOf` reads no version past the next citation of the paragraph. **Exception, so real lists keep working:** a list ("a.go:1-2, b.go:3 at v0.32.0", with only commas, "and", backticks, comment marks and further ranges between the citations) shares its version. That case is tested too. The stricter rule refused one docs citation, `docs/operations.md:372`; B fixed it in `7266e89`. The table was rewritten: 458 ranges, and `-verify` holds. |
| SR-P3-api-143 (low) | `6ced6b2` | `TestErrors` asserts the codes 10 and 11; the old answer was InvalidCommand. | **Behaviour:** `check_node_update` answers UpdateCheckError (10) and `update_node` answers UpdateError (11), each with "OTA is not available in this server", with or without arguments. Both stay out of capabilities. `initiate_ota_upload` keeps its InvalidCommand. **Citation:** `ControllerCommandHandler.ts:2710-2711`, `:2762-2763` at 0bd06f22, read at the pin; it is in the table. |

**Guard results, round 2:**
- **Note on B's open edits:** `make ci` and both `cover-check` runs were at `7266e89` plus this round's changes in the work tree, with B's uncommitted `docs/protocol.md`, `changelog.md` and compat-test edits present. `citations.txt` was written with B's edits in the tree. If B changes their citations before committing, `go run ./script/citecheck -update` must run again.
- `make ci`: exit 0.
- `make cover-check`: two runs, exit 0 both times.
- `make race` at `6ced6b2`: exit 0.
- `make test-386` at `6ced6b2`: exit 0.
- `make fuzz-smoke` at `6ced6b2`: exit 0. B's `0450d99` landed during the run.
