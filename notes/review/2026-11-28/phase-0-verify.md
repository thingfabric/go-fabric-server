# Phase 0, verifier (held)

Brief `notes/briefs/2026-12-02-p0-verify.md`. Code at baseline `8c76dbe`
(read with `git show 8c76dbe:<path>`; production code unchanged on
`review/p0`, only test files and notes added). Pins from the module
cache: go-fabric `v0.29.0` (`gf:`), go-fabric-ui `v0.16.0` (`ui:`),
coder/websocket `v1.8.15` (`ws:`), Go 1.27.4 (`go:`), matter-python-client
`1.5.5` from the compat venv (`py:` =
`matter_server/client/connection.py`). Reports verified: unit T
`held/threat-model.md`, unit E `notes/review/2026-11-28/phase-0-evidence.md`.

**This file is held** (`held/`, git-excluded) like the threat model.

## Probes

Run in a throwaway copy of `8c76dbe` (`git archive`) under
`$HOME/.cache/server-verify/src`: a block inserted into the copy of
`internal/daemon/multinode_test.go` (`TestTwoNodes`'s fabrictest site:
real `controllerapi.Server`, default bridge half, `muxRoutes(api,
routes, "", "test")` — the tokenless listener — and the pages with
`Config{WebAdmin: true}`). `go test -count=1 -run '^TestTwoNodes$' -v
./internal/daemon/`, exit 0. Output verbatim:

```
PROBE web-40 /ws Host=evil.example:5580 Origin=http://evil.example:5580: status=101 err=<nil>
PROBE web-40 /ws first frame: {"fabric_id":5023359836966399627,"compressed_fabric_id":529366927119083360,"fabric_index":1,"schema_version":14,"min_sup (err <nil>)
PROBE web-40 /ws get_nodes answer: {"message_id":"p1","result":[]} (err <nil>)
PROBE control /ws real Host, Origin=http://evil.example:5580: status=403 err=failed to WebSocket dial: expected handshake response status code 101 but got 403
PROBE web-40 GET /health Host=evil.example:5580: 200
PROBE web-40 GET /metrics Host=evil.example:5580: 200
PROBE auth-31 attacker pairing_codes: qr="MT:-24J0AFN00KA0648G00" manual="34970112332" err=<nil>
PROBE auth-31 real client after attacker: err=error 200: the bridge half has a client: bridge1 from 127.0.0.1:41100 since 2026-12-02T20:56:40Z; one bridge client at a time
PROBE web-40 /bridge Host=evil.example:5580 Origin=http://evil.example:5580: status=101 err=<nil>
PROBE auth-32 GET status Host=192.168.1.10:8080: 200 csrf_token len=32
PROBE auth-32 POST /nodes Host=192.168.1.10:8080 with that token: 201
```

