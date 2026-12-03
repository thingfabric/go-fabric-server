# Phase 2, unit X2: hostile peers

- Unit: X2, hostile peers (IDs 40–79). Reviewer: Opus, no sub-agents.
- Baseline: origin/main `4c76397` (#92); read on `review/p2` `849acc9`, which adds only the brief, so every
  `file:line` below holds at `4c76397`.
- Scratch tree: the reviewer's scratch tree (detached `review/p2`). Red tests and guards, left
  uncommitted:
  - `bridgeapi/p2_x2_brdg_test.go` (brdg-40, bound-41, held guard for declared strings)
  - `bridgeapi/p2_x2_bound_test.go` (bound-42, bound-43 end to end)
  - `bridgeapi/p2_x2_bound_internal_test.go` (bound-43 unit, the DecodeRequest depth bound)
  - `controllerapi/p2_x2_data_test.go` (held guards: a hostile label on `/ws`, refused codes not echoed)
- Env: the Go toolchain with a private `GOTMPDIR` in the reviewer's scratch tree; targeted `go test -run … -count=1 -v`
  only (no whole-tree runs, no docker).
- Pins read: go-fabric `v0.32.0` from the module cache (`internal/valuejson/valuejson.go`,
  `contract/status.go`, `node/reserve.go`, `endpoint/identity.go`, `device/options.go`, `device/lifecycle.go`,
  `thread/dataset.go`, `fabrictest/device.go`); matter-python-client `1.5.5`
  (`matter_server/client/connection.py:95-99`, `max_msg_size=0`).

Flows and attacks run:

1. Device data into `/ws`: a NodeLabel of invalid UTF-8, NUL, ESC, markup, U+2028, quote and backslash, through
   a fabrictest device → cache → `attribute_updated`, `get_node`, `diagnostics`.
2. Device numbers: non-finite floats (read: `valuejson.numberJSON` renders NaN/Inf as null), the server's
   `renderJSON`/`reshape` path (`controllerapi/values.go:87-140`), topology parsers (`cmd_topology.go:311-393`).
3. Hostile `/bridge` client: declaration nesting and member-name length through the duplicate-member walk;
   error-detail echo into the log; declare/remove cycles of fresh keys; the document-is-the-topology rule across
   a restart; oversize name/vendor/addresses; a `result` with status 0; a second `result`.
4. Commissioning inputs: a manual code with a wrong check digit, a cut QR, a concatenated QR, on
   `commission_with_code` and `parse_onboarding_payload` (echo of code or passcode).
5. Secrets echo: `set_thread_dataset`/`set_wifi_credentials` refusal texts (`cmd_server.go:104-163`,
   `thread/dataset.go:73-83`), go-fabric error texts naming a passcode (grep over the module), bridge
   `pairing_codes`/`node_info`/`commissioning_window` (`bridgeapi/commands.go:640-759`).
6. Camera: the device's offer/answer/candidates path (`camera_wire.go:402-442`, `camera_events.go:177-360`),
   read only.

## Findings

| ID | Sev. | Where (`4c76397`) | Claim | Measured / inferred | Red test |
| --- | --- | --- | --- | --- | --- |
| SR-P2-bound-43 | medium | `bridgeapi/declare.go:311-357` (`:334`, `:343`), called at `:126` and `bridgeapi/kit.go:210` | The duplicate-member walk recurses per level and builds each level's path as parent path + member name; every path stays live while the walk is below it, so a document of depth D with names of L bytes costs about L·D²/2 bytes. The only bounds are encoding/json's depth 10 000 and the 16 MiB read limit: one declare frame of a few MiB asks for tens of GiB, and the daemon (controller half included) dies of OOM | M: 207 KB frame → 308 MB allocated over the wire (1 488x); I: at the limits about 78 GiB, OOM | `bridgeapi/p2_x2_bound_internal_test.go` `TestP2X2UniqueKeysQuadratic`; `bridgeapi/p2_x2_bound_test.go` `TestP2X2DeclareDeepDocumentOverTheWire` |
| SR-P2-brdg-40 | low | `bridgeapi/commands.go:238`, `:263-276`; `docs/protocol.md:590-603` | After a restart the half knows no device (`old` is this run's `s.devices`), so the first declaration that leaves out a key declared before the restart forgets nothing: the key keeps its endpoint number and its reservation stays in the node's store, and no later declaration names it as old. The docs say a key the document no longer names is forgotten | M | `bridgeapi/p2_x2_brdg_test.go` `TestP2X2DeclareForgetsAcrossRestart` |
| SR-P2-bound-41 | low | `bridgeapi/commands.go:513-536`, `:263-276`; `bridgeapi/declare.go:103-113` | SR-P0-bound-67's persistence, not covered by its per-declaration caps: a client that cycles fresh keys through declare and remove leaves one stored reservation per key, which survives restarts and an empty declaration; nothing lists them, and only a `forget` by a key the client must remember frees one. Endpoint numbers march on; at about 60 cycles/s the 16-bit space of held numbers is used up in about 18 minutes, after which the node can take no new device until an erase | M: 200 cycles + restart + `{"devices":[]}` → k0 still gets its number 2 back, the next fresh key 202; I: exhaustion time from the rate | `bridgeapi/p2_x2_brdg_test.go` `TestP2X2RemoveCyclesHoldNumbers` |
| SR-P2-bound-42 | low | `bridgeapi/conn.go:172`, `:188`; `bridgeapi/declare.go:175`; (same class on `/ws`: `controllerapi/dispatch.go:187`, `:209`, note) | Every refused `/bridge` request logs `fabricserver.bridge.error` at Info with the error's details, and the details quote the client's input unbounded (`Unknown command: %s`, `no device type %q`, `no device %q`, the walk's paths). One 1 MiB frame of control characters gives an 8 MiB log line; a 16 MiB frame about 128 MiB, 64 requests in flight, no rate limit — the add-on's log and the journal | M: 1 MiB input → 8 388 743-byte line (8.0x), 13.6 MB logged for two requests | `bridgeapi/p2_x2_bound_test.go` `TestP2X2BridgeErrorLogAmplifies` |

Counts: 0 high, 1 medium, 3 low, 0 note.

## Details

### SR-P2-bound-43 (medium): the duplicate-member walk is quadratic in the nesting

Who: a `/bridge` client (R6). Since decision 16 that is a holder of the API token or a member of the Unix
socket's group; decision 8 makes every `/bridge` client untrusted. Cost: the whole daemon — the `/ws` half
Home Assistant uses, the device nodes — dies of OOM, and again on every restart while the client keeps
sending. No device needs to be declared: `declare` runs `uniqueKeys` on the raw args before anything else
(`declare.go:126`), so an unknown member at the top is enough (the wire test's answer is
`unknown field "x"`, after the cost). `set` runs the same walk (`kit.go:210`) under the read lock, up to 64 at
once.

Steps: build `{"devices":[],"x":{"k…k":{"k…k":…{}…}}}` with D levels and names of L bytes; send it as one
`declare`. `DecodeRequest` accepts it while D < 10 000 (`protocol/codec.go:52-56`, encoding/json's
`maxNestingDepth`; `TestP2X2DecodeRequestDepth` passes at 9 990). `walk` (`declare.go:316-351`) recurses
once per level with `at + "." + key` (`:334`) or `fmt.Sprintf("%s[%d]", at, i)` (`:343`); each frame's `at`
is still used in its loop, so all D paths are live together: Σ d·(L+1) ≈ L·D²/2.

Measured: `go test ./bridgeapi -run TestP2X2UniqueKeysQuadratic -count=1 -v` →
`document 207002 bytes (depth 3000, names 64 bytes): 304666032 bytes allocated (1472x) in 347ms; at depth 10000
with names of 1672 bytes (a frame under 16 MiB) the paths alone hold about 77.9 GiB` and
`--- FAIL`. Over the wire, `-run TestP2X2DeclareDeepDocumentOverTheWire` →
`frame 207021 bytes: answer error 8: declare: declare: unknown field "x"; 307943976 bytes allocated in the
process meanwhile (1488x)`, `--- FAIL`.

Inferred: the OOM at the limits (not run; the machine's memory). The phase-1 fuzz targets
(`FuzzDecodeDeclaration`, `FuzzDecodePatch`) did not find it: their inputs are small and the cost is memory,
not a hang.

Proposed fix: walk iteratively with an explicit stack of (kind, seen-set, index), and build the path only
when a duplicate is found (keep the parent keys as a slice of strings that share their backing bytes, or
re-walk to name the path); cap the nesting of a declaration and of a patch (no cluster value of the snapshot
nests beyond a handful of levels — a cap such as 32 with an `InvalidArguments` naming it) before the walk;
one standing guard: a declare frame of depth 9 990 is refused within a bounded allocation
(`testing.AllocsPerRun` or `TotalAlloc` under a fixed multiple of the frame).

### SR-P2-brdg-40 (low): a declaration after a restart forgets nothing

Who: the operator's own client in the normal flow (an entity removed in Home Assistant while the daemon was
down, or between two runs); also R6. Cost: the left-out key's endpoint number and its endpoint record stay in
the node's store for good — the key gets its old number back if it ever returns, against the docs — and each
such key adds to bound-41's growth.

Steps: declare `{a, b}` (b gets 3); restart the node on its store (`fabrictest.Device.Restart`) and bind a fresh
half; declare `{a}` → `removed: []`; declare `{a, b}` → b gets 3 again. `cmdDeclare` computes the keys to forget
from `old := maps.Clone(s.devices)` (`commands.go:238`, `:263-276`), and `s.devices` starts empty in each run.
`docs/protocol.md:590-594` ("a key the document no longer names removed … and its endpoint number forgotten")
and `:595-600` state the rule without the restart's exception; `:600-603` names only a key `remove` dropped
as one that needs `forget` after a restart.

Measured: `go test ./bridgeapi -run TestP2X2DeclareForgetsAcrossRestart -count=1 -v` →
`declare {a} after the restart: removed []` and `b, left out of the first declaration after the restart, got
its number 3 back: it was not forgotten`, `--- FAIL`.

Proposed fix (a decision for the owner, the recommendation first): (a) the half persists the declared key set
beside the store (or reads the node's stored reservations, if go-fabric's facade offers a listing — otherwise a
facade-gap issue), so the first declaration of a run forgets the keys of the last run that it does not name;
(b) or document the exception in `docs/protocol.md` and have `declare` answer the stored keys it did not
forget, so a client can `forget` them.

### SR-P2-bound-41 (low): remove/declare cycles hold endpoint numbers without bound

This is SR-P0-bound-67's second half ("a removed key keeps its endpoint number in the node's store until
`forget`, so a client cycling new keys grows the store without bound", rated I there); its fix (`0c936df`)
capped devices per declaration and the key's length only. Who: R6. Cost: one stored reservation (and the
endpoint's store record) per cycled key, persistent; after ~65 000 cycles no fresh number is left
(`gf:endpoint/identity.go:86-97`: numbers are not reissued until the wrap, and a held number is skipped after
it), so the bridge node refuses every new device until it is erased — the legitimate client cannot enumerate
the keys to `forget` them. go-fabric's `release` sets the reservation to "" rather than deleting the row
(`gf:node/reserve.go:93-104`), an upstream candidate for the store's row count.

Measured: `go test ./bridgeapi -run TestP2X2RemoveCyclesHoldNumbers -count=1 -v` →
`first number 2, a fresh key after 200 cycles and a restart 202, k0 re-declared 2`, `--- FAIL` (3.95 s for
200 cycles). Inferred: the exhaustion time (rate × 65 534) and that the node refuses then.

Proposed fix: cap the stored-but-undeclared reservations the half leaves (e.g. `remove` forgets the oldest held
key beyond a bound, or `remove` becomes `forget` unless the client asks to keep the number), and give the
client a way to list the keys the node holds (`node_info` with the reserved keys, through a go-fabric facade if
none exists — a facade-gap issue); together with brdg-40 (a).

### SR-P2-bound-42 (low): refused `/bridge` requests copy their input into the log

Who: R6. Cost: the log at Info grows by up to ~8x each refused frame (16 MiB → ~128 MiB per line), 64 requests
in flight, no rate limit; the add-on's log in the Supervisor journal and a stand-alone journal fill, and a log
reader's tools choke on single lines of that size. Text-handler quoting keeps the lines from being forged
(control characters escaped), so it is volume, not injection.

Steps: call a command named with 1 MiB of `\x01`; declare a device whose `type` is 1 MiB of `\x02`. The details
(`conn.go:188` `Unknown command: %s`, `declare.go:175` `no device type %q`; also `commands.go:403`
`no device %q` and the walk's path in `declare.go:331`) are logged whole at `conn.go:172`.

Measured: `go test ./bridgeapi -run TestP2X2BridgeErrorLogAmplifies -count=1 -v` → `input 1048576 bytes per
request; longest log line 8388743 bytes, 13631907 bytes logged in all`, `--- FAIL`.

The same class on `/ws` (`dispatch.go:187` logs `loggedDetails`, the details unchanged for every command
but `device_command`/`write_attribute`; `:209` `Unknown command: %s`): its client is trusted (decision 8),
so a note there.

Proposed fix: log the details cut to a bound (e.g. 256 bytes, cut at a rune boundary, with the original
length), and the command name likewise; cut the echoed input in the error texts themselves (`%.64q`-style),
since the client's own answer does not need its 16 MiB back either.

## Held

- A device's hostile NodeLabel (invalid UTF-8, NUL, ESC, `<x>`, U+2028, `"`, `\`) reaches `attribute_updated`,
  `get_node` and `diagnostics` as valid JSON and UTF-8 (U+FFFD for invalid bytes, controls escaped):
  `controllerapi/p2_x2_data_test.go` `TestP2X2HostileLabelReachesWsAsValidJSON` (PASS). go-fabric's `Rename`
  stores invalid UTF-8 in a Matter char string (the host API only; JSON cannot carry it from `/bridge`) —
  upstream note, boundary.
- Non-finite floats from a device render as null (`gf:internal/valuejson/valuejson.go:179-194`); `renderJSON`
  falls back to `null` on a decode error and to the untyped form on a reshape error
  (`controllerapi/values.go:87-100`): no invalid `json.RawMessage` reaches `MustEncode` under the lock (read).
- Refused pairing codes (wrong check digit, cut QR, concatenated QR) on `commission_with_code` and
  `parse_onboarding_payload` echo neither the code nor the passcode: `controllerapi/p2_x2_data_test.go`
  `TestP2X2RefusedCodeNotEchoed` (PASS). No go-fabric error text formats a passcode (grep of the module).
- `set_thread_dataset` refusals carry go-fabric's structural texts (offsets, lengths), never dataset bytes;
  `isHex` runs before `hex.DecodeString` (`cmd_server.go:151-159`; read).
- Declared BridgedDeviceBasicInformation strings: a vendor beyond 32 bytes is refused at the door, a name of
  4 KiB reaches the controller capped at 32 bytes (NodeLabel and ProductLabel):
  `bridgeapi/p2_x2_brdg_test.go` `TestP2X2DeclaredStringsReachController` (PASS).
- A hook `result` with `error.status` 0 cannot answer a controller Success: go-fabric answers FAILURE for a
  `StatusError` of status 0 (`gf:contract/status.go:21-22`); out-of-range statuses are refused
  (SR-P1-brdg-87). A second `result` for the same correlation is refused (`commands.go:612-616`; read).
- Python client `1.5.5` reads frames of any size (`connection.py:95-99`, `max_msg_size=0`): a large node dump is
  no compatibility break (read).
- Topology parsers on device data clamp or drop out-of-range members, no index panics
  (`cmd_topology.go:311-393`; read).

## Not settled

- Camera signalling from a hostile camera: `cameraSignal` and `drain` send each device signal as a reliable
  (undroppable) frame (`camera_events.go:177-185`, `:358-362`); whether a camera flooding offers/candidates
  can push a `/ws` client past its outbox cap and get Home Assistant's connection closed depends on go-fabric's
  per-session and per-device caps in `controller/camera` (boundary, decision 14) — not measured (no hostile
  camera fixture in `cameratest`).
- `held.held` (`camera_events.go:255`) grows per end of a session arriving before its start returns;
  bounded by go-fabric's sessions per start — not measured.
- A device's ICE server list in its offer (TURN URLs and credentials) is relayed to the `/ws` client
  unfiltered (`camera_wire.go:412-417`), as Matter's design; whether Home Assistant should be told it is
  device-supplied is a docs question, not settled here.
- The DataVersion shortcut in the cache (`cache.go:116-125`): a device that changes a value without bumping its
  cluster's DataVersion stays stale in the cache; whether go-fabric's cache already ignores such a report
  (boundary) was not read.
