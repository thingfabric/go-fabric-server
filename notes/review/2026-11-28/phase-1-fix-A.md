# Phase 1 fix wave — implementer A (the wire and the life cycle)

- Brief `notes/briefs/2026-12-03-p1-fix.md` §A, Opus. Branch `review/p1` from `5eb18f1`;
  local commits only, interleaved with B's. Pins: go-fabric v0.32.0, go-fabric-ui v0.17.0
  (module cache), matterjs-server `0bd06f22`.
- B's uncommitted work broke the build of `internal/daemon` twice while I worked (the
  controllerapi and bridgeapi tests import it). I ran the per-commit checks in a snapshot
  (`$HOME/.cache/server-p1/A/sync.sh`: `git archive HEAD` plus my working files) and the
  final guards on a `git archive HEAD` snapshot (`guards.sh`); see Guards.
- Outside my path list, touched once: `controllerapi/commands_test.go` (`TestErrors`' OTA
  expectation; the test of `dispatch.go`'s stub text, no B change in it). New test files
  of my own: `controllerapi/{backpressure,shutdown,testnodes_race}_test.go`,
  `controllerapi/{shutdown,reply}_internal_test.go`, `bridgeapi/{backpressure,window}_test.go`,
  `bridgeapi/{shutdown,reply,start,result,declmu,canon,dupkeys,strict}_internal_test.go`,
  `client/bridge_internal_test.go`.

## Rows

| Row | Status | Commit | Red test | Guard |
| --- | --- | --- | --- | --- |
| SR-P1-conc-80 (high) | fixed | `0bc9452` | `TestBackpressureDoesNotBlockTheHalf` in controllerapi (raw `/ws` client listens, stops reading; 256 KiB test-node imports until `fabricserver.ws.backpressure`, five more imports, a new client's `get_nodes`, `GET /health`, `Shutdown(3s)`, each bounded) and in bridgeapi (raw `/bridge` client floods `node_info` without reading until > 64× the mark is in flight, then a window transition's event, `GET /health`, `Shutdown(3s)`); both hung before (test timeout at the first queued send) | structural: `ConnOptions.Nodes` is now `*atomic.Int64` (a counter each half keeps with `recountLocked`), so a cap read can no longer take a lock; `TestConnCapScalesWithNodes` |
| SR-P1-conc-41 (with conc-08) | fixed | `3d35ad0` | `TestShutdownWaitsForCallsInFlight`, `TestShutdownClosesALateSubscription`, `TestShutdownRefusesALateRegistration` (controllerapi internal) failed; `TestLabelAfterShutdownIsRefused` and bridge `TestShutdownRefusesALateClient` did not compile; bridge `TestShutdownWaitsForCallsInFlight` | the barrier tests; `ErrServerClosed` on the host surface |
| SR-P1-conc-42 | fixed | `7ddd32e` | `TestTestNodeInterviewBesideReads`: `DATA RACE` under `-race` | the test under `make race`; stated invariant on `testNode` (never written once stored) |
| SR-P1-err-47 (with err-92) | fixed | `79ce031` | `TestReplyFallbackKeepsMessageID` (controllerapi, bridgeapi): did not compile against one-argument `reply` | `reply(id, v)`: no response is sent without its id |
| SR-P1-wire-140 | fixed, `client/` follows | `a3b2f8d` | `TestMessageIDEchoedAsSent` (`-1.5e3` answered `"-1.5e3"`) | `FuzzDecodeRequest` (fuzz-smoke) now asserts every accepted id encodes and reads back as the same id of the same JSON type |
| SR-P1-test-82 | fixed | `ac7da5e` (a, b), `281588a` (d), `0bc9452` (c) | tests only: `TestResultWithResponse` (a), `TestPendingAnsweredWhenTheClientGoes` (b), the conc-80 pair (c), `TestWireNames` on go-fabric's `MeasurementAccuracyStruct` (d) | the tests; d's nullable case stays with brdg-81 |
| SR-P1-brdg-83 | fixed | `5b5e006` | `TestCanonicalDeclaration` (member order, name case, handled-command order) failed | the test |
| SR-P1-bound-84 | fixed | `5137a51` | `TestDeclareDecodesUnderTheLock` (declare must wait while `declMu` is held) failed | the test |
| SR-P1-conc-85 | fixed | `5137a51` | `TestSetAndHostWaitForTopology` failed | `declMu` is an `RWMutex`: set/host read-lock it |
| SR-P1-data-86 | fixed | `070a526` | `TestDecodeRequest` new cases (`}}`, `}]`), `TestStrictRefusesTrailingData` failed | `protocol.End` in both decoders; `FuzzDecodeRequest`, `FuzzDecodeDeclaration` |
| SR-P1-brdg-87 | fixed | `511f921` | `TestResultStatusOutOfRange` (status 300 answered `{}`) | the test |
| SR-P1-err-88 | fixed | `6a48885` | `TestNodeCommandsBeforeTheNode` failed | `nodeCommands` check in `dispatch` (NodeNotReady) beside the reordered `Start` |
| SR-P1-err-89 | fixed | `281588a` | `TestToWireReportsAFailure` (did not compile against one-value `toWire`) | `toWire`/`state`/`wireFields` return the error; log `fabricserver.bridge.encode` |
| SR-P1-data-90 | fixed | `281588a` | `TestDuplicateKeysRefused` failed for all four documents | `uniqueKeys`, run by `FuzzDecodeDeclaration` and `FuzzDecodePatch` |
| SR-P1-api-91 | fixed | `5d3bb29` | `TestBridgeURL` (query, trailing slash) fails against the old string append | the test (first package test of `client`) |
| decision 30 | **fixed in part** | `25fc68b` | `TestPairingCodesFollowTheOpenWindow` failed (no window, no generation) | the test |
| decision 28 (adpt-110, text) | fixed | `7e28ca3` | `TestErrors`' OTA expectation failed | the test asserts no milestone and no go-fabric route |
| decision 27 (brdg-81) | issue drafted, no code | — | — | — |

### Notes per row

- conc-80: the protocol-level fix (a counter type) rather than per-half atomics behind the
  old callback: the class cannot come back through a new half. `NodeCount()` is now
  lock-free. API change for Go users of `protocol.ConnOptions` (changelog below).
- conc-41: `newConn`/`admit` refuse under `s.mu` once `closing`; a connection's `close`
  closes the socket, waits for its `run` (the calls in flight) within ctx, then closes
  its subscriptions; `ServeHTTP` sweeps the subscriptions once more after `run` returned
  (the late `subscribe` of `cmd_subscribe.go:199-201`, B's file, untouched); `pushLabel`
  does `bg.Add` under the lock `closing` is set under and refuses after; `applyLabel`
  refuses before storing. Bridge `Shutdown` waits for the client's `run` within ctx.
  Credentials on the host surface are not refused after `Shutdown` (no crash path; a
  store write) — say so if the coordinator wants them refused too.
- wire-140: `protocol.MessageID` (string or number literal; zero value `""`) replaces the
  `string` field of `Request`, `Result`, `Error`. The client sends string ids and now
  reads a numeric answer instead of dropping the frame.
- decision 30, **the part not done**: while a window opened with other credentials is
  open — the pages' fresh window (`go-fabric-ui fabricui/handlers_pairing.go:303-324`,
  credentials from `node.NewWindowCredentials`, kept only in the handler,
  `handler.go:105-108`), an administrator's enhanced window — `pairing_codes` and the
  event answer `qr_code`/`manual_code` `null` with `window` and `generation`, because
  go-fabric's node gives no codes for that window: `WindowSnapshot` has the discriminator
  and generation but no codes, `OpenBasicWindow` keeps only the verifier
  (`node/commissioning.go:704-719`, `:304`). The configured codes are answered while no
  window is open and for the node's own window (and an administrator's basic window
  under the configured discriminator). Reporting the fresh window's codes is a facade gap:
  issue draft 2. Before the fix the answer was the configured codes, which do not pair
  during a fresh window; now the host learns which window runs. `node_info`'s
  `commissioning_window` stays `{open, own}`.

