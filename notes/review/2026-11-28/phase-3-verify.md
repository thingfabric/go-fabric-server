# Phase 3 verifier

- **Role:** verifier for phase 3 (brief `notes/briefs/2026-12-03-p3-verify.md`), Opus, no sub-agents.
- **Baseline:** `9098388`; review worktree `review/p3` at `9068901` (notes only above the baseline). Every `file:line` below holds at `9098388`.
- **Scratch tree:** `~/.cache/server-p3/v/tree` (detached at `9068901`). The mutations were reverted (`git status`: clean but for the probe). It holds one uncommitted probe, `controllerapi/p3_v_notdiscovered_test.go`. Logs and source extracts are in `~/.cache/server-p3/v/`: `mut-bridge.log`, `stalled.log`, `s6-README.md`, `s6lim.c`, `wsapi.md`, `cch.ts`, `wsh.ts`.
- **Read:**
  - the reports `held/phase-3-{t,d,c}.md`;
  - the reviewers' brief, README "Method per phase" and "Finding IDs", and `decisions.md` 1–37.
- **Pinned sources:**
  - go-fabric `v0.32.0` (module cache) and `v0.18.0` (tag);
  - go-fabric-ui `v0.17.0`;
  - matterjs-server `0bd06f22`;
  - python client 1.5.5 (venv);
  - Home Assistant core `2026.11.0` and `2026.10.3`.
- **GitHub, read only:**
  - home-assistant/docker-base `2026.11.1` (`caefff38`);
  - just-containers/s6-overlay `v3.2.3.2`;
  - skarnet/s6-linux-init `v1.2.0.2`;
  - home-assistant/supervisor at `2026.05.1`, `2026.06.0`, `2026.11.0` and the compare between the first two;
  - this repository's protection, runs, Dependabot pull requests and collaborators.

## Rows checked

### Mediums

| ID | Verdict | Own `file:line` | Probe → output | Reason |
| --- | --- | --- | --- | --- |
| SR-P3-test-01 | **confirmed, medium** | `internal/daemon/http.go:117`, `gates_test.go:276` | Mutation: `http.go:117` serves `/bridge*` from the bare mux. Results: `go test -count=1 ./internal/daemon/` → `ok … 30.868s`; T's guard copied in → `p3_t_bridgetoken_test.go:31: /bridge/default?token=wrong without the token: 503, want 401`; the guard is green on the baseline (`ok 0.022s`). | The guard that the fixed SR-P0-auth-31 promised does not exist. A refactor would ship `/bridge` open. |
| SR-P3-test-02 | **confirmed, medium** | `test/compat/test_python_client.py:101-108`, `:186-205`, `:143-146`; `controllerapi/dispatch.go:48-105` | HA 2026.11.0 `grep -oE 'matter_client\.[a-z_]+'` over `homeassistant/components/matter/` against the job's calls. | See *HA's path* below. HA sends 9 of the 33 uncovered commands, and device control is among them. |
| SR-P3-cfg-40 | **confirmed, medium** | `addon/config.yaml:26`, `:44-50`; `addon/Dockerfile:47`; `script/run.sh:7-8`, `:129` | Read the s6 sources at the pinned versions (details below). | The daemon is not PID 1 and gets KILL 3 s after TERM, whatever `timeout: 60` says. |
| SR-P3-sup-41 | **confirmed, medium** | `.github/workflows/ci.yml:125-147`; branch protection | `gh run view`: `1f499e2 main push failure failed: test (386)` and `74b0f25 main push failure failed: coverage`, both ancestors of `9098388`. Required contexts: `build, lint, test (ubuntu-latest), test (windows-latest), codeql (go), security (…), compat-python`. | `coverage`, `fuzz-smoke` and `test (386)` are advisory under auto-merge. `fuzz-smoke` has not yet been red on main, but nothing would stop that. |
| SR-P3-sup-42 | **confirmed, medium** | `release.yml:14-16`; `.github/dependabot.yml:24-25` | `grep -rn "uses:" .github/workflows \| grep -v "@[0-9a-f]\{40\}"` → **27** (D said 26): checkout ×12, setup-go ×10, setup-python, and the 4 docker actions in `release.yml`. `actions/permissions`: `"sha_pinning_required":false`. | Mutable tags run with `contents: write` and `packages: write`, and `dependabot.yml` says the opposite. |
| SR-P3-sup-43 | **confirmed, medium** | `Makefile:20`, `:115`; `deploy/Dockerfile:36`; `THIRD-PARTY-NOTICES.md:94-100` | `go version -m` gives 22 deps (16 third-party). Unnamed in the notices: `go-humanize` (MIT), `google/uuid` (BSD-3), `bigfft` (BSD-3); `modernc.org/libc` and `memory` are named in prose at `:97`. `licenses/` holds 5 texts. `go-licenses report` → `modernc.org/mathutil,Unknown,Unknown`, and `make licenses` passes it. | MIT and BSD require the notice with a binary. The archives (`RELEASE_PAYLOAD`) and both images carry none. |
| SR-P3-cite-80 | **confirmed, re-rated to low** | the 24 rows of C's table | `wsapi.md` = `0bd06f22:docs/websockets_api.md`, 2546 lines. I checked 14 corrected ranges (below), and all hold. The cited lines are past the end of the file (`:2932…`, `:3026…`, `:3070…`) or on unrelated text: `:1521` is the ICE masking, `:82-84` a JSON fence, `:50-52` the error example, `:2385` the error-code table, `:1452` a camera table. | The cause is systemic (read-map margins, `f1b2be0`). No behaviour and no user are affected. Earlier cite rows were notes (SR-P1-cite-03, -119). Low, not medium: the cost is a reader's check, and the guard (cite-90) is what matters. |

