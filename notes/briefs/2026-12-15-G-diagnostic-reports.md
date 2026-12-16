# Brief — wave G: diagnostic reports (go-fabric concept v14 §H, §I.6)

**Model:** Opus. Branch `feat/diagnostic-reports` from `origin/main`
(`92d0e7f`). Draft pull request; CI runs the guards.

Sources: go-fabric `docs/concept-v14-pairing-report.md` §H, §I.6;
go-fabric v0.41.0 `diagreport/`, `node/diagreport.go`,
`controller/diagreport_keep.go`, `docs/guides/diagnostic-reports.md`,
CHANGELOG 0.39.0–0.41.0; go-fabric-ui v0.24.1 changelog and
`docs/contract.md` §Diagnostic reports; go-ha2fabric `internal/config`
(ISSUE_URL), `docs/operations.md` §Diagnostic reports,
`nodes.RemoveFiles`.

1. Bump go-fabric, `ble/bluez`, `ble/esphome`, `wifi/wpasupplicant`
   v0.41.0 and go-fabric-ui v0.24.1; migrate breaks; Go to the current
   patch.
2. Diagnostic reports over `/ws` and `/bridge`, generic over `Kind`, both
   roles: list, get (public/full, JSON/Markdown), diagnose on demand, a
   push event; additive only (matterjs-server and the python client stay
   compatible); `docs/protocol.md`.
3. The server's own kind `server`: protocol versions, WebSocket drops and
   abnormal closes, connected consumers and their versions; no secrets,
   addresses hashed in the public variant.
4. `--issue-url` / `FABRIC_SERVER_ISSUE_URL` / add-on `issue_url` into
   go-fabric-ui's `Options.IssueURL`, validated as go-ha2fabric does.
5. Remove `<store>.lock` (and `.pid`) where the server deletes a node's
   store.
6. Tests, `changelog.md`, docs.

Decisions are taken by the implementer and recorded in the pull request's
"Decisions taken"; only critical ones come back as questions.
