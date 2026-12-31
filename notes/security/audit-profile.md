# Security audit profile

What a security audit of this repository starts from: who could attack, where
input enters, what already checks it, and how the code is cut into slices. It
is the input of the owner's `security-audit` method, which is shared by several
repositories and kept outside this one.

This page describes structure and assumptions. It never names an open finding;
a vulnerability is reported as the organisation's
[`SECURITY.md`](https://github.com/thingfabric/.github/blob/main/SECURITY.md)
says.
The operator's view (flags, files, authentication, sealing) is in
[`docs/operations.md`](../../docs/operations.md), the wire in
[`docs/protocol.md`](../../docs/protocol.md), the add-on in
[`docs/addon.md`](../../docs/addon.md); none of it is repeated here.

## What is worth protecting

1. **The controller's fabric.** Its certificate authority, operational and group
   keys in `fabric-server.db`. Whoever has them is an administrator of every
   paired device, locks included.
2. **Control of the paired devices** through `/ws` and the pages, and of what
   the bridge half answers to its controllers.
3. **Network credentials.** Wi-Fi passwords and Thread datasets in
   `server.json`.
4. **The credentials of the server itself.** The API token, the seal key, the
   passcodes in `nodes.json` and `bridge-credentials.json`, the encryption keys
   of the ESPHome proxies, kept onboarding codes, and every backup of these.
5. **The trust decision at commissioning.** Attestation roots, revocation sets,
   and which firmware image is offered to a device.
6. **The host.** The add-on runs in the host's network namespace.
7. **Availability.** One daemon serves every paired device.
8. **Personal data.** Device names, states, addresses, diagnostic reports.

## Attackers

| Attacker | Has | In scope |
|---|---|---|
| Device on the LAN | reaches the Matter UDP ports and mDNS, and the API or the pages where the operator binds them beyond loopback | yes, the reference attacker |
| Local process or container in the host's network namespace | reaches loopback listeners | yes; what a loopback listener without a token gives it is accepted, see below |
| Web page in a browser that reaches a listener | requests from the browser, DNS rebinding | yes |
| Home Assistant user without administrator rights | the add-on's Ingress, as far as Home Assistant and the Supervisor admit the user | yes |
| Paired or commissionable device | attribute values, names, events, attestation, DNS-SD records, camera payloads | yes: it must not reach beyond its own node data |
| Controller paired with a device node | writes and commands under the node's access control | yes |
| `/bridge` client | the credential and the declaration of a node's devices | yes for parsing and resource use |
| `/ws` client with the credential | every command of the controller half | authorization is accepted, see below; parsing, resource use and secrets in logs are in scope |
| Host on the network path | answers of the ledger, of image servers, border routers and ESPHome proxies | yes |
| Anyone in Bluetooth range | the commissioning radio, where the operator turned it on | yes |
| Holder of a copy of the storage directory or a backup | the files, with or without the seal key | yes |
| Operator, root on the host | flags, environment, files | no, but an operator's file must not turn a check off silently |

## Entry points

| Entry point | Default | Protection | Code |
|---|---|---|---|
| API listener `--listen`, plain HTTP | binary: Unix socket `$XDG_RUNTIME_DIR/fabric-server.sock`, mode 0660, no token; image and systemd unit: `127.0.0.1:5580`, no token; add-on: `127.0.0.1:<port>`, always with a token | without a token TCP is loopback only and a Host list applies; a token is mandatory beyond loopback, and with `--bridge` on any TCP listener; an empty one stops the start; connections are bounded in all and per source, a write that stalls ends one, wrong tokens are throttled per source | `protocol/transport.go` (`CheckListen`, `CheckBound`, `RequireToken`, `AllowHosts`), `internal/daemon/guard.go` |
| `/ws`, controller half | on (`--controller`) | the listener's token, if set, with no roles; same-host Origin rule; limits on connections, frames, requests in flight | `controllerapi/api.go`, `conn.go`, `dispatch.go` (`handlers`) |
| `/bridge`, `/bridge/{key}`, bridge half | off (`--bridge`) | token on TCP; one client per node; caps on devices, key length, nesting and the state held; a lock's codes, schedule and lockout are checked before its client is asked | `bridgeapi/api.go`, `conn.go`, `declare.go`, `doorlock.go`, `lockrecords.go` |
| `POST /ota-upload/<id>` | on, unless `--disable-ota` | token if set; single-use random id with a short life, bound to the client that asked for it; size limit, for one and for all kept | `controllerapi/ota_http.go`, `ota_upload.go`, `internal/otastore/` |
| `GET /health`, `/metrics`, `/schema`, `/schema/declaration` | on | the listener's token, if set; `/metrics` publishes a filtered set of variables | `internal/daemon/http.go` |
| Pages `--web`, a plain HTTP listener of its own | off; add-on: on, port 8099, see Ingress | Host list (`--web-allowed-hosts`); status only unless an admin mode is set | `internal/daemon/web.go` (`webHandler`), go-fabric-ui |
| Pages as admin, `--web-admin` | off | the API token is the admin secret; without a token the start needs `--web-admin-unauthenticated` | `internal/daemon/guard.go` (`checkWebAdmin`), `web.go` |
| Pages as admin, `--web-admin-source` | off; add-on: `172.30.32.2` | only this source address is answered, and it is admin; with `--web-admin-homeassistant` only the requests whose user the Supervisor, 2026.10.4 or later, states to be an administrator; an address local processes share needs `--web-admin-unauthenticated` | same, `internal/daemon/ingress.go` |
| Add-on Ingress | on | Supervisor's proxy authenticates the user; the listener is on the Supervisor network's gateway when the host has it, otherwise the pages do not start; admission by the source address, administration by the user's groups | `addon/config.yaml`, `script/run.sh`, `internal/daemon/ingress.go` |
| `/livez` on the pages' listener | with `--web` | answers liveness only | `internal/daemon/web.go` (`livez`) |
| Hot backup socket `--backup-socket` | off; add-on: on | Unix socket mode 0600 | `internal/daemon/backup.go` |
| Controller's Matter UDP, `--matter-listen` | on with the controller half, `[::]:0` | Matter's own sessions | go-fabric `controller/` |
| Device nodes' Matter UDP, `--bridge-listen` | off without `--bridge`; then `:5540` and the ports after it, every interface | Matter's own sessions; a commissioning window only on request, unless `--bridge-window-while-unpaired` | `internal/daemon/nodes.go`, `registry.go`, go-fabric `node/` |
| mDNS | on, multicast | parsing in go-fabric; `--primary-interface`, `--bridge-mdns-interfaces` narrow it | go-fabric |
| Bluetooth peripheral and Wi-Fi of the first device node | off; not in the add-on | refused with the public test passcode; needs `--bridge` | `internal/daemon/noderadio.go` |
| Files the operator puts in place: `--revocation-sets-dir`, `--certificates-dir` | none; add-on: two folders of its config folder, if they exist | an invalid file is logged and skipped; an unreadable revocation directory stops the start; test roots count only in development trust | `internal/daemon/trustfiles.go` |
| Storage directory: databases, `server.json`, `nodes.json`, snapshots | directory created 0700, the JSON files written 0600 | optional sealing; an instance lock on the directory and on each store; wider modes are set back | `internal/daemon/run.go`, `registry.go`, `controllerapi/settings.go`, `internal/sealfile/` |
| Flags, `FABRIC_SERVER_*`, token and key files | set by the operator | token and key files readable by others stop the start | `internal/daemon/run.go` (`ParseFlags`), `guard.go`, `sealkey.go` |
| Data of paired devices: attributes, events, camera and WebRTC messages | from commissioning on | decoded by go-fabric, rendered to JSON here | `controllerapi/values.go`, `cache.go`, `camera_wire.go`, `provider_payload.go` |
| `import_test_node` | through `/ws` | JSON dump decoded into nodes held in memory | `controllerapi/testnodes.go` |

## Outbound connections

| To | Trust | Code |
|---|---|---|
| CSA production ledger | HTTPS; vendor names, update information; none with `--dcl-offline` | `internal/daemon/ota.go`, go-fabric |
| CSA test ledger | only with `--enable-test-net-dcl` | same |
| Image server the ledger names | HTTPS address from the ledger; size and time limits | same |
| Thread border routers' REST, port 8081 | off (`--thread-diagnostics`); plain HTTP, addresses from DNS-SD | `internal/daemon/threaddiag.go`, go-fabric `thread/otbr` |
| ESPHome Bluetooth proxies, port 6053 | off (`--bluetooth-proxy`); encrypted only when the entry carries a key | `internal/daemon/run.go`, go-fabric `ble/esphome` |
| BlueZ and wpa_supplicant on the system D-Bus | off (`--bluetooth-adapter`, `--bridge-bluetooth-adapter`, `--bridge-wifi-interface`) | `internal/daemon/run.go`, `noderadio.go`, go-fabric `ble/bluez`, `wifi/wpasupplicant` |
| Matter devices, on UDP and TCP | the fabric's certificates; attestation at commissioning | go-fabric |
| A daemon's `/health` (`--health-check`), a daemon's backup socket (`--backup`) | the operator's address; the probe sends the token | `internal/daemon/run.go`, `backup.go` |
| This server, from a Go program | the program's address and token; no redirect followed | `client/` |
| The Supervisor's `/info` | add-on only; no proxy, no redirect; its version decides whether the pages have an administrator | `internal/daemon/ingress.go` |

`--issue-url` is a link the browser opens; the daemon does not connect to it.

## Expected from libraries

The version is the one in `go.mod`.

| Module | Expectation |
|---|---|
| go-fabric | a message without a valid session or an open commissioning window changes no state of a controller or a device node |
| go-fabric | a node without an open window accepts no PASE; a requested window has a passcode of its own |
| go-fabric | access control is applied to every read, write and invoke before a hook of the bridge half is called |
| go-fabric | a device whose attestation is refused does not become a node of the controller; an installed revocation set is applied at commissioning |
| go-fabric | in production trust neither a test root nor a `--certificates-dir` file without the production mark is trusted |
| go-fabric | the ledger client and the image download refuse a private or loopback address and stop at their size limits |
| go-fabric | an image reaches a device only after consent for that node, and its header and digest are checked |
| go-fabric | `NewAESGCMSealer`, `controller.Reseal`, `node.Reseal`: no listed secret stays in clear in a sealed store; a wrong key is an error, never an empty store |
| go-fabric | the public variant of a diagnostic report hashes identifiers and drops secrets, the host sections of this repository included |
| go-fabric | the log records at every level carry no key, passcode or dataset (they reach stderr and the pages' log) |
| go-fabric `ble/esphome` | with a key the connection is authenticated before the first command; the key appears in no error or log |
| go-fabric `thread/otbr` | answers are bounded, redirects are not followed, only addresses on the host's networks are asked |
| go-fabric-ui | every writing route and every route that shows a secret asks `Options.Admin` first; without an admin mode the pages are read only |
| go-fabric-ui | the admin secret is throttled per source, and a change from a foreign Origin is refused |
| go-fabric-ui | the Host list applies to every route; `AllowHost` lifts only this check |
| go-fabric-ui | names from devices and clients are escaped in the pages |
| `coder/websocket` | without options `Accept` refuses an Origin whose host is not the request's Host; the read limit ends a connection before the whole message is in memory |

## Checks that already run

| Check | Covers | Does not cover |
|---|---|---|
| `ci.yml`: golangci-lint with gosec, vet, race tests, coverage floors | all Go code | gosec leaves out tests, `cmd/`, `examples/` and G104 |
| `ci.yml`: govulncheck, licence check, gitleaks over the history | dependencies, secrets in the repository | |
| CodeQL | Go | shell, workflows, Python; an alert does not fail the run |
| `ci.yml`, workflow lint: actionlint and zizmor | the workflows | the shared workflows of the organisation |
| Fuzz targets, a short run on every pull request | request decoding, listen address, token and Host checks, settings, seal key, registry, declarations, patches, results, camera arguments, test node import, logged arguments | files of the trust directories, image upload |
| `TestEveryRouteBehindTheToken` | every route of the API listener asks for the token | the pages' routes |
| `TestBrowserOrigin`, `TestSecretsNotLogged`, `TestHostileLabelReachesWsAsValidJSON`, `TestNoGoroutineLeakPerClient` | Origin rule, secrets in logs, device strings on `/ws`, goroutines per client | |
| `internal/arch` | go-fabric is used through its facades only | |
| shellcheck, `test-addon`, `test-scripts`, action pin check | `script/`, the add-on's start script, pinned actions | AppArmor on a running Supervisor |
| `release.yml`, `addon-image.yml` | tag on a commit of `main` whose required checks passed, builds without write rights, provenance attestations, digest-pinned base images | |
| `nightly.yml`, `cert.yml` | race run on macOS, branch protection; matter.js's certification suite | neither is a gate for a merge |

## Accepted by decision

Not findings. An audit may question a decision, and then says so.

| Decision | Where recorded |
|---|---|
| whoever holds the API credential uses the whole controller; there are no roles on `/ws` | `docs/operations.md`, Authentication |
| a loopback listener without a token admits every local user and process of the network namespace | same |
| plain HTTP; TLS is a proxy's task; the token may come as `?token=` | same |
| the API's Unix socket admits the group of the daemon's user | same |
| pages: a source address as admission, and an admin without a credential after an explicit flag | `docs/operations.md`, The pages |
| kept onboarding codes are off, and are on the pages for an admin, not on `/ws` | `docs/protocol.md`, Extensions |
| sealing is off by default, one-way, and gives confidentiality without integrity | `docs/operations.md`, Sealing at rest |
| a bridged lock's codes are kept in the node's store; unsealed, their key is in the same file | `docs/operations.md`; `docs/by_design.md`, B45 |
| backup snapshots hold the stores' keys | `docs/operations.md`, Hot backup |
| the add-on's seal key and token copy are in its config folder and so in its backups | `addon/DOCS.md` |
| the add-on uses host networking, and its daemon is root in the container under an AppArmor profile | `docs/addon.md`, `addon/DOCS.md` |
| revocation is checked only against the operator's sets, which are read at start and stay in place | `docs/by_design.md`, B32 |
| a `*.prod.paa.*` file of the operator is trusted as a production root | `docs/operations.md`, Revocation sets and own PAA certificates |
| test roots only with a flag; attestation stays strict with it | `docs/by_design.md`, B28 |
| uploaded images are offered without the test ledger flag; only `update_node` consents to an update | `docs/operations.md`, OTA |
| border routers are asked without authentication, only on request of the operator | `docs/by_design.md`, B39 |
| one bridge client per node; writes and commands reach it only where it opted in | `docs/by_design.md`, B11, B12 |
| the node's radio is the first node's and the standalone daemon's only, never with the public test passcode | `docs/by_design.md`, B24, B25, B27 |
| a node's certificate is renewed by command, never unasked | `docs/by_design.md`, B36 |
| minor and patch updates of Go modules by Dependabot merge on their own, except this family's; those of actions and base images wait | `.github/workflows/dependabot-auto-merge.yml` |

## Slices

Topics are the letters of the method's topic list. One slice is one trust
boundary, small enough to be read completely in one pass.

| # | Slice | Files | Topics | Last audit |
|---|---|---|---|---|
| 1 | Listeners, credential, start rules | `cmd/`, `protocol/transport.go`, `internal/daemon/{run,guard,http,owner_unix,owner_other}.go` | A, C, D, I | 2026-12-31, `0e7bdc6` |
| 2 | Pages and their admin modes | `internal/daemon/{web,controllerui,operation,reports,serverreport}.go` | A, B, C, D, I | 2026-12-31, `0e7bdc6` |
| 3 | Connections and dispatch | `protocol/` without `transport.go` and `schema/`, `controllerapi/{api,conn,dispatch,events,cache,errors,reports}.go` | E, I, J | 2026-12-31, `0e7bdc6` |
| 4 | Commissioning, trust and fabric commands | `controllerapi/{cmd_commission,cmd_acl,cmd_group,cmd_node,cmd_icd,cmd_certificate,fabriclist,attestation,backend}.go`, `internal/daemon/trustfiles.go` | A, B, E, I, M | 2026-12-31, `0e7bdc6` |
| 5 | Device interaction | `controllerapi/{cmd_interact,cmd_atomic,cmd_subscribe,cmd_autosubscribe,cmd_topology,cmd_thread,paths,values,testnodes,clusters}.go`, `internal/daemon/{refresh,timesync,threaddiag}.go`, `cluster/custom/` | E, H, J, M | 2026-12-31, `0e7bdc6` |
| 6 | Camera and WebRTC | `controllerapi/{cmd_camera,camera_errors,camera_events,camera_wire,provider_payload}.go` | E, I, J | 2026-12-31, `0e7bdc6` |
| 7 | Secrets at rest, backup, logs | `controllerapi/{settings,host,datasetidentity,redact,cmd_server}.go`, `internal/sealfile/`, `internal/daemon/{sealkey,backup}.go` | F, G, I, J | 2026-12-31, `0e7bdc6` |
| 8 | Firmware updates and the ledger | `controllerapi/{ota,ota_http,ota_upload,cmd_ota}.go`, `internal/otastore/`, `internal/daemon/ota.go` | E, G, H, J | 2026-12-31, `0e7bdc6` |
| 9 | Bridge half | `bridgeapi/` | A, B, E, J, M | 2026-12-31, `0e7bdc6` |
| 10 | Device nodes, registry, radio | `internal/daemon/{registry,nodes,noderadio,surface,teardown}.go` | A, D, G, I, J, M | 2026-12-31, `0e7bdc6` |
| 11 | Go client and example host | `client/`, `examples/` | E, H, I | 2026-12-31, `0e7bdc6` |
| 12 | Delivery | `.github/`, `Makefile`, `deploy/`, `addon/`, `script/`, `internal/gen/`, `internal/version/`, `test/` | D, I, K | 2026-12-31, `0e7bdc6` |

The Matter protocol is audited in go-fabric and the pages' handlers in
go-fabric-ui; here only how they are used. `protocol/schema/`,
`bridgeapi/clusters_gen.go` and the generated part of `cluster/custom/` are
output of `internal/gen/`: the generator is read, not its output.
