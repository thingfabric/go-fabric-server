# Threat model, phase 0 (held)

Code at baseline `8c76dbe` (origin/main, after the `v0.29.0` lift #89),
read with `git show 8c76dbe:<path>`. Pins (module cache): go-fabric
`v0.29.0` (`gf:`), go-fabric-ui `v0.16.0` (`ui:`), coder/websocket
`v1.8.15` (`ws:`), Go `1.27.4` standard library (`go:`, `$(go env
GOROOT)/src`). Add-on facts: go-ha2fabric
`notes/reads/read-2026-11-23-ingress-host-facts.md` at its origin/main
(`ingress-read`), which read the Supervisor at `fe91b8db`; go-ha2fabric's
threat model `notes/review/2026-11-23/threat-model.md` (`ha2f-tm`) is the
shape. Paths without a prefix are this repository at `8c76dbe`.

**M** = measured: the line was read and the statement is what it does.
**I** = inferred: follows from measured lines plus kernel, Docker,
browser, Home Assistant or Supervisor behaviour not read at a pin; the
unit named shows it. Nothing was executed; no exploit was run.

Trust is decision 8: Home Assistant core is trusted as the `/ws` client;
the data of Matter devices is not; every other process on the host —
other add-ons on the host network, local users — and the LAN are
untrusted. The `/bridge` client is not named by decision 8, so it is one
of "every other host process" unless it authenticates.

**This whole file is held** (`held/`, git-excluded): it names open
security items (sections 5 and 6). It is published with the pull request
that fixes them, redacted by the coordinator until then.

## 1. Assets

| # | Asset | Where it lives | Meant to reach it |
| --- | --- | --- | --- |
| A1 | The controller's fabric: its CA, operational keys, the paired nodes; with them the power to act on every commissioned device (locks, covers, the ACLs) and to add further administrators (`open_commissioning_window`) | `fabric-server.db` (+`-wal`, `-shm`) under `--storage-path` (`run.go:331-333`), created 0600 by go-fabric (`gf:controller/open.go:20`, `gf:store/sqlite.go:42-47`); sealed only with `--seal-key-file` (`run.go:289-292`, `:352`) (M) | The `/ws` client (Home Assistant core); the pages' admin |
| A2 | Commissioning secrets: the device nodes' passcodes (`--bridge-passcode`, default `20202021`, `run.go:181`; registry nodes' random ones, `registry.go:445-459`), the pairing codes that encode them (`pairing_codes` on `/bridge`, `bridgeapi/commands.go:614-620`; the pages, admin), the codes of a window the controller opens on a device (`cmd_node.go:447-477`), onboarding codes kept with `--controller-keep-onboarding-codes` (`run.go:194`, `:351`) | flags or env; `nodes.json` (clear, `registry.go:332-347`); the controller DB | The operator; a controller during pairing; the `/bridge` client |
| A3 | The API token (`--token`, `FABRIC_SERVER_TOKEN`) | process memory; compared in `protocol/transport.go:131-147`; sent by `client/client.go:144-146` and `--health-check` (`run.go:683-692`) | API clients beyond loopback |
| A4 | The seal keys (`--seal-key-file`, `--seal-key-previous-file`) | files named by the operator, 64 hex digits, created 0600 with `O_EXCL` (`sealkey.go:121-140`), refused when group/other readable (`:98-107`) | The daemon |
| A5 | Network credentials: Wi-Fi passphrases and Thread operational datasets (the Thread network key) | `server.json`, clear, 0600 (`controllerapi/settings.go:93-107`); handed to a device commissioned over BLE (`cmd_commission.go:80-96`, `:128-143`) | The `/ws` client; devices it commissions |
| A6 | Node data: attribute images, labels, IP addresses, the network topology, camera streams' signalling | the controller DB and memory; `/ws` events and answers; the pages | The `/ws` client; the pages' admin |
| A7 | The bridge half: the bridged devices a client declares, and the controllers' writes and commands to them (`bridgeapi/hooks.go`) | the device nodes' stores `bridge*.db` (endpoint numbers per key) | The `/bridge` client; the controllers commissioned onto the node |
| A8 | The pages' admin capability: node registry, erase, pairing codes, controller admin routes, credentials, log ring | go-fabric-ui behind `--web` (`web.go:48-100`) | Section 2.2 |

## 2. Entry points and trust boundaries

### 2.1 The API listener (`/ws`, `/bridge`, `/bridge/{key}`, `/health`, `/metrics`, `/schema*`)

| Mode | Listens | Authentication | Source |
| --- | --- | --- | --- |
| Default | Unix socket `$XDG_RUNTIME_DIR/fabric-server.sock`, else `os.TempDir()` (`transport.go:45-54`), chmod 0660 after bind (`:111-113`); a socket file at the path is removed first (`:101-105`) | none (`CheckListen` passes, `:120-125`; `RequireToken` returns the handler unwrapped, `:131-134`) | M |
| Loopback TCP | `127.0.0.1:<port>`, `[::1]`, `localhost` (`transport.go:77-90`); the image (`deploy/Dockerfile:40-41`), the systemd unit (`deploy/systemd/fabric-server.service:21`), the add-on (`script/run.sh:16`) | none (as above) | M |
| TCP beyond loopback | any other address | `--token` required at start (`transport.go:120-125`, `run.go:269-271`); `Authorization: Bearer` or `?token=`, header wins, `subtle.ConstantTimeCompare` (`transport.go:136-145`); plain HTTP, no TLS option (`run.go:463-469`) | M |

