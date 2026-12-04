# Phase 4, convergence run 1 — unit D (daemon, generator, tooling)

- **Unit:** D. **Model:** Opus. **Baseline:** `fe322ae` (worktree HEAD `edb543e` = `fe322ae` + the brief only). Delta read with priority: `git diff 8c76dbe fe322ae` for the files below.
- **Files read whole (lines):** `internal/daemon/run.go` 1040, `registry.go` 492, `nodes.go` 401, `noderadio.go` 171, `operation.go` 85, `surface.go` 118, `teardown.go` 63; `internal/gen/gen.go` 539, `bridge.go` 273, `snapshot.go` 239, `main.go` 47, `gen_test.go` 46; `internal/arch/arch_test.go` 442, `tests_test.go` 235; `protocol/schema/lookup.go` 166, `model.go` 165; `cmd/fabric-server/main.go` 46; `internal/version/version.go` 43; `script/citecheck/main.go` 963 (+ `main_test.go:230-263`); `script/coverfloor/main.go` 260, `floors.txt` 15; `script/check-action-pins.sh` 33, `check-protection.sh` 62, `licenses.sh` 106, `extract-release-notes.sh` 37, `extract-compat-fixtures.py` 56, `run.sh` 150 (for the carried item); `.github/workflows/` ci 265, release 137, addon-image 145, nightly 63, codeql 48, dependabot-auto-merge 29; `Makefile` 204; `addon/Dockerfile` 80.
- **Tests read:** `teardown_test.go`, `shutdown_internal_test.go`, `registry_life_internal_test.go` whole; `nodes_test.go:40-210`; `protocol/schema/secret_test.go:255-282`; the rest of `internal/daemon/*_test.go` by test name and target.
- **Pinned sources:** go-fabric `v0.33.0`, go-fabric-ui `v0.17.0`, ble/bluez `v0.30.0` from the module cache; matterjs-server `0bd06f22` via `git show`.

## Probes (all in a scratch directory, worktree untouched; overlays via `go test -overlay`)

| # | Command | Result line |
| --- | --- | --- |
| P1 | `go test -count=1 ./internal/daemon/ ./internal/gen/ ./internal/arch/ ./protocol/schema/ ./script/...` | all six `ok`, `exit 0` |
| P2 | overlay `zz_probe_test.go` in `protocol/schema`: case-folded name and id collisions of clusters, device types, globals; name/property ambiguity of attributes and request commands | none; `clusters 135 dts 91 globals [{65532 FeatureMap} {65533 ClusterRevision}]` |
| P3 | `go run ./script/citecheck` | `566 citations read, every one of a pinned source in the table (458 ranges)`; no `go-fabric@v0.33.0` row in the table |
| P4 | overlay in `script/citecheck`: `resolve` with `newPinned().files` on an unversioned go-fabric citation of a v0.33.0-only file | `cluster/spec/specjson/specjson.go is no file of a pinned source the table or the pins know` (with `at v0.33.0`: resolves) |
| P5 | `check-protection.sh` copied with a `ci.yml` plus a job `newguard:` without `name:`, a stub `gh` returning today's 9 required checks | `protection-check: every ci.yml job is a required check of main (9 jobs)`, exit 0 |
| P6 | `docker run --rm --entrypoint /bin/sh go-fabric-server-addon:v0.10.0-27-g4b9515c` (base 2026.11.1, s6-overlay 3.2.3.2, BusyBox 1.37.0): `sleep 100 & kill -s TERM -- "$p"` | `sh: invalid number '--'`, `rc=1`, then `gone` |
| P7 | same image: `stage0:73-79`, `etc/s6-linux-init/skel/CMDSIG` | `S6_CMD_RECEIVE_SIGNALS` copies `CMDSIG` over `SIGTERM` (and QUIT INT USR1 USR2 PWR WINCH); `CMDSIG` runs `kill -s "${0##*/SIG}" -- "$pid"` under `/bin/sh -> /bin/busybox` |
| P8 | overlay in `internal/daemon`: an erase whose `resetNode` takes 3 s, then `h.stop` under a 200 ms teardown budget | `h.stop under a 200ms teardown budget took 3.01s` |
| P9 | `golangci-lint run --enable-only staticcheck ./internal/... ./cmd/... ./protocol/schema/... ./script/...` | `0 issues.` (no deprecated go-fabric identifier, SA1019) |
| P10 | `go test -count=1 thingfabric.dev/go-fabric-ui/...` from this module (MVS: go-fabric-ui v0.17.0 on go-fabric v0.33.0; its go.mod says v0.32.0) | 4 packages `ok`, `exit 0` |
| P11 | `python3 -I` over `protocol/schema/{schema,declaration.schema}.json`, every `"x-secret"` | `schema.json` 5 (incl. `$defs/cluster.257/properties/132`); `declaration.schema.json` 4, all struct fields; `patch.DoorLock.aliroGroupResolvingKey` without it |

