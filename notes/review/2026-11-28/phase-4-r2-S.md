# Phase 4, convergence run 2 — unit S (security paths)

- **Unit:** S, IDs SR-P4-<theme>-200..239. **Model:** Opus.
- **Baseline:** `08072b3` (branch `review/p4-r2`, HEAD `c32c8d6` = notes only).
  Delta read first: `git diff fe322ae 08072b3 -- <S files>` (20 files,
  +1132/−138).
- **Files read** (lines at `08072b3`): `internal/sealfile/sealfile.go` 112
  (+ test 83); `internal/daemon/sealkey.go` 400 (+ `sealkey_test.go` 823);
  `run.go` 1162 (S parts: flags/env 1–260, Run 300–705, warnings 705–760,
  `startBridge`/`bridgeConfig` 860–975, probe, `trustStore`, BLE 975–1162);
  `guard.go` 554 (+ `guard_test.go` 594); `web.go` 246 (+ `web_test.go`
  217, `webadmin_warn_internal_test.go` 95); `http.go` 170;
  `owner_unix.go` 21, `owner_other.go` 12; `protocol/transport.go` 306,
  `serve.go` 119, `refused_other.go` 47, `refused_windows.go` 26,
  `clip.go` 30; `controllerapi/settings.go` 479 (delta + 80–260),
  `api.go` (delta), `cmd_commission.go` (delta + passcode path),
  `attestation.go` 59, `redact.go` (function map only, unchanged);
  `controllerapi/sealstart_test.go` 55; `bridgeapi/api.go` (delta);
  `script/run.sh` 216; `addon/config.yaml` 121, `DOCS.md` (delta),
  translations (delta), `Dockerfile` (env/healthcheck); `deploy/Dockerfile`
  (runtime stage), `deploy/systemd/fabric-server.service` 70;
  `.github/workflows/addon-image.yml`, `release.yml`, `ci.yml` (delta,
  permissions, triggers); `docs/operations.md` 318–400, 555–575 and its
  delta. Boundary: go-fabric-ui `v0.18.0` `fabricui/attempts.go`,
  `handler.go:359-392`, `:826-846`; go-fabric `v0.33.0`
  `node/facade.go:192-200`, `node/config.go:908`, `:943`,
  `secure/setup/setup.go:364-374`, `decode.go:95`,
  `controller/controller.go:1290-1300`.
- **Probes** (scratch worktree `~/.cache/server-p4r2/S/wt` at `08072b3`,
  removed after; probe files kept in `~/.cache/server-p4r2/S/probes/`):
  P1 `TestP4R2SCreatedKeyKept` (struck a suspicion, see Clean); P2
  `TestP4R2SDrawnPasscodeClear` (leak-203); P3 `TestP4R2SSecondRotation`
  (seal-201); P4 `TestP4R2SGlobStoragePath` (seal-200); 19 mutation runs
  against the run-1 fixes (table below).

## Key questions of the brief

- **Can a path lose or orphan a sealed file?** The run-1 check-and-keep
  (seal-190) holds through `Run` for a half that is off, a node that did
  not start, a settings file under the old key, a third key (seal-199) and
  an interrupted start (the file is removed only after every open, before
  serving; `run.go:657`). Three ways round it remain: a `--storage-path`
  with a glob metacharacter hides every store from the check (seal-200,
  measured), a second add-on rotation over a kept `seal.key.previous`
  overwrites the only key of the unrotated stores (seal-201, measured on
  the daemon side, the overwrite is the documented step), and the
  stand-alone rotation text still gives the pre-seal-190 retire criterion
  (doc-202). Toggling `seal_databases` off with sealed stores is refused by
  the mark (`run.sh:123-125`); the mark is written before the daemon
  proves anything (`:120`), which can only refuse a later off-switch, never
  lose a file.
- **Admin secret constant time?** Yes, at the boundary: SHA-256 digests,
  `subtle.ConstantTimeCompare` (`fabricui/handler.go:841-846` at
  go-fabric-ui v0.18.0); the 429 is answered before the compare
  (`attempts.go:133-158`). **Throttled per source as decision 58?** Yes:
  5 per `time.Minute` window, the right secret waits too, a table of 1024
  with a shared overflow entry (`attempts.go:17-28`, `:76-110`), source =
  `RemoteAddr` host (`:115-124`). **Refuses <16 at start?** Twice: the
  daemon's `protocol.CheckToken` (16 bytes, `transport.go:252-265`, via
  `apiToken`, `guard.go:56`, `:88`) before `checkAdminSecret`
  (`run.go:352`), and go-fabric-ui's `validAdminSecret`
  (`handler.go:373-392`, start error from `NewHandler`).

