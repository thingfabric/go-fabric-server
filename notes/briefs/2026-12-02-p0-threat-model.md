# Brief: review phase 0, unit T (threat model)

Role: Opus reviewer for phase 0 of the go-fabric-server whole-codebase
review. Read only — do not change code, do not run gates (unit E runs them
in parallel; you may run `go doc`, `git grep`, `git show` and read files).
Do not start sub-agents.

Worktree `/home/markus/Dokumente/GitHub/go-fabric-server-review`, branch
`review/p0`, baseline origin/main `8c76dbe`. Read first:
`notes/review/2026-11-28/README.md` (the plan: phase 0 row lists every
surface of the threat model; "Facts the cut rests on"; "Finding IDs"),
`decisions.md` (decision 8 trust: Home Assistant core trusted as the `/ws`
client, Matter device data not, every other host process and the LAN
untrusted; decision 11: rate #84 and #85, do not fold), `CLAUDE.md`,
`docs/` as needed. Read the open issues #75, #84, #85 with
`gh issue view <n> -R thingfabric/go-fabric-server`.

Pinned sources (read these, never a sibling working tree): go-fabric
`v0.29.0` and go-fabric-ui `v0.16.0` and coder/websocket `v1.8.15` from the
module cache (`go env GOMODCACHE`); the Supervisor's add-on facts as
go-ha2fabric's `notes/reads/read-2026-11-23-ingress-host-facts.md` reads
them (`git -C ../go-ha2fabric show origin/main:<path>`); go-ha2fabric's
threat model `notes/review/2026-11-23/threat-model.md` (origin/main) as a
model for the shape and for shared add-on facts.

## Task

Write the threat model of go-fabric-server: assets (the controller's
fabric credentials and operational keys, commissioning secrets: pairing
and onboarding codes, the passcode; the API token; the seal keys; node
data), actors (decision 8), entry points and trust boundaries, and for each
surface of the plan's phase-0 row a section with: what the code does
(`file:line` at `8c76dbe`), what an untrusted actor can reach, the rating
(high/medium/low/note, with the reason), and the existing control. Surfaces:
the API listener and its token (Unix socket, loopback, TCP; empty token
passes; query-parameter token), the tokenless loopback under the add-on's
`host_network` (decision 8 — rate it), the WebSocket upgrade and its origin
rule (`websocket.Accept(w, r, nil)`: what coder/websocket v1.8.15 actually
checks), the pages' gate in each mode (status only, `--web-admin`,
`--web-admin-source`, `--web-allowed-hosts`, `--web-proxy-source`, Ingress
source spoofing from the LAN under host_network), commissioning secrets,
attestation trust (`--trust`, test DCL), the camera relay, untrusted device
data into `/ws` events and the pages, the `/bridge` client driving a node,
sealing and files under the store (#84, #85: rate them), the add-on and the
container images (users, capabilities, writable paths), secrets in logs and
responses, resource bounds visible at the boundary (read limits, timeouts:
only `ReadHeaderTimeout` is set).

Every weakness becomes a finding `SR-P0-<theme>-<nn>` with nn **30–79**:
severity, `file:line`, claim, the reference line (pinned source), measured
vs inferred apart, proposed fix. Close with the list of probes phase 2
(X1, X2, X3) should turn into failing tests.

## Output

The whole model is held while security items are open: write it to
`held/threat-model.md` (untracked, excluded). Commit nothing. Final message
(fixed shape): findings count by severity with IDs and one line each, the
surfaces you could not settle and why.