## Findings

| ID | Sev. | `file:line` at `fe322ae` | Claim |
| --- | --- | --- | --- |
| SR-P4-conc-110 | low | `internal/daemon/nodes.go:170-174`, `:277`; `registry.go:188-190`, `:325`; `docs/operations.md:506-514` | The teardown budget does not bound a stop that waits for an erase or a registry Delete in flight: each holds its lock under its own 30 s context, not tied to the shutdown |
| SR-P4-err-111 | low | `internal/daemon/run.go:599-602` | A `Serve` error returns from `Run` without `shutdownHalves`: no `server_shutdown`, and the controller closes under a half that was never shut down |
| SR-P4-test-112 | low | `script/check-protection.sh:23-37` (row SR-P3-sup-41) | A `ci.yml` job without `name:` is never compared with the required checks: the guard passes with such a job unrequired |
| SR-P4-gen-113 | low | `internal/gen/bridge.go:185-190`; `docs/protocol.md:329-331` | The declaration schema never marks an attribute `x-secret` (DoorLock `aliroGroupResolvingKey`); the docs say it does |
| SR-P4-cite-114 | note | `script/citecheck/main.go:683` | `latest` still names go-fabric `v0.32.0` after the lift: `-update` does not recognise an unversioned citation of a v0.33.0-only file and reports the wrong cause |
| SR-P4-doc-115 | note | `docs/operations.md:815-817` | A replacement node that finds the GATT service taken is logged as `commissioning.ble.start`, not `matter.ble.serve` (contradicts `noderadio.go:106-108`) |
| SR-P4-cfg-116 | note | carried; `addon/Dockerfile:57` (`S6_CMD_RECEIVE_SIGNALS=1`) | Settled: `sh: invalid number '--'` at stop is s6-overlay 3.2.3.2's `CMDSIG` under BusyBox ash's `kill`; harmless (the signal is delivered); not `run.sh` |
| SR-P4-test-117 | note | `script/coverfloor/main.go:129`, `:138-145`; `floors.txt` | A package without a floor passes the ratchet (`cmd/fabric-server` has none); a new package is unguarded until someone adds a line |

## Details

### SR-P4-conc-110 — low

