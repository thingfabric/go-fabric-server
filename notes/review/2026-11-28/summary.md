# Whole-codebase review, November 2026 — final summary

No release and no tag (decision 10, the owner's rule): every fix sits in
the unreleased `0.11.0`. The plan is `README.md`, the owner's decisions
1–72 are `decisions.md`, each phase's rows are its register.

## Phases

| Phase | PR, merge | Rows (high/medium/low/note) | Closing | Pre-merge (blocker/should-fix/nit) |
| --- | --- | --- | --- | --- |
| 0 | #90 `fc967a5` | 33 (1/5/11/16) | 28 fixed, 2 accepted (#84, #85, fixed later in phase 4 run 1), 3 corrected | 0/5/6 |
| lift | #91 `1f499e2` | | | |
| 1 | #92 `4c76397` | 45 (1/2/18/24), 3 struck | 43 fixed, 2 upstream (go-fabric#664, #666) | 0/1/6 |
| 2 | #99 `9098388` | 14 (0/3/7/4) | 11 fixed, 3 upstream (go-fabric#668, #669), fixed at the v0.33.0 lift | 0/2/6 |
| 3 | #102 `5fc3742`, #103 `b27f1fb` | 46 (0/6/22/18), 1 struck | 44 fixed, 1 accepted (sup-53), conc-144 carried | 1/0/5 (+1 low) |
| lift | #104 `fe322ae` (go-fabric v0.33.0) | | | |
| 4 run 1 | #108 `08072b3` | 29 (0/1/13/15), 2 struck | 27 fixed, 2 upstream (conc-42 go-fabric#676, adpt-43 go-fabric#679) | 1/4/5 |
| 4 run 2 | the run-2 pull request (`review/p4-r2`) | 28 (0/1/13/14), 1 struck | 26 fixed, 1 accepted (conc-360, decision 67), 1 upstream (bound-341, go-fabric#694) | two focused re-checks: rows 360–365, 380–382 |
| total | | 195 (2/18/84/91) | | |

Run 2's one medium, SR-P4-seal-201 (the add-on's second key rotation could
rename over the only key of a disabled half's stores), is fixed by decision
68 (the add-on performs the rotation and refuses while
`seal.key.previous` exists). Two re-checks after the fix wave found no high
or medium; the second caught one irreversible case in the wave's own fix
(seal-380, fixed in round 5), and the coordinator's read stopped a round-3
fix that would have deleted every bridge store when `nodes.json` was
missing (`c8ab800`, reverted by decision 72's tombstones).

## Upstream

- go-fabric#674 and #676 (closed by #677) and #679 (closed by #681) are
  merged on go-fabric main, **not in a tag** (newest `v0.33.0`).
- go-fabric#694 (a batch's commit is quadratic in its device count) is
  open.

## Follow-ups

- go-fabric-server #106 (conc-42's lift) and #109 (bound-341's lift), open.
- The s6-overlay note (cfg-116: `kill -s TERM --` under busybox ash) is
  drafted in `phase-4-r1-fix-B.md`, not filed.
- OTA as a bundle of its own (decision 28).
- Native systemd credentials (`$CREDENTIALS_DIRECTORY`,
  `LoadCredentialEncrypted=`) as a concept of its own (decision 69).
- Read the first CI runs of the `:latest` steps (sup-09).

## The next lift

go-fabric main is past `v0.33.0`; the next tag's lift carries:

- server #106;
- removing decision 48's `internal/arch` exception, after re-reading
  `bridgeapi`'s `cluster/spec` uses (main splits out `cluster/specserver`,
  #683/#691);
- removing the `invalidPasscode` heuristic in favour of #681's typed check
  (SR-P4-err-241);
- migrating every deprecated identifier (#688 removes them; the lift
  breaks without it);
- server #109 once go-fabric#694 is fixed.

## Done (README "Done", checked)

- **Every finding down to note has a closing status**: met — no row is
  open in any register; phase 3's conc-144 became upstream in run 1
  (go-fabric#676, server #106).
- **One standing guard per defect class**: met, with the exceptions on
  record — docs against code is review-only (the pre-merge read); the
  guards of #106 and #109 wait for their lifts; cfg-205's recipe was a
  one-time root run (`phase-4-r2-cfg205-root-run.md`); sup-09's guard runs
  in CI only.
- **A convergence run with no new high or medium**: met through decision
  66 — run 2 found one medium (seal-201); instead of a full run 3 the owner
  chose a focused re-check, and both re-checks found no high or medium.
  Rounds 5 (`1b62489`, seal-380) and 6 (race flakes, tests only) had no
  separate re-check; the coordinator read round 5's removal path, and the
  full local guard set ran on the final tree.
- **The held-back rows published with the pull request that carries their
  fix**: met when the run-2 pull request merges (the ten run-2 reports are
  in this directory).
