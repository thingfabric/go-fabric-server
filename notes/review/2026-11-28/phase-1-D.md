# Phase 1 — unit D (daemon beyond S, generator, schema lookups, cmd, version, boundary)

- Unit: D. Reviewer: Opus. Baseline `fc967a5` (worktree `review/p1` at `95c900e`, which adds only the brief; `git diff --stat fc967a5 HEAD` = 1 file under `notes/briefs/`).
- IDs: SR-P1-<theme>-110 … 120.
- Pins read: go-fabric `v0.29.0`, go-fabric-ui `v0.16.0` (module cache `$HOME/go/pkg/mod`), matterjs-server `0bd06f22` (`git -C ../matterjs-server show`).

## Files read

| File | Lines | Part |
| --- | --- | --- |
| `internal/daemon/run.go` | 906 | `Run` (285–583) without the flag/listener/token lines of S, `checkBridgeLabel` … `controllerOptions` (599–906) |
| `internal/daemon/registry.go` | 457 | all |
| `internal/daemon/nodes.go` | 384 | all |
| `internal/daemon/noderadio.go` | 171 | all |
| `internal/daemon/operation.go` | 85 | all |
| `internal/daemon/surface.go` | 103 | all |
| `internal/daemon/web.go` | 190 | 40–190, for the `fabricui.Options` boundary only (unit S's file) |
| `internal/daemon/controllerui.go` | 108 | all, for UR-P4-api-391 (unit S's file) |
| `internal/gen/{main,snapshot,gen,bridge,gen_test}.go` | 47 / 239 / 530 / 261 / 46 | all |
| `protocol/schema/{lookup,model}.go` | 175 / 165 | all; `secret_test.go` (277) skimmed |
| `cmd/fabric-server/main.go` | 39 | all |
| `internal/version/version.go` | 43 | all |
| Tests | — | `nodes_test.go`, `controllerui_test.go` (217–407), test lists of `daemon_test`, `multinode_test`, `noderadio_test`, `operation_test`, `surface_test`, `label_test`, `proxy_test`, `ble_test`, `fuzz_internal_test` |
| Boundary | — | go-fabric `controller/open.go:64-74`, `controller/controller.go:250-253`, `controller/ota.go:38-68`, `:148-153`, `controller/dcl/snapshot/snapshot.go:117-135`, `node/node.go:1552-1570`, `node/metrics/expvar/expvar.go:55-78`; go-fabric-ui `fabricui/options.go` (Options), `registry.go:15-110`, `:270-360`, `controller.go:40-58`, `:945-1000`, `handlers_controller.go:395`, `:1741-1768`, `gofabric/gofabric.go:54-97`, `:765-776`; `internal/arch/arch_test.go:20-90` |

## Probes run (all under `$HOME/.cache/server-p1/D/`)

1. `go test -count=1 ./internal/gen ./protocol/schema` → `ok … internal/gen 0.714s`, `ok … protocol/schema 0.087s` (the committed output is current).
2. Python over `protocol/schema/schema.json` and `tables_gen.go`: the `x-bitmap-bits` of every bitmap with a multi-bit member against the tables (SR-P1-gen-111).
3. Python over `tables_gen.go`: duplicate cluster ids/names (case-folded) and device-type ids/names → none (135 clusters, 91 device types): `ClusterByName`, `DeviceTypeByName` lose nothing to case folding.
4. Python over `declaration.schema.json`: `devices` and `key` schema against `bridgeapi/declare.go:86-87` (SR-P1-gen-116).
5. `go build -o $D/fabric-server ./cmd/fabric-server`; `fabric-server --storage-path $D/st1 --listen unix:$D/st1/s.sock --controller --bridge --bridge-listen 127.0.0.1:0 --bridge-extensions NOPE-typo` (SR-P1-cfg-114).
6. `go doc thingfabric.dev/go-fabric/controller Config.OTA` (SR-P1-adpt-110).
7. `git grep` for the event source, the OTA route, schema lookup users, `reset_failed` in tests.

## Findings

| ID | Sev. | `file:line` | Claim |
| --- | --- | --- | --- |
| SR-P1-adpt-110 | low | `internal/daemon/run.go:436-444`; `controllerapi/dispatch.go:104-106`, `:117` (unit C); `docs/protocol.md:17-20` | go-fabric's controller has had its OTA push (`controller.Config.OTA`, the update manager) since milestone 5 phase 25 closed; the daemon sets no `OTA`, and `/ws` still answers `check_node_update`/`update_node`/`initiate_ota_upload` with "needs the OTA provider on go-fabric's controller (milestone 5 phase 25 …)" — a gap reason that no longer holds |
| SR-P1-gen-111 | low | `internal/gen/gen.go:495-503` (against `:254-270`) | `schema.json`'s `x-bitmap-bits` gives a multi-bit member its field id, not its bit, and drops its width: `OperationalStatusBitmap` Lift 1 / Tilt 2 (bits 2 / 4), `HVACSystemTypeBitmap` HeatingStage 1 (bit 2); the Go tables are right |
| SR-P1-err-112 | low | `internal/daemon/nodes.go:234-241`; `registry.go:309-325` | A registry `Delete` whose `node.FactoryReset` fails (or whose `Stop` then fails) logs a warning, removes the entry and the store files and returns nil: the pages report the node deleted, its controllers were never told, contrary to `fabricui.NodeRegistry.Delete`'s contract; no test covers the path |
| SR-P1-conc-113 | low | `internal/daemon/run.go:488`, `:494`, `:537`, `:543`; `nodes.go:171`; `cmd/fabric-server/main.go:32-33` | The deferred shutdown (camera, controller, every node's `Stop`) runs on `context.WithoutCancel(ctx)` without a deadline, `Stop`'s error is discarded, and `signal.NotifyContext` keeps catching SIGINT/SIGTERM until `Run` returns: a hanging stop holds the daemon until a supervisor SIGKILLs it, and a second Ctrl-C does nothing |
| SR-P1-cfg-114 | note | `internal/daemon/run.go:520-522`, `:538`, `:650` (via `surfacePolicies`) | `--node-limit`, `--bridge-extensions`/`--bridge-spec-level`/`--bridge-profile` and `nodes.json` are validated only after the controller has opened (and resealed) its database, started and advertised on mDNS, and the default node has started; a typo stops the daemon after that, against the file's own rule "before anything opens" (`:593-598`) |
| SR-P1-adpt-115 | note | `internal/daemon/run.go:810-814`; `internal/arch/arch_test.go:44-46` | The development trust path drops `snapshot.Embedded`'s `ErrMalformed` beside a partial snapshot, where `controller.ProductionTrust` returns it; the allowlist keeps `controller/dcl/snapshot` for "no one-call production store (Q10)", which closed — the remaining need is a development store, a facade gap |
| SR-P1-gen-116 | note | `internal/gen/bridge.go:225`, `:247` | `declaration.schema.json` does not state the phase-0 caps (SR-P0-bound-67): `devices` has no `maxItems` 8192, `key` no bound of 256 bytes (`bridgeapi/declare.go:86-87`) |
| SR-P1-api-117 | note | `internal/daemon/run.go:545`; `web.go:50` | `fabricui.NewEvents()` is handed to the pages as `Options.Events` and nothing ever publishes into it: a dead source (the field is optional; nil is the honest value) |
| SR-P1-api-118 | note | `protocol/schema/lookup.go:17`, `:25`, `:64`, `:68`, `:83-86`, `:150-162` | The public package hands out its tables and embedded bytes for in-place mutation (`Clusters()`, `*Cluster` from the lookups, `JSONSchema()`, `DeclarationSchema()`: "the caller must not modify"); `GlobalAttributeID` is case-sensitive where every other name lookup folds case; `ResponseByName` has no caller |
| SR-P1-cite-119 | note | `protocol/schema/lookup.go:136` | Cites `WebSocketControllerHandler.ts:1783` for matterjs-server's `camelize(commandName)`; at `0bd06f22` it is `:1781` |
| SR-P1-doc-120 | note | `cmd/fabric-server/main.go:6` | "the bridge half arrives with S2": the bridge half has been served since S2 |

Counts: 0 high, 0 medium, 4 low, 7 note.

## Details

### SR-P1-adpt-110 (low) — the OTA push is go-fabric's now; the server neither wires it nor says so

- Claim: `Run` builds `controller.Config` (`run.go:436-444`, `:469-470`) with no `OTA`. go-fabric `v0.29.0` `controller/controller.go:250-253`: "OTA, when set, turns on the OTA push: the update manager and the OTA provider on the controller's endpoint tree"; `controller/ota.go:38-68` (`OTAConfig`: images, consent, hooks); `controller/softwareupdate/manager.go:1770` `CheckForUpdates`, `:1841` `QueryUpdates`, `:2251` `ForceUpdate`. go-fabric `notes/parity/matter_behaviour_findings.md:43-47`: the controller-side software-update manager (milestone 5 phase 25, `controller/softwareupdate`) closed in the milestone-6 sweep (2026-10-28). The server still routes the three commands to `otaRoute` = "the OTA provider on go-fabric's controller (milestone 5 phase 25: …)" (`controllerapi/dispatch.go:104-106`, `:117`, unit C) and `docs/protocol.md:17-20` tells clients the command waits for that route.
- Carried UR-P4-test-403 on the host side: the host passes go-fabric-ui's adapter, whose `SoftwareUpdates()` is nil without a manager (`gofabric/gofabric.go:770-775`), so the pages answer `ListUpdates` with `available: false` and the check with 503 "No OTA provider" (`handlers_controller.go:1741-1768`); an update check where one product fails cannot occur on this host today. It becomes a host test the day `OTA` is wired.
- Measured: `go doc thingfabric.dev/go-fabric/controller Config.OTA` → "OTA, when set, turns on the OTA push …"; probe 5's log: `controller.serve.endpoints endpoints=2 camera=true ota=false`.
- Inferred: matterjs-server's `check_node_update`/`update_node` map onto `QueryUpdates`/`ForceUpdate` with consent; the exact mapping (and `initiate_ota_upload`, which needs an upload path) is a reference read for the planner, not settled here.
- Proposed fix: an issue in this repository (owner's scope call): wire `controller.Config.OTA` (images under `--storage-path`, consent policy), map the three commands at matterjs-server's shapes, add the host test of UR-P4-test-403 then; until then correct `otaRoute`'s text and `docs/protocol.md:17-20` to "not implemented here" rather than "waits for go-fabric". Red test: `controllerapi` compat test that `check_node_update`'s `details` names no go-fabric milestone (now fails).

### SR-P1-gen-111 (low) — wrong bit positions in `schema.json`

- Claim: `datatypeSchema` writes `bits[f.Name] = f.ID`, overwritten only by `Constraint.Value` (`gen.go:497-503`); the Go tables take a ranged member's `Constraint.Min`/`Max` as bit and width (`gen.go:258-268`). A member given by a range (two-bit fields) therefore gets its field index as its "bit" in `GET /schema`, and no width.
- Measured (probe 2): tables `dt0102_OperationalStatusBitmap` = Global {Bit 0, Width 2}, Lift {2, 2}, Tilt {4, 2} (`tables_gen.go:7569-7573`); `schema.json` `$defs/0102_OperationalStatusBitmap.x-bitmap-bits` = `{'Global': 0, 'Lift': 1, 'Tilt': 2}`; `0201_HVACSystemTypeBitmap` = `{'CoolingStage': 0, 'HeatingIsHeatPump': 4, 'HeatingStage': 1, 'HeatingUsesFuel': 5}` against tables HeatingStage Bit 2 (`tables_gen.go:7857-7858`). 6 multi-bit members in the tables.
- Inferred: a client decoding `OperationalStatus` from the served schema reads Lift from bit 1.
- Proposed fix: one helper computing `(bit, width)` for both outputs; emit `x-bitmap-bits` as `{name: bit}` plus `x-bitmap-widths` (or `{name: {bit, width}}`) — a schema-shape decision. Red test in `internal/gen`: for every bitmap of the tables, `schema.json`'s bit equals `BitmapMember.Bit` (fails on the six members).

### SR-P1-err-112 (low) — a registry delete that did not leave its fabrics reports success

- Claim: `nodeLifecycle.end` with `reset` logs `fabricserver.registry.reset_failed` and falls through to `_ = run.node.Stop(ctx)` (`nodes.go:234-241`); `Delete` then removes the entry and `removeStore` deletes `bridge-<key>.db` and its journal files, and returns nil (`registry.go:309-325`). go-fabric-ui's contract: "Delete stops the node key and removes its fabrics, store and selection … any other [error] 500" (`fabricui/registry.go:40-42`, `:61-66`); go-fabric `node/node.go:1557-1563`: a `Stop` error means "the node is not stopped yet: it keeps its store", yet the store files are removed under it.
- Measured: `git grep reset_failed -- '*_test.go'` → nothing; `nodes_test.go:107-165` tests the refusals only (no reset failure, no `save` failure in `Create`'s rollback at `registry.go:247-252`).
- Inferred: the controllers keep a node that will never answer; the operator sees success.
- Proposed fix: return the reset error (joined with the save/remove result) so the page answers 500 with the cause, and keep the entry listed without a source when the reset failed (a retry of Delete runs `FactoryReset` on the stopped node, which erases again); skip `removeStore` when `Stop` returned an error. Red test: a `startFunc` whose node's `FactoryReset` fails (a node already stopped with its store closed, or an expired `ctx`): `Delete` returns non-nil and `List` still holds the key.

### SR-P1-conc-113 (low) — no bound on the shutdown, and the second signal is swallowed

- Claim: after the 10 s budget of `api.Shutdown`/the halves/`srv.Shutdown` (`run.go:569-577`), the deferred stops run without any deadline: `cam.Close` and `ctrl.Close` on `context.WithoutCancel(ctx)` (`:488`, `:494`), `def.stop` and `reg.stopAll` (`:537`, `:543` → `nodes.go:167-172`), `Create`'s rollback `end(context.WithoutCancel(ctx), …)` (`registry.go:249`). `node.Stop` waits on BLE, subscriptions and the bridge until its context ends (`node/node.go:1557-1563`; the daemon's own comment `noderadio.go:100-103`), and its error is discarded (`nodes.go:171`). `main.go:32-33` keeps `signal.NotifyContext` registered until `Run` returns, so further SIGINT/SIGTERM are caught and ignored.
- Measured: none (no hanging stop provoked).
- Inferred: a stop that hangs (a BlueZ peripheral that does not answer, a stuck controller close) keeps the process up until systemd's `TimeoutStopSec` or `docker stop`'s timeout kills it; interactively, Ctrl-C twice does not end it.
- Proposed fix: one shutdown budget for the whole teardown (e.g. 30 s `context.WithTimeout(context.WithoutCancel(ctx), …)` passed to every deferred stop, logged when it expires), log `Stop`'s error, and in `main` call `stop()` once `ctx` is done (a goroutine on `<-ctx.Done()`), so a second signal takes the default action. Red test: a `nodeLifecycle` whose node's `Stop` blocks until its context ends; `bridgeHalf.stop` under the daemon's budget returns within it.

### SR-P1-cfg-114 (note) — configuration refused after the controller started

- Claim: `--node-limit` is checked at `run.go:520-522`, the surface flags in `bridgeConfig` → `surfacePolicies` (`:650`, first called at the default node's start `:533`), `nodes.json` at `:538` — all after `controller.OpenDB`, `seal.resealController` (`:424-431`) and `controller.New` (`:473`). The file states the rule "before anything opens" for the label (`:593-598`) and `checkNodeRadio` follows it.
- Measured (probe 5): output in order — `fabricserver.start`, `controller.serve.endpoints endpoints=2 camera=true ota=false`, `mdns.responder.started`, `controller.serve.advertised instance=3AEAF17F076622B0-…`, then `fabric-server: --bridge-extensions: "NOPE-typo" is no extension go-fabric declares; …`; `st1/` holds `fabric-server.db` (204800 bytes) and `bridge-credentials.json` afterwards.
- Proposed fix: call `surfacePolicies(c)` and the `NodeLimit` check with the other start checks before `listen.Open` (`:369`), and read `nodes.json` (`openRegistry` without starting) before the controller opens. Red test: `Run` with `--controller --bridge --bridge-extensions typo` in a temp store refuses and leaves no `fabric-server.db`.

### SR-P1-adpt-115 (note) — development trust swallows a malformed snapshot; stale allowlist reason

- Claim: `trustStore` takes `snap, err := snapshot.Embedded(); if snap == nil {…}` and returns `attestation.Trust(mode, snap, nil), nil` (`run.go:810-814`), dropping `ErrMalformed` that `snapshot.Load` returns beside a partial snapshot (`controller/dcl/snapshot/snapshot.go:131-135`); `controller.ProductionTrust` returns the same error (`controller/open.go:64-74`), so `--trust production` refuses where `--trust development` starts on a partial store. `internal/arch/arch_test.go:44-46` justifies the `controller/dcl/snapshot` import by "no one-call production store (report S1, Questions Q10)"; `run.go:796` says Q10 closed in v0.12.1 — the import is now needed only for the development store.
- Measured: none (the embedded snapshot is well-formed at `v0.29.0`).
- Proposed fix: return the error as `ProductionTrust` does; report the facade gap to go-fabric (a `controller.Trust(mode)` / `DevelopmentTrust()` beside `ProductionTrust`), and correct the allowlist reason meanwhile. Red test: `trustStore` with a stand-in for `snapshot.Embedded` returning `(partial, ErrMalformed)` refuses.

### SR-P1-gen-116 (note) — the declaration schema misses the phase-0 caps

- Measured (probe 4): `properties.devices` = `{'items': {'$ref': '#/$defs/device'}, 'type': 'array'}`; `$defs.device.properties.key` = `{'minLength': 1, 'type': 'string', 'description': …}`; `bridgeapi/declare.go:86-87`: `MaxDeclaredDevices = 8192`, `MaxKeyBytes = 256`.
- Proposed fix: emit `maxItems` and state the byte bound in `key`'s description (JSON Schema's `maxLength` counts characters) from the `bridgeapi` constants; regenerate. Red test: `internal/gen` asserts the two values against the constants.

### SR-P1-api-117 (note) — a dead event source

- Measured: `git grep -n 'Publish(\|\bev\b' -- internal/daemon ':!*_test.go'` → only the construction (`run.go:545`) and the hand-over (`:547`, `web.go:48-50`, `:165`).
- go-fabric-ui `options.go` (Options.Events): "what the host publishes (an exposure change it made outside the page)"; the server makes no such change (`operation.go:20`).
- Proposed fix: drop `ev` and the parameter (nil `Events`). No test needed beyond the build.

### SR-P1-api-118 (note) — the schema package's exported mutable state

- Claim: `protocol/schema` is a public package; `Clusters()` returns the package slice of `*Cluster`, the lookups return pointers into it, `JSONSchema()`/`DeclarationSchema()` the embedded bytes, each guarded by a comment only. `GlobalAttributeID` compares exactly (`:83-86`) where `ClusterByName`, `DeviceTypeByName`, `AttributeByName`, `CommandByName` fold case. `ResponseByName` (`:150-162`) has no caller (`git grep` probe 7).
- Proposed fix: return copies of the byte slices (`bytes.Clone`, served rarely) or an `io.Reader`; document the tables as read-only or hand out values; fold case in `GlobalAttributeID`; drop `ResponseByName`. An architecture call for phase 3; red test optional.

### SR-P1-cite-119 (note)

- Measured: `git -C ../matterjs-server show 0bd06f22:packages/ws-controller/src/server/WebSocketControllerHandler.ts | grep -n 'camelize(commandName)'` → `1781:        const camelizedCommand = camelize(commandName);`. The comment cites `:1783`. Fix: `:1781`.

### SR-P1-doc-120 (note)

- `cmd/fabric-server/main.go:4-8` package doc: "the bridge half arrives with S2". Fix: name `/bridge` as served.

## Carried items

- **UR-P4-api-391, host side: holds.** The host's own `ControllerSource` errors: `labelled.SetFabricLabel` wraps `fabricui.ErrConflict` for a pinned label (409, declared since contract 0.15.0) and passes a store failure through (500) (`controllerui.go:53-61`; `controllerapi/host.go:158-163`); `credentialError` (`controllerui.go:98-108`) yields `ErrInvalidCredential` from `SetWiFi`/`SetThread` only (`host.go:74-99`, 400 declared) and `ErrUnknownCredential` from `Remove` only (`host.go:105-126`, 404 declared), matching go-fabric-ui `controller.go:954-958`. `pingNode` is the adapter's (the daemon passes nothing). Tests: `controllerui_test.go:315-317` (409), `:356-358` (400), `:377-378` (404), `:287-296` (ping 200). No finding.
- **UR-P4-test-403, host side: not reachable** — the controller runs no update manager (SR-P1-adpt-110); the pages report `ota: false` and 503 on a check.

## Clean

- `internal/daemon/noderadio.go` — clean (radio ports opened fail-closed, closed once, given to the default node only; checks before anything opens).
- `internal/daemon/operation.go` — clean.
- `internal/daemon/surface.go` — clean apart from where it is called (SR-P1-cfg-114).
- `internal/daemon/nodes.go` `bridgeRoutes`, `nodeLifecycle.startHalf`/`erase`/`warnings`, `bridgeHalf.rename`/`fail` — clean (erase serialised under `h.mu`, `ctx.Err()` after a reset counted as failure, routes copied under `RWMutex`).
- `internal/daemon/registry.go` `openRegistry`, `check`, `List`/`publish`, `Create`, `Rename`, `allocKey`, `allocListen`, `allocCredentials` — clean (labels are validated by go-fabric-ui's `nodeLabel` before `Create`/`Rename`, `fabricui/registry.go:102-113`, 1–64 characters, no control character; keys within `nodeKey`; no path traversal possible in `registryStore`).
- `internal/daemon/run.go` `checkBridgeLabel`, `checkFabricLabel`, `nodeStarter`, `bridgeConfig`, `mdnsInterfaces`, `startBridge`, `nodeName`, `bridgeMetricsPrefix`, `controllerTelemetry`, `bleCentral`, `adapterCentral`, `proxyList`, `controllerOptions` — clean. Metric prefixes do not collide (go-fabric `node/metrics/expvar/expvar.go:55-78` shares a name instead of panicking).
- `internal/gen/main.go`, `snapshot.go` (`camelize` checked by `TestCamelize`; not re-derived from matter.js, not pinned in the brief), `bridge.go` apart from SR-P1-gen-116, `gen.go` apart from SR-P1-gen-111.
- `protocol/schema/model.go` — clean.
- `internal/version/version.go` — clean (`0.10.0` while `0.11.0` is unreleased, by decision 10 and `make version-check`).
- go-fabric-ui `Options` use (`web.go:48-100`): no typed-nil interfaces (`Registry` set only when non-nil, `ctrlPages` stays a nil interface without `--controller`); optional fields left unset (`Counters`, `MaxStreams`, `FrameAncestors`, `ConfiguredWindow`) take their documented defaults.

## Not settled

- Whether matterjs-server's `check_node_update`/`update_node`/`initiate_ota_upload` map one to one onto go-fabric's `softwareupdate.Manager` (`QueryUpdates`, `ForceUpdate`, consent) — a reference read for the planner (SR-P1-adpt-110).
- Whether `node.Stop`/`Controller.Close` can actually hang without a deadline on today's go-fabric (SR-P1-conc-113): not provoked; the rating rests on the documented waits.
- `camelize` against matter.js `identifier-case.ts:21-101`: matter.js is not among the brief's pinned sources; the property names are held by `test/compat` (phase 3), not re-read here.
- `sealing.resealNode` called again for each erase restart (`run.go:707`, "once per run"): unit S's file, not followed.
