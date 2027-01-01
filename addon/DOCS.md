# go-fabric-server

A Matter controller server for Home Assistant's Matter integration. Only one
of this add-on and the official Matter Server add-on can run: both use port
5580 and the host's Matter networking.

## Connecting the Matter integration

Home Assistant does not select this add-on on its own — its Matter setup
acts on the official add-on only — so this add-on sends no discovery:

1. Open the add-on's web UI (**Open Web UI**, or the sidebar entry): the
   status page shows the **API URL** with the token and the **API token**,
   each behind a reveal toggle with a copy button (below).
2. **Settings → Devices & services → Add integration → Matter**.
3. When asked whether to use the official Matter Server add-on, answer
   **No**.
4. Enter the API URL, `ws://localhost:5580/ws?token=<token>` (or the port
   you set).

### The API token

The add-on runs on the host's network, where every other process with
host networking reaches loopback too. So the API (`/ws`, and `/bridge`
with **bridge**) answers only requests carrying the add-on's token. The
add-on creates it on its first start and keeps it; the log never shows
the value, as add-on logs end up in the host journal, downloaded logs and
issue reports.

Read it first on the add-on's web UI: its status page shows the API URL
with the token and the token itself to a Home Assistant administrator
([Who may use the web UI](#who-may-use-the-web-ui)), each hidden until
revealed, with a copy button. The same token is in
the add-on's config folder: `app_configs/<slug>/api_token`
(the slug ends in `_go_fabric_server`), with the **File editor** or
**Studio Code Server** add-on, or the `app_configs` share of the **Samba
share** add-on. Before Supervisor 2026.06 the folder is named
`addon_configs`, and the add-on's folder map needs Supervisor 2026.06.0
or later (on an older Supervisor the update is not offered); the
Supervisor moves the folder on its update, and older File
editor or Samba versions may still show the old name. The add-on writes that copy at every start when it
is missing or differs.
Fallback without those add-ons, from the host's root shell:
`docker exec $(docker ps -qf name=go_fabric_server) cat /data/api_token`.

The token lives as long as the add-on's `/data`: an update keeps it, an
uninstall removes it. The copy in the config folder is only a copy;
editing or deleting it changes nothing (it is written again at the next
start). Anyone with the token has the whole controller: treat the URL like
a password, and the config folder's copy like one too (it is in the
add-on's backups and on the Samba share).

**A new token**, for example after the old one was seen by somebody else:
create the file `api_token.new` in the add-on's config folder, empty, and
restart the add-on. It draws a new token, writes the copy and removes
`api_token.new`; the old token is refused from then on. To choose the token
yourself, put 64 hex digits into the file (`openssl rand -hex 32`); with
anything else in it the log warns and the token stays. Then give the Matter
integration the new API URL: **Add integration → Matter** as above updates the
existing entry, so do not delete the integration first. A `/bridge` client needs
the new token too. Backups made before still hold the old one: restoring such a
backup brings it back.

**Updating from 0.10.0 or earlier**: the integration's stored URL is
refused (401) after the update until it carries the token. Home
Assistant's Matter integration has no Reconfigure step; instead run
**Settings → Devices & services → Add integration → Matter**, answer
**No** to the official add-on and enter
`ws://localhost:5580/ws?token=<token>`: the flow updates the existing
entry and reloads it ("Successfully reconfigured"). Do not delete the
integration and add it again: that removes Home Assistant's devices and
entities of every Matter device (names, areas, automations by device),
although the devices stay paired in the add-on.

## Options

- **port** (5580): the API port, on loopback only, behind the API token.
- **log_level** (info): critical, error, warning, notice, info or debug.
- **enable_test_net_dcl** (false): also trust the CSA test roots, for
  devices with test certificates. Their keys are public, so attestation no
  longer tells a counterfeit device apart; the start logs a warning. With
  it, firmware updates also come from the CSA test ledger, and its test
  images are offered (see [Firmware updates](#firmware-updates)).
- **disable_ota** (false): turn firmware updates off; the Matter
  integration's update entities then show no update.
- **dcl_offline** (false): ask no CSA ledger: firmware updates offer the
  stored images only, and vendor names come from the built-in list.
- **issue_url** (this project's issue form): where the web UI's **Open
  issue** files an issue about a diagnostic report — an `http` or `https`
  URL in which `{title}` and `{body}` stand for the issue's title and the
  report's public variant (every identifier hashed). Removed, the page
  offers only **Copy issue text**. The Diagnostics pages list the
  reports of a failed pairing, a node's reachability, an update, a start
  and of the server's own connections, and download them.
- **regulatory_location** (indoor-outdoor): where the devices are used,
  told to a device with Wi-Fi or Thread when it is paired: `indoor`,
  `outdoor` or `indoor-outdoor`. Devices already paired are not changed.
- **country_code** (XX): the country the devices are used in, told to a
  device with Wi-Fi or Thread when it is paired: two capital letters, for
  example `DE`. `XX` states no country.
- **primary_interface** (empty): the network interface of the host the add-on
  looks for devices on, for example `eth0`, or several with commas between
  them; for a host with several networks. Empty is every interface. A name the
  host does not have stops the start; `ha network info` lists them.
- **enable_time_sync** (false): give devices with a clock this host's time:
  when they are paired, once a day, when they reconnect and when they ask for
  it. Only turn it on when the host's clock is set reliably, for example by a
  time server.
- **time_zone** (empty): the time zone the devices get with the time, a name
  such as `Europe/Berlin`. It replaces the one a device has, also one another
  controller gave it. Empty sends none; Home Assistant's own setting is not
  used. A name that does not exist stops the start.
- **custom_cluster_poll_interval** (60): the seconds between two reads of
  the energy values of Eve plugs with older firmware, which do not report
  them: 60 to 86400, or 0 for no reads. Any other value stops the start.
- **disable_thread_table_refresh** (false): do not read the neighbour and
  route tables of the Thread devices once a day; the network view then shows
  older links.
- **thread_diagnostics** (false): ask the Thread border routers in the network
  for the state of their Thread networks, for clients that show it. Every
  border router that is announced gets requests to the REST API of OpenThread
  Border Router; one without that API gives no diagnostics.
- **thread_rest_probe_port** (8081): the TCP port of that REST API.
- **require_existing_store** (false): do not start a half whose database is
  missing or empty. Without it such a half starts as a new one, without its
  devices, and the log and the web UI say so. Turn it on once the add-on has
  run; turn it off for the first start, after turning on **bridge**, or to
  begin again on purpose.
- **keep_onboarding_codes** (false): keep the pairing code of each
  device the add-on pairs in its own commissioning mode (not one shared
  from another controller) and show it in the web UI's onboarding inventory
  (`--controller-keep-onboarding-codes`). The database then holds one
  setup code per device — with it and a factory reset anyone can pair the
  device — stored unsealed unless **seal_databases** is on, so its
  backups are secrets like a key.
- **seal_databases** (false): seal the secrets at rest with a key the
  add-on creates on the first sealed start (see
  [Sealing the databases](#sealing-the-databases)). One-way.
- **bridge** (false): also run the bridge half for hosts that declare
  devices over `/bridge`, with its own Matter node. A `/bridge` client
  sends the same API token. The node's passcode is drawn at random on its
  first start (an earlier install on the public test passcode `20202021`
  gets new pairing codes once); the web UI shows its pairing codes.
- **bridge_port** (5540): that node's Matter port.
- **bluetooth_proxies** (empty): ESPHome Bluetooth proxies to commission
  BLE devices through, one entry each: `host[:port][,key]`, for example
  `proxy-office.local,<base64 API encryption key>` (port 6053 by default).
  The configuration form masks each entry, since it carries the key. An
  entry can also be `!secret <name>` from Home Assistant's `secrets.yaml`,
  holding the whole entry. The keys reach the daemon through its
  environment, not its command line, and are not logged. With the
  Supervisor's pwned-secrets check on, a 5-hex-digit prefix of each
  entry's SHA-1 hash is sent to Have I Been Pwned (k-anonymity): nothing
  usable for a random key.
- **surface_extensions** (empty): features go-fabric implements ahead of
  matter.js that the bridge node serves, by register ID, for example
  `BD-chip-Thermostat-Events` for a Thermostat's Events feature
  (MatterScheduleConfiguration needs no entry: the former
  `BD-chip-Thermostat-Schedules` is unknown since go-fabric v0.36.0 and
  stops the start). A declaration that selects such a feature
  is refused until its ID is listed here; the refusal names the ID.
- **surface_level** (unset): the Matter specification level the bridge
  node composes at, for example `1.4.2`; unset is go-fabric's own.
- **surface_profiles** (empty): controller profiles the bridge node
  composes for, for example `apple-home`.

An unknown extension, level or profile stops the add-on; its log lists the
known values.

The database and settings are under `/data`. A backup does not stop the
add-on: before Home Assistant copies `/data`, the add-on writes a
consistent copy of each database beside it (`*.db.snapshot`), the backup
holds these copies instead of the live databases, and they are removed
again after the backup; a stopped add-on wrote them when it stopped. After
a restore, the add-on starts from the copies, with the fabrics, keys and
devices of the backup's moment, so the controllers do not pair again. If
the add-on cannot write the copies, Home Assistant reports the add-on's
part of the backup as failed rather than store it without its databases. The add-on's web UI (Ingress) shows the controller's pages — the
commissioned nodes, commissioning, the links between devices (a switch that
controls a light without Home Assistant), the Wi-Fi and Thread credentials, the
fabric label — and the bridge node's pages when **bridge** is on; it
answers the Ingress proxy only: the proxy's address is the admission, so
the pages answer under the name your browser uses. A reverse proxy in
front of Home Assistant must forward the `Host` header unchanged, or the
web UI refuses changes (`origin_not_allowed`).

## Who may use the web UI

The web UI is for Home Assistant administrators: its pages pair and remove
devices and show the API token and the pairing codes. The add-on reads the
user's groups, which the Supervisor passes on with every request through
Ingress. That needs **Supervisor 2026.10.4 or later**. The add-on reads the
Supervisor's version at its start and every ten minutes:

- On an older Supervisor nobody is an administrator: the web UI shows the
  status only, with the warning `supervisor_too_old`, and the log has
  `fabricserver.supervisor` with `admin=false`. Update the Supervisor
  (**Settings → System → Updates**); the web UI follows within ten minutes,
  without a restart. Pairing, the Matter integration and the bridge work
  meanwhile; the API token is in `app_configs/<slug>/api_token`.
- While the version cannot be read the same holds, with the warning
  `supervisor_unknown`.
- A user who is no administrator does not get past the Supervisor from version
  2026.10.2 on; were such a request to arrive, it would see the status only.

## Security and watchdog

The add-on runs under its own AppArmor profile (`apparmor.txt`), which
lets it write under `/data` and its config folder only and lets the daemon
itself start no other program. Inside the
container the daemon runs as root, by decision: Home Assistant's
Supervisor gives its API socket mode `0600`, so that only its own user,
root, opens it in a container it is mounted into (supervisor
`supervisor/api/sockets.py` lines 79-80 at 35a0ef4), and the add-on
family keeps one shape that can reach it; the
confinement is the AppArmor profile and the watchdog. The profile is
enforced only on a Supervisor with AppArmor. If the add-on stops or a
function fails with `permission denied` in the add-on's log, report it with
that log; the host's log may not show the denial.

Turn on the add-on's **Watchdog** switch to have the Supervisor restart
the add-on when it stops answering: the Supervisor asks the add-on's
liveness route (`/livez` on the web UI's port) every two minutes, and two
failed answers in a row restart it. The route answers as long as the
add-on runs, whatever the controller or a device reports, so a device
that is offline does not restart the add-on.

## Firmware updates

The add-on updates Matter devices over the air (OTA). Home Assistant's
Matter integration shows an update entity per device; installing an update
there pushes the image to the device, which downloads it from the add-on.
The images come from the CSA's production ledger (the DCL) and are kept
under `/data/ota`; an image that is no longer needed by any device is
removed again. Only the install in Home Assistant starts an update, never
the add-on on its own. That approval survives a restart of the add-on:
the update is taken up again by the add-on's next update check, or when
the update entity is checked or installed again.

An image of your own can be uploaded with any HTTP client that sends the
API token (`?token=<token>` or `Authorization: Bearer <token>`): the
WebSocket command `initiate_ota_upload` reserves an id, the image is
`POST`ed to `/ota-upload/<id>`. The Python Matter client's
`upload_ota_file` (1.6.1) does not pass the token on and is refused
(401). Uploaded images are offered without **enable_test_net_dcl**, and
Home Assistant marks them as not from the main ledger. The web UI's
**Updates** tab lists the stored images (read only).

`/data/ota` is left out of the add-on's backups: after a restore the
ledger's images are fetched again, and uploaded images have to be
uploaded again.

When the add-on stops, its log may show `sh: invalid number '--'` once.
It is harmless: the base image's init (s6-overlay) forwards the stop
signal to the server with `kill -s TERM -- <pid>`, and the BusyBox shell
of the image rejects the `--` with that message but sends the signal all
the same; the server's `fabricserver.teardown.done` line follows.

Back up the add-on before updating from 0.9.3: the first start upgrades
the database one way, with no way back to 0.9.3. A fabric label of more
than 32 bytes set under 0.9.3 (32 characters admitted then; umlauts and
CJK characters take more than one byte each) is cut to 32 bytes at the
first start; the default label `HomeAssistant` is not affected.

## Sealing the databases

With **seal_databases** on, the add-on seals the secrets of its stores
under `/data` with one key: in the controller's database the fabric's CA,
its operational credentials, the group keys and the kept pairing codes; in
the bridge nodes' databases their credentials; and the settings, node
registry and bridge credentials files with the Wi-Fi and Thread
credentials and the nodes' passcodes. The first start with the option creates the key in the add-on
config folder, `app_configs/<slug>/seal.key` (File editor or Samba), and
logs that it did.

What it protects: the files on the running host. A copy of `/data` alone —
a disk image, another add-on or process that reads the data folder, a
stray copy of the database — shows none of the secrets above. Two files
there stay in clear: `api_token`, the token of the API (its copy is in the
config folder), and the Supervisor's `options.json` with the add-on's
options, the keys of the Bluetooth proxies among them.

What it does not protect: a backup of the add-on. The key is kept in the
backup beside the sealed databases, so a restore always brings the key
back and cannot lose the fabric; but a leaked backup carries the key and
opens like an unsealed one. Treat the backups as secrets either way.

Save the key: copy `seal.key` from the config folder to a password
manager or another safe place. Should the file be lost — deleted by hand,
or a restore of a backup made without it — the add-on refuses to start
with a log line saying so; put the saved file back in the config folder
and start again. Without the key the sealed databases do not open, and
every device has to be commissioned again.

Sealing is one-way: once the databases are sealed, the add-on does not start
with the option off, and its log says so (the databases do not open without the
key). Turn the option on again. The way back to clear databases is a backup from before
sealing, or uninstalling the add-on with its data and commissioning the
devices again. Back up the add-on before the first sealed start.

To rotate the key (a new key for the same databases), the add-on renames
the files itself:

1. Put the new key in the config folder as `seal.key.new` (64 hex digits,
   for example from `openssl rand -hex 32`); leave `seal.key` where it is.
2. Restart the add-on. Its log says it rotates: it renames `seal.key` to
   `seal.key.previous` and `seal.key.new` to `seal.key`, and every database
   and settings file is resealed from the previous key to the new one.
3. The old key is retired only when the log says
   `fabricserver.seal.previous_removed`: the add-on has then removed
   `seal.key.previous` itself, every database and file being under the new
   key. Save the new `seal.key`; until that line, keep a copy of both keys.

When a database was not opened in that start (with `bridge` off, the
bridge's databases) or a store could not be rotated cleanly, the add-on
keeps `seal.key.previous` and says why (`fabricserver.seal.previous_kept`):
it is then the only key of those databases. Every start warns while it is
there and tries again, so turn `bridge` back on once to finish a rotation
it was off for; `previous_kept`'s reason names each file that still needs
the key. The store of a bridge node deleted in the pages whose file could
not be removed then is removed at the next start
(`fabricserver.registry.removal_finished`), so it does not keep the key.
A bridge store that no node names (`fabricserver.registry.unnamed_store`,
for example after restoring only part of a backup) is never removed by
the add-on and keeps the key; nor is one written after its removal was
recorded (`fabricserver.registry.tombstone_stale`: a later node of the
same name, for example after restoring only `nodes.json`). Restore the
add-on's whole backup, or ask for help before resetting the add-on. A
new rotation is refused while `seal.key.previous` is there (the add-on
stops, `seal.key`, `seal.key.previous` and `seal.key.new` unchanged):
renaming `seal.key` over it would lose those databases. Never rename or
remove the key files by hand except as a refusal of the add-on says (its
log line names the step: move `seal.key.new` away, rename
`seal.key.previous` back, remove a `seal.key.new` or `seal.key.previous`
it names as invalid or as the same key); a
`seal.key.new` that is not 64 hex digits, or the same as `seal.key`, is
refused too.

## Revocation sets and own certificates

Two folders in the add-on's config folder (`app_configs/<slug>/`, with the
File editor or Samba) add to what the add-on checks when it pairs a device.
There is no option: create the folder, put the files in, restart the add-on.
The files stay there and are read at every start; after you add, change or
remove one, restart the add-on.

- **`revocation-sets`**: lists of revoked device certificates, `*.json` files
  as connectedhomeip's `credentials/generate_revocation_set.py` writes them. A
  device with a listed certificate is not paired. Without this folder the
  add-on does not notice a revoked certificate: it asks no other source. Take
  the files only from a source you trust. A file that is no valid list is
  named in the log and skipped; one the add-on cannot read stops its start.
- **`certificates`**: root certificates (PAA) of manufacturers the built-in
  list does not have, `<name>.paa.der` or `<name>.paa.pem`. They count as test
  roots, trusted only with **enable_test_net_dcl** on. Named
  `<name>.prod.paa.der` or `<name>.prod.paa.pem` they are trusted always:
  every device such a root vouches for then counts as genuine, so do this only
  with a certificate from a source you trust.

## Bluetooth through ESPHome proxies

Devices that need BLE commissioning are paired through ESPHome Bluetooth
proxies listed in **bluetooth_proxies**; the host needs no Bluetooth
adapter. Each proxy needs `bluetooth_proxy: active: true` and, with an
encrypted API, its key after the comma. Store a Wi-Fi or Thread credential
first: the device is put on that network over BLE. A proxy serves its
Bluetooth to one API client at a time, usually Home Assistant's Bluetooth
integration: while a pairing runs the add-on takes the proxy over and Home
Assistant takes it back. Dedicate a proxy to commissioning, or accept that
it flaps during a pairing; a pairing that loses the proxy fails with "the
Bluetooth proxy is in use by another API client". A wrong key or a proxy
without `active: true` stops the add-on at start, naming the proxy (see the
log).

Without proxies, commission devices over the network or share them from
another ecosystem.
