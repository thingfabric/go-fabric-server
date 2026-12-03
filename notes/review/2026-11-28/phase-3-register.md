# Phase 3 — register

Baseline `9098388` (#99; the three units and the verifier read it,
`review/p3` carrying notes only). Units and their reports: T, the
architecture and the tests (`phase-3-t.md`, rows 01–14); D, the docs and the
supply chain (`phase-3-d.md`, rows 40–57); C, the citations of pinned sources
(`phase-3-c.md`, rows 80–90); the verifier (`phase-3-verify.md`: verdicts,
overlaps, the guard table, the dispositions of the units' "not settled"
items, its new rows doc-140, doc-141 and sup-142; its verdicts win). The
owner's decisions 38–45 (`decisions.md`) set the fixes; decision 38 put
every confirmed row with a fix into this wave, lows and notes included, with
one standing guard per defect class. Implementers: A, the Go code, tests and
Go-side guards (`phase-3-fix-A.md`, rounds 1–2), B, the workflows, images,
add-on, compat and docs (`phase-3-fix-B.md`, rounds 1–2). The pre-merge read
is in `phase-3-premerge.md`. The coordinator added SR-P3-conc-144 from B's
round 2.

Counts: 0 high, 6 medium, 23 low, 18 note (47 rows, one struck as a
duplicate: doc-48 into test-02). 44 fixed, 1 struck, 1 accepted (sup-53,
decision 43: an owner setting), 1 open (conc-144, carried to phase 4), 0
upstream. Re-rated by the verifier: cite-80 medium → low; brdg-05 and
test-09 low → note. As filed, the units had T 2/8/4, D 4/8/6, C 1/6/4
(medium/low/note).

| Sev. | fixed | struck | accepted | open | upstream | rows |
| --- | --- | --- | --- | --- | --- | --- |
| high | 0 | 0 | 0 | 0 | 0 | 0 |
| medium | 6 | 0 | 0 | 0 | 0 | 6 |
| low | 22 | 1 | 0 | 0 | 0 | 23 |
| note | 16 | 0 | 1 | 1 | 0 | 18 |
| total | 44 | 1 | 1 | 1 | 0 | 47 |

Pre-merge read: 1 blocker, 5 nits (190–195) and one low (api-143), all 7
fixed in the fix wave's round 2.

No security row of this phase is open: the token surface (test-01), the
add-on token script (test-10), the supply chain (sup-41…-43, -49…-52, -142)
and the response parse rules (brdg-05) are fixed by this branch; sup-53
(secret scanning) and the halves of sup-41/-42/-52 that are repository
settings are set after the merge (decision 43). conc-144 is a missing event,
not an exploit path. So nothing stays held: the unit reports, the
verification, the fix reports and the pre-merge read are published with
this pull request, scrubbed of local paths only.

## Register

