# Home Assistant's Matter integration

go-fabric-server's `/ws` speaks the WebSocket API of matterjs-server at
schema 15, the contract the Matter integration of Home Assistant (core
`2026.12.0`, `homeassistant/components/matter/`; its camera platform since
core 2026.11) speaks through `matter-python-client==1.6.1` (its
`manifest.json:13` at `2026.12.0`). The integration is pointed at the server by
its URL; it never selects the server on its own.

## Pointing the integration at the server

1. Run the server on the Home Assistant host with its API on loopback:
   the add-on ([addon.md](addon.md)) does that, or
   `fabric-server --listen 127.0.0.1:5580 --token-file <file>`. Home
   Assistant sends the token in the URL's query, `?token=<token>`
   (matter-python-client 1.6.1 hands the URL to aiohttp unchanged;
   `test/compat` connects that way).
2. In Home Assistant: **Settings → Devices & services → Add integration →
   Matter**.
3. On a Home Assistant OS or Supervised installation the flow asks whether
   to use the official Matter Server add-on: answer **No** (submit with
   the checkbox cleared).
4. Enter the URL `ws://localhost:5580/ws?token=<token>` — the flow's
   default (`config_flow.py:41`, `DEFAULT_URL`, at `2026.12.0`) with the token appended —
   or `ws://<host>:<port>/ws?token=<token>` when the server runs
   elsewhere (plain HTTP: [operations.md](operations.md#authentication)).
   Without a token (a loopback listener without `--token`) the plain URL
   works, but every local process then has the controller.

Only one of the official add-on and this server can run on a host: both
listen on port 5580, and the controller needs the host's Matter port and
mDNS.

## Why it is never selected automatically

The integration acts on a Supervisor discovery only from the official
add-on: `async_step_hassio` aborts with `not_matter_addon` unless the
discovery's slug is `core_matter_server` (`config_flow.py:272-273`,
`ADDON_SLUG` in `const.py:9`, at `2026.12.0`), and `async_step_on_supervisor`
installs and starts that add-on when the answer is yes. This server's
add-on therefore sends no discovery, and the URL step above is the way in.

## What the integration calls

After `connect` the integration calls `start_listening`,
`set_default_fabric_label`, `commission_with_code`,
`commission_on_network`, `set_wifi_credentials`,
`set_thread_operational_dataset` (`set_thread_dataset`),
`open_commissioning_window`, `remove_node`, `remove_matter_fabric` (a
`device_command`), `interview_node`, `ping_node`, `node_diagnostics`,
`get_network_topology`, `send_device_command` and `write_attribute` (the
entities' control), `get_diagnostics`, `check_node_update` and
`update_node` (the update entity), and the camera's `camera_snapshot`,
`camera_start_stream`, `camera_provide_ice_candidates` and
`camera_stop_stream`; it reads `get_nodes` and `get_node` from the client's
copy and subscribes to `attribute_updated`, `node_added`, `node_updated`,
`node_removed`, `endpoint_added`, `endpoint_removed`, `node_event`,
`network_topology_updated`, `webrtc_callback` and `camera_session_ended`.
`node_diagnostics` is computed in the client from `get_node_ip_addresses`
and the node data. `test/compat/ha-commands.txt` holds the list with the
call sites at core `2026.12.0`, and the CI job `compat-python` runs every
entry with the pinned client against the daemon and a commissioned device,
failing when one is not exercised ([compat.md](compat.md)). Every call is
answered ([protocol.md](protocol.md#commands)).

The update entity works on the server's OTA push
([protocol.md](protocol.md#ota)): it asks `check_node_update` every 12
hours, installs with `update_node` and follows the progress through the
requestor's UpdateState and UpdateStateProgress, so a device shows an
update entity only when it has an OTA Requestor with UpdatePossible,
UpdateState and UpdateStateProgress
(`homeassistant/components/matter/update.py:33`, `:310-316` at core
2026.12.0), and an install is refused while UpdatePossible is false
(`:249-252`). Updates come from the CSA's production ledger; an update of
another source (`update_source` `test-net-dcl` or `local`: the test net
with `--enable-test-net-dcl`, or an uploaded image, offered without that
flag) carries Home
Assistant's warning that it is installed at one's own risk (`update.py:181-196`
at core 2026.12.0).
Only an install starts an update; the server never consents on its own.
With `--disable-ota` the entity shows no update: the check answers
`UpdateCheckError`, the install `UpdateError`, which it handles.

Devices on BLE need a BLE backend and a stored Wi-Fi or Thread credential:
`--bluetooth-proxy` (ESPHome Bluetooth proxies, the add-on's
`bluetooth_proxies` option; [operations.md](operations.md#bluetooth-through-esphome-proxies))
or `--bluetooth-adapter` (go-fabric's BlueZ central, a daemon with
system-bus rights to `org.bluez`; not in the add-on). Without either,
devices are commissioned on the network (Wi-Fi or Ethernet devices already
joined, or a code shared from another ecosystem through
`open_commissioning_window`). A proxy serves one API client at a time:
Home Assistant's Bluetooth integration usually holds it, so dedicate a
proxy to commissioning or accept that it flaps while a pairing runs.

The daemon's own first device node can also be commissioned over Bluetooth
and onto Wi-Fi (`--bridge-bluetooth-adapter`, `--bridge-wifi-interface`) —
a standalone daemon's feature, not the add-on's
([operations.md](operations.md#a-node-without-a-network-bluetooth-and-wi-fi-on-the-daemons-host)).

## The add-on's pages

The add-on's web UI (Ingress) shows go-fabric-ui's two families: the
controller pages — the nodes the integration commissioned, their
attributes, ACL, bindings and fabrics, commissioning by code, the Wi-Fi and
Thread credentials, the fabric label, the links between devices — and, with **bridge** on, the bridge
node's pages. A Home Assistant administrator is the pages' administrator (Supervisor
2026.10.4 or later, [addon.md](addon.md#network-and-ingress)). The
controller pages work on the same controller as the integration: a node
decommissioned on the pages is a `remove_node`, and the integration hears
`node_removed`; the credential list is the one `set_wifi_credentials` and
`set_thread_operational_dataset` fill ([operations.md](operations.md#the-pages)).
