# Phase 4, convergence run 2 — unit C (controller half)

- **Unit:** C, IDs SR-P4-<theme>-240..279.
- **Baseline:** `08072b3` (branch `review/p4-r2`; delta `git diff fe322ae 08072b3 -- . ':!notes'`).
- **Pins:** go-fabric `v0.33.0` (module cache), matterjs-server `0bd06f22` (`git show`), python client 1.5.5 as `test/compat` pins it.

## Files read

Delta first, every line (production and tests):

| File | Lines | Read |
| --- | --- | --- |
| `controllerapi/backend.go` | 35 | whole |
| `controllerapi/conn.go` | 116 | whole |
| `controllerapi/dispatch.go` | 257 | `:160-257` (handle, dispatch, startListening) + delta |
| `controllerapi/errors.go` | 93 | `:60-93` + delta |
| `controllerapi/cmd_server.go` | 393 | `:200-393` + delta |
| `controllerapi/testnodes.go` | 384 | whole |
| `controllerapi/cmd_commission.go` (decision 56 part, with S) | 581 | `:40-300` |
| `controllerapi/api.go` (Start/Shutdown/ServeHTTP life cycle; unit S's file) | 485 | `:285-330`, `:380-485` + delta |
| `controllerapi/host.go` | 184 | whole |
| `controllerapi/events.go` | 149 | whole |
| `controllerapi/cache.go` | 520 | `:300-420` |
| `controllerapi/cmd_node.go` | 505 | `:190-330` (ping) |
| `protocol/serve.go` (unit B's; its /ws use) | 120 | whole |
| tests: `commands_test.go` delta, `commission_internal_test.go` delta, `conncap_test.go`, `testnodes_race_test.go`, `sealstart_test.go`, `export_test.go`, `harness_test.go` delta, `fuzz_internal_test.go` delta | — | delta |
| `test/compat/run.sh` | 73 | whole |
| `test/compat/ha-commands.txt` | 52 | whole |
| `test/compat/test_python_client.py` | 460 | delta, `:320-340`, `:456-460` |
| `docs/protocol.md`, `changelog.md` | — | the delta lines about this unit |
| go-fabric v0.33.0 `controller/controller.go:1269-1310`, `node/facade.go:192-200`, `node/config.go:943-949`, `secure/setup/setup.go:364-374`, `secure/setup/decode.go:95` | — | for decision 56/64 |
| matterjs-server `WebSocketControllerHandler.ts:1393-1440` at `0bd06f22` | — | `commission_on_network` |

Not read line by line in this run (see "Not settled"): `cmd_interact.go`,
`cmd_subscribe.go`, `cmd_topology.go`, `cmd_icd.go`, `cmd_camera.go`,
`camera_*.go`, `values.go`, `paths.go`, the rest of `cache.go` and
`cmd_node.go` — none of them changed in the delta (`git diff fe322ae
08072b3` empty for them); a grep pass over them for goroutines and
discarded errors (`go func`, `wg.Go`, `_ =`) found nothing new.

## Probes run

All under `$HOME/.cache/server-p4r2/C/`, through `go test -overlay` (the
worktree untouched).

- **P1** `invalidPasscode` forced to `false` (`ov1/`):
  `go test -overlay ov1/overlay.json -count=1 ./controllerapi/` →
  `ok thingfabric.dev/go-fabric-server/controllerapi 59.588s`.
- **P2** `byteBudget.take` always admitting (`ov2/`):
  `-run TestQueuedRequestsWithinBudget` → `heap 44 MiB above the baseline,
  want at most 24 MiB` `--- FAIL`; unmodified → `heap 8 MiB`, PASS.
- **P3** bite table of the run-1 fixes (`bite-*/`): each fix reverted by
  overlay, the named test run — all red (table below).
- **P4** `PairDiscovered` given `PairOptions{CommissionTimeout: CommissionBackstop}`
  only (attestation policy and subscription mode dropped, `bite-policy/`):
  `TestCommissionOnNetwork`, `TestCommissionOptionsReachTheBackend`,
  `TestICDCommands`, `TestSecretsNotLogged` FAIL.
- **P5** Start failing in `sealAtRest` (`p-start/zz_probe_internal_test.go`,
  added by overlay): storage dir `chmod 0500` after `New`, then `Start`,
  `Start`, `Shutdown(ctx 200 ms)`:
  `Start: settings: sealing …/server.json: open …/server.json.tmp-…: permission denied`;
  `Start again: controllerapi: already started`;
  `Shutdown still blocked after 3s (ctx 200ms)`.

## Findings

| ID | Sev. | `file:line` | Claim |
| --- | --- | --- | --- |
| SR-P4-conc-240 | low | `controllerapi/api.go:298-305`, `:415-417` (unit S's file) | A `Start` that fails in `sealAtRest` leaves the server marked started without its loop: a later `Start` is "already started", `ServeHTTP` serves with no backend, and `Shutdown` blocks forever on `<-s.loopDone`, ignoring its ctx |
| SR-P4-err-241 | note | `controllerapi/cmd_commission.go:254-256`, `:262-274` | `invalidPasscode` is unreachable since decision 64's check before the search: it fires only when `node.ValidateSetupPIN` refuses the passcode, which already returned at `:217`; its comment says it covers the case where go-fabric's rule and `ValidateSetupPIN` part, which it cannot (it tests `ValidateSetupPIN` again) |
| SR-P4-doc-242 | note | `controllerapi/host.go:177-179` | `PairOptions`' doc lists the attestation policy, subscription mode and BLE central, not the `CommissionBackstop` it now carries (api-47's fix) |

### SR-P4-conc-240 — low — a failed Start strands the server

- **Where:** `controllerapi/api.go:298` (`started` set by CAS), `:303-305`
  (`sealAtRest`, new in the delta, returns after the CAS, before
  `s.backend.Store` and `go s.loop()` at `:306`, `:316`); `:415-417`
  (`Shutdown`: `if s.started.Load() { close(s.stop); <-s.loopDone }`, no
  ctx); `:430` (`ServeHTTP` gates on `started` only).
- **Measured (P5):** `Start` fails with the write error; a second `Start`
  answers `controllerapi: already started`; `Shutdown` with a 200 ms ctx is
  still blocked after 3 s.
- **Inferred:** before the delta, `Start` could not fail after the CAS
  (only the nil checks, before it); `sealAtRest` (decision 50, test-193)
  added the first failure after it. The daemon is not affected:
  `internal/daemon/run.go:596-598` returns `Start`'s error without calling
  `Shutdown`, and the HTTP server is not serving yet. So no product path
  under decision 8 — low for the exported API's life-cycle contract
  (`Shutdown` "within ctx"; `Start` retryable after a transient disk
  error) and the `ServeHTTP` window an embedder would open.
- **Fix:** run `sealAtRest` before the CAS (it depends on nothing `Start`
  sets), or undo `started` on failure; `Shutdown` waits for `loopDone` only
  when the loop was started (a separate flag set at `go s.loop()`), and
  within ctx.
- **Red test:** P5's shape in `sealstart_test.go`: `Start` with an
  unwritable store fails, a second `Start` after `chmod 0700` succeeds (or
  `Shutdown(ctx)` returns within ctx) — red today.

### SR-P4-err-241 — note — the post-search passcode heuristic is dead code

- **Where:** `controllerapi/cmd_commission.go:217-219` (check before the
  search), `:254-256` (the branch), `:262-274` (`invalidPasscode`).
- **Reference:** go-fabric `controller/controller.go:1298-1300` at v0.33.0
  refuses with `setup.IsValidPasscode`, which is `IsValidSetupPIN`
  (`secure/setup/decode.go:95`); `node.ValidateSetupPIN` is
  `pin <= setupPasscodeMax && setup.IsValidSetupPIN(pin)`
  (`node/config.go:943`, `node/facade.go:195-200`). The rules are one rule.
- **Measured (P1):** `invalidPasscode` forced to `false`: the whole package
  green. No test reaches the branch.
- **Inferred:** a passcode reaching `PairDiscovered` passed
  `ValidateSetupPIN`, so `invalidPasscode`'s `ValidateSetupPIN(passcode) != nil`
  is always false; if the two rules ever parted (go-fabric refusing what
  `ValidateSetupPIN` accepts) the heuristic would still not fire, so the
  comment's "reached only where … part" is false. Harmless today (an
  ErrConfiguration then answers 1 `other`). It goes with go-fabric#679's
  lift anyway (decision 64) — no new work beyond deleting it earlier or
  correcting the comment.
- **Fix:** delete `invalidPasscode` and its branch now (the typed error of
  #679 replaces nothing that works), or correct the comment to say it is
  unreachable until the lift. No red test possible for dead code; the
  guard is P1's mutation staying green → the branch removed.

### SR-P4-doc-242 — note — `Server.PairOptions`' doc omits the backstop

- **Where:** `controllerapi/host.go:177-179`; `pairOptions` at
  `cmd_commission.go:92-93` sets `CommissionTimeout: CommissionBackstop`
  (api-47's fix, `TestCommissionOptionsReachTheBackend` asserts it on the
  template).
- **Fix:** "the server's attestation policy, subscription mode and
  commissioning bound (CommissionBackstop), and its BLE central".

## Run-1 fixes and their red tests

Each fix reverted by overlay (P3, P4), the named test run at `08072b3`:

| Row | Revert | Red test (measured) |
| --- | --- | --- |
| SR-P4-conc-44 | `applyMu.Lock/Unlock` removed | `TestLabelChangesSerialised` FAIL |
| SR-P4-conc-45 | the re-check under `s.mu` disabled | `TestTestNodeRemovedOnce` FAIL |
| SR-P4-adpt-40 / test-41 / api-47 | `CommissionTimeout` dropped from `pairOptions()` | `TestCommissionOptionsReachTheBackend` FAIL |
| SR-P4-adpt-40 (pipeline) | `PairDiscovered` without `pairOptions()` (P4) | `TestCommissionOnNetwork`, `TestCommissionOptionsReachTheBackend`, `TestICDCommands`, `TestSecretsNotLogged` FAIL |
| SR-P4-adpt-192 | `invalidPasscode` = any `ErrConfiguration` | `TestCommissionConfigurationErrors` FAIL |
| decision 64 / #107 | `ValidateSetupPIN` check disabled | `TestCommissionOnNetworkPasscodeFirst`, `TestCommissionFailures`, `TestCommissionConfigurationErrors` FAIL |
| SR-P4-bound-83 (/ws) | budget always admits (P2) | `TestQueuedRequestsWithinBudget` FAIL (44 MiB > 24 MiB) |
| SR-P4-test-193 (server.json at Start) | not reverted here (S's `settings.go`) | `TestStartSealsSettings` exists and reads the file before and after Start |
| SR-P4-doc-07, -doc-10 | comments | no test; both comments read against code: hold |
| SR-P4-test-46 | compat assertions | not runnable here (no `make compat-python`); read: `compat-label` ≠ the default, so the reset is seen; `any(pinged.values())` fails on all-false |

## Clean

- `conn.go`: the move to `protocol.Conn.Serve` keeps the old order (server_info first, `Received`, preamble `ready`, cancel on the send path's end, wait for the calls); `close`/`closeSubs` unchanged and still after the calls.
- `dispatch.go`: `handle` with a `release` func; `Serve`'s own `once` makes the double release safe; the frame's bytes are released after the reply and `c.after`.
- `backend.go`: `PairDiscovered` matches go-fabric v0.33.0's signature.
- `errors.go`: `commissionError` maps `ErrConfiguration` to 1 `other` as the doc and `docs/protocol.md` row say.
- `cmd_server.go`: `applyMu` taken before `labelMu`; no path takes them in the other order (`claimLabel`/`releaseLabel` take `labelMu` only, `pushLabel` under `applyMu`).
- `testnodes.go`: the re-check returns `NodeNotExists` as a later call's; id reuse after removing the highest id removes the node the request names.
- `host.go` (but doc-242), `events.go`: clean.
- `test/compat/run.sh`, `ha-commands.txt`: the HA path includes `commission_on_network` with a valid passcode (20202024), so the compat job still exercises `PairDiscovered`.
- `docs/protocol.md` and `changelog.md` lines of the delta for this unit (commission_on_network row, request budget, label serialisation, test-node removal): agree with the code.

## Not settled

1. The unchanged files of the unit (`cmd_interact.go`, `cmd_subscribe.go`, `cmd_topology.go`, `cmd_icd.go`, `cmd_camera.go`, `camera_*.go`, `values.go`, `paths.go`, most of `cache.go` and `cmd_node.go`) were not re-read line by line in this run (grep pass only); they carry no delta since run 1.
2. `commission_on_network`'s `ip_addr`: matterjs-server passes it as `knownAddress` (port 5540, `fe80` ignored; `WebSocketControllerHandler.ts:1405-1406` at `0bd06f22`), this server uses it to pick the discovered device and then `PairDiscovered` tries all of that device's addresses. No register row names it; whether `docs/protocol.md` records the difference was not checked — a doc question, not rated.
3. Head-of-line in the /ws budget (unit B's `protocol/serve.go`): a frame larger than the remaining budget waits for every call in flight, e.g. a 15-minute commissioning; "one request always runs, however large" holds only with nothing else held. Not reachable for Home Assistant's frame sizes; left to unit B.
