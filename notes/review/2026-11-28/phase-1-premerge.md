# Phase 1, pre-merge read — held

- Role: pre-merge reader of the phase-1 fix wave (brief `notes/briefs/2026-12-03-p1-premerge.md`,
  `c7b278d`), Opus, read only.
- Range `1f499e2..c7b278d` (worktree `review/p1`, tree clean). Pins: go-fabric v0.32.0, go-fabric-ui
  v0.17.0 (module cache), matterjs-server `0bd06f22` (as cited by the verifier; not re-read).
- Read: decisions 25–30, `held/phase-1-verify.md`, `held/phase-1-fix-A.md`, `held/phase-1-fix-B.md`,
  the whole `*.go` diff by package (protocol, controllerapi, bridgeapi, client, internal/daemon,
  internal/gen, protocol/schema, cmd), `docs/protocol.md`, `docs/operations.md`, `changelog.md`,
  `README.md`, `deploy/systemd`, `script/run.sh`, `addon/config.yaml`.
- Probes, all under `$HOME/.cache/server-p1/PM/` (`repo/` = `git archive HEAD`, logs in `logs/`):
  - P1 add-on start: the binary built from `repo/`, run with `script/run.sh`'s environment
    (`addon-run.sh`: token file, `/data` → `addon-data/`, `BRIDGE=true`, `BRIDGE_LISTEN=:15540`,
    `WEB=0.0.0.0:18099`, `WEB_ADMIN_SOURCE`/`WEB_PROXY_SOURCE=172.30.32.2`,
    `ENABLE_TEST_NET_DCL=false`), SIGINT after 8 s (`addon.log`): `fabricserver.start` …
    `fabricserver.bridge.ready`, `fabricserver.web.listening`, `fabricserver.listening`,
    `fabricserver.stopped`. **The add-on still starts and stops.**
  - P2 `TestProbePMShutdownDetachedCall` (controllerapi, the brief's `shutdownSite` with a handler
    that ignores ctx, as `commissionContext` detaches a commissioning; file removed after the run):
    `PROBE Shutdown(3s) returned after 3s; ctx err context deadline exceeded`.
  - Red-test reverts (each fix reverted in place in `repo/`, test run, file restored; `cmp` against
    the worktree clean afterwards) — see the last section.

## Findings

