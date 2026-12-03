# Phase 2, unit X1 — the network

- **Unit:** X1, the network (IDs 01–39). Model: Opus.
- **Baseline:** origin/main `4c76397` (#92); scratch tree on `review/p2`
  `849acc9` (notes only on top: `git diff --stat 4c76397 HEAD -- . ':!notes'` is empty).
- **Scratch tree:** the reviewer's scratch tree (detached, nothing
  committed). Red tests and guards:
  - `internal/daemon/p2_x1_auth_test.go`
  - `protocol/p2_x1_auth_test.go`
  - `controllerapi/p2_x1_web_test.go`
- **Pinned sources read:** go-fabric-ui `v0.17.0` (`fabricui/host.go`,
  `handler.go:715-790`, `options.go:220-345`, `stream.go`), coder/websocket
  `v1.8.15` (`accept.go:228-260`, `close.go:157-231`), Go 1.27.4
  `net/http/server.go` (`hijackLocked`), the python client `1.5.5`
  (`test/compat` venv), Home Assistant core (local clone, for the `/ble`
  note only).

## Flows and attacks run

1. API listener per mode: tokenless loopback TCP (Host check, Origin),
   token TCP (header and query forms, every route, the status route
   `/health`), Unix socket (default path, `$XDG_RUNTIME_DIR`), the add-on's
   generated token (`script/run.sh` → `--token-file`).
2. A browser page against `localhost:<port>/ws`: cross-site, `null`,
   `file://`, Home Assistant's frontend on another port.
3. DNS rebinding against the API (case, trailing dots, ports, IPv6
   literals and brackets, look-alike names, `*.localhost`, empty Host,
   `127.1`, decimal IPs) and against the pages (name rules, `AllowHost`).
4. The pages' gate per mode (default, `--web-admin` +
   `--web-admin-unauthenticated`, `--web-admin-source`, `--web-proxy-source`)
   with a LAN peer forging `X-Forwarded-For`, `X-Real-IP`, `Forwarded`,
   `X-Forwarded-Host`, `X-Ingress-Path`; IPv4-mapped and zoned peers.
5. Start refusals of decisions 16, 18, 23, 26 from flags and from
   `FABRIC_SERVER_*` only; source-address values of the pages' flags.
6. `--max-connections` against unauthenticated peers on a token listener;
   slow clients before and after the upgrade (timeouts, hijack).

## Findings

| ID | Sev. | Where (`4c76397`) | Claim | Red test |
| --- | --- | --- | --- | --- |
| SR-P2-auth-01 | medium | `internal/daemon/guard.go:135-150`; `web.go:76`, `:186-198` | `--web-admin-source` with a loopback address (`127.0.0.1`, `::1`, `::ffff:127.0.0.1`) starts: every local process is the pages' admin — what decision 26 refuses for `--web-admin` — and reads the API token from `host_secrets`, so it gets `/ws` and `/bridge` past decision 16 | `internal/daemon/p2_x1_auth_test.go` `TestP2X1AdminSourceLoopback` |
| SR-P2-auth-02 | low | `internal/daemon/web.go:82-88`; `docs/operations.md:58` | `--web-proxy-source` with a loopback address starts: a page of another site rebound to `127.0.0.1` in a browser on the host passes the pages' host check under its own name; with the matching admin source it reads the API token and writes | `internal/daemon/p2_x1_auth_test.go` `TestP2X1ProxySourceLoopbackRebinding` |
| SR-P2-auth-03 | note | `internal/daemon/guard.go:43-45`; `protocol/transport.go:245-250`, `:256-261` | `--token` / `FABRIC_SERVER_TOKEN` is used as given: white space only or one character opens a listener on every interface; `--token-file` trims and refuses empty, the flag does neither | `protocol/p2_x1_auth_test.go` `TestP2X1TokenAsGiven` |
| SR-P2-auth-04 | note | `protocol/transport.go:51-57` | The default socket goes into `$XDG_RUNTIME_DIR` whatever that directory is: a world-writable one (an inherited or misset variable) is used, auth-33's `/tmp` case through the environment | `protocol/p2_x1_auth_test.go` `TestP2X1RuntimeDirNotChecked` |

Counts: 0 high, 1 medium, 1 low, 2 note.

## Details

### SR-P2-auth-01 — medium — a loopback `--web-admin-source` makes every local process the pages' admin and hands it the API token

