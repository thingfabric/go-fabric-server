# Phase 2 — register

Baseline `4c76397` (#92; the three adversarial units and the verifier read
it, `review/p2` carrying notes only). Units and their reports: X1, the
network (`phase-2-X1.md`, rows 01–39); X2, hostile peers
(`phase-2-X2.md`, rows 40–79); X3, the life cycle and the flows
(`phase-2-X3.md`, rows 80–119); the verifier (`phase-2-verify.md`:
verdicts, overlaps, the fact notes on #75 and on the lift's Q1, the
dispositions of the units' "not settled" items, its new rows bound-140
and doc-141; its verdicts win). The owner's decisions 31–37
(`decisions.md`) set the fixes; decision 37 put every confirmed row with a
fix into this wave, lows and notes included, and the facade gaps into
go-fabric issues. Implementers: A, the wire half (`phase-2-fix-A.md`,
rounds 1–2), B, the daemon, the listener, node removal and the docs
(`phase-2-fix-B.md`, rounds 1–3). The pre-merge read is in
`phase-2-premerge.md`.

Counts: 0 high, 3 medium, 7 low, 4 note (14 rows, none struck: the
verifier found no duplicates among the rows). 11 fixed, 3 upstream
(thingfabric/go-fabric#668 for brdg-40 and bound-41, #669 for adpt-82),
0 accepted. bound-83 was filed low (X3) and re-rated medium on `/bridge`
by the verifier, its `/ws` path a note.

| Sev. | fixed | upstream | accepted | rows |
| --- | --- | --- | --- | --- |
| high | 0 | 0 | 0 | 0 |
| medium | 3 | 0 | 0 | 3 |
| low | 4 | 3 | 0 | 7 |
| note | 4 | 0 | 0 | 4 |
| total | 11 | 3 | 0 | 14 |

Every security row of this phase (the loopback admin and proxy sources
auth-01/-02, the quadratic walk bound-43, the unbounded replies bound-83,
the token and runtime-directory rules auth-03/-04, the log volume
bound-42, the refused-client cap bound-140) is fixed by this branch; the
three upstream rows are no exploit path (a forgotten reservation, a stale
discovery record). So nothing stays held: the unit reports, the
verification, the fix reports and the pre-merge read are published with
this pull request, scrubbed of local paths only.

## Register

| ID | Sev. | Status | Where |
| --- | --- | --- | --- |
| SR-P2-auth-01 | medium | fixed (decision 31): a loopback, unspecified or host-local `--web-admin-source` (host addresses read at start, a failed listing stops the start) is refused unless `--web-admin-unauthenticated`, widened to this mode, accepts it with decision 26's warning; the refusal text names a proxy on another address. Red `TestP2X1AdminSourceLoopback` → `TestAdminSourceShared`; `TestWarnWebAdmin` | `8e391f1`, docs `da2b2d6` |
| SR-P2-bound-43 | medium | fixed (decision 32): the duplicate-member walk is linear (an explicit stack, a path built only for a refusal, names cut to 64 bytes) and `MaxNesting` 32 refuses a deeper declaration or patch before any decoder. Red `TestP2X2UniqueKeysQuadratic` / `TestP2X2DeclareDeepDocumentOverTheWire` → `TestUniqueKeysLinear`, `TestNestingCapped`, `TestDeclareDeepDocumentRefused`; `FuzzDecodeDeclaration` / `FuzzDecodePatch` assert the cap | `91348c7`, docs `bba490d` |
| SR-P2-bound-83 | medium (`/bridge`; `/ws` a note) | fixed, both halves (decision 33): a ceiling on replies in flight in the shared `protocol.Conn` (`DefaultReplyCeiling` 16 MiB, ratcheting to twice the largest reply; overflow closes, `ws.closed_overflow`); a `docs/protocol.md` difference for `/ws` (matterjs-server sends without one). Red `TestP2X3StalledBridgeClientAnswersBounded` → `TestStalledClientClosed`; `TestConnClosesOnReplyOverflow`, `TestConnReplyCeilingRatchets` | `6ab1091`, docs `bba490d`, `4fd853b` |
| SR-P2-auth-02 | low | fixed (decision 31): a loopback, unspecified or host-local `--web-proxy-source` is refused with no override (one helper with auth-01). Red `TestP2X1ProxySourceLoopbackRebinding` → `TestProxySourceSharedRebinding` | `8e391f1`, docs `da2b2d6` |
| SR-P2-brdg-40 | low | upstream: thingfabric/go-fabric#668, listing and forgetting a node's stored endpoint reservations (decision 35; the node's store is the one truth, no second key list here); `docs/protocol.md` states the restart exception meanwhile; red `TestP2X2DeclareForgetsAcrossRestart` → `TestDeclareForgetsAcrossRestart`, skipped naming #668, unskipped at the lift | tests `f52ad29`, `71a9959`; docs `bba490d`, `4fd853b` |
| SR-P2-bound-41 | low | upstream with brdg-40 (one fix, two rows): thingfabric/go-fabric#668; the cap on keys `remove` holds is decided at that lift; red `TestP2X2RemoveCyclesHoldNumbers` → `TestRemoveCyclesHoldNumbers`, skipped naming #668 | tests `f52ad29`, `71a9959`; docs `bba490d`, `4fd853b` |
| SR-P2-bound-42 | low | fixed, both halves: the command, message id and details of `fabricserver.bridge.error`, `fabricserver.ws.error` and both `*.request` debug lines cut to 256 bytes at a rune boundary with the original length (`protocol.Clip`, `/ws` after its redaction). Red `TestP2X2BridgeErrorLogAmplifies` → `TestRefusedRequestLogBounded` (both halves), `TestClip` | `fc1fa3d`, docs `bba490d` |
| SR-P2-err-80 | low | fixed (decision 34, reopens decision 11): `remove_node` of a node that failed to load calls `Registry.Forget`, answers success, sends no `node_removed`; a deliberate difference from matterjs-server (`ControllerCommandHandler.ts:2308-2311`, NodeNotExists) in `docs/protocol.md`; closes #75. Red `TestP2X3RemoveLoadFailedNode` → `TestRemoveLoadFailedNode` (a second remove, a restart, no node event: test-192) | `5c62d0c`, `6dd6e07`, docs `da2b2d6` |
| SR-P2-test-81 | low | fixed (test only): the bridge harness waits until the controller half's entry is primed after commissioning (`env.waitPrimed`, through the wire). Red `TestP2X3SetBeforePrimedIsLost` (6 of 10) → `TestSetRightAfterCommissioning` | `c2ca07e` |
| SR-P2-adpt-82 | low | upstream (decision 36): thingfabric/go-fabric#669, a cached commissionable instance keeps its old discriminator after the node opens a new window (node `commissioning.go:197-200`, scanner `scanner.go:721-723`, `:889-893` at v0.32.0); no workaround in code (boundary rule); `docs/operations.md` workaround (pair on the configured codes, or a `discover` after the window opened) naming #669; red `TestP2X3FreshWindowOnEachNode` → `TestFreshWindowCodeOnEachNode`, skipped naming #669 (`FABRIC_SERVER_TEST_FRESH_WINDOW=1` runs it) | docs `da2b2d6`, `4fd853b`; test `6dd6e07` |
| SR-P2-auth-03 | note | fixed: `--token` is trimmed like the file, refused empty, and `protocol.MinTokenLength` 16 bytes holds for `--token` and `--token-file` on every listener (`protocol.CheckToken`, applied by `CheckListen` too). Red `TestP2X1TokenAsGiven` → `TestTokenRules`, `TestCheckToken` | `8e391f1`, `2d461a6`, docs `da2b2d6`, `4fd853b` |
| SR-P2-auth-04 | note | fixed: `DefaultListen` takes `$XDG_RUNTIME_DIR` only as a directory (no symlink) of the daemon's user, not writable by others, by group only for its own gid (Windows: no check). Red `TestP2X1RuntimeDirNotChecked` → `TestDefaultListenRefusesSharedRuntimeDir` | `8e391f1`, docs `da2b2d6`, `4fd853b` |
| SR-P2-bound-140 | note | fixed (verifier's row, X1's not-settled #6): at most `MaxRefusing` 4 second `/bridge` clients refused by frame at once, a further one 503 before the upgrade, `fabricserver.bridge.refused` at most once per 10 s; an admitted client gives its slot back at once (bound-190). Probe `TestP2VRefusedClientsHeld` → `TestRefusalsInProgressCapped`, `TestAdmittedClientHoldsNoRefusalSlot` | `2962bdd`, `18f4acf`, docs `bba490d` |
| SR-P2-doc-141 | note | fixed (verifier's row, X3's not-run item): a window's `generation` counts within one run of the node; `docs/protocol.md` (`pairing_codes`, `commissioning_window`) and the client's field comment say so. Probe `TestP2VWindowCodesAcrossReconnectAndRestart` → `TestWindowCodesAcrossReconnectAndRestart` (generation not compared across the restart) | `f52ad29`, docs `bba490d`; the test's reconnect `b48114f` |

## The units' "not settled" items the verifier closed

- **X1 #3, Home Assistant's `/ble` URL drops `?token=`:** no finding.
  Home Assistant `2026.11.0` derives `/ble` only when
  `server_info.ble_proxy_enabled` is true, which this server never sets;
  the server's BLE is its own adapter or proxy, not Home Assistant's. If
  `/ble` is ever served, the dropped query is Home Assistant's (decision 12).
- **X1 #4, no connection cap on either listener:** no finding. Each
  unauthenticated connection is bounded by the header and read timeouts
  and takes no `/ws` slot before the token; a global accept cap would turn
  a descriptor flood into a lockout of Home Assistant, the trusted client.
- **X1 #5, go-fabric-ui's 64 event streams shared by anonymous viewers:**
  no finding, no upstream issue now. No mode of this daemon mixes anonymous
  viewers and admins.
- **X1 #6, refused second `/bridge` clients not capped:** new row
  SR-P2-bound-140.
- **X2, device-supplied ICE servers with TURN credentials passed to
  `/ws`:** no finding. Parity with matterjs-server's offer event; Matter's
  WebRTC design has the device supply them; the receiver is Home Assistant
  (trusted, decision 8).
- **X2, camera signal flood:** struck into bound-83's `/ws` note (the same
  `SendReliable` path, a trusted client); a per-session signal rate is
  go-fabric's (decision 14).
- **X3, decision 30's codes across a `/bridge` reconnect and a daemon
  restart:** the reconnect held; the restart became SR-P2-doc-141.
- **X3, #75 against matterjs-server:** settled by the verifier's fact note
  (NodeNotExists, `ControllerCommandHandler.ts:2308-2311`); err-80's
  difference line follows it.

Left as the units recorded them, not rows: X1's `host_network` process
with capabilities and Ingress source spoofing (SR-P0-auth-35's rating
stands); X2's `held.held` growth per camera session and the cache's
DataVersion shortcut (go-fabric's, not read); X3's flake trigger on the
runner (test-81's fix does not depend on it) and Q1's side and recovery
(go-fabric#669).

Outside the rows: `98cd3f7` and `a519418` make the held
`TestNoGoroutineLeakPerClient` (`controllerapi`) count only this
repository's goroutines (tests parked in `t.Parallel` and go-fabric's
abandoned subscription establishments, which end on their own after
about 11 s, had failed it on 386); `1bbd090` makes
`TestWholeDaemonStalledPeers` ask the new `/ws` client for `server_info`
instead of a ~30 MB `get_nodes` (a `make race` flake that measured the
encoder); `b48114f` (the coordinator's) makes the bridge tests' reconnect
after a client's close retry the one-client refusal instead of a fixed
sleep — a flake of `TestWindowCodesAcrossReconnectAndRestart` the guard
run found (`error 200: the bridge half has a client`). Test changes only,
no server change.

## Pre-merge read (`phase-2-premerge.md`: 0 blocker, 2 should-fix, 6 nit)

| ID | Sev. | Status | Where |
| --- | --- | --- | --- |
| SR-P2-bound-190 | should-fix | fixed: an admitted client gives its refusal slot back as soon as `admit` returns no holder; red `TestAdmittedClientHoldsNoRefusalSlot` ("an admitted client holds 1 refusal slot(s) for its session") | `18f4acf` |
| SR-P2-test-191 | should-fix | fixed: the two `bridgeapi` skips and the decision-35 line of `docs/protocol.md` name thingfabric/go-fabric#668; the fresh-window skip and the `docs/operations.md` workaround name #669 | `71a9959`, `6dd6e07`, `4fd853b` |
| SR-P2-test-192 | nit | fixed: `TestRemoveLoadFailedNode` drains the client's events for 1 s after `remove_node`; any `node_*` event fails it | `6dd6e07` |
| SR-P2-doc-193 | nit | fixed: "16 bytes" in `docs/operations.md`, `changelog.md` and the `--token` flag help | `6dd6e07`, `4fd853b` |
| SR-P2-doc-194 | nit | fixed: the reply bound is "unread" in `docs/protocol.md`, the difference item and the changelog | `4fd853b` |
| SR-P2-auth-195 | nit | fixed (docs, rule kept): the `--listen` row says a runtime directory the daemon's group may write lets that group replace the socket, keep it 0700; the `privateDir` comment points there | `6dd6e07`, `4fd853b` |
| SR-P2-auth-196 | nit | fixed (docs): the host's addresses are read at start (`docs/operations.md`, changelog) | `4fd853b` |
| SR-P2-auth-197 | nit | fixed: `--web-admin-unauthenticated` warns only for a shared source; with a proxy-only source it logs `fabricserver.web.admin_unauthenticated_unused` (info, "has no effect"); `TestWarnWebAdmin` covers both | `6dd6e07`, `4fd853b` |

The pre-merge reader also reverted five fixes in place (the reply cap,
the nesting cap, the shared admin source rule, the load-failed forget, the
token minimum); each red test failed without its fix and passed with it.

## Standing guards added

- `make fuzz-smoke`: `FuzzDecodeDeclaration` and `FuzzDecodePatch` assert
  nothing nested deeper than `MaxNesting` is accepted, a deep seed each.
- Wire half: `TestUniqueKeysLinear` (allocation per byte, 2 against 32
  levels), `TestNestingCapped`, `TestDeclareDeepDocumentRefused`,
  `TestRefusedRequestLogBounded` (both halves), `TestClip`,
  `TestConnClosesOnReplyOverflow`, `TestConnReplyCeilingRatchets`,
  `TestStalledClientClosed`, `TestRefusalsInProgressCapped`,
  `TestAdmittedClientHoldsNoRefusalSlot`, `TestSetRightAfterCommissioning`,
  `TestWindowCodesAcrossReconnectAndRestart`,
  `TestDeclaredStringsReachControllerCapped`,
  `TestNoGoroutineLeakPerClient` (both halves).
- Daemon and listener: `TestAdminSourceShared`,
  `TestProxySourceSharedRebinding`, `TestTokenRules`, `TestCheckToken`,
  `TestDefaultListenRefusesSharedRuntimeDir`, `TestWarnWebAdmin`' new rows;
  X1's held guards `TestIngressSpoofedHeaders`, `TestAPIHostRules`,
  `TestTokenForms`, `TestStartRefusalsFromEnvironment`,
  `TestBrowserOrigin`, `TestUnauthenticatedTakesNoSlot`.
- conc-80 on a whole daemon (phase 1's carried item):
  `TestWholeDaemonStalledPeers` (`Run`, both halves on a token listener, a
  stalled `/ws` and a stalled `/bridge` peer; a new client, `/health`,
  `/metrics` and the stop bounded; skipped under `-short`).
- `/ws`: `TestRemoveLoadFailedNode`, `TestHostileLabelReachesWsAsValidJSON`,
  `TestRefusedCodeNotEchoed`; `TestUnfilteredReadLeavesTheCache` (a probe,
  logs only).
- Skipped until the lift: `TestDeclareForgetsAcrossRestart`,
  `TestRemoveCyclesHoldNumbers` (#668), `TestFreshWindowCodeOnEachNode`
  (#669).
- Guards: B's round 2 at `bba490d` ran `make ci`, `race`, `test-386`,
  `cover-check`, `fuzz-smoke`, `vuln`, `licenses`, `secrets`, `release`,
  exit 0; round 3 at `4fd853b` / `1bbd090` ran `ci`, `race`, `test-386`,
  `cover-check` (and the rest at `4fd853b`), the two flakes it found fixed
  in `1bbd090` and `b48114f`. `make docker` and `addon-image` were
  skipped for disk; `make compat-python` skipped (no `/ws` frame shape
  moved). The final guard run at `b48114f` is the coordinator's.

## Carried

- **thingfabric/go-fabric#668** (decision 35): at the lift that carries
  it, the first `declare` of a run forgets the stored keys it does not
  name, a cap on keys `remove` holds (bound-41), unskip the two tests, drop
  the `docs/protocol.md` restart exception; this repository's follow-up
  issue references it (draft in `phase-2-fix-A.md`).
- **thingfabric/go-fabric#669** (decision 36): at its lift, unskip
  `TestFreshWindowCodeOnEachNode`, drop the `docs/operations.md`
  workaround, a changelog line; follow-up draft in `phase-2-fix-B.md`.
- The pages' own admin credential stays go-fabric-ui #102 (decision 31);
  it would retire `--web-admin-unauthenticated` and the source rules.
- `make docker` and `make addon-image` did not run on this wave's tree.
- The reply ceiling's fit for a large Home Assistant install is inferred
  (a client that reads holds about one reply in flight), not measured on a
  live install.
