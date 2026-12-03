# Phase 1, unit S (the security paths) — held

- Unit: S. Reviewer: Opus. Baseline `fc967a5` (worktree `review/p1` at
  `95c900e`, which adds only the brief: `git diff --stat fc967a5 HEAD`
  = `notes/briefs/2026-12-03-p1-review.md`).
- Pins read: go-fabric `v0.29.0`, go-fabric-ui `v0.16.0`, coder/websocket
  `v1.8.15` (module cache); matterjs-server `0bd06f22`
  (`git -C ../matterjs-server show`); matter-python-client `1.5.5`
  (`~/.cache/venv-server-compat`); Go `1.27.4` GOROOT.
- Files read (lines): `protocol/transport.go` 261, `refused_other.go` 14,
  `refused_windows.go` 21; `internal/daemon/http.go` 151, `web.go` 190,
  `controllerui.go` 108, `sealkey.go` 245, `guard.go` 417, `owner_unix.go`
  21, `owner_other.go` 12, `run.go` 40-285, 285-590 (listeners, token,
  probe wiring), 770-906 (`probe`, `trustStore`, BLE flags);
  `controllerapi/redact.go` 247, `settings.go` 392, `cmd_commission.go`
  503, `cmd_acl.go` 295, `attestation.go` 59, `api.go` 410;
  `bridgeapi/api.go` 250; `script/run.sh` 129, `addon/config.yaml` 93,
  `addon/Dockerfile` 47, `deploy/Dockerfile` 44,
  `deploy/systemd/fabric-server.service` 64. Tests: `protocol/transport_test.go`,
  `transport_fuzz_test.go`; `internal/daemon/guard_test.go` (index),
  `settings_internal_test.go`; the test index of the other S files.
  Context: `controllerapi/host.go:54-170`, `internal/daemon/nodes.go:215-300`,
  `registry.go:159-184`, `docs/operations.md:380-420`, `:445-475`, `:555-600`.
