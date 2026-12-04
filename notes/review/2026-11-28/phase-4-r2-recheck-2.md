# Phase 4 run 2 — second re-check (pre-merge read of rounds 3 and 4)

**Model:** Opus. Scope: `git diff 2a542a0 430d57f -- . ':!notes'` (A's
rounds 3 and 4, rows SR-P4-360..365; `c8ab800` reverted by `430d57f` per
decision 72). Scratch tree `$HOME/.cache/server-p4r2/r2/tree` at `430d57f`
(removed when done); probes kept in `$HOME/.cache/server-p4r2/r2/probes/`.
No docker, no commits.

## Priority 1 — the tombstone design (decision 72)

Code read: `internal/daemon/registry.go` (load `:145-163`, Create `:351-372`,
Delete `:446-462`, `tombstone`/`clearTombstone`/`removeRecorded`
`:474-517`, `finishRemovals` `:527-539`, `unnamedStores` `:545-562`,
`allocKey` `:632`), `run.go:633-641`, `sealkey.go:308-335` (`unproven`).

| Case | Result | How |
| --- | --- | --- |
| `nodes.json` missing | nothing removed; each store `unnamed_store` + `previous_kept` | A's `TestStoresKeptWithoutNodesJSON` (bites, below) |
| `nodes.json` sealed under a wrong key / previous key not given | start refused in `unseal` before any removal (`registry.go:170-187`, `sealfile.Open`) | read |
| `nodes.json` under the previous key | opened, resealed by `sealAtRest`, then `finishRemovals` — in that order (`run.go:629-636`) | read |
| crash between Delete's save and the removal | tombstone durable (one save with the entry's removal); next start removes, clears | A's `TestDeleteLeavesTombstoneWhenRemovalFails` |
| crash between removal and clear | next start: `removeStore` finds nothing (`ErrNotExist` ignored, `:587-596`), tombstone cleared | read |
| tombstone for a key whose file was never created | cleared, nothing else touched; an unrelated `bridge-other.db` kept and listed unnamed | **measured** `TestR2TombstoneNeverCreated`: `after: {"nodes": []} other kept=true unnamed=[bridge-other.db]` |
| Create rollback (start failed / save failed) | only via `removeRecorded` (tombstone → files → clear); a failing tombstone save leaves the file (unnamed, kept) — fail closed | read; **no test covers it** (row 381) |
| stranded Create | tombstone if that save works; else the file stays unnamed | read; **no test** (row 381) |
| key reuse while a tombstone is pending | `allocKey` skips tombstoned keys (`:632`); without that skip a partly failed removal (`-wal` left) hands the key out again, nodes.json then names it as entry and tombstone and the **next start is refused** | **measured** `TestR2TombstonedKeyNotReused` green at HEAD, red with the skip reverted (`removing "kitchen" is no removable node key`); **no test of A's covers it** (row 381) |
| an **older** `nodes.json` copy holding a tombstone, the key reused since | the stale tombstone removes the **new** node's store at the next start — irreversible, and the docs say such a file is kept | **measured** `TestR2StaleTombstoneKeyReuse`: `reused key: kitchen` … `new node's store after restoring the older nodes.json alone: removed=true` → **SR-P4-seal-380** |
| a tombstoned store whose removal fails at start, during a rotation | still keeps the previous key: `unproven` lists every `*.db` that did not open (`sealkey.go:315-321`), not only named ones | read — fail closed |
| order vs key proof and node starts | `finishRemovals` after the default store opened and `sealAtRest` (`run.go:629-636`), before `startAll` and before `serveWeb` (no concurrent Create/Delete); with `--bridge` off nothing is removed | read |
| backwards compatibility | old file (no `removing`) loads; empty list omitted (`omitempty`); older daemon ignores the field (plain `json.Unmarshal`) and drops tombstones on its next save → files left unnamed, kept (safe side) | A's `TestRegistryLoadsWithoutTombstones`; read |

The default store (`bridge.db`, `nodes.go:51-57`) and
`bridge-credentials.json` are outside `bridge-<key>.db`; a tombstone holds
no separator, so no path leaves `--storage-path`.

**Verdict:** no path removes a file **no** durable tombstone names; the
one residual is a tombstone that is durable but **stale** (row 380).

## Priority 2

- **wire-362** (`cmd_commission.go:527-553`): correct for the usual case
  (round 1 finds the filter's device without the address → round 2 →
  answered; ≈ 4 s, measured 2 rounds). Edge: when round 2 finds nothing
  the loop goes on until a round answers or the window ends, while the
  comment (`:519` "or the one before") and the docs ("after one more
  2-second round", `protocol.md:456`, `by_design.md:86`, `changelog.md:98`)
  read as if `seen` were answered then → **SR-P4-wire-382** (nit). Timing
  in the test by counting `Discover` rounds: sound, not wall-clock flaky.
- **conc-360 threshold**: **measured** with a real `declare` in a slot
  (probe `TestR2LaneWithDeclareInSlot`): `77 … answered=true`,
  `78 … answered=true`, `79 … answered=false`, `80 … false`. The docs'
  "79 or more parks" (`protocol.md`, `bridgeapi/conn.go:43-47`) and the
  changelog's "up to 78" match the code.
- **test-361**: `(awk failed)` is the one marker; awk's `exit 2` on an
  unrecognised line still runs `END` and fails the `$(…)`, so the marker is
  appended and the script exits 2. Fails closed; the bite reproduces.
- **doc-363 / doc-364**: texts match (fe80::/10 here vs matterjs-server's
  string prefix `fe80`; "except as a refusal of the add-on says", the three
  steps named match `run.sh`'s refusals). DOCS `:186-194` and
  `operations.md:166-180` match the code except the "older copy … kept"
  clause (row 380).

## Priority 3 — bite table (each part reverted alone)

| Claim | Reverted | Result |
| --- | --- | --- |
| wire-362 fallback | `if seen != nil { return found, nil }` dropped | red: `commissioned after 30 search rounds (1m0.213s), want 2` |
| wire-362 fe80 | link-local check disabled | red: `fe80::99: … 2 search rounds (4.226s), want 1` |
| test-361 | `(awk failed)` dropped from the grep | red: `status 1, want 2` (both fixtures) |
| seal-365 T1 | unnamed stores removed in Run | red `TestStoresKeptWithoutNodesJSON` |
| seal-365 T2 | `seal.keep` for unnamed | red `TestUnnamedStoreNamedInTheReason` |
| seal-365 T3 | `reg.finishRemovals()` call | red `TestTombstoneFinishedAtStart` |
| seal-365 T4 | Delete without the tombstone in its save | red `TestDeleteLeavesTombstoneWhenRemovalFails` |
| seal-365 T5 | load requiring the field | red `TestRegistryLoadsWithoutTombstones` |
| seal-365 T6 | tombstone validation | red (same test, `removing [""]`) |
| (unclaimed) Delete's `clearTombstone` | dropped | red `TestRunRegistry` (`daemon_test.go:334`) |
| (unclaimed) `allocKey` tombstone skip | dropped | **green** (whole `internal/daemon`) → row 381 |
| (unclaimed) Create rollback `removeRecorded` → `removeStore` | | **green** → row 381 |
| (unclaimed) stranded `tombstone` | dropped | **green** → row 381 |

All of A's claimed bites reproduce. No failed claimed bite.

## New rows

| ID | Severity | Where (`430d57f`) | Finding | Evidence | Fix |
| --- | --- | --- | --- | --- | --- |
| SR-P4-seal-380 | **low** (should-fix) | `registry.go:527-539`, `:632`; `docs/operations.md:171-174`; `addon/DOCS.md:190-193` | A tombstone is bound to the key only. An older `nodes.json` copy taken while a removal was pending (failed removal or crash window) still holds it after the key was cleared and reused; restoring that copy alone makes the start remove the **new** node's store (its fabrics), irreversibly. The docs say a store left unnamed by "a `nodes.json` … replaced by an older copy" / "restoring only part of a backup" is kept. Needs a pending tombstone at copy time, a reuse of the same label, and a stand-alone partial restore (the add-on's own restore is whole `/data`) | **measured** `TestR2StaleTombstoneKeyReuse` (`removed=true`) | Bind the tombstone to the removal, e.g. `{"key","at"}` and remove only files not modified after `at` (the node is stopped before the save), else log them unnamed; or never reuse a key a tombstone named until the next clean start and state the residual in both docs ("restore `nodes.json` only together with the `bridge-*.db` files") |
| SR-P4-test-381 | nit | `registry.go:354`, `:366`, `:369`, `:632` | Three load-bearing parts of the tombstone shape have no guard: `allocKey`'s skip (without it a partly failed removal makes the next start refuse), the Create-rollback `removeRecorded` (the lifecycle test start writes no store file, so `removeRecorded` records nothing), the stranded tombstone | **measured** (mutations green; the probe `TestR2TombstonedKeyNotReused` bites the skip) | Add the probe as a test; a rollback test whose start writes `bridge-<key>.db` and fails, asserting the tombstone is cleared and the file gone |
| SR-P4-wire-382 | nit | `cmd_commission.go:516-521`, `:542-548`; `protocol.md:456`; `by_design.md:86`; `changelog.md:98` | When the second round finds nothing, the search goes on to the window's end (or the next answer) instead of answering the first round's device; the comment's "(or the one before)" and the docs' "after one more 2-second round" describe the intent, not that case | read | `if seen != nil { return cmp.Or-like: found if any, else seen }`, or word the docs "after the next round that answers" |

## Convergence verdict

No high or medium open. Rows from the delta: one low (SR-P4-seal-380),
two nits (381, 382). All claimed bites of rounds 3 and 4 reproduce. Phase 4
can close after the wave once 380 is fixed or accepted with the docs
corrected (its docs sentence is currently wrong for the stale-tombstone
case); 381 and 382 can ride along or go to the follow-up.
