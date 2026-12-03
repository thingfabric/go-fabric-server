# Phase 2, verifier

- **Role:** verifier of phase 2 (X1, X2, X3). Model: Opus, no sub-agents.
- **Baseline:** origin/main `4c76397` (#92); scratch tree on `review/p2`
  `7232231` (notes only on top; `git diff --stat 4c76397 HEAD -- . ':!notes'`
  empty).
- **Scratch tree:** the reviewer's scratch tree (detached, nothing
  committed). The reviewers' red tests copied in unchanged; the verifier's
  own probes:
  - `bridgeapi/p2_v_bound_internal_test.go` `TestP2VUniqueKeysPeak` (bound-43, peak live heap at two depths)
  - `bridgeapi/p2_v_refused_test.go` `TestP2VRefusedClientsHeld` (X1 #6)
  - `bridgeapi/p2_v_window_test.go` `TestP2VWindowCodesAcrossReconnectAndRestart` (decision 30, X3's not-run item)
  - a one-off rate variant of bound-83 (1000 devices, 3 s), deleted after the run.
- **Env:** the Go toolchain with a private `GOTMPDIR` in the reviewer's scratch tree,
  `GOMEMLIMIT=1GiB` on the memory probes; targeted `go test -run` only.
- **Pinned sources:** go-fabric `v0.32.0`, go-fabric-ui `v0.17.0` (module
  cache); matterjs-server `0bd06f22` (`git show`); Home Assistant core
  `2026.11.0` (`git show 2026.11.0:…` in the local clone).

## Rows checked

| ID | Verdict | Verifier's `file:line` (`4c76397`) | Test / probe → output | Reason |
| --- | --- | --- | --- | --- |
| SR-P2-auth-01 | **confirmed, medium** | `internal/daemon/guard.go:135-150` (no rule on the source's value; text `:149`), `web.go:76`, `:96-110`, `:186-198`; `script/run.sh:99-100` | `TestP2X1AdminSourceLoopback` → `p2_x1_auth_test.go:69: --web-admin-source 127.0.0.1 starts, and a local process without any credential reads the API token from the pages (status 200, "API token")` (also `::1`, `::ffff:127.0.0.1`); `TestRunHostSecrets` (whole daemon, source `127.0.0.1`) passes | Stand-alone only: the add-on fixes both sources to `172.30.32.2` in `run.sh:99-100` and offers no option for them (`addon/config.yaml:70-100`). The refusal at `guard.go:149` is printed for a loopback `--web` too, where the only proxy that can reach the pages is one on the host, so it steers exactly into this set-up. Decision 26's rule ("every local process would be their admin" is refused) applies one to one; with host secrets (decision 25) it also hands out decision 16's token. Medium as SR-P0-auth-32 |
| SR-P2-bound-43 | **confirmed, medium** | `bridgeapi/declare.go:311-357` (`:334` `at + "." + key`, `:343` `Sprintf("%s[%d]")`, each frame's `at` live through its loop), callers `declare.go:126`, `kit.go:210`; limits `protocol/codec.go:52-56` (encoding/json depth 10 000), `bridgeapi/api.go:235` (16 MiB) | `TestP2VUniqueKeysPeak` → `depth 2000 names 16: frame 42002 bytes, peak heap in use +36741120 bytes (875x)` and `depth 4000 …: frame 84002 bytes, peak heap in use +146513920 bytes (1744x)` — twice the depth, 4.0x the **live** heap; `TestP2X2UniqueKeysQuadratic` → `304666032 bytes allocated (1472x)` FAIL; `TestP2X2DeclareDeepDocumentOverTheWire` → `307944472 bytes (1488x)` FAIL; `TestP2X2DecodeRequestDepth` PASS (depth 9 990 decodes) | Quadratic in live memory, not only in allocation. Extrapolated (not run): depth 10 000 with 1 KiB names, a 10 MiB frame, ≈ 50 GB. Reach: a `/bridge` peer — token holder, or the socket's group (decision 16), untrusted (decision 8); one frame kills the whole daemon, `/ws` included. `/ws` has no such walk (grep for path-building recursion in `controllerapi`, `protocol`: only `bridgeapi/declare.go:311` and `kit.go:226`, the latter not recursive) |
| SR-P2-auth-02 | **confirmed, low** | `internal/daemon/web.go:82-88` | `TestP2X1ProxySourceLoopbackRebinding` → `p2_x1_auth_test.go:102: a rebound page (Host and Origin evil.example:8099, peer 127.0.0.1) reads the API token: 200 "API token"`, `:106: … writes as the pages' admin: 200` | Holds as rated: needs the docs-warned value, a browser on the host and a rebinding. One helper with auth-01's fix |
| SR-P2-brdg-40 | **confirmed, low** | `bridgeapi/commands.go:238` (`old` is this run's `s.devices`), `:263-276`; `docs/protocol.md:590-603` | `TestP2X2DeclareForgetsAcrossRestart` → `p2_x2_brdg_test.go:64: declare {a} after the restart: removed []`, `:71: b … got its number 3 back` FAIL | The docs state the rule without the restart's exception. Shares its fix with bound-41 (a listing of the stored keys); two rows, one fix |
| SR-P2-bound-42 | **confirmed, low** | `bridgeapi/conn.go:172` (details logged whole at Info), `:188` (`Unknown command: %s`); `declare.go:175` | `TestP2X2BridgeErrorLogAmplifies` → `p2_x2_bound_test.go:82: one refused request of 1048576 bytes logged a line of 8388743 bytes (8.0x) at Info` FAIL | Volume, not injection (quoted). The `/ws` half (`controllerapi/dispatch.go:187`, `:209`) stays a note: trusted client |
| SR-P2-bound-83 | **re-rated to medium on `/bridge`** (the `/ws` path a note) | `protocol/conn.go:259-265` (`SendReliable`, no cap), `:25` (watchdog 5 min), `:250` (`Received` resets the keepalive); `bridgeapi/conn.go:61`, `:200-208`; `/ws` the same `controllerapi/api.go:360` and every answer | `TestP2X3StalledBridgeClientAnswersBounded` → `p2_x3_bound_test.go:75: the half holds 91 MiB more after 10 s for one client that reads nothing` FAIL; verifier's variant with 1000 devices: `heap in use 21 MiB -> 43 MiB after 3 s` (≈ 7 MiB/s; 100 devices ≈ 9 MiB/s: the rate is bound by the dump's encoding, not the device count) | X3 filed it low; at the measured 7–9 MiB/s the 5-minute watchdog lets one untrusted `/bridge` peer hold 2–3 GB, the RAM of the add-on's hardware class (Home Assistant Green, Pi 4), and it reconnects after the watchdog. Same attacker and same cost class as bound-43, slower and watchdog-bounded, so medium, not high. On `/ws` it is matterjs-server's own design (`WebSocketConnection.ts:155-158` `sendReliable` → `#directSend`, watchdog `:68`, at `0bd06f22`) and the client is trusted (decision 8): a note there, a recorded difference if the fix is taken in the shared `protocol.Conn` |
| SR-P2-err-80 | **confirmed, low** | `controllerapi/cmd_node.go:36` (`!n.IsCommissioned()` → NodeNotExists), `:85-97` | `TestP2X3RemoveLoadFailedNode` → `p2_x3_life_test.go:148: remove_node of the load-failed node … answers NodeNotExists`, `:153: … still in the registry after remove_node` FAIL | The facade's own path exists (`gf:controller/client/registry.go:508-514` `Registry.Forget`: "a node that failed to load, which no fabric operation touches"). The current answer matches matterjs-server (fact note below), so the fix is a deliberate, better difference with a `docs/protocol.md` line; #75's disposition is an owner question (decision 11) |

## Overlaps

- **X3 bound-83 ↔ X1 #4 ↔ X2 bound-42: no duplicates.** Three mechanisms:
  answers held in flight for a non-reading peer (bound-83), the log volume
  of refused requests (bound-42), and the count of TCP connections before
  the upgrade (X1 #4, no finding below). One row each, as filed.
- **X1 #6 (refused second `/bridge` clients)** is a new row (bound-140),
  not part of bound-83: a different path (`refuse`, one connection each,
  freed within ≈ 15 s) with its own fix.
- **X2's camera signal flood** is struck into bound-83's `/ws` note: the
  signals go through the same `SendReliable` path
  (`controllerapi/camera_events.go:183`, `:360`), to a trusted client; a
  per-session signal rate from the camera is go-fabric's requestor
  (boundary, decision 14), not measured.
- **brdg-40 ↔ bound-41:** related, not duplicate — the restart's missing
  forget and the remove cycles' growth; one fix (the node's stored keys
  listed through a go-fabric facade, X2's (a)) closes both; keep two rows.
- **auth-01 ↔ auth-02:** two rows (admin source, proxy source), one
  helper in the fix (refuse a loopback, unspecified or host-local address).

## Fact notes

### #75 against matterjs-server at `0bd06f22`

- `remove_node` → `WebSocketControllerHandler.ts:2155-2158`
  (`#handleRemoveNode` → `removeNode`) → `ControllerCommandHandler.ts:1189-1190`
  (`removeNode` = `decommissionNode`) → `:2308-2311`:
  `if (!this.#nodes.has(nodeId)) { throw ServerError.nodeNotExists(nodeId); }`.
- A node enters `#nodes` only at the end of `#registerNode`
  (`ControllerCommandHandler.ts:952`); at start `initializeNodes`
  (`:1107-1137`) catches a node whose registration throws and only logs
  `Failed to initialize node` (`:1129-1131`). So a node matterjs-server
  could not load answers **NodeNotExists** to `remove_node` and its peer
  stays in matter.js's store — the same as this server today.
- err-80's `Registry.Forget` therefore does **not** match matterjs-server:
  it is a deliberate difference (a node that cannot be removed by any
  client is worse than a difference no client depends on: the python
  client 1.5.5 treats `remove_node`'s success as `None` either way). It
  needs one `docs/protocol.md` line under the differences: "`remove_node`
  of a node that failed to load forgets it locally (go-fabric
  `Registry.Forget`); matterjs-server answers NodeNotExists".

### SR-P2-adpt-82 (the lift's Q1) at go-fabric `v0.32.0`

The cited lines hold: `node/commissioning.go:197-200` —
`adv := h.advertisement()` then `adv.Discriminator = basic.discriminator`
(the instance name kept, only the discriminator swapped);
`client/discovery/scanner.go:721-723` — `if s.cache.has(lower) { return }`
(a known instance is not rebuilt); `:889-893` — `refresh` re-reads only
`Addresses` and `Hostname` (comment: matter.js
`CommissionableMdnsScanner.ts:525-531`). The server only passes the code
on (`controllerapi/cmd_commission.go:153`). Not a server row; the issue:

1. Symptom: a node that reopens a window under a new discriminator
   (`OpenBasicWindow`, go-fabric-ui's `ReplaceOwnWindow`) is not found by a
   controller that cached its commissionable instance before; a
   `ByLongDiscriminator` search times out.
2. Node side: `node/commissioning.go:197-200` keeps the commissionable
   instance name and swaps only the discriminator in the TXT.
3. Controller side: `client/discovery/scanner.go:721-723` ignores a cached
   instance; `:889-893` refreshes addresses and host name, never the TXT
   (`D`, `CM`).
4. Question for go-fabric: a new instance name per window on the node, or a
   cached device that follows its TXT in the scanner (and why a general
   `discover` after the open recovers it).
5. Reproduction: go-fabric-server's `TestP2X3FreshWindowOnEachNode/discover-first`
   on `fabrictest` (one node, a `discover`, a fresh window, pairing its code).

## Not-settled items: dispositions

| Item | Disposition | Reason |
| --- | --- | --- |
| X1 #3 — HA core derives a `/ble` URL and loses `?token=` | **no finding** | Home Assistant `2026.11.0` derives `/ble` only when `server_info.ble_proxy_enabled` is true (`homeassistant/components/matter/__init__.py:200`, derivation `:289-305`); this server never sets it (`controllerapi/events.go:96`, `:110-112`; `docs/by_design.md:129`). X1's "HA logs a warning when the server reports BLE" does not hold: `bluetooth_enabled` does not trigger it. The server needs no `/ble` (its BLE is `--bluetooth-adapter` / `--bluetooth-proxy`, not HA's bleak proxy, matterjs-server's `ble-proxy` package `BleProxyHandler.ts:88`). If `/ble` is ever served, the dropped query is Home Assistant's (decision 12, an issue there) |
| X1 #4 — no connection cap on either listener | **no finding** | Each unauthenticated connection is bounded by `ReadHeaderTimeout` 10 s / `ReadTimeout` 30 s (SR-P0-bound-65) and takes no `/ws` slot before the token (X1's `TestP2X1UnauthenticatedTakesNoSlot`); Go raises `RLIMIT_NOFILE` to the hard limit at start. A global accept cap (`netutil.LimitListener`) would turn a descriptor flood into a cheap lockout of Home Assistant core, the trusted client — worse than the flood; a connection flood is the network's to stop, as for any TCP service |
| X1 #6 — refused second `/bridge` clients not capped | **new row SR-P2-bound-140, note** | below |
| X1 #5 — go-fabric-ui's 64 event streams shared by anonymous viewers | **no finding, not an upstream issue now** | `DefaultMaxStreams` 64 (`gf-ui:fabricui/options.go:420-422`, used `handler.go:279`); this daemon has no mode that mixes anonymous viewers and admins: status mode has no admin to starve, `--web-admin-source` refuses every other source before go-fabric-ui (`web.go:96-110`), `--web-admin-unauthenticated` makes every viewer an admin. A per-peer share only matters for a host that mixes them; none does |
| X2 — camera ICE servers with TURN credentials passed to `/ws` | **no finding** | Parity: matterjs-server's offer event carries `ice_servers` with `username` and `credential` (`packages/ws-client/src/models/model.ts:366-381` at `0bd06f22`); Matter's WebRTC design has the device supply them; the receiver is Home Assistant core (trusted, decision 8), which decides whether to use a device-supplied relay |
| X2 — camera signal flood | **struck into bound-83's `/ws` note** | see Overlaps |
| X3 — decision 30's codes across a `/bridge` reconnect and a daemon restart | **reconnect held; restart → new row SR-P2-doc-141, note** | `TestP2VWindowCodesAcrossReconnectAndRestart` → `own own; event basic gen 2; after reconnect window=basic gen=2 qr=false` (a new client during the fresh window gets the open window and null codes: held) and `after restart window=own gen=1 qr-configured=true` with `generation after the restart (1) is not above the fresh window's (2)` (PASS, logged). The codes are right after the restart; only the generation starts again |

## New rows

### SR-P2-bound-140 — note — refused second `/bridge` clients are not capped

- **Where:** `bridgeapi/api.go:231-251` (upgrade, `protocol.Conn` built,
  then `refuse`), `:279-288` (`refuse`: error frame, `Flush` ≤ 5 s, close
  handshake ≤ 5 s + coder/websocket's wait).
- **Who:** a peer that already holds `/bridge`'s credential (token, or
  the socket's group); on a tokenless TCP listener `--bridge` is refused
  (decision 16).
- **Measured:** `go test ./bridgeapi -run TestP2VRefusedClientsHeld -count=1 -v`
  → `300 refused clients dialled in 277.561276ms: goroutines 27 -> 325 (both ends in one process), heap in use +9472 KiB`
  and `after 16 s: goroutines 24` (≈ 32 KiB per refused connection, both
  ends, freed within 16 s). Inferred: at 1 000 refusals/s about 15 000
  held, ≈ 0.5 GB, plus one Info line each.
- **Why a note:** the same peer can do bound-43 with one frame; the cost is
  time-bounded.
- **Fix:** as `/ws`'s slot (`controllerapi/api.go:400-407`): at most a few
  refusals in progress (e.g. 4); beyond, 503 before the upgrade with
  `fabricserver.bridge.refused` rate-limited. The documented refusal (error
  frame, `StatusBusy`) stays for the first ones.

### SR-P2-doc-141 — note — a window's `generation` starts again after a restart

- **Where:** `docs/protocol.md:557`, `:732`; `client/bridge.go:193-196`;
  go-fabric `node/observers.go:258-268` (`Generation` is the node's
  in-memory count).
- **Measured:** `TestP2VWindowCodesAcrossReconnectAndRestart` (above):
  generation 2 before the restart, 1 after.
- **Fix:** one sentence in both docs rows and the client's field comment:
  the generation counts within one run of the node; a client compares it
  only within one connection's run (after `server_info` of a new start it
  starts again).

## Questions for the owner wizard (recommendation first)

1. **SR-P2-auth-01 / -auth-02, the fix shape.**
   *Recommended:* at start, refuse a `--web-admin-source` that is a
   loopback, unspecified or host-local address unless
   `--web-admin-unauthenticated` (widened to cover this mode, with decision
   26's start warning) accepts that every local process is the admin; refuse
   a loopback, unspecified or host-local `--web-proxy-source` with no
   override; correct the refusal at `guard.go:149` to name a proxy on
   another address or a credential; a `docs/operations.md` line. *Other:*
   a new flag for the override; or wait for the pages' admin credential
   (decision 26's go-fabric-ui issue). *Architecture:* the best one is the
   pages' own admin credential upstream, which would retire both overrides;
   until it exists, "a source address is a credential only when only the
   proxy can produce it" is the one rule that matches decisions 16, 18 and
   26, and reusing the existing override keeps one flag with one meaning
   (an unauthenticated admin). The add-on is unaffected.
2. **SR-P2-bound-43, the fix shape.**
   *Recommended:* both — a linear walk (a stack of keys, the path built
   only when a duplicate is found) and a nesting cap on declarations and
   patches (e.g. 32 levels, `InvalidArguments` naming it), with the
   bounded-allocation guard. *Other:* the depth cap alone (still
   L·D²/2: 32 levels of 0.5 MiB names ≈ 256 MiB) or the linear walk alone.
   *Architecture:* the linear walk is the fix of the defect; the cap is
   right as well because no cluster value of the snapshot nests beyond a
   handful of levels and it bounds every decoder behind the walk too (one
   rule at the door).
3. **SR-P2-bound-83, rating and scope.**
   *Recommended:* medium on `/bridge`; bound the answers in the shared
   `protocol.Conn` (while in-flight bytes exceed `HighWaterCeiling` the
   read loop stops taking requests) for both halves, with a
   `docs/protocol.md` difference line for `/ws`. *Other:* `/bridge` only,
   `/ws` kept as matterjs-server. *Architecture:* the send path is one type
   both halves share; a pause that a client reading its answers never sees
   costs Home Assistant nothing, so one rule in one place is better than a
   per-half switch.
4. **#75 (SR-P2-err-80), disposition (decision 11).**
   *Recommended:* fold it into the phase-2 fix wave: `remove_node` of a
   load-failed node calls `Registry.Forget`, no `node_removed`, a
   `docs/protocol.md` difference line (matterjs-server answers
   NodeNotExists), close #75. *Other:* keep #75 open with the red test
   attached. *Architecture:* best — go-fabric offers the facade for exactly
   this case, and a record no client can remove is a defect, not parity
   worth keeping.
5. **SR-P2-brdg-40 / -bound-41, the fix shape.**
   *Recommended:* X2's (a) — a go-fabric issue for a listing of the node's
   stored reservations (facade gap), and here meanwhile the
   `docs/protocol.md` exception plus `declare` answering nothing new; the
   forget-on-first-declaration and a cap on held keys at the lift that
   carries the listing. *Other:* X2's (b), documentation and a `forget`
   duty on the client only; or a key file beside the store here.
   *Architecture:* the node's store is the one truth of the reservations; a
   second list beside it would drift, so the listing belongs in go-fabric.
6. **SR-P2-adpt-82.** *Recommended:* file the go-fabric issue as in the
   fact note; a `docs/operations.md` workaround line (close the fresh window
   and pair on the configured codes) until the lift. *Architecture:* the
   defect is between go-fabric's node and scanner; a server workaround
   would break the boundary rule (decision 14).
7. **Scope of the phase-2 fix wave.** *Recommended:* every confirmed row
   with a fix, lows and notes included (as decisions 20 and 29); upstream
   rows (adpt-82, the reservation listing of brdg-40/bound-41) as issues.