- Probes (all under `$HOME/.cache/server-p1/S/`):
  1. `f/main.go` (`go run main.go`): the `discovery_timeout_s` check of
     `cmd_commission.go:33` on amd64.
  2. `tree/controllerapi/zz_probe_s_internal_test.go` (copy of the tree;
     `go test ./controllerapi -run TestProbeSettingsSaveFailureKeepsMemory -v -count=1`).
  3. `u/main.go` (`go run main.go`): whether a Unix listener's Close
     unlinks its socket file.
  4. Greps: `discovery_timeout` in Home Assistant core's `components/matter`
     (no hit); `systemd-analyze syscall-filter @resources/@default`
     (`prlimit64` in `@default`, so the unit's `~@resources` does not hit
     Go's start-up `setrlimit`: no finding).

Counts: 0 high, 0 medium, 7 low, 7 note (14).

## Findings

| ID | Sev. | Where (`fc967a5`) | Claim | M/I |
| --- | --- | --- | --- | --- |
| SR-P1-wire-01 | low | `controllerapi/cmd_commission.go:52-58`, `:127`, `:144-146`, `:210-237` | `discovery_timeout_s` (and the 5-minute default) bounds the whole commissioning, not the search: a short value cuts a device that was found mid-commissioning | I (code); M (HA core does not send it) |
| SR-P1-data-02 | low | `controllerapi/cmd_commission.go:33-35` | `discovery_timeout_s` above about 9.2e9 overflows the `time.Duration` conversion on amd64 and is accepted (then ignored) instead of refused; arm64 refuses it | M |
| SR-P1-wire-04 | low | `controllerapi/cmd_commission.go:186-201` | `commission_on_network` refuses a `filter_type` outside 0–4, where matterjs-server commissions without a filter; not a recorded difference | M (code and reference) |
| SR-P1-err-06 | low | `controllerapi/settings.go:214-219`, `:282-302`, `:304-315`, `:319-343` | The settings store changes its memory before `saveLocked`; a failed save returns an error but the credential (or label) stays in effect until restart | M |
| SR-P1-seal-07 | low | `internal/daemon/sealkey.go:122-141` | A created seal key file is neither synced nor its directory: a crash after the first sealed write can leave no key, and every sealed store is lost | I |
| SR-P1-conc-08 | low | `controllerapi/api.go:368-372` vs `:404-406`; `bridgeapi/api.go:205-210` vs `:223-228` | A connection past the `closing` check when `Shutdown` runs is registered afterwards and served on a shut-down half (no `server_shutdown`, not closed) | I |
| SR-P1-cfg-10 | low | `deploy/systemd/fabric-server.service:63-66` with `:76`, `:84` | The unit's token-file example `/var/lib/fabric-server-token` cannot work under its own `ProtectSystem=strict` and `DynamicUser` | I |
| SR-P1-cite-03 | note | `controllerapi/cmd_commission.go:22-24`, `:34` | Cites `WebSocketControllerHandler.ts:1895-1896` for `MAX_DISCOVERY_TIMEOUT_S`; at `0bd06f22` it is `:255-267`, and the refusal's text differs | M |
| SR-P1-data-05 | note | `controllerapi/cmd_commission.go:189-196` | `filter` is truncated to the field's width (`uint8`, `uint16`) instead of refused, so `filter_type` 1 with 261 searches discriminator 5 | M (code) |
| SR-P1-conc-09 | note | `internal/daemon/run.go:577-580` | After `srv.Shutdown` closed the Unix listener (which unlinks the file), `os.Remove` removes the path again, which can be another instance's socket bound in between | M |
| SR-P1-auth-11 | note | `internal/daemon/guard.go:118-147`; `web.go:143-144` | `--web-admin` on a loopback `--web` makes every local process the pages' admin (pairing codes, erase, controller admin routes) without a word at start, while `--bridge` on a tokenless loopback TCP listener is refused for the pairing codes | M (code); documented |
| SR-P1-bound-12 | note | `controllerapi/cmd_acl.go:229-244` | A failed DCL vendor fetch is not remembered: offline, every `get_vendor_names` fetches again under the mutex, each up to the ledger client's 5 s | M (code) |
| SR-P1-test-13 | note | `protocol/transport.go:194-207` | No fuzz target for `hostAllowed`, the parse of the untrusted `Host` header on a tokenless listener (decision 14) | M |
| SR-P1-cfg-14 | note | `internal/daemon/run.go:798-806`; `guard.go:386-398` | With `--enable-test-net-dcl` an invalid `--trust` value is never checked, and the "wins over" warning names only `--trust production` | M (code) |

## Details

### SR-P1-wire-01 (low)

- Claim: `commissionContext(ctx, timeout)` puts one deadline around the
  whole `Pair` (`:144-146`) and around discovery plus `ForDevice` plus
  `Commission` (`:214-237`); with `discovery_timeout_s` the deadline is
  that value, without it `PairTimeout` (5 minutes, `api.go:186-188`). A
  device found after 25 s of a 30 s `discovery_timeout_s` has 5 s for
  PASE, attestation, network provisioning and CASE; the commissioning is
  cancelled with the fail-safe armed.
- Reference: matterjs-server passes the value as the commissioning's
  `discoveryTimeout` only (`packages/ws-controller/src/server/WebSocketControllerHandler.ts:1313`,
  `:1351`, `:1404` at `0bd06f22`); go-fabric states that matter.js's
  `commissionNode` "sets no overall deadline … only the discovery's
  timeout", and that "a deadline around the whole pairing would cut the
  commissioning of a device that was found — over BLE onto Thread the
  step-18 reconnect alone may take minutes" (`controller/controller.go:92-100`,
  `:1228-1237` at `v0.29.0`). The python client documents the argument
  as "seconds to find and pair" (`matter_server/client/client.py:227`,
  1.5.5).