Every route is behind the same wrapper (`http.go:117`). One `http.Server`
with `ReadHeaderTimeout` 10 s and nothing else (`run.go:467`). No Host
check on this listener (`http.go:57-117`: a `ServeMux` without host
patterns). The WebSocket upgrade is `websocket.Accept(w, r, nil)` with a
16 MiB read limit (`controllerapi/api.go:361-365`,
`bridgeapi/api.go:213-217`). `/bridge` holds one client; a second gets
an error frame naming the holder and close status busy
(`bridgeapi/api.go:224-233`, `:241-252`).

**What coder/websocket v1.8.15 checks** (M, `ws:accept.go:106-126`,
`:228-260`): with nil options `InsecureSkipVerify` is false and
`authenticateOrigin` runs: no `Origin` header passes; an `Origin` whose
host equals the request's `Host` (case-insensitive) passes; with no
`OriginPatterns` anything else is 403. Nothing checks `Host` itself.
Consequence: a browser page whose own origin is the request's `Host` —
which is exactly the DNS-rebinding case — passes.

### 2.2 The pages (`--web`), per mode

| Mode | Flags | Admin | Host check |
| --- | --- | --- | --- |
| Status only | `--web` alone | nobody (`web.go:146`); open routes: node status trimmed, `/nodes`, `/operation/info`, `/operation/log/level`, `/controller/status`, the node stream (`docs/operations.md:520-525`; `ui:fabricui/handler.go:534-561`) | name rules: `localhost`, `*.localhost`, IP literals, `--web-allowed-hosts` (`ui:fabricui/host.go:49-60`, `:64-76`, `:82-99`) |
| Token mode | `--web-admin` | nil → go-fabric-ui's per-process token (`web.go:143-144`; `ui:fabricui/handler.go:340-344`), **served by the open status route** (`ui:fabricui/handlers_node.go:151`, `handlers_controller.go:429`): whoever reaches the listener and its status is the admin | name rules |
| Source | `--web-admin-source IP` | a request from IP with `X-Fabric-UI: 1` (`web.go:137-142`, `:149-156`; `ui:fabricui/handler.go:776-783`); every other peer 403 before go-fabric-ui (`web.go:86-99`). Wins over `--web-admin` silently (`web.go:136-144`) | name rules |
| Proxy | `--web-proxy-source IP` | (whatever the admin mode is) | any `Host` from IP (`web.go:72-78`; `ui:fabricui/options.go:319-329`); an admin `Origin` must equal `Host` (`ui:fabricui/handler.go:759-773`) |
| Add-on | `0.0.0.0:8099`, source and proxy `172.30.32.2` (`script/run.sh:59-61`) | the Supervisor's Ingress (session cookie, `ingress-read` hop 2); Ingress panels are admin-only by Home Assistant's default (no `panel_admin` key in `addon/config.yaml:44-47`; I) | the proxy's |

The pages' `http.Server`: `ReadHeaderTimeout` 10 s only (`web.go:173`);
plain HTTP; go-fabric-ui caps event streams at 64 (`ui:fabricui/options.go:383`).

### 2.3 The add-on

`host_network: true` (`addon/config.yaml:33`), `ingress_port: 8099`
(`:45`), `backup: cold` (`:37`); `run.sh` runs as root in the Home
Assistant base image (`addon/Dockerfile:34-44`, no `USER`), maps options
to `FABRIC_SERVER_*` and puts `--bluetooth-proxy` entries on the command
line (`script/run.sh:66-84`). Options: no token, no passcode, no sealing
(`addon/config.yaml:49-80`). With host networking the API's
`127.0.0.1:5580` is the host's loopback: every process in the host's
network namespace reaches it — Home Assistant core, and also every other
add-on with `host_network: true` and the host's own processes (I: the
Supervisor's network model, not read at a pin). A container on the
`hassio` bridge network reaches the host only at `172.30.32.1`, so not
the host's `127.0.0.1` (I: Docker with `route_localnet` off).

### 2.4 The Matter side

The controller's UDP (`--matter-listen`, default `[::]:0`, `run.go:172`)
and outgoing TCP (`run.go:379`); each device node's UDP (`:5540`
default, `web.go:118-120`) with mDNS on every multicast interface unless
`--bridge-mdns-interfaces` (`run.go:563`); optional BLE (`noderadio.go`).
go-fabric's surface is not reviewed here (decision 14). What this host
decides: the device nodes open their own window at start while they have
no fabric — `WindowOnDemand` is not set (`run.go:565-570`;
`gf:node/config.go:527-539`) — on `--bridge-passcode` (default
`20202021`, `run.go:181`). The constant `bridgeSalt` (`run.go:494-500`)
answers no commissioning window since go-fabric v0.25.0; it stays only
because `node.Config.Validate` requires a salt (verifier, SR-P0-cite-86).

### 2.5 Device data

Attribute values, labels, events, attestation messages, camera offers and
ICE candidates from Matter devices; carried into the cache, `/ws` events
(`encoding/json`, invalid UTF-8 replaced), the diagnostics history
(bounded, `controllerapi/events.go:67-69`), the log (slog text handler
quotes, `operation.go:26-29`), the pages (go-fabric-ui renders; its
review owns that).

## 3. Actors

| # | Actor | Reaches |
| --- | --- | --- |
| R1 | LAN client | the pages' listener when not on loopback (the add-on's always: `0.0.0.0:8099`); a TCP API listener beyond loopback (token); the device nodes' and the controller's Matter ports, mDNS |
| R2 | Hostile page in a browser on the daemon's host | the loopback API through DNS rebinding (2.1); the pages through the browser (host check) |
| R3 | Another process in the host's network namespace (another `host_network` add-on, a host service, a local user on a stand-alone host) | the loopback API with no credential (2.1, 2.3); a Unix socket only through the socket's mode |
| R4 | A peer claiming `172.30.32.2` | from the LAN by spoofing; from the `hassio` network by address takeover (needs `NET_RAW`/`NET_ADMIN`) |
| R5 | A hostile Matter device | device data (2.5); attestation inputs; camera signalling |
| R6 | A hostile `/bridge` client | declarations, patches, results; the bridge node's pairing codes |
| R7 | Reader of the store or a backup (another local user, a backup copy) | the files of section 1 |
| R8 | Reader of the log or the process list | stderr (add-on log, journal), `/proc/<pid>/cmdline` |
| T | Home Assistant core | trusted as the `/ws` client (decision 8) |

