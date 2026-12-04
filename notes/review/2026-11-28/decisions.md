# Owner decisions, whole-codebase review

Each put as a wizard step with the recommendation first; the owner's choice
is the row. IDs are `SR-…` (`README.md`, "Finding IDs"). Decisions of
go-fabric-ui's review are cited as "ui decision n"
(`go-fabric-ui/notes/review/2026-11-17/decisions.md`), go-ha2fabric's as
"bridge decision n" (`go-ha2fabric/notes/review/2026-11-23/decisions.md`).

## 2026-11-17, for the three repositories (restated)

| # | Subject | Decision |
| --- | --- | --- |
| 1 | Scope | go-fabric-ui, go-fabric-server and go-ha2fabric, one after the other; the Loom repositories are excluded (ui decision 1). On 2026-11-23 the owner put go-ha2fabric before go-fabric-server; on 2026-11-28 the review of the five sukramj.dev libraries before this one (decision 15) |
| 2 | Cut | **Adapted, five phases**: 0 basis, 1 package pass, 2 flows and adversarial, 3 architecture, tests, docs and supply chain, 4 convergence; no matter.js parity phase (ui decision 2) |
| 3 | Baseline | origin/main **at the start of phase 0**, after the pin lift of decision 7; what lands later is delta (ui decision 3, amended by decision 7) |
| 4 | Models | Opus by default; Fable for the security paths, the verification of high and medium, every reference citation and planning; Sonnet or a script for inventories (ui decision 4). **Owner rule of 2026-11-24: every Fable role runs on Opus until the owner lifts it** |
| 5 | Process | Workflow per phase, one bundled fix pull request per phase, squash, auto-merge on green CI; open security items held back until their fix merges (ui decision 5) |
| 6 | Agent caps and sessions | **At most five agents per phase for review and verification, at most two for implementation; one fresh session per phase** (ui decision 6) |

## 2026-11-28, the plan wizard

Put as two wizards of four questions and one on the order, the
recommendation first. The owner took every recommendation except
decision 7, where the owner chose a third way.