| ID | Class | `file:line` | Claim | Proposed fix |
| --- | --- | --- | --- | --- |
| SR-P1-conc-190 | should-fix | `controllerapi/conn.go:123-129`, `bridgeapi/api.go:208-212`; `controllerapi/cmd_commission.go:64`, `cmd_icd.go:239`; `internal/daemon/run.go:597-605`; `internal/daemon/teardown.go:18`; `addon/config.yaml` (no `timeout:`) | The new barrier waits for every call in flight within the daemon's one 10 s `shutdown` context. A call whose work is detached from the connection — `commission_with_code`/`commission_on_network` (`commissionContext`: `WithoutCancel`, up to `PairTimeout` 5 min), `resync_icd`'s restore (30 s) — is not ended by the socket's close, so `api.Shutdown` spends the whole 10 s (P2). Then every `/bridge` half's `Shutdown` runs on an expired context (its `Flush` of `server_shutdown` fails at once: the bridge client gets no `server_shutdown`), and the teardown (controller `Close`, node stops, 30 s budget) starts only at ≥ 10 s — when the Supervisor's default add-on stop timeout (10 s; the add-on sets none) and Docker's default `stop` timeout (10 s) SIGKILL the process. Before the wave `Shutdown` returned at once and `ctrl.Close` ended the commissioning. Reach: a stop or update of the add-on while a device is being commissioned (minutes long over BLE/Thread). | Bound the barrier's wait for calls separately and short (e.g. 2 s, or cancel detached work: derive `commissionContext` and the ICD restore from a server context `Shutdown` cancels first, so the barrier's wait is quick by construction); give each half its own shutdown context instead of one shared 10 s; set `timeout:` in `addon/config.yaml` above shutdown + teardown (e.g. 60) and state the stop timeout the image needs (`docker stop -t`, compose `stop_grace_period`) in `docs/operations.md` beside the 30 s teardown budget. Red test: P2's shape with a detached handler, `Shutdown` returns within the bound and a bridge half shut down after it still gets `server_shutdown`. |
| SR-P1-doc-191 | nit | `docs/protocol.md:557`; `changelog.md:148-150` (the code comment, `bridgeapi/commands.go:650-657`, words it right: "does not give", no "yet") | "`null` codes while a window opened with other credentials runs (the pages' fresh window, an administrator's enhanced window), whose codes go-fabric does not give **yet**": true for the pages' fresh window (go-fabric #665), not for an administrator's enhanced window — the node only ever holds that administrator's verifier, and #665 itself answers `false` for it permanently. | Split the sentence: the pages' fresh window — not yet (go-fabric #665); an administrator's enhanced window — never (its passcode is the administrator's, the node holds only the verifier). |
| SR-P1-doc-192 | nit | `docs/protocol.md:362` ("the issue of SR-P1-wire-01"), `:689` ("decision 27, SR-P1-brdg-81"), `:557` (decision 30, no reference) | The three partial rows are stated honestly, but they point to held review IDs a reader of the public docs cannot resolve, and not to the go-fabric issues that now exist and carry the removal condition: #666 (`PairOptions.SearchTimeout`), #664 (value JSON codec), #665 (open window's codes), all open. | Name the go-fabric issue in each line (`thingfabric/go-fabric#666`, `#664`, `#665`), keep the decision number, drop the SR IDs from `docs/`. |
| SR-P1-data-193 | nit | `controllerapi/settings.go:173-177` with `:253-257`; `changelog.md` Fixed "server.json: a change whose save fails leaves … in memory as the file holds them"; `cmd_server.go` `settingError` comment "after which nothing changed" | `save` fails also when the rename succeeded and only `syncDir` failed: `server.json` then holds the new value, memory keeps the old one, the command answers `UnknownError` — the opposite divergence of the one fixed, and the comment and changelog claim it cannot happen. | Treat a failed directory sync after a successful rename as stored (swap memory, log the sync failure), or have `writeFileAtomic` report the two cases apart; or narrow the claim. |
| SR-P1-data-194 | nit | `controllerapi/settings.go:246-250` | `update` builds the copy field by field; a field later added to `settingsData` (server.json) is silently dropped from memory and the file on the next mutation. | `d := s.data; d.Wifi = slices.Clone(s.data.Wifi); d.Thread = slices.Clone(s.data.Thread)`. |
| SR-P1-life-195 | nit | `internal/daemon/registry.go:253-258`, `:318-323`, `:180-190` | Two new states the registry does not track to the end: (a) a `Create` whose rollback stop fails leaves a running node that is in neither `running` nor `entries` (route gone, ports and store held), and `allocKey` can hand the same label's key — and store directory — to the next `Create`; (b) an `unreset` half whose stop also failed (node still running, go-fabric `FactoryReset` doc: "the node is not stopped and keeps its store") is not stopped by `stopAll` at the daemon's shutdown. | Keep (a) in a held set too (allocKey skips its key; a later Delete/shutdown stops it), and let `stopAll` stop `unreset` halves within the teardown context. |
| SR-P1-cfg-196 | nit | `internal/daemon/run.go:391-394` | `fabricserver.web.admin_unauthenticated` is logged whenever `--web-admin` is set, also without `--web`, where no page is served and `checkWebAdmin` (`guard.go:135-150`) demands no acceptance; the warning names `--web-admin-unauthenticated` though it may not be given. | Log it only when `c.Web != ""` (then the check guarantees the acceptance). |

No blocker. Checked and found sound (no row):

- **Host check** (`protocol/transport.go:195-220`): served as before for `[::1]`, `[::1]:5580`,
  `[::1%25lo]:5580`, `[::ffff:127.0.0.1]:1`, `::1`, `LOCALHOST`, `localhost.:5580`, `x.localhost`,
  a listed name in any case with a trailing dot; IPv6 names cannot be listed (`validHostName`), so
  the bracket branch's loopback-only rule refuses no legitimate form.
- **Start refusals vs the add-on and `deploy/`**: the add-on uses `--web-admin-source` (P1);
  `--web-admin-beyond-loopback` was never released (`git grep` at `v0.10.0`: absent); the systemd
  unit and the image set no `--web-admin`; `openRegistry` before the listener only reads
  `nodes.json`; `checkBridgeConfig` builds without the radio, which only adds GATT/Wi-Fi.
- **Atomic node count**: every write of `s.nodes`/`s.testNodes` (Start, `applyLocked` add/remove,
  import, remove) and of `bridgeapi` `devices` (declare add/remove, `drop`) is followed by
  `recountLocked`; the replace at `cache.go:430` keeps the count.
- **`declMu` RWMutex**: no read-lock path re-enters it; `follow` is `OnChangedAsync`; go-fabric's
  `Replace` does not wait for an invoke in flight (`node/aggregator.go:416-418`), so `set` under
  the read lock cannot close a cycle with a declare.
- **Barrier mechanics**: `run` cancels its calls' context before `wg.Wait`; `close` from
  `ServeHTTP` after `run` returns at once; a connection registered before `Shutdown` but not yet
  in `run` ends at its first `Read`; the bridge refusal path never needs `done`.
- **Wire**: `message_id` echo (`MarshalJSON` of the literal; client matches by `String()`), absent
  and `null` → `""`; timestamp types 1/0/2 and resolved deltas as the verifier's fact note A;
  `filter_type` outside 1–4 → no filter; `get_matter_fabrics` → `SDKStackError`; save failure →
  `UnknownError`; `pairing_codes` `window` values equal go-fabric's `WindowKind.String`.
- **Docs and changelog**: the OTA lines against go-fabric v0.32.0 (`controller.Config.OTA`,
  `Manager.QueryUpdates`, `ForceUpdate` present); the nullable interim line ("beyond a patch's
  top-level attributes") holds — `State` uses pointers for nullable attributes; the breaking
  `--web-admin` change has its upgrade note; no held security detail beyond what the fixes
  publish (the deadlock and Host-bracket lines describe the fixed behaviour only).
- **Partial rows** (decision 30, SR-P1-wire-01, brdg-81): each is stated in `docs/protocol.md` as
  open and why; only the wording/reference nits 191, 192.

## Red tests reverted

| Implementer | Row | Fix reverted (in `PM/repo`) | Test | Result |
| --- | --- | --- | --- | --- |
| A | SR-P1-conc-41 | `newConn`'s `closing` check removed (`controllerapi/api.go`) | `TestShutdownRefusesALateRegistration` | FAIL: `a connection was registered after Shutdown` (passes restored) |
| A | SR-P1-brdg-83 | `b.canon` from `json.Marshal(d)` again (`bridgeapi/declare.go`) | `TestCanonicalDeclaration` | FAIL: `not the same` ×3 |
| A | SR-P1-wire-140 | `MessageID.MarshalJSON` always quotes (`protocol/envelope.go`) | `TestMessageIDEchoedAsSent` | FAIL: `{"message_id":7,…} answered {"message_id":"7",…}` |
| B | SR-P1-err-06 | `update` mutates `s.data` in place, saves after (`controllerapi/settings.go`) | `TestSettingsUnchangedOnFailedSave`, `TestFailedSaveIsNoInvalidArgument` | both FAIL (`removeWifi: memory changed by a failed save`; credentials changed after the failed saves) |
| B | SR-P1-test-13 | `hostAllowed` back to `strings.Trim(host, "[]")` (`protocol/transport.go`) | `TestAllowHosts` | FAIL: `[fabric.lan]`, `[127.0.0.1]:5580`, `[::1`, `::1]`, `[::1.]` served 204 |
| B | SR-P1-wire-40 | the two `ResolvedTimestamp` cases removed (`controllerapi/events.go`) | `TestEventDataTimestamp` | FAIL: `delta epoch resolved: … type 2, want 1764700000120 type 1`; `delta system … want 5030 type 0` |

All six tests are real: each fails without its fix and passes with it.
