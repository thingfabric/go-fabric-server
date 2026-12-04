# Phase 4, run 1: pre-merge read of the fix wave

Diff `fe322ae..7799770` (review/p4's `31683e0` is notes only: decision 63,
used as the rule for the pages beyond loopback). A scratch tree
at `7799770`. The scratch tree was reset after
every probe. Nothing in it is committed.

**Counts: 1 blocker, 4 should-fix, 5 nit.**

## Findings

### SR-P4-seal-190 (blocker): `--seal-key-previous-remove` removes the old key while a half that is off still has stores under it

- **Where:** `internal/daemon/run.go:647` (`seal.removePrevious()`), `internal/daemon/sealkey.go:261-277`; the add-on sets the flag on every rotation (`script/run.sh`, `FABRIC_SERVER_SEAL_KEY_PREVIOUS_REMOVE=true`).
- **Claim:** `removePrevious` asks only whether this start's stores were resealed cleanly. It does not check that every sealed file in the storage directory was opened. When `--bridge` is off, nobody reads or reseals `bridge-credentials.json`, `nodes.json` or the device nodes' stores. When `--controller` is off, the same goes for `fabric-server.db` and `server.json`. The same happens to `bridge-credentials.json` when `--bridge-passcode` is set (`passcodeKept` is false). These files stay under the previous key, and the daemon then deletes that key. Decision 60 says "removed after a successful rotation". This removal is irreversible key loss. In the add-on, `bridge` is an option and off by default, so a user who once ran the bridge, turned it off and then rotated loses the bridge node.
- **Evidence (probe in the scratch tree, removed after the run):** start 1 with `Bridge: true` and `SealKeyFile=seal.key`. Start 2 with `Bridge: false`, `SealKeyFile=next.key`, `SealKeyPreviousFile=seal.key` and `SealKeyPreviousRemove`: `seal.key` is removed. Start 3 with `Bridge: true` and `next.key` fails: `the database is sealed under another key than --seal-key-file's (…/next.key): the bridge node's passcode: …/bridge-credentials.json: the file is sealed under another key`. The node's store is under the old key too.
- **Fix:** before removing, check the storage directory and not only what this start opened. Any sealed settings file (`server.json`, `nodes.json`, `bridge-credentials.json`) that does not open under the current key keeps the file (`sealfile.Open` with `Keys{Current}` only, cheap). So does a `fabric-server.db` or node store this start did not open. The simplest rule is to keep the file whenever a half is off or `--bridge-passcode` is set, and to log the reason. A better rule is to reseal the settings files present whatever the halves are. Add a Run-level test with the shape of the probe: rotate with the bridge off and expect `previous_kept`. Add one line to `addon/DOCS.md` and `docs/operations.md`.

### SR-P4-auth-191 (should-fix): decision 63's "the start warns" is not implemented

