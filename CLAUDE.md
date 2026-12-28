# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

go-fabric-server (`thingfabric.dev/go-fabric-server`, repository
`github.com/thingfabric/go-fabric-server`): a daemon on [go-fabric](https://github.com/thingfabric/go-fabric)
with a WebSocket/JSON API — the controller half at `/ws`, wire-compatible with
matterjs-server (schema 15), and from S2 the bridge half at `/bridge`.
`CONCEPT.md` is the design (go-fabric's concept v8); `docs/protocol.md` the
wire.

## Commands

```sh
make ci           # build vet test lint — what the pipeline's main jobs run
make race         # go test -race (CGO_ENABLED=1 for this run only)
make cover-check  # per-package floors in script/coverfloor/floors.txt (a ratchet)
make fuzz-smoke   # the fuzz targets, iteration-budgeted
make generate     # protocol/schema from go-fabric's parity snapshot
make vuln licenses secrets   # the security job
```

## Rules

- **go-fabric through its facades only.** `internal/arch` fails the build on
  an import below them; its allowlist names each exception with the report
  question it waits on. A facade gap is reported (go-fabric symbol, why), not
  worked around here; the shape of that report is *Work that needs go-fabric*
  below.
- **No Matter knowledge of our own.** Ids, names, types come from
  `protocol/schema`, generated from go-fabric's `parity` snapshot and
  `cluster/custom/custom.json` by `internal/gen`; never hand-edit
  `tables_gen.go` or `schema.json`, and never write a table of ids. What
  single vendors add to the model is this repository's: `cluster/custom`,
  generated from matterjs-server's definitions
  (`docs/custom-clusters.md`).
- **matterjs-server is the wire contract** of `/ws`; cite the matterjs-server file and line a shape comes from,
  with the pin right after a go-fabric or go-fabric-ui citation
  (`file:a-b at v0.32.0`); a new or moved citation needs
  `go run ./script/citecheck -update` where the pinned sources are present
  (`make ci` refuses one missing from its table).
  A deliberate difference goes into `docs/protocol.md`.
- **Naming.** "Matter" is a trademark of the CSA and not part of this
  project's name, packages, binaries or images.
- **Official documents in English**; conventional commits; one pull request
  per bundle; no attribution lines.
- A user-visible change gets a `changelog.md` entry; a release bumps
  `internal/version.Version` and adds its changelog section in one commit.

Go 1.27.5, `CGO_ENABLED=0`. Dependencies: go-fabric (`thingfabric.dev/go-fabric`, and its ble/bluez, ble/esphome and wifi/wpasupplicant), coder/websocket,
go-fabric-ui (`thingfabric.dev/go-fabric-ui`) — every further one is a decision recorded in
`THIRD-PARTY-NOTICES.md`.

## The architecture standard

Adopted on 2026-11-05 from go-fabric's `CLAUDE.md` (*The architecture
standard*, set by the owner on 2026-10-20, in the owner's words:
"hervorragende Architektur, zukunftsweisend, innovativ, herausragend"), which
holds its whole family to it, this server included.

- **Outstanding, not adequate.** Every layer is the best design we can state,
  coherent with the others, and judged as API design: one shape, no
  convenience seam. The smallest change is not by itself the best one.
- **Forward-looking.** A decision is weighed against where Matter, the
  ecosystems and the consumers are going, not only against today's need.
  Going ahead of matterjs-server is allowed and recorded in
  `docs/protocol.md`; copying a limitation is not.
- **Better than others, better than before, the right cut.** Every concept
  answers three questions in its own section: better than the comparison
  targets (matterjs-server, matter.js, chip's apps)? better than the state
  before? is the split between go-fabric, go-fabric-ui, this server and the
  host right? A concept without that section is not finished.
- **The check is stated, not assumed.** When a decision is put to the owner,
  the recommendation says whether it is the best architecture and why. When
  the owner's choice is not the best architecture in the assistant's
  judgement, the assistant says so with its reasons before implementing; the
  owner decides and the reasons are on record. A scope boundary that is a
  decision is kept unless the owner reopens it.

## Work that needs go-fabric

Adopted on 2026-11-05 from go-fabric's `CLAUDE.md` (*Work that starts in a
host*). This server is a host of go-fabric.

- **Matter rules live in go-fabric.** A rule decided while working here (how
  a server must behave, how a divergence is recorded) is written into
  go-fabric's `CLAUDE.md` or `notes/parity/`, not only into this repository's
  notes; this repository's documents point there.
- **Implementation go-fabric needs is handed over in a go-fabric issue**,
  complete enough to continue there without this session's context: why (this
  server's need, in go-fabric's terms), the verified sources with `file:line`
  at the pins (matter.js at `parity/schema.json` → `matter.sourceCommit`,
  connectedhomeip at the harness commit), the scope and the port or facade
  shape, the parity tests to port, the `by_design.md` row it adds, acceptance
  criteria, what stays here, and the open questions.