- Measured: `grep -rn discovery_timeout homeassistant/components/matter/`
  in Home Assistant core: no hit — the integration does not send it, so
  Home Assistant meets only the 5-minute default.
- Inferred: a client passing a short value fails commissionings
  matterjs-server completes; the 5-minute default also bounds a long
  BLE-to-Thread commissioning go-fabric leaves unbounded.
- Fix: `commission_on_network`: bound `discoverUntil` by the window only
  and commission under `context.WithoutCancel(ctx)` plus
  `PairOptions`/commissioner budgets. `commission_with_code`: go-fabric's
  `Pair` has no search-only bound beyond its 1-minute default for a ctx
  without a deadline (`controller.go:1233-1237`), so a facade gap
  (`PairOptions.SearchTimeout` or similar) for a go-fabric issue; until
  then pass no deadline (go-fabric bounds the search) and document the
  difference. Red test: a fake backend whose device answers at 0.9 × the
  timeout and whose commissioning takes 0.5 × it — succeeds.

### SR-P1-data-02 (low)

- Claim: `time.Duration(v*float64(time.Second)) > maxDiscoveryTimeout`
  converts before comparing; a float beyond `int64` nanoseconds is
  implementation-defined (amd64: `math.MinInt64`), passes the check, and
  the negative duration then falls back to the default in
  `commissionContext` (`:56-58`).
- Reference: matterjs-server refuses `!(seconds > 0 && seconds <= 172800)`
  (`WebSocketControllerHandler.ts:261-264`).
- Measured: probe 1, amd64: `1e10 -2562047h47m16.854775808s false`,
  `1e300 … false`, `9.3e9 … false` (false = not refused); `172800.000001
  … true`.
- Fix: compare `v > maxDiscoveryTimeout.Seconds()` before converting.
  Red test: `discovery_timeout_s: 1e10` → `InvalidArguments`.

### SR-P1-wire-04 (low)

- Claim: `default: return invalidArgs(… "filter_type %d is not one of 0 to 4")`.
- Reference: matterjs-server's `case 0: default:` commissions any device
  with the passcode (`WebSocketControllerHandler.ts:1430-1434`, the switch `:1409-1435`). Not in
  `docs/protocol.md` (grep `filter_type`: no hit); B16 covers `ip_addr`
  only.
- Fix: follow matterjs-server, or record the refusal as a deliberate
  difference in `docs/protocol.md`. Red test: `filter_type: 5` against
  the recorded behaviour.

### SR-P1-err-06 (low)

- Claim: `setLabel`, `setWifi`, `setThread`, `removeWifi`, `removeThread`
  assign `s.data` and then save; the error of `saveLocked` is returned,
  the memory is not rolled back. `get_all_credentials`, the pages'
  credential list and a commissioning (`bleNetwork`) then use the entry
  the client was told failed; a restart drops it.
- Measured: probe 2 (storage directory made 0500):
  `setWifi err=open …/server.json.tmp-2391700621: permission denied; in memory after the failure: &{ID:x SSID:ssid Credentials:secret-pass}`;
  `setLabel err=… permission denied; label in memory: "NewLabel"`.
- Fix: build the new `settingsData` on a copy, save it, assign on
  success. Red test: the probe, asserting the entry is absent.

### SR-P1-seal-07 (low)

- Claim: `createSealKey` writes and closes the file, no `f.Sync()`, no
  `syncDir`; `createSecretFile` (`guard.go:96-116`, the token) does both.
  The controller then seals the new fabric's secrets in a synced SQLite
  database. A power loss before the file system commits the key (ext4's
  delayed allocation can leave it empty) leaves sealed stores without
  their key; `readSealKey` then refuses the start (`:113-116`), and the
  fabric is unrecoverable.
- Severity: low — the window is the first seconds after the key is
  created; the consequence is total.
- Fix: create the key through `createSecretFile` (one code path, synced,
  directory synced). Red test: a seam (`createSecret`, already a
  variable) asserting the key file goes through it.

