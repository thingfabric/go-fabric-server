# Phase 1 — register

Baseline `fc967a5` (the package pass and the verifier read it). The owner's
decision 25 lifted go-fabric `v0.32.0` and go-fabric-ui `v0.17.0` in their
own pull request (#91) before the fix wave, so the fixes sit on top of
`1f499e2` (origin/main after #91). Units and their reports: S, the security
paths (`phase-1-S.md`, rows 01–14); C, the controller half
(`phase-1-C.md`, rows 40–48); B, the bridge half and the wire
(`phase-1-B.md`, rows 80–92); D, the daemon beyond S, the generator, the
schema lookups, `cmd` and the boundary (`phase-1-D.md`, rows 110–120); the
verifier (`phase-1-verify.md`: verdicts, duplicates struck, its new row
wire-140; its verdicts win). The owner's decisions 25–30 (`decisions.md`)
set the fixes; decision 29 put every confirmed row with a fix into this
wave, lows and notes included. Implementers: A, the wire and the life
cycle (`phase-1-fix-A.md`, rounds 1–3), B, the controller's settings and
commissioning, the daemon, the generator and the docs
(`phase-1-fix-B.md`). The pre-merge read is in `phase-1-premerge.md`.

Counts: 1 high, 2 medium, 18 low, 24 note (45 rows, 3 more struck as
duplicates). 43 fixed (SR-P1-adpt-115 among them, its facade issue
upstream), 2 upstream (thingfabric/go-fabric#664, #666), 0 accepted;
struck: conc-08, err-45, err-92.

| Sev. | fixed | upstream | accepted | rows |
| --- | --- | --- | --- | --- |
| high | 1 | 0 | 0 | 1 |
| medium | 1 | 1 | 0 | 2 |
| low | 17 | 1 | 0 | 18 |
| note | 24 | 0 | 0 | 24 |
| total | 43 | 2 | 0 | 45 |

Every security row of this phase (the backpressure deadlock conc-80, the
Host check's brackets test-13, `--web-admin` on loopback auth-11, the seal
key's sync seal-07, the settings store err-06, the start checks) is fixed
by this branch, so nothing stays held: the unit reports, the verification,
the fix reports and the pre-merge read are published with this pull
request, scrubbed of local paths only.

## Register

| ID | Sev. | Status | Where |
| --- | --- | --- | --- |
| SR-P1-conc-80 | high | fixed: `protocol.ConnOptions.Nodes` is an `*atomic.Int64` each half keeps (`recountLocked`), so the outbox cap takes no lock; both halves stayed answering under a non-reading client | `0bc9452`, docs `3a70965` |
| SR-P1-brdg-81 | medium | upstream: thingfabric/go-fabric#664, a JSON codec of generated values (absent ≠ null) (decision 27); `docs/protocol.md` states the interim; `TestWireNames` on go-fabric's real types (test-82 d) without the nullable case; the server's switch at the lift that carries it | docs `f8ccf57`, `4f9bfcd` |
| SR-P1-wire-40 | medium | fixed: a resolved delta goes out as the absolute time on its clock (type 1 epoch, 0 system), anything else at reception (type 2); per-message against per-peer resolution recorded as a deliberate difference | `27374e8`, docs `f8ccf57` |
| SR-P1-wire-01 | low | upstream: thingfabric/go-fabric#666, `PairOptions.SearchTimeout` (decision 29); the whole-commissioning bound of `discovery_timeout_s` recorded as a difference in `docs/protocol.md` until the lift; no deadline change here without the facade | docs `f8ccf57`, `4f9bfcd` |
| SR-P1-data-02 | low | fixed: `discovery_timeout_s` bounded before it becomes a `time.Duration` | `3de535c` |
| SR-P1-wire-04 | low | fixed: a `filter_type` outside 1–4 commissions without a filter, as matterjs-server | `3de535c`, docs `f8ccf57` |
| SR-P1-err-06 | low | fixed (absorbs err-45): the settings store changes a copy, saves, swaps; a refused value is `InvalidArguments` / `ErrInvalidCredential`, a failed save `UnknownError` / unwrapped | `3de535c`, `5b06938`, `ff808e3` |
| SR-P1-seal-07 | low | fixed: the seal key is created through `createSecret` (file and directory synced) | `d3cdb66` |
| SR-P1-conc-08 | low | struck: duplicate of SR-P1-conc-41 | — |
| SR-P1-cfg-10 | low | fixed: the unit's token file `/var/lib/fabric-server/api_token`, inside its `StateDirectory`; `docs/operations.md` systemd | `f8ccf57` |
| SR-P1-conc-41 | low | fixed (absorbs conc-08): `Shutdown` is a barrier in both halves — a late connection is refused under `s.mu`, the calls in flight end before it returns, a late subscription is closed, a label change after it is refused (`ErrServerClosed`) | `3d35ad0`, docs `3a70965` |
| SR-P1-conc-42 | low | fixed: `interview_node` on a test node stores a copy; a stored `testNode` is never written | `7ddd32e` |
| SR-P1-bound-43 | low | fixed: `interaction_timeout_ms` beyond a `time.Duration` is clamped to the longest one | `27374e8` |
| SR-P1-err-44 | low | fixed: `resync_icd` restores auto-subscribe beyond the request's context after a failed switch-off | `27374e8` |
| SR-P1-err-45 | low | struck: duplicate of SR-P1-err-06 | — |
| SR-P1-test-82 | low | fixed: (a) a command's response, (b) an event pending when the client goes, (c) the conc-80 pair, (d) `TestWireNames` on go-fabric's `MeasurementAccuracyStruct`; d's nullable case stays with brdg-81 | `ac7da5e`, `0bc9452`, `281588a` |
| SR-P1-brdg-83 | low | fixed: the canonical form of a declaration is what it declares (member order, name case) | `5b5e006` |
| SR-P1-bound-84 | low | fixed: declarations decode and build under `declMu` | `5137a51` |
| SR-P1-conc-85 | low | fixed: `declMu` is an `RWMutex`; `set` and `host` wait for a declare, remove or forget | `5137a51` |
| SR-P1-adpt-110 | low | fixed (decision 28): the OTA refusal and `docs/protocol.md:17-20` say OTA is not wired in this server yet; the OTA wiring is its own bundle after the review | `7e28ca3`, docs `f8ccf57`, `3a70965` |
| SR-P1-gen-111 | low | fixed: `x-bitmap-bits` is each member's first bit, new `x-bitmap-widths`, one helper with the tables; regenerated | `d936bd4`, `36002ec` |
| SR-P1-err-112 | low | fixed: a registry `Delete` whose reset or stop fails returns the error and keeps the entry and its store; a second Delete resets the stopped node | `d3cdb66` |
| SR-P1-conc-113 | low | fixed: one 30 s teardown budget for the deferred stops, expiry and failed stops logged; a second signal ends the process | `d3cdb66` |
| SR-P1-cite-03 | note | fixed: `:253-255` / `:257-267` at `0bd06f22`; matterjs-server's refusal text | `3de535c` |
| SR-P1-data-05 | note | fixed: a filter beyond its field's width is refused; recorded as a difference | `3de535c`, docs `f8ccf57` |
| SR-P1-conc-09 | note | fixed: no `os.Remove` of the socket path after the listener's close unlinked it | `98d4094` |
| SR-P1-auth-11 | note | fixed (decision 26): `--web-admin` needs `--web-admin-source` or `--web-admin-unauthenticated` on every `--web`, loopback included, with a start warning; the go-fabric-ui issue for an admin credential of the pages is filed after the merge | `98d4094`, docs `f8ccf57` |
| SR-P1-bound-12 | note | fixed: a failed DCL vendor fetch is remembered for an hour | `df8a9ca` |
| SR-P1-test-13 | note | fixed: `FuzzAllowHosts` joins `make fuzz-smoke`; its hits made a bracketed Host an IPv6 literal as written, every hit a committed seed | `df8a9ca`, `0f09e02` |
| SR-P1-cfg-14 | note | fixed: `--trust` checked before the listener, also with `--enable-test-net-dcl` and without `--controller`; the warning names the `--trust` it wins over | `98d4094` |
| SR-P1-wire-46 | note | fixed: `get_matter_fabrics` without a Fabrics list is `SDKStackError` | `27374e8` |
| SR-P1-err-47 | note | fixed (absorbs err-92): `reply(id, v)` in both halves; the fallback error frame keeps the request's `message_id` | `79ce031` |
| SR-P1-test-48 | note | fixed: the bound, timestamp, shutdown and test-node concurrency tests of bound-43, wire-40, conc-41, conc-42 | `27374e8`, `3de535c`, `3d35ad0`, `7ddd32e` |
| SR-P1-data-86 | note | fixed: a stray `}` or `]` after a frame's object is refused (`protocol.End` in both decoders) | `070a526` |
| SR-P1-brdg-87 | note | fixed: `result` refuses a status or cluster status outside 0–255, the event stays pending | `511f921` |
| SR-P1-err-88 | note | fixed: the node is stored before the half admits clients; `dispatch` answers NodeNotReady before it | `6a48885` |
| SR-P1-err-89 | note | fixed: a value that does not encode is reported and logged (`fabricserver.bridge.encode`) | `281588a`, `51fc8de` |
| SR-P1-data-90 | note | fixed: a member given twice in a declaration or patch is refused; the walk ends at a syntax error (the hang the fuzz seed found, round 2) | `281588a`, `95b4171` |
| SR-P1-api-91 | note | fixed: `DialBridge` joins the node to the URL's path | `5d3bb29` |
| SR-P1-err-92 | note | struck: duplicate of SR-P1-err-47 | — |
| SR-P1-cfg-114 | note | fixed: the default node's configuration and `nodes.json` are checked before the listener and the controller's database | `98d4094` |
| SR-P1-adpt-115 | note | fixed here, facade issue upstream: development trust refuses a malformed snapshot as `ProductionTrust` does; thingfabric/go-fabric#667 for a one-call development trust store, which lets `controller/dcl/snapshot` leave the allowlist | `98d4094` |
| SR-P1-gen-116 | note | fixed: `declaration.schema.json` states `maxItems` 8192 and the key's 256 bytes, held equal to `bridgeapi`'s caps | `d936bd4`, `36002ec` |
| SR-P1-api-117 | note | fixed: the never-published `fabricui.NewEvents()` is gone (nil, go-fabric-ui's default) | `98d4094` |
| SR-P1-api-118 | note | fixed: `JSONSchema`, `DeclarationSchema`, `Clusters` hand out copies; `GlobalAttributeID` folds case; `ResponseByName` removed | `d936bd4` |
| SR-P1-cite-119 | note | fixed: `camelize(commandName)` cited at `:1781` | `d936bd4` |
| SR-P1-doc-120 | note | fixed: the package doc names `/bridge` as served | `d3cdb66` |
| SR-P1-wire-140 | note | fixed (verifier's row): a numeric `message_id` is answered as the same number literal (`protocol.MessageID`); the client reads a numeric answer | `a3b2f8d`, docs `3a70965` |

Owner decision 30 (no row; the lift's question on `/bridge` `pairing_codes`
while the pages' window runs): fixed in part, `25fc68b` (docs `3a70965`,
`4f9bfcd`) — `pairing_codes` and the `commissioning_window` event name the
open window and its generation, the configured codes while none is open
and for the own window; while a window opened with other credentials runs
the codes are `null`. The pages' fresh window's codes are upstream,
thingfabric/go-fabric#665; an administrator's enhanced window's never
(the node holds only the verifier).

Outside the rows: `2015017` makes `TestICDCommands` retry a registration
go-fabric refuses as stale (a load flake of round 1; a test fix, no server
change).

## Pre-merge read (`phase-1-premerge.md`: 0 blocker, 1 should-fix, 6 nit)

| ID | Sev. | Status | Where |
| --- | --- | --- | --- |
| SR-P1-conc-190 | should-fix | fixed: a server life context `Shutdown` cancels first ends the detached commissioning and `resync_icd`'s restore, so the barrier's wait is short; the daemon shuts the halves down at once, each within its own 5 s, the HTTP server within its own 5 s; the add-on's `timeout: 60`, the unit's `TimeoutStopSec=60`; `docs/operations.md` "Stopping" | `ac08771` |
| SR-P1-doc-191 | nit | fixed: the pages' fresh window's codes — not yet (go-fabric #665); an administrator's enhanced window's — never | `4f9bfcd` |
| SR-P1-doc-192 | nit | fixed: `docs/` name thingfabric/go-fabric#664, #665, #666 in place of review IDs | `4f9bfcd` |
| SR-P1-data-193 | nit | fixed: a failed directory sync after a successful rename counts as stored (memory follows the file), logged `fabricserver.settings.sync` | `fce9895` |
| SR-P1-data-194 | nit | fixed: `update` copies the whole settings struct and clones its slices | `8b2a011` |
| SR-P1-life-195 | nit | fixed: a node a failed rollback stop left running is held (`stranded`, its key skipped by `allocKey`); `stopAll` stops `unreset` and `stranded` halves | `1b33ba3` |
| SR-P1-cfg-196 | nit | fixed: the unauthenticated-admin warning only with `--web` | `bfd2424` |

The pre-merge reader also reverted six fixes in place (conc-41, brdg-83,
wire-140, err-06, test-13, wire-40); each red test failed without its fix
and passed with it.

## Standing guards added

- `make fuzz-smoke` runs 15 targets: `FuzzAllowHosts` new (`df8a9ca`), its
  hits as `f.Add` seeds (`[::1`, `[127.0.0.0]:`, `[::1.]`, `[::1%00000]`,
  `[::1]:A`); `FuzzDecodeRequest` asserts every accepted `message_id`
  encodes back as the same id of the same JSON type (`a3b2f8d`);
  `FuzzDecodeDeclaration` and `FuzzDecodePatch` run the duplicate-member
  walk, with the hang's seed committed
  (`bridgeapi/testdata/fuzz/FuzzDecodeDeclaration/2376ac1953796811`,
  `95b4171`) and `TestUniqueKeysEndsOnBrokenJSON`.
- Backpressure: `TestBackpressureDoesNotBlockTheHalf` in `controllerapi`
  and `bridgeapi` (a real WebSocket client that stops reading, through the
  daemon's handler, `daemon.Mux` / `daemon.MuxWith`; requests, a new
  client, `GET /health` and `Shutdown` each bounded);
  `TestConnCapScalesWithNodes`; the structural guard that a cap read
  cannot take a lock (`ConnOptions.Nodes` is a counter).
- Shutdown barrier: `TestShutdownWaitsForCallsInFlight`,
  `TestShutdownClosesALateSubscription`, `TestShutdownRefusesALateRegistration`,
  `TestLabelAfterShutdownIsRefused` (controllerapi);
  `TestShutdownRefusesALateClient`, `TestShutdownWaitsForCallsInFlight`
  (bridgeapi); `TestShutdownEndsDetachedWork`, `TestShutdownHalvesBounded`,
  `TestTeardownBudget`.
- Settings store: `TestSettingsUnchangedOnFailedSave` (all five mutators),
  `TestFailedSaveIsNoInvalidArgument`, `TestUpdateAfterAFailedDirectorySync`,
  `TestUpdateCarriesEveryField` (its fixture must set every field, so a new
  field fails it).
- Wire: `TestEventDataTimestamp`, `TestInteractionTimeoutBound`,
  `TestTimedTimeoutBound`, `TestDiscoveryTimeoutBound`,
  `TestCommissionFilter`, `TestFabricListWithoutValue`,
  `TestReplyFallbackKeepsMessageID` (both halves),
  `TestMessageIDEchoedAsSent`, `TestStrictRefusesTrailingData`.
- Bridge half: `TestCanonicalDeclaration`, `TestDeclareDecodesUnderTheLock`,
  `TestSetAndHostWaitForTopology`, `TestResultStatusOutOfRange`,
  `TestNodeCommandsBeforeTheNode`, `TestToWireReportsAFailure`,
  `TestDuplicateKeysRefused`, `TestResultWithResponse`,
  `TestPendingAnsweredWhenTheClientGoes`, `TestPairingCodesFollowTheOpenWindow`;
  `client`'s first package test, `TestBridgeURL`.
- Daemon: `TestRunRefuses` (loopback `--web-admin`, `--trust bogus`),
  `TestWarnWebAdmin`, `TestRunLeavesTheNextSocket`,
  `TestRunChecksBeforeTheController`, `TestTrustStoreMalformedSnapshot`,
  `TestSealKeyCreatedSynced`, `TestDeleteResetFailed`,
  `TestCreateRollbackThatCannotStop`, `TestStopAllStopsAnUnresetNode`,
  `TestCachedVendorsBackoff`, `TestAllowHosts`' bracket cases.
- Generator and schema: `TestBitmapBitsMatchTables` (`protocol/schema`),
  `TestDeclarationSchemaCaps` (`internal/daemon`, the served schema
  against `bridgeapi`'s caps), `TestLookupHandsOutCopies`,
  `TestGlobalAttributeIDFoldsCase`.
- Race: `TestTestNodeInterviewBesideReads` under `make race`.
- Final guards at `bfd2424` (fix A, round 3): `make ci`, `race`,
  `test-386`, `cover-check`, `fuzz-smoke`, `vuln`, `licenses`, `secrets`,
  `release`, `compat-python` exit 0; `make docker` and `addon-image` last
  ran at `2015017` (round 2, exit 0), not on round 3's `addon/config.yaml`
  and unit changes.

## Carried

- **conc-80 end to end** (unit B's "Not settled"): the backpressure tests
  run a real WebSocket client that stops reading against both halves
  through the daemon's handler (`daemon.Mux`, `daemon.MuxWith` over
  `httptest`), and assert requests, a new client, `GET /health` and
  `Shutdown` stay bounded. Not covered: a whole daemon process (`Run`,
  its listeners and teardown) with Home Assistant on `/ws` and go-ha2fabric
  on `/bridge` as the stalled peers — phase 2 (X1–X3) with a non-reading
  client.
- The lift's question (#91): a fresh window's discovery timing out on a
  second registry node in `fabrictest` → phase 2, X3.
- #75's rest (load-failed nodes on `/ws`), via `fabrictest.FailNodeLoad`
  → phase 2, X3 (decision 11).
- OTA (decision 28): its own bundle after the review — consent, image
  storage, the three commands and an upload endpoint over go-fabric's
  complete facade (`phase-1-verify.md` fact note C).
- Follow-up issues to open in this repository, one per go-fabric issue:
  #664 (switch `bridgeapi` `toWire`, `rename`, `decodePatch`,
  `decodeResponse` to the value codec, the three red tests of the
  verifier's V5, `TestWireNames` with an absent optional, drop the interim
  `docs/protocol.md` line); #665 (`bridgeapi.windowCodes` answers the
  pages' fresh window's codes instead of `null`); #666 (pass
  `discovery_timeout_s` as `SearchTimeout`, drop the whole-commissioning
  deadline for `commission_with_code` and `commission_on_network`, drop
  the difference in `docs/protocol.md`); #667 (`trustStore` calls the
  development trust facade; `controller/dcl/snapshot` leaves the
  allowlist, or stays for `dclVendors`).
- After the merge: the go-fabric-ui issue for an admin credential of the
  pages (decision 26; draft in `phase-1-fix-B.md`), joining decision 22's.
- Credentials on the host surface are not refused after `Shutdown` (no
  crash path, a store write; `phase-1-fix-A.md`, conc-41 notes).
- `bridge-credentials.json` (a drawn passcode) is still written before the
  start checks of cfg-114, since the passcode is an input of `Validate`.
