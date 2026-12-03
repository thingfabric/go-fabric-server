# Phase 1, unit B — the bridge half and the wire

- Unit: B (bridge half and wire), reviewer on Opus, read only.
- Baseline: `fc967a5` (worktree HEAD `95c900e` adds only the brief; `git diff --stat fc967a5 HEAD -- bridgeapi client protocol controllerapi` is empty).
- Pinned sources: go-fabric `v0.29.0` (module cache), matterjs-server `0bd06f22` (`git show`), coder/websocket `v1.8.15`.
- Files read (lines): `bridgeapi/declare.go` 263, `commands.go` 689, `hooks.go` 204, `kit.go` 493, `conn.go` 215, `surface.go` 83, `doc.go` 23; `client/client.go` 322, `bridge.go` 195, `commands.go` 229; `protocol/codec.go` 148, `envelope.go` 121, `conn.go` 588, `doc.go` 22. Tests: `bridgeapi/*_test.go` (names, `kit_internal_test.go`, `fuzz_internal_test.go`, the harness), `protocol/conn_test.go`, `codec_test.go` (names, `Nodes` use). Context only: `bridgeapi/api.go` (unit S), `controllerapi/api.go:185-216`, `:306-310`, `:399`, `cache.go:405-506` (unit C).
- Probes, all in a copy under `$HOME/.cache/server-p1/B/repo` (`GOTMPDIR=$HOME/.cache/gotmp-server`):
  - P1 `go test ./bridgeapi -run TestProbeEmitUnderBackpressure -v` (internal; a `protocol.Conn` over a socket whose Write blocks, `Nodes` wired as `api.go:220`, `HighWater` 1024, four `s.emit` of 2 KiB).
  - P2 `go test ./controllerapi -run TestProbeWSEmitUnderBackpressure -v` (internal; the same with `Nodes: s.NodeCount` as `controllerapi/api.go:399`, `s.emitLocked` under `s.mu`).
  - P3 `go test ./bridgeapi -run 'TestProbeNullableWire|TestProbeNullablePatch' -v` (`wireFields`, `decodeResponse`, Thermostat `decodePatch`).
  - P4 `go test ./bridgeapi -run TestProbeCanon -v` (canonical form of a reordered declaration).
  - P5 `go test ./protocol -run TestProbeTrailing -v` (`DecodeRequest` with trailing `}` / `]` / `x`).
  - P6 `go test ./bridgeapi ./protocol ./client -coverprofile=…` and `go tool cover -func` (functions below 75 %).

## Findings

