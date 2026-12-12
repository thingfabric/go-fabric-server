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
| `keep_onboarding_codes` | `false` | keep the pairing code of each device paired in the add-on's own commissioning mode and show it in the pages' onboarding inventory, `--controller-keep-onboarding-codes`; the database then holds one setup code per device (`DOCS.md`) |
| `bridge` | `false` | also run the bridge half (`/bridge`) and its bridge node |
| `bridge_port` | `5540` | the bridge node's Matter port |
| `bluetooth_proxies` | `[]` | ESPHome Bluetooth proxies to commission BLE devices through, each `host[:port][,key]` (the base64 API encryption key); passed as the list `FABRIC_SERVER_BLUETOOTH_PROXY`, off the command line ([operations.md](operations.md#bluetooth-through-esphome-proxies)). The add-on has no `host_dbus` and no `--bluetooth-adapter` |
| `surface_extensions` | `[]` | the ahead-of-matter.js register IDs the bridge node enables, joined into `--bridge-extensions` ([operations.md](operations.md#surface-policies)) |
| `surface_level` | — | the specification level of the bridge node, `--bridge-spec-level`; unset is the pin's |
| `surface_profiles` | `[]` | the controller profiles of the bridge node, joined into `--bridge-profile` |

The add-on has no option for the first node's own radio and Wi-Fi
(`--bridge-bluetooth-adapter`, `--bridge-wifi-interface`): its host already
has a network and it keeps no system-bus access; they are the standalone
daemon's ([operations.md](operations.md#a-node-without-a-network-bluetooth-and-wi-fi-on-the-daemons-host)).

The controller's database and the server's settings live under `/data`
(`fabric-server.db`, `server.json`, `bridge.db`, `api_token`, with
**bridge** `bridge-credentials.json`, the OTA image store `ota/`). The
backup is hot (#134, `backup: hot`): the Supervisor runs
`/usr/bin/fabric-server-backup-pre` in the running container before the
copy and `/usr/bin/fabric-server-backup-post` after it
(`script/backup-hook.sh`, one script under two names), which ask the
daemon for the snapshots and delete them
([operations.md, Hot backup](operations.md#hot-backup)); `*.db` and its
`-journal`, `-wal` and `-shm` are `backup_exclude`, so the backup holds
the snapshots and not the live stores. A stopped add-on runs no hook: the
daemon copied its closed stores at its stop (`--snapshot-on-stop`, which
`run.sh` sets). `ota/` is `backup_exclude` too (D6 of brief S17): ledger
images are fetched again, uploaded ones uploaded again.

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
or Samba (decision 22). The pages' status page shows the API URL with the
token and the token itself to the pages' administrator, the Ingress proxy
(`--web-admin-source`), each hidden until revealed (go-fabric-ui
`Options.HostSecrets`, since go-fabric-ui v0.17.0); the config-folder
copy stays. The map type `app_config` needs Supervisor 2026.06.0 or later
(the folder was `addon_configs` before it). The pages
(go-fabric-ui: the controller's, and the bridge node's with **bridge** on)
are on the Ingress port 8099, bound to the hassio gateway `172.30.32.1`
(the address the Supervisor's proxy dials) when the host has it, else on
every interface (the start logs which); on every interface that
listener is on the LAN too, so the daemon answers only the Ingress proxy
(`172.30.32.2`, `--web-admin-source`), which authenticates the user and is
the pages' administrator. The proxy forwards the browser's `Host` and
`Origin` unchanged and authenticates the user, so the add-on also names it
`--web-proxy-source`: its requests pass go-fabric-ui's host check under
the name the browser uses (`Options.AllowHost`, `fabricui/options.go:333-343` at v0.17.0)
and no host list is configured. A reverse proxy in front of Home
Assistant must forward `Host` unchanged: one that rewrites it makes the
`Origin` differ, and admin writes answer 403 `origin_not_allowed`.

The add-on runs as root with host networking under the Supervisor's
default AppArmor profile; it ships no profile of its own. A profile needs
the Supervisor to load and enforce it, which no test here can run, and a
wrong one stops the add-on on start; it waits for an owner live test
(SR-P0-cfg-48).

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
