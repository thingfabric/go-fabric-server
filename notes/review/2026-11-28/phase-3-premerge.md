# Phase 3 pre-merge read of the fix wave

- **Brief:** `notes/briefs/2026-12-03-p3-premerge.md`. Opus, no sub-agents.
- **Diff:** `9098388..review/p3` (`879545d`) without `notes/`. Reports: `held/phase-3-fix-A.md`, `held/phase-3-fix-B.md`. Decisions 38–45; the guard table of `held/phase-3-verify.md`.
- **Probes:** scratch tree `~/.cache/server-p3/pm/tree` (detached at `879545d`), logs in `~/.cache/server-p3/pm/logs/`. Every mutation was reverted after its run, and the tree is clean. The review worktree is unchanged apart from this file.
- **Pins read:** go-fabric v0.32.0 (module cache); matterjs-server `0bd06f22` (`../matterjs-server`); core `2026.11.0` (`../core`, read with `git show 2026.11.0:`).

## Counts

1 blocker, 0 should-fix, 5 nits (190–195). Compat: one low row (143) and one "no finding".

## Findings

| ID | Sev. | `file:line` | Claim | Evidence | Fix |
| --- | --- | --- | --- | --- | --- |
| SR-P3-test-190 | **blocker** | `script/coverfloor/floors.txt:6`, `script/coverfloor/main.go:116` | The new slack rule fails on run-to-run variation. `bridgeapi` (floor 88) is measured at 90.8 % in A's run and at 91.1 % in mine, on the same Go code (`b2902a6` and `879545d` differ only in workflows, notes and the changelog). 91.1 is 3.1 points above the floor, so `make cover-check` is red at HEAD, and the coverage job (to become required, decision 43) will go red now and then. The message is also wrong: `%.0f` of `pct-maxSlack` (88.1) says "raise it to at least 88", which is the floor it already has. | `make cover` then `go run ./script/coverfloor coverage.out` → `✗ bridgeapi 91.1% floor 88.0% more than 3 points above its floor: raise it to at least 88`, exit 1 (`logs/coverfloor-base.log`). A's run: `~/.cache/server-p3/fixA/` → `bridgeapi 90.8% floor 88.0%`. | Raise the `bridgeapi` floor to 89. Leave room for the spread: set floors at the measured value minus 2, or make `maxSlack` 4 for the `-coverpkg=./...` profile, whose integration tests have timing-dependent paths. Use `math.Ceil(pct-maxSlack)` in the message. |
| SR-P3-cfg-191 | nit | `.github/workflows/ci.yml:217` with `internal/daemon/run.go:323` | The stop step asserts only `fabricserver.teardown.done`. That line is logged by `defer td.close()` on every return of `Run` after line 323, including an error return. A daemon that exits on its own between the health probe and `docker stop` (a late start failure) also passes, as long as the exit is quick. An early KILL (the old s6 behaviour) is caught: no end line. | `teardown.go:57-63`; `run.go:323` and the error returns at `:327-602`. Only a clean return logs `fabricserver.stopped` (`run.go:620`). | Also require `fabricserver.stopped` before `teardown.done` in the log, or `docker inspect -f '{{.State.ExitCode}}' addon` = 0 (s6-overlay v3 gives the CMD's exit code to the container). |
| SR-P3-cite-192 | nit | `script/citecheck/main.go:526-557` (`pinOf`) | A go-fabric citation whose own `at vX` is removed takes the pin of the next citation in its paragraph if that pin is within 120 bytes. The removal passes the guard, so "a missing version" is refused only when the paragraph states no version at all. The range is still checked at the borrowed pin, so a wrong range still fails; what is lost is the stated pin. | Bite: `run.go:501-502` with `at v0.32.0` removed → `go run ./script/citecheck` exit 0. The pin is borrowed from `controller/controller.go:225-227, :236-240 at v0.32.0` two lines later. The same removal in `surface.go:99`, where the paragraph has no other version, is refused. | Stop the after-scan at the next citation token, so a later citation's own `at` is not borrowed. Or record the rule in `CLAUDE.md`'s citation rule as intended. |
| SR-P3-doc-193 | nit | `docs/operations.md:503-509`, `changelog.md` Unreleased | `fabricserver.teardown.done` is a new line that operators and supervisors can rely on: the daemon's last line, the one the stop check reads. It is documented only in `teardown.go:52-56`. | `grep -rn teardown.done docs changelog.md addon` → no hit. | Add one sentence in the stop paragraph of `docs/operations.md` and an "Added" line in the changelog. |
| SR-P3-sup-194 | nit | `.github/workflows/addon-image.yml:14-17`, `:40` | The header says a dispatch from a branch is "refused". In fact the job's `if` is false, so the run is shown as skipped (green), and no error is shown. | `if: github.repository_owner == 'thingfabric' && github.ref_type == 'tag'` | Say "skipped" in the comment and in `docs/operations.md`. Or add a step that fails with a message when `github.ref_type != 'tag'`. |
| SR-P3-sup-195 | nit | `script/licenses.sh:69` | "Named in THIRD-PARTY-NOTICES.md" is a substring match. `thingfabric.dev/go-fabric` is also matched by `thingfabric.dev/go-fabric-ui` and by its nested modules' headings, so dropping go-fabric's own entry passes. | `grep -qF "$path"`. The notices name `thingfabric.dev/go-fabric/ble/bluez` and others (`THIRD-PARTY-NOTICES.md:4`, `:36-57`). | Match with delimiters, for example the module path in backticks or a heading `### <path> —`, or `grep -qE "(^|[^[:alnum:]./-])${path}([^[:alnum:]./-]|$)"`. |

Checked and correct (no row):

**Go code**
- **`daemon.Mux` seam:** it composes `apiHandler` as `Run` does, with the Host check on a tokenless loopback listener. Its `panic` cannot fire, because the default host list parses.
- **`routeHalf`:** unexported.
- **`apiRoutes`/`muxRoutes` split:** `muxRoutes` registers exactly the table and wraps the whole mux in `RequireToken`.
- **`decodeResponse`:** `uniqueKeys` runs before the decoder. Duplicate member names are refused, and so is nesting past `MaxNesting`. A's observation holds and is accepted, as with patches: case-variant duplicates such as `status` and `Status` still go to the decoder.
- **cfg-54 (`actionFlags`):** the environment is skipped only for `version` and `health-check`; on the command line both still act. `docs/operations.md:33-38` and the changelog match.
- **`extensionHelp`:** `extensionList` returns a clone, so `DeleteFunc` is safe.
- **Teardown line:** ordered last, which `TestWholeDaemonStalledPeers` holds.
- **Test changes:** `HasClient` and `waitUntil` instead of the sleeps; the queued-bytes gauge bound; `serverGoroutines`.

**Shell**
- **`run.sh`:** the SC2155 splits change no behaviour.
- **Stub test:** `test/addon/run_test.sh` with its 5 cases.

**Workflows**
- **SHA pins:** all 11 distinct pins (35 `uses:`) are the commit of the tag in their comment. Checked with `gh api repos/<o>/<r>/git/ref/tags/<tag>`, peeling the annotated tags of codeql-action v4.39.4 and action-gh-release v3.0.4:
  - attest-build-provenance v4.2.2
  - checkout v7.0.1
  - setup-go v7.1.0
  - setup-python v7.1.0
  - fetch-metadata v3.1.0
  - build-push-action v7.4.0
  - login-action v4.8.0
  - setup-buildx-action v4.4.1
  - setup-qemu-action v4.4.0
  - codeql-action v4.39.4
  - action-gh-release v3.0.4
- **Shellcheck download:** the `SHELLCHECK_SHA256` in `ci.yml` equals the release asset's digest.
- **Permissions:** the workflow tokens are `contents: read`. Writes are set per job: `create_release` has `contents`, `id-token` and `attestations`; the `image` and add-on jobs have `packages`, `id-token` and `attestations`.
- **Attestations:** `subject-path` covers the archives and `SHA256SUMS`. For the images, `subject-name` and `subject-digest` come from the push step's `digest`.
- **Main-reachability check:** it works because both `release.yml:41-43` and `addon-image.yml:67-69` set `fetch-depth: 0`. With checkout's shallow default (depth 1), `merge-base --is-ancestor` would lack the history and refuse even a tag on main, so the setting must stay.
- **Compat job:** `run.sh` sets `COMPAT_REQUIRE_HA_PATH=1` with the bridge. `conftest.py` sets `session.exitstatus` in `pytest_sessionfinish`, which pytest returns. A method that returned a server error counts as exercised; that is the stated design.
- **Dependabot:**
  - The `thingfabric` group, with `exclude-patterns` in `go-minor-patch`.
  - Auto-merge skips any `dependency-names` containing `thingfabric.dev/`.
  - The docker entry (`directories`) covers `/deploy` and `/addon`; the add-on's `BUILD_FROM` runtime base is moved by hand, as documented.
- **`make lint`:** runs `action-pins`, which refuses any `uses:` without `@<40 hex> # v…`. Local actions pass.

## Guard-bite table

All guards are green at HEAD, except `cover-check`, which is red without any mutation: see SR-P3-test-190.

| Guard | Mutation | Command | Red line |
| --- | --- | --- | --- |
| Token table | `muxRoutes` serves `/bridge*` from an outer mux, outside `RequireToken` | `go test -run TestEveryRouteBehindTheToken ./internal/daemon/` | `gates_test.go:350: GET /bridge with "": 503, past the gate true, want false` (and so on for each path and token form) |
| Arch self-test | `layerImport` returns true for every pair | `go test ./internal/arch/` | `arch_test.go:363: protocol may not import controllerapi (test false)` |
| Arch: every package ruled | new package `protocol/wire` importing `protocol` | `go test -run TestImports ./internal/arch/` | `arch_test.go:233: package protocol/wire has no entry in layers: rule it` |
| Fuzz list | the `FuzzDecodeResponse` line removed from the Makefile | `go test -run TestFuzzSmokeListsEveryTarget ./internal/arch/` | `tests_test.go:207: fuzz target bridgeapi FuzzDecodeResponse is not in make fuzz-smoke` |
| Citecheck: wrong range | `codec.go:44` `websockets_api.md:34-38` → `:3034-3038` | `go run ./script/citecheck`; `go test -run TestTreeCitations ./script/citecheck/` | `protocol/codec.go:44: matterjs-server@0bd06f22:docs/websockets_api.md:3034-3038 is past the file's 2546 lines` |
| Citecheck: missing version | `surface.go:99` with `at v0.32.0` removed | `go run ./script/citecheck` | `internal/daemon/surface.go:99: examples/reference-bridge/surface.go:76 cites go-fabric without a version` (in `run.go:501` the pin is borrowed: SR-P3-cite-192) |
| Citecheck: new citation | `codec.go:44` adds `docs/websockets_api.md:120-121` | `go run ./script/citecheck` | `protocol/codec.go:44: matterjs-server@0bd06f22:docs/websockets_api.md:120-121 is not in the table` |
| Coverfloor slack | `protocol` floor 94 → 90 | `go run ./script/coverfloor coverage.out` | red, but red already unmutated: `✗ bridgeapi 91.1% floor 88.0% more than 3 points above its floor` (SR-P3-test-190) |
| Sleep after close | `time.Sleep` after `c2.Close()` in `controllerapi/commands_test.go:478` | `go test -run TestNoSleepAfterClose ./internal/arch/` | `tests_test.go:48: ../../controllerapi/commands_test.go:479:2: time.Sleep right after a Close` |
| Action pins | `nightly.yml` checkout → `@v7` | `make action-pins` | `.github/workflows/nightly.yml:33: not pinned by commit SHA with its tag as a comment: actions/checkout@v7` |
| Licences: changed text | `licenses/modernc.org/sqlite/LICENSE-SQLITE` edited | `script/licenses.sh check` | `licenses: licenses/modernc.org/sqlite/LICENSE-SQLITE differs from the module's` |
| Licences: payload | `licenses` dropped from `RELEASE_PAYLOAD` | `script/licenses.sh check` | `licenses: Makefile's RELEASE_PAYLOAD lacks THIRD-PARTY-NOTICES.md or licenses` |
| Licences: image | `COPY licenses` dropped from `addon/Dockerfile` | `script/licenses.sh check` | `licenses: addon/Dockerfile does not copy licenses/` |
| README version grep | README status line `go-fabric v0.32.0` → `v0.31.0` | `make version-check` | `README status line does not name go-fabric v0.32.0 (go.mod)` |
| `run.sh` stub test | `umask 077` dropped from the token draw | `make test-addon` | `FAIL: first start: /data/api_token mode 664, want 600` |
| `docs/operations.md` ID test | `BD-chip-Valve-RulesInServer` dropped from the row | `go test -run TestOperationsDocsNameGoFabricExtensions ./internal/daemon/` | `surface_test.go:114: docs/operations.md names [...], go-fabric declares [... BD-chip-Valve-RulesInServer]` |

Not bitten locally: `make shellcheck` (shellcheck is not installed here; the lint job installs it).

## Compat rows

| ID | Sev. | Observation | Reference | Verdict and fix |
| --- | --- | --- | --- | --- |
| — | no finding | After `remove_node` no `network_topology_updated` within 30 s (B, compat run) | **matterjs-server `0bd06f22` emits:**<br>• `removeNode` emits `nodeDecommissioned` (`packages/ws-controller/src/controller/ControllerCommandHandler.ts:2336-2338`).<br>• The topology service schedules a rebuild on it (`NetworkTopologyService.ts:169`), debounced 2 s (`:133`, `:260-268`).<br>• The update is emitted when the hash changed (`:279-285`) and sent as `network_topology_updated` (`WebSocketControllerHandler.ts:695-707`).<br>**go-fabric v0.32.0 is wired the same way:**<br>• `Changes.wrap` turns `Decommissioned` and `Deleted` into a rebuild (`controller/topology/service.go:651-662`).<br>• `Registry.Decommission` fires both (`controller/client/fabricops.go:515-517`, `registry.go:503-505`).<br>• `run.go:497-517` installs it before `controller.New`. | **Not a wire gap of the server: not reproduced.** A Go probe at HEAD (`controllerapi`, `newEnv` with a commissioned light): opt in with `get_network_topology`, then `remove_node`. Result: `network_topology_updated {"nodes":[],"connections":[]}` after 2.47 s, PASS. The probe file was removed after the run. B's silence comes from the python run's setup, which is not identified. Before writing it off, re-run the compat leg once with a `Waiter(NETWORK_TOPOLOGY_UPDATED)` created right before `remove_node`, and if it arrives, assert it there. |
| SR-P3-api-143 | low | `check_node_update` answers InvalidCommand (9); Home Assistant 2026.11.0 catches only `UpdateCheckError` | **Core 2026.11.0:**<br>• `async_update` catches `UpdateCheckError` only and re-raises it as `HomeAssistantError` (`homeassistant/components/matter/update.py:145-162`).<br>• It is polled every 12 h (`:29`, `:79`) and also runs on first add (`:219`).<br>• The polling caller logs any exception as "Update for … fails" (`homeassistant/helpers/entity.py:1034-1037`).<br>**Python client 1.5.5** (`python_client/` at `0bd06f22`): `exception_from_error_code` maps the code (`client/client.py:1028-1029`, `:1425`): 9 → `InvalidCommand`, 10 → `UpdateCheckError`, 11 → `UpdateError` (`common/errors.py:87-102`).<br>**matterjs-server `0bd06f22` without OTA:**<br>• `checkNodeUpdate` throws `ServerError.updateCheckError("OTA is disabled")`, error_code 10 (`ControllerCommandHandler.ts:2710-2711`; `WebSocketMessageTypes.ts:100`).<br>• `updateNode` throws `updateError("OTA is disabled")`, 11 (`:2762-2763`).<br>• With OTA on but no provider, it answers `null` (`:2724-2726`). | **A divergence in the error class, not in the noise.** With matterjs-server's OTA disabled, Home Assistant also logs at each poll, because `UpdateCheckError` becomes `HomeAssistantError`, which `entity.py:1037` logs. But our InvalidCommand ("unknown command") misstates the state, and the integration does not handle that class. **Fix until decision 28's OTA bundle:** answer `check_node_update` with UpdateCheckError (10) and `update_node` with UpdateError (11), each with "OTA is not available in this server". That is matterjs-server's disabled-OTA answer. Record it in `docs/protocol.md:133`, and in the compat test expect `UpdateCheckError` and `UpdateError`. Not `null`: that would tell Home Assistant "no update available", hiding the missing feature. |

## What CI will hit

- **coverage:** red now and then, and red in my run at HEAD (SR-P3-test-190). Fix it before the pull request.
- **build, "add-on stop":** never run, because there is no docker here.
  - *Read by eye:* the `options.json` stub matches every `bashio::config` key of `run.sh` and the manifest's `options`. The health probe works through `docker exec`: the token file is drawn by `run.sh` before the `exec`, and the 127.0.0.1 listener with a token has no Host check. The log is read after `docker stop -t 60`.
  - *Risks on the first run:* the daemon's start in Docker's default bridge network (mDNS and IPv6 interfaces), and the s6-overlay version of the base 2026.11.1 honouring `S6_CMD_RECEIVE_SIGNALS`. If the daemon does not come up, the step prints `docker logs` and fails.
- **Release attestations:** they run only on a tag. Inputs and permissions are correct (above). Attestation needs a public repository, or a plan that has it.
- **nightly `protection`:** skips with a `::warning::` while `PROTECTION_READ_TOKEN` is unset (decision 45). With the token, it is red until the owner adds `test (386)`, `coverage` and `fuzz-smoke` (decision 43); B's local run names those three.
- **actionlint v1.7.7** (`go run …@v1.7.7`) over `.github/workflows`: exit 0, no output. Shellcheck was not installed, so its SC notes were not run; B saw only the pre-existing SC2129 notes.
- **Lint job:** the pinned shellcheck download (checksum verified) and `make test-addon` (green locally).
