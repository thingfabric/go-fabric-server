# Phase 0, unit E: mechanical evidence and fuzz targets

Brief `notes/briefs/2026-12-02-p0-evidence.md`. Worktree
`go-fabric-server-review`, branch `review/p0`. Every gate ran on this
machine (5 cores, Go 1.27.4, Docker, Python 3.14), one at a time, logs
kept outside the tree; a gate's row names the HEAD it ran on. The code
under review is the baseline `8c76dbe`: `69a02c2` adds notes only
(`4e63d73` the plan, `69a02c2` the briefs) and `git diff --stat
8c76dbe 69a02c2` touches nothing under a Go package, `addon/`, `deploy/`,
`script/` or the `Makefile`.

## Baseline facts

| Fact | Value |
| --- | --- |
| `git rev-parse origin/main` (after `git fetch`, 2026-12-02) | `8c76dbe0506509cb6de864b53c61ead5882c1895` |
| go-fabric / go-fabric-ui / coder/websocket | `v0.29.0` / `v0.16.0` / `v1.8.15` (`go.mod:6-8`); nested modules `v0.27.0` (`go.mod:9-11`) |
| Version | `internal/version/version.go:15` and `addon/config.yaml:7` say `0.10.0`; `changelog.md` has `## [0.10.0]` and an Unreleased section |

### The plan's size table, re-measured at `8c76dbe`

`git ls-tree -r 8c76dbe` per area, `wc -l` per file. Changed against
the plan's `1b8256b` measurement only where marked.

| Area | Files | Lines | Plan (`1b8256b`) |
| --- | --- | --- | --- |
| `controllerapi` (without tests) | 26 | 8 022 | same |
| `internal/daemon` (without tests) | 10 | **2 708** | 2 688 (+20: `retiredExtensions`, `run.go:296-298`, `surface.go`) |
| `bridgeapi` (without tests) | 9 | 2 480, of which `clusters_gen.go` 276 | same |
| `protocol` (without tests) | 5 | 1 027 | same |
| `protocol/schema` hand-written / `tables_gen.go` | 2 / 1 | 340 / 9 609 | same |
| `client` | 3 | 746 | same |
| `internal/gen` | 4 | 1 077 | same |
| `cmd/fabric-server`, `internal/version`, `script/coverfloor` | 3 | 217 | same |
| Go tests (`*_test.go`) | 48 | **10 038** | 10 001 (+37: `bridgeapi/surface_test.go`, `internal/daemon/surface_test.go`) |
| `internal/arch/arch_test.go` | 1 | 289 | (inside the tests row) |
| docs (`docs/*.md` top level, `README.md`, `CONCEPT.md`, `changelog.md`, `addon/*.md`, `CLAUDE.md`) | 13 | 3 647 | "3 100 (about)" — an estimate; measured now |
| `.github/`, `Makefile`, `.golangci*`, `script/` (every file) | 16 | 1 162 | "670 (about)" — the plan's estimate left `script/` out in part |

### "Facts the cut rests on", re-read at `8c76dbe`

Each range printed with `git show 8c76dbe:<file> | sed -n <range>p`.
All hold at their lines except one:

| Plan citation | At `8c76dbe` |
| --- | --- |
| `internal/daemon/run.go:464` (the API `http.Server`, `ReadHeaderTimeout` 10 s) | **moved to `run.go:467`** (three lines inserted at `run.go:296-298` by #89, the retired-extension warning) |
| `run.go:169`, `:170`, `:198-199`, `:205-209` | hold (before the insertion) |
| `protocol/transport.go:77`, `:131-148` | hold |
| `controllerapi/api.go:361-365`, `bridgeapi/api.go:213-217`, `client/client.go:154` | hold |
| `internal/daemon/web.go:40-186`, `:173` | hold |
| `controllerapi/settings.go:104-107`, `internal/daemon/registry.go:341-344` | hold |
| fuzz targets `protocol/codec_test.go:151`, `:180`; `bridgeapi/fuzz_internal_test.go:14`, `:45`; `controllerapi/paths_internal_test.go:84`, `:93`; `Makefile:82` | hold |
| `addon/config.yaml:7`, `go.mod:6-11`, `docs/protocol.md:11`, `docs/compat.md:5` | hold |
| `script/coverfloor/floors.txt` (8 packages, 55–88) | holds |

## Evidence

Exit codes as the shell saw them. Environment:
`PATH=$HOME/go/bin:$PATH GOTMPDIR=$HOME/.cache/gotmp-server`, tools at
the Makefile's pins (gitleaks through `go run …@v8.30.1`, as the
Makefile does).

