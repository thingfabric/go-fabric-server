# Report — lift to go-fabric v0.32.0 and go-fabric-ui v0.17.0

Brief: [`notes/briefs/2026-12-03-lift-go-fabric-0.32.0.md`](../../notes/briefs/2026-12-03-lift-go-fabric-0.32.0.md)
(owner decision 25). go-fabric **v0.29.0 → v0.32.0**, nested `ble/bluez`,
`ble/esphome`, `wifi/wpasupplicant` **v0.27.0 → v0.30.0**, go-fabric-ui
**v0.16.0 → v0.17.0**. Branch `chore/go-fabric-v0.32.0` from
`origin/main` at `fc967a5`. Local commits only; no push, pull request or
tag.

## §0 brief — `8f33969`

The brief, committed before this session.

## §1 bump — `b369c5c`

`go get` of the five modules, `go mod tidy`: only the five requires and
their `go.sum` lines move, no indirect module. No compile break; `go vet`
and `golangci-lint` (staticcheck SA1019 included) report nothing, so no
deprecated go-fabric identifier is used. `make generate` moves the
provenance stamp only (`x-go-fabric-version` in `schema.json` and
`declaration.schema.json`, `GoFabricVersion` in `tables_gen.go`): the
parity snapshot did not move (matter.js `db91886c`, Matter 1.6.1), so no
extension or cluster is retired or new and the regenerated files share the
bump's commit.

## §2 With-On/Off behaviour change — `12e9032`

Before v0.32.0, the OnOff switch of MoveToLevelWithOnOff, MoveWithOnOff
and StepWithOnOff reached the OnOff server's listeners as
`OriginHostSet`; `follow` (`bridgeapi/commands.go`) skips that origin (it
is the host's own `set`), so a `/bridge` client got `changed` of
`LevelControl` only and never learned that the light went on or off — a
silent break of the documented rule "`changed` after every change the host
did not make with `set`" (`docs/protocol.md`, Events). From v0.32.0 the
switch arrives as `OriginCommand`, and `/bridge` sends one `changed` of
`OnOff` with `origin: "command"` beside the `LevelControl` ones. This is
right for the wire: the client mirrors state it does not own, and the
switch is a controller's command. No code change was needed (the origin
branch already maps `OriginCommand` to `command`); the `follow` comment
and the `changed` row of `docs/protocol.md` say it.

`TestWithOnOffCommand` (`bridgeapi/withonoff_test.go`) declares a
DimmableLight (OnOff Lighting, LevelControl OnOff+Lighting, off at
level 1), commissions the node, sends MoveToLevelWithOnOff (level 200,
transition 0) over `/ws` and asserts: one `changed` of `OnOff`
(`onOff: true`, `attributes` `onOff`, the endpoint), `changed` of
`LevelControl` up to `currentLevel` 200, every one with origin `command`,
the controller reads `onOff` true, and no second `OnOff` `changed` within
300 ms. Control: the same test on go-fabric v0.31.0 / go-fabric-ui
v0.16.1 (a `-modfile` with `replace`, not committed) fails — the
`LevelControl` change arrives, no `OnOff` one.

## §3 HostSecrets — `881be10`

