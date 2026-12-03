# Phase 3 fix wave, implementer B

- **Role:** implementer B (workflows, images, add-on, compat, docs), Opus, no sub-agents; brief `notes/briefs/2026-12-03-p3-fix.md`.
- **Branch:** `review/p3`, local only (no push, PR, tag or GitHub change). Commits on top of `6bdde60`:
  - `0c68299` ci(review-p3): supply chain, add-on stop and run.sh guards
  - `6bd23eb` test(compat): Home Assistant 2026.11.0's whole path through the client
  - `46b034b` fix(licenses): no Go source under licenses/; fuzz-smoke runs FuzzDecodeResponse (the coordinator's two requests from A)
  - `4df8d8e` docs(review-p3): phase-3 doc rows, non-Go citations, changelog
  - `2d84028` docs(review-p3): versions and full paths on the last flagged citations (the coordinator's list: `store/seal.go` and `client/interaction/report.go` at v0.32.0, `controller/camera/types.go` at v0.25.0, `matter_server/client/client.py`, `packages/ws-client/src/models/model.ts`; each read at its pin)
- **Not run locally:** no docker build or run (disk, brief). The images' digest pins, the licence copies in both Dockerfiles and the new add-on stop step of `ci.yml`'s build job run first in CI.

## Rows

| Row | Commit | Red test (or why none) | Guard |
| --- | --- | --- | --- |
| SR-P3-cfg-40 (decision 39) | `0c68299` | none locally (docker); the CI step asserts the image's `S6_CMD_RECEIVE_SIGNALS=1` and `S6_KILL_GRACETIME=45000`, so it is red on the old Dockerfile | `ci.yml` build job, step "add-on stop": the built image under s6 `/init` with `/data/options.json` and a stub `SUPERVISOR_TOKEN`, health-checked, `docker stop -t 60`, then `fabricserver.stopped` in the log, no `teardown.budget_exceeded`, stop under 55 s. Comments in `run.sh` and `config.yaml` corrected |
| SR-P3-test-02 (decision 40), doc-48 struck | `6bd23eb` | the first run of the extended test against the job named 15 entries not exercised; a probe entry (`get_all_credentials`) added to the list turned the green run red (`ha-commands.txt: not exercised: method get_all_credentials`) | `test/compat/ha-commands.txt` (33 entries: 23 client calls, 10 events, call sites at core 2026.11.0) + `test/compat/conftest.py` (records calls that returned or got a server error, events the client signalled; fails the session with `COMPAT_REQUIRE_HA_PATH=1`, which `run.sh` sets with the bridge). The reference bridge now runs with `--bridge-sim --app-pipe`. `test_discover` asserts the bridge in the list; `test_event_subscription` asserts `wifi_credentials_set`. `docs/compat.md` lists the other `/ws` commands with their Go tests; `docs/home-assistant.md` list corrected (it wrongly said `node_diagnostics` uses `get_matter_fabrics`/`get_vendor_names`; 1.5.5 calls only `get_node_ip_addresses`) |
| SR-P3-sup-41 (workflow half) | `0c68299` | `script/check-protection.sh` against the live protection: red, names `test (386)`, `coverage`, `fuzz-smoke` | `make protection-check` and the nightly job "required checks cover ci.yml" (needs the secret `PROTECTION_READ_TOKEN`, a fine-grained token with Administration: read; without it the job fails saying so) |
| SR-P3-sup-42 (decision 41) | `0c68299` | the check against a re-tagged `nightly.yml` line: red | `script/check-action-pins.sh` in `make lint` (`action-pins`) and the lint job; all 35 `uses:` by SHA with `# vX.Y.Z` |
| SR-P3-sup-49 | `0c68299` | none (workflow condition) | `dependabot.yml` group `thingfabric`; `dependabot-auto-merge.yml` skips any update naming `thingfabric.dev/` |
| SR-P3-sup-142 | `0c68299` | none (config) | `reviewers` dropped |
| SR-P3-sup-43 | `0c68299`, `46b034b` | `script/licenses.sh check` before the fix: red on the 5 unnamed modules, the payload and both Dockerfiles; a changed text: red | `make licenses`: go-licenses with `unknown` disallowed (`--ignore modernc.org/mathutil`, reason in the notices), then `script/licenses.sh check` (every linked module named, its texts under `licenses/<module>/` equal to the module's, no extra or Go file, payload and both Dockerfiles carry them). `make licenses-update` rewrites. The family's own notices (go-fabric's matter.js, go-fabric-ui's npm texts) ship from `licenses/thingfabric.dev/…` |
| SR-P3-sup-50 | `0c68299` | none (workflow) | the job runs only on a tag ref (`github.ref_type == 'tag'`), refuses a tag not on `main`; the `tag` input is gone, so no expression reaches `run:`. Difference from the brief: no input at all instead of an input through `env:` (the version is the tag's) |
| SR-P3-sup-51 | `0c68299` | none | builder and runtime by tag + digest in both Dockerfiles; Dependabot `docker` entry for `/deploy` and `/addon`; `BUILD_VERSION` default `dev`, passed by `make addon-image` |
| SR-P3-sup-52 (decision 42) | `0c68299`, docs `4df8d8e` | none | `release.yml`: tag must be on `origin/main`; workflow token read-only; `attest-build-provenance` v4.2.2 on archives + `SHA256SUMS` (create_release job) and the image (image job); `addon-image.yml` attests each add-on image. Difference: `id-token`/`attestations: write` sit on each job that produces and attests (three jobs), not on one; attestations go to GitHub's store (`push-to-registry` off), so the Supervisor's plain image is untouched. `docs/operations.md` "Verifying a release" |
| SR-P3-test-10 | `0c68299` | four mutations of `run.sh` (no `exit.nok`, no `umask`, the #45 list fix undone, `-s` instead of the 64-hex check) each red | `test/addon/run_test.sh` (5 cases, stub bashio, run.sh copy with its paths moved, anchors asserted), `make test-addon` in `make ci`, lint-job step; `make shellcheck` over 7 scripts, the lint job installs shellcheck v0.11.0 by checksum. `run.sh`'s SC2155 exports split |
| SR-P3-doc-44 (docs half) | `4df8d8e` | none | A's IDs test (go-fabric rows vs. `docs/operations.md`) |
| SR-P3-doc-45, decision 44 | `4df8d8e` | none | — |
| SR-P3-doc-46 | `4df8d8e` | `make version-check` with a wrong pin in the status line: red | `make version-check` greps the README status line for `v<version>`, `go-fabric <go.mod>`, `go-fabric-ui <go.mod>` |
| SR-P3-doc-47, cfg-55, doc-140, doc-56, doc-57, doc-141 | `4df8d8e` | none | — |
| cite-84, -85, -86, -87 (docs), -89 | `4df8d8e` | none | A's `script/citecheck` after `-update` |

## Not fixed

- cite-80 … -83, -88, -91 and the Go halves of doc-44, cfg-54: A's paths.
- None of my rows is left open.

## For implementer A / the coordinator

1. **citecheck `-update`:** my docs commits are in (last: `2d84028`). In check mode without the table, A's tool still names `report.go`, `controller/camera/types.go` and `matter_server/client/client.py` "no file the table knows"; they should resolve on `-update`. A check run at that commit (A's WIP tool) still refuses these docs citations as "no file of a pinned source", which look like resolver gaps rather than wrong citations: go-fabric paths without the module prefix (`store/seal.go` `docs/operations.md:337,340`; `controller/client/ping.go` at `8feaa508` `docs/by_design.md:15`; `client/interaction/report.go` `docs/protocol.md:345`; `node/surface.go` `docs/protocol.md:682`; go-fabric's `docs/security.md` `docs/operations.md:366`), `types.go` `docs/protocol.md:460`, the python client's `client.py` in `protocol/testdata/compat/python/README.md:13,21`, and Home Assistant core files (`homeassistant/components/matter/*.py` at 2026.11.0, now written with their full path in `test/compat/`). **`licenses/` must be excluded from the scan** (verbatim upstream notices).
2. **Teardown end line:** the CI stop step asserts `fabricserver.stopped` (`run.go:611`), which is logged before the deferred teardown of camera, controller and nodes. A log line after the last deferred stop (e.g. `fabricserver.teardown.done`) would let the step assert the whole teardown; then change the grep in `ci.yml` (one line, B's path).
3. **Changelog:** I added A's user-visible lines (cfg-54: the two variables ignored; doc-44: the help text without the retired ID) under Unreleased. Check them against A's final code.
4. **Owner settings (decision 43, coordinator):** the required checks (`protection-check` names `test (386)`, `coverage`, `fuzz-smoke` as missing), `sha_pinning_required`, the `v*` tag ruleset, secret scanning; and the **secret `PROTECTION_READ_TOKEN`** (fine-grained, this repository, Administration: read) for the new nightly job, which fails until it exists.
5. **Observations from the compat run, for the coordinator to rate (no row written):**
   - After `remove_node` of the commissioned bridge, no `network_topology_updated` reached the opted-in client within 30 s (the node was in the topology before; go-fabric's `Changes` hook includes `Decommissioned`). The job now moves the topology with `import_test_node`. Possibly a server or go-fabric gap; worth a Fable read against matterjs-server's `nodeRemoved`.
   - `check_node_update` answers InvalidCommand (decision 28); Home Assistant's update entity catches only `UpdateCheckError` (core 2026.11.0 `update.py:146-163`), so a node with an OTA requestor logs an error at each update poll until the OTA bundle.
   - The client signals `endpoint_added` without a node id (client 1.5.5 falls through to the generic forward), so only a subscription without a node filter sees it; Home Assistant subscribes that way (`adapter.py:130`). No server issue.
6. `.github/workflows/*.yml`: actionlint v1.7.7 reports only the two pre-existing SC2129 style notes (`addon-image.yml:76`, `release.yml:114`).

## Guards run (HEAD `4df8d8e`, with A's uncommitted Go WIP in the tree)

- `make action-pins` exit 0; `make shellcheck` (shellcheck 0.11.0) exit 0; `make test-addon` exit 0 (5 cases); `make licenses` exit 0; `make version-check` exit 0; `make release` exit 0 (archives carry `licenses/`, 106 entries); `make ci` exit 0.
- `make compat-python` with `COMPAT_BRIDGE=1`: green three times (`13 passed`, `ha-commands.txt: all 33 entries exercised`), without the bridge `12 passed, 1 skipped`.
- `script/check-protection.sh`: exit 1 by design (the owner's settings are open).
- actionlint: exit 1 on the two pre-existing style notes only.
- Not run: docker builds and the CI stop step (no docker builds locally); `make race`, `test-386`, `cover-check`, `fuzz-smoke` (A's, no Go change of mine).

## Round 2 (pre-merge rows, `held/phase-3-premerge.md`)

Commits on top of `879545d`:

- `a582253` ci(review-p3): pre-merge rows on the stop check, the add-on dispatch, the notices match
- `7266e89` docs(cite): controller/reseal.go:16-39 states its go-fabric version (sent to the coordinator at once)
- `0450d99` docs,test(review-p3): OTA refusals as matterjs-server without OTA; the teardown line

| Row | Commit | Check |
| --- | --- | --- |
| SR-P3-cfg-191 | `a582253` | The stop step now requires `fabricserver.stopped` before the last `fabricserver.teardown.done`, and `docker inspect` exit code 0. Not run locally (docker). |
| SR-P3-doc-193 | `a582253` (docs/operations.md, Stopping), `0450d99` (changelog Added) | — |
| SR-P3-sup-194 | `a582253` | The job no longer has the tag condition in its `if`. Its first step fails with `::error::` on a non-tag ref, and the header says so. |
| SR-P3-sup-195 | `a582253` | `licenses.sh` matches `` `<path>` `` or `### <path> —`. Red when go-fabric's ``Module: `thingfabric.dev/go-fabric` `` line is removed; green on the tree. |
| SR-P3-api-143 (docs/test side) | `0450d99` | `docs/protocol.md:133` and the error table (10 and 11 are now raised), with `ControllerCommandHandler.ts:2710-2711`, `:2762-2763` and `WebSocketMessageTypes.ts:100`, `:102` at `0bd06f22`. The compat test expects `UpdateCheckError` and `UpdateError`, and `test_not_implemented` now uses `get_thread_diagnostics`. compat.md, home-assistant.md and the changelog are updated. A's code: `6ced6b2`. |
| (6) topology on removal | `0450d99` (not adopted) | A Waiter created right before `remove_node`, matching a topology without the node, timed out after 30 s in **2 of 5** local runs. In the failing runs `network_topology_updated` never arrived; the server log shows `registry.decommissioned` and `peer.removing`, then nothing. That rate is too flaky for a required job, so the leg stays on `import_test_node` (3 of 3 green) with a comment that names the flake. **For the coordinator:** this is a new candidate row. Sometimes no update is emitted after a real node's removal, either through the server's observer or go-fabric's snapshot comparison (`topology.Service.OnChanged` emits only a differing snapshot). It needs a read and a probe on the server side (A's paths or go-fabric). |

Guards (HEAD `0450d99`):

- `make action-pins`, `make licenses`, `make version-check`, `make test-addon`, `make lint` (shellcheck 0.11.0 on PATH): all exit 0.
- `go run ./script/citecheck`: exit 0, "566 citations read, every one of a pinned source in the table (458 ranges)".
- `make compat-python` with the bridge: with the final test, 3 of 3 green ("13 passed", "all 33 entries exercised"), run against A's OTA code (as committed in `6ced6b2`). The removal variant: 2 of 5 red, as described above.