| Gate | HEAD | Command | Exit | Summary |
| --- | --- | --- | --- | --- |
| ci | `69a02c2` | `make ci` | 0 | build, vet, 7 test packages ok, gofumpt clean, golangci-lint 0 issues, `go mod tidy -diff` and `verify` clean (116 s) |
| race | `69a02c2` | `make race` | 0 | 7 packages ok under `-race` (128 s) |
| cover-check | `69a02c2` | `make cover-check` | 0 | every package above its floor; floors trail by 1.6–22 points (SR-P0-test-02): bridgeapi 88.4/84, client 83.7/78, controllerapi 83.6/82, internal/daemon 86.0/74, internal/gen 91.5/88, internal/version 70.0/60, protocol 95.5/86, protocol/schema 77.0/55 |
| fuzz-smoke (baseline, 6 targets) | `69a02c2` | `make fuzz-smoke` | 0 | six targets × 10 000 execs, no crasher (137 s) |
| vuln | `69a02c2` | `make vuln` | 0 | govulncheck v1.10.0: no vulnerabilities found |
| licenses | `69a02c2` | `make licenses` | 0 | go-licenses v1.6.0: nothing forbidden, restricted or reciprocal (warnings only: assembly in `x/crypto`) |
| secrets | `69a02c2` | `make secrets` | 0 | gitleaks v8.30.1 through `go run`: 94 commits, ~4.4 MB, no leaks |
| generate | `69a02c2` | `make generate && git status --porcelain` | 0 | the generator rewrote nothing: porcelain empty |
| build 386 | `69a02c2` | `GOARCH=386 make build` | 0 | builds (281 s, cold cache for 386) |
| test 386 | `69a02c2` | `GOARCH=386 go test -count=1 ./...` | **1** | `controllerapi` tests do not compile on 32 bit (SR-P0-test-01); the other 6 packages ok. With the two literals typed `uint32` in a scratch edit (reverted, not committed) `controllerapi` passes on 386 (28 s) |
| version-check | `69a02c2` | `make version-check` | 0 | "version 0.10.0: internal/version, addon/config.yaml and changelog.md agree" — **not** the 0.10.0/0.11.0 mismatch the plan expected (SR-P0-doc-01) |
| release | `69a02c2` | `make release` | 0 | three archives `go-fabric-server-0.10.0-linux-{amd64,arm64,armv7}.tar.gz`, `SHA256SUMS`, `RELEASE_NOTES.md`; `dist/` is ignored (`.gitignore:33`) and was removed after |
| docker | `69a02c2` | `make docker` | 0 | `deploy/Dockerfile` image built (198 s) |
| addon-image | `69a02c2` | `make addon-image` | 0 | built on `ghcr.io/home-assistant/amd64-base:latest`; BuildKit warns `InvalidDefaultArgInFrom` (`addon/Dockerfile:33-34`, SR-P0-sup-02) |
| compat-python | `69a02c2` | `PYTHON=$HOME/.cache/venv-server-compat/bin/python make compat-python` | 0 | matter-python-client 1.5.5 (venv from `test/compat/requirements.txt`, hashes required): 9 passed, 1 skipped (the bridge test) |
| compat-python, bridge | `69a02c2` | `COMPAT_BRIDGE=1 PYTHON=… make compat-python` | 0 | 10 passed (go-fabric v0.29.0's reference bridge commissioned) |
| fuzz-smoke (14 targets) | `1764283` (run on its tree before the commit) | `make fuzz-smoke` | 0 | fourteen targets × 10 000 execs, no crasher (177 s) |
| ci (with the targets) | `1764283` (as above) | `make ci` | 0 | 7 test packages ok, golangci-lint 0 issues, gofumpt clean (107 s) |

### Error paths the coverage leaves uncovered

From the `make cover-check` profile (blocks merged over every test
binary; a block counts as covered if any binary ran it), the uncovered
blocks whose first line is an error branch: 313 in the four packages
(`controllerapi` 212, `internal/daemon` 50, `bridgeapi` 46, `protocol` 5;
most are `return nil, perr` after an argument check in the camera and
interact commands). The notable ones:

- **Writes at rest:** `controllerapi/settings.go:101`, `:105` (the temp
  write and the rename of `server.json` failing) and
  `internal/daemon/registry.go:337`, `:342`, `:345` (the same for
  `nodes.json`); the load errors `settings.go:75`, `:78`,
  `registry.go:103` (the new fuzz targets reach `:78` now).
- **Sealing:** `internal/daemon/sealkey.go:75`, `:90` (a bad key file
  for either flag), `:110`, `:124`, `:184`, `:203` (rotation with the
  scrub owed), `:210` (rotation failing hard), `:228`; and
  `internal/daemon/run.go:338-339` (`resealController` failing at start).
- **Listeners and serving:** `internal/daemon/run.go:465`, `:474-475`
  (the API listener's `Serve` failing), `internal/daemon/web.go:84`,
  `:171`, `:176` (the pages' listener), `protocol/transport.go:109`
  (`Listen.Open`).
- **Encoding a reply:** `controllerapi/conn.go:96`,
  `controllerapi/dispatch.go:230`, `bridgeapi/conn.go:78`, `:187`,
  `:207`, `protocol/codec.go:24`, `:34` (the `MustEncode` panic).
- **Commissioning and ACL:** `controllerapi/cmd_commission.go:91` (a
  stored Thread dataset that is not hex, SR-P0-err-01), `:154` (no peer
  address after commissioning), `:201` (`ip_address` that does not
  parse), `:215`, `:230`, `:235` (`commissionError`), `:409`, `:444`
  (discovery failing or cancelled); `controllerapi/cmd_acl.go:42-55`,
  `:235-267` (the snapshot lacking the ACL attribute, the DCL ledger's
  vendors failing).
- **The `/bridge` hooks:** `bridgeapi/hooks.go:105`, `:122`, `:182` (a
  hook's write or command answered with an error status).
- **Start-up guards:** `controllerapi/api.go:242-254`,
  `bridgeapi/api.go:131-134` (Start without a backend, twice).
## Fuzz map

Every parse site that takes untrusted bytes or strings (decision 8: Home
Assistant core is trusted as the `/ws` client, device data, `/bridge`
clients, the LAN and every other host process are not; the operator's
files are fuzzed because a hand-edited or damaged file must stop the start
cleanly). `internal/gen` reads go-fabric's snapshot and is not untrusted.
Lines at `8c76dbe`.

| Site | `file:line` | Target | New / existing |
| --- | --- | --- | --- |
| `/ws` and `/bridge` frame decoder (envelope, `message_id`, `command`, args object) | `protocol/codec.go:45-90` (`DecodeRequest`), used by `controllerapi/dispatch.go` and `bridgeapi/conn.go:144` | `FuzzDecodeRequest` | existing |
| args decoder of every command (`DecodeArgs`, type errors) | `protocol/codec.go:102-125` | `FuzzDecodeRequest` (decodes `node_id` through it) | existing |
| numeric ids as JSON number or string | `protocol/codec.go:128-150` (`Uint64`, `ParseUint64`) | `FuzzParseUint64` | existing |
| token from `Authorization: Bearer` or `?token=` | `protocol/transport.go:131-148` (`RequireToken`) | `FuzzRequireToken` | **new** |
| `--listen` and the loopback rule that waives the token | `protocol/transport.go:58-91`, `:120-125` (`ParseListen`, `Loopback`, `CheckListen`) | `FuzzParseListen` | **new** |
| attribute and event paths (`1/6/0`, wildcards) | `controllerapi/paths.go:34-81` (`parsePath`) | `FuzzParsePath` | existing |
| command payloads and attribute values into TLV | `controllerapi/values.go:200-262` (`encodeCommand`, `encodeAttribute`) | `FuzzEncodeFields` | existing |
| the Debug argument log's redaction of secret fields | `controllerapi/redact.go:49-100`, `:189-215` (`loggedArgs`, `judgeValue`) | `FuzzLoggedArgs` | **new** |
| camera relay arguments (strict object decoder, numbers, strings, ICE servers and candidates, hints) | `controllerapi/camera_wire.go:489-700`, `controllerapi/cmd_camera.go:72-110`, `:329-527` | `FuzzCameraArgs` | **new** |
| `import_test_node` dumps and the topology image built from their attributes | `controllerapi/testnodes.go:57-133`, `:162-190`; `controllerapi/cmd_topology.go:257-390` | `FuzzImportTestNode` | **new** |
| `server.json` loader (fabric label cut, Wi-Fi and Thread credentials) | `controllerapi/settings.go:64-91` | `FuzzOpenSettings` | **new** |
| `nodes.json` loader (keys, labels, discriminators, ports) | `internal/daemon/registry.go:93-146` | `FuzzOpenRegistry` | **new** |
| seal-key files (`--seal-key-file`, `--seal-key-previous-file`) | `internal/daemon/sealkey.go:97-117` (`readSealKey`) | `FuzzReadSealKey` | **new** |
| `/bridge` declaration | `bridgeapi/declare.go:66-245` | `FuzzDecodeDeclaration` | existing |
| `/bridge` `set` patches | `bridgeapi/kit.go:204-256` (`decodePatch`) | `FuzzDecodePatch` | existing |

No target, with the reason:

| Site | `file:line` | Why none |
| --- | --- | --- |
| `/bridge` `result` and a host's command response | `bridgeapi/commands.go:572-611`, `bridgeapi/kit.go:347-357` (`decodeResponse`) | `encoding/json` with `DisallowUnknownFields` into go-fabric's generated response types, nothing of ours between; the args reach it through `DecodeRequest` (fuzzed). Phase 2 X2 drives it with a hostile client end to end |
| `/bridge/{key}` path value | `internal/daemon/http.go:67` | `net/http`'s mux parses it; the handler only looks the key up in a map |
| Thread dataset hex and discovery timeout | `controllerapi/cmd_commission.go:34`, `:91`; `controllerapi/host.go:145` | `hex.DecodeString` and one float; no logic of ours to break (the swallowed error at `:91` is SR-P0-err-01) |
| `read_attribute`/`device_command`/batch args beyond the payload | `controllerapi/cmd_interact.go:55-70`, `:274-285`, `:487-540`, `:573-600` | args of the trusted `/ws` client through `DecodeArgs` (fuzzed) and `strconv`; covered for shape by `FuzzDecodeRequest` and `FuzzParsePath` |
| device data rendered into `/ws` events and node dumps | `controllerapi/values.go:85-100` (`renderJSON` → go-fabric `client.DecodeJSON`) | the TLV decoder is go-fabric's (decision 14: boundary only; go-fabric fuzzes its TLV); our `reshape` of the untyped fallback runs on its output, which is valid JSON by construction |
| the Go client's decoders | `client/client.go:117-273`, `client/bridge.go:58` | they read this server, the trusted side for a client of it |
| `--node-radio` adapter, `--web-*` lists, other flags | `internal/daemon/noderadio.go:54`, `internal/daemon/run.go` | the operator's command line, parsed once at start by `strconv`/`strings` |

### The new targets' runs

Each new target 60 s alone (`go test -run '^$' -fuzz '^<T>$' -fuzztime
60s`, 5 workers), then `make fuzz-smoke` with all fourteen. No crasher,
so no seed under `testdata/fuzz/`. The four targets that write a file
or build a server were rewritten after the first run to reuse one
directory or one server per worker, and run again for 35 s; the second
column is the run that counts.

| Target | Execs (60 s, first form) | Execs (35 s, final form) | Result |
| --- | --- | --- | --- |
| `FuzzRequireToken` | 1 004 889 | — | pass |
| `FuzzParseListen` | 806 929 | — | pass |
| `FuzzLoggedArgs` | 168 223 | — | pass |
| `FuzzCameraArgs` | 94 081 | — | pass |
| `FuzzImportTestNode` | 1 479 (a `New` per input) | 29 501 | pass |
| `FuzzOpenSettings` | 71 174 | 39 316 | pass |
| `FuzzReadSealKey` | 8 024 | 3 274 | pass |
| `FuzzOpenRegistry` | 71 956 | 23 968 | pass |

The file-writing targets spend most of their time minimising new inputs
(each step writes the file again), so their exec counts stay low; that
is the cost of fuzzing the real loader through the file system, which
is the point.

What each new target asserts beyond "no panic":
`FuzzRequireToken` — with a token, a request passes if and only if it
carries exactly the token (Bearer header, or the query parameter when no
Bearer header is sent), else 401; an empty token passes all.
`FuzzParseListen` — a parsed listener prints back to itself, and one
`CheckListen` lets start without a token is a Unix socket or a TCP
address on `localhost` or a loopback IP. `FuzzLoggedArgs` — the
`device_command` argument log never shows a value the encoder sends in
a field the model marks secret (oracle: the handler's own decode,
`encodeCommand`, rendered back by name through go-fabric's
`client.DecodeJSON`). `FuzzCameraArgs` — every number the camera
argument readers accept is integral and within its bound.
`FuzzImportTestNode` — every imported node's id is in the test range and
the topology images build. `FuzzOpenSettings` — an opened store has a
fabric label, not empty, within `commissioner.MaxLabelLength`, and
reopening reads the same. `FuzzReadSealKey` — an accepted key is 32
bytes and what the trimmed hex says. `FuzzOpenRegistry` — an opened
registry satisfies its own `check` entry by entry and publishes every
entry to the pages.

## Findings

Lines at `8c76dbe`. *Measured* is what a gate or a run showed;
*inferred* is read from the code without a run.

| ID | Severity | `file:line` | Claim | Measured / inferred | Proposed fix |
| --- | --- | --- | --- | --- | --- |
| SR-P0-test-01 | low | `controllerapi/redact_internal_test.go:127`, `controllerapi/commands_test.go:212` | The untyped constants `0xFFF1FC00` and `0xFFF1FC01` in a `map[string]any` default to `int` and overflow on 32 bit, so `controllerapi`'s tests do not compile for `GOARCH=386` (nor for the shipped `linux/arm/v7`) | Measured: `GOARCH=386 go test ./...` exit 1, "cannot use 0xFFF1FC00 (untyped int constant 4294048768) as int value in map literal (overflows)"; with both typed `uint32` the package passes on 386 | Type both literals `uint32(…)`; the guard is SR-P0-sup-01 |
| SR-P0-sup-01 | low | `.github/workflows/ci.yml:93-96`; `Makefile:18`; `.github/workflows/addon-image.yml:50-52` | No job builds or tests on 32 bit, though the release archives and the add-on image ship `linux/arm/v7`; SR-P0-test-01 went unnoticed for that reason | Measured: no `GOARCH`/`386`/`arm` in `ci.yml`'s test job (matrix `ubuntu-latest`, `windows-latest`). Inferred: a 32-bit-only defect in production code would also pass CI | A `GOARCH=386 go test ./...` step (native on the amd64 runner) in the test job or its own job, and `GOARCH=386` in the local guard set of `CLAUDE.md` |
| SR-P0-test-02 | note | `script/coverfloor/floors.txt` | The ratchet trails the measured coverage by up to 22 points (internal/daemon 86.0 against 74, protocol/schema 77.0 against 55, protocol 95.5 against 86), so a coverage loss of that size passes `make cover-check` | Measured (`make cover-check` at `69a02c2`) | Raise each floor to the measured value rounded down, in the phase's fix pull request |
| SR-P0-doc-01 | note | `notes/review/2026-11-28/README.md` ("Pins and baseline", Version row); `Makefile:19`, `:115-119` | The plan expects `make version-check` to report the 0.10.0/0.11.0 mismatch; it passes, because it compares `internal/version`, `addon/config.yaml` and the changelog's `## [0.10.0]` section and never reads the Unreleased section. `make release` at HEAD stages archives named 0.10.0 holding the unreleased 0.11.0 changes | Measured: version-check exit 0, release exit 0 with `go-fabric-server-0.10.0-*` archives | Correct the plan's row. Phase 3 (docs and supply) checks whether the release workflow runs on a tag only; if not, `version-check` should also refuse a non-empty Unreleased section or a HEAD that is not `v$(RELEASE_VERSION)` |
| SR-P0-sup-02 | note | `addon/Dockerfile:33-34`; `Makefile:110`; `.github/workflows/addon-image.yml:52` | `ARG BUILD_FROM` has no default, which BuildKit flags (`InvalidDefaultArgInFrom`), and the add-on's base images are `:latest`, so a build is not reproducible from its commit | Measured: the warning in `make addon-image`'s log. Inferred: the unpinned base | A default `ARG BUILD_FROM=<pinned base>`; pin the bases by version or digest, bumped by Dependabot |
| SR-P0-err-01 | note | `controllerapi/cmd_commission.go:89-94`; `controllerapi/host.go:145-147`; `controllerapi/settings.go:77-90` | A stored Thread dataset whose hex does not decode is dropped without an error or a log line: commissioning goes on without the Thread network and fails later for a reason it does not name. `set_thread_dataset` validates (`cmd_server.go:141-150`), but `openSettings` does not, so a hand-edited or damaged `server.json` reaches it | Inferred; no test reaches `cmd_commission.go:91` (coverage above); `FuzzOpenSettings` shows such a file opens | Validate every stored dataset in `openSettings` (`thread.DecodeDatasetHex`, as `set_thread_dataset`) and refuse the start naming the entry, or answer the commission with `InvalidArguments` naming the dataset id |
| SR-P0-auth-01 | note | `protocol/transport.go:138` | The scheme of `Authorization` is matched as `Bearer ` case-sensitively; RFC 9110 §11.1 makes the scheme case-insensitive, so a client sending `bearer <token>` is refused (fail closed: the query parameter is read instead) | Measured: `FuzzRequireToken`'s seed `bearer s3cret` is refused, as the target's oracle states | Match the scheme with `strings.EqualFold` on the first seven bytes; change `FuzzRequireToken`'s oracle with it |

Count: 2 low, 5 note; no high, no medium. Held: none — no finding
touches a security path that is still exploitable (SR-P0-auth-01 fails
closed), so `held/phase-0-evidence-held.md` was not written.

## Commits

| Commit | Subject |
| --- | --- |
| `1764283` | test(fuzz): eight standing targets for the token, listener, loaders, redaction, camera args and test-node import |
| this file's commit | docs(review): phase 0 evidence — baseline, gates, fuzz map, findings |

Production code is unchanged; the fix of every finding is the phase's
fix wave.