## Issue drafts

### 1. go-fabric — a JSON codec of generated values (absent ≠ null) (decision 27, SR-P1-brdg-81)

**Title:** `cluster/spec`: one JSON form for generated values — nullable and optional by the snapshot

**Body:**

- *Why.* go-fabric-server's `/bridge` half hands controllers' writes and commands to a
  host as JSON and takes the host's patches and command responses back as JSON, by the
  generated types of `cluster/spec/<cluster>`. Its wire is "the kit's types decide"
  (go-fabric-server `docs/protocol.md`). `spec.Nullable[T]` (`cluster/spec/codec.go:330-333`
  at v0.32.0: `struct{ Value T; Null bool }`) has no JSON form, so a nullable field goes
  out as `{"Null":true,"Value":0}` (e.g. `levelcontrol` `MoveToLevelRequest.TransitionTime`)
  and a `null` response member (e.g. `doorlock` `GetUserResponse.UserName`,
  `definition_gen.go:1424`) decodes as a non-null zero; 45 generated packages hold
  `spec.Nullable`. JSON methods on `Nullable` alone are not enough: encoding/json decodes
  `null` into an optional nullable `*spec.Nullable[T]` as a nil pointer (absent) and
  writes an absent optional as `null`, so absent and null cannot be told apart (go-fabric-
  server's verifier measured all three at v0.29.0; the type is unchanged at v0.32.0).
  A host may not reflect on `Value`/`Null` (go-fabric-server's boundary rule), and every
  host (go-ha2fabric meets the same values) needs the same form.
- *Sources.* `cluster/spec/codec.go:330-333`; the JSON form go-fabric already renders for
  node and controller values: `internal/valuejson` (`valuejson.go:56` `Decode`, `:70`
  `Marshal`), used by `node.AttributeValue.JSON` (`node/served.go:48-49`) and
  `controller/client.EncodeJSON` (`controller/client/json.go:136`). matter.js at
  `parity/schema.json` → `matter.sourceCommit` `db91886c`: its JSON of values is the
  property-name form with `null` for null and the member left out when absent (to be
  cited from the matter.js tree at that commit by the go-fabric session).
- *Scope / facade shape.* A public codec of a generated value driven by the snapshot's
  field qualities: `Marshal(v)`/`Unmarshal(data, *v)` for a request, response, struct or
  attribute value (via its `EncodeTLV`/`DecodeTLV` and the `spec.Field` types), camelCase
  property names, `null` for a null, an absent optional left out, and on decode absent ≠
  null for optional nullable fields; the same form `valuejson` renders today. Minimum
  fallback: `Nullable` `MarshalJSON`/`UnmarshalJSON` plus `omitzero` on optional fields,
  with the absent/null ambiguity stated.
- *Parity tests to port.* matter.js's value JSON round trips for nullable and optional
  members (the go-fabric session picks them at `db91886c`).
- *by_design row.* None expected (the form follows matter.js); if absent/null is kept
  ambiguous in the fallback, a row stating it.
- *Acceptance.* For every generated package: `Marshal` of a nullable null is `null`, of an
  absent optional nothing; `Unmarshal` of `null` into an optional nullable is null, not
  absent; round trip equals `EncodeTLV`/`DecodeTLV`; the three cases above as tests.
- *What stays in go-fabric-server* (follow-up issue there): switch `bridgeapi` `toWire`,
  `rename`, `decodePatch`'s member decode and `decodeResponse` (`bridgeapi/kit.go:453`,
  `:467`, `:247`, `:359` at `25fc68b`) to the codec at the lift that carries it; the three
  red tests; `TestWireNames` with an optional member absent (`kit_internal_test.go`); drop
  the interim `docs/protocol.md` line.
- *Open questions.* Codec on the value types (methods) or a function taking the
  `spec.Field`? Byte strings base64 as `valuejson` does?

### 2. go-fabric — the codes of the open window (decision 30)

**Title:** `node`: the pairing codes of the open window, beside its generation

**Body:**

- *Why.* A host that serves "the codes that pair now" (go-fabric-server's `/bridge`
  `pairing_codes` and `commissioning_window`, owner decision 30: one truth on every
  surface) cannot name them while a window opened with other credentials runs: go-fabric-
  ui's pages open a fresh window with `node.NewWindowCredentials` and
  `Node.OpenBasicWindow` (go-fabric-ui v0.17.0 `fabricui/handlers_pairing.go:303-324`;
  `handler.go:328`) and keep the credentials in their handler, and the node keeps only
  the verifier (`node/commissioning.go:704-719` → `commissioningHost.openBasic`, `:304`).
  `WindowSnapshot` (`node/observers.go:227-266`) carries `Kind`, `Discriminator` and
  `Generation` but no codes; `Node.SetupPayload` (`node/inspect.go:48`) is the configured
  secret only, `Node.PairingCodesFor` (`node/credentials.go:92`) needs the credentials.
- *Sources.* As above at v0.32.0; matter.js at `db91886c`: `DeviceCommissioner`'s window
  state and `CommissioningServer.pairingCodes` (the go-fabric session cites the lines;
  `node/inspect.go:42-46` names `CommissioningServer.ts:405-414`, `:417-450` at `862ad75f`).
- *Scope / facade shape.* `Node.WindowCodes() (WindowCodes, bool)` (or codes on
  `WindowSnapshot`, read under the same lock): the QR payload and manual code of the open
  window when the node opened it (own: the configured secret; basic: the credentials
  `OpenBasicWindow` was given, encoded as `PairingCodesFor` does) with that window's
  `Generation`; false for an administrator's enhanced window (the node never has its
  passcode). The passcode-bearing codes are not put into `OnWindowTransition`'s snapshot
  unless the session judges that safe; a getter keyed by generation suffices.
