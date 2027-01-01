# The Home Assistant add-on

`addon/` is a Home Assistant add-on of go-fabric-server, in the form of
go-ha2fabric's: the repository is an add-on repository (`repository.yaml`),
`addon/config.yaml` the manifest, `script/run.sh` the entrypoint that maps
the options onto the daemon's environment, `.github/workflows/addon-image.yml`
the per-architecture image (`ghcr.io/thingfabric/go-fabric-server-addon-{arch}`,
HA base image + bashio + the static binary).

## Installing

1. **Settings → Apps → Install app → ⋮ → Repositories** (formerly
   *Settings → Add-ons → Add-on Store*), add
   `https://github.com/thingfabric/go-fabric-server`.
2. Install **go-fabric-server**, stop the official **Matter Server**
   add-on if it runs (both use port 5580), start this one.
3. Read the add-on's API URL with its token on the add-on's web UI (the
   status page; also in `app_configs/<slug>/api_token`, `addon_configs/`
   before Supervisor 2026.06, File editor or Samba; `DOCS.md`, *The API
   token*) and add the Matter integration with **No** to the official
   add-on and the URL `ws://localhost:5580/ws?token=<token>`
   ([home-assistant.md](home-assistant.md)).

## Options

| Option | Default | Meaning |
| --- | --- | --- |
| `port` | `5580` | the API port on loopback (`ws://localhost:<port>/ws?token=<token>`); 5580 is the official add-on's, so only one of the two runs |
| `log_level` | `info` | `critical`, `error`, `warning`, `notice`, `info`, `debug` |
| `enable_test_net_dcl` | `false` | trust the CSA test roots (devices with test certificates); OTA also asks the test-net ledger and offers its test images (uploaded images are offered without it) |
| `disable_ota` | `false` | turn the OTA push off, `--disable-ota` |
| `dcl_offline` | `false` | ask no ledger, `--dcl-offline`: OTA offers the stored images only, `get_vendor_names` answers from the snapshot |
| `regulatory_location` | `indoor-outdoor` | where the devices are used, `--regulatory-location`: `indoor`, `outdoor` or `indoor-outdoor` ([operations.md](operations.md#regulatory-location-and-country-code)) |
| `country_code` | `XX` | the country, `--country-code`: two letters A-Z, `XX` for none |
| `primary_interface` | — | the host interfaces the controller finds devices on, `--primary-interface`, `name[,name…]`; empty is every interface ([operations.md](operations.md#ports-and-network)) |
| `enable_time_sync` | `false` | give the nodes the host's time, `--enable-time-sync` ([operations.md](operations.md#time-for-the-nodes)) |
| `time_zone` | — | the time zone with it, `--time-zone`: an IANA name; empty sends none |
| `custom_cluster_poll_interval` | `60` | the seconds between two reads of the values an Eve plug does not report, `--custom-cluster-poll-interval`: 60 to 86400, `0` for none ([operations.md](operations.md#values-a-device-does-not-report)) |
| `disable_thread_table_refresh` | `false` | no daily read of the Thread nodes' tables, `--disable-thread-table-refresh` |
| `thread_diagnostics` | `false` | ask the Thread border routers around for the diagnostics of their networks, `--thread-diagnostics` ([operations.md](operations.md#thread-diagnostics)) |
| `thread_rest_probe_port` | `8081` | the TCP port of their REST API, `--thread-rest-probe-port` |
| `keep_onboarding_codes` | `false` | keep the pairing code of each device paired in the add-on's own commissioning mode and show it in the pages' onboarding inventory, `--controller-keep-onboarding-codes`; the database then holds one setup code per device (`DOCS.md`) |
| `bridge` | `false` | also run the bridge half (`/bridge`) and its bridge node |
| `bridge_port` | `5540` | the bridge node's Matter port |
| `require_existing_store` | `false` | start no half whose database is missing or empty, `--require-existing-store` ([operations.md](operations.md#a-missing-database)) |
| `bluetooth_proxies` | `[]` | ESPHome Bluetooth proxies to commission BLE devices through, each `host[:port][,key]` (the base64 API encryption key); passed as the list `FABRIC_SERVER_BLUETOOTH_PROXY`, off the command line ([operations.md](operations.md#bluetooth-through-esphome-proxies)). The add-on has no `host_dbus` and no `--bluetooth-adapter` |
| `surface_extensions` | `[]` | the ahead-of-matter.js register IDs the bridge node enables, joined into `--bridge-extensions` ([operations.md](operations.md#surface-policies)) |
| `surface_level` | — | the specification level of the bridge node, `--bridge-spec-level`; unset is `1.6.1` |
| `surface_profiles` | `[]` | the controller profiles of the bridge node, joined into `--bridge-profile` |

The add-on has no option for the first node's own radio and Wi-Fi
(`--bridge-bluetooth-adapter`, `--bridge-wifi-interface`): its host already
has a network and it keeps no system-bus access; they are the standalone
daemon's ([operations.md](operations.md#a-node-without-a-network-bluetooth-and-wi-fi-on-the-daemons-host)).

Nor has it one for `--revocation-sets-dir` and `--certificates-dir`: `run.sh`
passes the folders `/config/revocation-sets` and `/config/certificates` when
they are there. The container sees only its mapped folders, so a path option
would add nothing
([operations.md](operations.md#revocation-sets-and-own-paa-certificates)).

The controller's database and the server's settings live under `/data`
(`fabric-server.db`, `server.json`, `bridge.db`, `api_token`, with
**bridge** `bridge-credentials.json`, the OTA image store `ota/`). The
add-on is backed up hot (#134): `backup_pre` and `backup_post` run
`fabric-server --backup snapshot|remove` against the daemon's backup socket
`/run/fabric-server/backup.sock`, `backup_exclude` leaves the live stores
out and keeps their snapshots, and a stopped add-on's daemon wrote them at
its stop (`--snapshot-on-stop`; operations.md, Hot backup). `ota/` is `backup_exclude`: ledger images are fetched again, uploaded ones uploaded again.

## Network and Ingress

The add-on runs with `host_network: true`: Matter needs the host's IPv6 link
and mDNS. The API listens on `127.0.0.1` only, behind a token
(`--token-file /data/api_token`, created by the daemon on the first start,
mode 0600; `run.sh` creates it first when missing, in the same format):
every process in the host's network namespace — another add-on with host
networking, a host service — reaches loopback, and none of them is trusted
with the controller. `run.sh` copies it to the add-on's config folder
(`map: app_config`, `/config/api_token`, 0600, written only when missing
or different, never logged), where an admin reads it with the File editor
or Samba. The pages' status page shows the API URL with the
token and the token itself to the pages' administrator, a Home Assistant
administrator (below), each hidden until revealed (go-fabric-ui
`Options.HostSecrets`, since go-fabric-ui v0.17.0); the config-folder
copy stays. A file `api_token.new` there, empty or with 64 hex digits, gives the
add-on a new token at its next start (`addon/DOCS.md`, *The API token*). The map type `app_config` needs Supervisor 2026.06.0 or later
(the folder was `addon_configs` before it). The pages
(go-fabric-ui: the controller's, and the bridge node's with **bridge** on)
are on the Ingress port 8099, bound to the hassio gateway `172.30.32.1`, the
address the Supervisor's proxy dials. While the host does not have that
address yet, the daemon says so and opens the listener once it is there
([operations.md](operations.md#what-a-start-does)); it puts the pages on no
other address. A device on the LAN that routes the gateway's address
through the host may still reach the listener, so the daemon answers only the
Ingress proxy (`172.30.32.2`, `--web-admin-source`), which authenticates the
user.

The pages' administrator is a Home Assistant administrator
(`--web-admin-homeassistant`, in go-ha2fabric's shape): a request of the proxy
whose `X-Remote-User-Groups` lists `system-admin`. The Supervisor sets that
header from 2026.10.4 on and drops one the client sends (supervisor
`supervisor/api/ingress.py` lines 406-419 at 2026.10.4); an older one forwards
the client's. So the daemon reads the Supervisor's version (`GET
http://supervisor/info`, over `SUPERVISOR_SOCKET` or with `SUPERVISOR_TOKEN`),
at the start, every 30 s until it has one and every 10 minutes after. Below
2026.10.4, or while the version is not known, nobody is the administrator: the
pages show the status with the warning `supervisor_too_old` or
`supervisor_unknown`, and the log says so (`fabricserver.supervisor`,
`fabricserver.supervisor.unreadable`). The manifest states `panel_admin: true`,
the Supervisor's default, with which it refuses other users itself from
2026.10.2 on.

The proxy forwards the browser's `Host` and
`Origin` unchanged and authenticates the user, so the add-on also names it
`--web-proxy-source`: its requests pass go-fabric-ui's host check under
the name the browser uses (`Options.AllowHost`, `fabricui/options.go:333-343` at v0.17.0)
and no host list is configured. A reverse proxy in front of Home
Assistant must forward `Host` unchanged: one that rewrites it makes the
`Origin` differ, and admin writes answer 403 `origin_not_allowed`.

The add-on runs with host networking under its own AppArmor profile,
`addon/apparmor.txt`, with `apparmor: true` in the manifest, as the whole
add-on family does. The profile allows
s6-overlay's init, `run.sh` and the daemon; the host's network (UDP and
TCP over IPv4 and IPv6, mDNS multicast on 5353, netlink); Unix sockets,
the hot backup's `/run/fabric-server/backup.sock` among them; reads of the
image; and writes under `/data`, the config folder `/config`, and `/run`
and `/tmp` for s6-overlay and bashio. The daemon has a child profile of its
own inside it: it starts no program, writes only under `/data`, `/config`,
`/run/fabric-server` and `/tmp`, and keeps one capability
(`dac_override`, for files a user puts into `/config` under another owner).
The Supervisor loads the file under
the installed slug at install, update and rebuild and refuses a file
without exactly one `profile` line (supervisor `supervisor/utils/apparmor.py`
lines 11-82, `supervisor/apps/app.py` lines 1506-1541 at 35a0ef4). Enforcement can
only be tested on a real Supervisor with AppArmor: here the profile is
only parsed (`apparmor_parser -QK -T`). It was run on Home Assistant OS
19.0.rc1 with Supervisor 2026.12.5 on amd64: start, the pages,
commissioning and control of a device, sealed databases, the hot backup, a
restart, a stop and a restore work under it. Not run there: aarch64,
Bluetooth proxies and a firmware update.

A denial shows first in the add-on's own log, as `permission denied` at what
the daemon tried. Do not take a host log without `apparmor="DENIED"` as
proof that nothing was denied: Home Assistant OS runs an audit daemon, and on
19.0.rc1 a denial provoked with a rule left out did not appear in the host
log that the Supervisor serves (`ha host logs`). On a host without an audit
daemon the kernel log has the line.

The daemon stays root inside the container. The
Supervisor creates its API socket `supervisor.sock` root-owned with mode
`0600`; who reaches it is a matter of which containers get the mount
(supervisor `supervisor/api/sockets.py` lines 79-80 at 35a0ef4), so a daemon dropped
to an unprivileged user could not reach it, and with it not read the
Supervisor's version (above). The family keeps one shape, and dropping
privileges needs an answer to that socket question first. Root also
keeps `/data` as it is: no ownership change on update.

The manifest declares the Supervisor's application watchdog,
`watchdog: "http://[HOST]:[PORT:8099]/livez"`. When the user turns the
add-on's watchdog on, the Supervisor asks it every 120 s and restarts the
add-on after two failures in a row; an answer below 300 is healthy
(supervisor `supervisor/apps/app.py` lines 1104-1145,
`supervisor/misc/tasks.py` lines 47, 94 and 338-365 at 35a0ef4). With host networking `[HOST]` is the
Supervisor network's gateway, `172.30.32.1` (`supervisor/docker/app.py`
lines 191-194, `supervisor/docker/network.py` lines 183-185). The API listens on loopback
only, so the probe cannot land there; it lands on the pages' listener,
bound to that gateway. `GET /livez` there answers `200 ok` whenever the
pages' server serves, independent of the controller, the API halves and
the device nodes, to the Ingress proxy's address (`--web-admin-source`,
`172.30.32.2`) under a `Host` that is the IP address the connection
arrived at, which is what an HTTP client asking
`http://172.30.32.1:8099/livez` sends and the Ingress, which forwards the
browser's `Host`, does not. Every other client is still refused 403,
and without `--web-admin-source` the daemon serves no `/livez`.
`GET /health` on the API keeps its meaning. That the Supervisor's probe
comes from `172.30.32.2`, the Supervisor's own address on its network
(`supervisor/docker/network.py` lines 188-190), is inferred and not yet observed on
a Supervisor; were it to come from elsewhere, the probe would get 403 and
the watchdog would restart the add-on. The pages start after the
controller and the device nodes started, so a probe in that window gets
no answer; the Supervisor's first failure is only a warning.

## Updating to the token (after 0.10.0)

The API token is new: after the update the Matter integration's stored URL
`ws://localhost:5580/ws` is refused (401). The integration has no
Reconfigure step: **Add integration → Matter**, **No** to the official
add-on, and the URL with `?token=<token>` updates the existing entry and
reloads it (Home Assistant core `matter/config_flow.py`,
`_async_create_entry_or_abort`, at 2026.11.3). Removing the entry and
adding it again would delete Home Assistant's device and entity registry
entries of every Matter device; the devices stay paired in the add-on
either way.

## Updating from 0.9.3

The first start upgrades the stores one way (go-fabric v0.25.0 and
later): back up the add-on (or `/data`'s `fabric-server.db` and
`bridge*.db`) before the update; the upgraded files do not run on 0.9.3.

A fabric label beyond 32 bytes stored in the database — 0.9.3 admitted 32
characters, so a label with umlauts or CJK characters may exceed it, set
through `set_default_fabric_label` or the pages — is cut to 32 bytes
between two characters when the controller loads it, with a warning, and
saved back (go-fabric v0.26.0, #587).

## No discovery

The manifest has no `discovery` key: Home Assistant's Matter config flow
acts on the official add-on's slug only (`config_flow.py:272-273` at
`2026.11.0`), so a discovery message of this add-on would be aborted.

## Versions

`addon/config.yaml`'s `version` is `internal/version.Version` and the image
tag; `make version-check` (also run by `make release`) fails when they or
the `changelog.md` section disagree.
