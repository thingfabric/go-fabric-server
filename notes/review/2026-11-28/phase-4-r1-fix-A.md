# Phase 4, run-1 fix wave — implementer A (Go code, tests, Go-side guards, docs, changelog)

Branch `review/p4`, base `cb2ecb1` (after B's `a9fd426..2598c6f`). Brief
`notes/briefs/2026-12-04-p4-r1-fix.md` § A. Only A's paths staged.

## Per row

| Row | Commit | Guard | Bite line |
| --- | --- | --- | --- |
| SR-P4-bound-83 (decision 54) | `ea87dba`, `969a21e` | `protocol.TestServeRequestBudget` (deterministic: budget 3000 B, frames 1000 B, handlers held: 3 run, 4 read), `TestServeAdmitsOneLargeFrame`, `TestServeEndsWithTheSendPath`; per half `TestQueuedRequestsWithinBudget` in `bridgeapi` (16 `set` of 4 MiB behind `declMu`) and `controllerapi` (16 `commission_on_network` of 4 MiB waiting on discovery), budget 8 MiB via `Options.Conn.RequestBudget` | Budget lifted (`limit: 1 << 40`, measured with the first shape, 12 frames): `/bridge` `heap 48 MiB above the baseline, want at most 20 MiB`; `/ws` the same; `TestServeRequestBudget` `timed out waiting for three calls`. With the budget: 8 MiB above the baseline on both halves |
| SR-P4-adpt-40, -test-41, -api-47 (decision 56) | `ea3e682` | `controllerapi.TestCommissionOptionsReachTheBackend`: a recording `Backend` (`envOptions.backend`) asserts `SearchTimeout` (given 2 s / absent = `DefaultPairTimeout`) and `CommissionTimeout = CommissionBackstop` for `commission_with_code`, `PairDiscovered` with the backstop for `commission_on_network`, and `PairOptions().CommissionTimeout`; `TestCommissionFailures` gains V4's `11111111` → `InvalidArguments` `invalid-payload` | Backstop removed from `pairOptions()`: four failures (`commission_with_code 0/1`, `commission_on_network`, `the pages' template: CommissionTimeout 0s, want the backstop 15m0s`); at the baseline `PairDiscovered` is never reached |
| SR-P4-brdg-80 | `6d37ed1` | `bridgeapi.TestResultResponseFreshPerAttempt` (V8/V9's GetWeekDaySchedule through `cmdResult`) | Red at the baseline per B's `TestP4BStaleResponse` (`stale DaysMask 1`); now each result decodes into its own value (`kit.responseDecoder`) |
| SR-P4-brdg-81 | `6d37ed1` | `TestResultAbsentResponse`: over every handled command, absent / `null` / `{}` refused alike; `ok` without `response` → `InvalidArguments`, event pending | Old `nil` return restored: `ContentLauncher.LaunchContent: absent <nil>, null <nil>, {} … Status is required` (and others) |
| SR-P4-data-82 | `6d37ed1` | `FuzzDecodeDeclaration` property (what `uniqueKeys` accepts has no two `EqualFold` names in one object), V8's two documents as seeds; `TestDuplicateKeysRefused` gains them plus a Kelvin-sign spelling | Against the old exact compare the seed `{"devices":[…],"Devices":[]}` fails the property; `foldKey` folds by the simple-folding orbit (EqualFold-exact) |
| SR-P4-bound-84 | `6d37ed1` | `TestResultDecodedOutsideTheLock`: the `decodeResult` seam calls `s.mu.TryLock()` during the decode, counts decodes (1) | At the baseline the decode ran under `s.mu` (B's `TestP4BDecodeUnderLock`: lock waited 4.66 s); the hook now takes `outcome.response`, no second decode |
| SR-P4-test-87 | `6d37ed1` | `TestRetainedForgetFailures`: `aggregatorRetained` / `aggregatorForget` seams; each failure answers `UnknownError` naming it, the document is applied, the next `declare` removes `b` | New path, no prior test |
| SR-P4-doc-86 | `6d37ed1` | none (docs) | `docs/protocol.md`: host status / cluster status reach the controller, TIMEOUT for the deadline, FAILURE otherwise; "logged" gone |
| SR-P4-adpt-85 | `6d37ed1` | none (comment) | `internal/arch` exception names every `cluster/spec` symbol by gap; addition for go-fabric#674 below |
| SR-P4-conc-44 | `add49d5` | `controllerapi.TestLabelChangesSerialised` (seam `labelStored`, 0–9 ms between store and fabric; 100 pairs; store = fabric) | `applyMu` removed: `round 0: server.json "X0", fabric "Y0"` |
| SR-P4-conc-45 | `add49d5` | `TestTestNodeRemovedOnce` (seam `testNodeFound` holds both removals after their lookup) | Re-check removed: `round 0: 2 of two concurrent remove_node calls removed the node, want 1` |
| SR-P4-conc-110 | `586bb33` | `daemon.TestStopBoundedWhileAnEraseRuns` (V12; a reset that honours its context and one that hangs), `TestLockWithin` | `lockWithin` and the `l.done` cancel removed: `h.stop under a 200ms teardown budget took 3.02s` (both cases) |
| SR-P4-err-111 | `586bb33` | `TestRunServeFailureShutsDown` (`serveAPI` seam fails the listener under a connected `/ws` client) | `return err` restored: `no server_shutdown after the listener failed` |
| SR-P4-gen-113 | `9559d32` | `protocol/schema.TestSecretInJSONSchema` over every secret attribute in both schemas | Before `make generate`: `declaration.schema.json DoorLock.AliroGroupResolvingKey` without `x-secret` |
| SR-P4-doc-06, -doc-07, -doc-10, -doc-115 | `85e45df` | none (comments, docs) | doc-115 with `node/commissioning.go:399-400` at v0.33.0, `citecheck -update` (+1 range) |
| #85 (decision 50) | `056786b` | `internal/sealfile.TestSealedFile` (its key, previous key → rewrite, no key, another key, another file's name, clear, unknown version); `controllerapi.TestSettingsSealedAtRest` (migration at `Start`, round trip, no key, another key, rotation); `daemon.TestSealedRegistry` (no key = unchanged, migration, round trip, no key / another key with the explained message, rotation) | New feature; the "no key = unchanged" cases and every existing settings/registry test read clear JSON |
| Paperwork | all; `056786b` | changelog `Unreleased` lines for every row above and B's hand-off (#84, masked proxies, `:latest`, tooling) | — |

## Guards (HEAD `969a21e`)

Run at `056786b`, then `make ci` and `make race` again with `969a21e`'s
change (the only change after it, two test files).

- `make ci` (`056786b`): exit 0; again with `969a21e`: exit 0
- `make race` (`056786b`): exit 2 — `TestQueuedRequestsWithinBudget`
  (`/bridge`) `heap 21 MiB above the baseline, want at most 20 MiB` under
  the race detector; bound widened in `969a21e` (16 frames, budget + two
  frames + 8 MiB); `make race` at `969a21e`: exit 0
- `make test-386`: exit 0
- `make cover-check`: exit 2 — only `internal/sealfile 89.3% has no floor`
  (B's coverfloor rule; the line is below); every other package above its
  floor (bridgeapi 90.5, controllerapi 85.4, internal/daemon 90.3,
  protocol 95.6, protocol/schema 87.0)
- `make fuzz-smoke`: exit 0
- `make vuln licenses secrets`: exit 0
- `make compat-python COMPAT_REQUIRE_HA_PATH=1` with `COMPAT_BRIDGE=1`
  (venv-server-compat): exit 0, `13 passed` (without `COMPAT_BRIDGE=1` the
  HA-path check fails by design: `12 passed, 1 skipped`)
- `go run ./script/citecheck`: `567 citations read` (459 ranges)
- Not run: `make docker`, `make addon-image` (disk; brief), `make release`

## Differences from the brief

- **bound-83: the shared loop is `protocol.Conn.Serve`**, a method on the
  send path's `Conn` (the brief's "`protocol.Conn`"); both halves' `run`
  now only send `server_info` and call it. `MaxInFlight` stays the halves'
  option, passed in; the budget is `ConnOptions.RequestBudget` (reached as
  `Options.Conn.RequestBudget`, the tests' knob). The guard per half is the
  heap probe with 4 MiB frames (≈1.5 s each) beside the deterministic
  `protocol` test, which pins the rule itself.
- **adpt-40: the passcode is not checked up front.** `setup.IsValidPasscode`
  is in `secure/setup`, below the facades (`internal/arch`); no facade
  exposes a passcode check. Not worked around: an invalid passcode is
  refused by `PairDiscovered` once the device is found, and
  `commissionError` maps `controller.ErrConfiguration` to
  `InvalidArguments` / `invalid-payload` (V4's case is the regression).
  `docs/protocol.md` says so. Facade issue drafted below. Note: the mapping
  also covers go-fabric's other `ErrConfiguration` cases of a pairing
  (BLE without a network, a closed controller).
- **conc-45 answers `NodeNotExists`** to the losing removal (matterjs-server
  answers a missing node so), not a silent success.
- **#85: rotation is `--seal-key-previous-file`**, the flag the daemon has;
  there is no `--seal-rotate`.
- **#85: when a clear file is sealed.** Not at read: `server.json` is
  sealed at `controllerapi.Server.Start` (after `controller.New` opened the
  database under the key), `nodes.json` after the default node's store
  opened (`reg.sealAtRest`). Sealing at read would put a file under a key
  this start just created, which `seal.explain` removes again when the
  database then refuses it — the file would be lost with it. A sealed
  `nodes.json` waits in `openRegistry` (before the listener) and opens in
  `reg.unseal` right after `openSealing`.
- **#85: a new package `internal/sealfile`** (layer entry added in
  `internal/arch`); it needs a coverfloor line (B's path), below.
- **#85 and the add-on's `/data/sealed` mark:** nothing changes what
  "sealed" means for the databases; with a key `server.json` and
  `nodes.json` are sealed too, and without the key a sealed one refuses the
  start (`the database is sealed: set --seal-key-file to its key`, the
  file's path in the error), so the add-on's refusals (option off / key
  missing with the mark) stay consistent.
- `controllerOptions` takes the sealing (`ble_test.go`, `proxy_test.go`
  call sites updated).
- A changelog `Unreleased` line for decision 49's backstop was rewritten
  (unreleased, so not a historical record).

## For the other implementer / the coordinator

- **coverfloor (B's path):** `script/coverfloor/floors.txt` needs a line for
  the new package, `internal/sealfile 87` (`make cover` measured 89.3 %, the
  floor is measured minus 2); until then `make cover-check` fails on it.
- **Comment for thingfabric/go-fabric#674 (adpt-85):**
  > The acceptance "bridgeapi encodes and decodes through specjson without
  > importing cluster/spec" needs more than a field lookup by id. Besides
  > `spec.Lookup`, the `spec.Cluster` walk (`Attribute`, `Command`,
  > `Commands`, `spec.Request`/`spec.Response`), `spec.AttributeField`,
  > `spec.CommandField` and `*spec.Field` (covered by this issue), a host
  > uses value operations: `spec.DecodeAttribute` + `spec.Convert` (a patch
  > member's node into the Patch field's element type,
  > go-fabric-server `bridgeapi/kit.go`), `spec.Stored` (a State value into
  > the stored form `node.AttributeValue.JSON` renders) and the interface
  > `spec.Encodable` (a generated payload `specjson.Marshal` takes). Proposed
  > scope addition: a by-id attribute value codec for hosts —
  > `specjson.UnmarshalAttribute(cluster, attribute uint32, data []byte, dst any) error`
  > into the Patch's field type and `specjson.MarshalAttribute(cluster,
  > attribute uint32, v any) ([]byte, error)` from a State value — and an
  > `Encodable` re-export (or `specjson.Marshal` taking `any`). Acceptance
  > unchanged; the server's `internal/arch` exception ends when both parts
  > are in specjson.
- **Draft go-fabric issue: a passcode check on the facade.**
  > *Why:* go-fabric-server's `commission_on_network` commissions through
  > `Controller.PairDiscovered`, which refuses an invalid setup passcode
  > (`setup.IsValidPasscode`, `controller/controller.go:1298-1300` at
  > v0.33.0) only after the host's discovery found the device. A host wants
  > to refuse the request's argument before it searches (up to the
  > discovery timeout), as it refuses a pairing code with
  > `controller.ParsePairingCode` up front. `secure/setup` is below the
  > facades. *Shape:* `controller.IsValidPasscode(uint32) bool` (or
  > `ValidatePasscode(uint32) error` wrapping `ErrConfiguration`), the same
  > rule as `setup.IsValidPasscode` (matter.js `PairingCodeSchema.ts:160-178`,
  > as its parity test cites). *Acceptance:* the facade function agrees with
  > `setup.IsValidPasscode` over its parity vectors. *Stays in the server:*
  > the `InvalidArguments` answer and the `docs/protocol.md` difference.
- **Decision 49 / go-fabric#675:** the code no longer depends on #675; the
  coordinator closes it with the comment of decision 56.
- `docs/addon.md`'s stop section (no owner in the brief) could carry the
  cfg-116 line B wrote in `addon/DOCS.md`.

## Questions

1. **`bridge-credentials.json`** (the first node's drawn passcode, mode
   0600) stays in clear; decision 50 names only `server.json` and
   `nodes.json`. Seal it as well with the same envelope?
2. **The passcode facade issue** above: file it, or accept the refusal
   after the search?

## Round 2 (decisions 52, 58, 60, 61; base `365d565`)

| Item | Commit | Guard | Bite line |
| --- | --- | --- | --- |
| #97 (decisions 52, 58): go-fabric-ui v0.17.0 → v0.18.0, the API token as `fabricui.Options.AdminSecret` | `4a79793` | `daemon.TestWebAdminSecret` (token mode with a token: admin route 403 without and with a wrong secret, 200 with it; status `admin_secret`, no `csrf_token`; host secrets with the `/ws` URL and token only to the request with the secret); `TestRunRefusesExposure` (a token with a space and `--web-admin` refused, `outside visible ASCII`, the token in no message); `checkWebAdmin` accepts `--web-admin` with `--token` / `--token-file` on loopback and beyond; `TestWarnWebAdmin` (no `admin_unauthenticated` warning with a token) | Before the change: `the API token: 403 … forbidden`; the bad token refused for the missing credential instead (`--web-admin on --web 127.0.0.1:0 without a credential`); `warned true` twice |
| Decision 61: `bridge-credentials.json` sealed | `4a79793` | `TestSealedBridgeCredentials` (drawn under a key → sealed; clear → reseal; round trip; no key `ErrNoKey`; another key `ErrWrongKey`; rotation → reseal), `TestRunSealsBridgeCredentials` (through `Run`: sealed after the first sealed start, a start without the key refused naming `--seal-key-file`, a rotation keeps the passcode) | Against the round-1 code the file stayed clear (`after the first sealed start: {"passcode":…}`) |
| Decision 60: `--seal-key-previous-remove` | `4a79793`, `5aea57b` (add-on) | `TestSealKeyPreviousRemove` (removed with the flag; kept on a reseal seam failure `ErrScrubIncomplete` and on a registry node that did not start, with the reason; never without the flag; refused without `--seal-key-previous-file`; from `FABRIC_SERVER_SEAL_KEY_PREVIOUS_REMOVE`); `TestRunSealsBridgeCredentials` (the previous key file gone after a rotation through `Run`); `test/addon/run_test.sh` case 14 asserts `FABRIC_SERVER_SEAL_KEY_PREVIOUS_REMOVE=true`, case 18 its absence without a previous key | `s.keep` removed from the scrub-owed path: `a reseal with the scrub owed: removed true` |

### Guards (round 2)

Run on the tree of `4a79793` + `5aea57b` (committed after the run, no
change between; HEAD then `5aea57b`):

- `make ci`: exit 0
- `make race`: exit 0
- `make test-386`: exit 0
- `make cover-check`: exit 0 (the `internal/sealfile 87` floor in)
- `make fuzz-smoke`: exit 0
- `make vuln licenses secrets`: exit 0
- `make compat-python` with `COMPAT_BRIDGE=1 COMPAT_REQUIRE_HA_PATH=1`: exit 0, `13 passed`
- `make test-addon`: `17 cases` (in `make ci`); `make shellcheck`: not installed here, skipped
- Not run: `make docker`, `make addon-image`, `make release` (disk)

### Differences from the brief (round 2)

- **`--web-admin` with a token needs no acceptance anywhere, not only on
  loopback.** The refusal said "without a credential"; with the API token
  the pages have the API's credential, and the API itself accepts a TCP
  listener beyond loopback with that token over plain `ws://`. Kept
  refusals: `--web-admin` without a token (drawn token in an open answer)
  on every `--web`; a shared `--web-admin-source` (loopback, unspecified, a
  host address: a source address is no credential there); a shared
  `--web-proxy-source`; both admin modes at once. With a token,
  `--web-admin-unauthenticated` beside `--web-admin` has no effect
  (`fabricserver.web.admin_unauthenticated_unused`, info).
- **The visible-ASCII check applies where the pages use the token**
  (`--web` with `--web-admin`), not to every token: an API-only token with
  a space keeps working. The token `--token-file` creates is hex.
- **Where the kept passcode is read.** A clear `bridge-credentials.json` is
  still read before the node-config checks (`checkBridgeConfig` needs the
  passcode); a sealed one waits for the key (after `openSealing`), and
  `checkBridgeConfig` then validates the rest with a stand-in passcode
  drawn by go-fabric's `node.NewCommissioningCredentials`; the node's start
  validates the kept one. A file in clear is sealed once the default node's
  store opened, as `nodes.json`.
- **The previous key is also kept when a registry node does not start**
  (`startAll` returns the keys): its store did not open under the new key.
- `make shellcheck` printed `shellcheck not installed: skipped here`; the
  `run.sh` change is one `export` line (the lint job runs shellcheck).
- `addon/DOCS.md` step 5 changed (the add-on removes `seal.key.previous`
  itself; a store not rotated cleanly keeps it, with the log line); the
  translations' rotation text stays true and is unchanged. No add-on doc
  mentioned `--web-admin-unauthenticated`.
- `make licenses-update` / `make licenses`: no change for go-fabric-ui
  v0.18.0 (same licence, same notices).

### Questions (round 2)

1. With `--web-admin` and a token the daemon no longer refuses a
   non-loopback `--web` (plain HTTP, the token on the wire as the API's own
   `ws://`). Should a non-loopback `--web` with the secret still need an
   explicit acceptance, or a TLS proxy note only (as now)?

## Round 3

The pre-merge read's ten findings (`held/phase-4-r1-premerge.md`), on
`8accb1e`; one commit, `f4ff8bc`. Each guard was red before its fix (the
bite lines below, from the fix reverted in the worktree and restored).

| Finding | Guard | Bite line (fix reverted) |
| --- | --- | --- |
| seal-190 (blocker) | `TestRunRotationKeepsOffHalfKey` (the reader's probe through `Run`: sealed start with the bridge; rotation with `Bridge:false` + remove keeps `seal.key` and logs `previous_kept` naming `bridge.db did not open` and `bridge-credentials.json is not under`; next start with the bridge and the file finishes and removes it; then a start on the new key alone works); `TestSealKeyPreviousRemove` (a store not opened, a settings file under the previous key) | `sealkey_test.go:769: the previous key file after a rotation with the bridge half off: stat …/seal.key: no such file or directory`; `sealkey_test.go:610: a store this start did not open: removed true` |
| auth-191 | `TestWarnPlainToken` (`fabricserver.api.plain_ws` for a non-loopback TCP `/ws` with a token; `fabricserver.web.plain_http` for `--web` beyond loopback in token mode; none on loopback, a Unix socket, without a token, without `--web-admin`; TLS advised; the token in no line) | build red (`undefined: warnPlainToken`) |
| adpt-192 | `TestCommissionConfigurationErrors` (a backend failing with go-fabric's closed-controller, no-address, bad-address and BLE-without-network `ErrConfiguration`: `commission_on_network` and `commission_with_code` answer 1 `other`; the passcode refusal with a refused passcode answers 8 `invalid-payload`); `TestCommissionFailures` (the real `PairDiscovered`, 11111111 → 8) | `commands_test.go:675: want error 1 ("the controller is closed"), got 8 "Commissioning refused: controller: configuration: the controller is closed"` |
| test-193 | `controllerapi.TestStartSealsSettings` (clear after `New`, sealed after `Start`, through the harness); `TestRunSealsBridgeCredentials` reads `nodes.json` after the first sealed start | `sealstart_test.go:53: server.json after Start: {` (call in `Start` removed); `sealkey_test.go:669: nodes.json after the first sealed start: {"nodes":[]}` (`reg.sealAtRest` removed) |
| doc-194 | — | changelog `:68-69` and `:473` rewritten (host secrets "with an API token, to a request carrying it"; the stop "without an API token"; "behind the API token only in `--web-admin` with one") |
| test-195 | `TestRunRefusesExposure` wants `--web-admin: the API token has a byte outside visible ASCII at offset 6` | `guard_test.go:114: {… Token:secret with spaces inside …}` (`checkAdminSecret` call removed) |
| data-196 | `TestFoldKeyAgreesWithEqualFold` (every rune against its fold, lower, upper and title case, alone and after an ASCII letter); `FuzzFoldKey` (property against `strings.EqualFold`, in `make fuzz-smoke`) | `dupkeys_internal_test.go:170: İ folds with I: "i" "i"`; `FuzzFoldKey/seed#2: "İ" "I": foldKey "i" "i", EqualFold false` |
| doc-197 | — | `script/run.sh` comment: the daemon removes the file on request, keeps it otherwise |
| doc-198 | — | `docs/protocol.md`: about 64 MiB, naming the reader's frame (as `api.go` / `serve.go`) |
| seal-199 | `TestRunRefusesThirdKeySettings` (through `Run`: `server.json` under a third key → `ErrWrongKey`, the `controllerReseal` seam never called) | `sealkey_test.go:821: fabric-server.db was resealed before server.json was refused` |

### The shape of 190

**Check and keep, not reseal everything.** `removePrevious` checks
`--storage-path` itself:

- **Store files.** Every `*.db` file must have opened under the current
  key in this start. `storeOpened` is recorded after `controller.New` and
  after each `node.New`.
- **Settings files.** Every sealed settings file (`server.json`,
  `nodes.json`, `bridge-credentials.json`) must open with
  `sealfile.Keys{Current}` alone.

Anything else keeps the file. The start logs `previous_kept` with every
reason, and the next start with the file finishes the rotation.

Why this shape and not "reseal everything regardless of the halves":

- **A reseal proves nothing.** `controller.Reseal` and `node.Reseal`
  answer `ErrUnseal` alike for a store already under the new key, a
  never-sealed store with a secret in clear, and a store under neither key
  (`controller/reseal.go:29-31`). Only an open under the new key proves a
  store, and opening a half's stores is starting that half.
- **So reseal-all could still lose a key.** A store under a third key, or
  one whose reseal half-failed, would pass unnoticed and the key would be
  deleted.
- **Check-and-keep cannot lose a key.** It deletes only what it has
  proven is no longer needed, and it is conservative: a stray `*.db`, or
  a never-sealed store of a half that is off, also keeps the file.
- **The cost is a slower rotation.** With the bridge off, the add-on keeps
  `seal.key.previous` until a start with the bridge. `addon/DOCS.md` and
  `docs/operations.md` say so.

### Guards (round 3)

First run on the committed tree of `fb9e39e`; `f4ff8bc` is the same
commit amended with the gitleaks fix below.

| Guard | Result |
| --- | --- |
| `make ci` | exit 0; run again on `f4ff8bc`, exit 0 |
| `make race` | exit 0 |
| `make test-386` | exit 0 |
| `make cover-check` | exit 0 |
| `make fuzz-smoke` | exit 0, `FuzzFoldKey` included |
| `make vuln licenses secrets` | vuln and licenses clean; secrets exit 2 on `fb9e39e`, `no leaks found` on `f4ff8bc` (below) |
| `make compat-python` (`COMPAT_BRIDGE=1 COMPAT_REQUIRE_HA_PATH=1`) | exit 0, `13 passed` |
| `make test-addon` | green (in `make ci`) |
| `make shellcheck` | not installed here, skipped (the lint job runs it) |
| `make docker`, `make addon-image`, `make release` | not run (disk) |

**Secrets.** gitleaks in git mode scans the committed history. The
round-2 run went before `7f1a291` was committed, so it never saw that
commit. This round, gitleaks flagged six made-up test tokens: five in
`7f1a291` (round 2) and one in `fb9e39e`. The fix:

- the tree's fixtures are now low-entropy (`t0k3n…`, `wr0ng…`);
- `fb9e39e` was amended into `53f396c`, so its own finding is gone;
- a new `.gitleaksignore` names the five fingerprints of `7f1a291`.

`7f1a291` sits under `7799770` and `31683e0`, so I did not rewrite it.
The ignore file is not needed once the pull request is squashed.

### Differences from the brief (round 3)

- **adpt-192 keeps the refusal after the search (decision 62).** go-fabric
  has no passcode sentinel at v0.33.0: `PairDiscovered` returns
  `ErrConfiguration: invalid passcode` (`controller/controller.go:1298-1300`).
  - **How the server tells it apart.** `invalidPasscode` answers 8 only
    when all three hold:
    - the error is an `ErrConfiguration`;
    - the server is not closing;
    - go-fabric's own rule refuses the passcode. That rule is
      `node.ValidateSetupPIN` (`node/facade.go:192-200` at v0.33.0), the
      same set as `setup.IsValidPasscode`.

    Every other `ErrConfiguration` goes through `commissionError` to 1 with
    reason `other`, as matterjs-server's `commissionFailureOf` answers what
    it does not classify (`ControllerCommandHandler.ts:320-346` at
    `0bd06f22`). The citations were added with `citecheck -update`.
  - **For the go-fabric#679 draft:** a typed error for `PairDiscovered`'s
    passcode refusal (`controller.ErrInvalidPasscode`, wrapping
    `ErrConfiguration`), so a host matches it without re-deriving the
    rule. A facade check of the rule already exists: `node.ValidateSetupPIN`.
- **The closed controller answers 1 `other`, as before the round-2
  mapping.** The read said to "answer a closing server as before".
  matterjs-server has no closed-controller case of its own, so `other` is
  its default.
- **The warnings (191) cover every token on a non-loopback TCP `/ws`.**
  That includes the add-on if it listens beyond loopback: decision 63 says
  "both".
- **`FuzzFoldKey` added to `make fuzz-smoke`** (the `Makefile`).
- **`controllerapi.SettingsFile`** is exported: the daemon checks and
  inventories `server.json` by the name the half owns.
- **The `fabric-server.db` check (199) runs on every start with the
  controller, not only in a rotation.** It is cheap: one read of
  `server.json`. A sealed file without a key is refused as before, only
  earlier.
- **The red-first order.** For 190 and 199 the fix and the test were
  written together, then the bite was checked with the fix reverted (table
  above). Every other test was red before its fix.

### Questions (round 3)

1. **Decision 62's premise.** go-fabric v0.33.0 already has a facade
   passcode check, `node.ValidateSetupPIN`, with the same rule as
   `setup.IsValidPasscode`. `commission_on_network` could refuse a bad
   passcode before the search now. Reopen decision 62 and narrow
   go-fabric#679 to the typed error only?
2. **The round-2 secrets claim was wrong.** gitleaks scans committed
   history, and my round-2 run went before `7f1a291` existed. Keep the
   `.gitleaksignore` for `7f1a291`, or have the coordinator rebase to
   clean that commit's fixtures and drop the file?

## Round 4

Decisions 64 and 65, on `1501601` (the old head, recorded before the
rewrite).

### Decision 65: the history rewrite

Done by hand without an interactive rebase:

1. Detached at `365d565`.
2. `7f1a291` cherry-picked with `--no-commit`, its three test files given
   the low-entropy fixtures the tree has carried since round 3, and
   committed with `-C 7f1a291` (same message and author).
3. `7799770` and `31683e0` cherry-picked.
4. `53f396c` cherry-picked with `--no-commit` (merged without conflict),
   `.gitleaksignore` dropped, committed with `-C 53f396c`.
5. `1501601` cherry-picked.
6. `review/p4` moved to the result.

Nothing was pushed.

**Tree check.** `git diff 1501601 b0248b7 --stat` shows only
`.gitleaksignore | 9 -------`. With the decision-64 commit on top,
`git diff 1501601 HEAD --stat` adds only `changelog.md`,
`controllerapi/cmd_commission.go`, `controllerapi/commands_test.go` and
`docs/protocol.md`.

SHA map, every commit since `fe322ae` (unchanged ones keep their SHA):

| Old | New | Commit |
| --- | --- | --- |
| `edb543e` … `365d565` (24 commits) | unchanged | up to the pre-merge brief for run 1 |
| `7f1a291` | `4a79793` | feat(daemon): the API token as the pages' admin secret; bridge-credentials.json sealed; --seal-key-previous-remove |
| `7799770` | `5aea57b` | feat(addon): the daemon removes seal.key.previous after the rotation |
| `31683e0` | `8accb1e` | review(p4): decision 63 |
| `53f396c` | `f4ff8bc` | fix: the pre-merge read's ten findings (without `.gitleaksignore`) |
| `1501601` | `b0248b7` | review(p4): decisions 64–65 |
| — | `e205aa0` | feat(controllerapi): commission_on_network checks the passcode before the search (decision 64) |

**gitleaks.**
- Over the branch (`--log-opts=HEAD`): `no leaks found`.
- `make secrets` (`gitleaks git`, all reachable commits) still reports
  the five old findings of `7f1a291`. No ref contains that commit
  (`git for-each-ref --contains 7f1a291` is empty). It stays reachable
  only through the pre-merge reader's scratch worktree,
  detached at the old `7799770`. I left
  that worktree alone because it is not mine. Once it is removed, or
  moved off the old commits, `make secrets` is clean.

### Decision 64

`commission_on_network` now checks `node.ValidateSetupPIN` right after
the `setup_pin_code` presence check:

- the refusal is `InvalidArguments` with `invalid-payload` and the
  details `Invalid passcode: <go-fabric's text>`, the same shape as
  `Invalid pairing code: …`;
- the value is not in the answer.

**Red test:** `TestCommissionOnNetworkPasscodeFirst`. A recording backend
counts `Discover` and `PairDiscovered`; the passcodes 0, 11111111,
12345678 and 99999999 must each answer 8 with zero calls. Before the
change it failed with:
`commands_test.go:731: want error 8 ("Invalid passcode"), got 8 "Commissioning refused: controller: configuration: invalid passcode"`.

**The post-search recognition (`invalidPasscode`) is kept as it was.**
Its comment now says:
- it is reached only where go-fabric's rule and `node.ValidateSetupPIN`
  disagree;
- it goes at the lift that brings the typed `controller.ErrInvalidPasscode`
  (go-fabric#679).

**Docs:** `docs/protocol.md` drops "checked by `PairDiscovered` once the
device is found" and says "refused before the search". The changelog
entry names decision 64 and #107.

### Guards (round 4)

Run on `e205aa0` (HEAD the same before and after):

| Guard | Result |
| --- | --- |
| `make ci` | exit 0 |
| `make race` | exit 0 |
| `make test-386` | exit 0 |
| `make cover-check` | exit 0 |
| `make fuzz-smoke` | exit 0 |
| `make vuln licenses secrets` | exit 2, from secrets only: `No vulnerabilities found`, licenses clean, then `leaks found: 5`. These are the five findings of the old `7f1a291`, reachable only through the scratch worktree (above). Over the branch (`--log-opts=HEAD`): `no leaks found` |
| `make compat-python` (`COMPAT_BRIDGE=1 COMPAT_REQUIRE_HA_PATH=1`) | exit 0, `13 passed` |
| `make shellcheck` | not installed, skipped |
| `make docker`, `make addon-image`, `make release` | not run (disk) |

### Questions (round 4)

1. Remove or re-point the scratch worktree,
   so that `make secrets` scans no orphaned commit? It is the only
   reason `make secrets` still reports the old `7f1a291` (see above).