`34970112332` is the well-known manual code of passcode `20202021`,
discriminator 3840 (the default node's defaults). Second probe:
`GOARCH=386 go test -count=1 -run '^$' ./controllerapi/` on the copy:

```
controllerapi/redact_internal_test.go:127:71: cannot use 0xFFF1FC00 (untyped int constant 4294048768) as int value in map literal (overflows)
FAIL	thingfabric.dev/go-fabric-server/controllerapi [build failed]
```

## Highs and mediums

| ID | Unit sev. | Verdict | Evidence | Fix shape | Owner decision |
| --- | --- | --- | --- | --- | --- |
| SR-P0-auth-30 | high | **confirmed, high** | `script/run.sh:14-16` (`127.0.0.1:<port>`, no token export); `addon/config.yaml:33` (`host_network: true`); `protocol/transport.go:120-125` (loopback passes `CheckListen`), `:131-134` (empty token returns `h` unwrapped); `internal/daemon/http.go:117` (every route behind that one wrapper). Probe: a client with no credential gets `server_info` and answers to `get_nodes` on the tokenless mux. The dispatch reach (`controllerapi/dispatch.go:47-97`) and `open_commissioning_window` (`cmd_node.go:447-477`) as T reads them | (a) the add-on draws a random token under `/data` on first start, exports `FABRIC_SERVER_TOKEN`, `DOCS.md` gives `ws://localhost:5580/ws?token=<t>` and the pages show it to the admin. Client side checked: `py:93-99`, `:143-145` hand the URL verbatim to aiohttp `ws_connect` (the query survives; no `Origin` sent); but `py:147-153` (`ota_upload_url`) rebuilds the URL with an empty query, so a future `/ota-upload` route would lose a `?token=` (today `initiate_ota_upload` is not served, `docs/protocol.md:126`) — the fix should keep that route answerable (header or a per-upload id). Whether Home Assistant's config flow accepts a query in the URL is not read (X1 probe 2). Stand-alone: `docs/operations.md:389-390` must stop saying loopback is safe; recommend the Unix socket (the python client takes `unix://`, `py:45-47`, `:64-68`) in a 0700 directory, or a token | **yes** (add-on surface and the URL the user enters) |
| SR-P0-auth-31 | medium | **confirmed, medium** | `bridgeapi/api.go:213` (accept, no credential), `:224-233` (first comer holds the slot), `:241-245` (refusal names holder id, remote, time); `bridgeapi/commands.go:614-620` (`pairing_codes`). Probe: an unauthenticated first client reads `manual="34970112332"`; the real client then gets "the bridge half has a client … one bridge client at a time" | One listener token (auth-30's) covers `/bridge` in the add-on. For the stand-alone tokenless TCP listener: refuse `--bridge` unless a token is set or the listener is a Unix socket — simpler than a second `--bridge-token`, one credential per listener. Drop the holder's remote address from the refusal frame (SR-P0-leak-83) | **yes** (fold into auth-30's wizard step) |
| SR-P0-web-40 | medium | **confirmed, medium** | `controllerapi/api.go:361`, `bridgeapi/api.go:213` (`websocket.Accept(w, r, nil)`); `ws:accept.go:116-126` (origin check unless `InsecureSkipVerify`), `:228-241` (no `Origin` passes; `Origin` host equal to `r.Host` passes); nothing reads `Host` (`internal/daemon/http.go:57-117`). Probe: `Host: evil.example:5580` + `Origin: http://evil.example:5580` → 101 on `/ws` and `/bridge`, `get_nodes` answered; `/health`, `/metrics` 200 under that Host; control: the same Origin with the real Host → 403. `docs/operations.md:397-399` states the opposite. Rating holds: server side measured, browser defences (Local Network Access, pinning) not read | A Host allowlist on a tokenless TCP listener — loopback IP literals, `localhost`, `*.localhost`, plus a flag for more names (as `--web-allowed-hosts`) — answering 403 before the mux, on every route. That alone defeats rebinding (the rebound Host is the attacker's name); T's second half (refuse any `Origin`) adds nothing against rebinding once Host is checked (a page's Origin then can only equal a loopback host:port it is served from, i.e. this listener) and would break a future browser client, so leave it out. Correct the docs | **yes** (a client using another name for a tokenless listener, e.g. Debian's `127.0.1.1` hostname, is refused) — recommendation: Host allowlist only |
| SR-P0-auth-32 | medium | **confirmed, medium** | `internal/daemon/web.go:143-144` (`--web-admin` → `Admin` nil, token mode), `:169` (binds `c.Web` as given); `ui:fabricui/handler.go:340-344` (per-process token), `ui:fabricui/handlers_node.go:151` (`CSRFToken: h.token` on the open status route), `ui:fabricui/handler.go:776-783` (`isAdmin` in token mode = that token only); name rules admit any IP literal. Probe: Host `192.168.1.10:8080` → status 200 with a 32-char `csrf_token`, then `POST /nodes` with it → 201. Nothing warns (`run.go:205-206`); docs `operations.md:526-528` silent | Refuse `--web-admin` when `--web` is not loopback unless `--web-admin-source` is set or an explicit `--web-admin-insecure` (name to be chosen) is given; say in `docs/operations.md` that the pages are plain HTTP and that `--token` does not cover them (SR-P0-doc-84) | **yes** (a start that worked is refused) |
| SR-P0-cfg-45 | medium | **confirmed, medium** | `internal/daemon/run.go:181` (default 20202021), `:565-570` (no `WindowOnDemand`); `internal/daemon/noderadio.go:83-85` (refused only with the BLE adapter); `docs/by_design.md:198-204` (B27, an owner decision of 2026-11-13). T's open question (window lifetime) settled: `gf:node/node.go:1529-1536` opens the own window at every start while no fabric; `gf:bridge/commissioning_window.go:508-512`, `:536-543` — timeout 0 means **48 h** while uncommissioned; `gf:node/commissioning.go:506-524` reopens it when the last fabric goes. Probe: the default node's manual code is the public `34970112332`. Reach: `FABRIC_SERVER_BRIDGE_LISTEN=":<port>"` (`script/run.sh:24`), every interface | (a) a random passcode drawn once with `node.NewCommissioningCredentials` and kept beside the store (as `registry.go:445-459`), `--bridge-passcode` an override, the pages show it to the admin; (b) refuse the default without an opt-in; (c) warn only. Also possible: `WindowOnDemand` and an admin action to open the window — a larger change, not needed with (a). Reopens B27 | **yes** (reopens owner decision B27) |
| SR-P0-cfg-46 | medium | **confirmed, medium** (same root as cfg-45) | `addon/config.yaml:49-80` (no passcode option; `bridge: false` default at `:54`), `script/run.sh:22-24`, `addon/DOCS.md:30-32` (silent) | Solved by cfg-45 (a) with no add-on option; else an option without default refused when public | **yes** (one wizard step with cfg-45) |

## Sample of the lows and notes

T: 5 of 15 (bound-65, seal-57, auth-33 as the brief names, plus auth-36,
cite-70). E: 3 of 7 (test-01, doc-01 as named, plus auth-01).

| ID | Unit sev. | Verdict | Evidence |
| --- | --- | --- | --- |
| SR-P0-bound-65 | low | confirmed, low | `run.go:467`, `web.go:173` set `ReadHeaderTimeout` only; `go:net/http/server.go:2187-2191` (keep-alive wait: `idleTimeout()` or no deadline), `:3772-3777` (`IdleTimeout` else `ReadTimeout`, both 0); `http.Error` keeps the connection alive. Read, not probed |
| SR-P0-seal-57 | low | confirmed, low, with a nuance | `run.go:272` (`MkdirAll` 0700, no check of an existing dir); `controllerapi/settings.go:103-107`, `internal/daemon/registry.go:339-346` (fixed `.tmp`, `os.WriteFile`, `Rename`, no `Sync`); `deploy/Dockerfile:32`, `:37` (`/data` from `mkdir -p`, chowned nonroot — 0755 under the usual umask, not writable by others, so the planted-file half needs a misconfigured directory; the durability half and the docs' "created with mode 0700" (`docs/operations.md:230`) stand) |
| SR-P0-auth-33 | low | confirmed, low, with a nuance | `protocol/transport.go:48-54` (`os.TempDir()` fallback), `:101-104` (removes a socket only), `:111-113` (chmod after bind, **its error ignored** — `_ = os.Chmod`, not named by T). In a sticky `/tmp` the daemon cannot unlink another user's pre-bound socket, so its start fails with "address in use" (denial) and clients reach the impostor only while the daemon is down. Kernel behaviour, inferred |
| SR-P0-auth-36 | note | confirmed, note | `web.go:136-144`: `--web-admin-source` checked first, `--web-admin` ignored without a word |
| SR-P0-cite-70 | note | confirmed | `run.go:467` is the API `http.Server` at `8c76dbe` |
| SR-P0-test-01 | low | confirmed, low | probe above (`GOARCH=386`, `redact_internal_test.go:127`) |
| SR-P0-doc-01 | note | confirmed, note; fix narrowed | `Makefile:115-119` compares version, add-on and the changelog section only. The release is tag-only (`.github/workflows/release.yml:9-12`) and checks tag == `internal/version` (`:44-47`), so the phase-3 follow-up E names is already answered: no `version-check` change, only the plan's row |
| SR-P0-auth-01 | note | confirmed, note | `protocol/transport.go:138` (`strings.HasPrefix(a, "Bearer ")`, case-sensitive; fails closed to the query) |

Side correction to T (no row of its own, for T's text): section 2.4 calls
the PBKDF salt a constant of the node's window (`run.go:569`,
`:494-500`); the code's own comment at `run.go:494-499` says the salt has
answered no commissioning window since go-fabric v0.25.0 (kept for
`Config.Validate`). It does not change cfg-45 (the passcode is the
secret). Filed as SR-P0-cite-86.

## New rows (missed by both units)

| ID | Sev. | Where | Claim | M/I | Fix | Owner decision |
| --- | --- | --- | --- | --- | --- | --- |
| SR-P0-auth-80 | note | `protocol/transport.go:85-87`, `:106-107` | `Loopback()` passes `localhost` by name, but the listener binds whatever the resolver returns for it (hosts file, then DNS; Go has no built-in loopback rule for the name, `go:net/conf.go:519-523` is only the myhostname NSS hint). A hosts file or resolver that maps `localhost` elsewhere starts a tokenless listener beyond loopback | M (code); I (misconfigured resolver) | With an empty token, check `ln.Addr()` after `Open` is a loopback IP and refuse otherwise | no |
| SR-P0-err-81 | note | `protocol/transport.go:101-104` | `Open` unlinks any socket at the path, also the live socket of a running instance: a second start on the same (default) path takes the path over silently and the first daemon keeps running unreachable | M | Dial the socket first; remove it only when the dial is refused (stale), else refuse to start naming the path | no |
| SR-P0-leak-83 | note | `bridgeapi/api.go:241-245` | The refusal frame to a second `/bridge` client names the holder's connection id, remote address and connect time; on a tokenless listener that goes to an unauthenticated peer (seen in the probe) | M | Name the fact only ("the bridge half has a client"); log the details server side (already logged at `:244`) | no (with auth-31) |
| SR-P0-doc-84 | note | `docs/operations.md:387-394`, `:515-531` | "Authentication" says every route is behind `--token`; the pages' listener (`--web`) is a separate server that `--token` does not cover (`web.go:161-173`; its own admin modes). An operator with `--token` and `--web 0.0.0.0 --web-admin` may believe the token guards the pages | M | One sentence in "Authentication" and in the pages section | no (with auth-32) |
| SR-P0-cite-86 | note | `held/threat-model.md` 2.4 | The constant salt is described as part of the node's window; `run.go:494-499` says it answers no window since go-fabric v0.25.0 | M | Correct T's sentence before publication | no |

Checked, no finding:

- `token` query parameter in logs: the daemon never logs a request URL
  (`git grep` at `8c76dbe`: the only `r.URL` read is
  `protocol/transport.go:137`); access logs exist only in a proxy in
  front (auth-34 covers it).
- `Authorization` on the pages: go-fabric-ui reads neither `--token` nor
  `Authorization`; folded into SR-P0-doc-84 and auth-32's fix.
- Unix-socket mode: no Host/Origin exposure (a browser cannot reach a
  socket); its path and mode issues are auth-33, err-81 and the ignored
  `Chmod` error noted under auth-33.
- `--health-check` (`run.go:683-700`): sends the token as a header to
  the operator's URL with `http.DefaultClient`; Go drops `Authorization`
  on a cross-host redirect.
- The image listens on the container's `127.0.0.1:5580` with `EXPOSE
  5580`; every documented run uses `--network host` (`README.md:54`,
  `docs/operations.md:415`, `:423`), so the reach is auth-30's.

## Owner decisions recommended

1. **API credential in the add-on (auth-30, auth-31)** — (a) recommended:
   generated token under `/data`, `?token=` URL in `DOCS.md`, shown on
   the admin pages; `/bridge` behind the same token; stand-alone refuses
   `--bridge` on a tokenless TCP listener. Gate: X1 proves Home
   Assistant's config flow keeps the query; a future OTA upload route
   must not depend on the query (`py:147-153`). (b) the same as an add-on
   option, off by default. (c) record the acceptance.
2. **Rebinding (web-40)** — recommended: a Host allowlist on tokenless
   TCP listeners (loopback literals, `localhost`, `*.localhost`, a flag
   for more), every route, docs corrected. Alternative: Host allowlist
   plus refusing every `Origin` (T's form). Alternative: docs only.
3. **Pages' token mode beyond loopback (auth-32)** — recommended: refuse
   `--web-admin` with a non-loopback `--web` unless
   `--web-admin-source` or an explicit override flag; docs. Alternative:
   a start warning only.
4. **Default node passcode (cfg-45, cfg-46; reopens B27)** — recommended:
   a random passcode drawn once and kept beside the store, the flag an
   override, shown to the pages' admin; the add-on needs no option.
   Alternative: refuse 20202021 without an opt-in flag. Alternative:
   warn at start and on the status page.