| ID | Sev. | `file:line` | Claim |
| --- | --- | --- | --- |
| SR-P1-conc-80 | high | `protocol/conn.go:385-388`; `bridgeapi/conn.go:217-234`; `bridgeapi/api.go:220` (unit S); `controllerapi/api.go:399`, `cache.go:478-506` (unit C) | `ConnOptions.Nodes` is called under the connection's lock while every sender of both halves holds its server's `s.mu`, and both `Nodes` callbacks take `s.mu`: the first ordered or coalescable send in queued mode self-deadlocks the half |
| SR-P1-brdg-81 | medium | `bridgeapi/kit.go:416-436`, `:347-357`, `:204-247` | go-fabric's `spec.Nullable[T]` has no JSON form: `command` fields and struct members go out as `{"Null":…,"Value":…}`, a patch or response written to the published schema is refused, and a `null` response member arrives as a non-null zero |
| SR-P1-test-82 | low | `bridgeapi/kit.go:347`, `hooks.go:199`, `kit_internal_test.go:90-104`; `protocol/conn_test.go` | The command-response path (`decodeResponse` 28.6 %), a client gone with an event pending (`failPendingLocked` 33.3 %) and backpressure through either half are untested; `TestWireNames` uses stand-in structs |
| SR-P1-brdg-83 | low | `bridgeapi/declare.go:201-205`; `commands.go:244` | The "canonical" form of a declaration is `json.Marshal` over raw members: the same declaration with members in another order, or a cluster name in another case, is "replaced" (state back to `initial`) instead of "unchanged" |
| SR-P1-bound-84 | low | `bridgeapi/commands.go:222`, `:226`; `bridgeapi/conn.go:81-92`; `api.go:101`, `:216` (unit S) | A declaration is decoded and every device built before `declMu`: 64 in-flight declares of up to 16 MiB each build at once |
| SR-P1-conc-85 | low | `bridgeapi/commands.go:399-431`, `:442-485` | `set` and `host` take no `declMu`: one racing a `declare` that replaces the device lands on the outgoing device and is lost, answered `{}` |
| SR-P1-data-86 | note | `protocol/codec.go:196-201`; `bridgeapi/declare.go:69-74` | `dec.More()` lets a trailing `}` or `]` through: `{"message_id":"1","command":"x"}}` is accepted |
| SR-P1-brdg-87 | note | `bridgeapi/commands.go:596-598`; `hooks.go:71-79` | `result` accepts a status or cluster status outside 0–255: the client gets `{}`, the controller FAILURE, nobody is told |
| SR-P1-err-88 | note | `bridgeapi/api.go:132-135` (unit S); `commands.go:221`, `:511`, `:547`, `:615`, `:625` | `Start` sets `started` before it stores the node; a request in that window dereferences a nil node (recovered as UnknownError with a runtime error text) |
| SR-P1-err-89 | note | `bridgeapi/kit.go:424-436` | `toWire` turns a marshal error (a NaN or Inf float in state, a write or a command) into `null` without a log |
| SR-P1-data-90 | note | `bridgeapi/declare.go:54`; `kit.go:209-210` | A duplicate JSON key in a declaration's `clusters` or in a patch is taken last-wins silently, although the document is decoded "strictly" |
| SR-P1-api-91 | note | `client/bridge.go:46-51` | `DialBridge` appends `/<node>` to the raw URL string: a URL with a query or a trailing slash gets a wrong path |
| SR-P1-err-92 | note | `bridgeapi/conn.go:98-105` | The fallback error frame of a response that does not encode has no `message_id`: the client's call waits until its own deadline |

## Details

### SR-P1-conc-80 (high) — self-deadlock of both halves under backpressure