`file:line` at `9098388` (the verifier's where it gave its own).

| ID | Sev. | Where | Claim | Status | Guard |
| --- | --- | --- | --- | --- | --- |
| SR-P3-test-01 | medium | `internal/daemon/http.go:117`, `gates_test.go:276` | Nothing checks that `/bridge` sits behind the token (decision 16, SR-P0-auth-31); a mutation serving `/bridge*` from the bare mux stayed green | fixed: `muxRoutes` registers the route table `apiRoutes` | `TestEveryRouteBehindTheToken` (every pattern, both halves, no/wrong/right token; bite line on `/ws`, `/bridge`, `/bridge/{key}`) — `aa4decd` |
| SR-P3-test-02 | medium | `test/compat/test_python_client.py:101-108`, `:186-205`; `controllerapi/dispatch.go:48-105` | The compat job misses Home Assistant 2026.11.0's main path (`device_command`, `write_attribute`, `attribute_updated` and 6 more); two assertions cannot fail | fixed (decision 40): the whole HA path through client 1.5.5 against the reference bridge (`--bridge-sim --app-pipe`); `test_discover` and `test_event_subscription` assert; the other `/ws` commands listed in `docs/compat.md` with their Go tests — `6bd23eb`, `4df8d8e`, `0450d99` | `test/compat/ha-commands.txt` (33 entries) + `conftest.py`, `COMPAT_REQUIRE_HA_PATH=1` in the `compat-python` job |
| SR-P3-cfg-40 | medium | `addon/config.yaml:26`, `:44-50`; `addon/Dockerfile:47`; `script/run.sh:7-8`, `:129` | `timeout: 60` does not give the daemon its teardown: s6-overlay's `/init` is PID 1 and the CMD gets KILL 3 s after the broadcast TERM | fixed (decision 39): `S6_CMD_RECEIVE_SIGNALS=1`, `S6_KILL_GRACETIME=45000`, `init: false` kept, comments corrected; the daemon's last line `fabricserver.teardown.done` — `0c68299`, `b4b475c`, `62aa6cf`, `a582253` | `ci.yml` build job, step "add-on stop" (`docker stop -t 60`, `stopped` before `teardown.done`, exit 0) — CI only, not run locally |
| SR-P3-sup-41 | medium | `.github/workflows/ci.yml:125-147`; branch protection | `coverage`, `fuzz-smoke` and `test (386)` are not required; under auto-merge they gate nothing (two red runs reached main) | fixed, workflow half: `script/check-protection.sh`, `make protection-check`, nightly job "required checks cover ci.yml", skipping with a warning without its token (decision 45) — `0c68299`, `6b87eca`; settings half: see *Owner settings* | `make protection-check`; nightly `protection` job (needs `PROTECTION_READ_TOKEN`) |
| SR-P3-sup-42 | medium | `release.yml:14-16`; `.github/dependabot.yml:24-25` | 27 action references pinned by moving tag, the docker actions among them in a job with `contents: write` and `packages: write`; `dependabot.yml` claims SHA pins | fixed (decision 41): all `uses:` by SHA with `# vX.Y.Z` (11 pins checked against their tags by the pre-merge read), per-job permissions — `0c68299`; `sha_pinning_required`: see *Owner settings* | `script/check-action-pins.sh` in `make lint` (`action-pins`) |
| SR-P3-sup-43 | medium | `Makefile:20`, `:115`; `deploy/Dockerfile:36`; `THIRD-PARTY-NOTICES.md:94-100` | Archives and images ship no third-party licence text; three linked modules unnamed; `make licenses` passes an unknown licence | fixed: every linked module named, its texts under `licenses/<module>/`, shipped in `RELEASE_PAYLOAD` and both images; go-fabric's and go-fabric-ui's own notices shipped from `licenses/thingfabric.dev/…` — `0c68299`, `46b034b`, `a582253` | `make licenses` (go-licenses, `unknown` disallowed; `script/licenses.sh check`) in the security job |
| SR-P3-test-03 | low | `controllerapi/commands_test.go:399-400` | The skip fires on every run (discriminator 3840 >> 8 == 15), so the NotDiscovered and PasscodeMismatch refusals are never asserted | fixed: the verifier's NotDiscovered probe as a literal QR code (discriminator 1234), the skip a `t.Fatalf` — `70b12c2` | `TestCommissionFailures` itself |
| SR-P3-test-04 | low | `internal/arch/arch_test.go:114-122`, `:173-176`, `:23` | The layer rule judges only listed packages and has no self-test; four mutations stayed green | fixed: every package ruled, go-fabric-ui for the daemon only, module checked against `go.mod`, bite lines — `63685fd` | `TestLayersRefuse`, `judgedLayers`/`judgedUI` in `internal/arch` |
| SR-P3-test-06 | low | `script/coverfloor/floors.txt:3-10` | The floors sit far below measured coverage (up to 12 points); nothing keeps "measured minus two" | fixed: floors at measured minus 2, slack of 4 (test-190), `own` floors, `coverfloor` tested — `a7ec849`, `f27cb84` | `coverfloor`'s slack check in `make cover-check` (coverage job) |
| SR-P3-test-07 | low | `bridgeapi/bounds_test.go:181-198` | `TestStalledClientClosed` bounds the process-wide heap; 3 of 12 failed beside `TestBridgeWrites` at `GOMAXPROCS=1` | fixed: bound on the half's own `protocol.MetricQueuedBytes` — `4fcfbf2` | the test itself |
| SR-P3-test-08 | low | `bridgeapi/inprocess_test.go:283`, `:304`, `surface_test.go:391`, `bounds_test.go:156` | Fixed sleeps after a client's close, the class `b48114f` fixed in two sites | fixed: `redialBridge` / `waitUntil` on `Server.HasClient` (a fifth site, `leak_test.go:29`, found by the guard) — `4fcfbf2`, `63685fd` | `TestNoSleepAfterClose` (AST) + `TestSleepAfterCloseFound` in `internal/arch` |
| SR-P3-test-10 | low | `script/run.sh:30-43` | The add-on token draw, copy and stop are untested; no shellcheck in any workflow | fixed: SC2155 splits — `0c68299` | `test/addon/run_test.sh` (5 cases, stub bashio) via `make test-addon` in `make ci`; `make shellcheck` (7 scripts) in the lint job |
| SR-P3-doc-44 | low | `docs/operations.md:40`, `internal/daemon/run.go:215` | `--bridge-extensions` lists 3 IDs "at v0.15.2"; the binary knows 7 and lists the retired one as known | fixed: the help from go-fabric (`extensionHelp`), the docs name the same IDs — `7e88fc4`, `b4b475c`, `4df8d8e`, `62aa6cf` | `TestOperationsDocsNameGoFabricExtensions`, `TestExtensionHelpFromGoFabric` |
| SR-P3-doc-45 | low | `changelog.md:30-32`, `:274-276` against `:59-61` | The changelog keeps `linux/arm/v7` against #98; decision 24 contradicts the shipped matrix | fixed (decision 44): #98 recorded, changelog corrected — `4df8d8e` | — (a record) |
| SR-P3-doc-46 | low | `README.md:14`, `:48-49` | The quickstart installs `@latest` (v0.10.0) with a flag it does not know; the status line is stale | fixed — `4df8d8e` | `make version-check` greps the README status line against `version.Version` and `go.mod` |
| SR-P3-doc-47 | low | `docs/addon.md:59-60`, `:26-36` | The pages "will" show the token (they do since #91); `keep_onboarding_codes` missing from the options table | fixed — `4df8d8e` | — |
| SR-P3-doc-48 | low | `docs/home-assistant.md:53-55` | "the CI job `compat-python` runs them" for four commands it does not run | struck: duplicate of test-02 (all four on HA's path; the doc line corrected in test-02's change) | test-02's |
| SR-P3-sup-49 | low | `.github/dependabot.yml:21-22`, `dependabot-auto-merge.yml:19-20` | A go-fabric or go-fabric-ui 0.x "minor" (a breaking lift) auto-merges on green CI | fixed (decision 41): group `thingfabric`; auto-merge skips `thingfabric.dev/` — `0c68299` | the auto-merge workflow's condition |
| SR-P3-sup-50 | low | `addon-image.yml:19-24`, `:65`, `:86-92`, `:124-126` | A dispatch from any ref overwrites a released add-on image; the input reaches `run:` (self-injection: owner only) | fixed: no `tag` input; tag refs on `main` only; a non-tag ref fails with `::error::` (sup-194) — `0c68299`, `a582253` | the job's first step — CI only, never run |
| SR-P3-sup-51 | low | `deploy/Dockerfile:16`, `:35`; `addon/Dockerfile:20`, `:42` | Bases and builders pinned by tag, not digest, and untracked; `BUILD_VERSION` defaults to `0.3.0` | fixed: tag + digest, Dependabot `docker` entry for `/deploy` and `/addon`, default `dev` — `0c68299` | Dependabot `docker` entry |
| SR-P3-cite-80 | low (filed medium) | `controllerapi/cmd_subscribe.go:18` and 23 more | 24 `docs/websockets_api.md` citations carry the read map's line numbers; at `0bd06f22` past the file's end or on other text | fixed by C's table (14 corrected ranges read by the verifier) — `8bac0c7`, `2d84028` | `script/citecheck` (cite-90) |
| SR-P3-cite-81 | low | `controllerapi/cache.go:383`, `:489`, `:497`; `cmd_subscribe.go:166`; `cmd_server.go:229`; `protocol/codec.go:111` | Six matterjs-server ranges no version of the file ever held | fixed — `8bac0c7` | citecheck |
| SR-P3-cite-82 | low | `controllerapi/camera_events.go:32`, `:113`; `cmd_camera.go:89` | go-fabric camera ranges written at v0.18.0 with no version; at v0.32.0 other code | fixed: re-pinned at v0.32.0, version stated — `8bac0c7` | citecheck (refuses a go-fabric citation without a version) |
| SR-P3-cite-83 | low | `internal/daemon/run.go:497` | `controller.go:177-181` is the sealing godoc at v0.32.0; the TCP fallback is `:236-240` | fixed — `8bac0c7` | citecheck |
| SR-P3-cite-84 | low | `internal/daemon/web.go:43`; `docs/addon.md:70`; `docs/operations.md:58`, `:643` | `Options.AllowHost` moved +14 at go-fabric-ui v0.17.0 (`:333-343`) | fixed — `8bac0c7`, `4df8d8e` | citecheck |
| SR-P3-cite-85 | low | `docs/protocol.md:388` | `run.go:285-317` is the `levels` table, not the service composition | fixed — `4df8d8e` | citecheck |
| SR-P3-cite-86 | low | `docs/home-assistant.md:24`; `:38-39`; `docs/addon.md:107-108`; `addon/config.yaml:52-53` | `config_flow.py:38` is `:41` at core 2026.11.0; the slug check pinned to 2026.10.3, not decision 12's 2026.11.0 | fixed — `4df8d8e` | citecheck |
| SR-P3-doc-140 | low | `addon/DOCS.md:36-37`, `docs/addon.md:18-19`, `addon/CHANGELOG.md:12` | "Before Supervisor 2026.07" the folder is `addon_configs`; the rename is in 2026.06.0 | fixed with cfg-55 in one line — `4df8d8e` | — |
| SR-P3-doc-141 | low | `docs/protocol.md:678-682` | A removed withheld key's elements stay in the surface report "at v0.15.3"; `dropWithheld` removes them since v0.15.4 | fixed — `4df8d8e` | citecheck (the new citations) |
| SR-P3-brdg-05 | note (filed low) | `bridgeapi/kit.go:359-369`, `:341-342` | `decodeResponse` (a host's command response) applies neither the duplicate-member rule nor `MaxNesting`; no fuzz target | fixed: `uniqueKeys` before the decoder — `cd32471`, `46b034b`. Case-variant duplicates go to the decoder as in patches (accepted by the pre-merge read) | `TestDecodeResponseRulesAsPatch`; `FuzzDecodeResponse` in `make fuzz-smoke` |
| SR-P3-test-09 | note (filed low) | `bridgeapi/leak_test.go:30`, `:96-101` | The `/bridge` leak guard counts every goroutine; its `controllerapi` sibling counts only this repository's | fixed: `serverGoroutines` copied (separate external test packages) — `4fcfbf2` | `TestNoGoroutineLeakPerClient` (bridgeapi); a 1-in-10 leak mutation red |
| SR-P3-api-11 | note | `internal/daemon/http.go:27-44`, `nodes.go:336` | `Mux`, `MuxWith`, `MuxNodes`, `BridgeHalf` are exported test seams that bypass `apiHandler` | fixed: one documented seam `daemon.Mux(api, br, token)` building what `Run` serves (Host check included); `BridgeHalf` → `routeHalf` — `aa4decd` | the halves' harnesses run through it |
| SR-P3-test-12 | note | `Makefile:86-100` | `fuzz-smoke` lists its targets by hand | fixed — `63685fd` | `TestFuzzSmokeListsEveryTarget` in `internal/arch` |
| SR-P3-test-13 | note | `internal/daemon/hostsecrets_test.go:28-31` | A leak guard skips on a `go list` failure, in CI too, naming no issue | fixed: fails with `CI` set — `70b12c2` | the test itself |
| SR-P3-test-14 | note | `controllerapi/camera_events_internal_test.go:125-131` | `TestSignalRefusedIsNoEvent` asserts only "no panic" | fixed: a recording send path, no frame for the refusal, one for the end signal — `70b12c2` | the test itself (mutation red) |
| SR-P3-sup-52 | note | `release.yml:9-12`, `:57-69`, `:90-102`; rulesets | No signature or provenance; any `v*` tag on any commit releases, without tag protection | fixed (decision 42): `attest-build-provenance` on archives, `SHA256SUMS` and the images; tag must be on `origin/main`; `docs/operations.md` "Verifying a release" — `0c68299`, `4df8d8e`; the `v*` ruleset: see *Owner settings* | the release jobs' main check and attestation steps — CI only, run on a tag |
| SR-P3-sup-53 | note | repository settings (`security_and_analysis`) | Secret scanning and push protection are off on a public repository | accepted (decision 43): an owner setting, set by the session after the merge; `make secrets` stays the CI half | the setting |
| SR-P3-cfg-54 | note | `internal/daemon/run.go:228-229` | `FABRIC_SERVER_VERSION` and `FABRIC_SERVER_HEALTH_CHECK` are read as configuration (stop the start, or turn the daemon into a probe) | fixed: `actionFlags` not read from the environment — `7e88fc4` | `TestActionFlagsNotFromEnvironment` |
| SR-P3-cfg-55 | note | `addon/config.yaml:61-63`, `addon/DOCS.md:33-39` | The `app_config` map needs Supervisor 2026.06.0; no current doc says so | fixed with doc-140 — `4df8d8e` | — |
| SR-P3-doc-56 | note | `repository.yaml:6` | The maintainer address is not the owner's rule's | fixed — `4df8d8e` | — |
| SR-P3-doc-57 | note | `CONCEPT.md:47-49` | "share only the store file": the controller and the bridge node have one each | fixed — `4df8d8e` | — |
| SR-P3-cite-87 | note | `controllerapi/cmd_interact.go:23`, `:260`; `docs/by_design.md:50`, `:72`; compat `README.md:19` | Five ranges off by one to six lines | fixed — `8bac0c7`, `4df8d8e` | citecheck |
| SR-P3-cite-88 | note | `controllerapi/camera_errors.go:18` and 7 more | `types.ts` / `handler.ts` shorthands undefined in the Go files; `types.ts` ambiguous at the pin | fixed: full paths; the 8 `model.ts` citations name `packages/ws-client/src/models/model.ts` — `8bac0c7`, `2d84028` | citecheck (refuses an ambiguous file name) |
| SR-P3-cite-89 | note | `docs/protocol.md:468-469` | Two ranges attributed to `WebSocketControllerHandler.ts` are `logging-redaction.ts`'s | fixed — `4df8d8e` | citecheck |
| SR-P3-cite-90 | note | (a guard) | No standing guard for the citation class | fixed: `script/citecheck` + `citations.txt` (458 ranges); refuses a citation with no row, a range past its file's recorded length, a go-fabric or go-fabric-ui citation without a version, an ambiguous name; `-update` / `-verify` with the pins present; the rule in `CLAUDE.md` — `53fcdf4`, `b2902a6`, `cf061c1`, `62aa6cf` | `TestTreeCitations` in `make test` (no clone needed in CI) |
| SR-P3-sup-142 | note | `.github/dependabot.yml:11-12`, `:32-33` | `reviewers` requests no review (none on #2, #22, #71, #79, #88); dead configuration implying a review step | fixed: key dropped — `0c68299` | — |
| SR-P3-conc-144 | note | `controllerapi` topology events; go-fabric `controller/topology` `OnChanged` (v0.32.0) | After `remove_node` of a real (bridge) node, no `network_topology_updated` arrived within 30 s in 2 of 5 compat runs (server log: `registry.decommissioned`, `peer.removing`, then nothing); the pre-merge probe with a simulated node got it after 2.47 s. Likely the node had not entered the topology snapshot before removal, so `OnChanged` sees no diff; matterjs-server also emits only on a change (`NetworkTopologyService.ts:279-285` at `0bd06f22`) | **open**, carried to phase 4; the compat leg moves the topology with `import_test_node` meanwhile (3 of 3 green) | none yet |

## Not rows

- **SR-P3-cite-91:** not on file. `phase-3-c.md` carries rows 80–90 only;
  the verifier gave it no row, and A did not fix one. doc-140 may be the same
  fact (C's Supervisor claim, left not settled by C).
- **The verifier's dispositions:** T's NotDiscovered half folded into
  test-03, the masking question closed with test-09's re-rating, the heap
  neighbour (`TestBridgeWrites`) folded into test-07; C's 10 s Supervisor
  stop default and a second sample of 20 prose lines: no finding.
- **go-fabric-ui's npm notices:** an upstream candidate (go-fabric-ui embeds
  no notice beside `fabricui/dist/`); this server's half is in sup-43's fix
  (the notices and npm texts shipped from the module). No issue filed.
- **The pre-merge read's topology "no finding"** is superseded by conc-144:
  the probe with a simulated node held, the real-node leg did not.
- **B's other compat observations:** `check_node_update`'s InvalidCommand
  became api-143; `endpoint_added` reaching only a subscription without a
  node filter is client 1.5.5's routing (Home Assistant subscribes that
  way), no server issue.

## Pre-merge read (`phase-3-premerge.md`: 1 blocker, 0 should-fix, 5 nit, 1 low)

| ID | Sev. | Where | Claim | Status | Guard |
| --- | --- | --- | --- | --- | --- |
| SR-P3-test-190 | blocker | `script/coverfloor/floors.txt:6`, `main.go:116` | The slack rule of 3 fails on run-to-run spread (bridgeapi 90.8 / 91.1 on the same code); the message names the floor it already has | fixed: floors at measured minus 2 with a slack of 4; `math.Ceil` in the message; citecheck floor 62 — `f27cb84` | `make cover-check` (two runs green) |
| SR-P3-cfg-191 | nit | `.github/workflows/ci.yml:217`, `internal/daemon/run.go:323` | The stop step's `teardown.done` is logged on an error return too | fixed: `fabricserver.stopped` before the last `teardown.done`, and exit code 0 — `a582253` | the "add-on stop" step — CI only |
| SR-P3-cite-192 | nit | `script/citecheck/main.go:526-557` | A citation whose own version is removed borrows the next citation's pin | fixed: no version read past the next citation; a list ("a.go:1-2, b.go:3 at v0.32.0") shares its version — `cf061c1`; `docs/operations.md:372` given its version — `7266e89` | `TestResolve` cases |
| SR-P3-doc-193 | nit | `docs/operations.md:503-509`, `changelog.md` | `fabricserver.teardown.done` undocumented | fixed — `a582253`, `0450d99` | — |
| SR-P3-sup-194 | nit | `addon-image.yml:14-17`, `:40` | "Refused" dispatch from a branch is in fact a green skip | fixed: the first step fails with `::error::` on a non-tag ref — `a582253` | CI only, never run |
| SR-P3-sup-195 | nit | `script/licenses.sh:69` | "Named in the notices" is a substring match (`go-fabric` matched by `go-fabric-ui`) | fixed: backtick or `### <path> —` match — `a582253` | `script/licenses.sh check` (red without go-fabric's line) |
| SR-P3-api-143 | low | `controllerapi` OTA commands; `docs/protocol.md:133` | `check_node_update` answers InvalidCommand (9); Home Assistant 2026.11.0's update entity handles only `UpdateCheckError` | fixed: UpdateCheckError (10) and UpdateError (11), "OTA is not available in this server", matterjs-server's disabled-OTA answer (`ControllerCommandHandler.ts:2710-2711`, `:2762-2763` at `0bd06f22`) until decision 28's OTA bundle — `6ced6b2`, `0450d99` | `TestErrors` (codes 10 and 11); the compat test expects both errors |

The pre-merge guard-bite table (16 guards, each mutated and seen red) is in
`phase-3-premerge.md`; `make shellcheck` was not bitten locally.

## Guards (one per defect class)

| Class (rows) | Guard | Where |
| --- | --- | --- |
| Surface behind the token (test-01) | `TestEveryRouteBehindTheToken` over `apiRoutes` | `make ci` (`internal/daemon`) |
| Compat coverage (test-02, doc-48, api-143) | `test/compat/ha-commands.txt` + `conftest.py` (`COMPAT_REQUIRE_HA_PATH=1`) | `compat-python` job (required) |
| Citations (cite-80…89, doc-141, cite-192) | `script/citecheck`, `TestTreeCitations` | `make test` (in `make ci`) |
| The layer rule (test-04) | `TestLayersRefuse`, every package ruled, `judgedLayers`/`judgedUI` | `make ci` (`internal/arch`) |
| Fuzz targets (test-12, brdg-05) | `TestFuzzSmokeListsEveryTarget`; `FuzzDecodeResponse` | `make ci`; `make fuzz-smoke` |
| Required checks (sup-41) | `script/check-protection.sh` | `make protection-check`; nightly `protection` job (with `PROTECTION_READ_TOKEN`) |
| Action SHA pins (sup-42) | `script/check-action-pins.sh`; `sha_pinning_required` | `make lint` (lint job); repository setting |
| Licences (sup-43, sup-195) | go-licenses (`unknown` disallowed) + `script/licenses.sh check` | `make licenses` (security job) |
| Coverage ratchet (test-06, test-190) | `coverfloor` slack 4, `own` floors | `make cover-check` (coverage job, to be required) |
| Sleep after close (test-08) | `TestNoSleepAfterClose` + `TestSleepAfterCloseFound` | `make ci` (`internal/arch`) |
| Goroutine leaks (test-09) | `serverGoroutines` in both halves' leak tests | `make ci` |
| Add-on stop (cfg-40, cfg-191) | "add-on stop" step: `docker stop -t 60`, `stopped` before `teardown.done`, exit 0 | CI build job |
| `run.sh` (test-10) | `test/addon/run_test.sh`; `make shellcheck` | `make test-addon` in `make ci`; lint job |
| Doc ↔ binary drift (doc-44, doc-46) | `TestOperationsDocsNameGoFabricExtensions`; README status grep | `make ci`; `make version-check` |
| Actions read as configuration (cfg-54) | `TestActionFlagsNotFromEnvironment` | `make ci` |
| Release integrity (sup-50, sup-52, sup-194) | main-reachability checks, the add-on job's non-tag refusal, attestations; the `v*` ruleset | `release.yml`, `addon-image.yml` (on a tag); repository ruleset |

Guard runs: A round 1 at `b2902a6` (`make ci`, `race`, `test-386`,
`cover-check`, `fuzz-smoke` with 16 targets; `citecheck -verify`) and round 2
at `6ced6b2` (`ci`, `cover-check` twice, `race`, `test-386`, `fuzz-smoke`);
B round 1 at `4df8d8e` (`action-pins`, `shellcheck`, `test-addon`,
`licenses`, `version-check`, `release`, `ci`, `compat-python` with the bridge
three times) and round 2 at `0450d99` (`action-pins`, `licenses`,
`version-check`, `test-addon`, `lint`, citecheck, `compat-python` 3 of 3);
all exit 0 but `check-protection.sh` (red by design until the owner's
settings) and actionlint's two pre-existing SC2129 notes. `make docker` and
`make addon-image` did not run locally (disk). The coordinator's final run at
`0450d99`: `ci`, `race`, `test-386`, `cover-check`, `fuzz-smoke`, `vuln`,
`licenses`, `secrets`, `version-check`, `release`, `action-pins`, all exit 0.

## Owner settings (decision 43)

Set by the session with `gh api` after the fix pull request merges, reading
the current state first (the calls are in `phase-3-verify.md`, owner
questions 3–6):

- **Required checks:** add `test (386)` (decision 21, owed), `coverage` and
  `fuzz-smoke` to `main`'s required contexts (sup-41).
- **`sha_pinning_required: true`** on the repository's Actions permissions
  (sup-42, decision 41).
- **Secret scanning with push protection** (sup-53).
- **The `v*` tag ruleset:** create, update and delete by admins only
  (sup-52, decision 42).

The owner provides the secret **`PROTECTION_READ_TOKEN`** (a fine-grained
token on this repository, Administration: read) for the nightly `protection`
job (decision 45); until then the job skips with a warning.

## Carried

- **SR-P3-conc-144** to phase 4: a read and a probe of the topology update
  after a real node's removal (whether the node entered the snapshot before
  the removal; the server's observer against go-fabric's `OnChanged`); then
  the compat leg asserts the event on `remove_node` instead of
  `import_test_node`.
- **CI-only guards never run locally:** the build job's "add-on stop" step
  (cfg-40, cfg-191; first-run risks: the daemon's start in Docker's bridge
  network, the base's s6-overlay honouring `S6_CMD_RECEIVE_SIGNALS`), the
  add-on dispatch's non-tag refusal (sup-50, sup-194), and the attestation
  and main-reachability steps of `release.yml` and `addon-image.yml`
  (sup-52; they run on the next tag). Read their first runs.
- `make docker` and `make addon-image` did not run on this wave's tree.
