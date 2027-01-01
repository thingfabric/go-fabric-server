# Changelog

The add-on follows go-fabric-server's versions; the full list of changes is
the repository's [`changelog.md`](https://github.com/thingfabric/go-fabric-server/blob/main/changelog.md).

## 0.28.0

- **Needs Supervisor 2026.10.4 or later for the web UI.** An administrator of
  Home Assistant is the administrator of the web UI. On an older Supervisor it
  shows the status only and says so; your devices, the integration and the
  bridge go on working.
- The web UI is reachable through Home Assistant only. On a host without the
  Supervisor's network address there is no web UI, and the log says so.
- A new API token on request: put an empty file `api_token.new` into the add-on's
  config folder and restart. Home Assistant's Matter integration then needs the
  new API URL; the documentation has the steps.
- The add-on runs under a stricter AppArmor profile. If it stops or a function
  fails with `permission denied` in its log, report it with that log.
- With `seal_databases`, the log names what is not sealed yet.
- A camera that sends many signals, or a value that cannot be passed on, no
  longer ends the connection to Home Assistant.
- Removing a fabric from a device reports an error when the device refuses it; it
  reported success before.
- "Sign out" in the web UI ends the session, and its forms and names follow the
  Matter version of the device.

## 0.27.0

- The web UI can send commands to a device: open the device in the controller
  pages and choose the tab "Commands". The fields are filled in by their type,
  as are the values in the tab "Attributes".
- The web UI asks before it sends a command or writes an attribute that needs
  administrator rights or a timed interaction, or that it does not know.
- Keys, passcodes and credentials of a device are no longer shown in the web UI.

## 0.26.0

- New options `enable_time_sync` and `time_zone`: devices with a clock get the
  host's time. Off by default.
- New option `custom_cluster_poll_interval`: the energy values of Eve plugs with
  older firmware, which do not report them, are read every 60 seconds; `0` turns
  it off.
- New options `regulatory_location` and `country_code`: where the devices are
  used. Without them a new device with Wi-Fi or Thread is told indoors and
  outdoors; before, outdoors.
- New options `thread_diagnostics` and `thread_rest_probe_port`: the state of
  the Thread networks around. Off by default.
- The network topology of Thread devices is refreshed once a day;
  `disable_thread_table_refresh` turns it off.
- New option `primary_interface`: the network interfaces the server uses for its
  devices.
- A device that requires terms and conditions is refused with the version it asks
  for.
- An old value no longer replaces a newer one the device has reported.

## 0.25.0

- **Changed:** the bridge can be paired only after you open its pairing window
  in the web UI. Before, it stayed open as long as nothing was paired. Existing
  pairings are not affected.
- The first request after a device changed its addresses is answered in about a
  second; it failed before.
- A device on a host with many addresses keeps one that works.

## 0.24.0

- Pairing tries every device that matches and takes the one that accepts the
  code; it failed when two devices announced the same number. A wrong code is
  now reported at the end of the search, no longer at once.
- Pairing with an IP address tries that address first.
- After pairing, the first connection is faster on a host with several network
  interfaces.
- Vendor clusters of Aqara, Eve, Heiman, IKEA, Inovelli and others are known by
  name.
- Commands can go to a group of devices. The WebSocket API's `set_group` sets
  the group up.
- New optional folders in the add-on's config folder: `certificates` for own
  root certificates and `revocation-sets` for revocation lists. A revocation
  list that cannot be read stops the start.

## 0.23.0

- A battery device that misses its Check-In is shown as unavailable until the
  server has a connection to it again; it stayed available before.
- Changes to a device's access list or its links no longer carry a field that
  some devices refuse.
- A device certificate on a revocation list that could not be read before no
  longer passes the check while pairing.

## 0.22.0

**Take a backup before the update if you use the bridge.** Its databases are
converted at the first start, and 0.21.0 cannot open them afterwards.

- **Links:** in the web UI a wall switch can be linked with a light, which it then
  controls also while the add-on or Home Assistant is off. Tried with simulated
  devices only so far.
- The credentials page shows channel, IDs and timestamp of a Thread dataset and
  warns when a newer one of the same network is known.
- A device whose removal was interrupted by a restart is listed as "Removal
  interrupted" and can be removed again, forgotten or kept.
- Pairing over Bluetooth tries up to three times to connect to the device.

## 0.21.0

- **Open issue** on a diagnostic report opens the bug form with the report
  in its **Generated diagnostic report** field, and the issue title tells
  reports apart (kind, code, role, failed step, date, id).