- **Where:** `internal/daemon/guard.go:135-150` (`checkWebAdmin`: no rule
  on the admin source's value), `internal/daemon/web.go:186-198`
  (`webAdmin`: admin = `fromAddr(r, src)`), `web.go:76`
  (`o.HostSecrets = apiSecrets(c.Token, c.apiAddr)`: the admin in host mode
  reads the API URL with the token and the token).
- **Not a re-report:** SR-P1-auth-11 / decision 26 closed `--web-admin` on
  a loopback `--web` ("every local process would be their admin"); this is
  the flow that fix did not cover — the other admin mode with a source that
  every local process shares. Decision 25 (host secrets) made it worse: the
  pages now also hand out decision 16's API token.
- **Attack:**
  1. A stand-alone operator follows `checkWebAdmin`'s own refusal text
     (`guard.go:149`: "use --web-admin-source behind an authenticating
     proxy") with the proxy (nginx, Caddy) on the same host:
     `--web 127.0.0.1:8099 --web-admin-source 127.0.0.1`, `--token-file …`.
     Nothing refuses or warns.
  2. Any local process or user (untrusted, decision 8) sends
     `GET http://127.0.0.1:8099/api/v1/node/status` with `X-Fabric-UI: 1`,
     bypassing the proxy: its peer is `127.0.0.1`, so it is the admin.
  3. The answer carries `host_secrets`: `ws://localhost:5580/ws?token=<t>`
     and the token. With it: every `/ws` command (devices, ACLs,
     `open_commissioning_window`), `/bridge` (every node's pairing codes);
     on the pages: pairing codes, erase, the node registry.
- **Reference:** go-fabric-ui `fabricui/options.go:220-230` — `Admin` "A
  host behind a proxy that authenticates (an Ingress) answers from what the
  proxy vouches for"; a loopback peer address is not something only the
  proxy produces.
- **Measured:** `go test ./internal/daemon -run TestP2X1AdminSourceLoopback -count=1` →
  `p2_x1_auth_test.go:69: --web-admin-source 127.0.0.1 starts, and a local process without any credential reads the API token from the pages (status 200, "API token")`
  (the same for `::1` and `::ffff:127.0.0.1`). The repository's own
  `TestRunHostSecrets` (`internal/daemon/hostsecrets_test.go:150`) shows the
  whole daemon doing it with `WebAdminSource: "127.0.0.1"`.
- **Inferred:** how often a stand-alone operator puts the authenticating
  proxy on the host (the refusal text steers there; a proxy on another
  host is unaffected). An address of one of the host's own interfaces
  (a connection from the host to its LAN address has that source) has the
  same effect; not measured.
- **Proposed fix:** in `checkWebAdmin`, refuse a `--web-admin-source` that
  is a loopback, unspecified or host-local address (`net.InterfaceAddrs`)
  unless an explicit override (`--web-admin-unauthenticated`'s twin, or
  the same flag widened) accepts that every local process is the admin,
  with the start warning of decision 26; say in `docs/operations.md` "The
  pages" that a proxy on the same host needs a Unix socket or another
  credential, and correct the refusal text at `guard.go:149` to name a
  proxy on another address. The add-on (`172.30.32.2`, not host-local) is
  unaffected. Red test above turns green.

### SR-P2-auth-02 — low — a loopback `--web-proxy-source` opens the pages to DNS rebinding

- **Where:** `internal/daemon/web.go:82-88` (`o.AllowHost =
  fromAddr(r, proxy)` for any parsed address); the warning only in
  `docs/operations.md:58` and the flag text (`run.go:235`).
- **Attack:**
  1. The same local-proxy set-up as auth-01 in the add-on's shape:
     `--web-admin-source 127.0.0.1 --web-proxy-source 127.0.0.1` (the
     proxy forwards Host unchanged).
  2. A user on the host opens `http://evil.example:8099/`; the attacker
     rebinds `evil.example` to `127.0.0.1`.
  3. The page's requests arrive with `Host: evil.example:8099`, `Origin:
     http://evil.example:8099`, peer `127.0.0.1`: `AllowHost` admits them
     (`byPredicate`), go-fabric-ui's Origin rule passes an Origin equal to
     Host for such a request (`fabricui/handler.go:764-779`), the admin
     source matches. The page sets `X-Fabric-UI: 1` itself (same origin).
  4. It reads `host_secrets` (the API token) and writes. With
     `--web-admin --web-admin-unauthenticated` instead of the admin source,
     the same rebinding reads the page's `csrf_token` and writes: the
     unauthenticated admin then reaches beyond local processes to any site
     a local browser visits.
- **Reference:** go-fabric-ui `fabricui/options.go:334-343` — `AllowHost`
  "answers here from what only its proxy can produce, such as the proxy's
  source address … must not answer from … anything else the browser
  chooses"; a browser on the host chooses the loopback source.
- **Measured:** `go test ./internal/daemon -run TestP2X1ProxySourceLoopbackRebinding -count=1` →
  `p2_x1_auth_test.go:102: a rebound page (Host and Origin evil.example:8099, peer 127.0.0.1) reads the API token: 200 "API token"` and
  `p2_x1_auth_test.go:106: a rebound page writes as the pages' admin: 200`.
- **Inferred:** the browser's rebinding defences (Chrome's Local Network
  Access prompt, DNS pinning) — as SR-P0-web-40 rated them.
- **Severity reason:** low: the docs warn against exactly this value; it
  needs a browser on the host and a rebinding; the cost is auth-01's.
- **Proposed fix:** refuse a `--web-proxy-source` that is a loopback,
  unspecified or host-local address at start (no override: a browser on the
  host always connects from it); one helper with auth-01's check.

### SR-P2-auth-03 — note — `--token` is used as given

- **Where:** `internal/daemon/guard.go:43-45` (`apiToken` returns
  `c.Token` untouched), `protocol/transport.go:245-250` (`CheckListen`:
  non-empty is enough), `:256-261` (`RequireToken`).
- **Flow:** `--listen 0.0.0.0:5580 --token " "` (or `x`, or a
  `FABRIC_SERVER_TOKEN` with a stray space) starts; a LAN peer guessing the
  one-character token or sending `?token=+` is served. `--token-file`
  trims and refuses an empty file (`guard.go:69-72`); the flag does
  neither, and no length is required for a listener beyond loopback.
- **Measured:** `go test ./protocol -run TestP2X1TokenAsGiven -count=1` →
  `p2_x1_auth_test.go:36: a token " " opens a listener on every interface (a guess with it: 200)` (also `"\t"`, `"x"`).
- **Proposed fix:** trim `--token` as the file is trimmed, refuse it empty
  after the trim, and refuse (or warn below) a minimum length — e.g. 16
  bytes — on a listener beyond loopback; the docs name the minimum.

### SR-P2-auth-04 — note — `$XDG_RUNTIME_DIR` is taken without a check

- **Where:** `protocol/transport.go:51-57` (`DefaultListen`), `:106-124`
  (`Open`: chmod 0660 on the socket, nothing on the directory).
- **Not a re-report:** SR-P0-auth-33's fix removed the `/tmp` fallback and
  assumes the runtime directory is private; the variable itself is not
  checked, so a directory every user may write (an inherited
  `XDG_RUNTIME_DIR=/tmp`, a `sudo -E` start as another user) brings the
  same case back: another user binds the path while the daemon is down
  (clients talk to it) or plants a live socket to stop the start.
- **Measured:** `go test ./protocol -run TestP2X1RuntimeDirNotChecked -count=1` →
  `p2_x1_auth_test.go:68: the default socket opens in a directory every local user may write (mode 1777): unix:…/shared/fabric-server.sock`.
- **Proposed fix:** in `DefaultListen`, `Lstat` the directory: a
  directory (no symlink) owned by the daemon's user without group or other
  write, else the start error of decision 23 naming the variable.

## Held

- **Browser Origin on a tokenless `/ws`** — a cross-site page, `null`,
  `file://`, `http://localhost:8123` and `http://127.0.0.1:8123` (Home
  Assistant's frontend on the same host), `https://homeassistant.local:8123`
  are 403 at the upgrade; a client without Origin passes
  (`controllerapi/p2_x1_web_test.go` `TestP2X1BrowserOrigin`;
  coder/websocket `accept.go:228-260`).
- **Unauthenticated peers and `--max-connections`** — on a token listener
  20 unauthenticated upgrades are 401 and take no slot; the token's client
  is served after them and the cap still holds for a second one (503)
  (`controllerapi/p2_x1_web_test.go` `TestP2X1UnauthenticatedTakesNoSlot`).
- **API Host check (decision 17)** — refused on `/ws`, `/bridge`,
  `/health`: `evil.example` with and without a trailing dot and in any
  case, `127.0.0.1.evil.example`, `localhost.evil.example(.)`, bracketed
  names and IPv4 (`[evil.example]`, `[127.0.0.1]`, `[localhost]`),
  `0.0.0.0`, `[::]`, a LAN IP, a zoned link-local, empty Host, `127.1`,
  `2130706433`, `localhost..`, `[::1.]`; admitted: `LOCALHOST`,
  `localhost.`, `a.localhost`, `A.LOCALHOST.`, `[::1]`,
  `[::ffff:127.0.0.1]`, `127.0.0.2` (`internal/daemon/p2_x1_auth_test.go`
  `TestP2X1APIHostRules`; with `FuzzAllowHosts`).
- **Token forms** — header wins over the query (wrong header + right query
  is 401), `Basic` falls back to the query, the scheme in any case, a second
  `?token=` is not read, `?TOKEN=` is not the parameter, a NUL suffix or a
  double space after `Bearer` is 401; every route including `/health` is
  behind it (`internal/daemon/p2_x1_auth_test.go` `TestP2X1TokenForms`).
  `test/compat` `test_token_required` covers the python client's `?token=`.
- **Ingress spoofing by headers** — with the add-on's gate a LAN peer
  (also IPv4-mapped, the hassio gateway `172.30.32.1`, `127.0.0.1`, a zoned
  link-local) is 403 on `/`, the status, an admin read, the stream and an
  admin write whatever `X-Forwarded-For`, `X-Real-IP`, `Forwarded`,
  `X-Forwarded-Host`, `X-Ingress-Path` say; the proxy as
  `[::ffff:172.30.32.2]` is admitted (`internal/daemon/p2_x1_auth_test.go`
  `TestP2X1IngressSpoofedHeaders`). Neither the daemon nor go-fabric-ui
  reads a forwarding header (grep of `fabricui/*.go`: only doc comments).
- **Start refusals from the environment** — `FABRIC_SERVER_BRIDGE=true` on
  a tokenless `127.0.0.1` listener, `FABRIC_SERVER_WEB_ADMIN=1` on a
  loopback `--web`, `0.0.0.0` and `[::]` without a token, no listen and no
  `XDG_RUNTIME_DIR`, token and token file together — each refused
  (`internal/daemon/p2_x1_auth_test.go` `TestP2X1StartRefusalsFromEnvironment`).
  `checkBridgeListen` runs after the token file is read (`run.go:328-338`),
  so `--token-file` satisfies decision 16.
- **DNS rebinding against the pages without `--web-proxy-source`** —
  go-fabric-ui's name rules (`fabricui/host.go:48-60`) hold; the
  admin-source filter runs before go-fabric-ui (`web.go:96-110`)
  (existing `TestWebHosts`, `TestWebRights`).
- **Slow clients** — before the upgrade `ReadHeaderTimeout` 10 s,
  `ReadTimeout` 30 s, `IdleTimeout` 120 s on both servers; the hijack clears
  the deadlines (`go:net/http/server.go` `hijackLocked`, `rwc.SetDeadline(time.Time{})`),
  so `/ws` is not cut (existing `TestServerTimeouts`). A tokenless Host
  refusal and a 401 run before `/ws`'s slot (`apiHandler`, `muxRoutes`).
- **Secrets on the wire paths** — no request URL, query or header is logged
  in `controllerapi`, `bridgeapi`, `internal/daemon`, `protocol` (grep); the
  add-on keeps the token off the command line and the environment
  (`FABRIC_SERVER_TOKEN_FILE`); `/metrics` publishes no `cmdline`.

## Not settled

- **A `host_network` process with capabilities** (inferred, not
  testable): the API is plain HTTP on loopback, so a process in the host's
  network namespace with `CAP_NET_RAW` can read the token from Home
  Assistant's `?token=` handshake on `lo`, and one with `CAP_NET_ADMIN` can
  source `172.30.32.2`. Which add-ons hold these on HAOS is a Supervisor
  fact not read here; it bounds decision 16's token for such peers.
- **Ingress source spoofing from the LAN or the `hassio` bridge** —
  SR-P0-auth-35's rating (blind handshake, ARP rights) stands; not
  re-measurable with fixtures.
- **Home Assistant derives a BLE proxy URL from the integration URL**
  (`homeassistant/components/matter/__init__.py:291-306`, in core since
  2026.10.0, so in the pinned 2026.11.0): yarl's `with_path` drops the
  query, so `?token=` would not reach a `/ble` route. The server serves no
  `/ble` today (404, HA logs a warning when the server reports BLE); if it
  ever does, behind the token, the integration would get 401. For the wire
  unit / an issue (decision 12), not rated here.
- **`/bridge`'s refused second clients** are not capped: each holds a
  goroutine for the error frame's flush (≤ 5 s) and the close handshake
  (≤ 5 s + coder/websocket's 5 s wait, `close.go:185-199`). Reachable only
  with the token or on the Unix socket; not rated.
- **The pages' 64 event streams** (go-fabric-ui `DefaultMaxStreams`,
  `stream.go:84`) are shared by every reader: in the default status mode
  on a `--web` beyond loopback an anonymous LAN peer can take all of them
  from other anonymous viewers. No mode of this daemon mixes anonymous
  readers and admins, so not rated; a per-peer share would be
  go-fabric-ui's.
- **No connection count cap** on either listener (SR-P0-bound-65's fix
  set the timeouts only): descriptor exhaustion needs connections faster
  than the 10 s header timeout frees them; not measured.