- Claim. `enforceCapLocked` calls `c.opts.Nodes()` with `c.mu` held (`protocol/conn.go:381-389`, reached from `enqueueLocked` `:366-376`, i.e. every `SendOrdered`/`SendCoalescable` once the connection is queued). The bridge half wires `opts.Nodes = func() int { _, n := s.Health(); return n }` (`bridgeapi/api.go:220`), and `Health` takes `s.mu` (`api.go:166-170`); every bridge event is sent under `s.mu` (`emit`/`emitLocked`, `bridgeapi/conn.go:217-234`; `poll`, `await`, `startListening`). The controller half wires `opts.Nodes = s.NodeCount` (`controllerapi/api.go:399`), which takes `s.mu` (`:306-310`), and sends every event under `s.mu` (`emitLocked`, `cache.go:476-506`, "the caller holds s.mu"). `sync.Mutex` is not reentrant, so the first queued send blocks forever while holding both `s.mu` and `c.mu`.
- Reach. The connection is queued once more than the high-water mark (1 MiB) is handed to the socket and unwritten — a slow or stalled peer, the case the send path exists for. Then: every bridge command (`s.device`, `declare`), `GET /health` (`Health`), the controllers' writes and commands to bridged devices (`await` locks `s.mu`, `hooks.go:143`), the node observers (`OnFabricAdded`, `OnWindowTransition` → `emit`) and `Shutdown` (`api.go:178`) block for good; the watchdog (`conn.go:457-464`) and keepalive (`:486-491`) need `c.mu` and cannot terminate the connection, and the writer blocks on `c.mu` after its write (`:569`). On `/ws` the same holds for the whole controller half, triggered by a slow Home Assistant (trusted, but slow is not hostile).
- Reference. matterjs-server calls `getNodeCount` synchronously on its single thread (`packages/ws-controller/src/server/WebSocketConnection.ts:51`, the option; `:234`, the call in the cap; no lock exists), so the Go translation introduced the lock order.
- Measured. P1: `PROBE emit blocked 2s; s.mu free: false` (`--- FAIL: TestProbeEmitUnderBackpressure (2.00s)`); a first version that called `c.send.Queued()` in the timeout branch hung the test binary until `timeout 60` killed it (`c.mu` held by the blocked sender). P2: `PROBE /ws emit blocked 2s; s.mu free: false` (`--- FAIL: TestProbeWSEmitUnderBackpressure (2.02s)`).
- Inferred. The end-to-end hang of `/health`, shutdown and the node's write path follows from the lock graph above; not run end to end.
- Fix. Make `Nodes` lock-free: each half keeps its count in an `atomic.Int64` updated where `s.devices`/`s.nodes`/`s.testNodes` change, and `Nodes` reads it; state in `ConnOptions.Nodes`' doc that it runs under the connection's lock and must not block or take a lock a sender may hold. Red tests: P1 and P2 as regression tests in `bridgeapi` and `controllerapi` (a blocking socket, a small `HighWater`, sends under the half's lock, a 2 s bound), plus a `protocol` test whose `Nodes` is called while the caller holds a lock (the guard of the class: every `Conn` user in the tree goes through a queued send in a test).

### SR-P1-brdg-81 (medium) — nullable values in the bridge wire

- Claim. go-fabric's generated request, response and struct types hold a nullable field as `spec.Nullable[T]` (`cluster/spec/codec.go:330-333` at v0.29.0: `struct{ Value T; Null bool }`, no `MarshalJSON`/`UnmarshalJSON`; 45 typed packages use it, e.g. `levelcontrol/definition_gen.go:117-122` `MoveToLevelRequest.TransitionTime`, `thermostat/definition_gen.go:330-335` `PresetStruct`, `doorlock/definition_gen.go:1422-1433` `GetUserResponse`). The bridge half converts with plain `encoding/json` (`toWire` `kit.go:424-436`, `rename` `:438-467` keeps the unknown `Null`/`Value` keys; `decodeResponse` `:347-357`; the member decode in `decodePatch` `:239-246`). So (a) a `command` event's `fields`, and `write`/`changed`/`start_listening` values of struct attributes, carry `{"Null":…,"Value":…}`; (b) a patch that follows `GET /schema/declaration` (`$defs/0201_PresetStruct`: `builtIn` boolean|null, `presetHandle` base64|null) is refused; (c) a response member `null` decodes to `{Value: zero, Null: false}`, so the controller receives the zero value instead of null; a value (`"bob"`) is refused. `docs/protocol.md:619-627`, `:686-688` promise fields and members "by name" with `null` for null.
- Measured. P3: `PROBE command fields: {"level":10,"optionsMask":0,"optionsOverride":0,"transitionTime":{"Null":true,"Value":0}}`; `PROBE response userName string: err=response: member userName: string is not a valid object`; `PROBE response userName null: err=<nil> resp.UserName={Value: Null:false}`; `PROBE schema-valid patch: err=initial.presets: member 0.presetHandle: string is not a valid object`; the Go shape `{"presetHandle":{"Value":"AQ==","Null":false},…}` is accepted.
- Inferred. Every host handling a command with a nullable field (MoveToLevel, Move, Step and the other level/colour commands' `transitionTime`) or answering one with a nullable response member is affected; ha2fabric's handlers would see an object where the docs promise a number.
- Fix. Convert through the snapshot's types, not through `encoding/json`'s view of the Go type: `toWire`/`rename` map a `Nullable` (detected by reflection: a struct with exactly `Value` and `Null`) to `null` or its value; the decoders map `null`/value into it (a `reflect`-based pre-pass or go-fabric giving `Nullable` JSON methods — if go-fabric should own it, an upstream issue for `spec.Nullable` `MarshalJSON`/`UnmarshalJSON`). Red tests: P3's three cases as assertions, and `TestWireNames` on go-fabric's real `PresetStruct` instead of stand-ins.

### SR-P1-test-82 (low) — untested paths of the bridge half

- Claim. (a) No test answers a command event with a `response` (P6: `decodeResponse` 28.6 %; `inprocess_test.go:124-159` always passes `nil`); (b) no test disconnects a client while an event is pending (`failPendingLocked` 33.3 %: the loop body never runs); (c) no test of `protocol`, `bridgeapi` or `controllerapi` sets `ConnOptions.Nodes` or drives a half into queued mode (`grep -n Nodes protocol/conn_test.go` empty; `grep -rn 'Queued()\|HighWater'` over the halves' tests empty), which hid conc-80; (d) `TestWireNames` (`kit_internal_test.go:90-104`) builds its own structs, which hid brdg-81. `client` has no tests of its own (0 % in-package; its floor of 81 is met through the other packages' tests).
- Measured. P6 output lines quoted above.
- Fix. Tests for (a)–(d); (c) and (d) are the red tests of conc-80 and brdg-81.

### SR-P1-brdg-83 (low) — non-canonical "canonical" form

- Claim. `b.canon` is `json.Marshal(declDevice)` (`declare.go:201-205`); `Clusters` is a `map[string]json.RawMessage`, whose values are copied verbatim (compacted), so the member order inside a cluster entry or an `initial`, the order of `features`, and the case of a cluster name (matched without regard to case, `kitByName`) change it. `cmdDeclare` then replaces the device (`commands.go:244-248`), which resets its state to `initial` and drops what `set` stored since.
- Measured. P4: `PROBE equal canon for reordered members: false`.
- Inferred. A client that builds the document from an unordered map (any non-Go host) re-declares with spurious replacements.
- Fix. Canonicalise after decoding: marshal the decoded patches (`k.decodePatch` result) and the resolved cluster ids, feature bits and command ids, not the raw text. Red test: two declarations differing only in member order and name case answer `unchanged`.

### SR-P1-bound-84 (low) — declarations built before the lock

- Claim. `cmdDeclare` calls `decodeDeclaration` (`commands.go:222`) before `s.declMu.Lock()` (`:226`), and the reader runs up to `MaxInFlight` (64, `api.go:101`) requests at once (`conn.go:81-92`), each frame up to 16 MiB (`api.go:216`). 64 declarations of up to 8192 devices each are decoded and built (`device.New`, `follow`) concurrently, only to be applied one after the other.
- Inferred (not measured): peak memory is about 64 × (frame + decoded document + built devices).
- Fix. Take `declMu` before decoding (the build is cheap compared with the batch) or a dedicated one-slot semaphore for declare. Red test: 64 concurrent declares and an assertion on the number decoding at once (a counter in a test seam).

### SR-P1-conc-85 (low) — `set`/`host` beside a replacing `declare`

- Claim. `cmdSet` and `cmdHost` look the device up (`s.device`, `commands.go:384-395`) and act on it without `declMu`; a `declare` that replaces the key (`:247-248`, `:321-325`) puts a new device in place built from `initial`. A `set` in between is applied to the outgoing device and answered `{}`, but never reaches the served one.
- Inferred. The client may send both concurrently (64 in flight); ordering is its own, but the answer `{}` claims success for a change no controller sees.
- Fix. Take `declMu` in `set` and `host` (or a per-key lock), or re-check after the call that `s.devices[key]` is still `b` and answer an error otherwise. Red test: a `set` held in a test seam while a replacing `declare` commits.

### SR-P1-data-86 (note) — trailing `}` or `]` accepted

- Claim. `json.Decoder.More` reports false before `}` and `]`, so `DecodeRequest` (`codec.go:199`) and `strict` (`declare.go:72`) accept a frame with a stray closing bracket.
- Measured. P5: `{"message_id":"1","command":"x"}} -> err=<nil>`, `…}] -> err=<nil>`, `…} x -> err=error 8: the message has data after its JSON object`.
- Fix. After `Decode`, require `dec.Token()` to return `io.EOF`. Red test: P5's first two cases refused.

### SR-P1-brdg-87 (note) — `result` status not range-checked

- Claim. `cmdResult` stores any `int` status (`commands.go:597-598`); `asStatus` maps only 0–255 to a `contract.StatusError` (`hooks.go:71-79`) and lets anything else through as a plain error (FAILURE). The client gets `{}` for a status that was not used.
- Fix. Refuse a status or cluster status outside 0–255 with `InvalidArguments` in `cmdResult`, the event staying pending. Red test: `result` with `status: 300` is refused and a second, valid `result` is taken.

### SR-P1-err-88 (note) — node stored after `started`

- Claim. `Start` sets `started` (`api.go:132`) before `s.node.Store(n)` (`:135`); `ServeHTTP` admits a client on `started`, and `declare`, `remove`, `forget`, `pairing_codes`, `node_info` dereference `s.node.Load()` without a nil check (only `surface` checks, `surface.go:341-344`). A request in the window panics; `dispatch` recovers it as UnknownError with Go's runtime text.
- Inferred; the window is the two statements.
- Fix. Store the node before the flag (guarding the double start with its own CAS), or check the node in `dispatch` once (NodeNotReady).

### SR-P1-err-89 (note) — marshal errors become `null`

- Claim. `toWire` returns `nil` when `json.Marshal` fails (`kit.go:425-428`), e.g. a NaN or Inf `float32`/`float64` in a state, a write's value or a command field; the host sees `null` and nothing is logged.
- Inferred.
- Fix. Encode non-finite floats explicitly or log the failure once per cluster with the attribute.

### SR-P1-data-90 (note) — duplicate keys taken last-wins

- Claim. `clusters` is decoded into a Go map (`declare.go:54`) and a patch into `map[string]json.RawMessage` (`kit.go:209-210`); a duplicate key keeps its last value silently, while differing case is caught (`kit.go:227-229`, `declare.go:166-168`).
- Inferred (encoding/json behaviour).
- Fix. A token-level duplicate check in `strict` and `decodePatch`, refusing with the path.

### SR-P1-api-91 (note) — node segment appended to the raw URL

- Claim. `DialBridge` does `url += "/" + PathEscape(node)` (`client/bridge.go:47-51`); `ws://h/bridge?x=1` becomes `ws://h/bridge?x=1/node`, `ws://h/bridge/` becomes `ws://h/bridge//node`.
- Fix. `neturl.Parse` and `JoinPath`. Red test: both URLs dial `/bridge/<node>`.

### SR-P1-err-92 (note) — fallback error without message id

- Claim. When a result does not encode, `reply` sends `Errorf(UnknownError, …)` without the request's `message_id` (`bridgeapi/conn.go:101-102`); `start_listening`'s fallback sets it (`:208-210`). The client matches by id and waits until its own deadline.
- Fix. Pass the message id into `reply` and set it on the fallback.

## Clean

- `protocol/envelope.go`: clean (codes and schema numbers checked against `WebSocketMessageTypes.ts:73-110` and `WebSocketControllerHandler.ts:114`, `:119` at `0bd06f22`).
- `protocol/doc.go`, `bridgeapi/doc.go`, `bridgeapi/surface.go`: clean.
- `bridgeapi/hooks.go`: clean beyond brdg-87 (the result/deadline hand-over under `s.mu` is race-free; go-fabric runs the write veto outside its server mutex, `cluster/spec/server.go:441-470`, `:500-540` at v0.29.0, so no lock-order inversion with `dumpLocked`'s `Get`; status 0 answers FAILURE upstream, `contract/status.go:21-22`).
- `protocol/conn.go` beyond conc-80: the send path, cap, watchdog and keepalive match `WebSocketConnection.ts:44-71`, `:127-136`, `:328-339` at `0bd06f22`.
- `client/client.go`, `client/commands.go`: clean (the token only in the header; pending calls closed on failure).

## Not settled

- The deadlock's end-to-end effect on a running daemon (Home Assistant on `/ws`, ha2fabric on `/bridge`) was measured only at the half's level (P1, P2), not through the daemon and a real WebSocket; phase 2 (X1–X3) should run it with a non-reading client.
- Whether `spec.Nullable` should get its JSON form in go-fabric (an upstream issue) or the bridge half should convert it: a decision of the fix wave (brdg-81); the published `declaration.schema.json` (generated, unit D) already states the intended shape.
- bound-84 is inferred: the memory figure of 64 concurrent 16 MiB declarations was not measured.
- Whether the numeric `message_id` answered as a string (`codec.go:209-212`, documented `docs/protocol.md:43`) is a deliberate difference: matterjs-server echoes the value as parsed (`WebSocketControllerHandler.ts:939`, `:1142`); left to unit C (the `/ws` wire), not raised here.
