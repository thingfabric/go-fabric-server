# Phase 1, verifier — held

- Role: verifier of phase 1 (brief `notes/briefs/2026-12-03-p1-verify.md`), Opus, read only.
- Baseline `fc967a5` (worktree `review/p1` at `7a8459f`; `git diff --stat fc967a5 HEAD -- . ':!notes'` is empty).
- Pins: go-fabric `v0.29.0`, go-fabric-ui `v0.16.0` (module cache); matterjs-server `0bd06f22`
  (`git -C ../matterjs-server show`, copies of `WebSocketControllerHandler.ts` and
  `ControllerCommandHandler.ts` under `$HOME/.cache/server-p1/V/`).
- Probes: all in `$HOME/.cache/server-p1/V/repo` (a `git archive fc967a5`),
  `PATH=$HOME/go/bin:$PATH GOTMPDIR=$HOME/.cache/gotmp-server`; logs beside it.
  - V1 `go test ./controllerapi -run TestProbeV80EndToEnd -v -count=1` (log `p80.log`): the
    daemon's handler (`daemon.Mux`, `httptest`), a raw coder/websocket `/ws` client that sends
    `start_listening` and stops reading, a second client importing test nodes of 400 KiB each.
  - V1c the same with `opts.Nodes` removed from `controllerapi/api.go:399` (control, `p80-control.log`; file restored, `diff` clean).
  - V2 `go test ./bridgeapi -run TestProbeV80BridgeEndToEnd -v -count=1` (`p80-bridge.log`):
    `daemon.MuxWith`, a raw `/bridge` client that sends `start_listening` and 200 000
    `node_info` without reading, then a `/ws` client commissions the bridge node.
  - V3 `go test ./controllerapi -run TestProbeC42LabelAfterShutdown -v -count=1` (C's P2, copied; `c42.log`).
  - V4 `go test ./bridgeapi -run TestProbeCanon -v` (B's P4, copied).
  - V5 `go test ./bridgeapi -run TestProbeVNullable -v` (`toWire`, `decodeResponse`, encoding/json on go-fabric's real types).
  - V6 `go test ./protocol -run TestProbeVNumericID -v` (numeric `message_id`).
  - V7 `python3 -I` over `protocol/schema/schema.json` (`x-bitmap-bits`).
- B's own P1/P2 (half-level backpressure probes) are no longer on disk (`B/repo` holds only
  `TestProbeCanon`); V1/V2 replace them end to end.

## Verdicts

| ID | Verdict | Own `file:line` (`fc967a5`; `gf:` go-fabric v0.29.0) | Probe, output line | Reason |
| --- | --- | --- | --- | --- |
| SR-P1-conc-80 | **confirmed high** | `protocol/conn.go:366-376`, `:381-388` (`Nodes()` under `c.mu`), `:266-281`, `:289-305`; `controllerapi/api.go:399`, `:305-310`, `cache.go:476-506`, `testnodes.go:110-125`; `bridgeapi/api.go:220`, `:166-170`, `conn.go:194-211`; watchdog and keepalive need `c.mu` `protocol/conn.go:457-464`, `:486-493` | V1: `import 9 (after ~3600 KiB of node_added to A) did not answer`; `fresh /ws client dial+get_nodes: … context deadline exceeded`; `GET /health: … Client.Timeout exceeded`; `api.Shutdown(3s ctx): did not return in 6s`. V1c: `no hang after 200 imports`, `PASS (9.03s)`. V2: `GET /health (before the event): err=<nil>`, `commission the bridge node over /ws (fabric_added event): context deadline exceeded`, `GET /health (after): … Client.Timeout exceeded`, `br.Shutdown(3s ctx): did not return in 6s` | End to end through the daemon's handler; the control without `Nodes` does not hang, so the lock order is the cause; no self-recovery (watchdog, keepalive and `Shutdown` all wait on a held lock); an untrusted `/bridge` client triggers it at will |
| SR-P1-brdg-81 | **confirmed medium** | `bridgeapi/kit.go:416-436` (`toWire`), `:347-357` (`decodeResponse`), `:239-246`; `gf:cluster/spec/codec.go:326-333` (no JSON methods) | V5: `MoveToLevel fields: {…,"TransitionTime":{"Null":true,"Value":0}}`; `response userName null: err=<nil> UserName={Value: Null:false}`; `{"Name":null} decodes to Name==nil (absent): true` | The documented wire (`docs/protocol.md:619-627`, `:686-688`) is broken for every nullable field; fix belongs in go-fabric (fact note B) |
| SR-P1-wire-40 | **confirmed medium** | `controllerapi/events.go:42-49`; `gf:client/interaction/report.go:45-57`, `:392-409`, `:462-512`; matterjs `Converters.ts:769-779` | C's P4 output re-read (`timestamp":120,"timestamp_type":2` for a delta); not re-run | A delta goes out as a 1970 POSIX time; go-fabric already resolves it; fact note A |
| SR-P1-wire-01 | **confirmed low** | `controllerapi/cmd_commission.go:52-58`, `:144-146`, `:208-237`; `gf:controller/controller.go:1083-1151` (`PairOptions`: no search bound), `:1136-1151` (`CommissionTimeout`), `:1228-1239` (search bounded only by `DefaultPairTimeout` and only when ctx has no deadline) | read | `commission_on_network` can be fixed here (the server runs `discoverUntil` itself); `commission_with_code` needs a **facade gap**: `Pair` offers no caller-chosen search-only bound — `PairOptions` has `CommissionTimeout` (after the search) but no `SearchTimeout`; the only search bound is the fixed `DefaultPairTimeout` (1 min) for a ctx without deadline. go-fabric issue: `PairOptions.SearchTimeout time.Duration` (zero: today's rule) |
| SR-P1-seal-07 | **confirmed low** | `internal/daemon/sealkey.go:121-140` (no `Sync`, no `syncDir`) against `guard.go:96-116` | read | Same file class as the token, written without the sync the token gets; window short, loss total |
| SR-P1-conc-41 | **confirmed low** (absorbs conc-08) | `controllerapi/cmd_server.go:303-323` (`bg.Add` with no `closing` check), `api.go:326-364`; `internal/daemon/run.go:569-577` | V3: `SetFabricLabel after Shutdown: err=<nil> pushes before=1 after=2`, then `panic: … nil pointer dereference … cmd_server.go:320`, `FAIL … 0.893s` | Reproduced; reach in the daemon is a page action or an in-flight `/ws` label command in the shutdown window |
| SR-P1-err-44 | **confirmed low** | `controllerapi/cmd_icd.go:203-208`; `gf:controller/client/node.go:692-707` (persists `false` before the sync); `gf:controller/client/network.go:98-115` | read | **Yes, it can fail other than by context**: a node still flagged newly commissioned (its initial read not yet succeeded — a sleeping ICD is the typical case) reads first even toward off, and that read's failure is returned (`network.go:103-110`: "While the flag stands a sync toward off reads first too, so it fails as long as the peer does not answer"); `false` is already persisted |
| SR-P1-brdg-83 | **confirmed low** | `bridgeapi/declare.go:201-205`; `commands.go:243-247` | V4: `PROBE equal canon for reordered members: false` | Reproduced |
| SR-P1-conc-85 | **confirmed low** | `bridgeapi/commands.go:384-395`, `:398-431` (no `declMu`); `declMu` only at `:226`, `:505`, `:539` | read | `{}` claims a change no served device holds |
| SR-P1-err-112 | **confirmed low** | `internal/daemon/nodes.go:234-242`; `registry.go:309-325`; go-fabric-ui `fabricui/registry.go:61-66` | read (`git grep reset_failed -- '*_test.go'` empty, as D) | Contract of `Delete` ("removes its fabrics") broken silently |
| SR-P1-gen-111 | **confirmed low** | `internal/gen/gen.go:495-503` against `:258-268` | V7: `0102_OperationalStatusBitmap {'Global': 0, 'Lift': 1, 'Tilt': 2}`, `0201_HVACSystemTypeBitmap {… 'HeatingStage': 1 …}`; tables `tables_gen.go:7569` | Reproduced |
| SR-P1-adpt-110 | **confirmed low** | `controllerapi/dispatch.go:104-106`, `:117`; fact note C | read | Not a facade gap any more: go-fabric covers the controller side; what is missing is this host's wiring |
| SR-P1-auth-11 | **confirmed note** (owner question 1) | `internal/daemon/guard.go:129-147`; `docs/operations.md:564-568` | read | Documented opt-in; the exposure equals the one decision 16 closed for `/bridge` |
| SR-P1-conc-08 | **duplicate of SR-P1-conc-41** | `controllerapi/api.go:366-372` vs `:395-406`; `bridgeapi/api.go:205-228` | — | Same defect class (Shutdown is no barrier) |
| SR-P1-err-45 | **duplicate of SR-P1-err-06** | `controllerapi/cmd_server.go:123-124`; `host.go:78-80` | — | Same root cause (`settings.go:285-315`) |
| SR-P1-err-92 | **duplicate of SR-P1-err-47** | `bridgeapi/conn.go:75-82` (B cites `:98-105`; the `reply` is at `:75-82`) | — | Same defect in the other half |

## Overlap decisions

1. **S conc-08 ↔ C conc-41 → one row, SR-P1-conc-41 (low); conc-08 struck as its duplicate.**
   The row is "`Shutdown` is no barrier": (a) a connection admitted between the `closing`
   check and its registration is served on a shut-down half, in both halves
   (`controllerapi/api.go:366-372`/`:403-405`, `bridgeapi/api.go:205-228` — conc-08's part);
   (b) host mutations after `Shutdown` start a label push on a closing controller and panic
   (V3); (c) in-flight `/ws` handlers are not waited for, and a late `subscribe` registers into
   the swapped map (`cmd_subscribe.go:199-201`); (d) `bg.Add` after `bg.Wait` began. One fix:
   refuse under `s.mu` once `closing` (registration, push, subscribe) and wait for the
   connections' `run` within `ctx`.
2. **S err-06 ↔ C err-45 → one row, SR-P1-err-06 (low); err-45 struck.** The root cause is
   `settings.go:285-315` (memory changed before `saveLocked`, measured by S); the row takes
   err-45's wire part: a save error is answered `InvalidArguments` (`cmd_server.go:123-124`) and
   wrapped `ErrInvalidCredential` on the host surface (`host.go:78-80`), and no
   `server_info_updated` follows. Fix: copy, save, swap; a save error is `UnknownError` / unwrapped.
3. **C err-47 ↔ B err-92 → one row, SR-P1-err-47 (note); err-92 struck.** Both halves' `reply`
   fall back to an error frame without `message_id` (`controllerapi/conn.go:92-99`,
   `bridgeapi/conn.go:75-82`); matterjs-server answers `message_id: messageId ?? ""`
   (`WebSocketControllerHandler.ts:1142`, `:1152-1155`). One fix in both: `reply` takes the id.
4. **B's numeric `message_id` echo → a finding, new row SR-P1-wire-140 (note).** See New rows.

## Fact notes

### A — wire-40: matterjs-server's resolver against go-fabric's `ResolvedTimestamp`

- matterjs-server at `0bd06f22`: one `EventTimestampResolver` **per peer**
  (`PeerChangeBus.ts:70`, `:259-266`), fed with every event even when not forwarded
  (`:177-181`). A delta resolves only when the base is on the same clock **and the event
  number is the base's plus one** (`EventTimestampResolver.ts:41-49`); otherwise the timestamp
  is dropped and the **base is kept** (the `return {}` at `:47` precedes `:51`). The resolved
  value goes out as `epochTimestamp` or `systemTimestamp` (`:52`); an unresolved delta has
  neither and is timed at reception (`PeerChangeBus.ts:284-285`; `Converters.ts:769-779`:
  epoch → type 1, system → type 0, else `Date.now()` → type 2). The file calls itself a
  "Workaround until matter.js reports resolved timestamps itself" (`:28`), needed because
  matter.js passes events on without their message, delays and skips some (`:19-23`).
- go-fabric v0.29.0: `EventData.ResolvedTimestamp` (`client/interaction/report.go:49-57`) from
  an `eventTimestampChain` **per ReportData message** (`:398-409`, `:462-512`): a delta
  resolves against the entry directly before it in the message when that one has an absolute
  time on the same clock; no event-number check; an event without timestamp or a delta that
  does not resolve breaks the chain; entries are resolved before their path is checked, so
  unknown paths keep the chain. go-fabric states it mirrors matter.js's
  `ReadResult.EventValue.resolvedTimestamp` at `db91886c` (`report.go:55-57`, `:471-472`).
- Same result: whenever both resolve, the value is identical (base + delta on the same clock),
  and for a CHIP SDK device — every message starts absolute, deltas against the preceding
  event of the message — both resolve every delta of a message whose event numbers are
  consecutive.
- Differs: (1) a message whose events are **not consecutive** in number (another priority's
  events interleaved, events filtered on the device side): go-fabric resolves (the spec's
  reference is the preceding event of the report, which it has), matterjs-server drops to the
  reception time; (2) a delta as the **first event of a message** (not CHIP SDK behaviour):
  matterjs-server may resolve it across messages if the numbers are consecutive, go-fabric
  gives nil; (3) after a failed delta matterjs-server keeps the older base, go-fabric breaks
  the chain — in both the next delta in that run fails (number check vs. broken chain), so no
  wire difference.
- Fix shape (`controllerapi/events.go:42-49`): `EpochTimestamp` → type 1; `SystemTimestamp` →
  type 0; else `ResolvedTimestamp != nil` → that value, type 1 when the event carried
  `DeltaEpochTimestamp`, type 0 for `DeltaSystemTimestamp`; else `time.Now().UnixMilli()`,
  type 2. Record difference (1)/(2) in `docs/protocol.md` as deliberate (go-fabric follows
  matter.js's per-message resolution, the direction matterjs-server's own comment names).
  Red tests: C's P4 pair → `1764700000120`/1; a delta-system → type 0; no timestamp and an
  unresolved delta → type 2 within a second of now.

### B — brdg-81: where the fix belongs (boundary rule)

- The type is go-fabric's: `spec.Nullable[T]` (`gf:cluster/spec/codec.go:326-333`) has no
  JSON form, and the bridge half's wire is, by its own doc, "the kit's types decide"
  (`docs/protocol.md:619-627`). Fixing it here means reflecting on go-fabric's field names
  `Value`/`Null` — Matter type knowledge of our own and a workaround of a go-fabric gap, which
  `CLAUDE.md` ("go-fabric through its facades only") rules out. **The fix belongs in go-fabric.**
- Shape of the upstream issue: JSON methods on `Nullable[T]` alone are not enough — V5's third
  line shows encoding/json decodes `null` into an optional-nullable `*spec.Nullable[T]` as a
  nil pointer (absent), and an absent optional marshals as `null`, so absent and null cannot
  be told apart (140 optional-nullable fields in the generated packages). The issue asks for a
  **typed-value JSON codec facade** in go-fabric: `Marshal`/`Unmarshal` of a generated value
  (via its `EncodeTLV`/`DecodeTLV`) driven by the snapshot's field qualities (nullable,
  optional), property names, in the one JSON form go-fabric already renders for node and
  controller values (`internal/valuejson`, used by `node.AttributeValue.JSON`,
  `gf:node/served.go:48-49`, and `controller/client.EncodeJSON`, `gf:controller/client/json.go:136-157`).
  The minimum fallback is `Nullable` `MarshalJSON`/`UnmarshalJSON` plus `omitzero` on optional
  fields, with the null/absent ambiguity stated.
- What stays here (follow-up issue): switch `toWire`/`rename`/`decodePatch`/`decodeResponse` to
  the facade at the lift (decision 7: v0.30.0+ in phase 4), the red tests (V5's three cases),
  `TestWireNames` on real go-fabric types (test-82 d), and meanwhile a `docs/protocol.md` line
  stating nullable fields are not yet in their documented form.

### C — adpt-110: matterjs-server's OTA commands against go-fabric v0.29.0

- `check_node_update` (`WebSocketControllerHandler.ts:1108-1109`, `:2424-2427`;
  `ControllerCommandHandler.ts:2709-2754`): a cached `updateAvailable` answer, else
  `SoftwareUpdateManager.queryUpdates({peerToCheck, includeStoredUpdates: true})` and the
  node's entry → `gf:controller/ota.go:67` `OTAConfig.OnUpdateAvailable` (the cache feed)
  and `gf:controller/softwareupdate/manager.go:1841` `QueryUpdates(ctx, only, includeStored)`
  returning `PeerUpdate{Peer, Info}` (`:128-132`). The result shape maps from
  `SoftwareUpdateInfo` (`manager.go:117-126`); `min_applicable 0` and `max = version − 1` are
  matterjs-server's own constants (`ControllerCommandHandler.ts:2828-2846`). One difference to
  decide: go-fabric returns a joined per-product error beside the updates found
  (`manager.go:1830-1840`), matterjs-server logs and answers `null` (`:2750-2753`).
- `update_node` (`ControllerCommandHandler.ts:2761-2812`): the availability and `0/42/2`
  UpdateState pre-checks are host logic over its own cache; the trigger is
  `forceUpdate(peer, {vendorId, productId, targetSoftwareVersion})` → `gf:manager.go:2251`
  `ForceUpdate(ctx, p, Target{VendorID, ProductID, TargetSoftwareVersion})` (`:84-95`).
  Covered.
- `initiate_ota_upload` (`WebSocketControllerHandler.ts:1114-1115`): the ticket registry and
  the HTTP POST endpoint are matterjs-server's host code (`OtaUploadRegistry.ts:107-230`,
  `packages/matter-server/src/server/OtaUploadHandler.ts:37`); only the import maps onto
  go-fabric: `storeOtaImage` → `gf:controller/softwareupdate/images.go:1265`
  `UpdateInfoFromImage(r, opts)` and `:519` `Images.Store(ctx, image []byte, ModeLocal, &info)`,
  plus the host's cache invalidation (`OtaUploadRegistry.ts:218`). `Store` takes the image as
  bytes (64 MB default cap upstream, `OtaUploadRegistry.ts:37`); a streaming store would be a
  refinement, not a gap.
- Conclusion: the whole controller side is in go-fabric's facade
  (`Config.OTA`, `gf:controller/controller.go:250-253`; `Controller.SoftwareUpdates`,
  `gf:controller/ota.go:145-153`); the work is this server's (wiring, the three routes, an
  upload endpoint, consent policy). `otaRoute`'s text (`dispatch.go:117`) is stale.

## New rows

| ID | Sev. | `file:line` | Claim | Measured | Fix |
| --- | --- | --- | --- | --- | --- |
| SR-P1-wire-140 | note | `protocol/codec.go:66-69`; `docs/protocol.md:43` | A numeric `message_id` is answered as a JSON string (`7` → `"7"`); matterjs-server echoes the parsed value (`WebSocketControllerHandler.ts:939`, `:1142`, `:1152`), so a client comparing ids strictly (`===`, typed) never matches; the doc line ("answered under its digits") does not say the type changes. Not reachable from Home Assistant (string ids) | V6: `request message_id 7 -> perr=<nil> answer {"message_id":"7","result":{}}` | Echo the literal as given (keep the raw number, emit it unquoted); red test: `7` answers `7`. |

Corrections to the unit reports (no rows): B cites `protocol/codec.go:196-201` and `:209-212`
(the file has 148 lines; the code is `:56` and `:66-69`) and `bridgeapi/conn.go:98-105` for
`reply` (`:75-82`).

## Questions for the owner wizard

1. **SR-P1-auth-11 — `--web-admin` on a loopback `--web`.** Today every local process is the
   pages' admin (pairing codes, erase, controller admin routes), while `--bridge` on a
   tokenless TCP listener is refused for the same codes (decision 16). Options: (a) refuse
   `--web-admin` on any TCP `--web` without `--web-admin-source`, unless an explicit override
   (today's `--web-admin-beyond-loopback`, renamed for both cases) accepts it, with a start
   warning; (b) keep it, add a start warning only; (c) as (a), plus a go-fabric-ui issue for a
   page admin credential (the host's API token as the pages' admin secret), joining
   decision 22's ui issue. **Recommendation (c).** It is the best architecture: one rule for
   one secret across every surface (decision 8: host processes untrusted), the authentication
   of the pages where the pages live (go-fabric-ui), the host only supplying the secret; (a)
   alone is the consistent interim, (b) leaves the contradiction with decision 16. The add-on
   (`--web-admin-source`, Ingress) is not affected.
2. **SR-P1-brdg-81 — nullable values on `/bridge`.** Fix in go-fabric (a typed-value JSON
   codec facade, fact note B) and lift, or a bridge-side converter now. **Recommendation: the
   go-fabric issue with the codec shape, the server fix at the v0.30.0+ lift (phase 4,
   decision 7), a `docs/protocol.md` line meanwhile.** Best architecture: the type's owner
   defines its one JSON form for every host (ha2fabric meets the same wire), optional versus
   null comes from the snapshot instead of encoding/json's pointer rules, and the boundary
   rule forbids the reflective workaround here. The cost is a medium defect open until the lift.
3. **SR-P1-adpt-110 — OTA.** Wire go-fabric's OTA push (`Config.OTA`, the three commands, an
   upload endpoint, a consent policy) in this review's fix wave, or as its own bundle.
   **Recommendation: its own bundle (an issue in this repository), with a concept section;
   the fix wave only corrects `otaRoute`'s text and `docs/protocol.md:17-20` to "not
   implemented here".** Best architecture: OTA is a feature with a consent and storage design
   of its own (and the go-fabric-ui pages' update views, UR-P4-test-403); a review fix wave is
   the wrong vehicle, and the facade it needs is already complete (fact note C).