## 4. Per surface

### 4.1 The API listener and its token

- Does (M): section 2.1. `--token` "required on a TCP listener beyond
  loopback" (`run.go:170`); `Loopback` treats `localhost` by name
  (`transport.go:85-87`) and an IP by `IsLoopback` after dropping a zone
  (`:88-89`); `:5580` and `0.0.0.0` are not loopback and need the token
  (M). An empty token returns the mux unwrapped (`:132-134`).
- Untrusted reach: on the Unix socket, the daemon user's group
  (`:112`, 0660) and, on the `/tmp` fallback, any local user can bind
  the path first while the daemon is down, or plant a non-socket file
  there and stop the start (the file is removed only when it is a socket,
  `:102-104`) — `SR-P0-auth-33`. Over TCP with a token: the token and
  every frame cross the network in clear; the query-parameter form puts
  the token into URLs (`SR-P0-auth-34`). `ConstantTimeCompare` returns at
  once on a length mismatch (`go:crypto/subtle`), so the token's length is
  observable (M; harmless for a random token).
- Rating: auth-33 low, auth-34 low.
- Control: start refuses a tokenless listener beyond loopback (M);
  `-h` prints the flag's default, not an environment value (env applied
  after `fs.Parse`, `run.go:210-226`) (M); `/metrics` leaves out expvar's
  `cmdline` (`http.go:124-151`) (M); the docs advise env over flags
  (`docs/operations.md:454-457`).

### 4.2 The tokenless loopback under the add-on's `host_network` (decision 8)

- Does (M): `FABRIC_SERVER_LISTEN=127.0.0.1:<port>`, no token
  (`script/run.sh:14-16`), because Home Assistant's integration sends none
  (`addon/config.yaml:27-32`); the user enters `ws://localhost:5580/ws`
  by hand (`addon/DOCS.md:15`).
- Untrusted reach (R3): `/ws` is the whole controller —
  `commission_with_code`/`commission_on_network`, `remove_node`,
  `device_command` and `write_attribute` on every node,
  `open_commissioning_window` (returns a pairing code for any paired
  device: an attacker's own controller joins it and keeps access after
  the server is gone, `cmd_node.go:447-477`), `set_acl_entry`,
  `remove_matter_fabric`, `set_wifi_credentials`/`set_thread_dataset`,
  `commission_with_code` over BLE provisioning the stored Wi-Fi
  passphrase or Thread dataset to a device of the attacker's
  (`cmd_commission.go:128-143`), `set_loglevel`, `import_test_node`
  (`controllerapi/dispatch.go:47-97`). `/bridge` (with `bridge: true`):
  the single client slot first come, `pairing_codes` (A2), every
  controller write and command to the bridged devices answered by the
  attacker (`SR-P0-auth-31`).
- Rating: **high** (`SR-P0-auth-30`). Reason: decision 8 names exactly
  this actor as untrusted; the reach is A1 whole, with physical effect
  (locks, covers) and persistence beyond the server through new
  administrators on the devices; no credential is needed. Not critical
  because the actor must already run code in the host's network
  namespace. matterjs-server's add-on was not read at a pin (I: it has no
  token either).
- Control: none in the daemon. Containers on the `hassio` bridge cannot
  reach the host's loopback (I).

### 4.3 The WebSocket upgrade and its origin rule

- Does (M): `websocket.Accept(w, r, nil)` on `/ws` and `/bridge`
  (`controllerapi/api.go:361`, `bridgeapi/api.go:213`); coder/websocket's
  rule is Origin host == `Host` (2.1). No Host check anywhere on the API
  listener.
- Untrusted reach (R2): a page at `http://evil.example:5580` whose name
  is rebound to `127.0.0.1` opens `ws://evil.example:5580/ws`: the
  browser sends `Host: evil.example:5580` and `Origin:
  http://evil.example:5580`, equal, accepted (M for the server side; the
  browser's rebinding defences — Chrome's Local Network Access prompt,
  DNS pinning — I). The tokenless loopback then gives R2 what 4.2 gives
  R3, on any stand-alone host with a browser (a desktop, a developer
  machine); `/health`, `/metrics`, `/schema` become same-origin reads too.
  Not on a Unix socket, not on a token listener, not on Home Assistant OS
  (no browser on the host).