### SR-P1-conc-08 (low)

- Claim: both `ServeHTTP`s read `closing` under the lock, release it,
  upgrade, and register the connection under the lock again without
  re-checking. A `Shutdown` in between snapshots the connections without
  it (`api.go:333-337`; `bridgeapi/api.go:185-189`), so the new one gets
  no `server_shutdown`, is not closed, and is served on a half whose
  loop (`api.go:360-363`) or node is stopped. In the daemon this matters
  for a registry node's `end` and `erase` (`nodes.go:224-233`, `:268-271`):
  the late `/bridge` client stays attached to the old half (the route
  goes or is replaced), and for `/ws` until the process exits.
- Inferred: no seam to hold the window open; not reproduced.
- Fix: in `newConn` and at `bridgeapi/api.go:223`, refuse when
  `s.closing` (close with `StatusGoingAway`). Red test: an internal test
  that calls `Shutdown` after the check and before registration (a test
  hook) and asserts the connection is closed.

### SR-P1-cfg-10 (low)

- Claim: the comment offers `FABRIC_SERVER_TOKEN_FILE=/var/lib/fabric-server-token`.
  `ProtectSystem=strict` (`:84`) leaves only the `StateDirectory`
  writable, so the daemon's create fails (read-only file system); a file
  the operator creates there beforehand belongs to root, and the dynamic
  user (`:76`) cannot read it at 0600, while 0644 is refused by
  `readSecretFile` (`guard.go:84-86`). The start fails either way.
- Inferred: no systemd on the review machine; `ProtectSystem=strict`
  semantics from systemd.exec.
- Fix: `FABRIC_SERVER_TOKEN_FILE=/var/lib/fabric-server/api_token` (inside
  the `StateDirectory`), or `LoadCredential=` with
  `$CREDENTIALS_DIRECTORY`; say the same in `docs/operations.md`
  "systemd".

### SR-P1-cite-03 (note)

- `cmd_commission.go:22-23`: "`MAX_DISCOVERY_TIMEOUT_S`, 48 hours
  (`WebSocketControllerHandler.ts:1895-1896`)". At `0bd06f22` the constant
  is `:255`, its check `:257-267`; `:1890-1898` is the camera session
  end. The refusal reads "a number above 0 and at most 172800"; the
  reference's "a number of seconds above 0 and at most 172800, got <v>".
- Fix: the range `:255-267`; take the reference's text.

### SR-P1-data-05 (note)

- `uint8(*a.Filter)`, `uint16(…)`, `uint32(…)` with `//nolint:gosec`
  truncate a `filter` beyond the field: `filter_type` 1, `filter` 261
  searches short discriminator 5. matterjs-server passes the number on
  (`WebSocketControllerHandler.ts:1410-1428`). The passcode must still
  match, so a wrong device is unlikely.
- Fix: refuse a filter beyond 15 (short), 4095 (long), 0xFFFF (vendor),
  0xFFFFFFFF (device type). Red test: `filter_type` 1, `filter` 261 →
  `InvalidArguments`.

### SR-P1-conc-09 (note)

- `srv.Shutdown` closes `ln`; a `*net.UnixListener` from `Listen`
  unlinks its path on `Close`. The following `os.Remove(listen.Address)`
  then removes whatever is at the path, which is another instance's live
  socket if one started in between (the shape of P0-PM-08).
- Measured: probe 3: `after Close, socket file: lstat …/s-probe.sock: no such file or directory`.
- Fix: drop the `os.Remove`. Red test: bind a second listener at the
  path after shutdown begins; it survives.

### SR-P1-auth-11 (note)