- **Claim.** `bridgeHalf.stop` takes `h.mu` before it looks at its context (`nodes.go:170-174`); an erase holds `h.mu` for its whole run, under `context.WithTimeout(context.WithoutCancel(ctx), eraseTimeout)` (`:277`, 30 s), started by a page request and not cancelled by the daemon's stop. Likewise `Registry.Delete` holds `r.mu` under its own 30 s (`registry.go:325`), and `stopAll` takes `r.mu` first (`:188-190`). The pages' server stays up during `shutdownHalves` and the API's shutdown (its stop is deferred last, `run.go:581-587`, and gives in-flight requests only 5 s, `web.go:231-236`), so an admin's erase or Delete that started before or during the stop keeps running when the teardown's `def.stop`/`reg.stopAll` reach the lock. The budget's expiry is then logged with "the daemon exits without waiting for it" (`teardown.go:45`, `docs/operations.md:506-508`) while the daemon still waits; the "up to about 40 s" (`operations.md:514`) leaves out the web server's 5 s and this wait (up to 30 s more), past the add-on's `timeout: 60` in the worst case.
- **Measured.** P8: `h.stop under a 200ms teardown budget took 3.01s` with a 3 s reset in flight.
- **Inferred.** With a real `FactoryReset` that honours its context the wait is bounded by `eraseTimeout`; the closes without a context (`closeCentral`, `radio.close`, `topo.Close`, `pageHooks.Close`, `db.Close`) are not bounded by the budget either (bluez's closes bound themselves internally, `peripheral_linux.go:305`).
- **Fix.** Tie the erase's and Delete's contexts to the daemon's lifetime as well (`context.AfterFunc(l.ctx, cancel)` beside the 30 s), so the stop cancels them; correct the log reason and `operations.md:506-514` (the 5 s of the pages; "stops that take the budget's context"). Red test: P8's shape in `internal/daemon` — `h.stop` under a 200 ms budget with a hanging reset in flight returns within about the budget once the daemon context is cancelled.

### SR-P4-err-111 — low

- **Claim.** `run.go:599-602`: when `srv.Serve(ln)` returns an error other than `http.ErrServerClosed`, `Run` returns at once. `shutdownHalves` (`:612`) and `srv.Shutdown` are skipped: the halves' clients get no `server_shutdown`, the controller half's barrier (SR-P1-conc-41, -conc-190: detached work cancelled before the controller goes) never runs, and the deferred `ctrl.Close`, node stops and `db.Close` run under live connections and calls.
- **Measured.** None (no fault-injection seam for the listener inside `Run`).
- **Inferred.** Rare (a non-temporary `Accept` error); the process exits 1 afterwards, so the damage is a stop without the ordered shutdown, logged with `teardown.done`.
- **Fix.** On a `Serve` error fall through to the shutdown sequence and return the error after it (`serveErr` kept, `shutdownHalves`, `srv.Shutdown`, then `return serveErr`). Red test: a `newHTTPServer`/listener seam whose `Serve` fails, with a client connected to `/bridge`, expects `server_shutdown`.

### SR-P4-test-112 — low (the SR-P3-sup-41 guard does not cover every job)

- **Claim.** The awk in `check-protection.sh:23-37` prints a job only from its `name:` (`flush` returns on `name == ""`, `:31`). A job without `name:` reports its check under its job id on GitHub, but the guard never looks it up, so it can be missing from the required checks while the nightly guard is green. Today every `ci.yml` job has a `name:`; the next one added without it escapes.
- **Measured.** P5: a `newguard:` job without `name:` → `every ci.yml job is a required check of main (9 jobs)`, exit 0.
- **Fix.** Fall back to the job id when no `name:` follows (`/^  [A-Za-z0-9_-]+:/ { flush(); id = …; name = "" }`, `flush` prints `name != "" ? name : id`); or refuse a job without `name:`. Red: P5's fixture as a case of a small shell test.

### SR-P4-gen-113 — low

- **Claim.** `declarationSchema` builds each attribute's property (`internal/gen/bridge.go:185-190`) with title and nullability but never calls `secret(s, a.Effective.Secret)`, which `jsonSchema` does (`gen.go:389`). Struct fields get the mark through the shared `datatypeSchema` (`gen.go:524`), attributes do not. `docs/protocol.md:329-331`: "a property whose value the snapshot marks secret … carries `"x-secret": true`, also in `GET /schema/declaration`". A host or log filter that redacts by `x-secret` shows DoorLock's `aliroGroupResolvingKey` in a patch.
- **Measured.** P11: `patch.DoorLock.aliroGroupResolvingKey` = `{"anyOf":[{"contentEncoding":"base64","type":"string"},{"type":"null"}],"title":"AliroGroupResolvingKey"}`; `schema.json` marks `cluster.257/properties/132`. `TestSecretInJSONSchema` (`protocol/schema/secret_test.go:262-282`) checks `schema.json` only.
- **Fix.** `secret(s, a.Effective.Secret)` after the nullable wrap in `bridge.go`, `make generate`. Red: extend `TestSecretInJSONSchema` to `DeclarationSchema()`'s `patch.DoorLock` property `aliroGroupResolvingKey`.

### SR-P4-cite-114 — note

- **Claim.** `script/citecheck/main.go:683` `latest = {"go-fabric": "v0.32.0", …}` ("the go.mod pins") was not lifted with #104. `-update` resolves a citation without a version against that pin's files; a file new in v0.33.0 is then "no file of a pinned source" instead of "cites go-fabric without a version". The check mode (`indexLister`) is not affected; no citation at v0.33.0 exists yet (P3).
- **Measured.** P4.
- **Fix.** Read go-fabric's and go-fabric-ui's pins from `go list -m` (as `goFabricDir` in `internal/gen`) instead of a constant; or bump it and add it to the lift checklist. Red: P4 as a `TestResolve` case.

### SR-P4-doc-115 — note (outside the delta)

- **Claim.** `docs/operations.md:815-817`: "Should a replacement still find the service taken, it stays off the radio and go-fabric reports it only as a warning in the log (`matter.ble.serve`)". At the pins the taken service is refused by `RegisterService` (`ble/bluez@v0.30.0 peripheral_linux.go:1114-1115`, `ErrServing`), which `StartBLE` returns (`go-fabric@v0.33.0 bridge/ble.go:257`) and the node logs as `commissioning.ble.start` (`node/commissioning.go:399-400`); `matter.ble.serve` (`bridge/ble.go:283-285`) is a failing `Serve`. `noderadio.go:106-108` already names `commissioning.ble.start`.
- **Measured.** Read at the pins (above).
- **Fix.** `operations.md:817` → `commissioning.ble.start`, with the citation at v0.33.0 (`citecheck -update`).

### SR-P4-cfg-116 — note (carried: `sh: invalid number '--'` at stop)

- **Claim (settled).** With `S6_CMD_RECEIVE_SIGNALS=1` (`addon/Dockerfile:57`), s6-overlay 3.2.3.2's `stage0:73-79` installs `etc/s6-linux-init/skel/CMDSIG` as the SIGTERM (and QUIT, INT, USR1, USR2, PWR, WINCH) handler of s6-svscan. `CMDSIG` runs `kill -s "${0##*/SIG}" -- "$pid"` under `/bin/sh`, which in the Home Assistant base is BusyBox 1.37.0 ash; its `kill` builtin does not take `--`, prints `sh: invalid number '--'` and exits 1, but signals the remaining pid. The line is printed once per `docker stop`; `run.sh` has no part in it (it `exec`s the daemon, `script/run.sh:150`).
- **Measured.** P6 (`sh: invalid number '--'`, `rc=1`, process `gone`), P7. CI's stop step on #102/#103 shows the daemon's `teardown.done` ~1 s after TERM, consistent with delivery.
- **Fix.** None in code. A line in `docs/addon.md` (the stop) that the message is s6-overlay's and harmless; an upstream note to s6-overlay (`CMDSIG` assumes a `kill` that accepts `--`). Not for S.

### SR-P4-test-117 — note

- **Claim.** `coverfloor` judges a package only when `floors.txt` has a line for it (`main.go:138-145`; "A package without a floor is reported only", `:129`). `cmd/fabric-server` has no floor; a package added later passes `make cover-check` at any coverage until someone adds a line, unlike `internal/arch`'s layer rule, which fails a package without an entry.
- **Measured.** None beyond the code and `floors.txt` (no `cmd/fabric-server` line).
- **Inferred.** `cmd/fabric-server` is 46 lines of `main`; the gap matters for the next package.
- **Fix.** Fail on a package with statements and no floor, with an explicit `<pkg> none <reason>` line for an exemption (`cmd/fabric-server none main only`). Red: a `check` case with an unfloored package.

## Clean

- `internal/daemon/registry.go`: lock order (`r.mu` → `h.mu`; erase `h.mu` → `l.mu`, never `r.mu`) free of inversion; Create's rollback, `stranded`, `unreset` hold as SR-P1-err-112 / -life-195 fixed them.
- `internal/daemon/nodes.go`: apart from conc-110, erase/end/routes consistent; expvar re-registration on erase is go-fabric's reuse (`node/metrics/expvar/expvar.go:68`).
- `internal/daemon/noderadio.go`, `operation.go` (one `LevelVar` shared with the ring, `logring.go:146-150`), `surface.go`: clean.
- `internal/daemon/run.go` beyond err-111: flag/env handling for my part, the lift's `trustStore` → `controller.Trust` (`controller/open.go:88-115` at v0.33.0: a malformed snapshot is an error with a partial store, refused here), defer order (web → registry → default node → radio → camera/topology/pages → controller → central → db) clean.
- `cmd/fabric-server/main.go`, `internal/version/version.go`: clean.
- `internal/gen` apart from gen-113: deterministic output, `TestCommittedOutputIsCurrent` covers all four files (the CI step's `git diff -- protocol/schema` is narrower but redundant with it).
- `protocol/schema/lookup.go`, `model.go`: clean (P2; matterjs-server `WebSocketControllerHandler.ts:1781` at `0bd06f22` is `camelize(commandName)`).
- `internal/arch`: every facade entry has an importer and exists at its pin (nested modules at v0.30.0); decision 48's exception names go-fabric#674; guards self-tested.
- `script/citecheck` apart from cite-114, `script/licenses.sh`, `check-action-pins.sh`, `extract-release-notes.sh`, `extract-compat-fixtures.py`: clean.
- Workflows and `Makefile` as build/test logic: clean (every shell script under `SHELL_SCRIPTS`; fuzz list guarded).
- go-fabric / go-fabric-ui boundary after the lift: no SA1019 (P9); go-fabric-ui v0.17.0's own tests pass on go-fabric v0.33.0 (P10).

## Not settled

- conc-110: whether go-fabric's `FactoryReset` with unreachable controllers uses its full 30 s (the realistic worst case for the add-on's 60 s) — not measured with a real node.
- err-111: the effect of a `ctrl.Close` under a live controller half was not probed (no seam).
- SR-P3-conc-144 is unit C's; not read here.
