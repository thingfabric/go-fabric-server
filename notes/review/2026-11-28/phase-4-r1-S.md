# Phase 4, convergence run 1 — unit S (security paths)

- **Unit:** S, IDs 01–39. Reviewer on Opus (brief
  `notes/briefs/2026-12-04-p4-r1-review.md`).
- **Baseline:** `fe322ae` (#104, go-fabric `v0.33.0` lift); delta read
  with priority: `git diff 8c76dbe fe322ae` on the unit's files (34 files,
  +2333/−440).
- **Pinned sources read:** go-fabric `v0.33.0` and go-fabric-ui `v0.17.0`
  from the module cache; matterjs-server `0bd06f22`
  (`WebSocketControllerHandler.ts`, `ControllerCommandHandler.ts`,
  `ConfigStorage.ts`); `dependabot/fetch-metadata` at the pinned SHA
  `25dd0e34` (its PR-author check, for the auto-merge workflow); Go
  1.27.4's `net/http` (`hijackLocked`).

## Files read (lines at `fe322ae`)

| File | Lines |
| --- | --- |
| `protocol/transport.go` | 306 |
| `protocol/refused_other.go`, `refused_windows.go` (+ tests 24, 19) | 47, 26 |
| `protocol/clip.go` | 30 |
| `internal/daemon/http.go` | 170 |
| `internal/daemon/web.go` | 237 |
| `internal/daemon/controllerui.go` | 108 |
| `internal/daemon/sealkey.go` | 238 |
| `internal/daemon/guard.go` | 497 |
| `internal/daemon/owner_unix.go`, `owner_other.go` | 21, 12 |
| `internal/daemon/run.go` — flags, env, listeners, token, probe, `trustStore` (`:1-695`, `:860-1040`) | 1040 |
| `controllerapi/redact.go` | 247 |
| `controllerapi/settings.go` | 442 |
| `controllerapi/cmd_commission.go` | 556 |
| `controllerapi/cmd_acl.go` | 327 |
| `controllerapi/attestation.go` | 59 |
| `controllerapi/api.go` | 460 |
| `bridgeapi/api.go` | 347 |
| `script/run.sh` | 150 |
| `addon/config.yaml`, `Dockerfile`, `DOCS.md` | 110, 66, 134 |
| `deploy/Dockerfile`, `deploy/systemd/fabric-server.service` | 51, 70 |
| `.github/workflows/*` (security halves: triggers, permissions, pins, secrets) | 687 |

