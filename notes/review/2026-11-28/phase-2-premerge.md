# Phase 2, pre-merge read

- **Role:** pre-merge reader of phase 2. Opus, no sub-agents. Brief
  `notes/briefs/2026-12-03-p2-premerge.md`.
- **Read:** `review/p2` at `ba6e1b7`, the fix wave `026c9b7..bba490d`
  (A: `91348c7`, `fc1fa3d`, `6ab1091`, `2962bdd`, `c2ca07e`, `f52ad29`;
  B: `1e84c93`, `8e391f1`, `5c62d0c`, `da2b2d6`, `98cd3f7`, round 2
  `a519418`, `2d461a6`, `bba490d`); decisions 31–37,
  `phase-2-verify.md`, `phase-2-fix-A.md`, `phase-2-fix-B.md`.
- **Scratch tree:** the reviewer's scratch tree (detached at
  `ba6e1b7`, every revert restored, nothing committed). Logs beside it in
  the same scratch tree.

## Counts

blocker 0 · should-fix 2 · nit 6

## Findings

| ID | Class | `file:line` | Claim | Proposed fix |
| --- | --- | --- | --- | --- |
| SR-P2-bound-190 | should-fix | `bridgeapi/api.go:252-259`, `:284` | The refusal slot is taken when `held` is true and released by `defer` at the end of `ServeHTTP`. When the holder leaves between the check and `admit`, the new client is **admitted** and keeps the slot for its whole session (`c.run` at `:284` runs inside the same handler). This is most likely on a reconnect while the stale holder is being torn down. Each such race lowers `MaxRefusing` by one for as long as that client stays. After four, every second client gets 503 instead of the documented error frame and 4409. Found by reading the code; the race window is the upgrade, and I did not reproduce it. | Release the slot as soon as `admit` returns no holder, e.g. a `slot` flag and `s.refusing.Add(-1)` before the `connected` log, with the `defer` only on the refuse path. Add an internal test that calls `admit` with the half freed after the check and asserts `refusing == 0` afterwards. |
| SR-P2-test-191 | should-fix | `bridgeapi/declare_test.go:53`, `:86`; `internal/daemon/freshwindow_test.go:51`; `docs/protocol.md:627` | Three skipped tests and the decision-35 doc line name "the issue drafted in the phase-2 fix wave" or "decision 35" instead of an issue number. The brief requires skipped tests to name their issue. A public doc line that points to a review-internal decision number is not a reference a reader can follow. The go-fabric issues (reservation listing; cached discriminator) and their server follow-ups are drafted but not filed. | Before merge, the coordinator files the two go-fabric issues and the two follow-ups from the drafts in `phase-2-fix-A.md` and `phase-2-fix-B.md`. Then put the numbers into the three `t.Skip` texts and into `docs/protocol.md:627` (and decision 36's `docs/operations.md` paragraph if it should carry one). |
| SR-P2-test-192 | nit | `controllerapi/loadfailed_test.go:147-162` | B claims "no `node_removed`" for `remove_node` of a load-failed node, but `TestRemoveLoadFailedNode` does not check it. A scratch probe drained `again.client.Events()` for 2 s after the call and got no event, so the claim holds; it just has no test behind it. | After the `remove_node`, assert that no `node_removed` (or any node event) arrives within about 1 s. |
| SR-P2-doc-193 | nit | `protocol/transport.go:261` vs `docs/operations.md:20-21`, `changelog.md:376`, `internal/daemon/run.go:195` | The code counts **bytes** (`len(token)`), while the docs, the changelog and the flag help say "16 characters". A 10-character token of 2-byte runes passes, although the docs say it stops the start. | Write "16 bytes" in all three places, or count runes. Bytes match the entropy argument in the `MinTokenLength` comment. |
| SR-P2-doc-194 | nit | `docs/protocol.md:301` vs `:411`, `changelog.md:357` | The same bound is called "unwritten" in one place and "unread" in the others. The code counts bytes handed to the socket and not yet written. | Use one word, "unwritten (unread by the peer)", in all three places. |
| SR-P2-auth-195 | nit | `protocol/refused_other.go:41` | A `$XDG_RUNTIME_DIR` that the daemon's own gid may write is accepted. A member of that group can then unlink and rebind `fabric-server.sock` and impersonate the server to local clients, capturing a `?token=` sent to it. Today "the group may connect anyway" is the only reason given, and connecting is less than impersonating. It is deliberate (umask 0002 `t.TempDir()`), and a real session directory is 0700. | Add one sentence to `docs/operations.md` (`--listen` row): a group-writable runtime dir lets that group replace the socket. Or refuse group write and use 0700 in the tests' temp dirs. |
| SR-P2-auth-196 | nit | `internal/daemon/guard.go:210` | The check for an "address of this host" reads `net.InterfaceAddrs` once at start. An address the host gets later (DHCP after an early start, a new interface) is not refused. | Say "an address of this host at start" in `docs/operations.md` and the changelog line, or re-check on each request. The doc line is enough. |
| SR-P2-auth-197 | nit | `internal/daemon/guard.go:162`, `run.go:625` | `--web-admin-unauthenticated` with a non-shared `--web-admin-source` (e.g. `172.30.32.2`) is accepted and does nothing. Still, it logs `fabricserver.web.admin_unauthenticated` saying every process that connects from the source is the admin "— every local process for a loopback address or one of this host's", which does not apply to this source. | Refuse the override when `sharedSource` returns "" ("not needed for a source only a proxy produces"), or warn only when the source is shared. |

## Checked, no finding

- **Reply cap (decision 33), Home Assistant on `/ws`.** `server_info` and
  the `start_listening` dump go through `SendReliable`. `largestReply`
  ratchets *before* the check, so a dump of any size goes (also with
  `server_info` still in flight) and leaves 2× its size behind it. Events
  are not counted. The limit is only reached by about 16 MiB of answers
  that the peer has not accepted while the kernel's send and receive
  buffers are full too. Home Assistant's concurrent command bursts send
  KiB-sized answers, so a slow Pi does not reach it. Inferred, not
  measured on a live install (as A says).
- **Race freedom.** `replyBytes`, `inflight` and `disposed` change only under
  `c.mu`. `terminateLocked` disposes and aborts asynchronously, as on the
  pinned-overflow path. The writer subtracts only for frames it popped, and
  its `defer` zeroes `replyBytes`. Keepalive pings do not enter `inflight`.
  `Close` disposes under the lock. `-race` was not run separately (B ran
  `make race` at `bba490d`).
- **`client/` on overflow.** `read` loops without blocking (events are
  dropped into a full channel, answers go to a 1-buffered channel), so the
  Go client does not stall into the cap. On a close, `fail` closes every
  pending channel and calls return `ErrClosed`.
- **Nesting cap and linear walk (decision 32).** The generated
  `protocol/schema/declaration.schema.json` nests at most **12** containers:
  `devices/[]/clusters/PushAvStreamTransport/initial/currentConnections/[]/transportOptions/triggerOptions/motionZones/[]`
  (a script over `$defs`, no cycles). That is well inside 32. A patch is
  capped from its own root. I traced the walk token by token: on
  duplicates it names the same object path as before, and only member
  names over 64 bytes are now cut (`protocol.Clip`). It returns nil on a
  token error, as before.
- **Start refusals (decision 31, token, runtime dir).** The add-on is
  unaffected. `script/run.sh:30-38` writes 64 hex digits. The sources are
  `172.30.32.2` (`:99-100`), which is the Supervisor's address, not an
  interface address of the host network (the gateway is `.1`). The add-on
  sets `FABRIC_SERVER_LISTEN`, so `DefaultListen` is not used. `deploy/`
  is unaffected: the systemd unit and the image set
  `FABRIC_SERVER_LISTEN`, `RuntimeDirectory` applies only to an explicit
  `unix:` path, and the image's `--health-check` goes through `apiToken`,
  so a short token fails the probe and the daemon alike. A stand-alone
  install with a hand-written token under 16 bytes, a same-host proxy on
  loopback, or an inherited `XDG_RUNTIME_DIR` is now refused. All three
  have "breaking for …" notes in `changelog.md:366-384`, in the inline
  form used elsewhere in Unreleased. `CheckListen` now also applies
  `CheckToken` (round 2), with one caller (`run.go:335`).
- **`remove_node` of a load-failed node (decision 34).** It answers
  `result: null` like the normal path. There is no `node_removed`
  (`refresh` → `applyLocked` with `old == nil && st == nil` returns, and
  the probe above saw no event). Home Assistant never holds such a node,
  because no `node_added` announced it, so it does not send this call.
  go-fabric `Registry.Forget` (`controller/client/registry.go:508-513` at
  v0.32.0) states "its rows and its peer go", as `docs/protocol.md:405-410`
  says. matterjs-server's `NodeNotExists` is cited as the verifier's fact
  note states (`ControllerCommandHandler.ts:2308-2311`).
- **503 for refused second `/bridge` clients.** It works as documented,
  apart from finding 190. The 503 body equals the frame's details. Logging
  is CAS-limited to one line per 10 s with `not_logged`.
- **`protocol.Clip` in logs.** `command`, `message_id` and `details` are
  cut on both halves. `/ws` clips after `loggedDetails`, so the existing
  redaction comes first. `/bridge` commands carry no credentials. No secret
  is quoted that was not quoted before.
- **Docs and changelog.** I checked every new line against the code; apart
  from 193, 194 and 196 they hold. The changelog's security lines say no
  more than the fix itself makes public. Decisions 35 and 36 are stated as
  upstream (go-fabric) with no workaround in code: `docs/protocol.md:623-627`
  and `docs/operations.md:664-670`. The issue numbers are missing (191).

## Claims vs code: reverts in the scratch tree (each restored)

| Implementer | Fix reverted | Test | Result |
| --- | --- | --- | --- |
| A | reply cap off (`conn.go` `SendReliable` check → `false &&`) | `protocol` `TestConnClosesOnReplyOverflow`; `bridgeapi` `TestStalledClientClosed` | **red**: `conn_test.go:240: more reply bytes in flight than the ceiling close the connection`; `bounds_test.go:193: timed out waiting for a client that reads no answer closed by the send path` |
| A | nesting cap off (`declare.go` `len(stack) == MaxNesting` → `false &&`) | `TestNestingCapped`, `TestDeclareDeepDocumentRefused` | **red**: `dupkeys_internal_test.go:131: depth 33: <nil>`; `bounds_test.go:74: a declaration nested 3000 deep: error 8 … unknown field "x"` |
| B | shared admin source rule off (`guard.go:179` → `false &&`) | `internal/daemon` `TestAdminSourceShared` | **red**: `gates_test.go:75/:90: --web-admin-source 127.0.0.1 starts, and a local process without any credential reads the API token from the pages` (also `::1`, mapped) |
| B | `remove_node` forget off (`cmd_node.go:96` → `false &&`) | `TestRemoveLoadFailedNode` | **red**: `loadfailed_test.go:150` NodeNotExists, `:155` still in the registry, `:162` back after a restart |
| B | token minimum off (`transport.go:261` → `false &&`) | `TestCheckToken`; `TestTokenRules` | **red**: `transport_test.go:79: token "x" passes`; `gates_test.go:164: --token "x" on every interface: <nil>`, `:176` one-byte token file |

## Standing guards, `-count=10` (scratch tree at `ba6e1b7`)

All green: exit 0 for each of amd64 `protocol`, `bridgeapi`, `controllerapi`
and `internal/daemon`, and for `GOARCH=386` `protocol`, `bridgeapi` and
`controllerapi`.
The runs covered `TestConnClosesOnReplyOverflow`, `TestConnReplyCeilingRatchets`,
`TestClip`, `TestCheckToken`, `TestDefaultListenRefusesSharedRuntimeDir`,
`TestStalledClientClosed`, `TestRefusalsInProgressCapped`, both
`TestNoGoroutineLeakPerClient`, `TestUniqueKeysLinear` (allocation-based,
not time-based), `TestNestingCapped`, `TestSetRightAfterCommissioning`, both
`TestRefusedRequestLogBounded`, `TestDeclareDeepDocumentRefused`,
`TestRemoveLoadFailedNode`, `TestAdminSourceShared`,
`TestProxySourceSharedRebinding`, `TestTokenRules` and
`TestWholeDaemonStalledPeers` (amd64 only).
Not run: `internal/daemon` on 386, and full `make` guards (B ran the set at
`bba490d`; `docker`/`addon-image` were skipped there for disk, and here too).
