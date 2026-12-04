# Phase 4, convergence run 1 — register

Baseline `fe322ae` (#104, the go-fabric v0.33.0 lift; the four units and the
verifier read it, `review/p4` carrying notes only until the fix brief
`cb2ecb1`). Units and their reports: S, the security paths
(`phase-4-r1-S.md`, rows 01–10); C, the controller half (`phase-4-r1-C.md`,
rows 40–47); B, the bridge half and the wire (`phase-4-r1-B.md`, rows
80–87); D, the daemon, the generator and the tooling (`phase-4-r1-D.md`,
rows 110–117); the verifier (`phase-4-r1-verify.md`: verdicts, overlaps,
the dispositions of the units' "not settled" items, the guard table, the
Supervisor facts behind decision 57; its verdicts win). The owner's
decisions 50–65 (`decisions.md`) set the fixes; decision 53 put every
confirmed row with a fix into this wave, lows and notes included, with the
verifier's guard table, together with the open issues #84, #85 and #97
(decisions 50–52). Implementers: A, the Go code, tests, Go-side guards,
docs and changelog (`phase-4-r1-fix-A.md`, rounds 1–4), B, the tooling,
workflows, add-on and compat (`phase-4-r1-fix-B.md`, rounds 1–2). The
pre-merge read is in `phase-4-r1-premerge.md`. Decision 65 rewrote the
unpushed history after the pre-merge read; every SHA here is the rewritten
one (A's round 4 keeps the map, old → new).

Counts: 0 high, 1 medium, 15 low, 15 note (31 rows as filed, two struck
as duplicates: adpt-01 into adpt-40, test-05 into test-41; 29 after
verification: 1 medium, 13 low, 15 note). 27 fixed, 2 struck, 0 accepted,
0 open, 2 upstream (conc-42, adpt-43). Re-rated by the verifier: adpt-40
medium → low; conc-44 low → note. As filed, the units had S 0/2/5, C
1/3/4, B 1/6/1, D 0/4/4 (medium/low/note). The verifier's own summary line
("14 low, 14 note") miscounts the re-rating of conc-44; the counts here are
recounted from the rows.

| Sev. | fixed | struck | accepted | open | upstream | rows |
| --- | --- | --- | --- | --- | --- | --- |
| high | 0 | 0 | 0 | 0 | 0 | 0 |
| medium | 1 | 0 | 0 | 0 | 0 | 1 |
| low | 12 | 2 | 0 | 0 | 1 | 15 |
| note | 14 | 0 | 0 | 0 | 1 | 15 |
| total | 27 | 2 | 0 | 0 | 2 | 31 |

Pre-merge read: 1 blocker, 4 should-fix, 5 nit (190–199), all 10 fixed in
A's round 3 (`f4ff8bc`). Carried in from phase 3: SR-P3-conc-144, its cause
settled by conc-42, now upstream (below).

No security row of this run is open: the request bytes a `/bridge` client
holds (bound-83), the case-variant duplicate members (data-82), the
declaration schema's secret mark (gen-113), the ESPHome keys in the add-on
form (cfg-08) and the pre-merge read's key loss on rotation (seal-190) and
missing plain-transport warning (auth-191) are fixed by this branch. The
two upstream rows are a missing topology event and a gate that can move
back, not exploit paths. So nothing stays held: the unit reports, the
verification, the fix reports and the pre-merge read are published with
this pull request, scrubbed of local paths only (and in `phase-4-r1-fix-A.md`
the rewritten commits named by their new SHAs where a SHA names the commit
that carries the work; the gitleaks paragraphs and round 4's rewrite
record keep the old ones as history).

## Register

`file:line` at `fe322ae` (the verifier's where it gave its own).

| ID | Sev. | Where | Claim | Status | Guard |
| --- | --- | --- | --- | --- | --- |
| SR-P4-bound-83 | medium | `bridgeapi/conn.go:56-73` (`sem` `:63`), `api.go:114-115`, `:279`; `controllerapi/conn.go:64-90`, `api.go:192-196`, `:203-204`, `:418` | Each call waiting for a slot of work keeps its request (precisely `req.Args`, which can be the whole frame): 64 in flight + the reader's next ≈ 1 GiB per `/bridge` client, one per node (V1: 15.0 MiB per queued 15 MiB frame). The `/ws` half the same (V2), a note there (trusted client); `DefaultMaxConnections`' comment states a false product | fixed (decision 54): one read loop for both halves, `protocol.Conn.Serve`, with a byte budget per connection (`DefaultRequestBudget` 32 MiB, one frame always admitted, held until the handler returns, over budget the reader stops reading); `docs/protocol.md` difference line, the comment corrected (pre-merge doc-198: about 64 MiB with the reader's frame) — `ea87dba`, `969a21e`, `f4ff8bc` | `protocol.TestServeRequestBudget`, `TestServeAdmitsOneLargeFrame`, `TestServeEndsWithTheSendPath`; `TestQueuedRequestsWithinBudget` in `bridgeapi` and `controllerapi` |
| SR-P4-adpt-40 | low (filed medium) | `controllerapi/cmd_commission.go:223-249` (registry path `:239-247`), `:82-83`; `backend.go:19-29`; `docs/protocol.md:108`; `changelog.md:218` | `commission_on_network` commissions through `Registry.ForDevice`/`Commission` without decision 49's backstop, although go-fabric v0.33.0 already bounds that path (`Controller.PairDiscovered` + `PairOptions.CommissionTimeout`); the premise of decision 49's interim and go-fabric#675 is false. S's part: the path also skips the pairing pipeline (attestation policy, trace, `pair.failures`) | fixed (decisions 56, 64): through `PairDiscovered` with the backstop from `pairOptions()`; the passcode checked before the search with `node.ValidateSetupPIN` (`InvalidArguments`, `invalid-payload`), the post-search recognition kept until go-fabric#679's typed error; go-fabric#675 closed with a comment — `ea3e682`, `f4ff8bc`, `e205aa0` | `TestCommissionOptionsReachTheBackend` (recording `Backend`); `TestCommissionFailures` (11111111 → 8); `TestCommissionConfigurationErrors`; `TestCommissionOnNetworkPasscodeFirst` (zero `Discover`/`PairDiscovered` calls) |
| SR-P4-adpt-01 | low | `controllerapi/cmd_commission.go:239-249`, `:82-83` | `commission_on_network` bypasses `Controller.PairDiscovered` (unit S) | struck: duplicate of adpt-40 (S's pipeline part and its not-settled 2 folded in) | adpt-40's |
| SR-P4-test-41 | low | `controllerapi/commission_internal_test.go:162-169`; `cmd_commission.go:169` | `TestCommissionBackstop` pins the constant, not the wiring: deleting `opts.CommissionTimeout = CommissionBackstop` keeps the package green (V7) | fixed with adpt-40 — `ea3e682` | `TestCommissionOptionsReachTheBackend` (backstop removed from `pairOptions()`: four failures) |
| SR-P4-test-05 | low | `controllerapi/commission_internal_test.go:162-169`; `cmd_commission.go:169` | The backstop's wiring is unguarded (unit S) | struck: duplicate of test-41 | test-41's |
| SR-P4-conc-42 | low | `controllerapi/cmd_topology.go:115-135`; go-fabric `controller/topology/service.go:235-245`, `:470-500`, `:502`, `:508-529` at v0.33.0 | SR-P3-conc-144's cause: `get_network_topology` answers the pure read `Service.Topology()`, which never moves the change gate; a node removed before its commissioning's debounced rebuild is "no change", no `network_topology_updated` follows (V10, deterministic in the harness) | **upstream** (decision 55): go-fabric#676 (a facade read that builds, moves the gate and tells, under `emitMu`), closed by go-fabric#677, not yet in a tag; the server follow-up #106 (V10 as the red test, the compat leg asserting the event on `remove_node`) waits on the lift | none yet (V10 lands with #106) |
| SR-P4-brdg-80 | low | `bridgeapi/kit.go:378-385`, `commands.go:664-669`; `hooks.go:135` | A `result` whose `response` is refused leaves the members it decoded in the invocation's one response value; a later accepted `result` that omits them sends them (V8; V9: only members accepted before the failing one) | fixed: each result decodes into its own value (`kit.responseDecoder`) — `6d37ed1` | `TestResultResponseFreshPerAttempt` |
| SR-P4-brdg-81 | low | `bridgeapi/kit.go:425-427`, `commands.go:664-669` | `ok` without `response` for a command whose response has mandatory members passes as a zero value; `"response": {}` is refused (V8) | fixed: absent, `null` and `{}` refused alike (`InvalidArguments`, event pending) — `6d37ed1` | `TestResultAbsentResponse` (every handled command) |
| SR-P4-data-82 | low | `bridgeapi/declare.go:366`, `:93-103`; `docs/protocol.md:574-577` | A member given twice under names that differ only in case passes `uniqueKeys`; `strict` matches case-insensitively, the last wins: `{"devices":[…],"Devices":[]}` removes every device. SR-P1-data-90's fix never held for case variants | fixed: `foldKey` by the simple-folding orbit, EqualFold-exact (pre-merge data-196: U+0130 corrected) — `6d37ed1`, `f4ff8bc` | `FuzzDecodeDeclaration` property (no two `EqualFold` names accepted) with V8's seeds; `TestDuplicateKeysRefused`; `TestFoldKeyAgreesWithEqualFold`, `FuzzFoldKey` |
| SR-P4-bound-84 | low | `bridgeapi/commands.go:652-672`, `hooks.go:135` | `cmdResult` decodes the host's response under `s.mu` (a 15 MiB response held the lock 4.66 s, blocking events, hooks, `Health`); the hook decodes it a second time | fixed: decoded once outside the lock, the hook takes `outcome.response` — `6d37ed1` | `TestResultDecodedOutsideTheLock` (`s.mu.TryLock()` in the decode seam; one decode) |
| SR-P4-adpt-85 | low | `internal/arch/arch_test.go:101-109`; `bridgeapi/kit.go:281`, `:285`, `:517`, `:537` | Decision 48's exception is said to end with go-fabric#674 (a field lookup by id), but `bridgeapi` also uses `cluster/spec` value operations #674 does not cover (`DecodeAttribute`, `Convert`, `Stored`, `Encodable`); the comment omits `Stored` and `Encodable` | fixed, server half: the exception names every `cluster/spec` symbol by gap — `6d37ed1`; the scope addition (a by-id attribute value codec, an `Encodable` re-export) posted as a comment on go-fabric#674 (closed by go-fabric#677, not yet in a tag) | `internal/arch`'s exception list (ends at the lift that brings both parts) |
| SR-P4-doc-86 | low | `docs/protocol.md:786-791` | "every refusal … reaches the controller as FAILURE … the `status` and `cluster_status` … are logged": the code answers the host's status and TIMEOUT and logs no status | fixed — `6d37ed1` | — |
| SR-P4-conc-110 | low | `internal/daemon/nodes.go:170-174`, `:277`; `registry.go:188-190`, `:325`; `teardown.go:43-46`; `docs/operations.md:506-514` | The teardown budget does not bound a stop waiting on an erase or a registry Delete in flight (their own 30 s contexts): V12 `took 3.01s` under 200 ms | fixed: `lockWithin`, the daemon's stop cancels the erase and Delete — `586bb33` | `TestStopBoundedWhileAnEraseRuns`, `TestLockWithin` |
| SR-P4-err-111 | low | `internal/daemon/run.go:599-602` | A `Serve` error returns from `Run` without `shutdownHalves`: no `server_shutdown`, the controller closes under a half never shut down | fixed — `586bb33` | `TestRunServeFailureShutsDown` |
| SR-P4-test-112 | low | `script/check-protection.sh:23-37` (`:31`) | The SR-P3-sup-41 guard skips a `ci.yml` job without `name:` (V13: exit 0 with a nameless job unrequired) | fixed: a nameless job by its key, a nameless matrix job as `key (os)` — `a9fd426` | `script/check-protection_test.sh` (`make test-scripts`, in `make ci` and the lint job) |
| SR-P4-gen-113 | low | `internal/gen/bridge.go:185-190`; `docs/protocol.md:329-331` | The declaration schema never marks an attribute `x-secret` (DoorLock `aliroGroupResolvingKey`, V14); the docs say it does | fixed — `9559d32` | `protocol/schema.TestSecretInJSONSchema` (both schemas) |
| SR-P4-doc-06 | note | `bridgeapi/api.go:241-244` vs `:335-346` | `ServeHTTP`'s doc says a second client's error frame names the holder; `refuse` names none since SR-P0-leak-83 | fixed — `85e45df` | — |
| SR-P4-doc-07 | note | `controllerapi/settings.go:304-308`, `:344`, `:379-380` | `setWifi`'s doc sits on `credentials`; `removeWifi`'s doc says the default entry is cleared, the code removes it | fixed — `85e45df` | — |
| SR-P4-cfg-08 | note | `addon/config.yaml:164-168` | `bluetooth_proxies` entries carry the ESPHome API key as `str?`, shown in clear in the add-on form | fixed (decision 59): entries `password?` (masked; Supervisor `2026.12.0` `apps/options.py`), the pwned-check line in `addon/DOCS.md` — `dece00c`, `244310e` | — (manifest type) |
| SR-P4-sup-09 | note | `.github/workflows/addon-image.yml:15-19`, `:132-134` | A dispatch from an older release tag (the documented rebuild path) pushes that version as `:latest` | fixed: `:latest` only from the highest `vX.Y.Z` tag, in `addon-image.yml` and `release.yml` (the daemon image had the same class) — `1ce4c4e` | the step "Tag latest only from the highest release tag" — CI only, run on a tag |
| SR-P4-doc-10 | note | `controllerapi/cmd_server.go:196-199` vs `settings.go:424-442` | `cmdGetAllCredentials`' comment says Thread entries carry only their id; `threadSummary` returns `networkName` and `extPanId` (unit S, C's file) | fixed — `85e45df` | — |
| SR-P4-adpt-43 | note | go-fabric `controller/topology/service.go:142`, `:502`, `:508-529` at v0.33.0 | `emitMu`'s comment says it serialises the build, but `rebuild` builds before taking it: two rebuilds can tell an older snapshot after a newer one and move the gate back | **upstream** (decision 55): in go-fabric#676 with conc-42 (closed by go-fabric#677, not yet in a tag) | go-fabric's |
| SR-P4-conc-44 | note (filed low) | `controllerapi/cmd_server.go:277-296`, `:322-350` | `applyLabel` is not serialised: two concurrent label changes can leave `server.json`, the fabric and the pushed label apart (V11: 0 of 5000 unwidened, 27 of 200 with a 0–30 ms gap) | fixed: `applyMu` (taken before `labelMu`) — `add49d5` | `TestLabelChangesSerialised` (seam `labelStored`) |
| SR-P4-conc-45 | note | `controllerapi/testnodes.go:292-301` | A test node's `remove_node` does not re-check the stored node: two concurrent removals send `node_removed` twice | fixed: re-check; the losing removal answers `NodeNotExists` — `add49d5` | `TestTestNodeRemovedOnce` |
| SR-P4-test-46 | note | `test/compat/test_python_client.py:340`, `:156-160` | Two compat assertions cannot fail (`ping_node`'s non-empty map; the label reset asserted against the value set just before) | fixed: `any(pinged.values())`; the reset expects `HomeAssistant` — `9ffa9eb` | the assertions themselves (not mutation-tested against a broken server) |
| SR-P4-api-47 | note | `controllerapi/host.go:177-184` | The pages' `PairOptions()` template carries no `CommissionBackstop` | fixed with adpt-40 (the backstop in `pairOptions()`) — `ea3e682` | `TestCommissionOptionsReachTheBackend` (the template's case) |
| SR-P4-test-87 | note | `bridgeapi/commands.go:375-381`, `:413-432`; `result_internal_test.go:49-71` | No test for the `forgetRetained` failure path `docs/protocol.md:622-623` promises (its second bullet closed by brdg-80/81's tests) | fixed — `6d37ed1` | `TestRetainedForgetFailures` |
| SR-P4-cite-114 | note | `script/citecheck/main.go:683` | `latest` still names go-fabric v0.32.0 after the lift; `-update` misreports an unversioned citation of a v0.33.0-only file | fixed: the pins read from `go list -m`, the constant gone — `f41e348` | `TestResolveAtModulePin` |
| SR-P4-doc-115 | note | `docs/operations.md:815-817` | A replacement node finding the GATT service taken is logged as `commissioning.ble.start`, not `matter.ble.serve` | fixed (citation `node/commissioning.go:399-400` at v0.33.0) — `85e45df` | citecheck |
| SR-P4-cfg-116 | note | `addon/Dockerfile:57` (`S6_CMD_RECEIVE_SIGNALS=1`) | Carried `sh: invalid number '--'` at stop settled: s6-overlay 3.2.3.2's `CMDSIG` runs `kill -s … -- "$pid"` under BusyBox ash, whose `kill` rejects `--`; harmless (the signal is delivered); not `run.sh` | fixed, docs: `addon/DOCS.md` says so — `eaf15de`. The s6-overlay upstream note is a draft in `phase-4-r1-fix-B.md`, **not filed** | — |
| SR-P4-test-117 | note | `script/coverfloor/main.go:129`, `:138-145`; `floors.txt` | A package without a floor passes the ratchet (`cmd/fabric-server` has none) | fixed: a package with statements and no floor fails; `cmd/fabric-server` floor 0 — `1ab8456`, `2598c6f` | `coverfloor`'s `TestCheck` |
| SR-P3-conc-144 (carried) | note | `controllerapi` topology events | After `remove_node` of a real node no `network_topology_updated` arrived in 2 of 5 compat runs (phase 3) | **upstream**: cause settled by conc-42 (go-fabric#676, server #106); not counted above | with conc-42 |

## Not rows

- **The verifier's dispositions:** S's not-settled 1 (`invalid number
  '--'`) is cfg-116; S's not-settled 2 (the passcode mapping after the
  switch) became adpt-40's fix requirement; D's 1 (a real `FactoryReset`)
  and 2 (`ctrl.Close` under a live half) are removed by conc-110's and
  err-111's fixes; C's 1 (conc-144 for a long-lived node) leaves no second
  mechanism standing (the compat leg after #106 is the check; a red run
  there becomes a row then); C's 3 probed as V11 (conc-44 re-rated).
- **B's numeric `message_id` echoed as the literal:** no finding, a
  documented difference (`docs/protocol.md:45-48`).
- **Overlaps kept as two rows:** api-47 with adpt-40 (another surface, one
  fix); bound-84 with brdg-80 (lock hold vs stale value, one fix); conc-42
  with adpt-43 (one go-fabric issue).
- **A's round-1 draft of a go-fabric passcode facade:** superseded. Round 3
  found `node.ValidateSetupPIN` (`node/facade.go:192-200` at v0.33.0);
  decision 64 checks with it and re-scoped go-fabric#679 to a typed
  `controller.ErrInvalidPasscode` (closed by go-fabric#681, not yet in a
  tag); the post-search recognition goes at that lift.
- **Decision 51's restore facts** (Supervisor `2026.12.0`: every restore
  removes `/data` and the config folder before copying the backup in) are
  a design fact for #84, not a defect at `fe322ae`; decision 57 keeps the
  key in the backup.

## Pre-merge read (`phase-4-r1-premerge.md`: 1 blocker, 4 should-fix, 5 nit)

Read on the pre-rewrite tree that is now `5aea57b`; all ten fixed in
`f4ff8bc`, each guard seen red with its fix reverted (A's round 3).

| ID | Sev. | Where | Claim | Status | Guard |
| --- | --- | --- | --- | --- | --- |
| SR-P4-seal-190 | blocker | `internal/daemon/run.go:647`, `sealkey.go:261-277`; `script/run.sh` | `--seal-key-previous-remove` deletes the old key while a half that is off (or a kept `--bridge-passcode`) still has stores and files under it: irreversible key loss (probe: bridge off, rotate, bridge on → refused) | fixed: check and keep — every `*.db` must have opened under the current key in this start and every sealed settings file must open under the current key alone, else `previous_kept` with the reasons; the next start finishes; `addon/DOCS.md`, `docs/operations.md` | `TestRunRotationKeepsOffHalfKey`; `TestSealKeyPreviousRemove` |
| SR-P4-auth-191 | should-fix | `internal/daemon/run.go:703`, `guard.go:190` | Decision 63's "the start warns" is not implemented | fixed: `fabricserver.web.plain_http` and `fabricserver.api.plain_ws` for a non-loopback TCP listener with the token; TLS advised | `TestWarnPlainToken` |
| SR-P4-adpt-192 | should-fix | `controllerapi/errors.go:74` | `ErrConfiguration` → `InvalidArguments`/`invalid-payload` also catches the closed controller, address faults and BLE without a network | fixed: 8 only for a passcode go-fabric's rule refuses, not while closing; every other `ErrConfiguration` 1 `other` | `TestCommissionConfigurationErrors`; `TestCommissionFailures` |
| SR-P4-test-193 | should-fix | `controllerapi/api.go:303`; `internal/daemon/run.go:623` | The `server.json` migration at `Start` and the `nodes.json` one after the first sealed start are unguarded | fixed | `controllerapi.TestStartSealsSettings`; `TestRunSealsBridgeCredentials` reads `nodes.json` |
| SR-P4-doc-194 | should-fix | `changelog.md:68-69`, `:473` | Unreleased entries contradict the v0.18.0 lift (host secrets; `--web-admin`'s refusal) | fixed | — |
| SR-P4-test-195 | nit | `internal/daemon/run.go:352`, `guard_test.go` | The visible-ASCII start refusal's guard does not bite (fabricui's later refusal satisfies it) | fixed: the daemon's own wording asserted | `TestRunRefusesExposure` |
| SR-P4-data-196 | nit | `bridgeapi/declare.go:413` | `foldKey` over-folds U+0130; the comment's "exactly when" is false | fixed | `TestFoldKeyAgreesWithEqualFold`; `FuzzFoldKey` (in `make fuzz-smoke`) |
| SR-P4-doc-197 | nit | `script/run.sh:81-84` | The rotation comment says run.sh leaves the file to the user | fixed | — |
| SR-P4-doc-198 | nit | `docs/protocol.md:322` | Two ceilings for one connection (48 vs 64 MiB) | fixed: about 64 MiB, the reader's frame named | — |
| SR-P4-seal-199 | nit | `internal/daemon/run.go:508` | `server.json` under a third key is refused only after `fabric-server.db` was resealed | fixed: `server.json` checked before `resealController`, on every start with the controller | `TestRunRefusesThirdKeySettings` |

The pre-merge guard-bite table (31 guards; two did not bite, test-193 and
test-195, both fixed) is in `phase-4-r1-premerge.md`; sup-09's step is CI
only and was not bitten locally.

## Issues closed by this wave

Folded in by decisions 50–52 and 64; they close with this wave's pull
request (open on GitHub until it merges).

| Issue | Decisions | What this wave does | Commits | Guard |
| --- | --- | --- | --- | --- |
| #85 `server.json` and `nodes.json` in clear (SR-P0-seal-55) | 50, 61 | Both sealed with the `--seal-key-file` key (new package `internal/sealfile`, AAD bound to the file name), clear files migrated after a store opened under the key, rotation with `--seal-key-previous-file`; `bridge-credentials.json` sealed as well (61) | `056786b`, `a6fe04e` (floor), `4a79793`, `f4ff8bc` | `TestSealedFile`, `TestSettingsSealedAtRest`, `TestStartSealsSettings`, `TestSealedRegistry`, `TestSealedBridgeCredentials`, `TestRunSealsBridgeCredentials`, `TestRunRefusesThirdKeySettings` |
| #84 the add-on's sealing (SR-P0-seal-56) | 51, 57, 60 | Option `seal_databases` (off by default); the key drawn as `addon_configs/<slug>/seal.key` (0600) and kept in the backup (57, owner's choice against the recommended exclusion, on record); mark `/data/sealed`, refusals with sealed stores and the option off or the key missing; rotation through `seal.key.previous`, removed by the daemon (`--seal-key-previous-remove`) once everything is under the new key (60, seal-190) | `69acb1a`, `244310e`, `4a79793`, `5aea57b`, `f4ff8bc` | `test/addon/run_test.sh` cases 6–18; `TestSealKeyPreviousRemove`, `TestRunRotationKeepsOffHalfKey` |
| #97 the pages' admin credential in token mode (SR-P1-auth-11) | 52, 58, 63 | go-fabric-ui #103 (`v0.18.0`, `Options.AdminSecret`) lifted; the API token is the pages' admin secret (also `HostSecrets` and the onboarding codes, wrong secrets throttled per source, 58); no `--web-admin-unauthenticated` needed; a non-loopback `--web` follows `/ws`'s rule with a start warning (63, auth-191) | `4a79793`, `8accb1e`, `f4ff8bc` | `TestWebAdminSecret`, `TestRunRefusesExposure`, `TestWarnWebAdmin`, `TestWarnPlainToken` |
| #107 `commission_on_network` refuses an invalid passcode before the search | 62, 64 | Checked with `node.ValidateSetupPIN` before any discovery (`InvalidArguments`, `Invalid passcode: …`, the value not in the answer); go-fabric#679 re-scoped to the typed error | `e205aa0` | `TestCommissionOnNetworkPasscodeFirst` |

## Guards (one per defect class)

| Class (rows) | Guard | Where |
| --- | --- | --- |
| Request bytes held in flight (bound-83, doc-198) | `protocol.TestServeRequestBudget` (deterministic) + `TestQueuedRequestsWithinBudget` per half | `make ci`, `make race` |
| A bound or option not reaching the facade (adpt-40, test-41, api-47, adpt-192) | Recording `Backend`: `TestCommissionOptionsReachTheBackend`, `TestCommissionConfigurationErrors`, `TestCommissionOnNetworkPasscodeFirst` | `make ci` |
| One response value per attempt; absent response (brdg-80, brdg-81, test-87) | `TestResultResponseFreshPerAttempt`, `TestResultAbsentResponse` over every handled command, `TestRetainedForgetFailures` | `make ci` |
| Duplicate members by case (data-82, data-196) | `FuzzDecodeDeclaration` property, `FuzzFoldKey`; `TestFoldKeyAgreesWithEqualFold` | `make fuzz-smoke`; `make ci` |
| Work under `s.mu` (bound-84) | `TestResultDecodedOutsideTheLock` (`TryLock` seam) | `make ci` |
| Concurrent label and removal changes (conc-44, conc-45) | `TestLabelChangesSerialised`, `TestTestNodeRemovedOnce` (seams) | `make ci`, `make race` |
| Stops past the teardown budget (conc-110, err-111) | `TestStopBoundedWhileAnEraseRuns`, `TestLockWithin`, `TestRunServeFailureShutsDown` | `make ci` |
| Guards that cannot bite (test-112, test-117, test-193, test-195) | `script/check-protection_test.sh`; `coverfloor`'s no-floor case; the Run/Start-level sealing tests; the daemon's own refusal wording | `make test-scripts` (in `make ci` and the lint job); `make ci` |
| Generator marks (gen-113) | `TestSecretInJSONSchema` over both schemas | `make ci` |
| Stale pins in tooling (cite-114) | `TestResolveAtModulePin`; pins from `go list -m` | `make ci` |
| `:latest` from an older tag (sup-09) | The "Tag latest only from the highest release tag" step | `addon-image.yml`, `release.yml` (on a tag) — CI only |
| Sealing at rest and key rotation (#84, #85, seal-190, seal-199) | `internal/sealfile` tests; `TestSealKeyPreviousRemove`, `TestRunRotationKeepsOffHalfKey`, `TestRunRefusesThirdKeySettings`; `test/addon/run_test.sh` | `make ci` (`make test-addon` in it) |
| The pages' credential and plain transport (#97, auth-191) | `TestWebAdminSecret`, `TestRunRefusesExposure`, `TestWarnPlainToken` | `make ci` |
| A change the topology gate never saw (conc-42, adpt-43) | V10 as a regression and the compat leg on `remove_node` | with #106 after the go-fabric lift — not yet |
| Docs and comments against code (doc-06, -07, -10, -86, -115, -194, -197) | No mechanical guard (doc-115's citation by citecheck); the review | — |

Guard runs: A round 1 at `056786b`/`969a21e` (`ci`, `race` after the
bound's widening, `test-386`, `cover-check` red only for the missing
`internal/sealfile` floor, then set in `a6fe04e`, `fuzz-smoke`, `vuln
licenses secrets`, `compat-python` with the bridge and
`COMPAT_REQUIRE_HA_PATH=1` 13 passed, citecheck); round 2 at `5aea57b`
(the same set, all exit 0, `test-addon` 17 cases); round 3 at `f4ff8bc`
(the same set, all exit 0); round 4 at `e205aa0` (`ci`, `race`, `test-386`,
`cover-check`, `fuzz-smoke`, `vuln`, `licenses`, `compat-python` 13 passed,
all exit 0; `secrets` red only from the five test tokens of the
pre-rewrite commit, reachable then only through the pre-merge reader's
scratch worktree). B round 1 at `2598c6f` and round 2 at `244310e`
(`shellcheck` v0.11.0 pinned, `test-addon`, `test-scripts`,
`action-pins`, citecheck, compat 13 passed, `ci`; all exit 0). After the
scratch worktrees were removed, the coordinator's `make secrets` is clean
over the 132 reachable commits.

Not run locally: `make shellcheck` after B's round 2 (not installed in A's
environment; `run.sh` changed again in `5aea57b` and `f4ff8bc`, the lint
job runs it); `make docker`, `make addon-image` and `make release` (disk);
actionlint (not installed; the pre-merge read checked the workflows by
eye).

## Owner settings

None from this run.

## Carried

- **Upstream, waiting on the next go-fabric tag:** go-fabric#676 (conc-42,
  adpt-43, SR-P3-conc-144), go-fabric#674 with the scope comment (adpt-85,
  ends decision 48's `internal/arch` exception) and go-fabric#679 (the
  typed `ErrInvalidPasscode`; the post-search recognition in
  `cmd_commission.go` goes) are closed by go-fabric#677 and #681 on
  go-fabric's main but in no tag yet (latest `v0.33.0`). At that lift:
  server #106 (V10 as a regression, the compat leg asserting
  `network_topology_updated` on `remove_node` instead of
  `import_test_node`), the exception removed, the heuristic removed.
- **The s6-overlay note** (cfg-116): a draft in `phase-4-r1-fix-B.md`, not
  filed; filing it is the owner's call.
- **CI-only guards never run locally:** the `:latest` steps of
  `addon-image.yml` and `release.yml` (sup-09; they run on the next tag);
  the add-on stop step does not exercise `seal_databases` (the pre-merge
  read: sealing is covered by `test/addon/run_test.sh`). Read their first
  runs.
- `make docker`, `make addon-image`, `make release` and a local
  `make shellcheck` over the final `script/run.sh` did not run on this
  wave's tree.
- **Convergence run 2** (decision 53) reads the tree after this wave's
  merge.
