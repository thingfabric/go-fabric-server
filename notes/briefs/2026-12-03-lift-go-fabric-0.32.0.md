# Brief — lift to go-fabric v0.32.0 and go-fabric-ui v0.17.0 (2026-12-03)

**Model:** Opus. One agent, no sub-agents. Owner decision 25
(2026-12-03, wizard): the lift lands in its own pull request now, before
the phase-1 fix wave of the review (it supersedes decision 7's "v0.30.0
or later in phase 4" for this step; phase 4 lifts whatever is newer then).

## Branch

Worktree `/home/markus/Dokumente/GitHub/go-fabric-server-lift`, branch
`chore/go-fabric-v0.32.0` from origin/main `fc967a5`. Work locally;
commits only (author `SukramJ <me@sukramj.dev>`, configured). **No push,
no pull request, no tag.** `export PATH=$HOME/go/bin:$PATH
GOTMPDIR=$HOME/.cache/gotmp-server`. Never `pkill -f`; guards in the
background with a summary log, kill by PID. Do not touch
`../go-fabric-server-review` (a review runs there).

## Read (slices)

- `CLAUDE.md` (Rules, the local guard set, "Work that needs go-fabric").
- go-fabric changelog sections 0.30.0, 0.31.0, 0.32.0 and go-fabric-ui
  sections 0.16.1, 0.17.0 from the module cache after `go get`
  (`$(go env GOMODCACHE)/thingfabric.dev/go-fabric@v0.32.0/changelog.md`,
  `…/go-fabric-ui@v0.17.0/changelog.md`), and go-fabric-ui's
  `Options.HostSecrets`, `HostSecret`, `Options.ReplaceOwnWindow` docs.
- `notes/review/2026-11-28/decisions.md` decisions 16, 19, 22 (token
  file, `/config/api_token` copy, drawn bridge passcode).

## Sections

1. **Bump**: go-fabric `v0.29.0` → `v0.32.0`; nested `ble/bluez`,
   `ble/esphome`, `wifi/wpasupplicant` `v0.27.0` → `v0.30.0`; go-fabric-ui
   `v0.16.0` → `v0.17.0`. `go mod tidy`; fix compile breaks; **no
   deprecated go-fabric identifier** may remain (owner rule: staticcheck
   SA1019 / `golangci-lint` clean, migrate any new deprecation now).
   `make generate` — if the parity snapshot moved, the regenerated files
   go in their own commit with the diff summarised; retired or new
   extensions/clusters handled as #89 did (start warning, tests, docs).
2. **Behaviour change (go-fabric 0.32.0, issue 658)**: the OnOff switch of
   a "with On/Off" LevelControl command now reaches OnOff listeners as
   `contract.OriginCommand`, not `OriginHostSet`. `bridgeapi/commands.go:48-71`
   branches on these origins. Work out what a `/bridge` client now sees
   for MoveToLevelWithOnOff / MoveWithOnOff / StepWithOnOff (an extra
   command/change notice for OnOff?), whether that is right for the
   bridge's wire (`docs/protocol.md` `/bridge` section), adapt code and
   docs, and add a test that drives one of these commands through a
   bridged dimmable light and asserts the frames the client gets.
3. **HostSecrets (go-fabric-ui #100; closes the interim of decision 22)**:
   set `Options.HostSecrets` on the pages of the controller and every
   node so an admin (host mode only, as the hook's contract says) sees
   the `/ws` integration URL with its token (decision 16:
   `ws://localhost:<port>/ws?token=<t>`, the host part as the add-on /
   stand-alone listener gives it; Unix socket: the socket path) and the
   token itself, each with a short hint. The token never appears in a log.
   Keep the `/config/api_token` copy (removing it would break add-on
   users' docs flow); `addon/DOCS.md` and `docs/operations.md` say the
   admin page shows it first. Tests: secrets present for an admin request
   in host mode, absent otherwise (use the ui fixture
   `node-status.200-secrets` shape).
4. **ReplaceOwnWindow (go-fabric-ui #99)**: set it for the bridge node and
   the registry nodes if it fits the server (an uncommissioned node opens
   its own window at start; the pages' "open window" answered 409 until
   now). If you decide not to, say why in the report.
5. **Rest of the deltas**: anything in go-fabric 0.30.0–0.32.0 or ui
   0.16.1–0.17.0 the server calls or should call (the changelogs' Hosts
   sections; e.g. `node` observers now run after the reassembly, camera
   `Provider.EndLostPeer` / `MatterDropFabric` changes, `Bridge.Stop`
   ending Identify) — adopt or state why not.
6. **Paperwork**: `changelog.md` Unreleased (0.11.0) lines (Changed: pins
   old → new; Added: admin pages show the token/URL; any behaviour
   change of section 2), `docs/` pin mentions, `THIRD-PARTY-NOTICES.md`
   if versions are listed there, `CLAUDE.md` unchanged unless it names a
   pin. Copy this brief into the first commit (it is already in the
   worktree).
7. **Guards**: the full local guard set of `CLAUDE.md` (`make ci`,
   `make race`, `make test-386`, `make cover-check`, `make fuzz-smoke`,
   `make vuln licenses secrets`, `make release` with `version-check`,
   `make docker`, `make addon-image` where the machine allows — else say
   skipped), and `make compat-python` (the `/ws` server moved under it).

## Report

`docs/reports/lift-0.32.0.md` in the fixed shape of `docs/reports/`
(per §, Guards with HEAD and one exit line each, Differences from the
brief, Decisions, Left out, Questions). Final message: commit list,
guard summary, decisions you took, questions for the owner. Nothing else.