- **This server's follow-up** is a separate issue in this repository that
  references the go-fabric one. This repository does not implement in
  go-fabric from its own session.

## Which model does which work

Set on 2026-10-31, adopted from go-fabric's `CLAUDE.md`; re-cut by the owner
on 2026-11-15, mirrored from go-fabric #529 and openccu-loom #1108 (in the
owner's words: "Wichtig ist, dass die Qualität hoch ist, aber Fable gezielt
für die Dinge eingesetzt wird, die es wirklich besser kann"). The rule
follows from the wire-contract discipline above, and the bar is unchanged: a
statement about matterjs-server or go-fabric behaviour that lands in the repo
(`docs/protocol.md`, `docs/by_design.md`, a report's decisions) is cited
later as fact, so it comes from the strongest model. But the strongest model
does only the part that needs it: reading the reference and judging. The
writing, the mechanics and the code review are Opus. Every brief
names its model in the header (`**Model:** …`); an agent
runs on the model the brief names.

| Work | Model |
| --- | --- |
| **Coordination** of a bundle: starting agents, integrating, guards, pull requests, status | **Opus**, in a fresh session per bundle (the state is in the notes and the memory, never in a long context) |
| **Planning and decisions:** the bundle plan and its brief; the decisions put to the owner, with the architecture reasoning ([The architecture standard](#the-architecture-standard)); *which* guard gets built and its bite line; a facade-gap report to go-fabric; the verdict where matterjs-server, go-fabric and matter.js contradict each other | **Fable**, as a targeted agent |
| **Reading the reference and judging:** what matterjs-server (at its pin) or go-fabric (at its tag) do, and whether a difference is a deliberate divergence or a gap — for `docs/protocol.md`, `docs/by_design.md`, `CONCEPT.md`, a report's *Decisions* or *Questions*, and every comment citing a matterjs-server or go-fabric line | **Fable** gives the verdict with the lines as a short fact note; **Opus** writes the entry or the comment in the file's form; **Fable** reads the finished text once against its note. Every reference statement comes from Fable |
| **Implementation**, also on the commissioning and ACL commands (`controllerapi/cmd_commission.go`, `cmd_acl.go`) and the daemon's HTTP surface (`internal/daemon/http.go`, `web.go`); the add-on and its docs; test ports; a `changelog.md` entry and the bundle report in the fixed shape; rebases and family bumps where go-fabric or go-fabric-ui may have moved under the change | **Opus** (also what fast mode runs on) — with the Fable read of the next row before it merges where it touches the commissioning, ACL or HTTP paths or mirrors matterjs-server or go-fabric |
| **Review** of a bundle's pull request | **Opus** does the code review — correctness, concurrency, error paths, tests, the fixed report shape. **Fable** reads on top, bounded: behaviour against matterjs-server at its pin and go-fabric at its tag, the commissioning, ACL and HTTP paths of the row above, and every finding of high or medium severity for confirmation before it reaches an implementer |
| **Citations** | **Opus** checks every range (the file, the lines, the construct the sentence names). **Fable** reads every citation that is the reason for behaviour ("as matterjs-server does", "go-fabric's facade"), every doubtful one and a sample of the rest |
| Work a test or generator checks immediately: `make generate`, `gofumpt`, regenerating a ratchet, adding a test to an existing pattern, running `make compat-python`; search and first reading of matterjs-server, go-fabric or this tree whose result a stronger model or the owner reads again | **Sonnet**, including as the model of a delegated search subagent |

Sonnet never writes a fact about matterjs-server or go-fabric into the repo.
Opus does not either: it writes what Fable's fact note states. When in doubt
whether a statement is a reference fact, it is one.

## Token use

Adopted from go-fabric (owner, 2026-10-14: "Wichtig ist mir eine effiziente
Nutzung der Token"). A bundle costs on the order of half a million to a
million tokens per implementing agent before the owner's review; the rules
below are what keeps that from doubling.

- **Read slices, not files.** `sed -n a,bp`, `grep -n` with a tight
  pattern and `head`; a whole file only when the task is the file. Never
  re-read what is already in context; cite the earlier read.
- **Delegate first reads.** A source tree's inventory (matterjs-server,
  go-fabric, this repo) is a Sonnet read written to a local `read-*.md`
  with `file:line` for every fact (`read-v8-matterjs-server.md` is the
  pattern); the owner spot-checks the load-bearing lines and verifies every
  matterjs-server or go-fabric fact before it enters a brief,
  `docs/protocol.md` or `docs/by_design.md` — Sonnet's result is a map,
  never a citation.
- **Logs by their summary.** Guards (`make ci`, `make race`,
  `make cover-check`, `make compat-python`) run in the background with a
  summary log (HEAD before and after, one `exit` line per guard); read the
  summary, and open a guard's log only on failure, with `grep` for `FAIL`,
  `DATA RACE`, `_test.go:` and the error strings — never `cat`. The same
  for CI: the job log is fetched once to a file and grepped.
- **One turn, every independent call.** Reads, checks and background
  starts that do not depend on each other go out together; a wait is a
  `Monitor` or an `until` loop in the background, not polling by hand.
- **Short artefacts.** A brief names decisions and sections, not prose; a
  report follows the fixed shape (per §, Guards,
  Differences from the brief, Decisions, Left out, Questions, by_design
  candidates); a `by_design.md` entry is one paragraph with the citations
  (map line, clone `file:line`) and one sentence of reasoning; status
  messages to the owner are short, outcome first, in German.
- **Skip what cannot have changed.** No `make compat-python` when `/ws`
  did not move; no `make generate` for a comment change; no second guard
  run for a notes-only commit — say what was skipped and why.
- **Edit by script.** Several replacements in several files are one
  scripted call with asserted anchors, not a chain of interactive edits; a
  generated file (`tables_gen.go`, `schema.json`, `clusters_gen.go`) is
  regenerated, never patched.
- **The strongest model for the part that needs it.** Set by the owner on
  2026-11-15. Fable reads references, judges and plans (the table above);
  it does not coordinate, format, write prose or run mechanics. A Fable
  agent's brief is bounded: the lines to read, the question to answer, a
  fact note back.
- **Few turns in a long session.** A coordinator waits for several agents
  at once and integrates them together; a status message carries new
  information or is not sent; a bundle starts in a fresh session.
- **The assistant says when to clear the context.** Set by the owner on
  2026-11-15. It does not wait to be asked: it proposes a fresh session
  when a bundle or a pull request is merged; when the context has been
  summarised once and the work that remains is of another kind; or when
  what it still needs fits in a short hand-over and the turns are mostly
  waiting for agents or pipelines. It does NOT propose one while agents of
  the session are running or a decision of the owner is open. The proposal
  comes with the hand-over already written — the state, the open points
  with where each goes, the next step, the lessons — into the memory file
  and the notes (never only into the chat), and with the exact way to go
  on: `/clear`, the model to switch to (`/model`), and the first message
  to send, which names the files to read.
- **The pipeline's guards before the pull request, not after.** The local
  guard set is what the jobs of `.github/workflows/ci.yml` run: `make ci`,
  `make race`, `make test-386`, `make cover-check`, `make fuzz-smoke`,
  `make vuln licenses secrets`, `make release` (with `make version-check`),
  `make docker` and `make addon-image`, and `make compat-python` when `/ws`
  moved. A red pipeline costs a round of coordinator turns.
- **Agents read what the brief names.** An implementing agent gets the
  file list and the pinned sources in the brief, reads those, and reports
  in the fixed shape; it does not survey the tree. Briefs and reports
  are kept locally, not in the repository. One agent per brief; two
  agents only on disjoint paths.
- **Push, pull request and tag are the session's own calls.** An
  implementing agent works locally — branch, commits, guards — and reports;
  the owner's session reads the diff, pushes, opens the pull request with
  auto-merge and tags after CI. A delegated push, pull request or tag is
  refused by the auto-mode classifier ("Create Public Surface",
  2026-11-07), and the review above sits between the agent's report and the
  push anyway.
- **Agents read what the brief names.** An implementing agent gets the
  file list and the pinned sources (go-fabric tag, matterjs-server clone
  commit) in the brief, reads those, and reports in the fixed shape; it
  does not survey the tree. One agent per brief; two agents only on
  disjoint paths, and a release commit (`internal/version.Version` plus
  the changelog section) is one agent's at a time.