**Corrected ranges I read** (SR-P3-cite-80; 14, the brief asks for at least 8). Each holds at `0bd06f22`:

| Range | What it holds |
| --- | --- |
| `:636-640` | Paths |
| `:676` | `read` |
| `:730` | `subscribe` |
| `:795` | `unsubscribe` |
| `:2143-2147` | backpressure on reports |
| `:275-281` | `set_default_fabric_label` and its owner rule |
| `:336-340` | `discovery_timeout_s` |
| `:359-364` | the filter types |
| `:66-74` | the `reason` values |
| `:34-38` | `args` null or absent |
| `:208-210` | named lists |
| `:214-219` | write-only secrets |
| `:256-260` | `get_all_credentials` |
| `:2342-2347` | unknown values and `{}` |

**HA's path (SR-P3-test-02).**

- **Sent by HA, not run by the job:**

  | Command | Client 1.5.5 call | HA 2026.11.0 call sites |
  | --- | --- | --- |
  | `device_command` | `send_device_command` | 13: `entity.py:451`, `switch.py:159`, `lock_helpers.py:371`, `:392`, `:418`, `:456`, `:502`, `:546`, `:723`, `:741`, `:762`, `:811`, `:842` |
  | `device_command` | `remove_matter_fabric`, which sends `RemoveFabric` (`client.py:507-515`) | `api.py:319` |
  | `write_attribute` | `write_attribute` | `entity.py:470` |
  | `diagnostics` | `get_diagnostics` | `diagnostics.py:46`, `:60` |
  | `commission_with_code` | `commission_with_code` | `api.py:155` |
  | `set_thread_dataset` | `set_thread_operational_dataset` | `api.py:202` |
  | `check_node_update` | `check_node_update`, `otaRoute` here (decision 28); the error shape HA's `async_update` sees is not run | `update.py:148` |
  | `camera_provide_ice_candidates` | `camera_provide_ice_candidates` | `camera.py:197` |

- **Events:**
  - HA subscribes to `ATTRIBUTE_UPDATED`: `entity.py:222`, `:249`, `:268`, `:277`.
  - It subscribes to `NODE_UPDATED` (`adapter.py:150`) and to `ENDPOINT_ADDED` and `ENDPOINT_REMOVED` (`adapter.py:129`, `:134`).
  - The job waits for none of these.
- **Covered only through the parts of a composite call:**
  - `node_diagnostics` (`api.py:250`): the client builds it from `get_node_ip_addresses` and the node's attributes (`client.py:558-…`).
  - The two parts are covered, but the assembled `NodeDiagnostics` is not.
- **Not sent by HA:**
  - the other 24 uncovered commands: ICD register/unregister/resync, credentials listing, thread diagnostics, read/subscribe, batched, ACL, binding, OTA upload, log level, the test node, and so on;
  - `update_node` is sent (`update.py:269`) and is covered as InvalidCommand (`:143-146`).
- **The two weak assertions:** `test_discover` passes on an empty list, and `test_event_subscription` asserts only `data is not None`.
- **Fix scope:** HA's path. See the owner question *Compat target*.

