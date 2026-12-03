# Phase 3, unit D: docs and supply

- **Unit:** D (docs and supply), reviewer on Opus; IDs `SR-P3-*-40..79`.
- **Baseline:** origin/main `9098388` (#99); read on `review/p3` (`652bfd5`, which adds only notes).
- **Scratch tree:** `~/.cache/server-p3/d/tree` (detached at `652bfd5`), built binary `~/.cache/server-p3/d/fs`. No red test files were written; the evidence is commands and their output.
- **Read:** `README.md`, `CONCEPT.md` (§B layout, C.1), `docs/operations.md` (all of it), `docs/addon.md`, `docs/home-assistant.md`, `docs/compat.md`, slices of `docs/protocol.md` (the limits) and `docs/by_design.md` (its flags), `addon/DOCS.md`, `addon/config.yaml`, `addon/translations/*.yaml`, `addon/CHANGELOG.md` (Unreleased), `changelog.md` (Unreleased, lines 7–389), `CLAUDE.md`, `internal/daemon/run.go:150-470` (flags, env, start order), `internal/daemon/guard.go` (`apiToken`, `checkWebAdmin`), `script/run.sh`, `deploy/Dockerfile`, `deploy/systemd/fabric-server.service`, `addon/Dockerfile`, `Makefile`, every `.github/workflows/*.yml`, `.github/dependabot.yml`, `THIRD-PARTY-NOTICES.md`, `licenses/`, `repository.yaml`, `examples/bridge-python/`, `test/compat/run.sh` (token part), the registers of phases 0–2 and `decisions.md`.
- **Run:** `go mod tidy -diff` (empty, exit 0), `go mod verify` (all modules verified), `govulncheck ./...` v1.10.0 (no vulnerabilities), `go-licenses report ./...` v1.6.0, `go version -m` on the built binary, `fabric-server --help` (45 flags) against the docs' flag set, two env probes (`SR-P3-cfg-54`), GitHub read-only: branch protection, `actions/permissions`, `actions/permissions/workflow`, repository settings, rulesets, the Dependabot pull requests, `gh run list --workflow ci.yml --branch main -L 15` and the failed jobs of two red runs, the source of `dependabot/fetch-metadata` at the pinned `25dd0e3` (v3.1.0), the s6-overlay README; `docker buildx imagetools inspect` of the pinned amd64 add-on base (config only, no pull).
- **Branch protection (decision 21, no row):** required contexts are `build`, `lint`, `test (ubuntu-latest)`, `test (windows-latest)`, `codeql (go)`, `security (vuln + licenses + secrets)`, `compat-python`; `test (386)` is still not required (owed by the owner). No required reviews, `enforce_admins` off, `strict` on, conversation resolution on.

## Findings

| ID | Sev. | `file:line` at `9098388` | Claim |
| --- | --- | --- | --- |
| SR-P3-cfg-40 | medium | `addon/config.yaml:44-50`, `script/run.sh:7-8`, `addon/Dockerfile:37-47` | The add-on's `timeout: 60` does not give the daemon its teardown: s6-overlay's `/init` is PID 1 and kills the CMD 3 s after its TERM |
| SR-P3-sup-41 | medium | `.github/workflows/ci.yml:125-147`; branch protection of `main` | `coverage` and `fuzz-smoke` are not required checks; with auto-merge on every pull request they gate nothing, and two red runs merged to main |
| SR-P3-sup-42 | medium | `.github/workflows/release.yml:14-16,31,40,77-90`; `ci.yml`, `nightly.yml:32-33`, `addon-image.yml:58`; `.github/dependabot.yml:24-25` | Actions pinned by moving tag, among them the docker actions of the release job that holds `contents: write` and `packages: write`; `dependabot.yml` says they are pinned by SHA |
| SR-P3-sup-43 | medium | `Makefile:20`, `deploy/Dockerfile:36`, `addon/Dockerfile:38`, `THIRD-PARTY-NOTICES.md:4-8,92-100`, `Makefile:115` | Archives and images ship no third-party licence text; three linked modules are not named; the licence guard passes an unknown licence |
| SR-P3-doc-44 | low | `docs/operations.md:40`, `internal/daemon/run.go:215` | `--bridge-extensions` lists 3 IDs "at go-fabric v0.15.2"; the binary knows 7, and its help lists the retired one as known |
| SR-P3-doc-45 | low | `changelog.md:30-32`, `changelog.md:274-276` | The Unreleased section says the release ships, and keeps, `linux/arm/v7`; `changelog.md:59-61` and #98 say no 32-bit build ships |
| SR-P3-doc-46 | low | `README.md:14`, `README.md:48-49` | The quickstart installs `@latest` (v0.10.0) with `--token-file`, which v0.10.0 does not know (exit 2); the status line names v0.10.0 on go-fabric v0.26.0 over docs of the unreleased 0.11.0 |
| SR-P3-doc-47 | low | `docs/addon.md:59-60`, `docs/addon.md:26-36` | `docs/addon.md` says the pages will show the token "once go-fabric-ui can (#100)", which they do since #91; its options table lacks `keep_onboarding_codes` |
| SR-P3-doc-48 | low | `docs/home-assistant.md:53-55` | "the CI job `compat-python` runs them" — four of the listed commands are not in the compat test (unit T) |
| SR-P3-sup-49 | low | `.github/dependabot.yml:21-22`, `.github/workflows/dependabot-auto-merge.yml:19-20` | Auto-merge takes every non-major update, so a go-fabric or go-fabric-ui 0.x "minor" (breaking for 0.x, a lift of its own here) merges unreviewed on green CI |
| SR-P3-sup-50 | low | `.github/workflows/addon-image.yml:19-24,65-92,124-126` | `workflow_dispatch` with a `tag` input from any ref overwrites a released add-on image (the tag the Supervisor pulls) with that ref's build; the input is interpolated into `run:` |
| SR-P3-sup-51 | low | `deploy/Dockerfile:16,35`, `addon/Dockerfile:20,42`, `.github/dependabot.yml` | The stand-alone image's bases and both builders are pinned by tag, not digest, and no Dependabot `docker` entry tracks them; `BUILD_VERSION` defaults to `0.3.0` |
| SR-P3-sup-52 | note | `.github/workflows/release.yml:9-12,57-69,90-102`; rulesets | No signature or provenance attestation on the archives, `SHA256SUMS` or images; any `v*` tag on any commit releases, without CI on it and without tag protection |
| SR-P3-sup-53 | note | repository settings (`security_and_analysis`) | Secret scanning and push protection are disabled on a public repository |
| SR-P3-cfg-54 | note | `internal/daemon/run.go:239-270` (`ParseFlags`), `docs/operations.md:14-15` | `FABRIC_SERVER_VERSION` and `FABRIC_SERVER_HEALTH_CHECK` are read like configuration: the first stops the start (`parse error`) or makes the daemon print its version and exit 0, the second turns the daemon into a probe |
| SR-P3-cfg-55 | note | `addon/config.yaml:61-63`, `addon/DOCS.md:33-39` | The map type `app_config` needs Supervisor 2026.06.0 (phase-0 carried item); no current doc says so |
| SR-P3-doc-56 | note | `repository.yaml:6` | The add-on repository's maintainer address is not the one the owner's rule names for all generated files |
| SR-P3-doc-57 | note | `CONCEPT.md:47-49` | "the two … share only the store file and the logger": the controller has `fabric-server.db`, the bridge node `bridge.db` |

Counts: 0 high, 4 medium, 8 low, 6 note (18 rows).

## Details

### SR-P3-cfg-40 (medium): the add-on's stop timeout does not reach the daemon

- **Claim.** `addon/config.yaml:44-50`: "The daemon shuts the API halves down within 5 s each, at once, then stops the camera, the controller and the device nodes within a 30 s budget …: 60 leaves room for both, where 10 killed the teardown midway." `script/run.sh:7-8`: the daemon "becomes PID 1 and receives the signals". `changelog.md:233-236` and `docs/operations.md:496-497` repeat it.
- **Reference.** The add-on image runs the Home Assistant base's s6-overlay: `init: false` (`addon/config.yaml:26`) keeps the base's entrypoint, and `addon/Dockerfile:47` sets only `CMD ["/run.sh"]`. s6-overlay README (v3, `just-containers/s6-overlay`, read with `gh api …/readme`): "`S6_CMD_RECEIVE_SIGNALS` (default = 0) … when you perform for instance a `docker stop`, a TERM signal will be sent to the container's pid 1, which will trigger the full container shutdown sequence — but if a CMD is present, it will be among the last processes to be killed" and "`S6_KILL_GRACETIME` (default = 3000): How long … s6 should wait, at the end of the shutdown procedure when all the processes have received a TERM signal, for them to die before sending a KILL signal".
- **Measured.** `docker buildx imagetools inspect ghcr.io/home-assistant/amd64-base:latest@sha256:d4d8bc2b… --format '{{json .Image.Config}}'`: `"Entrypoint": ["/init"]`, Env `S6_BEHAVIOUR_IF_STAGE2_FAILS=2`, `S6_CMD_WAIT_FOR_SERVICES_MAXTIME=0`, `S6_CMD_WAIT_FOR_SERVICES=1`, `S6_SERVICES_READYTIME=50` — no `S6_KILL_GRACETIME`, no `S6_CMD_RECEIVE_SIGNALS`. `addon/Dockerfile` sets neither.
- **Inferred.** On a Supervisor stop the daemon (the CMD, not PID 1) gets TERM in stage 3 and KILL about 3 s later, whatever `timeout:` says: the API halves' 5 s shutdown and the 30 s teardown budget are cut, which is the failure the `timeout: 60` change was meant to end (a commissioning's fail-safe not expired, nodes not stopped). The `timeout` only bounds how long Docker waits for `/init`. Not run live (decision 13).
- **Fix.** `ENV S6_CMD_RECEIVE_SIGNALS=1` in `addon/Dockerfile` (TERM goes to the daemon; the container's shutdown starts when it exits), and `S6_KILL_GRACETIME` above the teardown as a backstop; correct the `run.sh:7-8` comment; an owner live check of a stop in the log (`fabricserver.teardown…` lines) before the release.

### SR-P3-sup-41 (medium): coverage and fuzz-smoke do not gate

- **Claim.** The registers promise standing guards in CI: the coverage floors (SR-P0-test-02), `make fuzz-smoke` for every target (decision 14), `test (386)` (decision 21). The owner rule enables auto-merge on every pull request.
- **Reference.** `gh api repos/thingfabric/go-fabric-server/branches/main/protection`: required contexts `build, lint, test (ubuntu-latest), test (windows-latest), codeql (go), security (…), compat-python` — no `coverage`, no `fuzz-smoke`, no `test (386)`.
- **Measured.** `gh run list --workflow ci.yml --branch main -L 15`: run 47092117685 on `1f499e2` (#91, the lift) `failure`, failed job `test (386)`; run 45193223468 on `74b0f25` (S14) `failure`, failed job `coverage`. Both commits are on main: a red guard did not stop the merge.
- **Inferred.** Under auto-merge a pull request merges as soon as the required checks pass, also while `coverage` or `fuzz-smoke` is still running or already red; the floors and the fuzz targets are advisory.
- **Fix.** Add `coverage` and `fuzz-smoke` (and the owed `test (386)`) to the required contexts; the coordinator gives the owner the `gh api -X PATCH …/required_status_checks` call.

### SR-P3-sup-42 (medium): actions on moving tags, one with write tokens

- **Claim.** `.github/dependabot.yml:24-25`: "GitHub Actions (pinned by commit SHA; Dependabot bumps the SHA and keeps the `# vX` version comment in sync)."
- **Reference / measured.** `grep -rn "uses:" .github/workflows | grep -v "@[0-9a-f]\{40\}"`: 26 references by tag — `actions/checkout@v7` and `actions/setup-go@v7.1.0` in every job of `ci.yml`, `nightly.yml:32-33`, `release.yml:31,40,77`, `addon-image.yml:58`; `actions/setup-python@v7.1.0` (`ci.yml:184`); and in `release.yml:78-90` `docker/setup-qemu-action@v4`, `docker/setup-buildx-action@v4`, `docker/login-action@v4`, `docker/build-push-action@v7`. `release.yml:14-16` grants `contents: write` and `packages: write` to both jobs at workflow level. `addon-image.yml` pins the same docker actions by SHA (`:95-108`), `codeql.yml` and `dependabot-auto-merge.yml` by SHA. `gh api …/actions/permissions`: `"allowed_actions":"all","sha_pinning_required":false`.
- **Inferred.** A moved tag of one of these actions runs with the release job's token: it can push any image under `ghcr.io/thingfabric/go-fabric-server` and write the repository's contents and releases. The `ci.yml` jobs hold a read token but share the Go build cache (`cache: true`) the release job reads.
- **Fix.** Pin every action by SHA with its `# vX` comment (Dependabot keeps them); per-job permissions in `release.yml` (`create_release`: `contents: write`; `image`: `contents: read`, `packages: write`); then `sha_pinning_required: true` in the repository's Actions settings (owner).

### SR-P3-sup-43 (medium): licence texts are not shipped, three modules unnamed

- **Claim.** `THIRD-PARTY-NOTICES.md:4-8`: "every further dependency is a decision recorded here"; `:92-100` names the indirect modules. `CLAUDE.md` ("every further one is a decision recorded in `THIRD-PARTY-NOTICES.md`").
- **Measured.** `go version -m ~/.cache/server-p3/d/fs` links 16 third-party modules; `github.com/google/uuid` (BSD-3-Clause), `github.com/dustin/go-humanize` (MIT) and `github.com/remyoudompheng/bigfft` (BSD-3-Clause) are named nowhere in the file (`go-licenses report ./...` gives each licence). `licenses/` holds 5 texts (coder/websocket, flynn/noise, godbus/dbus, x/crypto, modernc sqlite) for 16 modules. `Makefile:20` `RELEASE_PAYLOAD := README.md LICENSE changelog.md THIRD-PARTY-NOTICES.md deploy/systemd/fabric-server.service` — no `licenses/`; `deploy/Dockerfile:36` and `addon/Dockerfile:38` copy the binary alone. `go-licenses report` gives `modernc.org/mathutil,…,Unknown`, and `Makefile:115` disallows `forbidden,restricted,reciprocal` only, so `make licenses` passes any module whose licence the classifier does not know.
- **Inferred.** MIT and BSD require their copyright notice with a binary redistribution; the release archives, the container image and the add-on image carry none of the 16 third-party texts (go-fabric's and go-fabric-ui's own notices stay in their repositories). A new dependency with an unrecognised licence passes CI.
- **Fix.** Ship every third-party licence (`go-licenses save ./... --save_path` or a script over `go list -m`) as `licenses/` in `RELEASE_PAYLOAD` and in both images (`/usr/share/doc/fabric-server/`); name the three modules; add `unknown` to the disallowed types with `--ignore modernc.org/mathutil` and the reason.

### SR-P3-doc-44 (low): the extension list is stale

- **Claim.** `docs/operations.md:40`: "`BD-Thread-NetComm-ThreadVariant`, `BD-chip-Thermostat-Events`, `BD-chip-TimeSynchronization-Features` at go-fabric v0.15.2".
- **Measured.** `fabric-server --help` at `9098388` (go-fabric v0.32.0): "known: BD-Thread-NetComm-ThreadVariant, BD-chip-ClosureControl-RulesInServer, BD-chip-GeneralCommissioning-TermsAndConditions, BD-chip-Thermostat-Events, BD-chip-Thermostat-Schedules, BD-chip-TimeSynchronization-Features, BD-chip-Valve-RulesInServer" (`run.go:215`, `surface.go:79-83` `node.AheadRows`). The list names the retired `BD-chip-Thermostat-Schedules` as known with no mark.
- **Inferred.** An operator reading the docs does not know four selectable IDs; one reading the help picks the retired one and gets only a warning.
- **Fix.** The docs list the IDs at the current pin (or point at `--help`); the help marks retired IDs (`surface.ExtensionRetired`) or leaves them out.

### SR-P3-doc-45 (low): the Unreleased section contradicts itself on 32 bit

- **Claim.** `changelog.md:30-32`: "CI job `test (386)` … (the release ships linux/arm/v7)"; `:274-276`: "the stand-alone `linux/arm/v7` archives and container image stay".
- **Reference.** `changelog.md:59-61`: "No 32-bit builds any more: the release archives, the image and the Home Assistant add-on are built for linux/amd64 and linux/arm64"; `Makefile:15-18` `RELEASE_TARGETS ?= linux/amd64 linux/arm64`; `release.yml:94` `platforms: linux/amd64,linux/arm64` (#98, `e87b534`).
- **Fix.** Drop the parenthesis at `:31` (the job keeps the code 32-bit clean, as `ci.yml:110-113` says) and the second half of `:274-276`. (`decisions.md` row 24 still says the archives stay; #98 has no decision row — a notes matter for the coordinator.)

### SR-P3-doc-46 (low): README quickstart and status

- **Claim.** `README.md:48-49`: `go install thingfabric.dev/go-fabric-server/cmd/fabric-server@latest` then `fabric-server … --token-file ./data-token`; `README.md:14`: "Status: v0.10.0 (go-fabric v0.26.0, go-fabric-ui v0.14.1)".
- **Measured.** `@latest` resolves to the newest tag, `v0.10.0` (`gh api …/tags`); `git show v0.10.0:internal/daemon/run.go | grep -c '"token-file"'` → `0`: the flag is unknown there, so the quickstart ends with `flag provided but not defined: -token-file` (exit 2). main is on go-fabric v0.32.0 and go-fabric-ui v0.17.0 (`go.mod`).
- **Fix.** Until 0.11.0 is tagged, `@main` or a note that the token flags come with 0.11.0; the release commit updates the status line (a `make version-check`-style grep could hold it to `internal/version`).

### SR-P3-doc-47 (low): `docs/addon.md` behind the add-on

- **Claim.** `docs/addon.md:59-60`: "the pages will show it once go-fabric-ui can (thingfabric/go-fabric-ui#100)"; the options table `:26-36` lists eight options.
- **Reference.** #91 adopted `Options.HostSecrets` (decision 25); `docs/operations.md:432-438` and `addon/DOCS.md:12-14,30-32` say the status page shows the URL and the token. `addon/config.yaml:74,86` has the ninth option `keep_onboarding_codes`, which `addon/DOCS.md:68-74` documents.
- **Fix.** Say the pages show it (admin by `--web-admin-source`) and keep the config-folder copy; add the `keep_onboarding_codes` row.

### SR-P3-doc-48 (low): the compat job does not run every listed command (unit T)

- **Claim.** `docs/home-assistant.md:53-55`: "Every one of these is answered …; the CI job `compat-python` runs them with the pinned client".
- **Measured.** `grep -o` over `test/compat/test_python_client.py`: no `commission_with_code`, no `set_thread_operational_dataset`/`set_thread_dataset`, no `remove_matter_fabric`, no `node_diagnostics`; `docs/compat.md:18-31` lists what it runs, without them.
- **Fix.** "runs most of them (`compat.md` lists which)", or add the four to the test where a fixture allows.

### SR-P3-sup-49 (low): auto-merge of 0.x family "minor" updates

- **Reference.** `dependabot.yml:21-22` groups `minor` and `patch` of every gomod dependency; `dependabot-auto-merge.yml:19-20` enables auto-merge for any update type other than `version-update:semver-major`. The direct gomod dependencies are go-fabric, its three nested modules and go-fabric-ui, all 0.x, plus coder/websocket.
- **Inferred.** A go-fabric `v0.32.0 → v0.33.0` is "minor" to Dependabot and auto-merges on green CI, while this repository treats a go-fabric lift as its own reviewed pull request with a changelog entry, a `make generate` run and the deprecated-identifier migration (decisions 7, 25). The generator's staleness test and CI catch a schema or API break, not a behaviour change. No gomod pull request from Dependabot exists yet (`gh pr list --author app/dependabot`: five, all `github-actions`).
- **Fix.** `ignore` (or a separate group without auto-merge) for `thingfabric.dev/*`; or auto-merge only `version-update:semver-patch` for gomod.

### SR-P3-sup-50 (low): manual add-on image dispatch

- **Reference.** `addon-image.yml:19-24` `workflow_dispatch` with input `tag`; `:65` `INPUT_TAG="${{ github.event.inputs.tag }}"` inside `run:`; `:86-92` checks the tag against `addon/config.yaml` and `internal/version` only; `:124-126` pushes `:latest` and `:<version>`.
- **Inferred.** A dispatch from a feature branch whose files carry the released version passes the check and replaces `…-addon-{arch}:<version>`, the tag every installed add-on pulls, with that branch's build; a dispatch without a tag pushes `:latest` from any ref. The interpolated input is an expression injection (writers only).
- **Fix.** Pass the input through `env:`; require `git rev-parse "refs/tags/v$VERSION^{commit}"` to equal `HEAD`, or drop the input and build only on tag pushes.

### SR-P3-sup-51 (low): unpinned stand-alone bases, stale label default

- **Reference.** `deploy/Dockerfile:16` `golang:1.27.4-alpine`, `:35` `gcr.io/distroless/static-debian12:nonroot`, `addon/Dockerfile:20` `golang:1.27.4-alpine` — tags, not digests; `.github/dependabot.yml` has no `docker` ecosystem (the add-on's `ARG` base cannot be tracked, SR-P0-sup-02, but these can). `addon/Dockerfile:42` `ARG BUILD_VERSION=0.3.0`; `Makefile:129` (`make addon-image`) passes `VERSION`, not `BUILD_VERSION`.
- **Inferred.** The released stand-alone image is not reproducible from its commit and takes whatever `:nonroot` points at; a distroless fix arrives only by chance. A local add-on image is labelled `io.hass.version=0.3.0`.
- **Fix.** Digest pins with a `docker` Dependabot entry for `/deploy`; `BUILD_VERSION` from `$(VERSION)` in `make addon-image` (or no default).

### SR-P3-sup-52 (note): release integrity

- **Reference.** `release.yml:9-12` runs on any `v*` tag; it checks the tag against `internal/version` (`:44-47`) but not that the commit is on main or passed CI; `gh api …/rulesets` → `[]` (no tag protection). `SHA256SUMS` is attached unsigned next to the archives (`:65-67`); no `actions/attest-build-provenance`, no image signature; `addon-image.yml` publishes on the same tag independently of the release job.
- **Fix.** Build provenance attestations for archives and images (`attest-build-provenance`, `id-token: write`, `attestations: write` on that job only); a tag ruleset for `v*`; a release step that refuses a commit not reachable from `origin/main`.

### SR-P3-sup-53 (note): secret scanning off

- **Measured.** `gh api repos/thingfabric/go-fabric-server -q .security_and_analysis`: `secret_scanning`, `secret_scanning_push_protection` `disabled`; `dependabot_security_updates` enabled.
- **Inferred.** `make secrets` (gitleaks) scans on CI after the push; push protection would refuse a token before it is public. Free for public repositories.
- **Fix.** Enable both (owner setting).

### SR-P3-cfg-54 (note): `--version` and `--health-check` from the environment

- **Claim.** `docs/operations.md:14-15`: "Every flag has an environment variable `FABRIC_SERVER_<FLAG>`".
- **Measured.** `FABRIC_SERVER_VERSION=0.11.0 fs --listen 127.0.0.1:0` → `fabric-server: FABRIC_SERVER_VERSION: parse error` (exit 2); `FABRIC_SERVER_HEALTH_CHECK=http://127.0.0.1:1/health fs --listen 127.0.0.1:0` → probes and exits 1 instead of running. With `FABRIC_SERVER_VERSION=true` the daemon prints its version and exits 0, which `Restart=on-failure` does not restart.
- **Fix.** Skip `version` and `health-check` in the environment loop of `ParseFlags` (they are actions, not configuration); the docs say which flags have no variable.

### SR-P3-cfg-55 (note): the Supervisor minimum for `app_config`

- **Reference.** `notes/review/2026-11-28/phase-0-register.md:90` (carried): "The add-on's map type `app_config` needs Supervisor 2026.06.0 or later." `addon/DOCS.md:33-39` and `docs/addon.md:17-19` speak of the 2026.07 rename only; `addon/config.yaml` has no minimum.
- **Inferred.** On an older Supervisor the manifest does not validate and the update is not offered; the user is not told why.
- **Fix.** One line in `addon/DOCS.md` and `addon/CHANGELOG.md`: needs Supervisor 2026.06.0 or later.

### SR-P3-doc-56 (note): maintainer address

- **Reference.** `repository.yaml:6` names an owner address other than the one the owner's standing rule requires "wherever a SukramJ contact address is needed … do not use any other address of the owner in commits, tags or generated files".
- **Fix.** `maintainer: SukramJ <me@sukramj.dev>`.

### SR-P3-doc-57 (note): CONCEPT on shared state

- **Claim.** `CONCEPT.md:47-49`: the two halves "share only the store file and the logger".
- **Reference.** `internal/daemon/run.go:453` `filepath.Join(c.StoragePath, "fabric-server.db")` for the controller; the bridge node's `bridge.db` (`docs/operations.md:248`): they share the storage directory and the logger, not a file.
- **Fix.** "share only the storage directory and the logger".

## Held

`go mod tidy -diff` empty and `go mod verify` clean; govulncheck v1.10.0 finds nothing; go-licenses finds no forbidden, restricted or reciprocal licence; the six direct modules and their licences as stated; all 45 flags of `--help` are in `docs/operations.md`'s table and every flag the docs name exists (`--ble-proxy` in `by_design.md` is matterjs-server's); the table's defaults match the code (listen, max-connections 32, storage, vendor ids, discriminator 3840, label, 5 s result timeout, node limit 8, diagnostics 256, spec levels and profiles); refusals checked in code: `--token`/`--token-file` together, white-space token, negative `--max-connections` and capacity, `--web-admin` rules and `--web-admin`+`--web-admin-source`; the protocol limits spot-checked (1 MiB high water, 16 MiB reply cap and read limit, 5-minute watchdog, 30 s ping, 3 s discover window, 8192 devices, 32 levels); the `/metrics` names; the `/health` probe with the token file in the image and the compat run; the Dependabot auto-merge is safe against the `pull_request_target` confused-deputy case (no checkout; `fetch-metadata` v3.1.0 at `25dd0e3` refuses a pull request whose author or first commit is not `dependabot[bot]` or whose commit is unverified, `src/dependabot/verified_commits.ts`); `ci.yml`, `nightly.yml`, `codeql.yml` permissions minimal, default workflow token read-only, Actions cannot approve pull requests; the tag checks of `release.yml` and `addon-image.yml` and `make version-check`; the compat requirements installed `--require-hashes`; the add-on bases pinned by digest; the stand-alone image as `nonroot` with a health check; the systemd unit's hardening (Go raises `RLIMIT_NOFILE` through `prlimit64`, not in `@resources`); the generate guard covers all four generated files through `internal/gen`'s test; `addon/translations` keys match `config.yaml`; the Unreleased Security section's upgrade notes and `addon/DOCS.md`'s update path; the add-on's `run.sh` token handling. Historical records (`docs/reports/`, dated notes, released changelog sections) mention `linux/arm/v7` and older pins as of their day — not findings.

## Not settled

- Whether the Home Assistant base image's s6-overlay is v3 with the README's defaults was inferred from the base's `/init` entrypoint and env; a live stop on the add-on (decision 13, owner) settles SR-P3-cfg-40.
- `.github/dependabot.yml:11-12,32-33` use `reviewers`, which GitHub announced it would replace by CODEOWNERS for Dependabot; whether the key still assigns anyone was not checked (no CODEOWNERS file exists).
- Whether go-fabric-ui's embedded bundle serves its own third-party notices from the binary (it would cover the npm part of SR-P3-sup-43) was not read (boundary, decision 14).
- `docs/protocol.md:678-682` states a go-fabric v0.15.3 behaviour of `recordWithheld`; whether it still holds at v0.32.0 is unit C's.