- *Parity tests.* None upstream (a host extension, like `OpenBasicWindow`).
- *by_design row.* A host extension beside `OpenBasicWindow`'s existing one.
- *Acceptance.* After `OpenBasicWindow(creds)` the getter returns `PairingCodesFor(creds)`
  and the window's generation; after the window closes, nothing (or the reopened own
  window's configured codes); an administrator's enhanced window: false.
- *What stays in go-fabric-server* (follow-up issue there): `bridgeapi.windowCodes`
  (`bridgeapi/commands.go`, `25fc68b`) answers the fresh window's codes instead of `null`;
  `TestPairingCodesFollowTheOpenWindow` expects them.
- *Open questions.* Should go-fabric-ui instead hand the host its window's codes (an
  `Options` hook)? The node is the one owner every surface shares, hence go-fabric.

## For B / the coordinator

### `changelog.md`, Unreleased (0.11.0)

Changed:

- `/ws` and `/bridge`: a numeric `message_id` is answered as the same number (its
  literal), as matterjs-server echoes the parsed value; before, it came back as a string
  (`7` → `"7"`). String ids are unchanged.
- `/bridge` `pairing_codes` answers `{qr_code, manual_code, window, generation}` and the
  `commissioning_window` event carries the same four keys beside its others: the codes of
  the window that is open (its kind and go-fabric generation), the configured ones while
  none is. While a window opened with other credentials runs (the pages' fresh window, an
  administrator's enhanced window) `qr_code` and `manual_code` are `null`, since go-fabric
  does not give its codes yet; before, the configured codes were named, which did not
  pair then.
- `/ws` `check_node_update`, `update_node`, `initiate_ota_upload`: the refusal
  (InvalidCommand, unchanged) says OTA updates are not wired in this server yet, instead
  of naming a go-fabric milestone that has closed.
- Go API: `protocol.ConnOptions.Nodes` is a `*atomic.Int64` the caller keeps, no longer a
  callback; `protocol.Request`, `Result` and `Error` carry `protocol.MessageID` instead
  of a string `MessageID`; `controllerapi.ErrServerClosed`; `client.Bridge.Pairing`.

Fixed:

- Both halves deadlocked for good once a client's connection was in backpressure mode
  (a slow or stalled reader — any `/bridge` client could cause it): the outbox cap read
  the node count through the server's lock, which the sender held. `/health`, `Shutdown`
  and every command hung.
- `Shutdown` is a barrier in both halves: a connection that arrived while it began is no
  longer served on the closed half, the calls in flight end before it returns, a
  subscription a call opened meanwhile is closed, and a fabric label change after it
  (the pages) is refused instead of panicking on the closing controller.
- `/ws`: `interview_node` on an imported test node no longer races `get_node`,
  `get_nodes` and `diagnostics`.
- `/ws`, `/bridge`: a response that does not encode is answered with an error under the
  request's `message_id`, so the call resolves.
- `/ws`, `/bridge`: a frame with a stray `}` or `]` after its object is refused.
- `/bridge`: re-declaring a device with its members in another order or its names in
  another case is `unchanged`, no longer a replacement that reset its state.
- `/bridge`: declarations are decoded and built one at a time; `set` and `host` wait for
  a declare, remove or forget in progress, so they act on the device that is served.
- `/bridge`: `result` refuses a status or cluster status outside 0–255 (the event stays
  pending); a member given twice in a declaration or a patch is refused; a value that
  does not encode (NaN) is logged; a command right after start answers NodeNotReady
  instead of a runtime error.
- `client.DialBridge` with `Options.Node` dials the right path for a URL with a query or
  a trailing slash.

### `docs/protocol.md`

- `:43` (wire bullets) replace "A numeric `message_id` is answered under its digits." with:
  "A `message_id` is answered as sent: a string as the string, a number as the same number
  literal — matterjs-server echoes the parsed value (`WebSocketControllerHandler.ts:939`,
  `:1142`, `:1152` at `0bd06f22`); absent or `null` is answered `\"\"`. The same holds on
  `/bridge`. A frame with anything but white space after its object is refused with
  `InvalidArguments` (8)."
- `:552` `pairing_codes` row: `{qr_code, manual_code, window, generation}` — "the codes
  that pair now: those of the open window (`window`: go-fabric's `WindowKind` — `none`,
  `own`, `basic`, `enhanced`, `administrator-basic`; `generation`: go-fabric's
  `WindowSnapshot.Generation`, the last window's while none is open), the configured ones
  while none is open and for a window opened on them; `null` codes while a window opened
  with other credentials runs (the pages' fresh window, an administrator's enhanced
  window), whose codes go-fabric does not give yet".
- `:724` `commissioning_window` row: `{open, own, commissioning_mode, discriminator,
  window_status, qr_code, manual_code, window, generation}` — "the last four as
  `pairing_codes` answers them for this window".
- OTA rows / `:17-20` (B's text per decision 28): the refusal reads "not implemented in
  go-fabric-server <v>; OTA updates are not wired in this server yet".
- `/bridge` `declare`: "A device whose declaration states the same as the served one —
  members in any order, names in any case — is `unchanged`." and "A member given twice
  in an object is refused." `result`: "`status` and `cluster_status` are 0–255; another
  value is refused and the event stays pending."

### Other B paths

- `docs/operations.md:617-620`: replace "While the page's window runs, `/bridge`'s
  `pairing_codes` still names the configured codes, which pair again once that window
  closed and the own window is back." with "While the page's window runs, `/bridge`'s
  `pairing_codes` names that window (`basic`, its generation) with `null` codes — the
  page's fresh codes are the page's (go-fabric gives them to no other surface yet) — and
  the configured codes again once the own window is back."
- `README.md:41` OTA row: "waits for go-fabric (milestone 5 phase 25)" → "not wired in
  this server yet (its own bundle after the review, decision 28)".
- `internal/daemon` uses `client.Bridge.PairingCodes` (signature unchanged; `""` while a
  fresh window runs): no change needed.

## Guards

Run on a `git archive` snapshot of HEAD (B's uncommitted files excluded), logs in
`$HOME/.cache/server-p1/A/logs/`:

- `make ci` @ `25fc68b`: exit 2 — build, vet, test green; lint one gocritic finding (`importShadow` in `encodeFailed`), fixed in `51fc8de` (`golangci-lint` on my packages: 0 issues).
- `make race` @ `25fc68b`: exit 0.
- `make test-386` @ `25fc68b`: exit 0.
- `FuzzDecodeRequest`, `FuzzDecodeDeclaration`, `FuzzDecodePatch` (20 s each) @ `25fc68b`: exit 0 each.
- `make ci` @ `0f09e02` (my last commit `51fc8de` plus B's `0f09e02`): exit 2 — one test failure, `TestICDCommands` (`s3_test.go:98`, register_icd "requires an active subscription"; B's ICD area), which passed 4 of 4 runs alone on the same snapshot: a load flake, not reproduced; `make lint` alone on that snapshot exit 0; every other package ok.
- Not run: `make cover-check`, `make vuln licenses secrets`, `make compat-python` (`/ws` moved: the `message_id` echo and the OTA text; the python client sends string ids) — the coordinator's integration run.

## Round 2 (after B finished; A alone in the worktree)

| Item | Status | Commit | Red test / evidence |
| --- | --- | --- | --- |
| 1. `make fuzz-smoke` hang on `FuzzDecodeDeclaration` seed `2376ac1953796811` | fixed; **caused by my data-90 change** (`281588a`, `uniqueKeys`) | `95b4171` | the seed hung (test timeout 20 s; stack in `uniqueKeys.func1`) and is committed as the regression; `TestUniqueKeysEndsOnBrokenJSON` (five broken documents, each bounded) |
| 2. err-06 / err-45, wire part | fixed | `ff808e3` | `TestFailedSaveIsNoInvalidArgument` (read-only storage directory): `set_wifi_credentials` answered error 8 |
| 3. changelog and docs lines | applied | `3a70965` | — |
| 4. `TestICDCommands` under load | test made robust | `2015017` | not reproduced: 20 plain and 20 `-race` runs alone all passed; the cause is read from the failure text |

- **Cause of the hang.** The seed's initial patch holds an unterminated string. On a token
  error inside an object `uniqueKeys` returned nil to its caller, whose loop asked
  `dec.More()` again. `json.Decoder` does not move past a syntax error, so `More` kept
  peeking the same bad byte (true) and `Token` kept failing: an endless loop in this
  server's code, not in go-fabric. It did not exist at `fc967a5`/`1f499e2` (no `uniqueKeys`
  then); the goroutine stack names `uniqueKeys.func1`, so no checkout of the old trees was
  needed. Now every token error ends the walk with an internal sentinel, and not-JSON is
  still left to the strict decoder to report. No go-fabric issue.
- **err-06 wire part.** `settingError` (`cmd_server.go`): `isInvalidSetting` →
  `InvalidArguments`, else `UnknownError`, for `set_wifi_credentials` and
  `set_thread_dataset` (the removes and the label already answered `UnknownError`).
  `credentialError` (`host.go`): `ErrInvalidCredential` only for a refused value, on
  `SetWiFiCredential` and `SetThreadDataset`; a failed save is returned unwrapped (500 on
  the pages).
- **Docs.** B's OTA text (`docs/protocol.md:17-20`, the row at `:128`, the changelog
  Changed line) says "not implemented in this server yet … a bundle of its own". It agrees
  with the refusal text ("OTA updates are not wired in this server yet"), so I added no
  second OTA changelog line. I extended B's `server.json` Fixed line with the wire mapping
  instead of writing a duplicate.
- **TestICDCommands.** It waited for `available` before `register_icd`. Since S16 a node is
  available while Reconnecting too (matterjs-server's rule), so under the load of
  `make ci` the registration could meet a subscription being re-established, which
  go-fabric refuses ("requires an active subscription", the text of the `0f09e02`
  failure). The test now retries that refusal only, within `waitFor`'s 30 s. This is a test
  fix, not a server change: the refusal is go-fabric's correct answer for a stale mode.

### Round 2 guards

All run at HEAD `2015017`, in the worktree (alone), in the background; logs and summary in
`$HOME/.cache/server-p1/A/logs2/`. HEAD was unchanged after the run, with no
uncommitted entries.

- `make ci` exit 0
- `make race` exit 0
- `make test-386` exit 0
- `make cover-check` exit 0
- `make fuzz-smoke` exit 0 (`FuzzDecodeDeclaration` included, with the committed seed)
- `make vuln` exit 0, `make licenses` exit 0, `make secrets` exit 0
- `make release` exit 0
- `make compat-python` exit 0 (`PYTHON=$HOME/.cache/venv-server-compat/bin/python`)
- `make docker` exit 0, `make addon-image` exit 0. 7 GB were free before them and 6.4 GB
  after. The images `go-fabric-server:v0.10.0-40-g2015017` and the add-on image stay in
  the local docker store; remove them if space is needed.

## Round 3 (pre-merge findings SR-P1-*-190…196)

| Row | Fix | Commit | Red test |
| --- | --- | --- | --- |
| SR-P1-conc-190 | `controllerapi`: a server life context that `Shutdown` cancels first; `commissionContext` and `resync_icd`'s restore derive from it (`detached`, `detachedFrom`), so the barrier's wait for the calls is short by construction. Daemon: `shutdownHalves` runs every half's `Shutdown` at once, each within its own `halfShutdownBudget` (5 s); the HTTP server gets 5 s of its own. `addon/config.yaml` `timeout: 60`; the systemd unit `TimeoutStopSec=60`; `docs/operations.md` "Stopping" (docker `--stop-timeout 60` / `stop -t 60`, compose `stop_grace_period`, the cancelled commissioning); changelog | `ac08771` | `TestShutdownEndsDetachedWork` (Shutdown took 10 s; the commissioning context never ended); `TestShutdownHalvesBounded` (against `shutdownHalves` extracted with the old shared sequential context: 10 s, and the bridge half's context was gone) |
| SR-P1-doc-191 | `pairing_codes` row and changelog: the pages' fresh window — not yet (go-fabric #665); an administrator's enhanced window — never (the node holds only the verifier) | `4f9bfcd` | — (docs) |
| SR-P1-doc-192 | `docs/protocol.md` names `thingfabric/go-fabric#666` (search timeout), `#664` (value JSON codec), `#665` (window codes) in place of review IDs; `docs/operations.md` names #665; the changelog states the #664/#666 limits | `4f9bfcd` | — (docs) |
| SR-P1-data-193 | `writeFileAtomic` reports a failed directory sync after a successful rename as `notDurable`; `update` then makes the copy the store's (memory follows the file), logs `fabricserver.settings.sync` and answers success. "after which nothing changed" and the changelog hold again | `fce9895` | `TestUpdateAfterAFailedDirectorySync` (`syncSettingsDir` test seam): answered "sync failed" and kept the old label |
| SR-P1-data-194 | `update` copies `s.data` whole and clones the slices | `8b2a011` | none possible (no field is missing today); guard `TestUpdateCarriesEveryField`, whose fixture must set every field, so a new field fails it |
| SR-P1-life-195 | (a) a Create whose rollback cannot stop the node keeps the half in `stranded`, whose key `allocKey` skips; (b) `stopAll` stops the `unreset` and `stranded` halves after the running ones; changelog | `1b33ba3` | `TestCreateRollbackThatCannotStop` (the next Create took the key "kitchen"), `TestStopAllStopsAnUnresetNode` (the node was left running) |
| SR-P1-cfg-196 | `warnWebAdmin` logs only with `--web` (where `checkWebAdmin` has made the acceptance a condition) | `bfd2424` | `TestWarnWebAdmin` (`--web-admin` without `--web` warned) |

- Supervisor fact for `timeout:` (`../supervisor` at `2c41fc3`):
  `supervisor/apps/validate.py:558-559`
  `vol.Optional(ATTR_TIMEOUT, default=10): vol.All(vol.Coerce(int), vol.Range(min=10, max=300))`.
  `apps/model.py:266-267` describes it as the "timeout of app for docker stop", and
  `docker/interface.py:574` passes it to the container's stop. 60 covers 5 s for the halves,
  5 s for the HTTP server and 30 s of teardown budget.
- What a cancelled commissioning does at shutdown (go-fabric v0.32.0
  `controller/controller.go:1136-1150`, `controller/commissioner/commissioner.go:406-423`):
  it is given up as a caller's cancellation, go-fabric expires the device's fail-safe
  (waiting at most 2 s) and the device rolls back. A commissioning that has already sent
  CommissioningComplete finishes. This is stated in `docs/operations.md`, the changelog and
  the `Shutdown` / `commissionContext` comments.
- `/ws` moved: commissioning and `resync_icd` end at shutdown. `make compat-python` was
  therefore run.

### Round 3 guards

All run at HEAD `bfd2424`, in the worktree, in the background; logs and summary in
`$HOME/.cache/server-p1/A/logs3/`. HEAD was unchanged after the run, with no
uncommitted entries.

- `make ci` exit 0
- `make race` exit 0
- `make test-386` exit 0
- `make cover-check` exit 0
- `make fuzz-smoke` exit 0
- `make vuln` exit 0, `make licenses` exit 0, `make secrets` exit 0
- `make release` exit 0
- `make compat-python` exit 0
- `make docker`, `make addon-image`: **skipped**. 6 GB were free (5.6 GB after the run),
  not more than 6 GB. No image was built, so there was none to remove. Neither image build
  ran on the Round 3 changes: `addon/config.yaml` (the `timeout:` key) and the systemd unit
  changed, but their files were not built here.