**The stop sequence (SR-P3-cfg-40).**

- **The base and its s6:**
  - `addon/Dockerfile:16` pins `amd64-base` 2026.11.1.
  - docker-base `2026.11.1:alpine/Dockerfile:48` has `S6_OVERLAY_VERSION=3.2.3.2`.
  - `:132` has `ENTRYPOINT ["/init"]`.
  - `:140-145` sets `S6_BEHAVIOUR_IF_STAGE2_FAILS`, `S6_CMD_WAIT_FOR_SERVICES*` and `S6_SERVICES_READYTIME`. It sets no `S6_KILL_GRACETIME` and no `S6_CMD_RECEIVE_SIGNALS`.
- **The kill grace time:**
  - s6-overlay `v3.2.3.2` `libexec/stage0:51-53` passes `-q` only when `S6_KILL_GRACETIME` is set.
  - `conf/versions` pins s6-linux-init `v1.2.0.2`, whose `s6-linux-init-maker.c:45` has `finalsleep = 3000`.
- **How the CMD runs:**
  - `skel/rc.init:97-107` runs the CMD as a child of the stage-2 script.
  - The CMD gets its own TERM only with `S6_CMD_RECEIVE_SIGNALS` (`stage0:73-77` diverts the signals).
  - Otherwise it gets the final broadcast TERM, and KILL 3 s later (README `:858-860`, `:903-916`).
- **`init: false` is right and stays:**
  - The add-on's `init: false` (`config.yaml:26`) keeps s6 as PID 1, which s6-overlay v3 needs (README `:36`, `:112`).
  - `init: true` would put Docker's init in front of it. This is inferred; it was not run.
- **The daemon is not PID 1:** `run.sh:129` `exec`s the daemon in the CMD's process, so the comment at `:7-8` is wrong.
- **What the timeout bounds:** the Supervisor passes `timeout` to `docker stop` (supervisor `2026.11.0` `docker/interface.py:574`; `apps/validate.py:555-557`, default 10, range 10–300). That bounds only Docker's wait for `/init`.
- **Fix shape:** see the owner question *Add-on stop*.

### Sample of lows and notes

| ID | Verdict | Own `file:line` | Probe → output | Reason |
| --- | --- | --- | --- | --- |
| T SR-P3-brdg-05 | **confirmed, re-rated to note** | `bridgeapi/kit.go:359-369`, `:341-342` | T's red test copied in: `a response giving a member twice was accepted (status 2)` and `a response nested 129 levels was accepted` | Only the `/bridge` token holder reaches it: the host answering its own device's command. A duplicate member only picks a value the host chooses anyway. The nesting is bounded by the read limit and the stdlib's depth, and the quadratic cost of bound-43 does not arise here. It is a consistency fix, kept in the wave with the fuzz target. |
| T SR-P3-test-07 | **confirmed, low** | `bridgeapi/bounds_test.go:181-198` | `GOMAXPROCS=1`, four tests, `-test.count 12`: **3 of 12** failed (16, 17, 19 MiB). Alone ×20: 0. | A process-wide heap bound. The neighbour is settled below (new data, no new row). |
| T SR-P3-test-03 | **confirmed, low** | `controllerapi/commands_test.go:399-400` | My probe `controllerapi/p3_v_notdiscovered_test.go` (QR code of discriminator 1234, `discovery_timeout_s` 2) → `reason not-discovered`, PASS 2.21 s | The server behaves; only the guard is dead. The probe is the NotDiscovered half's regression, ready to copy. |
| T SR-P3-test-09 | **re-rated to note** | `bridgeapi/leak_test.go:30`, `:96-101` | Mutation: one goroutine leaked per 10th `ServeHTTP` (`bridgeapi/api.go:245`) → `leak_test.go:101: goroutines 21 before, 30 after`, FAIL | The guard bites and the base is 21, so foreign goroutines do not mask a leak of this size. A leak under 6 passes because of the slack of 5, not because of masking. What remains is the 386 false-positive risk of the fixed sibling, which is inferred. |
| T SR-P3-test-12 | **confirmed, note** | `Makefile:86-100` | `grep -rhoE '^func Fuzz…' --include=*_test.go \| sort -u \| wc -l` → 15 | A hand list; brdg-05's new target would be the 16th. |
| D SR-P3-sup-50 | **confirmed, low** | `addon-image.yml:19-24`, `:65`, `:86-92`, `:124-126` | `gh api …/collaborators` → `SukramJ admin`, the only one; an organisation repository | `workflow_dispatch` needs write access, and only the owner has it, so the expression injection is self-injection (a note on its own). The low part is the overwrite of a released `:<version>` image from a non-tag ref, an operator error that the Supervisor then pulls. |
| D SR-P3-cfg-54 | **confirmed, note** | `internal/daemon/run.go:228-229` | D's binary: `FABRIC_SERVER_VERSION=0.11.0` → `FABRIC_SERVER_VERSION: parse error`; `=true` → prints `go-fabric-server 0.10.0 …`, exit 0; `FABRIC_SERVER_HEALTH_CHECK=http://127.0.0.1:1/health` → `connection refused`, exit 1 | Actions read as configuration. |
| D SR-P3-doc-45 | **confirmed, low** | `changelog.md:30-32`, `:274-276` against `:59-61` | `sed -n` | Contradicts #98. Also `decisions.md` 24 still says the arm/v7 archives stay, and #98 has no decision row (owner question 8). |
| C SR-P3-cite-82 | **confirmed, low** | `controllerapi/camera_events.go:32`, `:113`; `cmd_camera.go:89` | v0.32.0: `service.go:69-70` = `}` and a blank line; `session.go:400-401` = signal-box godoc; the key ceiling is at `session.go:22-26`. v0.18.0: `session.go:400` = `jsLength(req.Key) > clientSessionKeyMaxLength`, `service.go:69-70` = "must not block". | Written at v0.18.0, with no version stated. |
| C SR-P3-cite-84 | **confirmed, low** | `internal/daemon/web.go:43`; go-fabric-ui `v0.17.0:fabricui/options.go:333-343` | `AllowHost` at `:343`, `AllowedHosts` at `:321-332` | Moved by +14. |
| C SR-P3-cite-86 | **confirmed, low** | `docs/home-assistant.md:24` | core `2026.11.0:config_flow.py:41` `DEFAULT_URL`; `:38` at 2026.10.3; the slug check is at `:272` at 2026.11.0 | The pin is stale. |