Tests read for these files (test names and the guards' bodies where a
guard's bite was in question): `protocol/transport_test.go`,
`transport_fuzz_test.go`, `clip_test.go`; `internal/daemon/gates_test.go`,
`guard_test.go` (`TestRunRefusesExposure` whole), `web_test.go`,
`hostsecrets_test.go`, `proxy_test.go`; `controllerapi/commission_internal_test.go`
(`:140-206` whole), `hostiledata_test.go` (`TestRefusedCodeNotEchoed`),
`commands_test.go` (`TestCommissionFailures`); `test/addon/run_test.sh`
(assertions).

## Probes run (all in a scratch directory, a `git archive fe322ae` copy)

| # | Command | Result line |
| --- | --- | --- |
| P1 | `sed -i '168s/.*/\t_ = timeout/; 169d' controllerapi/cmd_commission.go && go test -count=1 ./controllerapi/` (SearchTimeout and backstop both removed) | `--- FAIL: TestCommissionFailures (120.08s)` / `commands_test.go:410: want error 1, got context deadline exceeded` — the search bound is guarded |
| P2 | `sed -i '169d' controllerapi/cmd_commission.go && go test -count=1 ./controllerapi/` (only `opts.CommissionTimeout = CommissionBackstop` removed) | `ok  	thingfabric.dev/go-fabric-server/controllerapi	42.627s` — the backstop's wiring is unguarded (SR-P4-test-05) |
| P3 | `go doc thingfabric.dev/go-fabric/controller Controller.PairDiscovered` (module at `v0.33.0`) | `func (c *Controller) PairDiscovered(ctx context.Context, dev client.Device, passcode uint32, opts PairOptions) (*client.Node, error)` |
| P4 | `gh api repos/dependabot/fetch-metadata/contents/src/dependabot/verified_commits.ts?ref=25dd0e34…` | `if (!skipVerification && pr.user.login !== DEPENDABOT_LOGIN)` and the first commit's author checked — the `github.actor` condition of the auto-merge job is backed by the PR author check |
| P5 | `docker run --rm --entrypoint /bin/sh go-fabric-server-addon:… -c 'grep -rln KILL_GRACETIME …'` (D's carried `invalid number '--'`) | timed out after 60 s, no result; no container left |

## Findings

| ID | Sev. | `file:line` | Claim |
| --- | --- | --- | --- |
| SR-P4-adpt-01 | low | `controllerapi/cmd_commission.go:239-249`, `:82-83` | `commission_on_network` commissions through `Registry.ForDevice`/`Commission`, which has no `CommissionTimeout`; go-fabric `v0.33.0` already offers `Controller.PairDiscovered` with `PairOptions.CommissionTimeout` — the facade gap decision 49 and go-fabric#675 wait on does not exist, and the path skips the pairing pipeline the pages use |
| SR-P4-test-05 | low | `controllerapi/commission_internal_test.go:162-169`; `cmd_commission.go:169` | `TestCommissionBackstop` asserts only the constant's value; nothing checks that `commission_with_code` passes it into `PairOptions.CommissionTimeout` |
| SR-P4-doc-06 | note | `bridgeapi/api.go:241-244` | `ServeHTTP`'s doc says a second client "receives an error frame naming the holder"; `refuse` (`:335-346`) names no holder since SR-P0-leak-83 |
| SR-P4-doc-07 | note | `controllerapi/settings.go:304-308` | `setWifi`'s doc comment sits on `credentials`; `setWifi` (`:344`) has none; `removeWifi`'s doc (`:379-380`) says the default entry "is cleared, not removed", the code removes it |
| SR-P4-cfg-08 | note | `addon/config.yaml:164-168` | `bluetooth_proxies` entries carry the ESPHome API encryption key as `str?`, shown in clear in the add-on's configuration form; a masked type is not used |
| SR-P4-sup-09 | note | `.github/workflows/addon-image.yml:15-19`, `:132-134` | A dispatch from an older release tag (the documented rebuild path) pushes that old version as `:latest` of both add-on images |
| SR-P4-doc-10 | note (unit C) | `controllerapi/cmd_server.go:196-199` | `cmdGetAllCredentials`' comment says the Thread entries carry only their id because go-fabric does not export a dataset reading; `threadSummary` (`settings.go:424-442`) returns `networkName` and `extPanId` through `thread.DecodeDatasetHex` |

Counts: 0 high, 0 medium, 2 low, 5 note.

## Details

### SR-P4-adpt-01 — low — `commission_on_network` bypasses `Controller.PairDiscovered`

- **Where:** `controllerapi/cmd_commission.go:239-249` (`reg.ForDevice`,
  `reg.Commission` with `client.CommissionOptions`), the constant's doc
  `:82-83` ("commission_on_network has no such bound yet: go-fabric's
  client.CommissionOptions carries none"); `changelog.md:215-218`
  ("`commission_on_network` has none yet"); decision 49's last clause and
  thingfabric/go-fabric#675 (open; its "Why" says the registry path is the
  one `commission_on_network` must use).
- **Reference:** go-fabric `v0.33.0` `controller/controller.go:1087`
  (`PairOptions` configure `Pair` and `PairDiscovered`), `:1142-1157`
  (`CommissionTimeout` bounds "for one … [Controller.PairDiscovered]
  names"), `:1269-1286` (`PairDiscovered`: "the same pipeline as Pair's …
  the attestation policy of `OnAttestationFailure` … the diagnostic trace
  … counted once as pair.failures"). go-fabric-ui `v0.17.0`
  `fabricui/gofabric/gofabric.go:599`, `:633`: the pages commission a
  discovered device through `PairDiscovered`.
- **Measured:** P3 — the method is in the pinned module; the server's
  `Backend` interface (`controllerapi/backend.go:19-25`) has `Pair` and
  `Registry`, not `PairDiscovered`.
- **Inferred:** (a) The bound decision 49 chose for a commissioning a
  device can stretch is available for `commission_on_network` today:
  `PairDiscovered(pctx, *dev, *a.SetupPinCode, opts)` with
  `opts.CommissionTimeout = CommissionBackstop`. A hostile LAN device
  (untrusted, decision 8) answering the filter keeps a `/ws` in-flight slot
  and a goroutine up to its `MaxCumulativeFailsafeSeconds` (about 18 h, or
  unbounded when absent) after Home Assistant asks for it; `Shutdown`
  still cancels it (`commissionContext`). (b) The `/ws` path differs from
  the pages' for the same act: no diagnostic trace entry (the pages'
  Diagnostics tab), no `pair.failures` count on `GET /metrics`, and the
  passcode check of `setup.IsValidPasscode` comes from the registry, not
  the pipeline. Low: the trigger is the trusted client's request and the
  slot is one of 64; the point for the owner is that decision 49's
  "follows with #675" rests on a facade gap that is not one.
- **Proposed fix:** add `PairDiscovered` to `Backend`; `commission_on_network`
  calls it with `pairOptions()` plus `CommissionTimeout =
  CommissionBackstop` (the search stays `discoverUntil`'s); drop the
  "none yet" line of `:82-83` and `changelog.md`; comment on go-fabric#675
  that the host no longer needs it (or close it), and amend decision 49.
  Red test: a fake backend recording the `PairOptions` a commissioning
  passes — `commission_on_network` against a found device must reach
  `PairDiscovered` with `CommissionTimeout == CommissionBackstop` (red
  today: the registry path is taken); the same fake closes SR-P4-test-05.

### SR-P4-test-05 — low — the backstop's wiring is unguarded

- **Where:** `controllerapi/commission_internal_test.go:162-169`
  (`TestCommissionBackstop`: `CommissionBackstop < 10*time.Minute ||
  CommissionBackstop <= controller.DefaultPairTimeout`), the wiring
  `cmd_commission.go:169`.
- **Measured:** P2 — with `cmd_commission.go:169` deleted the whole
  package passes (`ok … controllerapi 42.627s`); P1 shows the neighbouring
  `opts.SearchTimeout` *is* guarded by `TestCommissionFailures`
  (`commands_test.go:410`). No test double records `PairOptions`
  (`git grep -n "func (.*) Pair(" -- '*_test.go'`: none).
- **Inferred:** decision 49's backstop can be dropped from the call (a
  refactor, a merge) with the package green; the test pins a number, not
  the behaviour.
- **Proposed fix:** the recording backend of SR-P4-adpt-01's red test,
  asserting `CommissionTimeout` and `SearchTimeout` for
  `commission_with_code` (and, after adpt-01, `commission_on_network`).

### SR-P4-doc-06 — note — refusal doc names the holder

`bridgeapi/api.go:241-244`: "A second client while one is connected
receives an error frame naming the holder". `refuse` (`:335-346`) sends
"the bridge half has a client; one bridge client at a time" and puts the
holder only into the log, as SR-P0-leak-83 fixed. Fix: "an error frame
stating that the half has a client (the holder goes to the log only)".
No test needed (doc only); `TestRefused…` already asserts the frame.

### SR-P4-doc-07 — note — misplaced and wrong settings comments

`controllerapi/settings.go:304-305` ("setWifi stores an entry. A blank
password keeps the stored one for an unchanged SSID only") heads the
`credentials` doc block; `setWifi` (`:344`) is undocumented.
`:379-380`: "the default entry is cleared, not removed" — `removeWifi`
deletes every entry with the id, the default included (observably the
same: `summaries` always lists a default; matterjs-server deletes too,
`ConfigStorage.ts:285-290` at `0bd06f22`). Fix: move the two sentences to
`setWifi`; reword `removeWifi`'s doc.

### SR-P4-cfg-08 — note — ESPHome keys in clear in the add-on form

`addon/config.yaml:164-168`: `bluetooth_proxies: - str?`; an entry is
`host[:port][,key]` with the base64 API encryption key (`DOCS.md:83-87`).
`run.sh:136` keeps the key out of the log and `:139-141` off the command
line, but the Supervisor's form shows the entry as typed. Inferred: the
reader is a Home Assistant admin (trusted), so the gain is against
shoulder-surfing and screenshots in issue reports. Fix: a separate
`password?` list for the keys, or `password?` entries (the form masks
them) with `DOCS.md` saying so; `test/addon/run_test.sh` keeps its
"key not in the log" case.

### SR-P4-sup-09 — note — `:latest` from an older tag

`.github/workflows/addon-image.yml:15-19` documents dispatching from a
release tag "to rebuild that release's images"; `:132-134` always tags
`:latest` beside `:<version>`. A rebuild of `v0.9.x` after `v0.10.0` moves
`:latest` back. Inferred: the Supervisor pulls `:<version>`
(`config.yaml:85-89`), so installed add-ons are unaffected; a user or a
script pulling `:latest` gets the older image. Fix: push `:latest` only
when the tag is the highest `v*` tag (`git tag --sort=-v:refname | head
-1`), or only on `push` events. CI-only, no local test.

### SR-P4-doc-10 — note (unit C) — stale `get_all_credentials` comment

`controllerapi/cmd_server.go:196-199` says the Thread entries carry only
their id because go-fabric's facade does not export a dataset reading;
`settings.go:424-442` (`threadSummary`) answers `networkName` and
`extPanId` through `thread.DecodeDatasetHex`. Fix: the comment.

## Clean

- `protocol/transport.go`: clean. `RequireToken` constant-time, scheme
  case-insensitive, header over query; `AllowHosts`/`hostAllowed` refuse
  bracket tricks and unbalanced input; `CheckListen`/`CheckBound` fail
  closed (an upper-case `LOCALHOST` is treated as non-loopback);
  `clearStaleSocket` uses `Lstat` (a symlink is not followed).
- `protocol/refused_other.go`, `refused_windows.go`, `clip.go`: clean.
- `internal/daemon/http.go`: clean (every route through `muxRoutes` →
  `RequireToken`; `/metrics` omits `cmdline`).
- `internal/daemon/web.go`: clean; the `Options.AllowHost` citation
  `fabricui/options.go:333-343` at `v0.17.0` holds; `HostSecrets` is served
  by go-fabric-ui to an admin in host mode only
  (`handlers_node.go:197-207`), matching the comment.
- `internal/daemon/controllerui.go`: clean.
- `internal/daemon/sealkey.go`, `owner_*.go`: clean.
- `internal/daemon/guard.go`: clean (token create with `O_EXCL`, synced;
  the race re-read; modes checked; `newHTTPServer`'s claim that a hijack
  clears the deadlines holds at Go 1.27.4, `net/http/server.go`
  `hijackLocked` → `rwc.SetDeadline(time.Time{})`).
- `internal/daemon/run.go` (S's parts): clean. `actionFlags` not from the
  environment; the token resolved before `CheckListen`, `checkBridgeListen`
  and `apiHandler`; the listener bound and `CheckBound` before any store;
  `trustStore` matches `controller.Trust` at `v0.33.0`
  (`controller/open.go:88-116`: the partial store returned beside an error
  is refused); `probe` sends the token only as a header.
- `controllerapi/redact.go`, `attestation.go`, `api.go`: clean.
- `controllerapi/cmd_acl.go`: clean; `set_acl_entry` and
  `set_node_binding` match `ControllerCommandHandler.ts:2620-2703` at
  `0bd06f22` (self-subject filter, fabric index).
- `controllerapi/settings.go`: clean apart from doc-07 (a Thread dataset
  with white space cannot reach `threadCredential.bytes`:
  `cmd_server.go:151` refuses non-hex first, as matterjs-server's
  `#assertValidDatasetHex`).
- `controllerapi/cmd_commission.go`: clean apart from adpt-01; the
  discovery-timeout citations (`WebSocketControllerHandler.ts:253-267`,
  `:1313`, `:1351`, `:1404`) hold.
- `bridgeapi/api.go`: clean apart from doc-06.
- `script/run.sh`: clean (token draw and copy, keys off log and command
  line); it is not the source of D's carried `sh: invalid number '--'` at
  stop: run.sh `exec`s the daemon (`:150`), so none of its lines runs at
  stop.
- `addon/Dockerfile`, `addon/DOCS.md`, `deploy/`: clean.
- Workflows (security halves): clean apart from sup-09. Every `uses:` by
  SHA; workflow tokens read-only with per-job writes; `release.yml` and
  `addon-image.yml` refuse a tag not on `main`; `${{ }}` reaches `run:`
  only through `env:`; `dependabot-auto-merge.yml` (`pull_request_target`,
  no checkout) is backed by fetch-metadata's PR-author and first-commit
  checks (P4).

## Not settled

1. D's carried `sh: invalid number '--'` at the add-on's stop: not from
   `run.sh` (exec'd away); the base image's s6-overlay scripts were not
   read (P5 timed out). Unit D's.
2. Whether `PairDiscovered`'s passcode check and errors map onto
   `commissionError` as the registry path's do (adpt-01's fix needs a red
   test for `commission_on_network`'s refusals, `TestCommissionFailures`'
   shape); not probed.