## Findings

| ID | Sev. | `file:line` at `08072b3` | Claim |
| --- | --- | --- | --- |
| SR-P4-seal-200 | low | `internal/daemon/sealkey.go:307` | `unproven` globs `filepath.Join(s.dir, "*.db")`: a `--storage-path` with `[`…`]` matches nothing, so `--seal-key-previous-remove` removes the old key while a store never opened under the new one (P4) |
| SR-P4-seal-201 | low | `addon/DOCS.md:165-184`; `script/run.sh:93-119` | A second add-on rotation while the first kept `seal.key.previous` (bridge off) renames `seal.key` over it (step 2): the bridge stores' only key is gone; nothing warns |
| SR-P4-doc-202 | low | `docs/operations.md:381-396` | The stand-alone rotation still says "once every store logged one of the two, drop `--seal-key-previous-file` and retire the old key" — the criterion seal-190 found unsafe (a half that is off logs nothing) |
| SR-P4-leak-203 | low | `internal/daemon/run.go:370`; `guard.go:296-299`; `docs/operations.md:329-330` | With `--seal-key-file`, the default node's drawn passcode is written in clear (keys not open yet) and sealed only after the node's store opened; a start that ends between leaves it in clear (P2). Comment and docs say "written sealed at once" |
| SR-P4-doc-204 | low | `addon/DOCS.md:143-145` | "A copy of `/data` alone … shows no secret": `/data/api_token` (`run.sh:33`) and the Supervisor's `/data/options.json` (the `bluetooth_proxies` keys) are in clear there |
| SR-P4-cfg-205 | low | `deploy/systemd/fabric-server.service:34`, `:38-46`; `internal/daemon/guard.go:455-469`; `sealkey.go:131` | The shipped unit has no working `--seal-key-file`: inside `StateDirectory` is refused, elsewhere the daemon cannot create it (`ProtectSystem=strict`) and a root-placed 0600 file is unreadable by the dynamic user; the unit points to "Sealing at rest", which gives no unit recipe (inferred) |
| SR-P4-leak-206 | note | `internal/daemon/run.go:712-724` | `warnPlainToken` warns for `--web-admin` beyond loopback but not for `--web-admin-source` on a non-loopback `--web`, where the pages hand the API token itself (`HostSecrets`) to the proxy over plain HTTP |

Counts: 0 high, 0 medium, 6 low, 1 note.

## Details

### SR-P4-seal-200 (low) — a glob in the storage path defeats the check-and-keep