## Not-settled items, disposed

| Item | Disposition | Evidence |
| --- | --- | --- |
| T test-03, the NotDiscovered half | **no new row**, folded into test-03 | Probe green, as above. The fix wave copies `p3_v_notdiscovered_test.go` (it imports `go-fabric/secure/setup` only to build the QR code; a literal code string avoids the facade question). |
| T test-09, the masking | **no finding**; test-09 re-rated to note | The mutation went red, as above. |
| T test-07, the neighbour | **no new row**, folded into test-07 | Pairs ×15 at `GOMAXPROCS=1`: `TestBridgeWrites` + Stalled 1 fail; `TestBridgeOneClient` + Stalled 0; `TestDeclareForgetRefusedAtCall` + Stalled 0; the latter two together + Stalled 0. With all three: 3 of 12. `TestBridgeWrites` is the neighbour, and the others amplify it. |
| D, Dependabot's `reviewers` | **new row SR-P3-sup-142** | |
| D, go-fabric-ui's npm notices | **upstream candidate**, no row here | go-fabric-ui `v0.17.0` carries `THIRD-PARTY-NOTICES.md` ("npm packages in the built bundle", `:6-18`) and `licenses/npm/` in its module, but `fabricui/dist/` (the `//go:embed all:dist`, `spa.go:19`) has no notice file and no `@license` comment. Upstream candidate: go-fabric-ui embeds its notices beside `dist`, or exports them. This server's half is in sup-43's fix: ship go-fabric-ui's notices and npm texts from the module with the archives and images. |
| D, `docs/protocol.md:678-682` (`recordWithheld` at v0.15.3) | **new row SR-P3-doc-141** | |
| C, Supervisor: `addon_configs` before 2026.07 | **new row SR-P3-doc-140** | |
| C, Supervisor: the 10 s default stop timeout | **no finding** | supervisor `2026.11.0:supervisor/apps/validate.py:555-557` `vol.Optional(ATTR_TIMEOUT, default=10)`, `Range(min=10, max=300)`; used by `docker/interface.py:574`. `docs/operations.md:497`, `run.go:653` and `addon/config.yaml:44` hold. |
| C, the 192 unread prose lines | **no finding** (a second sample of 20, seeded draw from `~/.cache/server-p3/c/prose.txt`) | All 20 hold at `0bd06f22`. Among them: `--bluetooth-adapter` and `--ble-proxy` (`docs/cli.md:43-44`); `toOptionalNumber` (`cameraCommands.ts:115`); `SDKStackError` "No or invalid response received while querying fabrics" (`ControllerCommandHandler.ts:2420`); the test-certificate refusal (`:304-308`); available while Reconnecting (`Nodes.ts:123-128`); the ACL one-entry result (`:2661-2673`); the echoed `message_id` (`WebSocketControllerHandler.ts:939`, `:1154`); thread dataset hex-only (`:2173-2176`, `:2274`); commission at the known address first (`:2086-2093`); discover defaults `""`, `-1` (`:2170-2180`); the topology `nodeAdded`/`nodeRemoved` (`NetworkTopologyService.ts:79-80`); the timestamp resolver (`EventTimestampResolver.ts:14-33`); and the compat README's commit pin. The rest are generic ("maps onto matterjs-server's …"). |