- `internal/daemon/web.go`: `apiSecrets(token, apiAddr)` is
  `Options.HostSecrets`: "API URL" `ws://<host>:<port>/ws?token=<t>`
  (token query-escaped) — host `localhost` for a loopback or unspecified
  bound address (the add-on's `127.0.0.1`, a stand-alone `:5580`), else
  the address (IPv6 bracketed); the port the bound one — and "API token",
  each with a one-line hint; on a Unix socket "API socket" with the path
  in place of the URL. Nil (no `host_secrets`) without a token.
- `internal/daemon/run.go`: `Config.apiAddr` (unexported, not a flag),
  set to `ln.Addr()` once the API listener is bound, so the URL carries
  the real port.
- go-fabric-ui asks the hook only for an admin's request in host mode
  (`--web-admin-source`, the add-on); never in token mode. Nothing logs
  the token.
- Docs: `addon/DOCS.md` (steps and *The API token*: the web UI first, the
  `api_token` copy kept, the "once go-fabric-ui can…" sentence gone),
  `addon/README.md`, `addon/translations/{en,de}.yaml` (port
  description), `docs/addon.md`, `docs/operations.md` (Authentication).

Tests (`internal/daemon/hostsecrets_test.go`): `TestWebHostSecrets` —
host-mode admin gets exactly the labels and values of go-fabric-ui's
fixture `node-status.200-secrets` (read from the module in use via
`go list -m`), each with a hint, nothing in a debug log; absent for a
host-mode non-admin, token mode, and no token. `TestAPISecrets` — the
URL per listener shape (IPv4/IPv6 loopback, unspecified, LAN v4, v6),
the socket path, nil without token or listener. `TestRunHostSecrets` —
`Run` with `127.0.0.1:0`: the URL carries the bound port, the log has no
token.

## §4 ReplaceOwnWindow — `4fa8ae5`

Set: a device node without a fabric opens its own window at start and
go-fabric reopens it after a fresh window closes, so the pages' "open
window" answered 409 for as long as the node had no fabric — the very
time an operator wants a fresh window. The option covers the default node
and the registry nodes (one handler). `TestTwoNodes` opens a window over
each node's own (200 with a QR code), a second one (409), closes it (204)
and pairs on the configured codes. `docs/operations.md` (the device-node
window paragraph) says so.

## §5 rest of the deltas

| go-fabric / ui change | Here |
| --- | --- |
| `node` observers after the reassembly (0.30.0) | No action: the server registers `OnFabricAdded`, `OnFabricRemoved`, `OnWindowTransition` only (`bridgeapi/api.go` `Observers`), none calls back into the Aggregator and none relies on synchronous delivery; no `OnSurfaceChanged` |
| value encoder malformed → FAILURE (0.30.0) | Inherited; the kits encode through go-fabric's own encoders |
| camera `Provider.EndLostPeer`, `MatterDropFabric`, End queue (0.30.0) | Inherited: the server uses `controller/camera` (`camera.New`), not `cluster/camera` directly |
| WebRTC requestor ACL on reassembly (0.30.0) | Inherited (controller's camera endpoint) |
| `Bridge.Stop` ends Identify (0.31.0) | Inherited: the server registers no `IdentifyHandler`; a host's Identify commands go through `handle_commands` |
| `fabrictest.FailNodeLoad` (0.31.0) | Not adopted here: it closes S16's Question 1 (#75 `remove_node` → `Registry.Forget`), which decision 11 gives to review phase 2 (Questions 2) |
| `fabrictest.Site.ControllerConfig` refuses `Registry` (0.31.0) | No test passes `ControllerOptions.Registry` |
| `WindowSnapshot.Generation`, one-lock snapshots (0.32.0) | Inherited for `commissioning_window`; `generation` not added to the `/bridge` event (no client need; a wire addition) |
| `(*onoff.Server).SetAttributesFrom` (0.32.0) | Not needed: `set` keeps `OriginHostSet` |
| ui 0.16.1 (rewordings, fixtures) | Nothing to do |

## §6 paperwork — `0e0fdb6`, lint fix — `6c19948`, report — this commit

`changelog.md` Unreleased: Added (host secrets; own window replaced),
Changed (pins; the `/bridge` `changed` of `OnOff`). No pin in
`THIRD-PARTY-NOTICES.md` or `CLAUDE.md`; not touched. `README.md`'s status
line names the released v0.10.0's pins and stays.

## Tests

| Test | Holds |
| --- | --- |
| `TestWithOnOffCommand` | §2, above; fails on v0.31.0 |
| `TestWebHostSecrets` | §3: fixture labels and values for the host-mode admin; absent otherwise; not logged |
| `TestAPISecrets` | §3: URL per listener shape, socket path, nil cases |
| `TestRunHostSecrets` | §3: bound port through `Run`, not logged |
| `TestTwoNodes` (+4 steps) | §4: 200 over the own window, 409 over the page's, close 204, pairing on the configured codes |

## Guards

| HEAD | Guards | Exit |
| --- | --- | --- |
| `0e0fdb6` | `make race`, `make test-386` (native GOARCH=386 on this amd64 host), `make cover-check`, `make vuln licenses secrets` | 0 each |
| `0e0fdb6` | `make ci` | 2 — lint only: gocritic `regexpSimplify` in `TestRunHostSecrets` (tests passed); fixed in `6c19948` |
| `0e0fdb6` | `make fuzz-smoke` | 2 — environment: "no space left on device" compiling `controllerapi` (the disk was full; see Differences); the remaining guards of that run were stopped |
| `6c19948` | `make ci`, `make fuzz-smoke`, `make release` (with `version-check`), `make docker`, `make addon-image` | 0 each |
| `6c19948` | `make compat-python` (`PYTHON` a scratch venv with `test/compat/requirements.txt`) | 0 — 10 passed, 1 skipped |

`6c19948` changes one regular expression in a test; race, 386,
cover-check and the security job were not rerun for it. No coverage
floor moved (`script/coverfloor/floors.txt` unchanged). No guard rerun
for the report commit (docs only).

## Differences from the brief

- Guards: the first run hit a full disk (`/` at 100 %, 530 MB free) in
  `make fuzz-smoke`. Go build cache entries under `~/.cache/go-build` that
  had not been used for more than 2 days were deleted (about 13 GB, the
  fuzz corpus kept; a cache, rebuilt on demand); the remaining guards
  were then rerun on `6c19948`.

- §1: the regenerated files share the bump's commit (the snapshot did not
  move; only the stamp).
- §2: no code change (the branch was already right; only the origin
  arriving moved); comment and docs only, plus the test.
- §4: `TestTwoNodes` pairs on the configured codes after closing the
  page's window, not on the page's fresh code (Questions 1).

## Decisions

- §3: no `host_secrets` without a token (nothing on the API is secret
  then); the URL's host is `localhost` for loopback and unspecified
  bound addresses (decision 16's form), the literal address otherwise;
  the bound listener's address via an unexported `Config.apiAddr` set in
  `Run`, not the flag string (`:0` would show port 0).
- §3: hints in English: "Paste it into Home Assistant's Matter
  integration as the server URL." / "Clients send it as Authorization:
  Bearer <token> or ?token=<token>." / "Clients on this host connect to
  this socket with the API token."
- §4: `ReplaceOwnWindow: true` for every device node.
- §5: `generation` stays off the `/bridge` wire.

## Left out

- #75 `remove_node` → `Registry.Forget` with `fabrictest.FailNodeLoad`
  (decision 11, phase 2; Questions 2).
- No push, pull request, tag.

## Questions

1. **A fresh window's code on the second fabrictest node.** Commissioning
   with the page's fresh QR code worked for the default node
   (discriminator 1905) but not for the registry node (discriminator
   2048): `commission_with_code` ran into its deadline, "no commissionable
   device answered: discovery of node with discriminator 2048"; go-fabric
   logged `commissioning.own_window.open discriminator=2048` and
   `fabricui.window.opened … replaced=true`. Not investigated to the root
   (fabrictest's site DNS-SD answers from the advertiser's records; a
   stale cached commissionable instance after an in-place replacement is a
   guess). Worth a go-fabric look (fabrictest or the discovery cache)
   before a test or a user relies on pairing with a replaced window's code
   on a second node; the live check stays the owner's release gate.
2. **#75 now unblocked.** go-fabric v0.31.0's `fabrictest.FailNodeLoad`
   answers S16's Question 1; per decision 11 the change belongs to review
   phase 2. Fold it there?
3. **`/bridge` `pairing_codes` during a page's window.** It keeps naming
   the configured codes while a page's fresh window runs (documented in
   `docs/operations.md`); with §4 that is now reachable on every
   uncommissioned node. Leave as documented, or report the open window's
   codes (a `/bridge` change)?