- `checkBridgeListen` refuses `--bridge` on a tokenless TCP listener
  because `/bridge` hands out the pairing codes (decision 16), but
  `checkWebAdmin` accepts `--web-admin` on a loopback `--web` without a
  warning, and the page's token is in an open answer
  (`docs/operations.md:564-568`), so every local process (untrusted,
  decision 8) reads the same pairing codes, erases and creates nodes and
  uses the controller's admin routes. Documented, so a note; whether
  decision 18 meant loopback to stay open is for the owner (Not settled).
- Fix (if the owner wants it): a start warning, or require
  `--web-admin-source` / a page credential under `--bridge`.

### SR-P1-bound-12 (note)

- `dclVendors`: on a fetch error with `cache == nil` it returns `base`
  without recording the attempt, so every later call fetches again,
  each under `mu` (callers serialise), each up to `dcl.DefaultTimeout`
  5 s (`dcl/client.go:38-40` at `v0.29.0`); an expired cache with a
  failing ledger also refetches on every call (`:236-238`).
- Fix: record the failed attempt's time and retry after a backoff (an
  hour). Red test: a failing `Vendors` source called twice fetches once.

### SR-P1-test-13 (note)

- `make fuzz-smoke`'s targets cover `RequireToken` and `ParseListen`
  (`transport_fuzz_test.go:22`, `:78`), not `AllowHosts`, which phase 0's
  fix wave added; the `Host` header is attacker-chosen on a tokenless
  listener. `TestAllowHosts` (`transport_test.go:119-143`) is a table.
- Fix: `FuzzAllowHosts`: an admitted `Host` is a loopback IP literal,
  `localhost`, under `.localhost`, or a listed name; join `fuzz-smoke`.

### SR-P1-cfg-14 (note)

- `trustStore` overwrites `trust` with "development" when
  `--enable-test-net-dcl`, so `--trust bogus --enable-test-net-dcl`
  starts; `warnTrust` adds "(wins over --trust production)" only for the
  literal "production". Without `--controller` `--trust` is not checked
  at all.
- Fix: parse `--trust` first in `Run` (before the listener), then apply
  the test DCL; the warning names the `--trust` given.

## Clean

`protocol/transport.go` (but test-13), `refused_other.go`,
`refused_windows.go`; `internal/daemon/http.go`, `web.go`,
`controllerui.go`, `owner_unix.go`, `owner_other.go`, `guard.go` (but the
notes auth-11, cfg-14), `run.go`'s flags, `env`, `defaultStorage`,
`probe` (but conc-09, cfg-14); `controllerapi/redact.go` (fails closed on
every unknown), `attestation.go` (matches `ControllerCommandHandler.ts:305-314`,
`:2041-2053` at `0bd06f22`), `cmd_acl.go`'s ACL and binding writes
(match `ControllerCommandHandler.ts:2624-2703`), `api.go`'s upgrade and
cap (compression off by default, `ws:compress.go:20-23`; hijack clears
deadlines, `go:net/http/server.go:326`); `bridgeapi/api.go` (but
conc-08); `script/run.sh`, `addon/config.yaml`, `addon/Dockerfile`,
`deploy/Dockerfile`.

## Not settled

- wire-01: the fix of `commission_with_code` needs a search-only bound
  in go-fabric's `Pair` (facade gap) or the decision to pass no deadline;
  matter.js's `CommissioningDiscovery.ts` was not read at its pin (the
  statement rests on go-fabric's comment and matterjs-server's call
  site).
- conc-08: not reproduced (no seam in the window); inferred from the two
  lock sections.
- cfg-10: no systemd on the machine; inferred from the unit's directives.
- auth-11: whether decision 18 (beyond loopback only) is to stay as it
  is for a loopback `--web-admin` under decision 8 — an owner question.
- Out of this unit: the builder stages pull `golang:1.27.4-alpine` by tag,
  not digest (`addon/Dockerfile:20`, `deploy/Dockerfile:16`) — phase 3's
  supply chain; `sealkey.go` cites go-fabric at `v0.28.0`
  (`:26`, `:32`, `:54`, `:166`, `:192`) — phase 3's cite unit.