## Overlaps

| Pair | Decision |
| --- | --- |
| D **doc-48** ↔ T test-02 | **doc-48 struck, duplicate of test-02.** The four commands doc-48 names are all on HA's path; test-02's fix covers them and corrects `docs/home-assistant.md:53-55` in the same change. |
| C cite-90 ↔ T | **Not a duplicate.** T has no citation row, so cite-90 is the one guard row for the cite class, owned by the wave. |
| D sup-41 ↔ T test-06 | **Not a duplicate.** sup-41 is "the coverage job does not gate", a setting; test-06 is "the floors are slack", the tool. Both stay, and they are fixed together. |
| T test-10 ↔ D (shellcheck) | **No D row exists**, so test-10 stays as the row (`run.sh` untested, no shellcheck). The `run.sh:7-8` comment belongs to cfg-40's fix. |
| C **cite-91** | **Not on file.** `held/phase-3-c.md` has rows 80–90 only (11). The brief's 44 rows imply a 23rd low, which this file does not carry (T 8 + D 8 + C 6 = 22). If C's final message named a cite-91, its text has to come from there: it is not verified and gets no row. SR-P3-doc-140 below may be the same fact (C's Supervisor claim, which C left not settled). |
| cfg-55 ↔ doc-140 | **Related, not a duplicate.** Both are Supervisor minimums. They are fixed in one `DOCS.md` line: 2026.06.0 for the `app_config` map and for the rename. |

## New rows

| ID | Sev. | `file:line` at `9098388` | Claim | Reference | Fix |
| --- | --- | --- | --- | --- | --- |
| SR-P3-doc-140 | low | `addon/DOCS.md:36-37`, `docs/addon.md:18-19`, `addon/CHANGELOG.md:12` | "Before Supervisor 2026.07 the folder is named `addon_configs`" | home-assistant/supervisor: `2026.05.1:supervisor/config.py:57` `ADDON_CONFIGS = PurePath("addon_configs")`; `2026.06.0:…:57` `APP_CONFIGS = PurePath("app_configs")`; the rename commit `355396aeab` "Migrate addon/addons config paths and schema names to app/apps (#6865)" is in `compare/2026.05.1...2026.06.0`. A user on 2026.06.x is told the wrong folder. | "Before Supervisor 2026.06" in all three, together with cfg-55's minimum |
| SR-P3-doc-141 | low | `docs/protocol.md:678-682` | A removed withheld key's elements stay in the node's surface report until it is declared again or the daemon restarts ("at go-fabric v0.15.3") | go-fabric `v0.32.0` `node/surface.go:422-433` (`dropWithheld`), `node/aggregator.go:1080-1110` (`Batch.Remove` drops the withheld record), `node/reserve.go:615-617` (`Forget`). `dropWithheld` exists since v0.15.4 (tag loop). The server removes through `Aggregator().Remove` and `Forget` (`bridgeapi/commands.go:526`, `:562`). A `/bridge` host author is told of a limitation that is gone. | Drop the sentence, or state the v0.32.0 behaviour, and cite the lines |
| SR-P3-sup-142 | note | `.github/dependabot.yml:11-12`, `:32-33` | `reviewers: ["SukramJ"]` requests a review on each Dependabot pull request | `gh api …/issues/{88,79,71}/timeline`: no `review_requested` event; `gh pr list --author app/dependabot`: no review requests on #2, #22, #71, #79, #88. No CODEOWNERS. It is dead configuration that implies a review step. | Drop the key: the owner is the sole maintainer and auto-merge decides. If a review is wanted, add CODEOWNERS. |

## Guards (one per confirmed defect class)

| Class (rows) | Standing guard | Where |
| --- | --- | --- |
| Surface behind the token (test-01) | A table test over every pattern `muxRoutes` registers, with two halves served: each is asked without and with a wrong token and must answer 401 | `make ci` (go test, `internal/daemon`) |
| Compat coverage (test-02, doc-48) | `test/compat/ha-commands.txt`: HA 2026.11.0's command and event set, with call sites. The compat run asserts that each was sent and answered (the server's per-command counter in `/metrics`, or the test's own log), and fails on a missing one. | `compat-python` workflow job (required) |
| Citations (cite-80…89) | `script/citecheck`: each `<pinned file>:<range>` resolves at its pin through a committed table of ranges and their hashes, written when a reader checks a citation. It refuses `docs/websockets_api.md:n` with n > 2546, and go-fabric or go-fabric-ui line citations without a version. No clone is needed in CI. | `make ci` (lint) |
| The layer rule (test-04) | `TestLayersRefuse` (refused and allowed pairs), a `judgedLayers > 0` bite line, and "every package of the module is in `layers`" | `make ci` (`internal/arch`) |
| Fuzz targets (test-12, brdg-05) | A test that compares `go test -list '^Fuzz' ./...` with the Makefile's list, or the Makefile generates the list | `make ci` |
| Required checks (sup-41) | A protection check: the required contexts ⊇ the jobs of `ci.yml`. It needs a token that can read protection (`administration: read`). | Nightly workflow with a fine-grained read token; otherwise a `make protection-check` the release checklist runs. GitHub cannot enforce it from `make ci`. |
| Actions SHA pins (sup-42) | `sha_pinning_required: true` (GitHub enforces it; owner setting), and a lint grep refusing `uses: …@` without 40 hex | Repository setting, plus `make lint` (in `make ci`) |
| Licences (sup-43) | `make licenses` with `unknown` disallowed (`--ignore modernc.org/mathutil` with its reason). A script: every module of `go version -m` appears in `THIRD-PARTY-NOTICES.md` and has a text under `licenses/`, and `RELEASE_PAYLOAD` and both Dockerfiles carry `licenses/`. | Security job (workflow, required) via `make licenses` |
| Coverage ratchet (test-06) | `coverfloor` fails when the slack is more than 3 points | Coverage job (workflow, to be required) |
| Sleep after close (test-08) | An AST check in `internal/arch`: no `time.Sleep` directly after a `Close()` in the halves' `_test.go` files | `make ci` |
| Add-on stop (cfg-40) | `make addon-image` + `docker run`/`docker stop -t 60` in the build job, asserting the teardown's end line in the log | CI build job (workflow) |
| `run.sh` (test-10) | `shellcheck script/run.sh test/compat/run.sh` and a stub-`bashio` test | Lint job (workflow); the shell test in `make ci` when `bash` is present |
| Doc ↔ binary drift (doc-44, doc-46) | A test comparing the IDs in `docs/operations.md` with `node.AheadRows`; `make version-check` greps the README status line | `make ci` and `make version-check` |

## Owner questions (wizard, recommendation first)

1. **Scope of the fix wave.**
   - **Recommendation:** every confirmed row with a fix, lows and notes included (as decisions 20, 29, 37), plus the three new rows and the guards above. The owner-only settings (questions 3–6) go as a separate list with the exact calls.
   - Best architecture: yes. One standing guard per class keeps the defects from coming back, and splitting the wave leaves guards owed again (sup-41 shows what an owed guard costs).
2. **Add-on stop.**
   - **Recommendation:** in `addon/Dockerfile`, `ENV S6_CMD_RECEIVE_SIGNALS=1` with `S6_KILL_GRACETIME=45000` as a backstop. Keep `init: false`. Correct the comments in `run.sh:7-8` and `config.yaml:44-50`. Add the CI stop test. The owner's live stop check stays the release gate (decision 13).
   - The alternatives:
     - **(b) `S6_KILL_GRACETIME` alone:** the daemon still gets TERM only in stage 4, after `rc.shutdown`, together with every process.
     - **(c) An s6-rc longrun service** with `timeout-down` and a finish script that halts the container: the community-add-on idiom, but a supervision layer the single daemon does not need, plus a second exit path.
     - **(d) `init: true`:** puts Docker's init in front of s6 v3, which must be PID 1.
   - Best architecture: (a) is. The daemon receives the signal itself, its own budgets (5 s and 30 s) govern, the container ends when it exits, and `timeout: 60` is the outer bound it was meant to be.
3. **Required checks** (only the owner can set them).
   - **Recommendation:** add `test (386)` (decision 21, owed), `coverage` and `fuzz-smoke`. All three run on every pull request without path filters (`ci.yml:12-16`), so they always report.

     ```sh
     gh api -X PATCH repos/thingfabric/go-fabric-server/branches/main/protection/required_status_checks --input - <<'EOF'
     {"strict": true, "contexts": ["build", "lint", "test (ubuntu-latest)", "test (windows-latest)", "test (386)", "coverage", "fuzz-smoke", "codeql (go)", "security (vuln + licenses + secrets)", "compat-python"]}
     EOF
     ```
   - Best architecture: yes. Under auto-merge a guard that is not required is advisory, and the registers promised standing guards.
4. **SHA pinning and Dependabot's 0.x auto-merge.**
   - **Recommendation, the wave's part:**
     - Pin all 27 action references by SHA with `# vX` comments.
     - Give `release.yml` per-job permissions.
     - In `dependabot.yml`, keep auto-merge for actions (SHA bumps) and for gomod patch updates, and take `thingfabric.dev/*` out of auto-merge (`ignore` or a group the workflow skips), so a go-fabric or go-fabric-ui lift stays its own reviewed pull request (decisions 7, 25).
   - **The owner's call:**

     ```sh
     gh api -X PUT repos/thingfabric/go-fabric-server/actions/permissions --input - <<'EOF'
     {"enabled": true, "allowed_actions": "all", "sha_pinning_required": true}
     EOF
     ```
   - Best architecture: yes. Immutable references, with Dependabot as the only mover, and a family lift is a reviewed change because 0.x "minor" is breaking.
5. **Signing, provenance and tag rules.**
   - **Recommendation:** `actions/attest-build-provenance` for the archives, `SHA256SUMS` and both images. It is Sigstore-signed and verifiable with `gh attestation verify`, and needs `id-token: write` and `attestations: write` on that job only. `release.yml` also refuses a tag whose commit is not reachable from `origin/main`.
   - **A tag ruleset (owner):**

     ```sh
     gh api -X POST repos/thingfabric/go-fabric-server/rulesets --input - <<'EOF'
     {"name": "release tags", "target": "tag", "enforcement": "active", "conditions": {"ref_name": {"include": ["refs/tags/v*"], "exclude": []}}, "rules": [{"type": "creation"}, {"type": "update"}, {"type": "deletion"}], "bypass_actors": [{"actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "always"}]}
     EOF
     ```
   - Best architecture: yes. Provenance ties every artefact to its commit and workflow without a key to manage (no separate cosign key), and the ruleset makes a release tag an admin act.
6. **Secret scanning** (only the owner can switch it on).
   - **Recommendation:** enable secret scanning and push protection. They are free on a public repository, and `make secrets` stays the CI half.

     ```sh
     gh api -X PATCH repos/thingfabric/go-fabric-server --input - <<'EOF'
     {"security_and_analysis": {"secret_scanning": {"status": "enabled"}, "secret_scanning_push_protection": {"status": "enabled"}}}
     EOF
     ```
   - Best architecture: yes. Push protection refuses a token before it is public; gitleaks only finds it after the push.
7. **Compat coverage target.**
   - **Recommendation:** HA 2026.11.0's whole path, every command and event listed above, held by `ha-commands.txt` and the job's check. Add a written list of the other 24 commands, each with the Go fixture test that covers its shape.
   - **Not all 56:** the job's purpose is the pinned client's parsing on the integration's path. The rest need devices or fixtures (ICD, OTA, Thread diagnostics) at a cost out of proportion, and the Go side already checks their shapes against the docs fixtures.
   - Best architecture: yes, the right cut. The client HA pins is tested where HA uses it, and the guard moves with HA's pin (decision 12).
8. **Record #98 as a decision** (small).
   - **Recommendation:** a decision row "no 32-bit builds; supersedes the second half of decision 24". It also fixes the reason given for `test (386)` (keeping the code 32-bit clean) for doc-45.
   - Best architecture: yes. Without the row, the record contradicts the shipped matrix.