- `docs/operations.md:397-399` states the opposite ("a web page cannot
  use a loopback listener behind the user's back").
- Rating: **medium** (`SR-P0-web-40`): A1 from a web page, conditioned on
  a browser on the daemon's host and the browser's rebinding defences.
- Control: a plain cross-origin page is refused (Origin ≠ Host); an
  `Origin: null` is refused (`ws:accept.go:256-257`).

### 4.4 The pages' gate in each mode

- Does (M): section 2.2.
- Untrusted reach: status only — R1 reads the trimmed open routes on a
  non-loopback `--web` (label, listen address, discriminator, node list,
  counters; the discriminator and label are in mDNS anyway) (M; accepted
  as `ha2f-tm` T6 did, no finding). Token mode — on a non-loopback
  `--web`, every R1 is the admin over plain HTTP: the token is in the
  open status answer; nothing refuses or warns (`run.go:205-206`,
  `web.go:131-147`, `:169`) (`SR-P0-auth-32`). Source — the LAN gets a
  403 before go-fabric-ui (`web.go:93-97`), but the listener is on every
  interface (`SR-P0-auth-35`). DNS rebinding against the pages: refused
  by the host check (name rules) (M). Proxy — `AllowHost` answers from
  `RemoteAddr` only (`web.go:77`, `:150-156`), as go-fabric-ui requires
  (M).
- Ingress source spoofing from the LAN under host_network (R4): a forged
  `172.30.32.2` SYN to the host's LAN address gets its SYN-ACK routed to
  the real Supervisor on the bridge, which resets it; a blind handshake
  needs the ISN (I, kernel; HAOS `rp_filter` not read). From the `hassio`
  network an add-on needs ARP takeover rights (I). Rated with auth-35:
  low. Moot as long as auth-30 stands: R3 needs no spoofing.
- Control: go-fabric-ui's host check on every route, the Origin check
  and `X-Fabric-UI` on every admin route (`ui:fabricui/handler.go:736-783`);
  the source filter before it in the add-on.

### 4.5 Commissioning secrets

- Does (M): the device node's passcode defaults to the public test value
  `20202021` (`run.go:181`); the node opens its own window on it at start
  while it has no fabric (2.4); only `--bridge-bluetooth-adapter` refuses
  it (`noderadio.go:83-85`), and `docs/by_design.md:198-204` (B27) keeps
  it allowed over IP "since the node is then reachable only from the
  host's network" — the LAN, which decision 8 makes untrusted
  (`SR-P0-cfg-45`). The add-on has no passcode option at all: with
  `bridge: true` the node always opens on `20202021`
  (`addon/config.yaml:49-80`, `script/run.sh:22-24`; `addon/DOCS.md:30-32`
  says nothing) (`SR-P0-cfg-46`). Registry nodes draw random passcodes
  (`registry.go:445-459`) kept in clear in `nodes.json` (4.10).
- Logs: the pairing codes are never logged (`run.go:642-645`); a refused
  pairing code's error leaves the passcode out
  (`gf:secure/setup/decode.go:193`, `:428`); `commission_*` arguments are
  not logged (`controllerapi/redact.go:49-68`: only `device_command` and
  `write_attribute`, judged by the model) (M).
- Responses: `open_commissioning_window` and `parse_onboarding_payload`
  answer the codes to the `/ws` client (`cmd_node.go:473-477`,
  `cmd_commission.go:341-363`) — trusted, by design; `pairing_codes` to
  the `/bridge` client (auth-31).
- Onboarding codes kept with `--controller-keep-onboarding-codes`: warned
  without sealing (`run.go:293-295`) and without `--web` (`:326-330`) (M);
  the add-on cannot seal (4.10).
- Rating: cfg-45 medium, cfg-46 medium.

### 4.6 Attestation trust

- Does (M): `--trust production` (default) is
  `controller.ProductionTrust()`; `development` or `--enable-test-net-dcl`
  adds the CSA test roots to the embedded DCL snapshot (`run.go:707-724`);
  `--enable-test-net-dcl` overrides `--trust` without a word (`:709-711`).
  The policy logs every finding (device text through the quoting text
  handler) and refuses a test certificate the store does not trust with
  a hint, refuses error-level findings, and proceeds on info and warning
  findings (a test or provisional Certification Declaration)
  (`controllerapi/attestation.go:24-59`, matterjs-server's
  `ControllerCommandHandler.ts:305-314` as the code cites it; not re-read
  here).
- Untrusted reach (R5): with test roots trusted, the test PAAs' keys are
  public (I), so any device can present a passing chain; this is the
  operator's opt-in, explained only in the refusal hint, not at start
  (`SR-P0-cfg-47`). Under production trust: go-fabric's verification
  (decision 14, boundary only).
- Rating: cfg-47 low.

### 4.7 The camera relay

- Does (M): the `/ws` client starts, answers and stops WebRTC sessions;
  queued ICE candidates per starting session are capped at 64
  (`controllerapi/camera_events.go:50-52`, `:381-396`); sessions end with
  the connection (`:158-175`, `api.go:330-339`); `camera_*` arguments
  (TURN `credential` in `ice_servers`, `cmd_camera.go:470-473`) are not
  logged (`redact.go:66-67`). The device's offers and candidates are
  relayed to the `/ws` client unparsed beyond go-fabric's decode.
- Untrusted reach: R5 sends SDP and candidates to Home Assistant (a
  trusted consumer); the client itself is trusted.
- Rating: no finding. X2 reads the per-device session count in
  go-fabric's camera service (boundary).

### 4.8 Device data into `/ws` events and the pages

- Does (M): section 2.5; `/ws` frames are bounded by the send path's
  high water (1 MiB, ceiling 50 MiB, `protocol/conn.go:14-28`); the
  history is capped (`events.go:67-69`).
- Untrusted reach (R5): strings of any content reach Home Assistant as
  JSON strings and the log as quoted text; the pages render them
  (go-fabric-ui's review).
- Rating: no finding at this depth; X2 probes lengths and encodings
  (labels, lists) end to end.

### 4.9 The `/bridge` client driving a node

- Does (M): one client per half (`bridgeapi/api.go:224-233`); declarations
  decoded strictly (`declare.go:64-76`), device types from the schema
  (`:126-133`), the node's surface policies applied; up to 64 requests in
  flight (`api.go:101-103`); controller writes and commands wait
  `--bridge-result-timeout` (5 s, `run.go:187`) for the client's result.
- Untrusted reach (R6): what it declares a controller sees (by design:
  the client is the device); no cap on the number of devices or the
  length of a key in a declaration, and a removed device's key keeps its
  endpoint number in the node's store until `forget`
  (`declare.go:84-125`, `commands.go:261-262`) — the store grows with
  every new key (persistence I) (`SR-P0-bound-67`). Without a token any
  R3 is R6 (auth-31).
- Rating: bound-67 low.

### 4.10 Sealing and the files under the store (#84, #85)

- Does (M): sealing is opt-in (`run.go:198-199`, `sealkey.go:57-94`);
  the key file is refused when group or other readable, owner not
  checked, and a key inside `--storage-path` (in the same backup) is not
  refused (`sealkey.go:98-117`) (`SR-P0-seal-58`). `server.json`
  (Wi-Fi passphrases, Thread datasets) and `nodes.json` (passcodes) are
  JSON in clear, 0600, never sealed (`settings.go:93-107`,
  `registry.go:332-347`; `docs/operations.md:235`, `:237`) — #85
  (`SR-P0-seal-55`). The add-on has no sealing option; `/data` holds A1,
  A2, A5 in clear and goes into the add-on's backup (`addon/config.yaml:35-37`,
  `script/run.sh:17`) — #84 (`SR-P0-seal-56`). The storage directory is
  `MkdirAll(…, 0o700)` (`run.go:272`), which leaves an existing
  directory's mode as it is; the image creates `/data` with `mkdir -p`,
  0755 under the build's umask (`deploy/Dockerfile:32`, I), while
  `docs/operations.md:230` says "created with mode 0700". Both JSON files
  go through a fixed `<name>.tmp` with `os.WriteFile` (keeps an existing
  file's mode, follows a symlink) and `os.Rename`, without `fsync`
  (`settings.go:103-107`, `registry.go:340-347`) (`SR-P0-seal-57`).
- Rating: seal-55 low — the reader of `server.json` (R7) is the daemon's
  user or a backup holder, who in the unsealed default also has A1; with
  sealing on, the operator's expectation ("seal the secrets") stops
  short of the Thread network key, which is documented. seal-56 low —
  same exposure as the stand-alone default; a key under `/data` would sit
  in the same backup (#84), and Home Assistant's backups are encrypted by
  default (I, not read at a pin); the value is only with a key outside the
  backup. seal-57 low, seal-58 note.
- Control: 0600 files in a directory created 0700; go-fabric's stores
  0600; the warnings of 4.5.

### 4.11 The add-on and the container images

- Add-on (M): root in the Home Assistant base image, host network, no
  AppArmor profile of its own, no extra privilege keys
  (`addon/Dockerfile:34-44`, `addon/config.yaml`); writable `/data`;
  `--bluetooth-proxy host,key` on the command line, so the ESPHome API
  key is in `/proc/<pid>/cmdline` against the advice of
  `docs/operations.md:455-457` (`script/run.sh:66-84`) (`SR-P0-leak-60`);
  the log line prints the address only (`:73`). Rated `SR-P0-cfg-48`
  note (root, no AppArmor) and leak-60 note.
- Image (M): distroless `static-debian12:nonroot`, `USER nonroot`,
  `/data` volume owned by nonroot, listener `127.0.0.1:5580`
  (`deploy/Dockerfile:35-44`).
- systemd (M): `DynamicUser`, empty capability set, `ProtectSystem=strict`,
  `UMask=0077`, address families limited
  (`deploy/systemd/fabric-server.service:29-58`).
- Workflows, base-image digests and the build's pins are phase 3's.

### 4.12 Secrets in logs and responses

- Measured clean: passcode and pairing codes (4.5); the token (only
  compared, never formatted: `transport.go:136-145`, `run.go:690-692`,
  `client/client.go:144-146`); `device_command` and `write_attribute`
  values marked secret (`redact.go:141-190`, `:217-247`); Wi-Fi and
  Thread secrets (`get_all_credentials` returns summaries,
  `cmd_server.go:186-193`; `bleUsed` logs ids, `cmd_commission.go:306-318`);
  BLE proxy keys in the daemon's log (`run.go:744-767`, `:779`); expvar
  `cmdline` (`http.go:124-128`).
- Open: the proxy keys in argv (leak-60). go-fabric's own debug logging
  is its review's (decision 14).

### 4.13 Resource bounds at the boundary

- Does (M): both servers set `ReadHeaderTimeout` 10 s and nothing else
  (`run.go:467`, `web.go:173`). `go:net/http/server.go:2187-2191` with
  `:3772-3777`: with `IdleTimeout` and `ReadTimeout` zero, a keep-alive
  connection waiting for its next request has no deadline; a fresh one
  is bounded by `ReadHeaderTimeout` only until its first request. No
  connection cap on either listener. So one request (answered 403 by the
  add-on's source filter, 401 by a token listener) and then silence holds
  a connection, a goroutine and its buffers for as long as the peer
  likes (`SR-P0-bound-65`). WebSocket: 16 MiB per message, 64 in flight
  per connection, no cap on `/ws` connections (`api.go:178-180`,
  `:365`) — reachable only past 4.1 (`SR-P0-bound-66`). Keepalive pings
  end a silent WebSocket peer (`protocol/conn.go:24-28`, `:116-121`).
- Rating: bound-65 low (R1 against the add-on's `0.0.0.0:8099` by
  default; a denial of service needing many connections; the process
  shares its descriptors and memory with the controller); bound-66 note.

## 5. Findings

Severity reasons are in section 4. "Contract": does the fix change what
an operator or client observes.

| ID | Sev. | Where | Claim | M/I | Reference | Proposed fix | Contract |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SR-P0-auth-30 | **high** | `script/run.sh:14-16`; `addon/config.yaml:27-33`; `protocol/transport.go:120-125`, `:131-134`; `internal/daemon/http.go:117`; `controllerapi/dispatch.go:47-97`; `cmd_node.go:447-477`; `cmd_commission.go:128-143` | In the add-on, the API listens on the host's loopback without a token, under `host_network`. Every process in the host's network namespace — another `host_network` add-on, a host service — gets the whole controller with no credential: commands on every device, removal, ACLs, new administrators on any device through `open_commissioning_window` (persistent beyond the server), the stored Wi-Fi passphrase or Thread dataset through a BLE commissioning of its own device. Decision 8 makes these processes untrusted. The same holds stand-alone for every local user on a loopback TCP listener (the image's and the unit's default) | M (code); I (which processes share the namespace; no token in matterjs-server's add-on) | `ingress-read` (host network, Supervisor facts); decision 8 | Wizard, recommendation first: **(a)** the add-on generates a random token under `/data` on first start, exports `FABRIC_SERVER_TOKEN`, and `DOCS.md` tells the user to enter `ws://localhost:5580/ws?token=<token>` (shown in the add-on log once, or on the pages to the admin); `RequireToken` already takes `?token=` (`transport.go:137`); needs X1's proof that the python client `1.5.5` keeps the query (`test/compat`); (b) the same as an option, off by default, for installations that cannot change the URL; (c) record the acceptance (decision record, `docs/operations.md` "Authentication", `addon/DOCS.md`) — the state of matterjs-server's add-on. Stand-alone: say in `docs/operations.md:389-390` that loopback admits every local user and recommend a Unix socket in a 0700 directory or a token | yes ((a), (b)) |
| SR-P0-auth-31 | medium | `bridgeapi/api.go:205-237`; `bridgeapi/commands.go:614-620`; `bridgeapi/conn.go:117-130`; `internal/daemon/http.go:62-79` | `/bridge` and `/bridge/{key}` take the first client without a credential on a tokenless listener: that client gets every node's pairing codes (the passcode), answers every controller write and command to the bridged devices, and holds the single slot so the real client is refused (`StatusBusy`, the holder named). `/bridge`'s client is this repository's own (`client/client.go:143-147` already sends a token) | M | decision 8 (`/bridge` client not named as trusted) | Require a bridge token on `/bridge*` on every listener (a `--bridge-token` or the `--token`, refused to start with `--bridge` when empty), independent of `/ws`'s rule; the add-on generates it as in auth-30 (a) | yes |
| SR-P0-web-40 | medium | `controllerapi/api.go:361`; `bridgeapi/api.go:213`; `internal/daemon/http.go:57-117`; `docs/operations.md:397-399` | No Host check on the API listener, and coder/websocket's default origin rule admits an `Origin` equal to `Host`. A hostile page in a browser on the daemon's host reaches the tokenless loopback `/ws` and `/bridge` through DNS rebinding (Origin and Host both the attacker's name) and holds what auth-30 describes. The docs state that a web page cannot | M (server side); I (browser rebinding defences) | `ws:accept.go:106-126`, `:228-260` | On a tokenless listener, answer 403 to a `Host` that is not a loopback IP literal, `localhost` or `*.localhost` (Unix socket: any), before the upgrade and on every route; and refuse a WebSocket request carrying any `Origin` unless a flag lists it (`AcceptOptions.OriginPatterns` cannot express "none", so the check runs before `Accept`). Correct `docs/operations.md:397-399` | yes (a rebinding or a browser client is refused) |
| SR-P0-auth-32 | medium | `internal/daemon/run.go:205-206`; `web.go:131-147`, `:169`; `ui:fabricui/handlers_node.go:151`; `ui:fabricui/handler.go:340-344` | `--web-admin` (token mode) on a non-loopback `--web` makes every LAN client the pages' admin over plain HTTP: the token is in the open status answer. That is the node registry, erase, every pairing code and the controller's admin routes. Nothing refuses or warns; `docs/operations.md:526-528` does not say it | M | `ha2f-tm` `HR-P0-cfg-22` (the same shape there) | Refuse `--web-admin` with a `--web` beyond loopback unless `--web-admin-source` or an explicit override flag; say in the docs that the pages are plain HTTP | yes |
| SR-P0-cfg-45 | medium | `internal/daemon/run.go:181`, `:565-570`; `noderadio.go:60-63`, `:83-85`; `docs/by_design.md:198-204`; `gf:node/config.go:527-539` | `--bridge-passcode` defaults to the public test passcode and the node opens its own window on it at start while it has no fabric; any LAN device can commission it first and is then the administrator of every device a `/bridge` client declares on it. B27 refuses it only on BLE and keeps it over IP as "reachable only from the host's network", which decision 8 makes untrusted. Only the usage text warns | M | decision 8; B27 | Wizard: **(a)** a random passcode on first start, kept beside the store (as registry nodes get, `registry.go:445-459`), `--bridge-passcode` an override; (b) refuse the default without an explicit opt-in; (c) warn at start and on the status page. Reopen B27 either way | yes |
| SR-P0-cfg-46 | medium | `addon/config.yaml:49-80`; `script/run.sh:22-24`; `addon/DOCS.md:30-32` | The add-on has no passcode option: with `bridge: true` the bridge node always opens on `20202021`, and `DOCS.md` does not say so | M | — | Solved by cfg-45 (a); otherwise an add-on option `bridge_passcode` without a default and refused when public | yes |
| SR-P0-auth-33 | low | `protocol/transport.go:45-54`, `:99-115` | The default Unix socket falls back to `os.TempDir()` when `$XDG_RUNTIME_DIR` is unset: another local user can bind `/tmp/fabric-server.sock` first (clients then talk to it) or plant a file there and stop the start. The socket is 0660, so the daemon user's primary group is admitted, set by `chmod` after bind (the window has the umask's mode) | M; I (group membership) | — | Without `$XDG_RUNTIME_DIR`, refuse the default or put the socket in a 0700 directory of the daemon's own under the storage path; document the group rule | yes (default path) |
| SR-P0-auth-34 | low | `protocol/transport.go:131-147`; `docs/operations.md:391-394` | A TCP listener beyond loopback is plain HTTP: token and every frame (pairing codes, credentials sent with `set_wifi_credentials`) cross the network in clear; `?token=` puts the token into URLs and whatever logs them. No TLS option; the docs do not say so | M | — | Say it in `docs/operations.md` "Authentication" (plain HTTP; a TLS proxy or an SSH tunnel beyond the host; the header over the query); optionally `--tls-cert`/`--tls-key` (a decision) | docs only |
| SR-P0-auth-35 | low | `script/run.sh:59-61`; `internal/daemon/web.go:86-99`, `:169` | The add-on's pages bind every interface of the host although only the Ingress proxy on the Docker bridge is answered; the LAN gets a 403, the listener itself (bound-65) and the spoofing question (4.4, I: infeasible from the LAN without the handshake, needs ARP rights on `hassio`) | M (bind); I (spoofing) | `ingress-read` hop 2 (Supervisor dials the gateway `172.30.32.1`) | Bind `172.30.32.1:8099` when it exists, else keep `0.0.0.0` and record why; for the owner's live test either way | no |
| SR-P0-cfg-47 | low | `internal/daemon/run.go:707-724`; `controllerapi/attestation.go:13-16` | `--trust development` / `--enable-test-net-dcl` (the add-on's `enable_test_net_dcl`) trusts roots whose keys are public, so attestation no longer distinguishes a counterfeit; the start says nothing, and `--enable-test-net-dcl` overrides `--trust production` silently | M; I (test PAA keys public) | matterjs-server's option, cited at `attestation.go:13-16` | A start warning naming the effect; refuse `--trust production --enable-test-net-dcl` given together | a log line |
| SR-P0-seal-55 | low | `controllerapi/settings.go:93-107`; `internal/daemon/registry.go:332-347`; `docs/operations.md:235`, `:237` | #85 rated: `server.json` (Wi-Fi passphrases, Thread datasets with the network key) and `nodes.json` (registry passcodes) stay in clear also under `--seal-key-file` | M | #85 | Seal both under the same key (go-fabric's sealer over the JSON, or move them into the sealed database); until then keep the documentation; decision 11 keeps the implementation outside the fix waves unless the owner folds it | no |
| SR-P0-seal-56 | low | `addon/config.yaml:35-37`, `:49-80`; `script/run.sh:17-20`; `internal/daemon/run.go:293-295` | #84 rated: the add-on cannot seal; `/data` (A1, A2 with `keep_onboarding_codes`, A5) is in clear in the add-on's backup. A key under `/data` would be in the same backup | M; I (Home Assistant backups encrypted by default) | #84 | As #84's note: an option `seal_databases` (off), the key excluded from the backup, `DOCS.md` saying a restore without the key loses the fabric — after the Supervisor read #84 asks for | no |
| SR-P0-seal-57 | low | `internal/daemon/run.go:272`; `deploy/Dockerfile:32`; `docs/operations.md:230`; `controllerapi/settings.go:103-107`; `internal/daemon/registry.go:340-347` | The storage directory's mode is never checked or tightened (`MkdirAll` leaves an existing one; the image's `/data` is made by `mkdir -p`), against the docs' "created with mode 0700". In a directory others can write, the fixed `.tmp` names are written with `os.WriteFile`, which keeps a planted file's mode and follows a planted symlink; no `fsync` before or after the rename (a crash can lose `nodes.json` and with it the registry nodes' passcodes) | M; I (the image's umask) | — | Check the directory at start (owner, no group/other write; warn or refuse) and `chmod 0700` one the daemon created; write through `os.CreateTemp` in the directory, `Sync`, rename, sync the directory; correct the docs' sentence | no |
| SR-P0-bound-65 | low | `internal/daemon/run.go:467`; `internal/daemon/web.go:173` | Both servers set only `ReadHeaderTimeout`; after one request a keep-alive connection waits for the next one with no deadline, and neither listener caps connections. An R1 peer against the add-on's `0.0.0.0:8099` (403 per request) or a token listener (401) holds connections, goroutines and buffers without bound, in the process that runs the controller | M | `go:net/http/server.go:2187-2191`, `:3772-3777` | `IdleTimeout` (120 s) and `ReadTimeout` on both servers (the upgrade hijacks, so `/ws` is not cut), and a connection cap on each listener; one standing test that an idle keep-alive connection is closed | no |
| SR-P0-bound-67 | low | `bridgeapi/declare.go:84-125`; `bridgeapi/commands.go:261-262` | A `/bridge` declaration has no cap on its device count or a key's length (up to the 16 MiB frame); a removed key keeps its endpoint number in the node's store until `forget`, so a client cycling new keys grows the store without bound | M (no cap); I (persistence per key) | — | Cap devices per declaration and key length (bytes), with the error naming the cap; X2 measures the store growth | yes (new refusals) |
| SR-P0-auth-36 | note | `internal/daemon/web.go:136-144` | `--web-admin` together with `--web-admin-source`: the source wins without a word | M | — | Refuse both together, or log which one rules | start error |
| SR-P0-seal-58 | note | `internal/daemon/sealkey.go:98-117` | The key file's mode is checked, its owner is not, and a key file inside `--storage-path` (in the same backup) is accepted; only the usage text warns | M | — | Warn when the key file lies under `--storage-path`; check the owner is the daemon's user | a log line |
| SR-P0-leak-60 | note | `script/run.sh:66-84`; `docs/operations.md:455-457` | The add-on passes each `--bluetooth-proxy host,key` on the command line, so the ESPHome API keys are in `/proc/<pid>/cmdline`, against the docs' own advice for secrets | M | — | Pass the proxy list through one environment variable (a list form of `FABRIC_SERVER_BLUETOOTH_PROXY`) | no |
| SR-P0-cfg-48 | note | `addon/Dockerfile:34-44`; `addon/config.yaml` | The add-on runs as root with host networking and no AppArmor profile of its own; the image and the unit are hardened (4.11) | M | `ha2f-tm` T25 | Phase 3: an AppArmor profile, or record the acceptance | no |
| SR-P0-bound-66 | note | `controllerapi/api.go:178-180`, `:361-366` | No cap on concurrent `/ws` connections; each may hold 64 requests of up to 16 MiB. Reachable only past 4.1 (trusted client or auth-30) | M | — | A connection cap with a 503 before the upgrade; X2 measures | no |
| SR-P0-cite-70 | note | `notes/review/2026-11-28/README.md` ("Facts the cut rests on") | `ReadHeaderTimeout` of the API server is `internal/daemon/run.go:467` at `8c76dbe` (plan: `:464`, read at `1b8256b`); the other ranges of that list hold at the baseline | M | — | Correct the range in the phase 0 commit | no |

Counts: 1 high, 5 medium, 9 low, 6 note (21 rows). All held with this
file.

## 6. Probes for phase 2 (failing tests to write)

X1, the network:

1. **auth-30**: a second client with no credential on the add-on's
   listener form (`127.0.0.1:<port>`, empty token) runs
   `open_commissioning_window` and `remove_node` against a fixture node
   and succeeds — red until a token is required.
2. **auth-30 (a)**: `test/compat` with the python client `1.5.5` connects
   to `ws://localhost:<port>/ws?token=<t>`: the query survives and the
   handshake passes; without it, 401.
3. **auth-31**: a tokenless client takes `/bridge`, reads
   `pairing_codes`, and the declared client then gets `StatusBusy` — red
   until `/bridge` needs its token.
4. **web-40**: an upgrade to `/ws` and `/bridge` with
   `Host: evil.example:5580` and `Origin: http://evil.example:5580` on a
   tokenless loopback listener is accepted — red until it is 403; the
   same `Host` on `GET /health`.
5. **web-40**: an upgrade with `Origin: http://127.0.0.1:5580` from a
   browser-like client on the loopback listener (the decision whether any
   Origin passes).
6. **auth-32**: `--web 0.0.0.0:0 --web-admin` starts — red until refused;
   from a non-loopback address, `GET /api/v1/node/status` returns
   `csrf_token` and a write with it succeeds.
7. **auth-33**: with `XDG_RUNTIME_DIR` unset, a socket pre-bound at the
   default path by another listener: the start's behaviour.
8. **auth-35 / R4**: a request from a source other than `172.30.32.2`
   gets 403 on every page route, the bundle and `/api/v1/*` included
   (control, stays green).
9. **bound-65**: after one 403 (pages, source mode) and one 401 (token
   listener), an idle keep-alive connection is still open after
   `IdleTimeout` + 1 s — red until both servers set it.

X2, hostile peers:

10. **cfg-45 / cfg-46**: a node started from the defaults (and from the
    add-on's environment with `bridge: true`) accepts PASE on
    `20202021` — red until the default is gone.
11. **cfg-47**: `--trust production --enable-test-net-dcl` starts silently.
12. **bound-67**: a declaration of 100 000 devices, and one key of 1 MiB;
    then 1 000 declare/remove cycles of fresh keys: the store's size.
13. Device data: a label of 32 bytes of invalid UTF-8 and control
    characters, and a list attribute of the largest size go-fabric
    accepts, through a fixture device into `node_updated`/`attribute_updated`
    and `diagnostics` — the frames stay valid JSON within the high water.
14. Camera: 64 + 1 queued candidates (refusal named); a device's SDP of
    the largest size the kit accepts relayed intact.

X3, life cycle:

15. **seal-57**: a planted `server.json.tmp` (mode 0644, or a symlink)
    in the storage directory before a settings write: the result's mode
    and target.
16. **seal-55 / seal-56**: with `--seal-key-file`, `server.json` and
    `nodes.json` contain the Wi-Fi passphrase and a passcode in clear
    (documents #85 until decided).
17. **seal-58**: a key file under `--storage-path` and one owned by
    another user both start without a word.

## 7. Not settled here

- Which processes share the add-on's network namespace on a current
  Home Assistant OS, and whether the Supervisor isolates the host's
  loopback from `hassio` containers: no Supervisor or HAOS source read at
  a pin beyond `ingress-read` (auth-30, auth-35 rest on I).
- Whether matter-python-client `1.5.5` and Home Assistant's config flow
  keep a `?token=` query and send no `Origin`: not read (auth-30 (a),
  web-40's fix); X1 probes 2 and 5 settle it through `test/compat`.
- Browser defences against rebinding to loopback (Chrome's Local Network
  Access, DNS pinning): not read; web-40's rating assumes they can be
  passed.
- Home Assistant's backup encryption default (seal-56): not read.
- The window lifetime of a device node's own window at start
  (cfg-45: open until commissioned, or timed and reopened) is go-fabric's;
  `gf:node/config.go:527-539` says it opens, not for how long.
- go-fabric's camera service caps (4.7) and its debug logging of secrets
  (4.12): boundary only (decision 14).
