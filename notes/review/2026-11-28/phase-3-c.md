# Phase 3, unit C (cite)

- **Unit:** C, every citation of a pinned source (IDs SR-P3-cite-80..119).
- **Baseline:** `9098388` (origin/main, #99); branch `review/p3` at `652bfd5`
  (notes only above the baseline, so code and doc lines are the baseline's).
- **Pins read:** matterjs-server `0bd06f22` (`git -C ../matterjs-server show`);
  the python client 1.5.5 (venv; byte-identical to `python_client/` at
  `0bd06f22` for `models.py`, `errors.py`, `client.py`, `const.py`, measured
  with `diff`); go-fabric `v0.32.0` and every older version a citation names
  (module cache `v0.22.2`…`v0.32.0`; `v0.18.0`/`v0.22.0` via
  `git -C ../go-fabric show <tag>:`); go-fabric-ui `v0.17.0` (and `v0.7.1`,
  `v0.14.1`, `v0.16.0` by tag); coder/websocket `v1.8.15`; matter.js at
  `v0.18.0` (the `@matter/main` version `0bd06f22` locks), `862ad75f`,
  `db021da0`, `db91886c` (go-fabric v0.32.0's `parity` `matter.sourceCommit`);
  Home Assistant core `2026.10.3` and `2026.11.0`; the Supervisor facts from
  go-ha2fabric's `read-2026-11-23-ingress-host-facts.md` (origin/main).
- **Read and run:** the brief, README §§ Phase 3/IDs, decision 12, the three
  registers' `cite` rows, `CLAUDE.md`, the map
  `notes/reads/read-review-p3-cite.md` (597 rows). Scripts (scratch dir
  `~/.cache/server-p3/c`, no worktree needed, nothing written in the review
  tree but this file): `map.tsv` (the map parsed), `dump.py` /
  `dumpgf.py` (each current citation with its comment and the cited lines at
  the pin or the version the text names), `extract.py` / `contdump.py` (97
  continuation citations `:a-b` the map's pattern misses), `probe.sh` (each
  drifted `websockets_api.md` range against every version of that file in
  matterjs-server's history), and a translator from read-map lines to source
  lines (`[file:a-b]` excerpt headers of `read-v8-matterjs-server.md`).
- **Scratch tree:** none (no red test is meaningful for a comment); scratch
  files only in `~/.cache/server-p3/c`.

## Findings

| ID | Sev. | `file:line` | Claim |
| --- | --- | --- | --- |
| SR-P3-cite-80 | medium | `controllerapi/cmd_subscribe.go:18` and 23 more (list) | 24 citations named `docs/websockets_api.md:<n>` (one `model.ts:<n>`) carry **line numbers of the read map** `notes/reads/read-v8-matterjs-server.md`, not of the cited file; at `0bd06f22` the ranges are out of the file or on unrelated text |
| SR-P3-cite-81 | low | `controllerapi/cache.go:383`, `:489`, `:497`; `cmd_subscribe.go:166`; `cmd_server.go:229`; `protocol/codec.go:111` | six further matterjs-server ranges that do not hold at `0bd06f22` (no version of the file ever had them there) |
| SR-P3-cite-82 | low | `controllerapi/camera_events.go:32`, `:113`, `:156`, `:290`; `controllerapi/cmd_camera.go:89` | go-fabric `controller/camera` `session.go`/`service.go` ranges written at v0.18.0, no version stated, not re-pinned: at the go.mod pin v0.32.0 they name other code |
| SR-P3-cite-83 | low | `internal/daemon/run.go:497` | `controller/controller.go:177-181` (outgoing TCP falls back to UDP) is the sealing godoc at v0.32.0; the TCP text is `:236-240` |
| SR-P3-cite-84 | low | `internal/daemon/web.go:44`; `docs/addon.md:70`; `docs/operations.md:58`, `:643` | `Options.AllowHost, fabricui/options.go:320-329`: true at go-fabric-ui v0.14.1–v0.16.x, moved +14 at the pin v0.17.0 (`:333-343`); 320-329 is now `AllowedHosts` |
| SR-P3-cite-85 | low | `docs/protocol.md:388` | `internal/daemon/run.go:285-317` "the daemon always composes the service" is the `levels` table; the camera is composed at `:491-500`, the service at `:532` |
| SR-P3-cite-86 | low | `docs/home-assistant.md:24`; `:38-39`, `docs/addon.md:107-108`, `addon/config.yaml:52-53` | `config_flow.py:38` (`DEFAULT_URL`) has no tag and the page's tag is core 2026.11.0, where it is `:41`; the slug-check citations are pinned to 2026.10.3, not to decision 12's 2026.11.0 (`:272-273` there; the claim still holds) |
| SR-P3-cite-87 | note | `controllerapi/cmd_interact.go:23`, `:260`; `docs/by_design.md:50`, `:72`; `protocol/testdata/compat/python/README.md:19` | five ranges off by one to six lines, the construct just outside the range |
| SR-P3-cite-88 | note | `controllerapi/camera_errors.go:18`, `:57`, `:97`, `:119`, `:136`, `:146`; `controllerapi/cmd_camera.go:27`; `controllerapi/camera_wire.go:362` | the shorthands `types.ts` and `handler.ts` are defined only in `docs/protocol.md:88-94` (and `handler.ts` in `camera_events.go:22-23`); `types.ts` is ambiguous at the pin (`packages/matter-server/src/converter/types.ts`, 124 lines, is what the coordinator's script resolved — hence its 6 + 5 OUT-OF-RANGE rows) |
| SR-P3-cite-89 | note | `docs/protocol.md:468-469` | `` (`:56`) `` and `` (`:72-76`, `:143-148`) `` follow "called at WebSocketControllerHandler.ts:934-937" but are lines of `logging-redaction.ts` (they hold there) |
| SR-P3-cite-90 | note | (no line: a guard) | no standing guard for the class: the coordinator's resolver found 21 + 15 of the 36 rows it could not place, but every wrong row above (except the 6 out-of-range in -80) was `ok` in it; one guard per defect class (README "Method") is owed (unit T) |

## Details

### SR-P3-cite-80 — read-map line numbers labelled as `docs/websockets_api.md` (medium)

**Claim.** The `/ws` half cites matterjs-server's wire document for the
shape or the refusal it implements; 23 of those citations (and one
`model.ts`) carry the line of the **read map** `notes/reads/read-v8-matterjs-server.md`
(written at matterjs-server `a7922e85`, an ancestor of `0bd06f22` whose
`docs/websockets_api.md` is identical: `git diff --stat a7922e85 0bd06f22 --
docs/websockets_api.md` is empty) instead of the document's own line.

**Reason for severity.** These are the citations CLAUDE.md "Rules" requires
("cite the matterjs-server file and line a shape comes from") for the read /
subscribe / unsubscribe commands, the error envelope, the commissioning
reasons, the credentials, the fabric label owner, discovery timeout and
filters: a reader (or a Fable read) checking the wire against the reference
lands on unrelated text (`:2183-2186` is the `server_shutdown` event, `:50-54`
the error example, `:540-555` a `read_attribute` example) or past the end of
the file (2546 lines). Systemic, one cause; the code is not affected.

**Measured.**
- `git -C ../matterjs-server show 0bd06f22:docs/websockets_api.md | wc -l` → 2546;
  every version in the file's history has ≤ 2546 lines (loop over `git log -- docs/websockets_api.md`), so `:2932-3106` never existed.
- For each map row the text was probed in every version of the file
  (`probe.sh`): no version carries it at the cited lines.
- Read-map translation (doc line = excerpt start + map line − header line − 2,
  checked on `Paths:` 2932→636, `set_default_fabric_label` 1521→275,
  `Like node_event, subscription_report` 540→2143): the map line holds the
  cited text in 19 of 23; the remaining two (`:2183-2186`, `:2232`) are map
  lines inside the map's excerpt of `docs/websocket-api-schema-changelog.md`
  (`:147`, `:196`), so the file name is wrong as well.

| `file:line` | cited | at `0bd06f22` (`docs/websockets_api.md` unless named) |
| --- | --- | --- |
| `controllerapi/cmd_interact.go:134` | `:2932-2951` | `:636-655` (Paths) |
| `controllerapi/paths.go:31` | `:2932-2951` | `:636-655` |
| `controllerapi/cmd_interact.go:236` | `:2972-3024` | `:676-728` (read) |
| `controllerapi/cmd_subscribe.go:18` | `:3070-3072` | `:774-776` |
| `controllerapi/cmd_subscribe.go:147` | `:3026-3089` | `:730-793` (subscribe) |
| `controllerapi/cmd_subscribe.go:215` | `:3091-3106` | `:795-810` (unsubscribe) |
| `controllerapi/cmd_subscribe.go:61` | `:540-544` | `:2143-2147` |
| `controllerapi/cmd_subscribe.go:90` | `:546-555` | `:2145`, `:2149-2158` |
| `controllerapi/api.go:142` | `:1521-1527` | `:275-281` (the owner rule `:281`) |
| `controllerapi/cmd_commission.go:27` | `:1582-1586` | `:336-340` |
| `controllerapi/cmd_commission.go:171` | `:1605-1610` | `:359-364` |
| `controllerapi/cmd_commission.go:283` | `:1584` | `:338` |
| `controllerapi/cmd_interact.go:274` | `:2183-2186` | `:592-594` (map line was schema changelog `:147`) |
| `controllerapi/conn.go:113` | `:2232` | `:786-789` (map line was schema changelog `:196`) |
| `controllerapi/errors.go:62` | `:82-90` | `:66-74` |
| `protocol/envelope.go:59` | `:82-90` | `:66-74` |
| `protocol/envelope.go:137` | `:73-90` | `:57-74` |
| `protocol/envelope.go:121` | `:50-54` | `:34-38` |
| `protocol/codec.go:44` | `:50-54` | `:34-38` |
| `controllerapi/settings.go:26` | `:1452-1465` | `:208-210` |
| `controllerapi/settings.go:305` | `:1460-1465` | `:214-219` |
| `controllerapi/settings.go:396` | `:1502-1506` | `:256-260` |
| `controllerapi/values.go:28` | `:2385-2390` ("of the clone") | `:2342-2347` |
| `controllerapi/cmd_server.go:30` | `model.ts:1276-1292` | `model.ts:1457-1473` (the map's `model.ts:977-1497` excerpt) |

Every claim holds at the corrected line (read at the pin).

**Inferred.** The citations were copied from the read map's left margin
during S1/S3 (`git log -S"2932-2951"` → `f1b2be0`, S1) and never resolved
against the clone; the phase-1 cite fixes (SR-P1-cite-03, -119) were spot
fixes elsewhere.

**Fix.** One scripted edit, the table above as the anchor list; then the
guard of SR-P3-cite-90.

### SR-P3-cite-81 — six more matterjs-server ranges that never held (low)

| `file:line` | cited | claim | at `0bd06f22` |
| --- | --- | --- | --- |
| `controllerapi/cache.go:383` | `WebSocketControllerHandler.ts:665-673` | a `node_updated` carrying an added endpoint goes before `endpoint_added` | `:501-509` (`flushNodeUpdatedFor`), called at `:630` in `:628-637`; `:665-673` is `node_removed` of a test node |
| `controllerapi/cache.go:489` | `WebSocketControllerHandler.ts:705-725` | `attribute_updated` coalesced per node and path | `:541-569` (`sendCoalescable("attr:…")`); `:705-725` is the topology send's error path and `startingSessions` |
| `controllerapi/cache.go:497` | `WebSocketControllerHandler.ts:636-645` | `node_updated` coalesced per node | `:472-476`; `:636-645` is the end of `endpoint_added` |
| `controllerapi/cmd_subscribe.go:166` | `docs/websockets_api.md:842-846` | the server's own subscription keeps no other subscription | `:854-858`; `:842-846` are `enable_auto_subscription`'s failure codes |
| `controllerapi/cmd_server.go:229` | `docs/websockets_api.md:2483-2486` | `set_default_fabric_label`'s argument is required, null/empty resets | `:2517`; `:2483-2486` is the command table |
| `protocol/codec.go:111` | `docs/websockets_api.md:2491-2497` | the python server ignores unknown keys (`strict=False`) | `:2523-2527`; `:2491-2497` is the command table |

**Measured.** Each range printed at `0bd06f22` (`dump.py`); for the three
handler rows the whole history of `WebSocketControllerHandler.ts` was searched
(`git log -- <file>`, a `sed -n` of each range per commit): no commit has
`attribute_updated`, `node_updated` or `endpoint_added` at the cited lines.
None is a read-map line (translated, measured). **Fix.** The right column.

### SR-P3-cite-82 — go-fabric camera citations from v0.18.0, unversioned (low)

The comments state no go-fabric version, so the go.mod pin (v0.32.0) is the
inferable one (decision 12's rule for matterjs-server, applied as go.mod
states it); each range was written at v0.18.0 and moved.

| `file:line` | cited | claim | at v0.32.0 `controller/camera/` |
| --- | --- | --- | --- |
| `controllerapi/camera_events.go:32` | `session.go:151-176` | `Session.Signals`, buffered from the first signal, closed at the end | `session.go:163-201` (`Signals` `:191-201`); `:151-176` is a budget-narrowing fragment |
| `controllerapi/camera_events.go:113` | `service.go:69-70` | the observer's callbacks must not block | `service.go:111-118`; `:69-70` is `}` and a blank line |
| `controllerapi/camera_events.go:156` | `service.go:316-323` | `Release` ends the sessions an owner holds | `service.go:481-490`; `:316-323` is `Close` |
| `controllerapi/camera_events.go:290` | `session.go:186-258` | `ProvideICECandidates` splits per message | `session.go:215-230` with the budget `:262-267` |
| `controllerapi/cmd_camera.go:89` | `session.go:400-401` | the key's ceiling | `session.go:22-26` (`clientSessionKeyMaxLength = 128`) |

**Measured.** `sed -n` at v0.32.0 (module cache) and a loop over every
go-fabric tag with `git show <tag>:controller/camera/session.go`: the cited
text sits there at v0.18.0 only (`session.go:400` "if req.Key != "" &&
jsLength(req.Key) > clientSessionKeyMaxLength"). Also: `session.go` and
`service.go` without their directory resolve to 6 and 3 files in go-fabric
(the map's script picked `client/exchange/session.go`,
`client/discovery/service.go`). **Fix.** The right column with the directory
(`controller/camera/`) and `at v0.32.0`.

### SR-P3-cite-83 — `run.go:497` (low)

`internal/daemon/run.go:495-497`: "opens outgoing TCP, which camera.New
requires and which falls back to UDP for a peer without TCP
(controller/controller.go:177-181)". At v0.32.0 `:177-181` is the sealing
godoc ("Every later New needs the same sealer…"); the TCP soft-hint text is
`:236-240` (`TransportPreference`), the TCP roles `:225-227`. At v0.18.0
`:177-181` was the transport text (`git show v0.18.0:controller/controller.go`).
**Fix.** `controller/controller.go:225-227, :236-240 at v0.32.0`.

### SR-P3-cite-84 — `fabricui/options.go:320-329` (low)

Four citations of go-fabric-ui's `Options.AllowHost`, no version (the pin
v0.17.0 is inferable). `git -C ../go-fabric-ui show <tag>:fabricui/options.go`:
`AllowHost func` at `:329` for v0.14.1 and v0.16.0, at `:343` for v0.17.0; at
v0.17.0 `:320-329` is `Warnings` and `AllowedHosts`. The claims (a proxy's
source admits any name; the check is then the proxy's) hold at `:333-343`.
These are the reason for the pages' gate behind the Ingress (decision on
`--web-proxy-source`), so a reader checking the security argument lands on
the wrong option. **Fix.** `:333-343` (at v0.17.0) in all four.

### SR-P3-cite-85 — `docs/protocol.md:388` (low)

"the daemon always composes the service (`internal/daemon/run.go:285-317`)":
`:285-317` is `var levels` and the log-level check; the composition is
`run.go:491-500` (`cfg.Camera = &controller.CameraConfig{}`) and `:532`
(`camera.New`). Written 2026-11-08 (`3620781`), the file moved since. A
self-citation in a current doc with no version is a moving target. **Fix.**
Name the function (`run`'s controller block) instead of lines, or `:491-500`,
`:532`.

### SR-P3-cite-86 — Home Assistant core tags (low)

- `docs/home-assistant.md:24`: "`config_flow.py:38`, `DEFAULT_URL`", no tag;
  the page states core `2026.11.0` (`:5`). `git -C ../core show
  2026.11.0:homeassistant/components/matter/config_flow.py | grep -n DEFAULT_URL`
  → `41:`; `:38` is `ADDON_SETUP_TIMEOUT_ROUNDS`. At 2026.10.3 `:38` holds.
- `docs/home-assistant.md:38-39`, `docs/addon.md:107-108`,
  `addon/config.yaml:52-53`: `config_flow.py:259-260` "at 2026.10.3" holds at
  that tag; decision 12 pins core 2026.11.0, where the same check is
  `:272-273` (`const.py:8` unchanged). The behaviour is unchanged, so only
  the pin is stale.

**Fix.** `:41` and `:272-273` "at 2026.11.0".

### SR-P3-cite-87 — small offsets (note)

| `file:line` | cited | the construct |
| --- | --- | --- |
| `controllerapi/cmd_interact.go:23` | `ControllerCommandHandler.ts:1283` | `const batchSize = 9` at `:1285` |
| `controllerapi/cmd_interact.go:260` | `docs/websockets_api.md:612` | the PascalCase example at `:611` (`:612` is the fence) |
| `docs/by_design.md:50` | `docs/websockets_api.md:604-606` | the sentence on node data is `:606-608` |
| `docs/by_design.md:72` | `ControllerCommandHandler.ts:2494-2568`, quoting "not kept across a restart" | the quote is the docblock at `:2488` |
| `protocol/testdata/compat/python/README.md:19` | `EventType.NETWORK_TOPOLOGY_UPDATED :29` | `models.py:28` (1.5.5 and `0bd06f22`) |

### SR-P3-cite-88 — undefined shorthands in Go files (note)

`types.ts` (camera_errors.go ×6) and `handler.ts` (cmd_camera.go:27,
camera_wire.go:362) name no path and no pin in their file; the legend is
`docs/protocol.md:88-94` (and `camera_events.go:22-23` for `handler.ts`).
At the pin `types.ts` is ambiguous: `packages/matter-server/src/converter/types.ts`
exists (124 lines), which is what the coordinator's script resolved — the
11 OUT-OF-RANGE `types.ts` rows and 13 UNRESOLVED `handler.ts` rows of the
map are this, and every one of them **holds** at
`packages/ws-controller/src/types/WebSocketMessageTypes.ts` /
`packages/ws-controller/src/server/WebSocketControllerHandler.ts` (read:
`:266-341`, `:274-301`, `:303-315`, `:317-324`, `:326-333`, `:335-341`;
`:150-157`, `:159-171`, `:174-179`, `:714`, `:717-728`, `:741`, `:743-760`,
`:763-770`, `:776-793`, `:786`, `:810-812`, `:2005`, `:2018`, `:2048`,
`:2059`, `:2077`). **Fix.** A one-line legend in each Go file's first camera
comment, or the full file name.

### SR-P3-cite-89 — continuation attributed to the wrong file (note)

`docs/protocol.md:466-469`: after "called at WebSocketControllerHandler.ts:934-937",
`(:56)` and `(:72-76, :143-148)` read as handler lines (`:56` is an import);
they are `logging-redaction.ts` lines and hold there (`ICE_SERVER_SECRET_FIELDS`
`:56`, `SDP_CREDENTIAL_LINES` `:72-76`, `webRtcMember` `:143-148`). **Fix.**
Repeat the file name.

### SR-P3-cite-90 — no guard for the class (note, unit T)

The map's resolver checks only that a range is inside a file; it reported the
camera shorthands as failures and passed all of -80's in-range rows, -81 to
-85 and -87. **Proposed guard.** A `script/citecheck` (in `make ci` or the
security job) that resolves a citation's file against the pin of its source
(matterjs-server `0bd06f22` vendored as a file list plus a hash of each cited
range, so CI needs no clone) and fails on a range whose stored hash changed;
the stored hash is written when a citation is checked by a reader. Cheaper
variant: forbid `docs/websockets_api.md:<n>` with n > 2546 and unversioned
go-fabric/go-fabric-ui line citations (they move at every lift).

## Coverage

"Map" is the coordinator's rows outside `docs/reports/` and the released
sections of `changelog.md`; "beyond" is what its pattern missed. "Read"
means the cited lines were printed at the pin (or the version the text
names) and compared with the claim.

| Source | Map (current) | Beyond the map | Read | Wrong (rows) |
| --- | --- | --- | --- | --- |
| matterjs-server `0bd06f22` (incl. its `docs/`, `python_client/` as resolved, the 13 `handler.ts` and 2 text-named rows) | 307 | 77 continuations, 7 `docs:<n>`, 7 `map <n>`; 232 prose lines naming matterjs-server without a line (sampled 40) | all 307 + 91 + 40 | 30 (-80 ×24, -81 ×6) + 4 offsets (-87) + 8 shorthand (-88) + 1 attribution (-89) |
| go-fabric (pin v0.32.0, older where named) | 88 | 8 continuations, 5 `CHANGELOG.md` continuations | all | 6 (-82 ×5, -83) |
| go-fabric-ui `v0.17.0` | 7 | 0 | all | 4 (-84) |
| coder/websocket `v1.8.15` | 0 | 3 (`browserorigin_test.go:18-19`, `protocol/transport.go:22-34`) | all | 0 |
| matter.js | 8 (1 is matterjs-server's `types.ts`) | 2 continuations | all | 0 |
| python client 1.5.5 | 8 (+ 15 in `compat/python/README.md` resolved under matterjs-server) | 3 prose (`home-assistant.md:16`, `codec.go:110`, `by_design.md:29`) | all | 1 offset (-87) |
| Home Assistant core | 6 | 0 | all | 1 (+4 stale tag) (-86) |
| Supervisor | 0 | 7 prose (`docs/addon.md:19`, `:63`, `:75`; `addon/DOCS.md:36-37`; `docs/operations.md:497`; `script/run.sh:89-91`; `internal/daemon/run.go:653`) | all | 0 (2 not settled) |
| self (this repo, current docs) | 1 | 6 continuations | all | 1 (-85) |
| historical (`docs/reports/`, released `changelog.md`) | 172 | — | the 9 OUT-OF-RANGE/UNRESOLVED rows only | aggregate line below |

## Held

The 11 `types.ts` and 13 `handler.ts` map failures (the script's
resolution, -88); the attestation, ICD, ACL, binding, vendor, topology,
test-node, commissioning-window, discovery, ping, availability, events,
backpressure (`WebSocketConnection.ts`), redaction, JSON-encoding and
schema-number citations of `controllerapi/` and `protocol/`; every camera
citation to `docs/websockets_api.md`, `cameraCommands.ts`,
`wireArgumentChecks.ts`, `startingSessionSignalling.ts`,
`WebRtcCallbackBridge.ts`, `model.ts` and `WebSocketMessageTypes.ts`
(including the key orders of 102–106, compared with `camera_errors.go`); the
`docs/protocol.md` divergence list and `docs/by_design.md` B1–B15 clone
citations apart from -87 (the `includeKnownVersions: true` of
`read_attribute` read against matter.js v0.18.0 `ClientNodeInteraction.ts:72-95`:
it skips version injection, so "without data version filters" holds); the
python client citations (1.5.5 = `0bd06f22`'s `python_client/`, measured);
every go-fabric citation that names its version (v0.18.0, v0.22.0, v0.25.0,
v0.26.0, v0.28.0, v0.29.0, `8feaa508`) and every unversioned one outside
-82/-83 at v0.32.0; go-fabric-ui `v0.7.1` `BLESkipReason`/`bleFor`; matter.js
`862ad75f` (`Endpoint.ts:987-992`, `:1024-1032`,
`CommissioningController.ts:462-500`), `db021da0` (`BorderRouterEntry.ts:15-54`),
`v0.18.0` (`ServerEndpointInitializer.ts:59-65`, `ClientInteraction.ts:1084-1097`),
`db91886c` (`identifier-case.ts:21-101`); coder/websocket's origin rule
(`accept.go:228-259`) and `Ping`; the Supervisor's Ingress source and gateway
(`172.30.32.2`, `172.30.32.1`) against the go-ha2fabric note. Pin rule: every
matterjs-server and python-client citation's pin is stated or inferable
(decision 12; `docs/protocol.md:11`, `:28`, `compat/python/README.md:6-8`);
the unversioned go-fabric and go-fabric-ui ones are inferable only as the
go.mod pin, which -82 to -84 show they do not follow.

Historical records (one line, not rows): `docs/reports/S8.md:150-151`, `:172`,
`:174`, `:218`, `:237`, `:245` (go-fabric `policy_sdp.go:787-824`/`:790`,
`service_fabrictest_test.go:410-470`/`:410-445` out of range at v0.32.0,
`handler.ts` shorthand) and `docs/reports/S1.md:240`, `:356` (the read-map
line `:612`, `:604-606`) no longer hold at the pins; no current doc, comment
or test relies on them beyond the current rows above.

## Not settled

- Supervisor: "Before Supervisor 2026.07 the folder is named `addon_configs`"
  (`addon/DOCS.md:36-37`, `docs/addon.md:18-19`, `addon/CHANGELOG.md:12`) and the
  default stop timeout of 10 s (`docs/operations.md:497`,
  `internal/daemon/run.go:653`): `../supervisor` is a shallow clone at
  `cc0caf4` (2026-12-03, tag 2026.12.0 only) — it has `APP_CONFIGS =
  PurePath("app_configs")` (`supervisor/config.py:59`) and `ATTR_TIMEOUT,
  default=10` (`supervisor/apps/validate.py:558`), but the release that
  renamed the folder cannot be read there, and `fe91b8db` is not in it (as the
  brief says). The go-ha2fabric note does not state either fact.
- The 232 prose lines naming matterjs-server without a line were sampled (40,
  all held); the other 192 are not read one by one.
- Whether -80 deserves medium or low is the verifier's call: no behaviour is
  wrong, but it is the `/ws` contract's citation set and systemic.
