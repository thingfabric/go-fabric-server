# Phase 4 run 2, fix wave — implementer B

Branch `review/p4-r2`, baseline `50d2495`; B's commits `7c19702`, `8ce25e9`,
`f3c5569`, `9619223` (HEAD `9619223`). No Go changed; no push, PR or tag.

## Rows

### SR-P4-seal-201 (medium) — `8ce25e9`

`script/run.sh`: the add-on owns the rotation (decision 68). `seal.key.new`
(validated: 64 hex digits, not equal to `seal.key`) → `mv seal.key
seal.key.previous`, `mv seal.key.new seal.key` (renames in one folder,
atomic); **refused, every file unchanged, while `seal.key.previous`
exists**; every start warns (`bashio::log.warning`) while it exists, not in
the start that just rotated (the rotation's own lines say it). Modes: the
existing `chmod 600` of `seal.key` / `seal.key.previous` after the renames.
Further: a start stopped between the two renames (no `seal.key`,
`seal.key.previous` + `seal.key.new`) finishes the second rename;
`seal.key.new` without `seal.key` and without `seal.key.previous` refused;
a missing `seal.key` beside `seal.key.previous` now **refused, not drawn**
(the old step 3 "leave it out and the start draws one"; drawn would orphan
the stores already under the missing key); a drawn key goes through
`seal.key.draw` (it used `seal.key.new`, now the user's file).
The warning is generic: run.sh `exec`s the daemon and cannot read the last
start's `previous_kept` line, so it names that log key and the bridge as the
usual cause. `addon/DOCS.md` steps rewritten (put `seal.key.new`, restart,
the one retire criterion `fabricserver.seal.previous_removed`, kept case,
refusal); the option descriptions in `addon/translations/{en,de}.yaml` and
an `addon/CHANGELOG.md` Unreleased line (seal_databases had none).

Guard: `test/addon/run_test.sh` cases 18–24 and the new case 15 (+ the
warning checks in 14 and 25). Red first: against the previous `run.sh` the
new test gave **32 failures**. Bite line: case 19 `FAIL: sealnew, second
rotation: run.sh went on over a kept seal.key.previous` (V1's path) and
case 20 `FAIL: sealnewprev: run.sh went on`.

| Part reverted (mutation of run.sh) | Goes red |
| --- | --- |
| refusal while `seal.key.previous` exists | case 20 `sealnewprev: run.sh went on`, files changed (and 19) |
| the warning | case 14 `sealrotate: no warning while seal.key.previous is there`; case 19 second start |
| rename `seal.key` → `seal.key.previous` (line removed) | case 18 `sealnew: seal.key.previous does not hold key b`, previous not passed |
| rename `seal.key.new` → `seal.key` (cp instead) | case 18 `sealnew: seal.key.new is there`; 24 |
| `seal.key.new` validated | case 21 `sealnewbad: no refusal line`, `seal.key moved` |
| `seal.key.new` ≠ `seal.key` | case 22 `sealnewsame: no refusal line` |
| `seal.key.new` without `seal.key` refused | case 23 `sealnewnokey: run.sh went on` |
| interrupted rotation finished | case 24 `sealnewresume: status 1`, `not logged` |
| no draw beside `seal.key.previous` | case 15 `sealrotatedraw: no refusal line` |
| no warning in the rotating start (`rotated` flag) | case 18 `sealnew: a warning in the rotating start` |
| draw through `seal.key.draw` (→ `.new`) | ~~case 7 `sealfirst: …`~~ **does not reproduce** (re-check B11): defensive, no bite possible — a `seal.key.new` is refused before any draw (corrected by A, round 3, SR-P4-test-361) |

### SR-P4-doc-204 (low) — `7c19702`

`addon/DOCS.md:143-148`: a copy of `/data` shows none of the sealed
secrets; `api_token` and the Supervisor's `options.json` (the Bluetooth
proxies' keys) stay in clear there. Review-only (guard table).

### SR-P4-test-312 (low) — `f3c5569`

`script/check-protection.sh`: the job-key pattern admits a trailing
comment; a `name:` loses its trailing comment; any other line at a job
key's indent prints `unrecognised job line: …` and exits 2 from awk; the
awk status and the marker are checked, the script exits 2 with the line
shown. Real `ci.yml` still reads (9 checks, stub gh). Guard:
`check-protection_test.sh` case 6 (V12/D4: `newguard` named, `lint: # the
linters`, `other`; required `lint`, `other` → exit 1 naming `newguard`; all
three → `(3 jobs)`) and case 7 (`  inline: {…}`, `  "quoted":` → exit 2).
Red first: against the previous script 7 failures (V12 reproduced:
`(2 jobs)`, exit 0). Bite line: `FAIL: commented job key: status 0, want 1`.

| Part reverted | Goes red |
| --- | --- |
| comment in the key pattern | case 6 `commented job key: status 2, want 1` |
| fail-closed rule | case 7 `unrecognised job line [...]: status 0, want 2` |
| `name:` comment stripped | case 6 `commented job key, all required: status 1` |
| awk status handled (`\|\| jobs=…`) | case 7 `not shown` (silent exit) |
| marker in the final grep | ~~case 7 `status 1, want 2`~~ **does not reproduce** alone (re-check C5): the two markers were one part; A dropped the redundant `unrecognised job line` marker (round 3, SR-P4-test-361), so the `(awk failed)` marker alone bites `status 1, want 2` |

### SR-P4-cfg-205 (low) — `9619223`

`deploy/systemd/fabric-server.service`: `StateDirectory=fabric-server
fabric-server-seal` (on: an empty 0700 directory costs nothing) and
`#Environment=FABRIC_SERVER_SEAL_KEY_FILE=/var/lib/fabric-server-seal/seal.key`
**commented out**: sealing is one-way and the key must be saved by the
operator; a unit update must not seal existing stores silently. Comment
says why a `LoadCredential=` file is refused (V8's verdict).

Run on this host (systemd 259, Ubuntu):

- `systemd-analyze verify deploy/systemd/fabric-server.service` →
  `Command /usr/local/bin/fabric-server is not executable` (exit 1, no
  binary installed); with `ExecStart=/bin/true` in a copy → no output,
  `exit=0`.
- `sudo -n true` → `sudo: interactive authentication is required`: **the
  system-level start was not run** (no `DynamicUser`, `/var/lib`,
  `ProtectSystem=strict`). A leaves the `docs/operations.md` paragraph out.
- Partial evidence only (not the recipe): a user-manager transient unit
  (`systemd-run --user -p StateDirectory="fabric-server-p4r2
  fabric-server-p4r2-seal" -p StateDirectoryMode=0700 -p UMask=0077`, the
  key in the second directory, HEAD's binary): first start
  `fabricserver.seal.key_created path=…/fabric-server-p4r2-seal/seal.key`,
  then `fabricserver.listening`; `drwx------` dir, `-rw-------` key; second
  start `fabricserver.listening` without a new key. Cleaned up afterwards.

Guard: the recipe run on a systemd host as root — open. The optional
`systemd-analyze verify` in the lint job was not added (it needs an
installed binary; the `/bin/true` substitution is a test of syntax only).

## Guards (HEAD `9619223`)

- `make test-addon` — `run.sh: … (24 cases)`, exit 0
- `make test-scripts` — `check-protection.sh: … (7 cases)`, exit 0
- `make shellcheck` — `shellcheck not installed: skipped here (the lint job runs it)`
- `make ci` — not run: no Go changed by B, and A's uncommitted Go sits in
  the shared worktree; `test-addon`/`test-scripts` are its B parts
- docker / addon-image — not built (disk)

## Differences from the brief

- No warning in the start that performs the rotation (its own two info
  lines say it); every later start while `seal.key.previous` exists warns.
- A missing `seal.key` beside `seal.key.previous` is now refused instead of
  drawn (old step 3); the interrupted-rename resume and the `.draw`
  temporary name are additions the renames needed.
- `addon/translations/*.yaml` and `addon/CHANGELOG.md` changed too (they
  described the old step / lacked seal_databases).
- cfg-205: system-level run not done (no root).

## For the other implementer / the coordinator

`changelog.md` Unreleased (A's file), replace the bullet at `:45-49`
("The add-on rotates its seal key: a `seal.key.previous` …") with:

```
- The add-on rotates its seal key: put the new key as `seal.key.new`
  beside `seal.key` in the add-on config folder; the next start renames
  `seal.key` to `seal.key.previous` and `seal.key.new` to `seal.key`
  itself, reseals every store to the new key and then removes
  `seal.key.previous`. With the bridge off it keeps the file until a start
  with the bridge has moved the bridge's stores too; every start warns
  while it is there, and a new rotation is refused until then (decisions
  60 and 68, SR-P4-seal-201). A missing `seal.key` beside
  `seal.key.previous` stops the add-on instead of drawing a new key.
- The systemd unit has a second state directory, `fabric-server-seal`, for
  the seal key (`FABRIC_SERVER_SEAL_KEY_FILE=/var/lib/fabric-server-seal/seal.key`,
  commented out) (SR-P4-cfg-205).
- `check-protection.sh` reads a job key with a trailing comment and fails
  closed on a job line it cannot read (SR-P4-test-312).
```

cfg-205 docs half: **not run on a systemd host as root** → leave the
`docs/operations.md` paragraph out (decision 69).

## Questions

1. cfg-205: the owner (with root) runs the recipe once —
   `systemctl daemon-reload`, set the commented `Environment=` line,
   `systemctl start fabric-server`, expect `fabricserver.seal.key_created
   path=/var/lib/fabric-server-seal/seal.key` and a second start without it
   — before A's paragraph lands?
