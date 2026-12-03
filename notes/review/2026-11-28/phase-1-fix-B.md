# Phase 1 fix wave — implementer B (held)

- Brief `notes/briefs/2026-12-03-p1-fix.md` §B, Opus, worktree `review/p1`
  (base `5eb18f1` on origin/main `1f499e2`, go-fabric v0.32.0,
  go-fabric-ui v0.17.0); matterjs-server read at `0bd06f22`.
- Commits (B only, local): `27374e8`, `3de535c`, `d3cdb66`, `98d4094`,
  `df8a9ca`, `d936bd4`, `f8ccf57`, `5b06938`, `36002ec`, `0f09e02`.
- "Red" below: the test failed on the code before the fix — run against
  the old code, or against the new code with the fix's line reverted in
  place (said where); "compile-red" is not counted.

## Rows

| ID | Status | Commit | Red test | Standing guard |
| --- | --- | --- | --- | --- |
| SR-P1-wire-40 | fixed: `eventData` — epoch → 1, system → 0, `ResolvedTimestamp` of a delta epoch → 1, of a delta system → 0, else `time.Now()` → 2; never the raw delta | `27374e8`, docs `f8ccf57` | `controllerapi` `TestEventDataTimestamp` (red: `timestamp 120 type 2`, `timestamp 0 type 2`) | the test (every branch); `docs/protocol.md` Events + Deliberate differences (per-message vs per-peer, cases (1)/(2) of the verifier's fact note A) |
| SR-P1-bound-43 | fixed: beyond `MaxInt64/ms` the longest `time.Duration` (clamp, keeps matterjs-server's `MAX_INTERACTION_TIMEOUT_MS = Number.MAX_SAFE_INTEGER`, `WebSocketControllerHandler.ts:115`) | `27374e8` | `TestInteractionTimeoutBound` (red: the three P1 values wrapped) | the test (no value of the JSON bound wraps) |
| SR-P1-err-44 | fixed: `resubscribe` restores `true` beyond the request's context (30 s budget) after a failed switch-off; the switch-off's error is answered | `27374e8` | `TestResubscribeRestores` (red with the restore line removed) | the test (failing peer and cancelled ctx) |
| SR-P1-wire-46 | fixed: no Fabrics list → `SDKStackError` "No or invalid response received while querying fabrics" (`ControllerCommandHandler.ts:2420`) | `27374e8` | `TestFabricListWithoutValue` (red against the old `[]` answer) | the test |
| SR-P1-test-48 | fixed (B's part): bound and timestamp tests | `27374e8`, `3de535c` | `TestInteractionTimeoutBound`, `TestTimedTimeoutBound`, `TestEventDataTimestamp` | — (A has the Shutdown/concurrency tests) |
| SR-P1-wire-01 | **not fixed in code** — the brief: no deadline change without the facade. Difference recorded in `docs/protocol.md` (Deliberate differences); go-fabric issue drafted below. Note: `commission_on_network` alone could be fixed here (it runs `discoverUntil` itself); left for one rule with `commission_with_code` at the lift | `f8ccf57` | — | — |
| SR-P1-data-02 | fixed: bound checked on the float before the conversion | `3de535c` | `TestDiscoveryTimeoutBound` (red: `1e10 accepted as -2562047h…`) | the test |
| SR-P1-cite-03 | fixed: `:253-255` / `:257-267`; matterjs-server's refusal text with `got <raw>` | `3de535c` | `TestDiscoveryTimeoutBound` (red: text) | the test pins the text |
| SR-P1-wire-04 | fixed: follows matterjs-server — `filter_type` outside 1–4 commissions without a filter | `3de535c`, docs `f8ccf57` | `TestCommissionFilter` (red: `filter_type 5 needs a filter`) | the test |
| SR-P1-data-05 | fixed: a filter beyond 15 / 4095 / 0xFFFF / 0xFFFFFFFF refused (`filterLimits`, the field widths) | `3de535c`, docs `f8ccf57` | `TestCommissionFilter` (red: `261 accepted as short 5`) | the test; recorded as a difference (matterjs passes the number on) |
| SR-P1-err-06 (+ err-45 store part) | fixed in the store: `update` changes a copy, saves, swaps; a refused value is `invalidSetting` (`isInvalidSetting`), a save error is not. **The wire mapping is in A's paths** (see "Needs A's paths") | `3de535c`, `5b06938` | `TestSettingsUnchangedOnFailedSave` (red: `setThread new: memory changed by a failed save`) | the test (all five mutators, read-only directory) |
| SR-P1-seal-07 | fixed: `createSealKey` writes through `createSecret` (file and directory synced) | `d3cdb66` | `TestSealKeyCreatedSynced` (red: not through `createSecret`) | the test (seam) |
| SR-P1-conc-09 | fixed: no `os.Remove(listen.Address)` after `srv.Shutdown` | `98d4094` | `TestRunLeavesTheNextSocket` (red with the line put back: `the next instance's socket was removed`) | the test (`afterAPIShutdown` seam) |
| SR-P1-cfg-10 | fixed: unit comment `FABRIC_SERVER_TOKEN_FILE=/var/lib/fabric-server/api_token`; `docs/operations.md` systemd | `f8ccf57` | — (no systemd here) | — |
| SR-P1-auth-11 (decision 26) | fixed: `--web-admin` needs `--web-admin-unauthenticated` on every `--web` (loopback included) or `--web-admin-source`; start warning `fabricserver.web.admin_unauthenticated`; `checkWebBound` gone (the override accepts any address). `--web-admin-beyond-loopback` was never released (added after v0.10.0), so it is renamed in place, no removed-flag stub. Docs, changelog (breaking note for a stand-alone loopback `--web-admin`) | `98d4094`, `f8ccf57` | `TestRunRefuses` loopback cases (the old rule listed `127.0.0.1:0` + `--web-admin` as passing) | `TestRunRefuses`, `checkWebAdmin` table |
| SR-P1-bound-12 | fixed: `cachedVendors` remembers a failed fetch for an hour (`vendorsRetry`), TTL a day | `df8a9ca` | `TestCachedVendorsBackoff` (red with the backoff off: 3 fetches) | the test |
| SR-P1-test-13 | fixed: `FuzzAllowHosts` in `protocol/transport_test.go`, joins `make fuzz-smoke` (**Makefile, outside both path lists**: one line). **Its first hit** (seed `"[::1"`): an unbalanced bracket was trimmed into `::1` and served — new rule: brackets only around an IPv6 literal | `df8a9ca`, `0f09e02` | `TestAllowHosts` bracket cases (`[::1`, `[localhost]:80`, `[127.0.0.1]:5580`, `[::1.]`; red on the old `Trim`) | `FuzzAllowHosts` (180 s clean after the last fix), every hit's seed in `f.Add`. Hits: `[::1` (code), `[127.0.0.0]:` (code), `[::1.]` (code), `[::1%00000]` and `[::1]:A` (the oracle: a zone and a port text name loopback) — a bracketed Host is now an IPv6 literal as written |
| SR-P1-cfg-14 | fixed: `trustMode` checks `--trust` before the listener whenever `--controller` or a `--trust` is given; warning names the `--trust` it wins over | `98d4094` | `TestRunRefuses` `--trust bogus` cases (red with the early check removed) | the test |
| SR-P1-adpt-110 (decision 28) | fixed (B's part): `docs/protocol.md` compatibility statement and the table row ("not implemented here"), changelog line; the refusal text is A's | `f8ccf57` | — | — |
| SR-P1-gen-111 | fixed: one helper `bitmapMember` for the tables and `schema.json`; `x-bitmap-bits` = first bit, new `x-bitmap-widths`; regenerated | `d936bd4`, `36002ec` | `TestBitmapBitsMatchTables` (red: `0102_OperationalStatusBitmap: bits map[Global:0 Lift:1 Tilt:2]`; now in `protocol/schema`, `internal/arch` keeps `internal/gen` a leaf) | the test (every bitmap against the tables) + `TestCommittedOutputIsCurrent` |
| SR-P1-err-112 | fixed: `end` returns reset ⊕ stop errors; `Delete` answers the error, keeps the entry listed without a source and its store, a Delete again resets the stopped node (`unreset`); a rollback whose stop fails keeps the store | `d3cdb66` | `TestDeleteResetFailed` (red: `Delete with a failing reset: <nil>`) | the test (`resetNode` seam) |
| SR-P1-conc-113 | fixed: `teardown` — one 30 s budget from the first deferred stop (camera, controller, nodes), expiry and failed stops logged; `main` drops the signal handler once the first signal arrived | `d3cdb66` | `TestTeardownBudget` (red with the unbounded context: `a hanging node stop outlived the teardown budget`) | the test; the second signal is not tested (process signals; read) |
| SR-P1-cfg-114 | fixed: `checkBridgeConfig` (node limit, widths, surface policies, `node.Config.Validate`) and `openRegistry` (nodes.json) before `listen.Open` | `98d4094` | `TestRunChecksBeforeTheController` (red: `the controller's database was created before the refusal`) | the test. Note: `bridge-credentials.json` (a drawn passcode) is still written before the checks — the passcode is an input of `Validate` |
| SR-P1-adpt-115 | fixed: `trustStore` refuses `ErrMalformed` beside a partial snapshot; allowlist reason in `internal/arch/arch_test.go` updated; go-fabric issue drafted | `98d4094` | `TestTrustStoreMalformedSnapshot` (red with the old `snap == nil` check) | the test (`embeddedSnapshot` seam) |
| SR-P1-gen-116 | fixed: `maxItems` 8192, key's 256-byte bound in its description; generator constants held equal to `bridgeapi` by the test | `d936bd4`, `36002ec` | `TestDeclarationSchemaCaps` (red: `maxItems 0`; now in `internal/daemon`, the served schema against `bridgeapi`'s caps) | the test |
| SR-P1-api-117 | fixed: `fabricui.NewEvents()` and the parameter gone (nil `Events`, go-fabric-ui's default: the default node's entry events then serve, `fabricui/handler.go:295-297`) | `98d4094` | — (build) | — |
| SR-P1-api-118 | fixed: `JSONSchema`/`DeclarationSchema` `bytes.Clone`, `Clusters` `slices.Clone` (pointees documented read-only), `GlobalAttributeID` folds case, `ResponseByName` removed (changelog Removed) | `d936bd4` | `TestLookupHandsOutCopies`, `TestGlobalAttributeIDFoldsCase` | the tests |
| SR-P1-cite-119 | fixed: `:1781 at 0bd06f22` | `d936bd4` | — | — |
| SR-P1-doc-120 | fixed: package doc names `/bridge` as served | `d3cdb66` | — | — |
| SR-P1-brdg-81 (decision 27, docs part) | `docs/protocol.md` Patches: the interim line on nullable values (from the verifier's V5); the issue is A's | `f8ccf57` | — | — |

## Needs A's paths (for the coordinator)

- **SR-P1-err-06 / err-45, the wire mapping.** The store now separates the
  two (`isInvalidSetting`, `controllerapi/settings.go`). Needed in A's files:
  - `controllerapi/cmd_server.go` `cmdSetWifiCredentials` (`:123-124` at
    `fc967a5`):
    ```go
    if err := s.cfg.setWifi(credentialID(a.ID), *a.SSID, creds); err != nil {
        if isInvalidSetting(err) {
            return nil, invalidArgs(c.req.Command, "%v", err)
        }
        return nil, protocol.Errorf(protocol.UnknownError, "%s: %v", c.req.Command, err)
    }
    ```
    and the same `UnknownError` for a save error of `setThread`,
    `removeWifi`, `removeThread`, `setLabel` where they map errors.
  - `controllerapi/host.go` `SetWiFiCredential` (`:78-80`): wrap
    `ErrInvalidCredential` only when `isInvalidSetting(err)`, else return
    `err` unwrapped (the pages answer 500, not 400).
  - Red test (A's side): a read-only storage directory,
    `set_wifi_credentials` answers `UnknownError` and `get_all_credentials`
    is unchanged.
- **Makefile** (neither list): one line, `FuzzAllowHosts` in `fuzz-smoke`,
  committed in `df8a9ca`.

## Issue drafts

### go-fabric: `PairOptions.SearchTimeout` — a caller-chosen bound on the search alone (SR-P1-wire-01)

- **Why.** go-fabric-server's `/ws` `commission_with_code` takes
  `discovery_timeout_s`, which matterjs-server passes as the
  commissioning's `discoveryTimeout` only
  (`packages/ws-controller/src/server/WebSocketControllerHandler.ts:1313`,
  `:1351` at `0bd06f22`). With `Controller.Pair` the host can bound the
  search only through `ctx`, and a deadline on `ctx` also bounds PASE,
  attestation, network provisioning and CASE: a device found late in a
  short timeout is cut while commissioned, fail-safe armed — exactly what
  `controller/controller.go:1231-1233` (v0.32.0) warns about ("a deadline
  around the whole pairing would cut the commissioning of a device that
  was found — over BLE onto Thread the step-18 reconnect alone may take
  minutes").
- **Sources (v0.32.0).** `controller/controller.go:92-100`
  (`DefaultPairTimeout`, one minute, only for a ctx without deadline;
  matter.js's `commissionNode` sets no overall deadline,
  `CommissioningController.ts:465-511` at `db021da0`, only the discovery's
  timeout, `CommissioningDiscovery.ts:40-45`), `:1083` (`PairOptions`),
  `:1136-1151` (`CommissionTimeout`, after the search), `:1229-1238`
  (`searchTimeout` = `DefaultPairTimeout` iff ctx has no deadline).
  matter.js at `parity/schema.json` `matter.sourceCommit`
  `db91886cbe742f28d2d6ae513dfc33988436bf02`: re-read the two matter.js
  lines there.
- **Scope / facade.** `PairOptions.SearchTimeout time.Duration`: when
  positive, bounds the search (DNS-SD and BLE) on the controller's clock
  independently of ctx; zero keeps today's rule (`DefaultPairTimeout` for a
  ctx without deadline). `PairDiscovered`/`Address` unaffected.
- **Parity tests.** matter.js `discoveryTimeout` behaviour: a device that
  answers after the bound → `ErrNoDevice`; one that answers before it and
  commissions for longer than the bound → success.
- **by_design.md row.** None expected (matter.js has the same split); if
  the clock semantics differ, a row.
- **Acceptance.** The two tests above with a fake clock; `CommissionTimeout`
  and `SearchTimeout` compose (search bound, then commission bound).
- **Stays here.** go-fabric-server passes `discovery_timeout_s` as
  `SearchTimeout`, drops its whole-commissioning `commissionContext`
  deadline for `commission_with_code` and `commission_on_network`
  (follow-up issue here), and removes the `docs/protocol.md` difference.
- **Open.** Whether the bound should also cover a BLE scan of
  `PairOptions.BLE` (matter.js: yes, one discovery).

### go-fabric: a one-call development trust store (SR-P1-adpt-115)

- **Why.** go-fabric-server builds `--trust development` (and
  `--enable-test-net-dcl`) itself from `controller/dcl/snapshot.Embedded()`
  and `attestation.Trust(attestation.Development, snap, nil)` — the only
  reason its architecture test allows the import of
  `controller/dcl/snapshot` below the facade. Production has the one-call
  `controller.ProductionTrust()` (`controller/open.go:55-74` at v0.32.0,
  which also refuses a partial snapshot beside `snapshot.ErrMalformed`).
- **Facade shape.** `controller.DevelopmentTrust() (attestation.PAAStore, error)`
  beside `ProductionTrust`, or `controller.Trust(mode attestation.TrustMode)`
  covering both: the embedded snapshot, the CSA test PAAs, the same
  `ErrMalformed` rule as production.
- **Parity.** Mirrors matter.js's `DclCertificateService` with
  `fetchTestCertificates` (`packages/protocol/src/dcl/DclCertificateService.ts:304`,
  `:330` at `db021da0`, as `open.go:60-63` cites it).
- **Acceptance.** A malformed embedded snapshot refuses in both modes;
  `AcceptsTestCertificates()` true for development only.
- **Stays here.** `internal/daemon/run.go` `trustStore` calls the facade;
  `controller/dcl/snapshot` leaves the allowlist (the `dclVendors` use of
  `snapshot.Vendors` in `controllerapi/cmd_acl.go` then needs its own
  answer: a vendor-names facade, or the allowlist entry stays for it).
- **Open.** Whether `snapshot.Vendors` should get a controller-level facade
  in the same issue.

### go-fabric-ui: an admin credential for the pages' token mode (SR-P1-auth-11, decision 26)

- **Why.** In token mode (`Options.Admin` nil) the handler issues a
  per-process token and hands it to every reader of the open status
  answers (`fabricui/options.go:220-230`, `handlers_node.go:155`
  `csrf_token`, `handlers_controller.go:427-433` at v0.17.0), so whoever
  reaches the pages is their admin — pairing codes, erase, the controller's
  admin routes. On a loopback `--web` that is every local process, which
  go-fabric-server's threat model does not trust (decision 8); the server
  now refuses `--web-admin` unless `--web-admin-unauthenticated` accepts it.
- **Shape.** A host-supplied admin secret (`Options.AdminSecret` or an
  `Admin` helper over a bearer secret): the page asks for it once (a login
  form, kept in `sessionStorage`), sends it as a header, and the status
  answers no longer carry a usable token. The host supplies its API token
  (one secret on every surface, decisions 8 and 16).
- **Acceptance.** Without the secret every admin route is 403 and the open
  answers carry no credential; with it the page works as in token mode
  today; the secret is in no log and no open answer.
- **Stays here.** go-fabric-server passes its `--token` as the pages'
  secret and drops `--web-admin-unauthenticated`'s need on loopback
  (follow-up issue here), joining decision 22's ui issue.
- **Open.** Cookie versus header; the CSRF shape for a browser form.

## Guards (B's paths; A's in-flight red test `TestBackpressureDoesNotBlockTheHalf` skipped)

Run at HEAD `0f09e02` (A's work committed, tree clean apart from the hit
below); `make build vet`, `go test -count=1 ./...`, `make lint`,
`go test -race ./...`, `GOARCH=386 go vet/test ./...`, `make fuzz-smoke`
(`FUZZTIME` 10000x); A's in-flight red test skipped while it was red.

- build vet: exit 0
- test: exit 0
- lint: exit 0
- race: exit 0
- test-386: exit 0
- fuzz-smoke: exit 2 — **`FuzzDecodeDeclaration` (bridgeapi, A's path)
  hangs** on its seed `bridgeapi/testdata/fuzz/FuzzDecodeDeclaration/2376ac1953796811`
  (left untracked; `go test -run=FuzzDecodeDeclaration/2376ac1953796811
  ./bridgeapi/` does not return in 120 s). Every target before it (B's
  `FuzzAllowHosts`, the protocol, controllerapi and daemon targets) passed;
  `FuzzDecodePatch` after it did not run. For A / the coordinator.
- Earlier runs: `FuzzAllowHosts` found five forms (row test-13), fixed in
  `df8a9ca`/`0f09e02`; 180 s clean at the end. `make cover-check`,
  `vuln licenses secrets`, `release`, `docker`, `addon-image` and
  `compat-python` not run (not in the brief's set for B; `/ws` moved —
  `compat-python` is the coordinator's before the PR).
