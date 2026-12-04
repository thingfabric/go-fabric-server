# Whole-codebase review, November 2026

Owner decision 2026-11-17 (go-fabric-ui's `notes/review/2026-11-17/`,
decisions 1–6), the last of the three repositories after go-fabric-ui
(done, `v0.12.0`) and go-ha2fabric (done, #84, 2026-11-26); the review of
the five sukramj.dev libraries comes first (decision 15). Goal: every
weakness of go-fabric-server found and eliminated, over every aspect. The
model is go-fabric's Review II (`go-fabric/notes/review/2026-11-13/`) as
go-fabric-ui adapted it and go-ha2fabric ran it: this repository is a
daemon on go-fabric with two WebSocket APIs — the controller half at `/ws`,
wire-compatible with matterjs-server, and the bridge half at `/bridge` —
and go-fabric-ui's pages behind its own listener. The cuts are the two
APIs and their codec, the listener and its token, the pages' gate, the
node registry, sealing at rest, the generator and the add-on, not a
protocol stack and not the pages.

This file is the plan. It holds no finding. Every statement about the code
carries a `file:line` read at `1b8256b` (origin/main, 2026-11-28, before
the pin lift); phase 0 re-reads them at the baseline. Every size is an
estimate and says so.

## Pins and baseline

| Pin | Value | Source |
| --- | --- | --- |
| Baseline HEAD | origin/main **`8c76dbe`** (#89, the lift of decision 7), pinned at the start of phase 0 on 2026-12-02 | `git rev-parse origin/main` after `git fetch` |
| Review branch | `review/p0`, worktree `../go-fabric-server-review` | — |
| Version | `0.11.0`, unreleased (no tag; decision 10); `internal/version`, `addon/config.yaml` and `changelog.md`'s last release all say `0.10.0`, so `make version-check` is green; the release workflow checks the tag against `internal/version` (SR-P0-doc-01) | `internal/version`, `addon/config.yaml:7` |
| go-fabric | `thingfabric.dev/go-fabric v0.29.0` (decision 7, #89 `8c76dbe`); `v0.30.0` or later lifted in phase 4 | `go.mod:7` |
| go-fabric nested | `ble/bluez`, `ble/esphome`, `wifi/wpasupplicant` `v0.27.0` | `go.mod:9-11` |
| go-fabric-ui | `v0.16.0` (contract 0.16.0) | `go.mod:8` |
| coder/websocket | `v1.8.15` | `go.mod:6` |
| matterjs-server (the `/ws` wire) | `0bd06f22` (1.5.6-alpha.0-20261031-362f4cc) | `docs/protocol.md:11` |
| matter-python-client (Home Assistant's) | `1.5.5`, Home Assistant core `2026.11.0` | `docs/compat.md:5` |
| Supervisor (add-on facts) | the commit the go-ha2fabric review read, `fe91b8db`, unless phase 0 needs a newer read | go-ha2fabric `notes/reads/read-2026-11-23-ingress-host-facts.md` |

Reviewers read go-fabric, go-fabric-ui, matterjs-server, the python client
and the Supervisor as `git archive` exports or module-cache copies of
these pins, never a sibling checkout's working tree.

## Owner decisions

`decisions.md` carries them: rows 1–6 are go-fabric-ui's decisions 1–6
(2026-11-17) restated for this repository, rows 7–15 the owner's wizard of
2026-11-28.

| Decision | Choice |
| --- | --- |
| Cut | **Adapted, five phases**: 0 basis, 1 package pass, 2 flows and adversarial, 3 architecture, tests, docs and supply chain, 4 convergence. No matter.js parity phase |
| Baseline | origin/main at the start of phase 0, after the `v0.29.0` lift (decision 7); each phase reads what landed since as delta |
| Models | **Opus for every role** (owner rule of 2026-11-24: the Fable roles — security paths, verification of high and medium, reference citations, planning — run on Opus); a script for inventories |
| Process | Per phase: inventory → reviewer per unit → one verifier in batches; **at most five agents per phase for review and verification, at most two for a fix wave**; one bundled fix pull request per phase, squash, auto-merge on green CI; open security items held back until their fix merges |
| Sessions | **One fresh session per phase**; phase 0 only after the libraries' review (decision 15) |
| Phase 1 | **One phase, four units and a verifier** (decision 9) |
| Releases | **No tag during the review** (decision 10): fixes land in the unreleased `0.11.0` |
| Trust | **Home Assistant core trusted as the `/ws` client, device data not, every other host process and the LAN untrusted** (decision 8) |
| Open issues | #75, #84, #85 **rated, not folded** (decision 11); #87 closed by the lift |
| Wire pin | matterjs-server `0bd06f22`, python client `1.5.5`, **no re-pin** (decision 12) |
| Live systems | **Fixtures only** (decision 13) |
| Standing rules | Fuzz targets standing; generated files through `internal/gen` and a `make generate` diff guard; go-fabric and go-fabric-ui boundary only (decision 14) |

## What is in this directory, and what is not

The plan (this file), the owner's decisions (`decisions.md`), the
dispositions of every finding (`phase-<N>-register.md`), the threat model
(`threat-model.md`, phase 0) and the reviewers' and fix agents' working
reports (`phase-<N>-<unit>.md`). Inventories go to
`notes/reads/read-review-p<N>-<unit>.md`.

A report that mentions a security item still open is not committed until
the pull request that fixes it; the register then says how many rows are
held back. Meanwhile held files live in `held/` of the review worktree,
untracked and listed in `.git/info/exclude` (ui decision 14). Lesson of
the earlier reviews: agent-written public reports named held threat
classes — the coordinator redacts before committing.

## The tree the phases are sized from

Measured at `1b8256b` with `git ls-files | xargs wc -l`; phase 0 measures
again at the baseline.

| Area | Files | Lines | Read by |
| --- | --- | --- | --- |
| `controllerapi` (the `/ws` half: dispatch, commands, cache, events, camera, settings, redaction) | 26 | 8 022 | phase 1 (S, C) |
| `internal/daemon` (flags, listeners, the pages' wiring, node registry, sealing, surface policies) | 10 | 2 688 | phase 1 (S, D) |
| `bridgeapi` (the `/bridge` half: declaration, commands, hooks, kit) | 9 | 2 480, of which `clusters_gen.go` 276 generated | phase 1 (B) |
| `protocol` (codec, envelope, connection, transport and token) | 5 | 1 027 | phase 1 (S, B) |
| `protocol/schema` (`lookup.go`, `model.go`; `tables_gen.go` generated) | 3 | 340 + 9 609 generated | phase 1 (D); generated files by decision 14 |
| `client` (the Go client of both halves) | 3 | 746 | phase 1 (B) |
| `internal/gen` (the generator from go-fabric's parity snapshot) | 4 | 1 077 | phase 1 (D) |
| `cmd/fabric-server`, `internal/version`, `script/coverfloor` | 3 | 217 | phase 1 (D), phase 3 |
| Go tests (`*_test.go`, 48 files) and `internal/arch` | 48 | 10 001 | phase 3 (quality); phase 1 reads the tests of the unit it reviews |
| `test/compat` (python client, `run.sh`) | — | — | phase 3 |
| `addon/` (manifest, Dockerfile, DOCS, translations), `script/run.sh`, `deploy/` (Dockerfile, systemd unit) | — | — | phase 1 (S: `run.sh`, manifest, images), phase 3 |
| `docs/`, `README.md`, `CONCEPT.md`, `changelog.md`, `addon/*.md`, `CLAUDE.md` | — | 3 100 (about, without `docs/reports/`) | phase 3 |
| `.github/workflows/` (6), `dependabot`, `Makefile`, `.golangci*`, `script/` | — | 670 (about) | phase 3 |

Facts the cut rests on, read at `1b8256b`:

- **The API listener.** `--listen` defaults to a Unix socket under
  `$XDG_RUNTIME_DIR` (`internal/daemon/run.go:169`); `--token` is
  "required on a TCP listener beyond loopback" (`:170`);
  `protocol.RequireToken` passes everything when the token is empty and
  takes the token from `Authorization: Bearer` or the `token` query
  parameter, compared in constant time (`protocol/transport.go:131-148`);
  `Listen.Loopback` (`:77`). One `http.Server` with
  `ReadHeaderTimeout` 10 s only (`internal/daemon/run.go:464`; `:467` at
  the baseline `8c76dbe`, SR-P0-cite-70).
- **The WebSocket upgrade.** `/ws` and `/bridge` accept with
  `websocket.Accept(w, r, nil)` — coder/websocket's default origin rule —
  and a 16 MiB read limit (`controllerapi/api.go:361-365`,
  `bridgeapi/api.go:213-217`); the client reads up to 64 MiB
  (`client/client.go:154`).
- **The add-on.** `host_network: true`, `ingress_port: 8099`
  (`addon/config.yaml`); `run.sh` sets `FABRIC_SERVER_LISTEN=127.0.0.1:<port>`
  without a token (Home Assistant sends none), the pages on
  `0.0.0.0:8099` with `--web-admin-source` and `--web-proxy-source`
  `172.30.32.2` (`script/run.sh`). Decision 8 makes the tokenless loopback
  a threat-model item.
- **The pages.** `--web` serves go-fabric-ui; status only unless
  `--web-admin` (the page's token mode) or `--web-admin-source`;
  `--web-allowed-hosts` and `--web-proxy-source` feed the host check
  (`internal/daemon/run.go:205-209`, `internal/daemon/web.go:40-186`); the
  pages' `http.Server` has `ReadHeaderTimeout` 10 s only
  (`internal/daemon/web.go:173`).
- **Sealing at rest.** `--seal-key-file`, `--seal-key-previous-file`
  (`internal/daemon/run.go:198-199`, `internal/daemon/sealkey.go`), opt-in,
  standalone only; `server.json` and `nodes.json` stay in clear (#85), the
  add-on has no option (#84).
- **Files written.** `server.json` (`controllerapi/settings.go:104-107`)
  and `nodes.json` (`internal/daemon/registry.go:341-344`) through a temp
  file and `os.Rename`, mode `0600`.
- **Fuzz.** Six targets — `FuzzDecodeRequest`, `FuzzParseUint64`
  (`protocol/codec_test.go:151`, `:180`), `FuzzDecodeDeclaration`,
  `FuzzDecodePatch` (`bridgeapi/fuzz_internal_test.go:14`, `:45`),
  `FuzzParsePath`, `FuzzEncodeFields`
  (`controllerapi/paths_internal_test.go:84`, `:93`); `make fuzz-smoke`
  (`Makefile:82`).
- **Coverage floors.** `script/coverfloor/floors.txt` (8 packages, 55–88).
- **Architecture guard.** `internal/arch/arch_test.go` (layers and the
  facade allowlist of `CLAUDE.md`, "Rules").
- **Carried in.** From go-fabric-ui's review (#85, closed in `v0.16.0`):
  UR-P4-api-391 (a host's `ControllerSource` errors reach only declared
  statuses; `pingNode` 409/502) and UR-P4-test-403 (an update check where
  one product fails) — phase 1 confirms the host side
  (`changelog.md`, Unreleased, *Changed*). Open issues #75, #84, #85
  (decision 11).

## Phases

| Phase | Content |
| --- | --- |
| 0 Basis | Pin the baseline (above). Mechanical evidence, each with HEAD and a summary line: `make ci`, `make race`, `make cover-check` plus an error-path coverage reading, `make fuzz-smoke`, `make vuln licenses secrets`, `make generate` with an empty diff, `GOARCH=386 make build` and `GOARCH=386 go test ./...`, `make version-check`, `make release`, the images where the machine allows (else stated as skipped), `test/compat` against the python client. Fuzzing: new standing targets for the parse sites not yet covered (decision 14). The threat model, new (`threat-model.md`): the API listener and its token (Unix socket, loopback, TCP), the tokenless loopback under `host_network` (decision 8), the WebSocket upgrade and its origin rule, the pages' gate in each mode, commissioning secrets (pairing codes, onboarding codes, the passcode), attestation trust (`--trust`, test DCL), the camera relay, untrusted device data into `/ws` events and the pages, the `/bridge` client driving a node, sealing and the files under the store (#84, #85), the add-on and container images, secrets in logs |
| 1 Package pass | Every hand-written Go package, unit by unit (table below); one workflow, one branch, one pull request (decision 9) |
| 2 Flows and adversarial | End to end: commission → subscribe → events on `/ws`; a `/bridge` declaration → node → a controller's command → hook → result; the node registry from the pages; sealing and rotation at start; reconnect, restart and shutdown. Attacker roles, exploits written as failing tests |
| 3 Architecture, tests, docs, supply chain | The package cut and `internal/arch`; test quality, `test/compat`, the floors; every behavioural claim in `docs/`, `addon/DOCS.md`, `CONCEPT.md`, `README.md`, `changelog.md`; every citation of go-fabric, go-fabric-ui, matterjs-server, the python client, Home Assistant core and the Supervisor at its pin; workflows, images, release, Dependabot, licences and notices |
| 4 Convergence | A full-cut run over the HEAD of the day, repeated until one yields no new high or medium, with the delta of what landed; the fix wave lifts go-fabric `v0.30.0` or later (decision 7) |

### Phase 1 units

Four reviewers and one verifier, all on Opus (decision 4). The security
paths are cut out of the packages they sit in, so that one reader has them
whole.

| Unit | Files | Lines (about) |
| --- | --- | --- |
| S, the security paths | `protocol/transport.go`; of `internal/daemon` `http.go`, `web.go`, `controllerui.go`, `sealkey.go`, and of `run.go` the listeners, token and flag wiring; `controllerapi/redact.go`, `settings.go`, `cmd_commission.go`, `cmd_acl.go`, `attestation.go`, `api.go` (the upgrade); `bridgeapi/api.go` (the upgrade); `script/run.sh`, `addon/config.yaml`, `addon/Dockerfile`, `deploy/` | 3 600 |
| C, the controller half | `controllerapi` (the rest: dispatch, cache, events, interact, node, server, subscribe, topology, icd, camera, values, paths, host, testnodes) | 6 000 |
| B, the bridge half and the wire | `bridgeapi` (the rest, without `clusters_gen.go`), `client`, `protocol` (`codec.go`, `envelope.go`, `conn.go`) | 3 700 |
| D, the daemon | `internal/daemon` (the rest: `run.go` beyond S, `registry.go`, `nodes.go`, `noderadio.go`, `operation.go`, `surface.go`), `internal/gen`, `protocol/schema` (`lookup.go`, `model.go`), `cmd/fabric-server`, `internal/version`; the go-fabric and go-fabric-ui boundary (decision 14); UR-P4-api-391 and -test-403 on the host side | 3 300 |
| verifier | every high and medium; a sample of the lows (about one in five per unit, at least two) | — |

### Phase 2 units

| Unit | Content |
| --- | --- |
| X1 the network | An unauthenticated client against the API listener in each mode (Unix socket, loopback without a token, TCP with a token), another process on the host under `host_network` (decision 8), a browser page against `localhost:<port>/ws` (origin), DNS rebinding and a hostile origin against the pages, the Ingress source spoofed from the LAN |
| X2 hostile peers | A Matter device's data (names, labels, attributes, events, camera offers) into `/ws` events and the pages; a hostile `/bridge` client (declarations, patches, results; lengths, encodings, rates); commissioning and attestation inputs |
| X3 life cycle and flows | Reconnect, subscriptions, the cache under load, node registry create/delete, sealing and rotation at start, the camera session's end, shutdown; goroutine and connection leaks; #75's rest (decision 11) |

### Phase 3 units

| Unit | Content |
| --- | --- |
| arch and tests | `internal/arch`, the package cut against `CLAUDE.md`; tests that assert nothing, missing negative cases, `test/compat`, floors, flakes |
| docs and supply | Every behavioural claim in the docs against the code; workflows (permissions, pins, `pull_request_target`), the images, release, Dependabot auto-merge, branch protection, licences, `THIRD-PARTY-NOTICES.md` |
| cite | Every citation (go-fabric, go-fabric-ui, matterjs-server `0bd06f22`, the python client `1.5.5`, Home Assistant core, the Supervisor); the coordinator's script lists them and checks each range exists (go-ha2fabric's lesson: a grep map misses more than half); the reader reads each that is the reason for behaviour, each doubtful one and a sample |

## Aspects

The API listener and its token · the pages' gate · commissioning secrets
and attestation trust · what a `/bridge` client or a Matter device can
make the server do · secrets in logs, responses and files · sealing at
rest · concurrency and life cycle · resource bounds · error paths (fail
open, swallowed errors) · wire compatibility with matterjs-server at its
pin · correctness against go-fabric's facades and go-fabric-ui's
`Options` · configuration and the add-on · API and architecture · tests
and guards · supply chain, images and release · docs and citations
against code.

## Method per phase

As go-ha2fabric's plan, "Method per phase": map (script, a map never a
citation) → review (findings into `phase-<N>-<unit>.md`: ID, severity,
`file:line`, claim, reference line, proposed fix; measured and inferred
apart) → verify (one verifier; highs and mediums re-read and refuted or
confirmed; a low or note verified by its fix's red regression test, plus a
sample of about one in five lows per unit) → fix (branch `review/p<N>`,
red test first, at most two implementers on disjoint paths, one standing
guard per defect class, the local guard set of `CLAUDE.md` before the pull
request, a pre-merge read of the fix wave, one pull request per phase; a
facade gap becomes a go-fabric or go-fabric-ui issue, not a workaround).
Decisions go to the owner as a wizard, the recommendation first.
Implementer briefs forbid sub-agents. Push, pull request and merge on
green CI are the session's own calls; no tag (decision 10).

Lessons carried from go-ha2fabric: split the security unit up front when
it exceeds one reader; keep the pre-merge read (it found a fix wave's
regression); a timing or ordering fix is checked against Windows' coarse
clock in CI; kill a background guard run by PID, never `pkill -f` in the
same shell; after a rebase, remap the SHAs in the register.

## Agents per phase (estimates)

| Phase | Review and verification | Cut | Fix wave |
| --- | --- | --- | --- |
| 0 | 3 | 1 mechanical evidence and fuzz targets, 1 threat model, 1 verifier; inventory by script | ≤ 2 |
| 1 | 5 | S, C, B, D, 1 verifier | ≤ 2 |
| 2 | 4 | X1, X2, X3, 1 verifier | ≤ 2 |
| 3 | 4 | arch and tests, docs and supply, cite, 1 verifier | ≤ 2 |
| 4 | 5 per run | security paths, controller half, bridge half and daemon (each with the delta), 1 verifier — split as phase 1 if the delta is large | ≤ 2 |

## Finding IDs

`SR-P<N>-<theme>-<nn>`. Themes:

| Theme | Covers |
| --- | --- |
| `auth` | the API token, the loopback rule, the pages' gate, the Ingress source |
| `web` | browser-side: origin of the WebSocket upgrade, Host check, framing as this host configures it |
| `leak` | a secret (token, passcode, pairing or onboarding codes, keys) in a log, response, file or image |
| `wire` | `/ws` against matterjs-server at its pin: shapes, error codes, events |
| `brdg` | the `/bridge` half: declarations, patches, hooks, results |
| `data` | untrusted device or client data: lengths, encodings, hostile values |
| `conc` | races, locks, goroutine and connection life cycle |
| `bound` | resource bounds: messages, lists, sessions, timeouts |
| `err` | error paths: fail open, swallowed error, wrong exit |
| `seal` | sealing at rest, key files, rotation |
| `adpt` | against go-fabric's facades and go-fabric-ui's `Options`: wrong call, a facade gap |
| `cfg` | configuration, defaults, the add-on manifest and `run.sh` |
| `gen` | the generator and the generated files |
| `api` | package cut, exported surface |
| `test` | tests and guards |
| `sup` | workflows, dependencies, images, release |
| `doc` | docs against code |
| `cite` | a citation that does not hold at its pin |

Status: open / fixed (#PR) / struck (reason) / accepted (decision number,
and where it is documented) / upstream (issue in go-fabric, go-fabric-ui
or matterjs-server).

## Done

Every finding down to note has one of the closing statuses; every defect
class found has one standing guard in `make ci` or a workflow; a
convergence run over the then-current HEAD, with go-fabric `v0.30.0` or
later, yields no new high or medium; the held-back rows are published with
the pull request that carries their fix.

**Status:** done pending the merge of the phase 4 run 2 pull request; see
[`summary.md`](summary.md).

## Open questions for the owner

None open. Decided on 2026-11-28 as decisions 7–15 (`decisions.md`).