## 0.20.0

- A write to a node that cannot be reached no longer blocks further
  writes to the same cluster for the requested timeout.
- A diagnostic report can be saved as a file (the public variant, without
  identifiers) to attach to an issue, and opening an issue saves it too.
- Metrics now count sessions, subscriptions and messages per fabric.

## 0.19.0

- Writes of fabric-scoped lists (access control, bindings and others)
  keep only this controller's own entries and refuse another fabric's,
  as the reference server does.
- After a failed software update, the update is no longer offered as
  available until it is found again.

## 0.18.0

- Updated libraries (go-fabric-ui 0.26.0).
- Schema 15: atomic attribute writes (for example a thermostat's presets),
  as Home Assistant's Matter client 1.6.1 can send them.
- The Diagnostics pages can run the server's own report on demand.

## 0.17.0

- Updated libraries (go-fabric-ui 0.25.0).
- A failed commissioning names the diagnostic report that explains it.
- A device node's Diagnostics page also lists the server's own reports.

## 0.16.0

- Updated libraries (go-fabric 0.41.1, go-fabric-ui 0.24.1).
- Diagnostic reports: the web UI's Diagnostics page lists the reports of
  a pairing, a node's reachability, an update and the server's start,
  runs a diagnosis on demand and downloads a report in full or as a
  public variant without names and addresses, ready for an issue.
- New option `issue_url`: where "Open issue" files an issue.
- Each store now holds an instance lock (`<store>.lock`); a second
  server on the same data directory refuses to start.

## 0.15.0

- Updated libraries (go-fabric 0.38.2, go-fabric-ui 0.23.0).
- Backups are taken **hot**: the add-on is no longer restarted by the
  nightly backup.
- The add-on runs under its own AppArmor profile and the Supervisor
  watches it through a liveness check.
- A device node waits for its bridge client's first declaration before
  it starts, so a controller such as Apple Home no longer sees the
  bridged devices removed after a restart.

## 0.14.0

- Updated libraries (go-fabric 0.37.0, go-fabric-ui 0.21.0). The
  controller's database in `/data` is upgraded at the first start and is
  not read by 0.13 afterwards: keep a backup taken before the update if
  you may go back.
- The web UI's **Updates** tab lists the uploaded firmware images, keeps
  the updates the add-on's checks found across a restart, and a node can
  be renamed there.
- Built with Go 1.27.5.

## 0.13.1

- Fixed: commissioned devices connect again after the add-on restarts
  (0.13.0 reached them only right after commissioning; go-fabric 0.36.1).
- Fixed: stopping the add-on no longer logs `sh: invalid number '--'`.

## 0.13.0

- Updated libraries (go-fabric 0.36.0, go-fabric-ui 0.20.0); the stores
  are not upgraded. The pages show a running update's download progress.
- **surface_extensions**: `BD-chip-Thermostat-Schedules` is no longer
  accepted and stops the start; remove it (Thermostat schedules need no
  entry).

## 0.12.0

- **Firmware updates**: Home Assistant's Matter integration now shows an
  update for a device when the CSA's ledger has one, and installs it. The
  images are kept in `/data/ota` (left out of backups); the approval of an
  install survives a restart of the add-on, and the next update check
  takes the update up again. The options
  `disable_ota` and `dcl_offline` turn the updates or the ledger off.
- Updated libraries (go-fabric 0.35.0, go-fabric-ui 0.18.2); the stores
  are not upgraded.

## 0.11.0

- **The integration's URL changes once**: the API now requires a token,
  which the add-on creates on its first start in `/data/api_token`. After
  the update Home Assistant's Matter integration is refused until its URL
  is `ws://localhost:5580/ws?token=<token>`. Read the token in
  `app_configs/<slug>/api_token` (`addon_configs/` before Supervisor
  2026.06; File editor or Samba; the add-on now maps its config folder,
  which needs Supervisor 2026.06.0 or later).
  Then **Add integration → Matter**, answer **No**, enter the new URL: the
  flow updates the existing entry. Do not remove the integration and add
  it again, which deletes Home Assistant's devices and entities. A `/bridge` client sends the same
  token.
- With **bridge**, the bridge node's passcode is drawn at random on the
  first start instead of the public test passcode `20202021`; a node not
  yet paired gets new pairing codes once (the web UI shows them).
- **No armv7 build any more**: Home Assistant publishes no armv7 base
  after 2025.11.1.
- A stop now gives the server its full shutdown: the add-on hands the
  Supervisor's stop signal to it at once instead of killing it 3 s later.
- The add-on image carries the licence texts of the software it contains
  (`/usr/share/doc/fabric-server/`) and a build provenance attestation.
- The web UI listens on the hassio gateway address only, when the host has
  it; the Bluetooth proxies' keys are no longer on the daemon's command
  line; **enable_test_net_dcl** logs a warning at start.
- New option **seal_databases** (off): seals the secrets of the databases
  and settings files at rest with a key the first sealed start creates in
  `app_configs/<slug>/seal.key`; one-way. To rotate the key, put the new
  one beside it as `seal.key.new` and restart: the add-on renames the
  files itself, and refuses a new rotation while `seal.key.previous` from
  the last one is still there (see the documentation).
- Updated libraries (go-fabric 0.34.0, go-fabric-ui 0.18.1). The bridge's
  store and the database are not upgraded this time; a backup before
  updating is still a good idea.

## 0.10.0

- **Back up the add-on before this update**: the first start upgrades the
  database and the bridge node's store one way; the upgraded files do not
  run on 0.9.3.
- A fabric label of more than 32 bytes set under 0.9.3 (32 characters
  admitted then; umlauts and CJK characters take more than one byte each)
  is cut to 32 bytes at the first start; the default label `HomeAssistant`
  is not affected.
- New option **keep_onboarding_codes** (off): keep the pairing code of
  each device paired in its own commissioning mode (not one shared from
  another controller) and show it in the web UI's onboarding inventory; the
  database then holds one setup code per device, unsealed.
- **The add-on moved**: its repository is now
  `https://github.com/thingfabric/go-fabric-server` and its image
  `ghcr.io/thingfabric/go-fabric-server-addon-{arch}`. Remove the old
  repository URL in Home Assistant and add the new one.
- Library update (go-fabric 0.26.0, go-fabric-ui 0.14.1): the web UI
  checks the host name of every request (the Ingress proxy's address is
  the admission) and requires its own request header for admin rights;
  the bridge node gets go-fabric's security fixes.
- The release's Bluetooth and Wi-Fi for the daemon's own first node are a
  standalone daemon's feature: the add-on gets no option and no system-bus
  access.

## 0.9.3

- Library update (go-fabric 0.22.2): pairing a Thread device through an
  ESPHome Bluetooth proxy no longer fails when the device drops its
  Bluetooth connection the moment it joins the Thread network.

## 0.9.2

- Built with Go 1.27.4 (a security fix in its HTTP server).
- Library update (go-fabric 0.22.1, go-fabric-ui 0.9.1): a Thread device behind a border
  router is no longer locked out of reconnecting when the border router
  answers for it with its own host name; a pairing without its own deadline is
  no longer cut off after one minute once the device was found, a pairing
  that is cancelled resets the device's fail-safe instead of leaving it to
  expire, and the mDNS responder joins network interfaces that come up after
  the add-on started.

## 0.9.1

- Library update (go-fabric BlueZ central 0.21.0): commissioning over a
  local Bluetooth adapter uses the larger packet size BlueZ negotiates
  (BlueZ 5.62 and later) instead of the minimum.

## 0.9.0

- Library updates (go-fabric 0.21.0, go-fabric-ui 0.9.0): the controller
  pages gain a Diagnostics tab (sessions per node, mDNS findings, a trace of
  pairing, session, discovery, reachability, ICD, OTA and camera events);
  further reconnect fixes for nodes several responders answer for.

## 0.8.1

- Library updates (go-fabric 0.20.0, go-fabric-ui 0.8.1): the controller
  reconnects to Thread nodes behind a border router without a 45 s detour;
  the node page shows the node's operational host.
- Erasing a device node no longer takes about 14 s.

## 0.8.0

- Library updates (go-fabric 0.19.1, go-fabric-ui 0.8.0): the network
  topology and the Network page show the Thread border routers on the LAN.
- A device node that is erased, or that leaves the server's fabric, leaves
  the controller's node list at once.

## 0.7.0

- Cameras: Home Assistant's Matter integration can stream from and take
  snapshots of Matter cameras through this server (the `camera_*` commands
  and WebRTC signalling of schema 14, on go-fabric's controller side).

## 0.6.2

- Erase in the web UI: a device node leaves its controllers, erases its
  store and comes back at once with its commissioning window open — for the
  default node and every registry node (go-fabric-ui 0.7.1).
- A pairing over `/ws` says in the log why it uses or skips Bluetooth LE;
  the Commission page preselects the stored default credential.

## 0.6.1

- Library updates (go-fabric 0.18.0, go-fabric-ui 0.6.1). Nothing to do for
  an existing installation: the server never ran an OTA provider, so
  go-fabric's migration of the controller's former second node leaves its
  database untouched.

## 0.6.0

- Bluetooth proxies work: a single `bluetooth_proxies` entry was never
  passed to the server since 0.4.1, and with several the last one was lost;
  the same held for `surface_extensions` and `surface_profiles`. The log now
  says how many proxies the add-on uses.
- Device nodes are created, renamed and deleted in the Fabric Controller
  panel (go-fabric-ui 0.6.0). The add-on never set `--bridge-node`, so
  nothing changes for an existing installation.

## 0.5.0

- Several device nodes per daemon (`--bridge-node`), the Operation page with
  the log stream and level, the ping measured per address, and the node
  selector of the Fabric Controller panel (go-fabric-ui 0.5.0, go-fabric
  v0.17.0).

## 0.4.9

- The add-on's entry in the Home Assistant sidebar is titled "Fabric" instead
  of the full add-on name, as the other go-* add-ons do.

## 0.4.8

- Library updates (go-fabric 0.15.6, go-fabric-ui 0.2.9). The Surface tab
  keeps working when a newer go-fabric adds a field to the node's surface
  report; a bridge host's refusal of a command answers its own status
  instead of a plain failure; colour values are the same on aarch64 as on
  amd64.

## 0.4.7

- Pairing a device with a test Certification Declaration, such as a
  go-ha2fabric bridge, works again: the attestation policy is now
  matterjs-server's, which refuses only an untrusted test certificate
  (naming the `enable_test_net_dcl` option) or an error-level finding.
- An idle client stays connected through a proxy or a remote access relay:
  the server sends it a ping twice a minute.
- Home Assistant states the fabric label at each connect; the nodes now get
  it only when it changed.
- An icon and a logo, and option labels in English and German on the
  configuration page.
- The matterjs-server pin of the API contract moves to 1.5.6-alpha
  (`0bd06f22`); the API is unchanged.

## 0.4.6

- Library updates (go-fabric 0.15.4, go-fabric-ui 0.2.8). The Surface tab
  learns of every surface change the node makes, including reassemblies the
  host runs on its own, and shows the root endpoint.
- A device the configured specification level does not know is withheld
  instead of refusing the whole declaration; the `declare` answer lists it.

## 0.4.5

- Library updates (go-fabric 0.15.3, go-fabric-ui 0.2.7). The node's surface
  report has its own page (Surface tab): effective surface per endpoint,
  decisions, withheld elements and announced changes.
- Options `surface_extensions`, `surface_level` and `surface_profiles` for
  the bridge node's surface policies.

## 0.4.4

- Library updates (go-fabric 0.15.2, go-fabric-ui 0.2.6). The status page shows
  the node's surface policies: specification level, controller profiles and
  enabled extensions.

## 0.4.3

- Library updates (go-fabric 0.15.1, go-fabric-ui 0.2.5). The selection
  page hides items that cannot be mapped to an endpoint; a toggle above
  the list shows them again. A bridged device whose served clusters or
  features change across a restart is announced to paired controllers
  through its ConfigurationVersion.

## 0.4.2

- Library updates (go-fabric 0.14.0, go-fabric-ui 0.2.4); the pages follow
  Home Assistant's theme from the first frame (go-fabric-ui 0.2.2).

## 0.4.1

- Option `bluetooth_proxies`: commission BLE devices through ESPHome
  Bluetooth proxies, without a Bluetooth adapter on the host. Each proxy
  needs `bluetooth_proxy: active: true`; Home Assistant's Bluetooth
  integration shares it, so a dedicated proxy pairs most reliably.

## 0.4.0

- The web UI shows the controller's pages: the commissioned nodes,
  commissioning, the Wi-Fi and Thread credentials (the same list Home
  Assistant's integration fills) and the fabric label.

## 0.3.2

- The `/bridge` half gains `forget`, which frees a device's endpoint
  number; `remove` keeps it.

## 0.3.1

- On go-fabric v0.13.3 and go-fabric-ui v0.1.2: the node pages show the
  commissioning window's deadline and every endpoint's clusters.

## 0.3.0

- The first add-on: the controller half on `ws://localhost:<port>/ws`, the
  optional bridge half, the bridge node's pages through Ingress.