| # | Subject | Decision |
| --- | --- | --- |
| 7 | go-fabric pin | **Lift to go-fabric `v0.29.0` before the review** in its own pull request (closes #87: `BD-chip-Thermostat-Schedules` retired); go-fabric-ui stays `v0.16.0` (it requires `v0.28.0`, minimal version selection builds it on `v0.29.0`), the nested `ble/bluez`, `ble/esphome`, `wifi/wpasupplicant` stay `v0.27.0`. **go-fabric `v0.30.0` (or later) is lifted at the end**, in phase 4's fix wave, as the convergence run's delta |
| 8 | Trust | **Host processes untrusted** (as bridge decisions 11 and 19): Home Assistant core is trusted as the `/ws` client, the data of Matter devices is not; every other process on the host — other add-ons on the host network, local users — and the LAN are untrusted. The tokenless loopback API (`/ws`, `/bridge`; the add-on's `127.0.0.1:<port>` under `host_network`) is a threat-model item of phase 0 with a rating, not a given |
| 9 | Phase 1 cut (about 16 000 hand-written production lines) | **One phase, four units and a verifier**: S the security paths, C `controllerapi` (the rest), B `bridgeapi`, `client`, `protocol` (the rest), D `internal/daemon` (the rest), `internal/gen`, `protocol/schema` (`lookup.go`, `model.go`); all on Opus (decision 4); inventory by script; one branch, one pull request |
| 10 | Releases during the review | **No tag in the review** (as bridge decisions 8 and 71): each phase's pull request merges into main; the fixes land in the unreleased `0.11.0` with their `changelog.md` lines; a tag only on the owner's release go |
| 11 | Open issues #75, #84, #85 | **Rated, not folded**: phase 0's threat model rates #84 (the add-on's sealing) and #85 (`server.json`, `nodes.json` in clear); phase 2's life-cycle unit reads the rest of #75 (load-failed nodes on `/ws`) and gives it a disposition; implementing them stays outside the fix waves unless a finding forces it |
| 12 | The `/ws` wire contract | **The pins stay**: matterjs-server at `0bd06f22` (1.5.6-alpha.0-20261031-362f4cc, `docs/protocol.md`), `matter-python-client==1.5.5` (Home Assistant core `2026.11.0`, `docs/compat.md`); every citation is read at its pin; no re-pin (no parity phase, decision 2); a newer upstream wire change becomes an issue |
| 13 | Live systems | **Fixtures only**: no access to the production Home Assistant or the running add-on during the review; evidence from tests, `test/compat` (the python client) and fixtures; a live check stays the owner's release gate |
| 14 | Standing rules (as bridge decisions 9 and 10) | **Fuzz targets standing**: every target written in phase 0 joins `make fuzz-smoke`; a hit becomes a finding with its seed as the regression. **Generated code**: `protocol/schema/tables_gen.go`, `schema.json`, `declaration.schema.json` and `bridgeapi/clusters_gen.go` are read through `internal/gen` and a `make generate` diff guard, not line by line. **go-fabric and go-fabric-ui boundary only**: the review reads how this repository calls them; a defect inside them becomes an issue there |
| 15 | Order | **The library review first** (libs decision 5, 2026-11-28): this session lifts the pin (decision 7) and writes this plan; phase 0 starts in a fresh session only after the five libraries' reviews; the baseline is pinned then (decision 3) |

## 2026-12-02, the phase-0 wizard

Two wizards after the phase-0 verifier, the recommendation first; the
owner took every recommendation.

| # | Subject | Decision |
| --- | --- | --- |
| 16 | The API credential (SR-P0-auth-30, -auth-31) | **The add-on generates a token** once under `/data`; `DOCS.md` gives the integration URL `ws://localhost:5580/ws?token=<t>`; the admin pages show it; `/bridge` sits behind the same token. Stand-alone, `--bridge` on a TCP listener without a token is refused. A breaking change for existing add-on installs: the integration URL is updated once |
| 17 | DNS rebinding (SR-P0-web-40) | **A Host allowlist** on TCP listeners without a token: loopback IP literals, `localhost`, `*.localhost`, plus a flag for more names; every route; `docs/operations.md` corrected. No blanket Origin refusal |
| 18 | `--web-admin` beyond loopback (SR-P0-auth-32) | **Refused at start** with a non-loopback `--web` unless `--web-admin-source` or an explicit override flag is set; the docs say the pages are plain HTTP and not covered by `--token` |
| 19 | The bridge passcode (SR-P0-cfg-45, -cfg-46; reopens B27 of 2026-11-13) | **A random passcode drawn once** (`node.NewCommissioningCredentials`) and kept beside the store, as registry nodes get; `--bridge-passcode` stays as an override; the admin pages show the codes; the add-on needs no option. An uncommissioned bridge gets new codes once |
| 20 | Scope of the phase-0 fix wave | **Every low and note** with a fix goes into this wave; #84 and #85 (SR-P0-seal-55, -seal-56) stay rated only (decision 11) |
| 21 | 32-bit (SR-P0-sup-01) | **A `GOARCH=386` build and test job** in `ci.yml`, made a required check; the coordinator gives the owner the exact `gh api` call for the branch-protection change |

## 2026-12-02/03, during the phase-0 fix wave

| # | Subject | Decision |
| --- | --- | --- |
| 22 | Where an add-on user reads the token (decision 16) | **A go-fabric-ui issue** for admin-only host secrets on the pages; meanwhile the add-on also writes the token into its `addon_config` folder (`/config/api_token`, seen as `addon_configs/<slug>/api_token` in File editor or Samba), and `DOCS.md` says where. Not in the log |
| 23 | Stand-alone breaks of the wave | **Kept**: `--bridge` on a tokenless TCP listener is refused (the image's `FABRIC_SERVER_BRIDGE=true` on `127.0.0.1:5580` included), and a start without `--listen` and without `$XDG_RUNTIME_DIR` is refused; both with upgrade notes in the unreleased `0.11.0` |
| 24 | armv7 (SR-P0-sup-02: no Home Assistant armv7 base after 2025.11.1) | **The add-on drops armv7** (manifest arch list and the add-on image matrix); the `linux/arm/v7` release archives and the container image stay, guarded by the 32-bit job (decision 21) |

## 2026-12-03, the phase-1 wizards

Put after the phase-1 verifier and the lift, the recommendation first; the
owner took every recommendation.

| # | Subject | Decision |
| --- | --- | --- |
| 25 | go-fabric `v0.32.0` and go-fabric-ui `v0.17.0`, released 2026-12-03 | **Lifted now, in their own pull request** (#91) before the phase-1 fix wave, nested modules `v0.30.0`; it adopts `Options.HostSecrets` (go-fabric-ui #100, ending decision 22's interim; the `api_token` copy stays) and `Options.ReplaceOwnWindow` (#99). Decision 7's lift in phase 4 stays for whatever is newer then |
| 26 | `--web-admin` on a loopback `--web` (SR-P1-auth-11) | **Refused at start** without `--web-admin-source` or an explicit override flag, as decision 18 beyond loopback; a go-fabric-ui issue for an admin credential of the pages. One secret, one rule on every surface (decisions 8, 16) |
| 27 | `spec.Nullable` without a JSON form (SR-P1-brdg-81, medium) | **Fixed in go-fabric**: an issue for a JSON codec of generated values driven by the snapshot's nullable and optional flags (absent ≠ null); here a `docs/protocol.md` line meanwhile; the row stays upstream until the lift that carries it. No reflection workaround here (boundary rule) |
| 28 | OTA (SR-P1-adpt-110) | **Its own bundle after the review** (consent and image storage design; go-fabric's facade is complete); the fix wave corrects only the stale refusal text and `docs/protocol.md:17-20` |
| 29 | Scope of the phase-1 fix wave | **Every confirmed row with a fix**, lows and notes included (as decision 20); facade gaps (SR-P1-wire-01 search-only limit, SR-P1-adpt-115 development trust store) become go-fabric issues |
| 30 | `/bridge` `pairing_codes` while a window the pages opened runs (lift question, #91) | **The open window's codes**: `pairing_codes` and the `commissioning_window` event report the codes of the window that is open (with its generation), the configured ones when none is; one truth on every surface |

## 2026-12-03, the phase-2 wizards

Put after the phase-2 verifier, the recommendation first; the owner took
every recommendation.

| # | Subject | Decision |
| --- | --- | --- |
| 31 | A loopback admin or proxy source (SR-P2-auth-01, -auth-02) | **Refused at start**: a loopback, unspecified or host-local `--web-admin-source` unless `--web-admin-unauthenticated` (widened to this mode) accepts it; such a `--web-proxy-source` with no override; the refusal text of `guard.go` corrected. One rule with decisions 16, 18 and 26; the pages' own admin credential stays go-fabric-ui #102 |
| 32 | Quadratic memory in the `/bridge` duplicate-key check (SR-P2-bound-43) | **A linear key check** (the path built only on a duplicate) **and a nesting cap** of about 32 levels on declarations and patches |
| 33 | Replies that bypass the outbox cap (SR-P2-bound-83, medium on `/bridge`) | **A cap on replies in flight in the shared `protocol.Conn`** for both halves (overflow closes the connection); a `docs/protocol.md` difference line for `/ws` (matterjs-server sends without one) |
| 34 | #75's rest (SR-P2-err-80) | **Folded into the phase-2 fix wave** (reopens decision 11 for this row): `remove_node` forgets a node that failed to load (`Registry.Forget`), a deliberate difference from matterjs-server (`ControllerCommandHandler.ts:2308-2311`) in `docs/protocol.md`; #75 closed by the pull request |
| 35 | Declarations forget nothing after a restart; reservations persist (SR-P2-brdg-40, -bound-41) | **A go-fabric issue** for listing and forgetting a node's stored endpoint reservations (facade gap); a `docs/protocol.md` line meanwhile; no second key list here (the node's store is the one truth) |
| 36 | A fresh window keeps the stale discriminator in discovery (SR-P2-adpt-82, the lift's Q1) | **A go-fabric issue** (renew a cached device on a changed discriminator or TXT record), a server follow-up issue, a workaround line in `docs/operations.md`; no workaround in code (boundary rule) |
| 37 | Scope of the phase-2 fix wave | **Every confirmed row with a fix**, lows and notes included (as decisions 20 and 29); upstream rows become issues |

## 2026-12-03, the phase-3 wizards

Put after the phase-3 verifier (`phase-3-verify.md`), the recommendation
first; the owner took every recommendation.

| # | Subject | Decision |
| --- | --- | --- |
| 38 | Scope of the phase-3 fix wave | **Every confirmed row with a fix**, lows and notes included (as decisions 20, 29, 37), the verifier's new rows 140–142, and **one standing guard per defect class** (the verifier's guard table); owner-only repository settings as a separate list |
| 39 | The add-on's stop (SR-P3-cfg-40) | **`S6_CMD_RECEIVE_SIGNALS=1`** in the add-on image so TERM reaches the daemon at once, **`S6_KILL_GRACETIME=45000`** as the backstop under `timeout: 60`; `init: false` stays; the `run.sh` and manifest comments corrected; a CI job stops the built image and asserts the teardown's end line. The owner's live stop stays the release gate (decision 13) |
| 40 | Compat coverage (SR-P3-test-02) | **Home Assistant 2026.11.0's whole path**: every command and event core sends or awaits through python client `1.5.5`, held by `test/compat/ha-commands.txt` and a check in the job; the other `/ws` commands listed with the Go fixture test that covers their shape |
| 41 | Actions and Dependabot (SR-P3-sup-42, -sup-49) | **Every action pinned by commit SHA** (Dependabot moves them), a lint check refusing a tag-pinned `uses:`, and `thingfabric.dev/*` taken out of Dependabot's auto-merge (a 0.x minor is a breaking family lift with its own reviewed pull request); `sha_pinning_required` set on the repository |
| 42 | Provenance and release tags (SR-P3-sup-52) | **`actions/attest-build-provenance`** for the archives, `SHA256SUMS` and both images; `release.yml` refuses a tag whose commit is not on `main`; a tag ruleset for `v*` (create, update, delete by admins only) |
| 43 | Owner-only settings (SR-P3-sup-41, -sup-42, -sup-53; decision 21) | **The session sets them with `gh api` after the fix pull request merges**, reading the current state first: required checks extended by `test (386)`, `coverage`, `fuzz-smoke`; `sha_pinning_required`; secret scanning with push protection; the `v*` tag ruleset |
| 44 | 32-bit after #98 (SR-P3-doc-45) | **#98 recorded as a decision**: the 32-bit release archives and image (`linux/386`, `linux/arm/v7`) are no longer built; this supersedes the second half of decision 24. The `GOARCH=386` build and test job of decision 21 stays. `changelog.md` Unreleased corrected |
| 45 | The protection check's token (SR-P3-sup-41) | **The owner provides `PROTECTION_READ_TOKEN`** (a fine-grained token on this repository, Administration: read) for the nightly `protection` job; without the secret the job skips with a warning instead of failing |
| 46 | s6's kill grace in the add-on (corrects decision 39, measured in CI on #102) | **`S6_KILL_GRACETIME` stays at s6's 3 s default**: with `S6_CMD_RECEIVE_SIGNALS=1`, s6 starts its final stage only after the daemon exited (teardown done ~1 s after TERM) and then waits the whole grace, so 45 s made every add-on stop last ~46 s; the CI stop step refuses the variable and wants a stop under 15 s |

## 2026-12-03, the go-fabric v0.33.0 lift

| # | Subject | Decision |
| --- | --- | --- |
| 47 | A cap on keys `remove` holds (SR-P2-bound-41, left open by decision 35) | **Every `declare` forgets the retained keys its document does not name** (option D of four: no cap, a hard cap on `remove`, a cap with eviction, a sweep on every declaration): one rule for a run and a restart, no new knob or error; a number `remove` kept lasts until the next `declare`, which gives it back when it names the key |
| 48 | `bridgeapi` imports `cluster/spec` for `specjson`'s fields (the lift's facade gap) | **An interim `internal/arch` exception** naming thingfabric/go-fabric#674 (a field lookup by id for `specjson`) |
| 49 | A bound on a commissioning the device can stretch (the lift's Fable read of #104: with the whole-commissioning deadline gone, only the device's `MaxCumulativeFailsafeSeconds` bounds it) | **A generous backstop of 15 minutes** for `commission_with_code` (`controllerapi.CommissionBackstop`, go-fabric `PairOptions.CommissionTimeout`), which matterjs-server does not set; `commission_on_network` follows with thingfabric/go-fabric#675 |

## 2026-12-04, the phase-4 wizard on the open issues

The owner asked that phase 4 also close the open issues (reopens decision
11 for #84 and #85); the recommendation first, the owner took it for #84
and #85 and chose the second option for #97.

| # | Subject | Decision |
| --- | --- | --- |
| 50 | `server.json` and `nodes.json` in clear (#85, SR-P0-seal-55) | **Sealed with the `--seal-key-file` key** as the databases are: rotated by `--seal-rotate`, clear files migrated at start; without a key nothing changes. One key for everything at rest |
| 51 | The add-on's sealing (#84, SR-P0-seal-56) | **An add-on option `seal_databases` (off by default)**: the key generated under `/data` and excluded from the add-on's backup (`backup_exclude`, the Supervisor facts re-read at their pin first); `addon/DOCS.md` says plainly that a restore without the separately saved key loses the fabric |
| 52 | The pages' admin credential in token mode (#97, SR-P1-auth-11, decision 26) | **go-fabric-ui #102 implemented now** in its own bundle (brief `go-fabric-ui/notes/briefs/2026-12-04-admin-secret-102.md`, release `v0.18.0`); the phase-4 fix wave lifts it, passes the API token as the pages' admin secret and drops the need for `--web-admin-unauthenticated` on loopback |

## 2026-12-04, the phase-4 run-1 wizards

Put after the run-1 verifier (`phase-4-r1-verify.md`), the recommendation
first; the owner took every recommendation except decision 57.

| # | Subject | Decision |
| --- | --- | --- |
| 53 | Scope of the run-1 fix wave | **Every confirmed row with a fix**, lows and notes included (as decisions 20, 29, 37, 38), the verifier's guard table, and decisions 50–52; upstream rows become issues; then convergence run 2 |
| 54 | Request bytes held in flight (SR-P4-bound-83) | **A byte budget per connection** (about 32 MiB, one frame always admitted) in the read loop both halves share: a call holds its bytes until its handler returns, over budget the reader stops reading (no close); with decision 33's reply cap a connection holds at most budget + reply cap; a `docs/protocol.md` difference line for `/ws`, the `DefaultMaxConnections` comment corrected |
| 55 | The topology gate (SR-P4-conc-42, cause of SR-P3-conc-144; SR-P4-adpt-43) | **A go-fabric issue** for a facade call that builds the snapshot, moves the gate and tells the observers under `emitMu` (adpt-43 with it); a server follow-up issue (V10 the red test); no workaround here (boundary rule). The row stays upstream |
| 56 | `commission_on_network`'s bound (SR-P4-adpt-40; amends decision 49) | **Through `Controller.PairDiscovered`** with `PairOptions.CommissionTimeout`; the backstop moves into `pairOptions()` (also the pages', SR-P4-api-47); the passcode checked up front with `InvalidArguments`, `ErrConfiguration` mapped; go-fabric#675 closed with a comment (the facade exists) |
| 57 | Where the add-on's seal key lives (corrects decision 51 after the Supervisor read: every restore runs `rm -rf` on `/data` and the config folder before copying the backup in, `apps/app.py:2018-2035` at supervisor `2026.12.0`) | **`addon_configs/<slug>/seal.key`, kept in the backup** (owner's choice; the recommendation was to exclude it with `backup_exclude: seal.key`). On record: a backup then carries the key beside the sealed databases, so sealing protects the files on the running host but not a leaked backup; in exchange a restore cannot lose the fabric. `addon/DOCS.md` says both |

## 2026-12-04, the phase-4 fix-wave wizards

Questions the run-1 fix wave and go-fabric-ui #102 raised; the
recommendation first, the owner took every one.

| # | Subject | Decision |
| --- | --- | --- |
| 58 | go-fabric-ui #102's open points (decision 52) | **The admin secret also opens `HostSecrets` and the onboarding codes**; a secret under 16 bytes is a start error; **wrong secrets throttled per source** (5 per minute, 429 with `Retry-After`, the right secret waits too, a bounded table); behind a proxy every request shares the proxy's address — accepted and documented (`docs/embedding.md`), no forwarded-address trust. go-fabric-ui #103, `v0.18.0` |
| 59 | The ESPHome keys as `password?` (SR-P4-cfg-08) | **Kept**: the form masks them; with the Supervisor's pwned check on, a 5-hex SHA-1 prefix of each entry leaves (k-anonymity of a random key: nothing usable); a line in `addon/DOCS.md` |
| 60 | Key rotation in the add-on (#84) | **`seal.key.previous`** beside the key: `run.sh` passes it as `--seal-key-previous-file`, the daemon reseals, the file is removed after a successful rotation; `addon/DOCS.md` gives the steps |
| 61 | `bridge-credentials.json` (the first node's drawn passcode) | **Sealed with the same key** as `server.json` and `nodes.json` (extends decision 50) |
| 62 | `commission_on_network`'s passcode check before the search (decision 56) | **A go-fabric issue** for a facade passcode check (go-fabric#679) and a server follow-up (#107); until then the refusal after the search, stated in `docs/protocol.md` |
| 63 | A non-loopback `--web` with the API token as the pages' admin secret (#97, the fix wave's round 2) | **No extra acceptance: the same rule as `/ws`** (decisions 8, 16): the token already crosses a non-loopback TCP listener over plain `ws://`; a stricter rule for the pages would not protect it. The docs advise a TLS proxy for both, and the start warns |
| 64 | `commission_on_network`'s passcode check (amends decision 62; the fix wave's round 3 found the facade check `node.ValidateSetupPIN`, `node/facade.go:192-200` at v0.33.0) | **Checked before the search** through `node.ValidateSetupPIN` (`InvalidArguments`), as a pairing code is with `controller.ParsePairingCode`; the server's follow-up #107 is done by this wave; **go-fabric#679 re-scoped to a typed `controller.ErrInvalidPasscode`** (wrapping `ErrConfiguration`) so a refusal after the search is recognised without the server's heuristic |
| 65 | Test tokens gitleaks found in the fix wave's local commit `7f1a291` | **The unpushed history rewritten** (the tokens low-entropy in that commit), no `.gitleaksignore` |

## 2026-12-04, the phase-4 run-2 wizard

Questions the run-2 verifier raised (`held/phase-4-r2-verify.md`: 0 high,
1 medium SR-P4-seal-201, 11 low, 6 note); the recommendation first, the
owner took every one.

| # | Subject | Decision |
| --- | --- | --- |
| 66 | Scope of run 2's fix wave and what follows | **Every confirmed row** (as decision 53) plus the guards the verifier names, **a go-fabric issue for SR-P4-bound-341** (quadratic declaration cost in `Aggregator.Batch`) and a server follow-up; afterwards **a focused re-check** (one verifier: the fix diff whole, the new guards bite, V1–V3 and V6 re-run, the rotation paths end to end) **instead of a full run 3** |
| 67 | SR-P4-conc-280/281 (a parked reader starves `result` and reads no pong) | **In `protocol.Conn.Serve`: a bounded, size-keyed small-frame lane past the byte budget and the slots, and the keepalive suspended while the reader is parked**; `protocol` stays free of command names; decision 54's "no close" holds |
| 68 | SR-P4-seal-201 (the add-on's second rotation renames over the only key of a disabled half) | **The add-on owns the rotation**: the user places `seal.key.new`; `run.sh` renames `seal.key` → `seal.key.previous` and `seal.key.new` → `seal.key` itself and **refuses while `seal.key.previous` exists**; every start warns while it does (amends decision 60's steps) |
| 69 | SR-P4-cfg-205 (the hardened systemd unit has no working seal key) | **A second `StateDirectory`** for the key plus a paragraph in `docs/operations.md`, verified on a systemd host before it is stated; native `$CREDENTIALS_DIRECTORY` support (`LoadCredentialEncrypted=`, TPM) later as a concept of its own |

## 2026-12-04, the phase-4 run-2 fix-wave wizard

| # | Subject | Decision |
| --- | --- | --- |
| 70 | SR-P4-leak-206's warning in the add-on (every start logged `fabricserver.web.plain_http`: the pages on the hassio gateway or `0.0.0.0`, the Ingress proxy `172.30.32.2` the only admitted source) | **In source mode (`--web-admin-source`) one Info line naming the source instead of the warning**: the operator named the only peer the token goes to; the warning stays for a non-loopback `--web` without a source. One rule graded by mode, no add-on case in the daemon, no standing warning operators learn to ignore |
| 71 | SR-P4-cfg-205's docs paragraph (decision 69: verified on a systemd host first) | **The owner runs the recipe as root** (a test copy of the unit under `fabric-server-p4r2*` names, volatile in `/run`, cleaned up afterwards); the paragraph lands in this wave with the measured lines |
| 72 | SR-P4-seal-365's fix (round 3's `c8ab800` removed at start every `bridge-<key>.db` `nodes.json` does not name; a missing `nodes.json` is an empty registry, `registry.go:121`, so every bridge store would go — irreversible, the class of seal-190) | **Tombstones in `nodes.json`**: a Delete or a rolled-back Create records the key as being removed in `nodes.json` before it removes the store; a start finishes only removals so recorded. A store file no entry and no tombstone names is never removed: the `previous_kept` warning names it. Removal only on the registry's own durably recorded intent |