- **Where:** `internal/daemon/run.go:703` (`warnWebAdmin`), `internal/daemon/guard.go:190`.
- **Claim:** decision 63 accepts a non-loopback `--web` with the API token as admin secret on two conditions: "the docs advise a TLS proxy for both, and the start warns". The docs do advise it (`docs/operations.md`, token-mode bullet). The start does not warn. With `--web-admin` and a token, `warnWebAdmin` logs only `admin_unauthenticated_unused`, and only when that flag is given. Nothing warns when `--web` is beyond loopback and the token crosses plain HTTP. `/ws` has no such warning either: no `Warn` in `run.go` / `guard.go` names a plain non-loopback listener.
- **Fix:** add a `fabricserver.web.plain_http` Warn (and the same for a non-loopback `/ws` TCP listener with a token, if decision 63's "both" means it) when `--web` is not loopback and `--web-admin` uses the token. Pin it in `TestWarnWebAdmin`.

### SR-P4-adpt-192 (should-fix): `ErrConfiguration` → `InvalidArguments` / `invalid-payload` is wider than "the passcode"

- **Where:** `controllerapi/errors.go:74`.
- **Claim:** the mapping is meant for `PairDiscovered`'s invalid passcode. At go-fabric v0.33.0, `controller.ErrConfiguration` also wraps:
  - the closed controller (`errClosed`, `controller/controller.go:86`), which a request can hit during Shutdown;
  - "the discovered device has no address" and "address … has no IP or no port" (`:1297`, `:1304`), which are device or network facts;
  - for `commission_with_code`, "pairing over BLE needs PairOptions.WiFi or Thread" (`:1249`).

  Each of these now answers error 8 with reason `invalid-payload`, which tells Home Assistant that the user's code is wrong. `docs/protocol.md` promises this only for the passcode.
- **Fix:** map it in `cmdCommissionOnNetwork` only, not in the shared `commissionError`. Answer a closing server (`s.isClosing()`) as before. Until go-fabric#679 gives a typed passcode error, either accept the address cases with a `docs/protocol.md` line, or match only on the PairDiscovered path. In any case, add a test case for a closed backend.

### SR-P4-test-193 (should-fix): the server.json migration at `Start` is unguarded

- **Where:** `controllerapi/api.go:303` (`s.cfg.sealAtRest()` in `Start`). The same holds for `internal/daemon/run.go:623` (`reg.sealAtRest()`): no Run-level test reads `nodes.json` after a start.
- **Claim:** fix-A lists `TestSettingsSealedAtRest` as covering "migration at `Start`". The test calls `settingsStore.sealAtRest` directly. Replacing the call in `Start` with `error(nil)` leaves `go test ./controllerapi -run TestSettingsSealedAtRest` green (exit 0). A clear `server.json` would then never be sealed, and nothing would notice.
- **Fix:** test through `Start` with a recording backend. Assert that `server.json` is in clear after `New` and sealed after `Start`. For `nodes.json`, extend `TestRunSealsBridgeCredentials` to read `nodes.json` (or a registry entry) after the first sealed start.

### SR-P4-doc-194 (should-fix): Unreleased changelog entries contradict the v0.18.0 lift

- **Where:** `changelog.md:68-69` and `changelog.md:473`.
- **Claim:**
  - Lines 68-69 say the host secrets are "Not in `--web-admin` (token mode)". Since decision 58, a token-mode request with the admin secret does read them, as the v0.18.0 entry (`:76-84`) says.
  - Line 473 says `--web-admin` "stops the start on every `--web` … unless `--web-admin-unauthenticated`". With a token it no longer does.

  Both are Unreleased, so they are not a historical record. Fix-A rewrote decision 49's line on the same ground.
- **Fix:** rewrite both lines to "without an API token" and "with an API token, to a request carrying it".

### SR-P4-test-195 (nit): the visible-ASCII start refusal's guard does not bite

- **Where:** `internal/daemon/run.go:352` (`checkAdminSecret`), `internal/daemon/guard_test.go` (`TestRunRefusesExposure`).
- **Claim:** with the call removed, `TestRunRefusesExposure` stays green (exit 0). go-fabric-ui's `validAdminSecret` refuses the token later in `serveWeb`, with a message that also contains "outside visible ASCII". That later refusal comes after the stores opened and after the migrations of `server.json`, `nodes.json` and `bridge-credentials.json`. The early check exists to refuse first, and the test cannot tell the difference.
- **Fix:** assert the daemon's own wording (`--web-admin: the API token`), or assert that no store file was created in the test's storage directory.

### SR-P4-data-196 (nit): `foldKey` over-folds U+0130, and its comment says "exactly when"

- **Where:** `bridgeapi/declare.go:413`.
- **Claim:** `unicode.ToLower(least)` maps İ (U+0130), whose fold orbit holds only itself, to `i`. As a result `foldKey("İ") == foldKey("I")`, while `strings.EqualFold` says they differ. A check over every rune finds exactly one such pair (U+0049/U+0130). The only effect is over-refusal, with a "given twice" message where the strict decode would have refused the member as unknown anyway. The comment's "exactly when" is false.
- **Fix:** use the orbit's least rune as is, as encoding/json's `foldRune` does, and on the ASCII path use upper case or the same orbit-min. Alternatively, correct the comment.

### SR-P4-doc-197 (nit): `script/run.sh`'s rotation comment is stale

- **Where:** `script/run.sh:81-84`.
- **Claim:** the comment says run.sh "does not remove the file … DOCS.md tells the user to remove it after the start". Since `7799770` the daemon removes it, which run.sh asks for with the flag it exports a few lines below.
- **Fix:** reword the comment.

### SR-P4-doc-198 (nit): two different ceilings for one connection

- **Where:** `docs/protocol.md:322` says "at most about 48 MiB". `controllerapi/api.go` (`DefaultMaxConnections` comment) and `protocol/serve.go:30-32` add the frame the reader holds (up to 16 MiB), which makes about 64 MiB.
- **Fix:** say 64 MiB in `docs/protocol.md`, or name the reader's frame.

### SR-P4-seal-199 (nit): in a rotation, `server.json` under a third key is refused only after the database was resealed

- **Where:** `internal/daemon/run.go:508` (`resealController`) comes before `controllerapi.New` (`openSettings`).
- **Claim:** `nodes.json` and `bridge-credentials.json` are opened before any store, but `server.json` only after `controller.Reseal` rewrote `fabric-server.db`. A `server.json` that opens under neither key therefore stops the start after a rewrite. Nothing is lost, because the database is now under the new key, which the user has. But this breaks the brief's "a wrong key refused before anything is rewritten".
- **Fix:** open `server.json` (or only `sealfile.Open` its bytes) before `resealController`.

## Checked and correct

- **`protocol.Conn.Serve` and the budget:**
  - The budget is released in a `defer` on every path. Panics inside a handler's dispatch are recovered by `dispatch`. A panic outside it ends the process, as before.
  - A frame is always admitted when nothing is held.
  - The reader waits for `ready` (`/ws` preambles) and the budget, and gives up on ctx or the send path ending.
  - There is no deadlock against decision 33's reply cap: an overflow closes and does not block.
  - No handler of either half waits for a later frame of its own connection. `candidatesByKey` waits for the start (the device), `await` waits on go-fabric's goroutine and not a connection handler, and `set` waits on `declMu` only behind a `declare` that waits for nothing from the host. The host's `result` frames compete for the budget only while sets are queued behind a running `declare`. That ends with the `declare` or with the event's deadline, as `MaxInFlight` did before.
- **`commission_on_network`:** it goes through `PairDiscovered` with `s.pairOptions()`. The backstop sits in the template (also the pages'). `commission_with_code` keeps `SearchTimeout`.
- **`internal/sealfile`:** go-fabric's sealer only, with the AAD bound to the file name. Writes go through `writeFileAtomic` (0600). Clear → sealed only after a store opened under the key, so `explain` cannot delete a created key under a sealed file. A previous key → rewrite. No key, or a wrong key → refused before any store for `nodes.json` and `bridge-credentials.json`. A crash between steps leaves the previous key file, so the next start finishes. The exception is SR-P4-seal-190.
- **go-fabric-ui v0.18.0:**
  - There is one `fabricui.NewHandler`, and `AdminSecret = c.Token` only in token mode. Host mode and the secret together are refused by fabricui (`validAdminSecret`).
  - `MinTokenLength` (16) equals fabricui's `minAdminSecret`.
  - The kept refusals: `--web-admin` without a token, shared sources, `--web-proxy-source`, both modes. Without a token, `--web-admin-unauthenticated` is still the open admin.
  - The token appears in no message (`checkAdminSecret`, fabricui's errors).
- **Teardown:** `lockWithin` has no leaked lock (an abandoned acquire unlocks). `life.stopping()` cancels an erase or Delete before the halves shut down. A Serve failure takes the shutdown path and Run returns its error.
- **Other code paths:**
  - `applyMu` is taken before `labelMu`, never the other way round.
  - The test-node re-check is right.
  - `cmdResult`'s decode happens outside `s.mu`, with a pending re-check.
  - Fresh response values per attempt are right.
  - An absent `response` is read as `{}`.
- **Tools and workflows:**
  - `check-protection.sh`: every `ci.yml` job is named, so the nightly job sees the same 8 checks.
  - `coverfloor` and `citecheck` pins are read via `go list -m`.
  - The `:latest` steps are correct: checkout with `fetch-depth: 0` in both workflows, and `build-push-action` drops the empty tag line.
  - `addon/config.yaml` (`password?`, `seal_databases`) is correct.

## Guard-bite table

Each guard was run in the scratch tree with its fix reverted or the defect planted, using the same `go test` / script command each time. The reverts were applied and undone by a script, and the tree was restored afterwards.

| Guard | Plant | Command | Red line |
| --- | --- | --- | --- |
| bound-83 rule | `take` admits always | `go test ./protocol -run TestServeRequestBudget` | `serve_test.go:56: timed out waiting for three calls` |
| bound-83 `/bridge` | same | `go test ./bridgeapi -run TestQueuedRequestsWithinBudget` | `bounds_test.go:319: … heap 64 MiB above the baseline, want at most 24 MiB` |
| bound-83 `/ws` | same | `go test ./controllerapi -run TestQueuedRequestsWithinBudget` | `conncap_test.go:104: … heap 64 MiB above the baseline, want at most 24 MiB` |
| adpt-40 / api-47 backstop | no `CommissionTimeout` in `pairOptions()` | `go test ./controllerapi -run TestCommissionOptionsReachTheBackend` | `commands_test.go:487: commission_with_code 0: CommissionTimeout 0s, want the backstop 15m0s` |
| adpt-40 passcode → 8 | `ErrConfiguration` branch off | `go test ./controllerapi -run TestCommissionFailures` | `commands_test.go:427: want error 8 ("invalid passcode"), got 1` |
| brdg-80 | one response value per decoder | `go test ./bridgeapi -run TestResultResponseFreshPerAttempt` | `result_internal_test.go:100: members of the refused response kept: DaysMask …` |
| brdg-81 | absent response `return nil` | `go test ./bridgeapi -run TestResultAbsentResponse` | `result_internal_test.go:125: ServiceArea.SelectAreas: absent <nil>, null <nil>, {} …` |
| data-82 unit | exact-case keys | `go test ./bridgeapi -run TestDuplicateKeysRefused` | `dupkeys_internal_test.go:34: {"devices":[{"key":"a","KEY":"b",…}]}: <nil>` |
| data-82 fuzz | same | `go test ./bridgeapi -run FuzzDecodeDeclaration` | `fuzz_internal_test.go:36: uniqueKeys accepted … "key" and "KEY"` |
| bound-84 | decode under `s.mu` | `go test ./bridgeapi -run TestResultDecodedOutsideTheLock` | `result_internal_test.go:169: 1 decodes, 1 of them under the server's lock` |
| test-87 | Forget error dropped | `go test ./bridgeapi -run TestRetainedForgetFailures` | `declare_test.go:197: a Forget failing: <nil>, want UnknownError` |
| conc-44 | `applyMu` removed | `go test ./controllerapi -run TestLabelChangesSerialised` | `testnodes_race_test.go:85: round 45: server.json "X45", fabric "Y45"` |
| conc-45 | re-check removed | `go test ./controllerapi -run TestTestNodeRemovedOnce` | `testnodes_race_test.go:169: round 0: 2 of two concurrent remove_node calls removed the node` |
| conc-110 | `h.mu.Lock()` instead of `lockWithin` | `go test ./internal/daemon -run TestStopBoundedWhileAnEraseRuns` | `teardown_test.go:144: h.stop under a 200ms teardown budget took 3s` |
| err-111 | `return err` restored | `go test ./internal/daemon -run TestRunServeFailureShutsDown` | `daemon_test.go:578: no server_shutdown after the listener failed` |
| gen-113 | `x-secret` dropped in `declaration.schema.json` | `go test ./protocol/schema -run TestSecretInJSONSchema` | `secret_test.go:304: declaration.schema.json DoorLock.AliroGroupResolvingKey: …` |
| #85 sealfile | `Seal` returns plain | `go test ./internal/sealfile -run TestSealedFile` | `sealfile_test.go:43: sealed file: {"wifi":…"secret-password"…}` |
| #85 server.json at Start | `sealAtRest` call in `Start` removed | `go test ./controllerapi -run TestSettingsSealedAtRest` | **GREEN (exit 0): does not bite** (SR-P4-test-193) |
| #85 nodes.json | `reseal` not set for a clear file | `go test ./internal/daemon -run TestSealedRegistry` | `sealkey_test.go:458: after sealAtRest the passcode is in clear` |
| 61 bridge-credentials | written with no sealer | `go test ./internal/daemon -run 'TestSealedBridgeCredentials\|TestRunSealsBridgeCredentials'` | `sealkey_test.go:519: after the seal: {"passcode":44059849}` |
| 60 keep on scrub owed | `s.keep` removed | `go test ./internal/daemon -run TestSealKeyPreviousRemove` | `sealkey_test.go:584: a reseal with the scrub owed: removed true` |
| 60 removal through Run | `seal.removePrevious()` removed | `go test ./internal/daemon -run TestRunSealsBridgeCredentials` | `sealkey_test.go:677: the previous key file after the rotation: <nil>` |
| 60 add-on | `export …_PREVIOUS_REMOVE=true` removed | `bash test/addon/run_test.sh` | `FAIL: sealrotate: the daemon not asked to remove the previous key file` |
| 52 AdminSecret | `o.AdminSecret` not set | `go test ./internal/daemon -run TestWebAdminSecret` | `web_test.go:199: the API token: 403 … forbidden` |
| 52 token needs no acceptance | token terms dropped from `checkWebAdmin` | `go test ./internal/daemon -run TestRunRefusesExposure` | `guard_test.go:112: {… Token:secret with spaces inside …}` (refused for the missing credential) |
| 58 visible-ASCII start refusal | `checkAdminSecret` call removed | `go test ./internal/daemon -run TestRunRefusesExposure` | **GREEN (exit 0): fabricui's later refusal satisfies it** (SR-P4-test-195) |
| 52 no unauth warning with a token | token case removed from `warnWebAdmin` | `go test ./internal/daemon -run TestWarnWebAdmin` | `webadmin_warn_internal_test.go:42: web "127.0.0.1:8080" admin true source "": warned true` |
| test-117 | no-floor package passes | `go test ./script/coverfloor` | `main_test.go:70: a package without a floor passed` |
| test-112 | nameless job skipped (old `flush`) | `bash script/check-protection_test.sh` | `FAIL: nameless job not required: status 0, want 1` |
| cite-114 | pins fixed at v0.32.0 | `go test ./script/citecheck -run TestResolveAtModulePin` | `main_test.go:166: go-fabric pinned "v0.32.0", go.mod "v0.33.0"` |
| sup-09 `:latest` | — | CI only | not run locally |

## CI

- actionlint is not installed, so I read the workflows by eye. `addon-image.yml` and `release.yml` look correct:
  - the `:latest` steps: a quoted `$GITHUB_REF_NAME`, the `vX.Y.Z` filter, an output that is empty otherwise;
  - `release.yml`'s checkout now has `fetch-depth: 0`, and `addon-image.yml` already had it;
  - `build-push-action` drops the empty tag line.
- `ci.yml` lint job: the new `make test-scripts` step runs `check-protection_test.sh`, which shellcheck now covers (`SHELL_SCRIPTS`).
- The add-on stop step's options JSON has no `seal_databases`. `bashio::config` returns `null`, so run.sh takes the unsealed branch and no mark exists. The step stays green, but it does not exercise sealing. That is acceptable: sealing is covered by `test/addon/run_test.sh`.
- Nightly `protection`: all 8 `ci.yml` jobs carry `name:`, so the changed awk reports the same names. No new red, as long as `test (386)` is already required.
- Not run here (disk, brief): `make docker`, `make addon-image`, `make release`, and the full `make ci` / `make race`. The probes above ran package tests only.
