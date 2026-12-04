# Phase 4, convergence run 1 — unit C (controller half)

- **Unit:** C — `controllerapi` without S's files; `test/compat` (HA path);
  the lift's `SearchTimeout` and decision 49's `CommissionBackstop` (with S);
  carried SR-P3-conc-144.
- **Baseline:** `fe322ae` (worktree `review/p4`, brief commit `edb543e` on top).
- **Pins read:** go-fabric `v0.33.0` and go-fabric-ui `v0.17.0` (module
  cache); matterjs-server `0bd06f22` (`git show`); client 1.5.5 from
  a local virtual environment.

## Files read

`controllerapi/`: `dispatch.go` 260, `conn.go` 144, `errors.go` 87,
`backend.go` 31, `cache.go` 520, `events.go` 149, `cmd_interact.go` 606,
`cmd_node.go` 505, `cmd_server.go` 383, `cmd_subscribe.go` 239,
`cmd_topology.go` 394, `cmd_icd.go` 246, `testnodes.go` 371, `host.go` 184,
`paths.go` 104 (all whole); `values.go` 290, `cmd_camera.go` 604,
`camera_wire.go` 697, `camera_events.go` 429, `camera_errors.go` 153 (the
delta whole — citation moves only — and `camera_events.go:120-300` for the
event paths; the rest unchanged since phase 1). With S: `cmd_commission.go`
20-330 and 484-504 (the lift's search and backstop paths).
`test/compat/`: `test_python_client.py` 454, `conftest.py` 84,
`ha-commands.txt` 52, `run.sh` 73. Tests: `commission_internal_test.go`
130-206, `harness_test.go` 267, `s3_test.go` 200-240, `dispatch_test.go`,
`conncap_test.go`; the rest of the delta's tests by name and target only.
go-fabric `v0.33.0`: `controller/controller.go:1087-1400` (Pair,
PairDiscovered, CommissionTimeout, SearchTimeout), `controller/topology/
service.go` whole, `image.go:60-90`, `controller/client/fabricops.go:285-520`
(Decommission), `registry.go:470-545`, `:685-700`, `node.go:692-708`.
go-fabric-ui `v0.17.0`: `fabricui/gofabric/gofabric.go:70-90`, `:339-384`,
`:599-633`. matterjs-server: `NetworkTopologyService.ts:155-290`.

## Probes (all in a scratch tree, a copy of the tree)

| # | Command | Output line |
| --- | --- | --- |
| P1 | `opts.SearchTimeout` and `opts.CommissionTimeout` lines of `cmd_commission.go:168-169` removed; `go test ./controllerapi/` | `--- FAIL: TestCommissionFailures (120.03s)` / `commands_test.go:410: want error 1, got context deadline exceeded` (the search falls back to 3 min and the test client's 2 min ends first) |
| P2 | only `cmd_commission.go:169` (`opts.CommissionTimeout = CommissionBackstop`) removed; `go test -count=1 ./controllerapi/` | `ok  thingfabric.dev/go-fabric-server/controllerapi 61.750s` |
| P3 | baseline `go test ./controllerapi/` (tree + P4's test file) | `ok  thingfabric.dev/go-fabric-server/controllerapi 52.558s` |
| P4 | `TestProbeC144` (Go harness, simulated node: commission, `get_network_topology`, `remove_node`) | `topology events before removal: 0` / `topology event after 2.465641398s, nodes 0, has node false` / `PASS` |
| P5 | real node: the tree built with one log line in `topologyChanged` (`probe.topology_changed nodes=N`), go-fabric's `reference-bridge@v0.33.0 --bridge-sim`, client 1.5.5: `commission_on_network` → `get_network_topology` → `open_commissioning_window` → `remove_node` → wait 75 s for an update without the node; 5 runs (`c144/run.sh`) | runs 2, 4, 5 FAIL (`PROBE after removal: []`), 1, 3 pass. Every failing run's server log has **no** `probe.topology_changed nodes=1` between `registry.commissioned` and `registry.decommissioned` (run 2: 25.758 → 32.279, run 4: 21.122 → 24.151, run 5: 52.413 → 55.245); every passing run has one (run 1: commissioned 49.103, `nodes=1` 51.965, decommissioned 56.692, `nodes=0` 02.675; run 3: 01.174, `nodes=1` 03.670, 04.136, `nodes=0` 07.205) |
| P6 | P5 with 15 s between `get_network_topology` and the removal (`C144_WAIT_BEFORE=15`), 3 runs | 3/3 pass; each has `nodes=1` before and `nodes=0` 2.0–6.8 s after `registry.decommissioned` |

## Findings

| ID | Sev. | `file:line` at `fe322ae` | Claim |
| --- | --- | --- | --- |
| SR-P4-adpt-40 | medium | `controllerapi/cmd_commission.go:223-249`, `:74-84`; `backend.go:19-29` | `commission_on_network` commissions through `Registry.ForDevice`/`Commission` without decision 49's backstop, although go-fabric `v0.33.0` already bounds that path: `Controller.PairDiscovered` with `PairOptions.CommissionTimeout` (also unit S, SR-P4-adpt-01) |
| SR-P4-test-41 | low | `controllerapi/commission_internal_test.go:162-169`; `cmd_commission.go:169` | Nothing checks that `commission_with_code` hands `CommissionBackstop` to `Pair`: removing the line keeps the whole package green (P2) (also unit S, SR-P4-test-05) |
| SR-P4-conc-42 | low | `controllerapi/cmd_topology.go:115-135`, `:220-247`; go-fabric `controller/topology/service.go:235-245`, `:502-529` at v0.33.0 | SR-P3-conc-144's cause: `get_network_topology` answers the pure read `Service.Topology()`, which does not move the change gate; a node removed before a rebuild after its commissioning was told is never in the gate, so its removal is "no change" and no `network_topology_updated` follows, the client keeps the removed node (P5: 3/5, all with that pattern) |
| SR-P4-adpt-43 | note | go-fabric `controller/topology/service.go:142`, `:502`, `:508-529` at v0.33.0 (upstream candidate) | `emitMu`'s comment says it serialises "build, hash comparison and observer calls", but `rebuild` builds before taking it: two rebuilds can tell an older snapshot after a newer one and move the gate back |
| SR-P4-conc-44 | low | `controllerapi/cmd_server.go:277-296`, `:322-350` | `applyLabel` is not serialised: two concurrent label changes (`set_default_fabric_label` calls, or one beside the pages' `SetFabricLabel`) can leave `server.json`, our fabric and the pushed label on different values |
| SR-P4-conc-45 | note | `controllerapi/testnodes.go:292-301` | A test node's `remove_node` does not check that the node is still the stored one (as `interview_node` does, `:309`): two concurrent removals send `node_removed` twice |
| SR-P4-test-46 | note | `test/compat/test_python_client.py:340`, `:156-160` | Two compat assertions cannot fail: `assert await client.ping_node(node_id)` is a non-empty `{ip: bool}` map also when every address is unreachable; the label reset to `None` is asserted against the value set just before it |
| SR-P4-api-47 | note | `controllerapi/host.go:177-184` | The host template `PairOptions()` carries no `CommissionBackstop`; the pages are bounded only by go-fabric-ui's own handler bound (`commissionBound`, `fabricui/gofabric/gofabric.go:375-384` at v0.17.0), not by this server's rule |

## Details

### SR-P4-adpt-40 — medium — `commission_on_network` lacks the backstop the facade already offers

- **Where:** `controllerapi/cmd_commission.go:223` (`commissionContext`, no
  deadline), `:239-249` (`reg.ForDevice(pctx, *dev, "")`,
  `reg.Commission(pctx, n, o)`); the comment `:82-83` ("commission_on_network
  has no such bound yet: go-fabric's client.CommissionOptions carries
  none"); `backend.go:19-29` (no `PairDiscovered` in `Backend`);
  `changelog.md:216-218`; `docs/protocol.md:108` (the row is silent on the
  missing bound while `:107` states `commission_with_code`'s).
- **Reference:** go-fabric `controller/controller.go:1142-1157` at v0.33.0
  (`CommissionTimeout` bounds "for each device a search found and for one
  [PairOptions].Address or [Controller.PairDiscovered] names"),
  `:1269-1320` (`PairDiscovered`: "the same pipeline as Pair's"),
  `:1343-1375` (`pair`: the known device goes through
  `opts.commissionContext` around `ForDevice` and `Commission`),
  `:1385-1396` (the error is `context.DeadlineExceeded`, which
  `commissionError`, `errors.go:79`, maps to reason `timeout`).
  `PairDiscovered` exists since v0.30.0 (module cache). go-fabric-ui
  `v0.17.0` commissions a discovered device exactly this way
  (`fabricui/gofabric/gofabric.go:599-633`, `opts.CommissionTimeout =
  commissionBound(…)`, `s.ctrl.PairDiscovered`).
- **Measured:** `go doc`/source read of the module cache (above); no runtime
  probe of a stalling device.
- **Inferred:** decision 49 bounds the commissioning a device can stretch
  because a slow or hostile device could hold a `/ws` in-flight slot (and a
  goroutine, the device's fail-safe) for up to ~18 h; the same device found
  by `commission_on_network` — the LAN is untrusted (decision 8) — is not
  bounded, and "follows with go-fabric#675" rests on a facade gap that is
  not one for this caller. The registry path also skips go-fabric's pairing
  trace (`Controller.DiagnosticEvents`) and the `pair.failures` metric that
  `Pair` and the pages' on-network commissioning record. Medium, not low:
  it is the very exposure decision 49 rated worth a bound, on the second
  commissioning command Home Assistant sends (`ha-commands.txt:24`).
- **Proposed fix:** `PairDiscovered(ctx, client.Device, uint32,
  controller.PairOptions)` into `Backend`; `cmdCommissionOnNetwork` keeps
  `discoverUntil` and the `ip_addr` pick, then calls
  `s.b().PairDiscovered(pctx, *dev, *a.SetupPinCode, opts)` with
  `opts := s.pairOptions(); opts.CommissionTimeout = CommissionBackstop`;
  map `controller.ErrConfiguration` for an invalid passcode
  (`setup.IsValidPasscode`, `controller.go:1298-1300`) to
  InvalidArguments; drop `:82-83`, fix the changelog line and
  `docs/protocol.md:108`; a comment on go-fabric#675 (the registry path stays
  a gap for other callers, not this one). **Red test:** a `Backend`
  wrapper around the harness's controller that records the
  `PairOptions` of `PairDiscovered` — red today (never called), green with
  `CommissionTimeout == CommissionBackstop`.

### SR-P4-test-41 — low — the backstop is not guarded

- **Where:** `commission_internal_test.go:162-169` checks only the
  constant (`>= 10 min`, `> DefaultPairTimeout`); `cmd_commission.go:169`.
- **Measured:** P2 — `ok … controllerapi 61.750s` with the line removed.
  P1 shows `SearchTimeout` is held only indirectly (a 120 s client deadline
  in `TestCommissionFailures`, `commands_test.go:410`).
- **Proposed fix:** the recording `Backend` of adpt-40 also wraps `Pair` and
  asserts `SearchTimeout` (`discovery_timeout_s` given and absent) and
  `CommissionTimeout`. **Red test:** P2's mutation turns it red.

### SR-P4-conc-42 — low — SR-P3-conc-144 settled: the gate never held the node

- **Where:** `cmd_topology.go:115-135` (`get_network_topology` answers
  `svc.Topology()` or `svc.Refresh`), `:220-247` (`topologyChanged`, the
  `OnChanged` subscriber); go-fabric `controller/topology/service.go:235-245`
  (`Topology`: "without telling the observers"), `:476-502` (debounced
  rebuild, 2 s, at most 5 debounces per burst), `:508-529` (`emitIfChanged`:
  compares with `lastHash`, the last snapshot *told*).
- **Reference:** matterjs-server `NetworkTopologyService.ts:179-182`
  (`getTopology`: "Pure read — does not emit") and `:269-285`
  (`#rebuildAndEmit`, `#emitIfChanged`) at `0bd06f22` — the same gate, so
  matterjs-server shares the gap.
- **Measured:** P5/P6. A node whose commissioning's debounced rebuild has
  not yet run (a burst of reports holds it up to 10 s) is in the answer to
  `get_network_topology` but not in `lastHash`; removed then, the rebuild
  finds the graph equal to `lastHash` (`nodes=0`) and tells no one — no
  event within 75 s and none at the periodic rebuild (the graph does not
  differ). 3/5 short-lived runs failed, each without a `nodes=1` emission
  before `registry.decommissioned`; a node that lived 15 s passed 3/3. P4
  (simulated node, primed first) passes because its commission rebuild ran
  before the removal. The server's observer, `remove_node` and go-fabric's
  `Decommissioned` hook all work (`registry.decommissioned` precedes the
  hook, `fabricops.go:505-516`; `ImageOf` drops a node without a peer
  address, `image.go:60-63`).
- **Inferred:** the compat leg's 2/5 (phase-3 round 2) fits this when its
  Waiter sat on the second removal (`test_python_client.py:453-454`,
  `commission_with_code` then `remove_node` at once); for the first,
  long-lived node P6 does not reproduce it (see Not settled). The effect:
  Home Assistant's topology panel keeps a removed node until some other
  change moves the graph.
- **Proposed fix:** upstream, ahead of matterjs-server — a go-fabric facade
  read that builds, moves the gate and tells the observers when the graph
  moved, under `emitMu`, returning the snapshot (`Refresh`'s tail without
  the reads); `get_network_topology` without `refresh` answers through it,
  so what a client was handed is what the gate compares against; a
  `docs/protocol.md` line (matterjs-server's `getTopology` does not).
  No server-side workaround: `svc.Changed()` after the answer still loses a
  removal within the next debounce (boundary rule). Then the compat leg
  asserts the update on `remove_node` (the phase-3 register's "Carried").
  **Red test:** the harness with `topology.Config{Debounce: 10 * time.Second}`
  (so the commission's rebuild cannot run first): commission,
  `get_network_topology`, `remove_node`, wait for `network_topology_updated`
  without the node — red today (P5's pattern), green with the facade.

### SR-P4-adpt-43 — note — upstream candidate: the gate can move back

- **Where:** go-fabric `controller/topology/service.go:142` (comment),
  `:502` (`rebuild` calls `s.Topology()` before `emitIfChanged` takes
  `emitMu`), `:508-529` at v0.33.0.
- **Inferred:** a periodic or debounced rebuild that built before a change
  and takes `emitMu` after a newer rebuild tells the older snapshot last and
  sets `lastHash` to it; it heals at the next rebuild that sees a change.
  Not measured (needs a build slower than the debounce). Boundary
  (decision 14): a go-fabric issue together with conc-42's facade.

### SR-P4-conc-44 — low — label changes are not serialised

- **Where:** `cmd_server.go:279` (held check), `:286` (`cfg.setLabel`),
  `:291` (`f.SetLabel`), `:296` (`pushLabel`); `:336-344` (the newest
  *push* cancels the older one, not the newest *label*).
- **Inferred (no probe):** two `applyLabel` calls with X and Y can
  interleave as store X, store Y, fabric Y, fabric X, push Y, push X: the
  store says Y (next start), the fabric and the nodes X. Callers: the label
  owner's `set_default_fabric_label` (each request runs on its own
  goroutine, `conn.go:343-346`) and the pages' `SetFabricLabel`
  (`host.go:170-175`). Low: needs two concurrent changes; the next change
  heals it.
- **Proposed fix:** a mutex around `applyLabel` (store, fabric, push start).
  **Red test:** two goroutines setting different labels in a loop against a
  fake fabric; assert `cfg.label() == f.CurrentLabel()` after each pair.

### SR-P4-conc-45 — note — duplicate `node_removed` for a test node

- **Where:** `testnodes.go:292-301`; the guard `interview_node` has at `:309`.
- **Inferred:** `testNodeFor` (`:355-371`) hands both concurrent
  `remove_node` calls the same `*testNode`; each deletes, recounts and emits.
- **Proposed fix:** `if s.testNodes[n.NodeID] != n { return nil, nil }`
  (or NodeNotExists as matterjs-server answers a missing node). **Red test:**
  two concurrent removals, one `node_removed`.

### SR-P4-test-46 — note — compat assertions that cannot fail

- **Where:** `test/compat/test_python_client.py:340` (client 1.5.5's
  `ping_node` returns `NodePingResult`, a dict; `{ip: False}` is truthy);
  `:156-160` (sets "HomeAssistant", resets with `None`, expects
  "HomeAssistant").
- **Proposed fix:** `assert any((await client.ping_node(node_id)).values())`;
  set a different label first ("compat-label"), then reset with `None` and
  expect "HomeAssistant". **Red test:** a server answering `{ip: false}`, or
  ignoring `None`, turns them red.

### SR-P4-api-47 — note — the host template carries no backstop

- **Where:** `host.go:177-184` (`PairOptions()` = `pairOptions()` + BLE);
  the daemon hands it to the pages (`internal/daemon/controllerui.go:35`).
- **Reference:** go-fabric-ui `fabricui/gofabric/gofabric.go:351`, `:629`,
  `:375-384` at v0.17.0: the pages take the smaller of their handler's
  bound and the template's.
- **Inferred:** today the pages are bounded by go-fabric-ui's own value; the
  server's 15-minute rule (decision 49) is not on that surface. One rule on
  every surface would put `CommissionTimeout: CommissionBackstop` into
  `pairOptions()` (then `cmdCommissionWithCode`'s own line and adpt-40's
  fix use it). **Red test:** `PairOptions().CommissionTimeout ==
  CommissionBackstop`.

## Clean

- `dispatch.go`: handler table, OTA refusals (`otaRefused`, codes 10/11),
  planned stubs, panic recovery, the clipped log lines (bound-42) — clean.
- `conn.go`: the `done` channel and close order (calls, then subs, then
  camera release) — clean; `reply` keeps the message id on an encode
  failure — clean.
- `errors.go`: `commissionError` maps `SearchTimeout`'s `ErrNoDevice` to
  `not-discovered` and `CommissionTimeout`'s `DeadlineExceeded` to `timeout`
  (`controller.go:1394`) — clean.
- `cache.go`, `events.go` (the resolved delta timestamps, the reception
  time for none), `cmd_node.go` (load-failed `Forget`, `fabricList`'s
  SDKStackError), `cmd_interact.go` (`interactionTimeout` saturation),
  `cmd_icd.go` (`resubscribe`: go-fabric persists before its sync,
  `node.go:698-699`, so the second step holds too), `cmd_subscribe.go`,
  `paths.go`, `values.go` (citation moves only), `host.go`
  (`credentialError`) — clean.
- `cmd_topology.go` wire shape and `testnodes.go` copy-on-interview — clean
  (beyond conc-42, conc-45).
- Camera files: the delta is citation moves only; the event paths read
  (`camera_events.go:120-300`) — clean; the `SendReliable` event path is
  SR-P2-bound-83's struck `/ws` note, not re-reported.
- `SearchTimeout` (#95): `searchTimeout` and its use in both commands —
  clean (held by `TestCommissionFailures`, P1).
- `ha-commands.txt` against client 1.5.5: `remove_matter_fabric` →
  `device_command` (client `client.py:507-515`), `node_diagnostics` →
  `get_node_ip_addresses` — consistent; `conftest.py`'s recording — clean.

## Not settled

- SR-P3-conc-144 for a **long-lived** node (the compat leg's first removal,
  `test_python_client.py:420`): P6 passed 3/3; which removal round 2's
  Waiter watched is not recorded (`0450d99` does not carry it). conc-42's
  fix closes the short-lived pattern; whether a second cause exists needs
  the compat leg itself with the Waiter on the first removal, several runs.
- adpt-43 (stale emission) not measured.
- conc-44 not probed (inferred from the code order).
