# Phase 0 — register

Baseline `8c76dbe` (origin/main, #89). Units: E, the mechanical evidence
and fuzz targets (`phase-0-evidence.md`, rows 01–29); T, the threat model
(`threat-model.md`, rows 30–79); the verifier (`phase-0-verify.md`, its
own rows 80–99). The owner's decisions 16–24 (`decisions.md`) set the
fixes; decision 20 put every low and note into this wave. Implementers: A
(listeners, token, daemon, add-on, docs), B (bridge and controller halves,
CI). The pre-merge read is in `phase-0-premerge.md`.

Counts: 1 high, 5 medium, 11 low, 16 note (33 rows). 28 fixed,
2 accepted (decision 11), 3 corrected in the notes. The threat model and
the verification were held until this pull request; they are published
with it.

## Register

| ID | Sev. | Status | Where |
| --- | --- | --- | --- |
| SR-P0-auth-30 | high | fixed: an API token is required, kept in a file the daemon creates (`--token-file`); the add-on creates it under `/data` and copies it into its config folder (decisions 16, 22) | `8301b16`, `41b19b7` |
| SR-P0-auth-31 | medium | fixed: `/bridge` needs the same token; `--bridge` on a TCP listener without a token is refused (decisions 16, 23) | `8301b16` |
| SR-P0-web-40 | medium | fixed: Host allowlist on a TCP listener without a token, every route, `--listen-allowed-hosts` (decision 17) | `cdcd518`, `8301b16` |
| SR-P0-auth-32 | medium | fixed: `--web-admin` with a non-loopback `--web` is refused unless `--web-admin-beyond-loopback` (decision 18) | `8301b16` |
| SR-P0-cfg-45 | medium | fixed: the bridge passcode is drawn once and kept in `bridge-credentials.json`; `--bridge-passcode` overrides; B27 amended (decision 19) | `8301b16` |
| SR-P0-cfg-46 | medium | fixed with cfg-45: the add-on needs no option | `8301b16` |
| SR-P0-auth-33 | low | fixed: no `/tmp` fallback for the default socket; a chmod error stops the start | `cdcd518`, `8301b16` |
| SR-P0-auth-34 | low | fixed (docs): plain HTTP, a TLS proxy or tunnel, header before `?token=` | `8301b16` |
| SR-P0-auth-35 | low | fixed: the add-on's pages bind `172.30.32.1` when present; owner's live check with Ingress | `8301b16` |
| SR-P0-cfg-47 | low | fixed: start warning for development trust and the test DCL, and which flag wins | `8301b16` |
| SR-P0-seal-55 | low | accepted: #85 rated, not folded (decision 11) | — |
| SR-P0-seal-56 | low | accepted: #84 rated, not folded (decision 11) | — |
| SR-P0-seal-57 | low | fixed: storage directory 0700 (tightened or refused), atomic writes through a fresh temporary file, synced, directory synced (`nodes.json`, `bridge-credentials.json`, `server.json`) | `8301b16`, `95e459b` |
| SR-P0-bound-65 | low | fixed: `ReadTimeout` 30 s, `IdleTimeout` 120 s on both servers; hijacked connections unaffected | `8301b16` |
| SR-P0-bound-67 | low | fixed: a declaration takes at most 8192 devices, a key at most 256 bytes | `0c936df` |
| SR-P0-test-01 | low | fixed: the constants are typed; `GOARCH=386 go test ./...` green | `4b9b8ca` |
| SR-P0-sup-01 | low | fixed: CI job `test (386)` and `make test-386`; required check on the owner's settings call (decision 21) | `71cdfac` |
| SR-P0-auth-36 | note | fixed: `--web-admin` with `--web-admin-source` is refused | `8301b16` |
| SR-P0-seal-58 | note | fixed: a key file inside `--storage-path` is refused; a foreign owner is logged | `8301b16` |
| SR-P0-leak-60 | note | fixed: the Bluetooth proxies come from the environment, not the command line | `8301b16` |
| SR-P0-cfg-48 | note | fixed (docs): root and no AppArmor profile documented with the reason | `8301b16` |
| SR-P0-bound-66 | note | fixed: at most 32 concurrent `/ws` clients by default (`--max-connections`), 503 beyond | `fd3f535`, `8301b16` |
| SR-P0-cite-70 | note | corrected in the plan | `637af88` |
| SR-P0-test-02 | note | fixed: floors raised to the measured values minus two points (`internal/daemon` at its floor after the wave) | `095e95d` |
| SR-P0-doc-01 | note | corrected in the plan (the release workflow checks the tag against `internal/version`) | `637af88` |
| SR-P0-sup-02 | note | fixed: `ARG BUILD_FROM` has a default; the bases are pinned by digest (amd64, aarch64); the add-on drops armv7 (decision 24); Dependabot cannot track an `ARG` base, the bump stays manual | `8301b16`, `53d66f4`, `41b19b7` |
| SR-P0-err-01 | note | fixed: a stored Thread dataset that is not one is logged, and a commissioning naming it is refused | `de9e944` |
| SR-P0-auth-01 | note | fixed: the `Bearer` scheme is matched without regard to case | `cdcd518` |
| SR-P0-auth-80 | note | fixed: after the bind, a tokenless TCP listener on a non-loopback address is refused | `cdcd518` |
| SR-P0-err-81 | note | fixed: an existing socket is dialled first; a live one refuses the start | `cdcd518` |
| SR-P0-leak-83 | note | fixed: the refusal frame names no holder; the holder goes to the log | `22a2084` |
| SR-P0-doc-84 | note | fixed (docs): `--token` does not cover the pages | `8301b16` |
| SR-P0-cite-86 | note | corrected in `threat-model.md` §2.4 before publication | this pull request |

## Pre-merge read (`phase-0-premerge.md`: 0 blocker, 5 should-fix, 6 nit)

| ID | Sev. | Status | Where |
| --- | --- | --- | --- |
| P0-PM-01 | should-fix | fixed: the update path is Add integration → Matter → No → the new URL (core's flow updates the existing entry); removing the entry is warned against | `4b9515c` |
| P0-PM-02 | should-fix | fixed: `FABRIC_SERVER_BLUETOOTH_PROXY` is split by line | `5955d1f` |
| P0-PM-03 | should-fix | fixed: the API listener (live socket, bound address) opens before the stores and the controller | `5955d1f` |
| P0-PM-04 | should-fix | fixed: error-path tests; `internal/daemon` 85.4 against its floor of 84 | `5955d1f` |
| P0-PM-05 | should-fix | fixed: the documented bridge examples pass a token file | `4b9515c` |
| P0-PM-06 | nit | fixed: map type `app_config` (known to the Supervisor since 2026.06.0, measured on its tags); docs name `app_configs/<slug>/` and the older `addon_configs/` | `4b9515c` |
| P0-PM-07 | nit | fixed: Winsock's refused connect counts as a stale socket | `5955d1f` |
| P0-PM-08 | nit | accepted: the window between the refused dial and the remove is narrow; code comment | `5955d1f` |
| P0-PM-09 | nit | fixed: a token file created meanwhile is read, not refused | `5955d1f` |
| P0-PM-10 | nit | fixed: the pages' bound address is checked after the bind with `--web-admin` | `5955d1f` |
| P0-PM-11 | nit | fixed: `run.sh` checks the token is 64 hex digits and stops the add-on otherwise | `4b9515c` |

## Standing guards added

`make fuzz-smoke` runs 14 targets (8 new, `1764283`); `make test-386` and
the CI job `test (386)`; the coverage floors raised.

## Carried

- **Owner's live checks** (decision 13), before the next release: the
  Supervisor accepts the `addon_config` map and the copy appears under
  `addon_configs/<slug>/`; the pages answer through Ingress on the
  `172.30.32.1` bind; Home Assistant's Matter config flow keeps `?token=`;
  the one-time URL update on upgrade.
- thingfabric/go-fabric-ui#100: admin-only host secrets on the pages; the
  server then shows the API URL there.
- Token rotation needs the host shell (delete `/data/api_token`, restart);
  rotation from the config folder would be a new decision.
- A future OTA upload route loses `?token=` in matter-python-client 1.5.5
  (`connection.py:147-153` rebuilds that URL without the query).
- A start reading the token file before a concurrent first start has
  written it is refused as empty (P0-PM-09's remaining window).
- The add-on's map type `app_config` needs Supervisor 2026.06.0 or later.
- Phase 2 (X1–X3) turns the threat model's probe list (§6) into failing
  tests where the fixes above do not already cover them.