- **Where:** `internal/daemon/sealkey.go:305-316` (`filepath.Glob(filepath.Join(s.dir, "*.db"))` at `:307`), used by `removePrevious` `:346-367`.
- **Claim:** `s.dir` is the operator's `--storage-path`, taken as part of
  the pattern. `[`, `]`, `*`, `?` and (on Unix) `\` in it are pattern
  syntax: `/srv/fabric[prod]` matches `/srv/fabricp` etc., never itself,
  so the glob returns no store, every `*.db` of a half that is off counts
  as proven, and the previous key file is removed — seal-190's
  irreversible loss for that path. The settings files are checked by
  direct path and still keep the file when sealed under the old key, so
  the hole is exactly the stores (`bridge.db`, `bridge-<key>.db`,
  `fabric-server.db` with the controller off).
- **Measured:** P4 (`go test ./internal/daemon -run
  TestP4R2SGlobStoragePath -v`, `bridge.db` present and never opened):
  `plain unproven=["bridge.db did not open in this start"] previous file
  removed=false`; `fabric[prod] unproven=[] previous file removed=true`.
- **Inferred:** rare (the add-on uses `/data`; a bracket in a stand-alone
  path is unusual), but the consequence is the one step that cannot be
  undone. A malformed pattern (`fabric[`) returns `ErrBadPattern` and
  keeps the file (safe).
- **Fix:** list the directory (`os.ReadDir(s.dir)`, entries with suffix
  `.db`) instead of globbing, or `filepath.Join(globEscape(dir), "*.db")`.
  Red test: P4's bracket case in `TestSealKeyPreviousRemove`.

### SR-P4-seal-201 (low) — a second add-on rotation over a kept previous key

- **Where:** `addon/DOCS.md:165-184` (steps 1–5, "keep a copy of both keys
  until that start has succeeded", "turn `bridge` back on once");
  `script/run.sh:93-119` (passes whatever `seal.key.previous` holds).
- **Claim:** after a rotation with `bridge` off, the daemon keeps
  `seal.key.previous` (K1) and the add-on starts and serves — "that start
  has succeeded" in the words of `:177`, so the user may drop the copy of
  K1. A later rotation following steps 1–3 renames `seal.key` (K2) to
  `seal.key.previous`, overwriting K1, the only key of `bridge.db`,
  `bridge-credentials.json` and `nodes.json`. The steps do not say to
  check for an existing `seal.key.previous` first, and neither `run.sh`
  nor the daemon can tell the overwrite happened.
- **Measured (daemon side):** P3 `TestP4R2SSecondRotation` (K1 sealed with
  controller and bridge; rotation K1→K2 with the bridge off:
  `rotation 1 kept: true`; K1 removed as step 2 would; rotation K2→K3
  with the bridge on): `the database is sealed under a key that is not
  --seal-key-file's; the key file …/k3 this start created is removed
  again: the bridge node's passcode: …/bridge-credentials.json: the file
  is sealed under another key`. The stores stay under K1 with K1 gone.
- **Inferred:** needs the `previous_kept` warning ignored and a second
  rotation; the loss is outside the software (a rename), which is why the
  fix is in the steps.
- **Fix:** `addon/DOCS.md` step 0: "If `seal.key.previous` is already
  there, the last rotation has not finished (the log's
  `fabricserver.seal.previous_kept` says why): finish it first — turn
  `bridge` on and start once — renaming over it loses the key the rest of
  the stores are under"; `:177` "until the log says
  `fabricserver.seal.previous_removed`". Optionally `run.sh` logs at Warn
  on every start while `seal.key.previous` exists. Red test: a
  `test/addon/run_test.sh` case for the warning if added; the doc has no
  mechanical guard.

### SR-P4-doc-202 (low) — the stand-alone rotation's retire criterion

- **Where:** `docs/operations.md:381-396` ("A start that ends between two
  files is safe: start again with the same flags. Once every store logged
  one of the two, drop `--seal-key-previous-file` and retire the old
  key.").
- **Claim:** seal-190's fix updated the flag table (`:72`) and the add-on
  docs, not this paragraph. A store of a half that is off logs neither
  `rotated` nor `not_rotated`; the three settings files log
  `fabricserver.seal.sealed`, not either line; so an operator who rotates
  with `--bridge` off sees every *logged* store done and retires the key
  of the bridge stores — the loss seal-190 closed for
  `--seal-key-previous-remove`. Also `not_rotated` is logged for a store
  under neither key (`sealkey.go:246-249`), so "logged one of the two" is
  not evidence of rotation.
- **Reference:** `run.go:241` (the flag's own help: "every store file
  opened in this start, every sealed settings file opens under the key"),
  `operations.md:72`.
- **Fix:** replace the sentence with the daemon's criterion: retire the
  old key only after a start logs `fabricserver.seal.previous_removed`
  (with `--seal-key-previous-remove`), or, without it, after a start with
  every half that has files in `--storage-path` and no
  `fabricserver.seal.previous_kept` reasons — better: recommend
  `--seal-key-previous-remove` and let the daemon decide.

### SR-P4-leak-203 (low) — the drawn bridge passcode is written in clear under a seal key

- **Where:** `internal/daemon/run.go:367-379` (`bridgePasscode(c,
  sealfile.Keys{})` at `:370`, before `openSealing` at `:435`), resealed at
  `:635-640` after the default node started; comment
  `internal/daemon/guard.go:296-299` ("a drawn passcode is written under
  the current key"); `docs/operations.md:329-330` ("a passcode drawn under
  a key is written sealed at once").
- **Claim:** on a first start with `--seal-key-file` (the add-on's first
  start with `seal_databases` on a fresh `/data`), the passcode is drawn
  and written in clear because the keys are opened later; it is sealed
  only once the default node's store opened. Every start that ends in
  between (the API listener, the controller, the node's start) leaves it
  in clear until a later successful start; even a successful one leaves
  the clear bytes in the freed blocks of the replaced file — for a secret
  that never had to be in clear.
- **Measured:** P2 `TestP4R2SDrawnPasscodeClear` (bridge, seal key, an API
  socket in a missing directory): `Run: listen unix …: bind: no such file
  or directory`; `bridge-credentials.json: err=<nil> sealed=false
  content="{\"passcode\":330045}"`.
- **Inferred:** `/data` is 0700 and the file 0600, so the reader is root,
  a disk image or a copy of `/data` — the readers sealing is for.
- **Fix:** when the file is missing, draw after `openSealing` (in the
  `switch` at `run.go:450-460`, with `seal.files()`), so a drawn passcode
  is written sealed at once as the docs say; `checkBridgeConfig` already
  validates with a stand-in (`run.go:1015-1024`). Red test: P2 asserting
  `sealfile.IsSealed` (or no file) after the failed start.

### SR-P4-doc-204 (low) — the add-on's "what it protects" overclaims

- **Where:** `addon/DOCS.md:143-145`.
- **Claim:** "A copy of `/data` alone — a disk image, another add-on or
  process that reads the data folder, a stray copy of the database — shows
  no secret." `/data/api_token` is in clear (`script/run.sh:33`, `:43-53`;
  the full API credential: `/ws`, `/bridge`, and with it every pairing
  code and the pages' host secrets), and `/data/options.json`, the
  Supervisor's copy of the options run.sh reads, holds the
  `bluetooth_proxies` entries with their ESPHome API keys in clear
  (decision 59 masks them in the form only). After sealing is turned on
  over an existing install, a disk image can also hold the old clear
  JSON's freed blocks (`writeFileAtomic` renames; SQLite is scrubbed by
  go-fabric, the JSON files are not).
- **Measured:** none (file reads only); the paths are cited.
- **Fix:** "shows none of the sealed secrets (Wi-Fi and Thread
  credentials, the fabric's keys, the passcodes); the API token
  (`api_token`) and the add-on's options (the Bluetooth proxies' keys)
  stay in clear in `/data`".

### SR-P4-cfg-205 (low) — the hardened systemd unit cannot seal

- **Where:** `deploy/systemd/fabric-server.service:34` ("Sealing the stores
  at rest: docs/operations.md"), `:38-46` (`DynamicUser=yes`,
  `ProtectSystem=strict`, `StateDirectory`); `internal/daemon/guard.go:455-469`
  (`checkSealKeyPlace`: a key inside `--storage-path` is refused);
  `sealkey.go:124-143` (owner-only, read by the daemon's user).
- **Claim:** the unit's only writable directory is the storage directory,
  where the key is refused; outside it the daemon cannot create the key;
  a key root places outside is 0600 root-owned, unreadable by the dynamic
  user, and a group- or world-readable one is refused. `operations.md`
  says the same for the token (`:565-569`) and that its answer is the
  state directory, which is not open to the key; "Sealing at rest" gives
  no systemd recipe (no `LoadCredential=`).
- **Measured:** none (no systemd probe in the review; read only).
- **Inferred:** `LoadCredential=seal.key:/etc/fabric-server/seal.key` with
  `Environment=FABRIC_SERVER_SEAL_KEY_FILE=%d/seal.key` should satisfy all
  three checks (outside the storage path, readable by the service user,
  not group/other-readable), but `--seal-key-previous-remove` would then
  fail to remove the read-only credential and keep warning — to be
  verified on a systemd host before it is documented. Same class as
  SR-P1-cfg-10 (the token file), not that row.
- **Fix:** a commented `LoadCredential=` pair in the unit and a systemd
  paragraph in "Sealing at rest" (rotation: a second credential, removed
  from the unit by hand once `previous_removed`/`previous_kept` says so).

### SR-P4-leak-206 (note) — the plain-transport warning misses source mode

- **Where:** `internal/daemon/run.go:712-724`; `web.go:76` (`HostSecrets`
  in every mode).
- **Claim:** decision 63's warning covers `--web-admin` beyond loopback.
  With `--web-admin-source` on a non-loopback `--web` and a token, the
  pages serve the API URL with the token and the token itself to the
  proxy's requests over plain HTTP — beyond the host when the proxy is on
  another one. No warning. The add-on's case (the hassio bridge
  `172.30.32.1`, or `0.0.0.0` answering only `172.30.32.2`) stays on the
  host.
- **Fix:** warn `fabricserver.web.plain_http` also for
  `c.WebAdminSource != "" && c.Token != ""` on a non-loopback `--web`;
  red test: a case in `TestWarnPlainToken`.

## Run-1 fixes and their red tests (mutation probes at `08072b3`)

Each mutation applied in the scratch worktree, the named tests run, then
reverted.

| Run-1 row / fix | Mutation | Red test (seen red) |
| --- | --- | --- |
| seal-190 check-and-keep | drop `s.unproven()` from `removePrevious` | `TestSealKeyPreviousRemove`, `TestRunRotationKeepsOffHalfKey` |
| seal-190 (current key alone) | `unproven` opens settings with both keys | same two |
| seal-190 (store proof) | drop `seal.storeOpened(cfg.Store.Path)` | `TestRunSealsBridgeCredentials`, `TestRunRotationKeepsOffHalfKey` |
| seal-190 (scrub owed) | drop `keep(… scrub owed)` | `TestSealKeyPreviousRemove` |
| seal-190 (registry node did not start) | drop `seal.keep("the registry node … did not start")` | **none** — redundant by design: a node that did not start has no `storeOpened`, so `unproven` keeps the file anyway; not a gap |
| seal-199 | drop `seal.checkFile(server.json)` before Reseal | `TestRunRefusesThirdKeySettings` |
| auth-191 | `plain_ws` / `plain_http` at Debug | `TestWarnPlainToken` (both) |
| test-195 | drop `checkAdminSecret` | `TestRunRefusesExposure` |
| #97 / decision 52 | drop `o.AdminSecret = c.Token` | `TestWebAdminSecret` |
| test-193 / #85 | drop `s.cfg.sealAtRest()` in `Start` | `TestStartSealsSettings` |
| test-193 / #85 | drop `reg.sealAtRest()` | `TestRunSealsBridgeCredentials` |
| decision 61 | invert the credentials reseal condition | `TestRunSealsBridgeCredentials` |
| #85 AAD | AAD without the file name | `TestSealedFile` |
| Q2 created key removed | `remove := false` | `TestSealedControllerDatabase` |
| adpt-40 / test-41 / api-47 | drop `CommissionTimeout: CommissionBackstop` from `pairOptions` | `TestCommissionOptionsReachTheBackend` |
| decision 64 (#107) | drop the `node.ValidateSetupPIN` pre-check | `TestCommissionOnNetworkPasscodeFirst` |
| sup-09 | — | CI only (on a tag); read: both steps need the tags, `addon-image.yml` checks out with `fetch-depth: 0` (`:73-76`), `release.yml` now too |
| doc-06, doc-07, cfg-08 | — | no mechanical guard (comment, comment, manifest type); read and hold |

## Clean

- `internal/sealfile/sealfile.go`: clean (AAD by base name, version
  checked, previous key reports rewrite, fails closed).
- `sealkey.go` apart from seal-200: clean. Suspected and **struck** by P1:
  that `controllerapi.New`'s success would mark the key "opened" and stop
  Q2's removal — `explain` is called only on `New`'s error
  (`run.go:521-524`); P1 measured `… this start created is removed again`.
- `guard.go`: clean (token rules, `checkWebAdmin`, `checkAdminSecret`
  ordering after the token's length check, `sharedSource`, storage
  directory, atomic writes) apart from the comment of leak-203.
- `web.go`: clean (`AdminSecret` only in token mode with a token; `Admin`
  nil there, as go-fabric-ui's `validAdminSecret` demands; source gate
  before the handler).
- `http.go`, `controllerui.go`, `owner_*.go`, `protocol/transport.go`,
  `refused_*.go`, `clip.go`: unchanged since run 1, clean.
- `protocol/serve.go` (auth side: none; the budget is B's): read, no
  finding — one frame always admitted, bytes held until the handler
  returns, the slot and bytes given back in one defer.
- `controllerapi/settings.go`, `api.go` (sealing at `New`/`Start`),
  `cmd_commission.go` (passcode before the search; `ValidateSetupPIN` and
  `PairDiscovered`'s `setup.IsValidPasscode` are the same rule at v0.33.0,
  `secure/setup/decode.go:95`, so `invalidPasscode` is unreachable until
  the lift removes it — C's file), `cmd_acl.go`, `attestation.go`,
  `redact.go`: clean.
- `bridgeapi/api.go`: delta is a comment and the per-connection semaphore
  moved into `protocol.Conn.Serve`; clean.
- `script/run.sh`: clean apart from what seal-201 asks of it (the key is
  never overwritten, a missing key with the mark and no previous key
  refuses, the same key twice refuses, mode 0600 forced).
- `addon/config.yaml`, translations, `Dockerfile`: clean.
- Workflows (security half): permissions least-privilege per job, every
  `uses:` pinned by SHA, no `pull_request_target`, the `:latest` steps use
  `$GITHUB_REF_NAME` through the environment, not template expansion.

## Not settled

1. **seal-201's rating:** low because the loss needs an ignored
   `previous_kept` and a second rotation; the verifier may weigh the
   ambiguous "that start has succeeded" (`addon/DOCS.md:177`) higher.
2. **cfg-205's recipe** (`LoadCredential=` + `%d`) is inferred; it needs
   a systemd host to confirm before any doc names it.
3. **`--bridge-passcode` with a sealed `bridge-credentials.json` left from
   before:** the file is never resealed (`credsSealed` is false when the
   flag is given, `guard.go:338-344`), so a rotation keeps the previous
   key until the operator deletes the stale file; safe (kept, with the
   reason logged), documented only implicitly by the reason text. Not
   filed.
