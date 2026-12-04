# Phase 4, run-1 fix wave — implementer B (tooling, workflows, add-on, compat)

Branch `review/p4`, base `cb2ecb1`. Brief `notes/briefs/2026-12-04-p4-r1-fix.md` § B.
Only B's paths staged; A's work in progress was left untouched in the tree.

## Per row

| Row | Commit | Guard | Bite line |
| --- | --- | --- | --- |
| SR-P4-test-112 | `a9fd426` | `script/check-protection_test.sh` (`make test-scripts`, in `make ci` and the lint job): fixture `ci.yml` with a named job, a named matrix job, a nameless job (V13's `newguard:`) and a nameless matrix job, a stub `gh` | Against the previous script: `5 failure(s)`, `every ci.yml job is a required check of main (3 jobs)` with `newguard` not required (V13). Now: a nameless job reports by its key, a nameless matrix job as `key (os)` |
| SR-P4-test-117 | `1ab8456` (+ floors `2598c6f`) | `TestCheck`: a package with statements and no floor fails (`has no floor`) | Against the previous `check` (overlay): `FAIL` (package `c` without a floor passed). `cmd/fabric-server` gets floor `0` (main only; the build job runs the binary) |
| SR-P4-cite-114 | `f41e348` | `TestResolveAtModulePin`: with the pin at v0.33.0, an unversioned citation of a file new at that pin is refused as `without a version`; `modulePins()` equals go.mod's `require` lines | D's P4 re-run at `cb2ecb1`: `cluster/spec/specjson/specjson.go is no file of a pinned source the table or the pins know`. Now `newPinned()` reads go-fabric's and go-fabric-ui's versions from `go list -m`; the constant is gone |
| SR-P4-sup-09 | `1ce4c4e` | Workflow step `Tag latest only from the highest release tag` in `addon-image.yml` **and** `release.yml` | CI-only; the step's shell run against this clone's tags (`v0.10.0` highest, `v0.9.3` would not move `:latest`). Pre-release tags never become latest |
| SR-P4-cfg-08 | `dece00c` | none (manifest type) | `bluetooth_proxies: - password?`. Supervisor `2026.12.0` (`8ee64eb99ba0`), `supervisor/apps/options.py`: `password` validates as `str` (`:171-174`), the UI schema gives `format: password` (`:388-390`), a list item takes the same type (`:251-266`) and `!secret` (`:140-151`). Saved string entries stay valid; `run.sh` unchanged; `test/addon/run_test.sh` keeps "key not in the log" |
| SR-P4-cfg-116 | `eaf15de` | none (docs) | `addon/DOCS.md`: the line at stop is s6-overlay's `CMDSIG` under BusyBox `kill`, harmless, `fabricserver.teardown.done` follows |
| SR-P4-test-46 | `9ffa9eb` | the two compat assertions | Label: set `compat-label`, reset with `None`, expect `HomeAssistant` (a reset that does nothing now fails); ping: `any(pinged.values())` (a map of `False` now fails). `COMPAT_BRIDGE=1 test/compat/run.sh`: `13 passed`. Not mutation-tested against a broken server (would need A's paths) |
| #84 (decisions 51, 57) | `69acb1a` | `test/addon/run_test.sh` cases 6–13 (sealing off; first start draws `/config/seal.key` 64 hex 0600, passes `FABRIC_SERVER_SEAL_KEY_FILE`, key not logged; kept, mode reset to 0600; sealed + key missing refused, no key drawn; sealed + option off refused; malformed key refused, not replaced; no draw refused, no key, no mark; no config folder refused) | Against the previous `run.sh` (anchors skipped): `run.sh: 20 failure(s)`. Now `13 cases` green, shellcheck v0.11.0 clean |

## Guards (HEAD `2598c6f`)

- `make shellcheck` (v0.11.0, pinned, checksum verified): exit 0, `shellcheck: clean`
- `make test-addon`: exit 0, `13 cases`
- `make test-scripts`: exit 0, `5 cases`
- `make action-pins`: exit 0
- `go vet ./script/... && go test ./script/... && golangci-lint run ./script/...`: exit 0, `0 issues`
- `go run ./script/citecheck`: exit 0, `566 citations read`
- `COMPAT_BRIDGE=1 test/compat/run.sh` (venv-server-compat): exit 0, `13 passed` (at `9ffa9eb` plus A's uncommitted tree)
- `make ci`: exit 0 (at `2598c6f` with A's uncommitted tree; an earlier run at `a9fd426` was red only in A's in-flight packages bridgeapi, controllerapi, internal/daemon)

## Differences from the brief

- **sup-09 also in `release.yml`.** The daemon image's `:latest` had the same defect class (a patch tag of an older line moves it back); same step, checkout with `fetch-depth: 0` for the tags.
- **#84: a mark file `/data/sealed`.** `run.sh` cannot read SQLite; the mark (written on every sealed start, in `/data`, so it travels with the stores in a backup) is how it knows the stores are sealed. With the mark: option off → refused; key missing → refused (no new key drawn over sealed stores). `run.sh` draws the key itself (as the API token) so it exists before the daemon starts; a malformed key file is refused, never replaced; a loose mode (key copied back via Samba) is reset to 0600, since the daemon refuses it.
- **#84: no rotation option** in the add-on (the brief names none); rotation stays the standalone daemon's (`--seal-key-previous-file`, A's `--seal-rotate`).
- **cfg-08: the whole entry is masked** (host and key), not the key alone: a separate `{host, key}` list would break saved options (the Supervisor refuses a string where a dict is expected, and has no option migration).
- **`addon/DOCS.md`'s sealing section names `server.json` and `nodes.json` as sealed** ("the settings and node registry files"), which is A's #85; true once A's commit lands.
- Floors raised (`2598c6f`): citecheck 62 → 69, coverfloor 65 → 66 (the new tests).

## For the other implementer / the coordinator

Changelog `Unreleased` lines for A (`changelog.md`):

- Added: add-on option `seal_databases` (off by default) seals the stores at rest with a key the first sealed start creates in `app_configs/<slug>/seal.key`; the key is kept in the add-on's backup. One-way: with sealed stores the add-on refuses to start with the option off or the key missing (#84).
- Changed: the add-on's `bluetooth_proxies` entries are masked in the configuration form (they carry the ESPHome API key).
- Fixed: the `:latest` image tags (add-on and daemon) move only on the highest release tag; rebuilding or patching an older release no longer moves them back.
- (Tooling, if A lists it: `coverfloor` fails a package without a floor; `check-protection.sh` sees jobs without `name:`; citecheck reads the go-fabric pins from `go list -m`.)

`docs/operations.md` (A): the `--seal-key-file` row says "Standalone daemon only, no add-on option" — now the add-on has `seal_databases` (passes `--seal-key-file /config/seal.key` via `FABRIC_SERVER_SEAL_KEY_FILE`).

`docs/addon.md` (no owner in the brief): its stop section could carry the cfg-116 line too; `addon/DOCS.md` has it.

**Upstream note for s6-overlay (draft, cfg-116):**

> Title: `CMDSIG` prints `sh: invalid number '--'` under BusyBox ash
>
> With `S6_CMD_RECEIVE_SIGNALS=1`, stage0 installs `etc/s6-linux-init/skel/CMDSIG` as s6-svscan's handler for TERM (and QUIT, INT, USR1, USR2, PWR, WINCH). It runs `kill -s "${0##*/SIG}" -- "$pid"` under `/bin/sh`. On an image whose `/bin/sh` is BusyBox (1.37.0, e.g. Home Assistant's base images), the `kill` builtin does not accept `--`: it prints `sh: invalid number '--'` and exits 1, though the signal is delivered to the pid. Seen with s6-overlay 3.2.3.2 on every `docker stop`. Suggestion: drop the `--` (the pid is a positive number, so there is no option ambiguity), or run `kill` as `/bin/kill` where available.

## Questions

1. **cfg-08 with the pwned check:** a `password` entry's SHA-1 goes into the Supervisor's pwned check (`options.py:172-173`), which, when the Supervisor's pwned check is on (`api/apps.py:424-433`), queries Have I Been Pwned by hash prefix for each entry (host,key). Harmless for a random key, but the entry is now sent (as a prefix) where it was not before. Acceptable?
2. **#84 rotation:** should the add-on offer a key rotation (e.g. a `seal.key.previous` dropped beside the key is passed as `--seal-key-previous-file`), or stay without one?

## Round 2 (decisions 59, 60, 61; commit `a6fe04e`)

| Item | Commit | Guard | Bite line |
| --- | --- | --- | --- |
| Decision 60: rotation through `seal.key.previous` | `244310e` | `test/addon/run_test.sh` cases 14–17 + a check on case 8: previous passed as `FABRIC_SERVER_SEAL_KEY_PREVIOUS_FILE` (from `internal/daemon/run.go`'s `env()`: `seal-key-previous-file`), mode set to 0600, neither key replaced nor logged; `seal.key` moved away → a new key drawn and both passed; same key in both refused; malformed previous refused, nothing drawn; no previous → none passed | Against the previous `run.sh`: `10 failure(s)`. Now `17 cases` |
| Decision 59: the pwned-check line | `244310e` | none (docs) | `addon/DOCS.md`, `bluetooth_proxies`: with the Supervisor's pwned-secrets check on, a 5-hex-digit SHA-1 prefix of each entry goes to Have I Been Pwned (k-anonymity) |
| Decision 61 (docs only, B's side) | `244310e` | none | `addon/DOCS.md`'s sealing section names the bridge credentials file among the sealed files (A seals it) |

`addon/DOCS.md`: the rotation steps (stop; rename `seal.key` to `seal.key.previous`; put a new key or let the start draw one; start; then save the new key and remove `seal.key.previous`; keep both until that start succeeded). Translations (en, de) name `seal.key.previous`.

### Guards (HEAD `244310e`)

- `make test-addon`: exit 0, `17 cases`
- `make shellcheck` (v0.11.0): exit 0, `shellcheck: clean`
- `make ci`: exit 0 (at `244310e`, with A's tree as it stood)

### Differences from the brief (round 2)

- **The previous file is not removed after the rotation yet.** `run.sh` `exec`s the daemon (it must: s6 delivers the stop signal to the daemon as the CMD, decision 46), so it never sees the rotation finish. A removal at the *next* start would be blind as well (`run.sh` cannot tell whether the last start finished the rotation). Until the daemon does it, the file stays. Passing it again is harmless, because the daemon leaves a store that is already under the new key as it is (`fabricserver.seal.not_rotated`). DOCS.md step 5 tells the user to remove it. Once A's flag exists, `run.sh` gets one line and DOCS.md step 5 changes to "the add-on removes `seal.key.previous` itself".
- With `seal.key.previous` present, a missing `seal.key` is drawn instead of refused, because the previous key opens the stores. Without it, a missing key over sealed stores is still refused.

### For implementer A (round 2): the daemon removes the previous key file

Proposed shape, so the standalone daemon never deletes a user's file unless asked:

- A flag `--seal-key-previous-remove` (bool, default false; env `FABRIC_SERVER_SEAL_KEY_PREVIOUS_REMOVE`), which needs `--seal-key-previous-file`.
- Once every store of this start has opened under `--seal-key-file` with no reseal error, the daemon removes the `--seal-key-previous-file` file and logs `fabricserver.seal.previous_removed` (Info, with the path). The stores are the controller's database, each device node's store, `server.json`, `nodes.json` and `bridge-credentials.json`. A store that logged `fabricserver.seal.rotated` at Warn (an error) or failed to open keeps the file, and the daemon logs `fabricserver.seal.previous_kept` with the reason.
- The removal happens after the opens and before serving. A crash before that point leaves the file, and the next start finishes the rotation.
- A test: a rotation with the flag removes the file; with a failing reseal seam the file is kept; without the flag the file is never removed.
- Then B adds to `script/run.sh`, inside the `if [ -e "${seal_prev}" ]` block after the `FABRIC_SERVER_SEAL_KEY_PREVIOUS_FILE` export: `export FABRIC_SERVER_SEAL_KEY_PREVIOUS_REMOVE=true`. It also adds a run_test assertion and changes DOCS.md step 5.

Changelog line for A (Unreleased, Added): "The add-on rotates its seal key: a `seal.key.previous` beside `seal.key` in the add-on config folder is the old key, and the next start reseals every store to the new one (decision 60)."
