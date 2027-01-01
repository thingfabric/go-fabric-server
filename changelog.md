# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- `remove_node` takes `forget`: with `true` a node is removed here even when its
  device does not answer, because it broke or was reset. A device that still
  holds the fabric needs a factory reset before it can be commissioned again.
  Without it nothing changes, and the error names it.
- Go client: `ForgetNode`; `ErrUnanswered`, which tells a request that was sent
  and has no answer from one that was never sent; `Err`, the reason a connection
  ended. The package documentation says what a host does after the end.
- `--require-existing-store` (add-on: `require_existing_store`): the daemon does
  not start on a storage directory without its databases, instead of beginning a
  new fabric. For an installation whose disk may not be there at the start.
- `--health-check listen` asks the address of `--listen`; the image uses it.

### Changed

- **A part that cannot start no longer stops the others.** The controller, each
  bridge node, the web UI, Bluetooth, updates over the air and the backup start on
  their own. What can pass, such as a port in use, an interface that is not there
  yet or a full disk, is tried again in the background. `/health` answers 200
  while the controller or a bridge node serves, with `"status": "degraded"` and
  the `missing` parts; `/ws`, `/bridge` and `/ota-upload` answer 503 while theirs
  does not. The daemon ends only when nothing can serve.
- The whole stop has one deadline, 50 seconds, and a part that hangs leaves the
  databases time to close.
- **The matterjs-server pin of the `/ws` contract is 1.6.2** (`8e5c5ea4`, was
  1.6.1). The schema version stays 15, and no command, argument or event is new.
  Three things about WebRTC signalling wait on go-fabric (`docs/protocol.md`,
  "Not yet adopted").
- `set_acl_entry`, `write_attribute`: an access control list that leaves this
  controller without administration of the device is refused. The device would
  refuse its removal too, until a factory reset.
- **Go client, breaking:** `Events` is closed when the connection ends; a receive
  outside a `range` needs the second value. `OpenBasicCommissioningWindow` fails
  on a server that does not know the basic window instead of opening another one.
- **`/bridge`: `bridge_schema_version` is 5.** A device a declaration leaves out
  keeps its endpoint number and, as a lock, its users, codes and schedules for 30
  days of running time; they were deleted at once. `forget` deletes them at once.
  Forget a key before you give it to another device.
- `/bridge`: a device that cannot be built is refused alone, in the `error` of its
  entry; the others are declared. The whole declaration was refused before.
- `/bridge`: two minutes without a client, the devices are not reachable and
  refuse commands and writes. They looked reachable and did nothing.
- `device_command`, `batched_device_commands`: `command_name` is taken with
  separators too (`move_to_level`), as matterjs-server takes it. It was refused
  with error 8.

### Fixed

- An update no longer keeps the daemon from starting because of a
  `--bridge-extensions` id that go-fabric has removed; the log names it.
- An update together with a new sealing key works in one start.
- A power cut while a token or key file is created no longer leaves an empty one
  that stops the next start.
- A database that is gone although the installation had one is reported, in the
  log, `/health` and the web UI.
- The fabric label survives the loss of `server.json`.
- A deletion of a bridge node that was cut short is finished at the next start.
- A bridge node whose start did not complete keeps running and is tried again.
- Add-on: the web UI opens as soon as the Supervisor's gateway address exists.
- Container and systemd: the restart policy, the stop timeout and the health check
  fit the daemon's stop and `--listen`.
- `/bridge`: a repeated declaration applies the values it states. A device that a
  controller had changed meanwhile kept the other value.
- `/bridge`: the commands of one connection take effect in the order sent.
- `/bridge`: a lock whose stored codes could not be read gets them back at the
  next declaration once they can; a `forget` that was refused no longer deletes
  them.
- The Python example for `/bridge` connects again after a lost connection.
- A removal that the client's end or the daemon's stop cut short stays known as
  unfinished, so its node can be removed after the restart.
- A device that joined the fabric is answered as commissioned although a later
  step failed; the log has the failure. It was answered as failed while the node
  was in the list.
- A command to a sleeping device that does not wake ends with `NodeNotResolving`.
- Camera sessions of a client that went end, also one that was being opened and
  one whose first end failed.
- A client whose own subscription lost a report gets `subscription_ended`; it was
  not told that a value was missing.
- **Sealing: a key file is forced to the disk before anything is sealed under
  it.** The add-on's start script, or a user, writes the key a moment before the
  databases are sealed; a power cut in that moment could leave sealed databases
  and an empty key file. Save a copy of `seal.key` all the same. A file system
  that refuses it is logged (`fabricserver.seal.key_unsynced`).
- Add-on: with `seal_databases` turned off again the daemon decides. A start that
  failed before anything was sealed no longer locks the add-on, and its log no
  longer advises a reset.
- Add-on: a config folder that cannot be written, or a Supervisor that does not
  answer at once, no longer keeps the add-on from starting; an empty
  `api_token.new` left by an earlier start no longer draws a new API token.
- Values the server reads on a schedule reach the clients: the consumption of an
  Eve plug with older firmware and the Thread tables stood still on `/ws`, in
  `attribute_updated` as well as in `get_node`, until the device reported another
  change of the same cluster.
- `camera_provide_ice_candidates`: two commands for one open session no longer
  mix. The candidates of a later command reach the camera after all of an
  earlier one.

## [0.28.0] - 2027-01-01

go-fabric v0.52.0 and go-fabric-ui v0.37.0. The server checks who may operate a
declared lock and keeps its users and codes, the add-on's web UI follows the
rights of Home Assistant, and connections, requests and stored data have bounds.
Entries marked **Breaking** or **Break** say what to change. The databases keep
their schema.

### Added

- `make workflow-lint` and the CI job "workflow lint": actionlint and zizmor over the workflows. `make action-pins` also holds the images the Dockerfiles build on to a digest.
- Add-on: a new API token on request, by a file `api_token.new` in the add-on's config folder.
- The start logs `FABRIC_SERVER_` variables no flag reads (`fabricserver.env.unknown`), a TCP listener without a token (`fabricserver.api.no_token`), a token file of another user (`fabricserver.token.foreign_owner`), and with a seal key the stores and files it did not seal (`fabricserver.seal.incomplete`).
- `/bridge`: the users, codes and schedules of a declared lock are kept in the
  node's store, for every declared lock. They survive a restart and a declaration
  that replaces the device; `forget`, a declaration without the key or its lock,
  and an erase of the node delete them. They are sealed with the store
  (`--seal-key-file`) and are part of its backup. Records that do not load leave
  the lock without codes (`fabricserver.bridge.lock_records` in the log).
- `protocol`: `Conn.SendSignal`, `Conn.TrySendSignal`, `SignalCeiling`,
  `Conn.SendPart`, `Elements`, `DecodedBytes`, `ElementBytes`.

### Changed

- go-fabric v0.52.0: the device nodes and the controller run at Matter 1.6 and
  state the same version and revisions as before. Matter 1.7 is not offered:
  `--bridge-spec-level` refuses its levels with the list of those of 1.6.
- go-fabric-ui v0.37.0 (was v0.36.0). "Sign out" ends a session with the admin
  secret; a tab that is signed in asks for the secret once more after the update.
  The ACL and Bindings pages write only while the node still has the list that was
  read. Forms and names follow the Matter version of the node. What only an
  administrator may read leaves the page when the right goes.
- `/ws`: a node's data is read by the Matter version the node states. The fields
  and events that came with 1.7 have their names in the data of a node at 1.7.
- `/bridge`: `surface` answers with `version` and `version_state`, the node's
  Matter version and whether go-fabric serves it complete or as a preview.
- `/bridge`: a DoorLock user above `numberOfTotalUsersSupported` has no access,
  and a disposable user is spent before the host is asked to move the lock.
- **Breaking (Go): `controllerapi.Options.MatterVersion`** is required, the
  `controller.Config.Version` of the controller; `controllerapi.New` refuses a
  server without it (`surface.ErrNoVersion`).
- **Breaking (Go): `bridgeapi.Options.Surface`** needs its `Version`, that of the
  node's policies; `bridgeapi.Server.Start` refuses a server without it.
- A release is built only from a commit on `main` that passed every required check, and the add-on images are pushed only after the GitHub release exists. Archives and images are built without write rights and without shared caches, then published as built.
- The add-on's daemon runs under an AppArmor profile of its own: it starts no other program and writes only under `/data`, `/config`, its folder in `/run` and `/tmp`.
- Dependabot's updates of GitHub Actions and base images wait for a person; minor and patch updates of Go modules outside the family merge as before. An update whose type or ecosystem is unknown waits too.
- The images' build context leaves out local stores and environment files.
- **Break (`/bridge`):** `bridge_schema_version` is 4.
  - The server authorizes a DoorLock's `LockDoor`, `UnlockDoor`,
    `UnlockWithTimeout` and `UnboltDoor` (accessing fabric, operating mode,
    lockout, PIN code, user, schedule) before it asks the host. A host that names
    any of them in `handle_commands` gets every admitted operation of that lock
    as `LockDoor`, `UnlockDoor` or `UnboltDoor` with empty `fields`, a relock
    included. Migration: a host that checked PIN codes itself lets the
    controllers store them in the server (leave `SetCredential`, `SetUser` and
    the schedule commands out of `handle_commands`), or declares the lock without
    `requirePinForRemoteOperation`. The server keeps users, codes and schedules
    in the node's store, for every declared lock: they survive a restart and a
    declaration that replaces the device, and are deleted by `forget`, by a
    declaration without the key or its lock, and by an erase of the node.
  - A `result` that says none of `ok`, `error` and a command's `response` is
    `InvalidArguments`; the event stays pending.
- `/bridge`: a host that missed a deadline is not asked again at once: for one
  deadline further events of the device, and after two devices in a row those of
  every device, are answered TIMEOUT without an event.
- `/bridge`: the state of a device is at most 256 KiB and that of a node 16 MiB,
  counted as the JSON given; a `name` or `label` is at most 4096 bytes.
- `/bridge`: the log line of a refused request leaves out the value.
- `client`: events that wait are bounded by `MaxEventBytes` (new) besides their
  number; a redirect is not followed (unless `Options.HTTPClient` has a
  `CheckRedirect` of its own); a dial's error names scheme, host and path only;
  a malformed frame or a server silent for 90 s ends the connection. A call's
  error then wraps `ErrClosed` with the reason: test it with `errors.Is`.
- **Breaking (add-on): the web UI's administrator is a Home Assistant administrator, and needs Supervisor 2026.10.4 or later.** On an older Supervisor the web UI shows the status only and says so (`supervisor_too_old`, log `fabricserver.supervisor`); it follows within ten minutes of the update. Pairing through the integration and the bridge go on; the API token is in `app_configs/<slug>/api_token`. Outside the add-on: the new flag `--web-admin-homeassistant` beside `--web-admin-source`; without it nothing changes.
- **Breaking: an empty `--token`, `--token-file`, `FABRIC_SERVER_TOKEN` or `FABRIC_SERVER_TOKEN_FILE` stops the start.** Leave it out for an API without a token.
- **Breaking: one daemon per storage directory** (`storage.lock`). Two daemons that shared one with different halves need a directory each.
- **Breaking (Go): `protocol.RequireToken` takes a `*slog.Logger`** as its last argument (nil is `slog.Default()`).
- Wrong API tokens are throttled per address: after 5 in a minute it is answered 429 until the minute ends. On loopback and a Unix socket the right token always passes. Refused tokens are logged (`fabricserver.api.token_refused`).
- The API and the pages bound their connections (256 in all, 64 per address, the API plus `--max-connections`), request headers (32 KiB) and a stalled answer (30 s per 64 KiB). WebSockets and event streams stay open.
- Add-on: the web UI listens on the Supervisor's network only. A host without the address 172.30.32.1 gets no web UI and a warning, where it was on every interface before.
- `set_wifi_credentials` and `set_thread_dataset` refuse an SSID over 32 bytes, a password over 64, a dataset over 254, an id over 64 and more than 100 entries of a kind (`InvalidArguments`). Stored entries stay usable.
- Uploaded OTA images may take 1 GiB in all; an upload beyond is refused (`OtaUploadError`). Go: `controllerapi.OTA.MaxStoredUploads`.
- `--backup-socket`: a running daemon's socket is refused, and so is a directory group or others may write; the daemon then runs without a hot backup and logs it. Go: `protocol.Listen.Mode`.
- `bridge-credentials.json` readable by group or others is tightened to 0600 at the start, like `server.json` and `nodes.json`, and no longer refused.
- `/ws`: `remove_matter_fabric` fails (`UnknownError`, with the node's status and
  text) when the node refuses the removal; it answered success before.
- `/ws`: a camera session opened with `send_webrtc_provider_command` ends with
  the connection that opened it.
- `/ws`: the search of `commission_with_code` and `commission_on_network` ends
  when the client that asked disconnects; once a device took the passcode, its
  commissioning goes on.
- `/ws`: an attribute value nested deeper than 64 levels is `null`, and
  `import_test_node` refuses a dump nested deeper than 66.
- `/ws`: a request whose `args` hold more than 65,536 JSON elements is refused,
  and at most 1000 test nodes and 128 MiB of them are kept.
- `/ws`: for a client that is far behind, the waiting `attribute_updated` frames
  of one node become one `node_updated`; more waiting
  `thread_diagnostics_updated` of different networks than the outbox's cap end
  the connection.
- The request budget of a connection counts a frame as decoding makes it.
- An error about an argument names its kind and place, not its value; the
  argument log is cut after 4 KiB.
- `/ws`: a camera session opened with `device_command` (`ProvideOffer`, `SolicitOffer`) ends with the connection that opened it, as one opened with `send_webrtc_provider_command` does; both also when the camera answers after the connection closed.

### Fixed

- `bridgeapi`: `Shutdown` waits at most 2 s for a client that does not read, so
  erasing or deleting a node is not held up by it.
- `--health-check` sends the token to its URL only: no redirect is followed and no proxy used.
- Temporary files a crash left of `server.json`, `nodes.json` and `bridge-credentials.json` are removed at the start and left out of the add-on's backup.
- A second start on a storage directory in use ends before it touches a running backup's snapshots.
- Erase and Delete of a bridge node succeed while its client reads nothing.
- Creating a bridge node ends with an error, and no longer hangs, when the storage directory cannot be read.
- The public test passcode in a sealed `bridge-credentials.json` meets the same checks as `--bridge-passcode`.
- A value a device reports that cannot be written as JSON no longer ends the
  server or makes `start_listening` fail; an event that cannot be written costs
  that event.
- A camera that sends many signals no longer ends a client's connection: signals
  have a ceiling of their own (1 MiB) and are dropped above it.
- A subscription that ends while `subscribe` is still being answered is reported
  to the client.
- A read of a test node ends with its client.

## [0.27.0] - 2026-12-29

go-fabric-ui v0.36.0. The web UI sends commands to a commissioned node. The
databases keep their schema.

### Added

- The web UI's page of a commissioned node sends commands: the tab "Commands"
  offers those a cluster accepts and shows the node's answer. The fields of a
  command and the values of an attribute are filled in by their type, also for
  the vendor clusters the server knows; JSON stays available. Tried with a virtual
  device, not with a real one yet.

### Changed

- go-fabric-ui v0.36.0 (was v0.35.0). The page asks before it sends a command or
  writes an attribute that needs administrator rights or a timed interaction, or
  that no definition describes.

### Security

- The web UI no longer shows a node's keys, passcodes and credentials in the
  inventory and the attribute tab.

## [0.26.0] - 2026-12-29

go-fabric v0.51.0. The server gives devices the time, reads values again that a
device does not report, shows the Thread networks around, renews a node's
certificate on request and tells a device where it is used. The databases keep
their schema.

### Changed

- go-fabric v0.51.0 (was v0.50.0). The answer of a read no longer puts an old
  value back over a newer one that a device reported meanwhile.
- `--primary-interface` takes several interfaces, `name[,name…]`, and its error
  names the flag. It has the add-on option `primary_interface`.
- For Go users: the definitions of the vendor clusters are this module's,
  `thingfabric.dev/go-fabric-server/cluster/custom`, with the same package names
  as in go-fabric v0.50.0, which has them no more. The server knows the same
  clusters as before.
- A commissioning without `--regulatory-location` tells a device with Wi-Fi or
  Thread that it is used indoors and outdoors, as matterjs-server does; it said
  outdoors.

### Added

- `/ws`: `get_thread_border_routers` lists the Thread border routers around, and
  `get_thread_diagnostics` with its event `thread_diagnostics_updated` gives the
  state of their networks, as matterjs-server does. The diagnostics need
  `--thread-diagnostics`, off by default, since every border router around then
  gets requests, and a border router with the REST API of OpenThread Border
  Router; `--thread-rest-probe-port` sets its port (8081). A stored Thread
  dataset is not used for them. Add-on options `thread_diagnostics` and
  `thread_rest_probe_port`. For Go users: `controllerapi.Backend` has two more
  methods, `BorderRouters` and `ThreadDiagnostics`, which go-fabric's
  controller has.
- `--enable-time-sync`: devices with a clock get the host's time, when they are
  paired, once a day, when they reconnect and when they report that they have
  none. Off by default, for a host whose clock is set reliably. `--time-zone`
  (`Europe/Berlin`) adds the time zone; without it none is sent, where
  matterjs-server sends the host's. Add-on options `enable_time_sync` and
  `time_zone`.
- The energy values of Eve plugs with older firmware, which do not report them,
  are read every minute. `--custom-cluster-poll-interval` sets the seconds (60
  to 86400), and `0` turns the reads off. Add-on option
  `custom_cluster_poll_interval`.
- The neighbour and route tables of the Thread nodes are read once a day, so the
  network topology does not age. `--disable-thread-table-refresh` turns it off,
  as does the add-on option `disable_thread_table_refresh`.
- `--regulatory-location` (`indoor`, `outdoor`, `indoor-outdoor`) and
  `--country-code` (two letters A-Z, or `XX`), and the add-on options
  `regulatory_location` and `country_code`: where the devices are used, which a
  commissioning tells a device with Wi-Fi or Thread. A wrong value stops the
  start.
- `/ws`: `commission_with_code` and `commission_on_network` take the user's
  acknowledgement of a device's terms and conditions, `tc_version` and
  `tc_acknowledgements`. A device that requires terms and gets none is refused
  with the new reason `terms-required` and `terms`: the version it asks for and
  its deadline. It was refused with `other` before. The server accepts no terms
  on its own. In the Go client: `CommissionWithCodeAndTerms`,
  `CommissionOnNetworkWithTerms` and `protocol.Error.Terms`.
- `/ws`: `open_commissioning_window` with `basic: true` opens a basic window, in
  which the node takes its own code. The answer's codes are `null`. A node
  without this kind of window answers `InvalidArguments`. Without `basic`
  nothing changes, and `option` stays without effect. In the Go client:
  `OpenBasicCommissioningWindow`.
- `/ws`: the command `update_operational_certificate` gives a node a new
  operational certificate; the node keeps its id and its data. An error says in
  `certificate` which certificate the node has. The server renews none unasked.
  In the Go client: `UpdateOperationalCertificate` and
  `protocol.Error.Certificate`.

## [0.25.0] - 2026-12-28

go-fabric v0.50.0 and go-fabric-ui v0.35.0. A device node opens its pairing
window on request, which breaks `/bridge` clients that show `pairing_codes`; a
device that changed its addresses answers the first request; and the controller
can be held to one host interface. The databases keep their schema.

### Changed

- **Breaking (`/bridge`):** a device node opens its pairing window on request.
  Before, it was open for as long as the node had no fabric. A client opens it
  with the new `open_pairing_window` (`{timeout?}`), which answers with the
  codes, and closes it with `close_pairing_window`; the pages open it as
  before. `pairing_codes` and the `commissioning_window` event have `null`
  codes while no window is open; they had the configured ones, which would
  pair nothing now. `bridge_schema_version` is 3. The Go client has
  `Bridge.OpenPairingWindow` and `Bridge.ClosePairingWindow`.
  Migration: a client that showed `pairing_codes` calls `open_pairing_window`
  when the user wants to pair and shows that answer, or the daemon runs with
  `--bridge-window-while-unpaired`, which keeps the window open on the
  configured passcode as before.
- go-fabric v0.50.0 (was v0.49.0) and go-fabric-ui v0.35.0 (was v0.34.0). The
  first request after a device changed its addresses is answered in about a
  second; it failed after 13 to 15 s. A device on a host with many addresses
  keeps one that works. The debug log follows interactions, software updates,
  intermittently connected devices and camera sessions by session and exchange,
  without keys or tokens.
- The Python compatibility job's test dependencies: pytest `9.2.0` (was
  `9.0.3`), pytest-asyncio `1.5.0` (was `1.3.0`).

### Added

- `--primary-interface`: holds the controller to one host interface, as
  matterjs-server's option of that name does. It asks for devices only there,
  and answers from other interfaces are dropped. A name the host does not have
  stops the start.

### Fixed

- `set_group` answers `InvalidArguments` for every key set go-fabric refuses. A
  start time of the highest value for epoch 0 was answered `UnknownError`.

## [0.24.0] - 2026-12-27

go-fabric v0.49.0 and go-fabric-ui v0.34.0. Commands to groups, vendor clusters
by name, own trust files, and pairing that tries every device it finds. The
databases keep their schema. For Go users, `controllerapi.Backend` has a new
method and `protocol/schema`'s `Cluster.Revision` is a pointer.

### Added

- `--revocation-sets-dir`: a device whose certificate a revocation set in this
  directory lists is refused at commissioning. The sets are `*.json` files as
  connectedhomeip's `credentials/generate_revocation_set.py` writes them, read
  at every start. They are the server's only revocation source; without the
  flag nothing checks revocation, as before. A directory or a
  file that cannot be read stops the start.
- `--certificates-dir`: trusts the PAA certificates in this directory,
  `*.paa.der` and `*.paa.pem` as test roots, `*.prod.paa.*` as production
  roots. The files stay and are read at every start; matterjs-server deletes
  them.
- Add-on: the folders `revocation-sets` and `certificates` in the add-on's
  config folder are passed to these flags when they are there.
- The server knows 26 clusters outside the Matter model, always and without a
  flag: vendor clusters of Aqara, Eve, Heiman, IKEA, Inovelli, NEO, TCL,
  ThirdReality, WAGO, Yeelight and ZIMI, the draft electrical measurement
  cluster and connectedhomeip's UnitTesting; and the attributes WAGO adds to
  WindowCovering and Apple to Thermostat. `read` and `write_attribute` take
  their values by type, `device_command` their commands by name, and
  `GET /schema` has them. `docs/protocol.md` lists them.
- `protocol/schema` (Go): `Cluster.Custom`, `Attribute.Custom` and
  `Command.Custom` mark what is outside the Matter model.
- `device_command` and `write_attribute` take a Group Node ID as `node_id` and
  send to the group, as matterjs-server does. The result is `null`, since no
  member of a group answers. An id that names neither a node nor a group is
  now `InvalidArguments` in these two commands; it was `NodeNotExists`.
- `set_group`, `remove_group` and `get_groups` manage the groups the controller
  sends to: a group's key set and its multicast address policy. They survive a
  restart, and no answer or log line has a key. matterjs-server has no such
  command. The client package has `SetGroup`, `RemoveGroup`, `GetGroups` and
  `GroupCommand`.
- `controllerapi.Backend` has the method `Groups`; go-fabric's controller has
  it.

### Changed

- `protocol/schema` (Go): `Cluster.Revision` is a `*uint16`, nil for a cluster
  whose source states no revision.
- `enable_auto_subscription` answers once the server's subscription to the node
  is active, as matterjs-server does; it answered at once before. It fails when
  the device turns out unreachable, when the subscription is not active within
  4 minutes 15 seconds of the command, when the node is removed, when the
  server stops, and when `disable_auto_subscription` switches the node off
  meanwhile.
- go-fabric v0.49.0 (was v0.48.0) and go-fabric-ui v0.34.0 (was v0.33.0). On a
  host with several network interfaces, the first connection after pairing no
  longer waits for an address the device has withdrawn: on a Mac with nine
  tunnel interfaces it took about 1 s, where it had taken 15 to 30 s.
- `commission_on_network` tries the passcode on every device it finds and
  commissions the first that accepts it, as matterjs-server does. It took the
  first device found, which failed when two devices announced one
  discriminator. A passcode no device accepts is now answered at the end of the
  search, after `discovery_timeout_s` or three minutes, no longer at once.
- `commission_on_network` with `ip_addr` commissions the device at that address
  first and searches when that fails, as matterjs-server does. It searched only,
  so a device whose announcement did not reach the server was never found.

### Fixed

- `data_versions` in the answer of `read` and in `subscription_report` names a
  version of 0; it was left out as if the device had stated none.
- A commissioning whose search ended while a device it found had not answered yet
  has reason `timeout`, as in matterjs-server; it was `other`.
- `write_attribute` answers one entry per endpoint when it writes a list, with
  the first failure if the device refused part of it; it answered one entry per
  element and one more.
- `write_attribute` with `*` as endpoint sends a list whole, as matterjs-server
  does. It emptied the list first and sent the elements one by one.
- `set_node_binding` reports a binding the device refused; it answered status 0
  when the device had accepted the emptying of the list before.
- A device that refuses a write as a whole is answered with its status in the
  result of `write_attribute` for one endpoint, `set_acl_entry` and
  `set_node_binding`, as matterjs-server does; it was an error response.
- `resync_icd` succeeds when the subscription was restarted and only saving one
  of its two switches failed; it was answered as an error.
- With `--disable-auto-subscription`, a `disable_auto_subscription` that arrives
  while a `resync_icd` for the node runs leaves the node off; the `resync_icd`
  switched it on again. The last request decides, as matterjs-server documents.
- `subscribe` is refused with `InvalidArguments` also while a command is
  switching the server's own subscription to the node.
- Without `--disable-auto-subscription`, every start gives a node stored without
  the server's subscription one again, as matterjs-server does. A node paired or
  switched off with the flag stayed without a subscription, and no command could
  switch it on.
- The log line `fabricserver.listening` names the address the server is
  reachable at. With port 0 in `--listen` it named port 0, and the port the
  system had chosen was nowhere to be found.

## [0.23.0] - 2026-12-26

go-fabric v0.48.0 and go-fabric-ui v0.33.0. A battery device that misses its
Check-In is reported as unavailable until it is back. The databases keep their
schema.

### Changed

- go-fabric v0.48.0 (was v0.47.0), and `ble/bluez`, `ble/esphome` and
  `wifi/wpasupplicant` v0.48.0 (were v0.46.0). A battery device that misses its
  Check-In is reported as unavailable on `/ws` until a session with it stands
  again; it stayed available while the server tried to reconnect. A write of an
  ACL or a Binding no longer carries the `FabricIndex` of its entries, which some
  devices refuse. A revocation list whose signer was delegated without basic
  constraints is now read, so a certificate on it no longer passes attestation.
  The controller pages show a battery device that missed its Check-In as waiting
  to be found, no longer as reconnecting.
- go-fabric-ui v0.33.0 (was v0.32.0), built with newer versions of its libraries.
- `github.com/coder/websocket` v1.8.17 (was v1.8.16).

## [0.22.0] - 2026-12-24

A wall switch can control a light without the server: the controller pages
create, check and remove such links. The pages and the API say which Thread
network a pairing uses, and a removal that a restart interrupted can be
finished. go-fabric v0.47.0 and go-fabric-ui v0.32.0.

**Take a backup before the update if you use the bridge half.** Its databases
(`bridge.db`, `bridge-<key>.db`) move to schema 13 at the first start, and
0.21.0 refuses to open them afterwards; the backup is the only way back.

### Added

- **Links between devices.** The new tab **Links** of the controller pages shows
  which device controls which, creates a link after showing what it writes on
  which device, waits for a switch that sleeps, repairs a link that lacks its
  permission and cleans up what is left of a removed device. A link keeps working
  while this server is off. It was tried with simulated devices only so far.
  Clients of `/ws` see the result in the devices' Binding and AccessControl
  attributes; there is no command of its own for it.
- **Which Thread network a dataset is of.** The credentials page and
  `get_all_credentials` name channel, PAN IDs and active timestamp of each stored
  dataset, and mark one that is damaged. When a newer dataset of the same network
  is known, storing or using the older one gives a warning on the page, in the
  answer of `set_thread_dataset` and in the log; nothing is refused. The log of a
  commissioning names the dataset it used. Keys are never shown or logged. (#168)
- **An interrupted removal can be finished.** When the server stopped while it
  removed a node, the node came back as an ordinary one, whether or not its device
  had left. It is now listed as "Removal interrupted" (not available on `/ws`),
  and the pages offer to remove it again, to forget it or to keep it. Another
  `remove_node` removes it from the device or, when the device is not reached,
  forgets it here. A device that was only switched off then has to be reset to its
  factory settings before it pairs again.
- A bridged device of a `/bridge` declaration may state its `uniqueId`. One that
  another device already has refuses that device alone.

### Changed

- Pairing over Bluetooth makes up to three attempts to connect to the device; one
  lost connection ended it.
- A failed pairing with one of the bridge half's nodes always counts as one
  attempt towards the limit that closes the pairing window.
- A Thread device that formed a network of its own instead of joining yours is
  named as such in the pairing report (`thread-isolated-partition`).
- The connection to an ESPHome Bluetooth proxy ends after a minute of silence, and
  the wait before a reconnect goes from 2 to 32 seconds.
- A bridge node with Wi-Fi commissioning gives a join 30 seconds instead of 20 and
  reports why one failed.
- The controller pages call opening a node to another system "Share".
- For a client of `/bridge`: a level command that switches a device on or off
  follows the device's On/Off timers too; an empty product name, label or serial
  number that is declared is served as empty instead of being left out; the
  texts of refusals are worded anew, their codes are unchanged.
- For a client of `/ws`: the JSON of a Thermostat's AtomicRequest and
  AtomicResponse has the names of its request type and attribute status.
- For a Go program that embeds `controllerapi`: `Options.Attestation` is
  go-fabric's new `attestation.Policy`, whose zero value stays the server's own
  rule; one that refuses every finding sets `Decide`. `Server.SetThreadDataset`
  takes a context and returns the warning. `Credential` has `Dataset`.
- The archives and images carry the licence texts of the works they
  contain ([`THIRD-PARTY-NOTICES.md`](THIRD-PARTY-NOTICES.md)).
- go-fabric v0.45.0 → v0.47.0, its `ble/bluez`, `ble/esphome` and
  `wifi/wpasupplicant` v0.41.1 → v0.46.0, go-fabric-ui v0.30.0 → v0.32.0.

### Fixed

- The refusal of a device by its attestation names every finding that stops it.
  A test certificate beside another finding hid the others and advised
  `--enable-test-net-dcl`, which would not have helped. What is refused is
  unchanged.
- The argument log at debug level masks the credentials of a camera session
  (`ice-ufrag`, `ice-pwd`) after every kind of line break.
- A consent to an update that could not be stored is logged as a warning.
- An On/Off countdown of a bridged device no longer runs late on a busy machine.

## [0.21.0] - 2026-12-20

go-fabric-ui v0.30.0. Open issue goes through the bug form, and the issue
title tells reports apart.

### Changed

- go-fabric-ui v0.28.0 → v0.30.0: the issue title of a diagnostic report
  names kind, code or outcome, role, failed step, start date and id
  (go-fabric-ui#151), and `@thingfabric/fabric-ui/issue` exports the issue
  schema (go-fabric-ui#154). Contract unchanged (0.26.0); no source change.
- **Open issue goes through the bug form** (go-fabric-ui#154): the default
  `--issue-url` (add-on option `issue_url`) is now
  `…/issues/new?template=bug_report.yml&title={title}&report={body}`, the
  issue text in the form's new **Generated diagnostic report** field. The
  shared issue guard closed an issue with a free body as a bypass; the
  report field, carrying the report's schema marker, stands in for the
  debug log and report uploads. The former default, which an add-on's
  stored options keep, is read as the new one.

## [0.20.0] - 2026-12-19

go-fabric v0.45.0 and go-fabric-ui v0.28.0. A BeginWrite to an
unreachable node no longer holds the cluster busy. Breaking in Go: the
halves' callbacks take a context, and `protocol.Metrics` takes
attributes. The Diagnostics page can save the public JSON report to
attach to an issue.

### Changed

- **`write_atomic_attribute` holds no lock after a BeginWrite to an
  unreachable node** (#158): when no session with the node came up, the
  BeginWrite was never sent, and the cluster is not BUSY for the
  requested timeout afterwards — as matterjs-server's `wasNeverSent`
  (`ControllerCommandHandler.ts:322-325`), which counts
  `PeerUnreachableError` with an ICD asleep and a node not held. A
  BeginWrite the node did not answer still holds it. go-fabric
  v0.41.1 → v0.42.0, whose controller facade names the error
  (`client.PeerUnreachableError`); `docs/protocol.md` drops the
  difference it listed.
- **Break (Go API): `protocol.Metrics` takes attributes**, as go-fabric
  v0.44.0 → v0.45.0 does for `contract.Metrics` (go-fabric issue 824):
  `Counter(ctx, name, delta, attrs ...slog.Attr)` and
  `Gauge(ctx, name, value, attrs ...slog.Attr)`, so go-fabric's ports
  (the expvar adapter) still satisfy it. The send path's names carry no
  attributes. Migration: an implementation adds `attrs ...slog.Attr` to
  both methods. go-fabric's own metrics now carry the fabric index and the
  session type on `sessions.open`, `subscriptions.active`, `im.*` and
  `mrp.retransmits`; `/debug/vars` shows them under `<name>.by`.
- go-fabric-ui v0.27.0 → v0.28.0: the report view downloads a report's
  public variant as JSON and saves it with an issue, whose text asks to
  attach it (go-fabric-ui#146).
- go-fabric v0.42.0 → v0.44.0 and go-fabric-ui v0.26.0 → v0.27.0: host
  callbacks and host entry points take a `context.Context` first
  (go-fabric issue 811), the tracing port (issue 812). The contexts
  go-fabric and go-fabric-ui hand the server's callbacks are passed on:
  the bridge half's state reads and patches run under the command's or
  the change's context, the OTA update log line and the attestation
  findings are logged with the callback's context, the OTA store's
  `Commit` and `Abort` receive `Put`'s. No behaviour change beyond the
  context.
- **Break (Go API): the halves' observers, sinks and `protocol.NewConn` take a context**, as
  go-fabric's do (issue 811). Migration: add `ctx context.Context` as
  the first parameter of every implementation and pass a context to
  every call:
  - `protocol.Metrics`: `Counter(ctx context.Context, name string, delta
    int64)` and `Gauge(ctx context.Context, name string, value int64)`
    — go-fabric's `contract.Metrics` satisfies it again; ctx is the
    connection's lifetime context, without its cancellation.
  - `protocol.ConnObserver`: `ConnOpened(ctx context.Context, rec
    ConnRecord)` and `ConnClosed(ctx context.Context, rec ConnRecord, end
    ConnEnd)` — the connection's request context, `ConnClosed`'s without
    its cancellation.
  - `protocol.ReportSource.OnReport(fn func(ctx context.Context, s
    ReportSummary))`: fn receives the context of the work that kept the
    report.
  - `protocol.NewConn(ctx context.Context, sock Socket, opts
    ConnOptions)`: the connection's context (its request's); the
    connection keeps its values, not its cancellation.

## [0.19.0] - 2026-12-16

The rest of the matterjs-server 1.6.1 pin lift: fabric-scoped list writes
filtered and refused as matterjs-server does (fail closed), the `/ws` OTA
cache dropped after a failed update, global attributes in
`attribute_updated` held by tests.

### Changed

- **Fabric-scoped lists are written only for our fabric** (`/ws`), as
  matterjs-server 1.6.1 writes them: in `write_attribute` of the ACL
  `0/31/0`, a Binding `*/30/0` or any other fabric-scoped list, an entry
  with FabricIndex `0` or `null` (the CHIP Python cluster classes'
  default) goes without one and the device fills in our fabric; an entry
  naming another fabric, or any FabricIndex while our fabric index on the
  node is not known, fails the write before anything is sent — `Status`
  `135` (CONSTRAINT_ERROR) for a specific endpoint, `InvalidArguments`
  for a wildcard endpoint. While our index is not known, an untimed write
  to a specific endpoint answers `135` even without a FabricIndex.
  `set_acl_entry` and `set_node_binding` send their entries without a
  FabricIndex (before, with the `CurrentFabricIndex` of the node data)
  and answer `135` while our index is not known; `write_atomic_attribute`
  answers `135` for such a refusal before it takes the lock. A
  FabricIndex that is no index, a value that is not a list and an entry
  that is not an object are refused too. Fabric-scoped lists are the
  arrays with fabric-scoped or fabric-sensitive access, as matter.js
  marks them.
- **`set_acl_entry` and `set_node_binding` answer `135` while our fabric
  index on the node is not known** (`/ws`), where they used to write: a
  node stored before go-fabric recorded the index, or imported, until a
  report carried its `CurrentFabricIndex`. matterjs-server answers the
  same through its writer's fabric-index check.
- **A failed or cancelled update drops the cached update** (`/ws`):
  `check_node_update` and `update_node` ask the update manager again
  after the manager's `UpdateFailed`, as matterjs-server drops its cached
  update on `updateFailed`.

## [0.18.0] - 2026-12-16

Schema 15 on `/ws` with `write_atomic_attribute`, the matterjs-server pin
1.6.1, the compatibility leg on matter-python-client 1.6.1 (Home
Assistant 2026.12's), and the pages cut the server's own report on
demand (go-fabric-ui `v0.26.0`).

### Added

- **Cut the server's own report on demand from the pages** (`--web`): a
  device node's and the controller's Diagnostics pages offer the kind
  `server` in their run-diagnosis choice (go-fabric-ui `v0.26.0`,
  contract 0.25.0, `fabricui.HostDiagnoser`), as `diagnose` with kind
  `server` already did on `/ws` and `/bridge`.
- **Schema 15 and `write_atomic_attribute`** (`/ws`): `server_info` states
  `schema_version` 15 (minimum 11 unchanged), and the server writes an
  attribute with the Atomic quality — the Thermostat's `Presets` and
  `Schedules` — inside one atomic write: `AtomicRequest` BeginWrite, the
  write with the data version, CommitWrite, or RollbackWrite when the
  device refuses the write, as matterjs-server 1.6.1 runs it. The answer
  is one entry in `write_attribute`'s shape. An endpoint's
  cluster has one of them at a time: until it ends, a second and every `write_attribute` to an Atomic attribute of that
  cluster answer `156` (BUSY) without anything sent. Test nodes check the
  arguments and answer 0 (docs/protocol.md §Atomic writes).
  `client.WriteAtomicAttribute` with `WriteAtomicOptions` calls it;
  `protocol/schema` gains `Attribute.Atomic`, `GlobalEnum`, `GlobalStruct`,
  `Enum.Value` and `Struct.Field`, the generator emitting the snapshot's
  global datatypes.

### Changed

- go-fabric-ui `v0.26.0` (was `v0.25.0`).
- **The matterjs-server pin of the `/ws` contract is 1.6.1** (`8ceddf9a`,
  was `0bd06f22`): every citation moved to the new pin; the compat
  fixtures are extracted from its `docs/websockets_api.md`.
  matterjs-server caught up on two documented differences, which are
  closed: event timestamps (matter.js's resolved timestamp) and the
  fabric label, which matterjs-server now cuts at 32 UTF-8 bytes (was 32
  UTF-16 units) as this server did, and which is now also trimmed at its
  end after the cut, as matterjs-server does. Fabric-scoped list writes
  (`set_acl_entry`, `set_node_binding`, `write_attribute` of a
  fabric-scoped list) are not adopted yet (docs/protocol.md §Not yet
  adopted). Attestation stays strict with `--enable-test-net-dcl`, where
  matterjs-server 1.6.1 accepts a Certification Declaration it cannot
  check against an unreported VendorID or ProductID (owner decision
  2026-12-16, docs/by_design.md B28).
- The CI job `compat-python` runs `matter-python-client==1.6.1`, the
  client Home Assistant core 2026.12.0 pins (was 1.5.5, core 2026.11);
  `test/compat/ha-commands.txt` cites Home Assistant's path at core
  2026.12.0, whose set of calls and events is unchanged. The job calls
  `write_atomic_attribute` on the reference bridge's thermostat
  (docs/compat.md §Schema 15).

## [0.17.0] - 2026-12-16

go-fabric-ui `v0.25.0`. A failed commissioning names its pairing report,
typed client methods for the reports, and a device node's pages list the
server's own reports.

### Added

- **`report_id` on a failed commissioning** (`/ws`): the error frame of a
  `commission_with_code` or `commission_on_network` whose pairing
  go-fabric recorded names that pairing report in `report_id`, which
  `get_diagnostic_report` serves. Additive and without an opt-in: Home
  Assistant's matter-python-client and matterjs-server's ws-client ignore
  error-frame keys they do not know (docs/protocol.md §Diagnostic
  reports). `protocol.Error` gains `ReportID` and `WithReportID`.
- **Typed client methods for diagnostic reports** (package `client`, both
  halves): `GetDiagnosticReports` (with `ReportFilter`),
  `GetDiagnosticReport` and `Diagnose` (with `ReportRendering`, the
  request a `protocol.DiagnoseRequest`), answering
  `protocol.ReportSummary` and `protocol.ReportResult`, and
  `Event.DiagnosticReport` decoding the `diagnostic_report` event.
- **The server's kind on a device node's pages** (`--web`): a node's
  Diagnostics page lists and opens the server's own reports beside the
  node's, as its `/bridge/<key>` path does (go-fabric-ui `v0.25.0`,
  `NodeEntry.Reports`, `Options.NodeReports`).

### Changed

- go-fabric-ui `v0.25.0` (was `v0.24.1`). The controller's report source
  is go-fabric-ui's `gofabric.ControllerReports`, the one the controller
  pages serve; the daemon's copy of its on-demand mapping is gone, so
  `/ws` and the pages cannot answer different kinds or refusals.

## [0.16.0] - 2026-12-16

go-fabric `v0.41.1` and go-fabric-ui `v0.24.1`. Diagnostic reports on
`/ws` and `/bridge`, the server's own report kind, and `--issue-url`.

### Added

- **Diagnostic reports**: the reports
  go-fabric v0.40.0 keeps of a pairing, a node's reachability, a device
  node's composition and commands, an update, a camera session and a
  start, with a diagnosis, guided steps and a full and a public variant.
  `/ws` serves the controller's, `/bridge/<key>` that device node's, both
  with the same three commands — `get_diagnostic_reports` (heads, newest
  first, filtered by `kind`, `node_id`, `fabric_index`, `endpoint`,
  `limit`), `get_diagnostic_report` (`variant` public by default or full,
  `format` json or markdown) and `diagnose` (an on-demand report) — and
  the event `diagnostic_report` to a connection that issued one of them
  (an opt-in: a client that does not know the event never gets it). All
  additive: `/ws` stays at schema 14, `/bridge` at schema 2. The
  controller pages read the same source.
- **The server's own report kind, `server`**: the server's and its
  libraries' versions, both halves' protocol numbers, the consumers
  connected with their `User-Agent`'s product tokens, and how every connection of both
  halves ended (closed, closed with an error, dropped, terminated by the
  server, shut down); cut on demand and when a connection drops or is
  terminated (at most once per 10 minutes), the newest 20 kept in memory,
  a client's address and a `/bridge` node's key hashed in the public
  variant. Every report go-fabric
  keeps carries a `go-fabric-server` section with the versions and the
  consumers connected.
- `--issue-url` (`FABRIC_SERVER_ISSUE_URL`, add-on option `issue_url`):
  where the pages' **Open issue** files an issue about a diagnostic report,
  this project's issue form by default; `off` offers only the copy. A URL
  of another scheme, without a host or with credentials stops the start.

### Changed

- go-fabric `v0.41.1` (and `ble/bluez`, `ble/esphome`,
  `wifi/wpasupplicant` `v0.41.1`), go-fabric-ui `v0.24.1`. go-fabric now
  takes an instance lock on every store (`<store>.lock`, beside
  `<store>.pid`): a second process on the same `--storage-path` fails at
  start, and a store written by a newer release is refused
  (`store.ErrSchemaNewer`) — a downgrade needs the backup taken before the
  update. Deleting a device node removes its store's `.lock` and `.pid`
  with it.

## [0.15.0] - 2026-12-13

go-fabric `v0.38.2` and go-fabric-ui `v0.23.0`. A hot add-on backup,
the add-on's own AppArmor profile and a liveness watchdog, and a device
node that waits for its bridge client's first declaration.

### Added

- **Hot backup** (#134): `--backup-socket` serves a consistent snapshot
  of every store on a Unix socket (`<store>.snapshot`; go-fabric's
  `Controller.SnapshotStore` and `Node.SnapshotStore`, a closed store
  copied as it is); `--backup snapshot` and `--backup remove` are a host's
  pre- and post-backup hooks; a start adopts a snapshot whose store is
  missing (a restore) and removes one beside its live store;
  `--snapshot-on-stop` writes them at the stop. An erase and a node's
  deletion remove the node's snapshot. The add-on is backed up `hot`: a
  nightly backup no longer restarts it.
- **Add-on: its own AppArmor profile** (#143, `addon/apparmor.txt`,
  `apparmor: true`): s6-overlay, `run.sh` and the daemon, the host's
  network (UDP, TCP, mDNS multicast, netlink), Unix sockets with the hot
  backup's, read of the image, writes under `/data` and the config
  folder (and `/run`, `/tmp` for s6-overlay and bashio) only. Parsed, not
  yet enforced on a real Supervisor.
- **Add-on: the Supervisor's watchdog** (#143): `watchdog:
  "http://[HOST]:[PORT:8099]/livez"`. The pages' listener answers
  `GET /livez` with `200` whenever it serves, independent of the
  controller and the nodes, to the `--web-admin-source` (the Ingress
  proxy's `172.30.32.2`) under a `Host` that is the listener's own IP
  address; every other client is still refused. `/health` keeps its
  meaning. The daemon stays root inside the container, by decision: the
  Supervisor creates its API socket root-owned with mode `0600` and lets
  the mount decide who reaches it (supervisor `supervisor/api/sockets.py`
  lines 79-80 at 35a0ef4; `docs/addon.md`).

### Fixed

- **A device node is primed with its bridged devices after a restart**
  (#132). A device node that holds a fabric no longer starts before its
  bridge client declared its devices: it is **pending** — its half serves
  the client at `/bridge`, the pages show the node pending with the reason,
  its node routes answer `503 node_pending` — and starts when the client's
  first `declare` is applied, so every subscription the node re-establishes
  is primed with an Aggregator PartsList that names the declared devices
  (go-fabric#754; before, it named none until the client declared, which a
  controller such as Apple Home may take as every device removed). That
  first `declare` answers once the node started, with the endpoint numbers.
  Without a declaration the node starts after 2 minutes, as before
  (`fabricserver.node.start_undeclared`). A node without a fabric starts at
  once. A pending node is not erased or deleted, and a
  start that fails after the pending keeps the daemon running with the
  warning `node_start_failed`. `/health` stays `200` while a node is
  pending.

### Changed

- go-fabric `v0.38.2` and go-fabric-ui `v0.23.0`.
  - go-fabric v0.38.2: `controller.Pair` commissions a device whose node
    record could not be saved when it looked the device up (go-fabric
    issue 778); `client.Registry.ForDevice` returns that node with
    `client.ErrNotPersisted`. No API change here.
  - go-fabric v0.38.1: a store transaction that reads before it writes now
    takes SQLite's write lock at its begin, so it waits out `busy_timeout`
    for a concurrent writer instead of failing with `SQLITE_BUSY`
    (go-fabric#778). That `SQLITE_BUSY` was why a commissioning stalled
    until its two-minute deadline (issue #140).
  - go-fabric-ui v0.23.0 adds the pending node state (contract 0.23.0,
    additive).
- go-fabric `v0.38.0` (with `ble/bluez`, `ble/esphome` and
  `wifi/wpasupplicant` at `v0.38.0`) and go-fabric-ui `v0.22.0`
  (issue #131). A bridged cluster's typed server comes from its device
  (`device.ServerOf`); a nullable attribute of a patch decodes into
  go-fabric's `spec.Nullable` (the wire is unchanged: `null` is the
  null). The BlueZ central and peripheral and the ESPHome central open
  under the daemon's context; the node's BlueZ peripheral logs to the
  daemon's log.
- **`/bridge`:** `surface` passes go-fabric's report through, whose JSON
  is now one nested form: `level_origin`,
  a decision's `reason` and a change's `before` and `after` are objects
  where they were text. The shape is go-fabric's `surface.Report`.
- **`/ws`:** `camera_start_stream` refuses a codec name go-fabric's codec
  enums do not carry (`video.codecs`, `audio.codecs`; a member name in
  any case or a decimal is taken) with `InvalidArguments`; such a name
  reached the camera's codec check before. A start's refusals from
  go-fabric name its Go field (`ICETransportPolicy`, `Video.MinFrameRate`,
  …) instead of the WebSocket key.

## [0.14.0] - 2026-12-10

go-fabric `v0.37.0` and go-fabric-ui `v0.21.0`. The bridge protocol
breaks: a declaration groups the declarations of one physical device by
`device_key`, `device_address` and `channel_address` are gone
(`bridge_schema_version` 2). On `/ws` the wire is unchanged but for the
text of a camera provider command's refusal where a value is past its
field's bounds. The controller's database is upgraded one way at the
first start.

### Changed

- **Breaking (`/bridge`):** a declared device takes an optional
  `device_key` in place of `device_address` and `channel_address`
  (go-fabric's `device.Options.DeviceKey`, issue #129): an opaque
  string, at most 256 bytes, that groups the declarations that are one
  physical device, so a ConfigurationVersion raise reaches every endpoint
  of the device; absent or empty, the device is its own. It is never
  served, and a changed key replaces the device. `device_address` and
  `channel_address` are refused: by `declare` as any unknown member, by
  `host` with `InvalidArguments` naming `device_key` (go-fabric no longer
  takes a host's addresses at run time). `client.HostStatement` loses
  `DeviceAddress` and `ChannelAddress`. `bridge_schema_version` is 2.
  Migration: a client that sent `device_address` to group the
  declarations of one device sends it as `device_key`; one that sent it
  for any other reason drops it.
- **Breaking (`/bridge`, what controllers see):** a bridged device's
  BridgedDeviceBasicInformation serves only what the declaration states
  (go-fabric v0.37.0): VendorName from `vendor`, NodeLabel from `name`,
  and VendorID, ProductID, ProductName and ProductLabel from the
  `initial` of a declared `BridgedDeviceBasicInformation` cluster. A
  controller no longer sees a ProductName or ProductLabel derived from
  the device's address (or "Bridged Device"), the node's VendorName,
  VendorID and ProductID, or the CSA test pair 0xFFF1/0x8001, unless the
  client states them. A stated VendorID of 0 or above 0xFFF4, or
  ProductID 0, refuses the device (`InvalidArguments`).
- `/ws` camera provider commands (`send_webrtc_provider_command`,
  `camera_provide_answer`, `camera_provide_ice_candidates`; issue #129): the JSON form of a WebRtcTransportProvider command — keys
  matched with case and word separators ignored, unknown keys and two
  spellings of one field refused, `originatingEndpointId` dropped, `null`
  on an optional field that is not nullable unset, every mandatory field
  required, each value of its field's JSON type — is this server's now,
  ported from go-fabric v0.36.1, and the request goes to go-fabric's
  typed method of the command (`Provider.ProvideOffer`, `SolicitOffer`,
  `ProvideAnswer`, `ProvideICECandidates`). A refusal of the JSON form
  keeps its wording, error 8. A value of the right JSON type past its
  field's bounds is refused by go-fabric, still error 8, with go-fabric's
  text, which names the field by its matter.js property: for example
  `videoStreams takes 1 to 16 entries` (was `videoStreams must be an
  array of 1 to 16 entries`), `iceTransportPolicy must be 1 to 16
  characters` (was `… must be a string of 1 to 16 characters`),
  `iceCandidates[0].sdpMid must be at least 1 characters` (was
  `ice_candidates[0].sdpMid must be a string of at least 1 characters`).
  A client that matches on those texts follows them. `camera_start_stream`
  reads `ice_servers` by the same converter as the raw route, so an ICE
  server is refused alike on either route.
- The fabric label is written under the request's context
  (`Fabric.SetLabel(ctx, label)`, go-fabric #20): `set_default_fabric_label`
  and the pages' label change end with their caller.
- Built on go-fabric `v0.37.0` (and its `ble/bluez`, `ble/esphome` and
  `wifi/wpasupplicant` `v0.37.0`) and go-fabric-ui `v0.21.0`, over
  go-fabric `v0.36.1` and go-fabric-ui `v0.20.0`; Go 1.27.5 (go.mod, the
  workflows and both images). The first start moves the controller's
  registry in `fabric-server.db` from schema v3 to v4 (go-fabric
  `controller/client/sqlstore`); 0.13 does not read the upgraded file, so
  back it up before the update. The device stores do not move.

### Added

- The controller pages' Updates tab lists the stored OTA images: the
  daemon passes its image store to go-fabric-ui
  (`gofabric.ControllerOptions.Images`, issue #126), so
  `capabilities.update_images` is true and `GET
  /controller/updates/images` lists the uploaded and the ledger's stored
  images; with `--disable-ota` it stays false and the section is hidden.
- With go-fabric-ui `v0.21.0` the pages show the updates the controller's
  checks found per node (`available_updates`, kept in the controller's
  database across a restart, go-fabric #733), and a node can be renamed
  (BasicInformation NodeLabel).

## [0.13.1] - 2026-12-08

Commissioned nodes connect again after a restart (go-fabric `v0.36.1`), and
the add-on's stop logs no busybox error. No change on `/ws` or `/bridge`,
and the stores need no upgrade from 0.13.0.

### Fixed

- Commissioned nodes connect again after a restart. On 0.13.0 the
  controller half started none of its stored nodes (go-fabric #729: a
  controller built with `ManualStart` gave its node registry no start, so
  `Registry().Start` left every stored node down), and a node was reached
  only in the run that commissioned it. go-fabric `v0.36.1` fixes it;
  `TestStoredNodeConnectsAfterRestart` (`controllerapi`) holds it on the
  daemon's start order.
- The add-on's stop no longer logs `sh: invalid number '--'`. s6-overlay's
  TERM forwarder (`S6_CMD_RECEIVE_SIGNALS`) passed `--` to the base's
  busybox `kill`, which takes it only as its first argument; the TERM still
  reached the daemon. The image carries s6-overlay's own fix of that line
  until the base ships a release with it, and the CI's add-on stop fails on
  the message.

### Changed

- Built on go-fabric `v0.36.1` over `v0.36.0` (`ble/bluez`, `ble/esphome`
  and `wifi/wpasupplicant` stay at `v0.36.0`). No change on `/ws` or
  `/bridge`, and the stores need no upgrade.

## [0.13.0] - 2026-12-08

go-fabric `v0.36.0` and go-fabric-ui `v0.20.0`: no change on `/ws` or
`/bridge`, and the stores need no upgrade from 0.12.0. A
`--bridge-extensions` (add-on: `surface_extensions`) that still names the
retired `BD-chip-Thermostat-Schedules` must drop it, or the start stops.

### Changed

- Built on go-fabric `v0.36.0` (and its `ble/bluez`, `ble/esphome` and
  `wifi/wpasupplicant` `v0.36.0`) and go-fabric-ui `v0.20.0`, over
  go-fabric `v0.35.0` and go-fabric-ui `v0.18.2`. The `/ws` and `/bridge`
  wire is unchanged, and the stores need no upgrade (no store schema
  moved). Inside, the Matter identifiers are go-fabric's typed ones
  (`datatype`) end to end and become plain numbers only at the JSON
  boundary; the controller half observes its nodes through the node
  registry's registrations, set before the nodes start, where it used to
  hand the controller a hook set per node.
- The OTA log: an update's download progress (go-fabric's new
  `transfer_progress` event, at most once a second per update) is logged
  at DEBUG as `fabricserver.ota.update`, so INFO keeps the update's steps
  only; the provider's status reports (`status`) are logged at INFO with
  the status and the version they name.
- `--bridge-extensions BD-chip-Thermostat-Schedules` (the add-on's
  `surface_extensions`) now stops the start as an unknown ID: go-fabric
  `v0.36.0` removed the retired ID, which selected nothing since go-fabric
  `v0.29.0`. Drop it from the flag; Thermostat schedules need no entry.
  The start warning `fabricserver.surface.extension_retired` goes.
- The pages (`--web`) show a running update's transfer progress
  (go-fabric-ui `v0.20.0`).
- A camera session whose release fails when its `/ws` connection goes
  away is logged at WARN as `fabricserver.camera.release_failed`
  (go-fabric `v0.36.0` reports the failure; the connection closes either
  way).

## [0.12.0] - 2026-12-06

Firmware updates (OTA) on `/ws`, on go-fabric `v0.35.0` and go-fabric-ui
`v0.18.2`: Home Assistant's update entity shows and installs the updates of
the CSA's ledger and of uploaded images. OTA is on by default
(`--disable-ota` turns it off) and keeps its images under
`<storage-path>/ota/`. The stores need no upgrade from 0.11.0: go-fabric
`v0.34.0` to `v0.35.0` change no store schema.

### Added

- **Firmware updates (OTA).** `check_node_update`, `update_node` and
  `initiate_ota_upload` with `POST /ota-upload/<upload_id>` now work, on
  go-fabric's OTA push: Home Assistant's update entity offers the updates
  of the CSA's ledger and installs them. On by default; `--disable-ota`
  turns it off (the commands then answer "OTA is disabled", as
  matterjs-server with OTA disabled). The images are kept under
  `<storage-path>/ota/`, written whole or not at all and served from the
  file. Uploaded images are offered as the ledger's are;
  `--enable-test-net-dcl` also asks the test-net ledger and offers its test
  images; `--dcl-offline` asks no ledger (also for `get_vendor_names`);
  `--ota-upload-max-in-flight` (5) and `--ota-upload-max-size-mb` (64)
  bound the uploads; an upload is streamed into the store, never held in
  memory whole. Only `update_node` consents to an update; the consent is
  kept in `fabric-server.db` (not sealed by `--seal-key-file`: it names no
  secret) and survives a restart, the update taken up again by the next
  check. With `--disable-auto-subscription` the update manager checks on
  request only (`check_node_update`, `update_node`), as matterjs-server,
  and the stored images no node needs are then not removed on their own.
  Differences from matterjs-server: an uploaded image is offered and
  delivered without `--enable-test-net-dcl` (matterjs-server shows it
  without test images but never delivers it), the consent survives a
  restart (matterjs-server keeps it in memory), a `software_version`
  string must be decimal digits, an unknown node's check is
  `NodeNotExists`, the update manager's refusal is `UpdateError`, and
  there is no `--ota-provider-dir` ([protocol.md](docs/protocol.md#ota);
  #118, #119, #120, #121).
- Add-on: the options `disable_ota` and `dcl_offline`; `/data/ota` is left
  out of the add-on's backups.

### Changed

- go-fabric `v0.35.0` (with `ble/bluez`, `ble/esphome` and
  `wifi/wpasupplicant` `v0.35.0`); the protocol tables did not change.
- go-fabric-ui `v0.18.2`: the page's Origin check refuses an `Origin`
  that carries `?`, `#`, `%` or a byte outside printable ASCII
  (go-fabric-ui#105). No browser sends one; no route or setting changes.

### Fixed

- Two fabric label changes close together (`set_default_fabric_label` and
  the page, or a change during the start's push) could leave `server.json`
  on the later label and the fabric on the earlier one: the earlier
  change's background push set the fabric's label once more after the
  later change. A change now ends the push still running and waits for it
  before it stores the new label (#113).

## [0.11.0] - 2026-12-05

The release after the project's review,
on go-fabric `v0.34.0` and go-fabric-ui `v0.18.1`. **The add-on's API needs
a token from now on** (see *Security*): Home Assistant's Matter integration
is pointed at its new URL once after the update. No 32-bit archive or image
is built any more (see *Removed*). The stores need no upgrade from 0.10.0:
go-fabric `v0.26.0` to `v0.34.0` add no migration. Sealing the stores with
`--seal-key-file` is opt-in and one way; back up `--storage-path` before
turning it on.

### Added

- `fabricserver.teardown.done`, the daemon's last log line, after the last
  stop of the teardown; with `fabricserver.stopped` before it the shutdown
  finished cleanly (`docs/operations.md`, Stopping). The CI stop check of
  the add-on image reads both.
- `--seal-key-file` seals the secrets of `fabric-server.db` (the CA, the
  fabric's keys, the resumption records, the group keys, the kept
  onboarding codes, the ICD keys) and of every device node's store at rest
  under one key (go-fabric `controller.Config.Sealer`,
  `node.Store.Sealer`), opt-in. The key file holds 64 hex digits, is
  created when missing and refused when group or others may read it (not checked on Windows). The
  first start with it seals and scrubs an existing database — one way;
  back up first. `--seal-key-previous-file` rotates the key at start,
  store by store. A start under another key, or without the key on a sealed
  controller database or a commissioned node's sealed store, fails naming
  the flag; nothing is deleted. With
  `--controller-keep-onboarding-codes` and no key the start warns
  (`fabricserver.seal.off`). `server.json` (the Wi-Fi credentials and
  Thread datasets) and `nodes.json` (the registry nodes' passcodes) are
  sealed whole under the same key (`{"sealed": "v1", "data": …}`): a file
  in clear is sealed in place once the store beside it opened under the
  key, a rotation moves it to the new key, and one under another key or
  without the key stops the start naming the file (#85); so
  is `bridge-credentials.json`, the first node's drawn passcode, written once that node's store opened, so a start that fails
  before leaves none, and none in clear under a key.
  (`docs/operations.md`, Sealing at rest; #76.)
- `--seal-key-previous-remove` (env `FABRIC_SERVER_SEAL_KEY_PREVIOUS_REMOVE`,
  needs `--seal-key-previous-file`): the previous key file is removed once
  everything in `--storage-path` is under the new key, before the daemon
  serves (`fabricserver.seal.previous_removed`): every store file opened
  in this start and every sealed settings file opens under the new key. A
  reseal with an error, a store this start did not open (a half that is
  off, a registry node that did not start) or a settings file still under
  the old key keeps it (`fabricserver.seal.previous_kept`, with the
  reasons); the next start with the file finishes the rotation. The check lists `--storage-path` itself, so a path
  with a glob metacharacter (`fabric[prod]`) is checked as well.
- The add-on rotates its seal key: put the new key as `seal.key.new`
  beside `seal.key` in the add-on config folder; the next start renames
  `seal.key` to `seal.key.previous` and `seal.key.new` to `seal.key`
  itself, reseals every store to the new key and then removes
  `seal.key.previous`. With the bridge off it keeps the file until a start
  with the bridge has moved the bridge's stores too; every start warns
  while it is there, and a new rotation is refused until then. A missing `seal.key` beside
  `seal.key.previous` stops the add-on instead of drawing a new key.
- Add-on option `seal_databases` (off by default) seals the stores at
  rest with a key the first sealed start creates in
  `addon_configs/<slug>/seal.key`; the key is kept in the add-on's backup.
  One-way: with sealed stores the add-on refuses to start with the option
  off or the key missing (#84).
- Tooling: `coverfloor` fails a package without a floor
  (`cmd/fabric-server` has one now); `check-protection.sh` also checks the
  jobs without `name:`; citecheck reads the go-fabric and go-fabric-ui pins
  from `go list -m`.

- A cap on concurrent `/ws` clients (`controllerapi.Options.MaxConnections`,
  default 32, the new flag `--max-connections`); a client beyond it gets
  HTTP 503 before the upgrade.
- CI job `test (386)` and `make test-386`, which vet and test on 32 bit,
  keeping the code 32-bit clean although no 32-bit build ships (#98); the
  controller tests now build on 32 bit.
- `--token-file`, `--listen-allowed-hosts` and
  `--web-admin-unauthenticated` (see Security).
- The pages' status shows the pages' admin in `--web-admin-source` mode
  (the add-on's web UI) the API URL with its token
  (`ws://localhost:5580/ws?token=<token>` for the add-on; the bound
  listener's address and port, a Unix socket's path) and the token, each
  hidden until revealed, with a copy button (go-fabric-ui
  `Options.HostSecrets`, thingfabric/go-fabric-ui#100); in `--web-admin`
  with an API token, to a request carrying it (go-fabric-ui v0.18.0's
  admin secret, see Changed). Not without an API token, never logged. The
  add-on's `api_token` copy in its config folder stays; `addon/DOCS.md`
  names the web UI first.
- The pages' "open window" on a device node without a fabric replaces
  the node's own commissioning window instead of answering 409
  (go-fabric-ui `Options.ReplaceOwnWindow`, thingfabric/go-fabric-ui#99);
  a running window the page opened, and another administrator's, stay
  409.

- `GET /schema`: a bitmap's `x-bitmap-widths` gives each member's number
  of bits beside `x-bitmap-bits`, its first bit.

### Changed

- `/ws` `commission_on_network`: `ip_addr` is a preference — the device
  of the filter that announces it, else the filter's device that answered
  without it, as soon as a later 2-second search round finds it again (when
  none does, at the window's end) — and an IPv6
  link-local `ip_addr` (fe80::/10) is ignored, as matterjs-server ignores
  one starting with `fe80`; before, an address the device did not announce
  failed after the whole window.
- The systemd unit has a second state directory, `fabric-server-seal`, for
  the seal key (`FABRIC_SERVER_SEAL_KEY_FILE=/var/lib/fabric-server-seal/seal.key`,
  commented out); `docs/operations.md` (systemd) says how to turn sealing
  on, where to back the key up and why not `LoadCredential=`, verified on
  systemd 259.
- go-fabric-ui v0.17.0 → v0.18.0. The pages ask for the API token: with
  `--web-admin` and an API token (`--token-file`, `--token`) the token is
  the pages' admin secret (`fabricui.Options.AdminSecret`, #97); an admin request carries it, and with it reads the API URL
  with the token and the kept onboarding codes; wrong tokens are throttled
  per source (429). `--web-admin` with an API token no longer needs
  `--web-admin-unauthenticated`, on loopback or beyond (without a token it
  still does); a token with a byte outside visible ASCII stops the start
  with `--web-admin`. Where the token crosses plain HTTP beyond loopback
  the start warns and advises a TLS proxy:
  `fabricserver.api.plain_ws` for `/ws` on a non-loopback TCP listener,
  `fabricserver.web.plain_http` for `--web` beyond loopback with the
  token as the pages' admin secret. With `--web-admin-source` instead,
  where the pages hand the token to the named source's requests only,
  the start logs one info line naming the source
  (`fabricserver.web.token_to_source`).
- The add-on's `bluetooth_proxies` entries are masked in the configuration
  form (they carry the ESPHome API key).
- **Release integrity.** A release tag whose commit is not on `main` is
  refused; the release archives, `SHA256SUMS`, the container image and the
  add-on images carry a build provenance attestation, verifiable with
  `gh attestation verify` (`docs/operations.md`, Verifying a release). A
  manual add-on image build runs only from a release tag.
- The release archives and both images carry the licence texts of every
  linked module (`licenses/`, `THIRD-PARTY-NOTICES.md`; in the images under
  `/usr/share/doc/fabric-server/`), go-fabric's and go-fabric-ui's own
  notices included; `make licenses` refuses an unknown licence and a
  linked module without its text.
- The images' builder and runtime bases are pinned by digest and moved by
  Dependabot; a family lift (`thingfabric.dev/*`) is never auto-merged.
- **The add-on's stop reaches the daemon at once.** The add-on image hands
  the stop signal to the daemon (`S6_CMD_RECEIVE_SIGNALS=1`), which then
  finishes its shutdown within the 60 s the Supervisor waits; before, s6
  signalled it last and killed it 3 s later, which cut the teardown
  (s6's own kill grace stays at its 3 s default: s6 waits for the daemon's
  exit before its final stage, so a stop ends about a second after the
  daemon's teardown).
- The add-on needs Supervisor 2026.06.0 or later (its `app_config` folder
  map); before 2026.06 that folder is named `addon_configs`, not before
  2026.07 as the docs said.
- `--bridge-extensions`' help lists go-fabric's register IDs from go-fabric
  itself: the six that select a feature as known, the retired
  `BD-chip-Thermostat-Schedules` apart as accepted and selecting nothing;
  `docs/operations.md` names the same IDs.
- `/bridge` `declare` refuses more than 8192 devices per declaration and a
  device key longer than 256 bytes (`InvalidArguments` naming the cap).
- The add-on image's Home Assistant base images are pinned by digest
  (amd64, aarch64 at 2026.11.1).
- No 32-bit builds any more: the release archives, the image and the Home
  Assistant add-on are built for linux/amd64 and linux/arm64 (aarch64)
  only. An armv7 installation stays at its version.
- `/ws`: a node's `available` follows matterjs-server — true while its
  connection is Connected or Reconnecting; a node restored at start is
  unavailable until it was Connected once. A node that briefly
  re-subscribes no longer flaps to unavailable, and a node is available in
  its commissioning's answer (#81).
- `/ws`: a stored node that failed to load stays hidden, as in
  matterjs-server; documented, with the onboarding codes not being on
  `/ws` (#75, #74; `docs/protocol.md`).

- go-fabric-ui `v0.14.1` → `v0.16.0` (contract 0.16.0). The controller
  pages answer `POST /api/v1/controller/commission` on a closed controller,
  or with a pairing template go-fabric refuses as `ErrConfiguration`, with
  500 instead of 400 (the cause in the log); a pairing code's own fault
  stays 400. A controller source error of a kind the route does not
  declare is 500. `PUT /api/v1/controller/fabric/label` refused by
  `--default-fabric-label` stays 409, now a declared status titled
  "Refused by the host"; `POST /api/v1/controller/nodes/{id}/ping`
  declares 409 and 502.
- go-fabric `v0.26.0` → `v0.28.0`; `ble/bluez`, `ble/esphome`,
  `wifi/wpasupplicant` `v0.26.0` → `v0.27.0` (go-fabric did not change
  them in `v0.28.0`). No source change; `protocol/schema` regenerated
  (`x-go-fabric-version`). A `/bridge` batch's failure now arrives as
  go-fabric's `*node.BatchError`, one entry per failed call.
- go-fabric `v0.28.0` → `v0.29.0` (matter.js pin `db91886c`); nested
  modules and go-fabric-ui `v0.16.0` unchanged. `protocol/schema`
  regenerated (`x-go-fabric-version`, `x-matter-source-commit`). go-fabric
  retired the extension `BD-chip-Thermostat-Schedules`: a Thermostat's
  `MatterScheduleConfiguration` now composes on the bridge node without
  `--bridge-extensions`. The ID is still accepted until go-fabric removes
  it (v0.31.0 at the earliest), selects nothing, no longer appears in the
  `surface` report, and the start warns
  (`fabricserver.surface.extension_retired`); drop it from
  `--bridge-extensions` and the add-on's `surface_extensions`. The policies
  digest of a node that named it moves once (#87).
  Indirect, through go-fabric: `golang.org/x/net` `v0.62.0` → `v0.63.0`,
  `modernc.org/libc` `v1.79.0` → `v1.80.1`, `modernc.org/sqlite`
  `v1.61.1` → `v1.63.0`.
- `github.com/oapi-codegen/runtime` `v1.9.0` → `v1.9.1` (indirect,
  through go-fabric-ui).
- go-fabric `v0.29.0` → `v0.32.0`; `ble/bluez`, `ble/esphome`,
  `wifi/wpasupplicant` `v0.27.0` → `v0.30.0`; go-fabric-ui `v0.16.0` →
  `v0.17.0` (contract 0.17.0). `protocol/schema` regenerated
  (`x-go-fabric-version` only; the matter.js pin stays `db91886c`).
  Through go-fabric: `Bridge.Stop` ends a running Identify countdown, a
  window snapshot no longer straddles a transition, a host value encoder
  that writes a malformed element answers FAILURE for its path.
- `/bridge` `changed`: a LevelControl "with On/Off" command
  (MoveToLevelWithOnOff, MoveWithOnOff, StepWithOnOff) that switches the
  light on or off now also sends one `changed` of `OnOff` with origin
  `command` beside the `LevelControl` ones. Before, go-fabric reported that
  switch as the host's own `set`, which `/bridge` does not echo, so the
  host never learned it (go-fabric v0.32.0, issue 658; `docs/protocol.md`).
- Tools: golangci-lint `v2.14.0` → `v2.15.0`, govulncheck `v1.8.0` →
  `v1.10.0` (Makefile and CI together).

- `/ws` `commission_on_network`: a `filter_type` outside 1 to 4
  commissions without a filter, as matterjs-server, instead of
  `InvalidArguments`; a `filter` beyond its field (15, 4095, 65535,
  4294967295) is refused instead of cut to the field's width.
- `/ws` `get_matter_fabrics` answers `SDKStackError` when the read brought
  no Fabrics list, as matterjs-server, instead of `[]`.
- `/ws` `check_node_update` answers `UpdateCheckError` (10) and
  `update_node` `UpdateError` (11), "OTA is not available in this
  server", as matterjs-server does with OTA disabled, instead of
  `InvalidCommand`: Home Assistant's update entity handles that class.
  `initiate_ota_upload` stays `InvalidCommand`; wiring go-fabric's OTA
  push here is a bundle of its own, and `docs/protocol.md` no longer names
  a go-fabric milestone.
- `/ws` `discovery_timeout_s`: the refusal takes matterjs-server's text
  (`… a number of seconds above 0 and at most 172800, got <value>`).
- `GET /schema/declaration` states the declaration's caps: `devices`
  `maxItems` 8192, `key` at most 256 bytes (its description).
- `protocol/schema` (Go): `JSONSchema`, `DeclarationSchema` and
  `Clusters` return the caller's own copy; `GlobalAttributeID` compares
  without regard to case, as the other name lookups.
- The start checks the device node's configuration (`--node-limit`, the
  `--bridge-*` values, the surface flags) and `nodes.json` before the API
  listener, the controller's database or a node's store opens, and
  `--trust` with `--enable-test-net-dcl` and without `--controller`; the
  test DCL's warning names the `--trust` it wins over.
- Shutdown: the camera, the controller and the device nodes stop within
  one 30-second budget (`fabricserver.teardown.budget_exceeded` when it
  runs out; a failed stop is logged), and a second SIGINT or SIGTERM ends
  the process at once.
- `/ws` and `/bridge`: a numeric `message_id` is answered as the same
  number (its literal), as matterjs-server echoes the parsed value;
  before, it came back as a string (`7` → `"7"`). String ids are
  unchanged.
- `/bridge` `pairing_codes` answers `{qr_code, manual_code, window,
  generation}`, and the `commissioning_window` event carries the same four
  keys beside its others: the codes of the window that is open (its kind
  and go-fabric generation), the configured ones while none is. While an
  administrator's enhanced window runs, `qr_code` and `manual_code` are
  `null` (the node holds only that administrator's verifier); the pages'
  fresh window has its own codes (below). Before, the configured codes
  were named, which did not pair then.
- go-fabric `v0.32.0` → `v0.33.0` (nested modules stay at `v0.30.0`).
  Through go-fabric: a controller that saw a node's commissionable record
  finds it under the discriminator of a window the node opens later (its
  scanner follows a changed TXT record, thingfabric/go-fabric#669), so
  pairing on the pages' fresh-window code after a `discover` no longer
  needs a second `discover` (#101); `controller.DefaultPairTimeout` is three
  minutes (the server always passed its own bound, so nothing here relied
  on the old minute).
- go-fabric `v0.33.0` → `v0.34.0`, its nested modules (`ble/bluez`,
  `ble/esphome`, `wifi/wpasupplicant`) `v0.30.0` → `v0.34.0`, go-fabric-ui
  `v0.18.0` → `v0.18.1`. `/bridge` reads generated values by their ids
  through `cluster/spec/specjson` alone (thingfabric/go-fabric#674), so
  the exception for a further import is gone. A declaration's cost grows
  about linearly with its device count (thingfabric/go-fabric#694, #109):
  8192 devices take about 16 s instead of about 8 minutes, 1024 about
  1.2 s instead of 4 s, during which the host's `set` and host calls wait.
- `/bridge`: generated values cross in go-fabric's JSON form
  (`cluster/spec/specjson`, thingfabric/go-fabric#664; #93). A nullable
  command field or struct member that is null is `null` (before:
  `{"Null":true,"Value":0}`), an optional member that is absent is left
  out (before: `null`), a `null` member of a command's `response` is null
  (before: a zero value), and a patch's struct members take `null`. A
  value's members are written in name order, and a patch or `response`
  member that does not fit is refused with the codec's text (e.g.
  `JSON value does not fit its type: value: 300 is not a uint8`).
- `/bridge` `pairing_codes` and the `commissioning_window` event name the
  codes of the pages' fresh window while it runs (go-fabric
  `node.Node.WindowCodes`, thingfabric/go-fabric#665; #94) instead of
  `null`; an administrator's enhanced window stays `null`.
- `/ws` `commission_with_code` and `commission_on_network`:
  `discovery_timeout_s` (or, without it, three minutes — before, five)
  bounds only the search for the device, as matterjs-server passes it; the
  commissioning of a device that was found is no longer cut by it (go-fabric
  `controller.PairOptions.SearchTimeout`, thingfabric/go-fabric#666; #95).
  `controllerapi.Options.PairTimeout` is now that search's default bound.
  The commissioning of the device found is bounded at 15 minutes
  (`controllerapi.CommissionBackstop`, go-fabric
  `PairOptions.CommissionTimeout`), a backstop against a device that
  stretches it — for `commission_with_code`, `commission_on_network` and
  the pages' commissioning alike (`Server.PairOptions`).
  `commission_on_network` commissions through go-fabric's pairing pipeline
  (`Controller.PairDiscovered`) instead of the registry: the attestation
  policy, the diagnostic trace and `pair.failures` as for
  `commission_with_code`; a passcode the setup codes refuse is
  `InvalidArguments` (8, `invalid-payload`, `Invalid passcode: …`),
  refused before the search (go-fabric's `controller.ValidatePasscode`,
  the check `PairDiscovered` applies, thingfabric/go-fabric#679, #107), instead of a failed handshake. go-fabric's other refusals of a pairing (a
  closed controller, a found device without a usable address, BLE without
  a network) stay `NodeCommissionFailed` with reason `other`.
- `--trust` and `--enable-test-net-dcl` build the trust store through
  go-fabric's `controller.Trust` (thingfabric/go-fabric#667; #96); a
  malformed embedded snapshot still refuses the start, in both modes.
- `/bridge` `declare`: every declaration forgets the endpoint numbers the
  node still stores for keys the document does not name — a key of the
  last run it leaves out, a number `remove` kept — and lists them in
  `removed` (go-fabric `Aggregator.Retained`, thingfabric/go-fabric#668;
  #100). Before, only `forget` by key freed them after a restart. A number
  `remove` kept therefore lasts only until the next `declare`, which gives
  it back when it names the key.
- `/ws` and `/bridge`: the requests of one connection hold at most 32 MiB
  of request frames while they are answered; beyond it the server stops
  reading from the connection until one is answered (backpressure, nothing
  is closed; one request always runs). Before, a client could hold 64
  frames of up to 16 MiB each. A request of at most 64
  KiB that finds the 64 slots or the budget taken runs in a lane of its
  own (16 at once), so a bridge host's `result` is answered while its
  `set`s wait for a `declare`, as long as fewer than 16 small requests
  wait past the slots — at the defaults up to 78 pipelined `set`s; past
  that the `result` waits for the declaration (the declaration's duration is go-fabric#694); while the server does not
  read, its keepalive pings do not count, so a waiting connection is not
  closed. New
  `protocol.ConnOptions.RequestBudget`, `protocol.Conn.Serve`, the read
  loop both halves share, and `protocol.SmallFrameLimit` and
  `SmallFrameSlots`.
- `/bridge` `result`: the `response` may be left out only when the
  command's response has no mandatory member (or the command answers with
  a status only); a result without it is read as `{}` and refused where
  `{}` is (before: a zero response reached the controller).
- Go API: `protocol.ConnOptions.Nodes` is an `*atomic.Int64` the caller
  keeps, no longer a callback; `protocol.Request`, `Result` and `Error`
  carry `protocol.MessageID` instead of a string; new
  `controllerapi.ErrServerClosed` and `client.Bridge.Pairing`.

### Fixed

- `network_topology_updated` follows `remove_node` of a node the client
  was shown by `get_network_topology` before the debounced rebuild of its
  commissioning ran (#106, thingfabric/go-fabric#676):
  `get_network_topology` answers through go-fabric's
  `topology.Service.Snapshot`, so the graph a client is handed is the one
  the next rebuild is compared against. Before, the update did not come in
  2 of 5 compatibility runs.

- A registry node's Delete (and a rolled-back Create) records the store's
  removal as a tombstone in `nodes.json` (`removing`) before the files go;
  a removal that failed is finished at the next start
  (`fabricserver.registry.removal_finished`). Before, such a file kept the
  seal key's previous file on every start, and the add-on refused every
  new rotation with no way out. A store file no node and no tombstone
  names is never removed: every start logs it
  (`fabricserver.registry.unnamed_store`) and `previous_kept` names it. A tombstone holds the key and the time it
  was saved: a start removes only files not modified after it, and keeps a
  newer one — a later node's of the same key, as an older `nodes.json`
  restored alone may name — clearing the tombstone and naming the file
  (`fabricserver.registry.tombstone_stale`). A `nodes.json`
  without `removing` loads, and so does a tombstone that is a plain key
  (its files are kept).
- The pages' Create and Delete of a registry node are refused once the
  daemon's stop began; before, one that arrived during the stop started a
  node the stop did not end, or reset one.
- Go API: a `controllerapi.Server.Start` that fails sealing `server.json`
  leaves the server startable, and `Shutdown` returns within its context.
- `check-protection.sh` reads a job key with a trailing comment and fails
  closed on a job line it cannot read.
- The `:latest` image tags (add-on and daemon) move only on the highest
  release tag; rebuilding or patching an older release no longer moves them
  back.
- `docs/operations.md`: a replacement node that finds the BLE service
  taken is logged as `commissioning.ble.start`, not `matter.ble.serve`.
- `GET /schema/declaration` marks a secret attribute `"x-secret": true`
  (DoorLock's `aliroGroupResolvingKey`), as `docs/protocol.md` says and
  `GET /schema` does; before, only struct fields carried the mark there.
- The daemon's stop cancels an erase or a node deletion a page started,
  and the teardown budget bounds the wait for one still running; before,
  the stop waited up to the erase's own 30 s past the budget. An API listener that fails ends the daemon through the
  ordered shutdown (`server_shutdown` to the clients, the halves closed
  before the controller) and the process exits 1 after it; before, it
  exited at once under live connections.
  `docs/operations.md` (Stopping) states the bound: up to about 45 s.
- `/ws` `set_default_fabric_label` and the pages' label change run one at
  a time: two at once could leave `server.json` on one label and the
  fabric and the nodes on the other. Two `remove_node`
  calls for one test node at once send one `node_removed`; the other
  answers `NodeNotExists`.
- `/bridge` `result`: a refused response leaves no members behind for the
  next result of the same event; the response is decoded
  once, outside the half's lock, so a large one no longer stalls the
  half's events and hooks.
- `/bridge`: a member given twice under names that differ only in case
  (`"devices"` and `"Devices"`) is refused as a member given twice;
  before, the last one won. "Differ only in case" is
  `strings.EqualFold`'s rule, the one the decoder matches by (`İ` is no
  case of `I`).
- `docs/protocol.md` states what reaches the controller for a refused
  `write` or `command`: the host's status and cluster status, TIMEOUT for
  a missed deadline, FAILURE otherwise.
- `FABRIC_SERVER_VERSION` and `FABRIC_SERVER_HEALTH_CHECK` are no longer
  read from the environment: `--version` and `--health-check` are actions,
  and such a variable stopped the start or turned the daemon into a probe.
- The README's quickstart installs `@main` until 0.11.0 is released
  (v0.10.0 has no `--token-file`).
- `docs/protocol.md` no longer says a removed withheld `/bridge` key stays
  in the surface report until a restart (go-fabric drops it since
  v0.15.4).
- A second `/bridge` client's refusal no longer names the holder's
  connection id, address or connect time; those are logged server side
  (`fabricserver.bridge.refused`).
- A stored Thread dataset in `server.json` that is not a valid operational
  dataset is logged at start (`fabricserver.thread.invalid`, by id), and a
  commissioning that names it is refused with `InvalidArguments` naming
  the entry, instead of going on silently without the Thread network.

- `server.json` is written through a fresh temporary file that is synced,
  then renamed, and its directory synced; a crash cannot leave a torn
  settings file, and a planted `server.json.tmp` is never followed.

- `/ws` events: a timestamp the device gave as a delta goes out resolved
  (go-fabric's `ResolvedTimestamp`: type 1 for epoch, 0 for system time),
  else at its reception time as type 2 — before, the raw delta went out as
  a POSIX time in 1970, and an event without a timestamp as 0
  (`docs/protocol.md`, Events).
- `/ws` `interaction_timeout_ms` beyond what a Go duration holds (about
  292 years) waits the longest one instead of wrapping to the default wait;
  `discovery_timeout_s` above about 9.2e9 is refused instead of wrapping
  past the 48-hour bound.
- `/ws` `resync_icd` whose switch-off fails (a sleeping node, a client
  that goes away) restores the server's subscription instead of leaving
  the node persisted without one.
- `server.json`: a change whose save fails leaves the credentials and the
  fabric label in memory as the file holds them, and is answered
  `UnknownError` on `/ws` (`set_wifi_credentials` answered
  `InvalidArguments`) and as a server error on the pages, not as an
  invalid credential.
- `GET /schema`'s `x-bitmap-bits` gives a member of several bits its first
  bit (`OperationalStatusBitmap` `Lift` 2, `Tilt` 4), not its field index.
- The seal key file is synced with its directory when it is created, as
  the token file; a power loss right after the first start can no longer
  leave sealed stores without their key.
- A registry node whose delete cannot remove its fabrics (the factory
  reset fails) is no longer reported deleted: the page gets the error, the
  node stays listed with its store, and a delete again finishes it. A
  create whose rollback cannot stop the node keeps its store and its key
  (the next node of the label gets another). Either node, still running,
  is stopped with the daemon.
- The daemon no longer removes its Unix socket's path after the listener
  closed (which unlinks its own file): the live socket of an instance that
  started in between survives.
- `--trust development` refuses a DCL snapshot that does not load, as
  `--trust production` does.
- `get_vendor_names` offline: a failed DCL vendor fetch is retried after
  an hour, not on every call.
- `deploy/systemd/fabric-server.service`: the token file example is
  `/var/lib/fabric-server/api_token` (the state directory), where the
  hardened unit can create and read it.
- Both halves deadlocked for good once a client's connection was in
  backpressure mode (a slow or stalled reader — any `/bridge` client could
  cause it): the outbox cap read the node count through the server's lock,
  which the sender held. `/health`, shutdown and every command hung.
- Shutdown is a barrier in both halves: a connection that arrived while it
  began is no longer served on the closed half, the calls in flight end
  before it returns, a subscription a call opened meanwhile is closed, and
  a fabric label change after it (the pages) is refused instead of
  panicking on the closing controller.
  A commissioning in progress is given up when the shutdown begins (go-fabric
  expires the device's fail-safe, so the device rolls back and can be
  commissioned again; one past CommissioningComplete finishes), as is
  `resync_icd`'s restore (the choice stays stored). Every API half shuts
  down at once within 5 s of its own, so `/bridge` clients still get
  `server_shutdown` and the teardown starts at most 5 s after the signal.
- The add-on sets the Supervisor's stop timeout to 60 s (`timeout: 60`; its
  default 10 s killed the daemon during the teardown), the systemd unit
  `TimeoutStopSec=60`; a container needs `--stop-timeout 60`
  (`docs/operations.md`, Stopping).
- `/ws`: `interview_node` on an imported test node no longer races
  `get_node`, `get_nodes` and `diagnostics`.
- `/ws`, `/bridge`: a response that does not encode is answered with an
  error under the request's `message_id`, so the call resolves.
- `/ws`, `/bridge`: a frame with a stray `}` or `]` after its object is
  refused.
- `/bridge`: re-declaring a device with its members in another order or
  its names in another case is `unchanged`, no longer a replacement that
  reset its state.
- `/bridge`: declarations are decoded and built one at a time; `set` and
  `host` wait for a `declare`, `remove` or `forget` in progress, so they
  act on the device that is served.
- `/bridge`: `result` refuses a status or cluster status outside 0–255
  (the event stays pending); a member given twice in a declaration or a
  patch is refused; a value that does not encode (a NaN) is logged; a
  command right after start answers `NodeNotReady` instead of a runtime
  error.
- `client.DialBridge` with `Options.Node` dials the right path for a URL
  with a query or a trailing slash.
- `/ws` `remove_node` of a node that failed to load forgets it (go-fabric
  `client.Registry.Forget`: its rows and its peer go) instead of answering
  `NodeNotExists`, so such a node no longer stays for good; no
  `node_removed`, as it was never announced. A deliberate difference from
  matterjs-server (`docs/protocol.md`; #75).
- `docs/operations.md`: a controller that saw a node's commissionable
  record before the pages opened a fresh window may not find it under the
  fresh code (go-fabric's discovery keeps the cached record); run
  `discover` before pairing, or pair on the configured codes.
- A refused request's log line (`fabricserver.bridge.error`,
  `fabricserver.ws.error`, and the debug `*.request` lines) cuts the
  command, the message id and the details to 256 bytes.
- `/bridge` refuses at most four second clients at once with the error
  frame and status 4409; a further one gets HTTP 503 before the upgrade,
  logged as `fabricserver.bridge.refused` at most once per 10 seconds.

### Removed

- The add-on no longer builds for armv7 (no Home Assistant armv7 base
  after 2025.11.1), and since #98 no 32-bit release archive or image is
  built at all (`linux/386`, `linux/arm/v7`; see Changed).

- `protocol/schema` (Go): `Cluster.ResponseByName` (no caller).

### Security

- **The add-on's API needs a token (breaking).** The add-on runs the daemon
  with `--token-file /data/api_token`, which the daemon creates on the
  first start (64 hex digits, mode 0600) and reads at every start; `/ws`
  and `/bridge` answer only requests carrying it. Home Assistant's Matter
  integration is reconfigured once with
  `ws://localhost:5580/ws?token=<token>`. The add-on maps its config folder
  (`app_config`) and copies the token there, so an admin reads it as
  `app_configs/<slug>/api_token` (`addon_configs/` before Supervisor
  2026.07) in the File editor or Samba; the value is never logged. The
  integration takes the new URL through **Add integration → Matter → No**,
  which updates the existing entry (`addon/DOCS.md`). New flag `--token-file` (not with `--token`; refused
  when group or others may read it, or empty); `--health-check` reads it
  too.
- `--bridge` on a TCP listener without a token stops the start, loopback
  included (breaking for a stand-alone `--bridge` on `127.0.0.1`: add a
  token, or use a Unix socket).
- A TCP listener without a token answers only a `Host` that is a loopback
  IP literal, `localhost` or a name under `.localhost`, plus the names of
  the new `--listen-allowed-hosts`; every other `Host` is 403 on every
  route, before the WebSocket upgrade. `docs/operations.md` no longer
  claims the WebSocket origin rule alone keeps web pages out.
- A tokenless listener whose bound address is not loopback (`localhost`
  resolved elsewhere) stops the start. The API listener now opens
  first: a second instance on a live socket refuses before it opens the
  controller's database or a node's store.
- Two starts creating the same missing `--token-file` at once: the second
  reads the first one's token instead of failing.
- `--web-admin` without an API token (the pages' token mode, whose token
  is in an open answer) stops the start on every `--web`, loopback
  included, unless the new `--web-admin-unauthenticated` accepts that
  every client reaching the pages is their admin (with an API token the
  pages ask for it instead, see Changed) — on loopback every local
  process (breaking for a stand-alone `--web 127.0.0.1:… --web-admin`
  without a token: add `--web-admin-unauthenticated`, or use
  `--web-admin-source` behind an authenticating proxy; the add-on is not
  affected). The accepted mode
  logs `fabricserver.web.admin_unauthenticated` at start. `--web-admin`
  together with `--web-admin-source` stops the start. The docs say the
  pages are plain HTTP, and behind the API token only in `--web-admin`
  with one.
- The bridge node's passcode is no longer the public test passcode by
  default: without `--bridge-passcode` a random one is drawn on the first
  start (go-fabric `node.NewCommissioningCredentials`) and kept in
  `bridge-credentials.json` under `--storage-path`; a node not yet paired
  gets new pairing codes once. `--bridge-passcode 20202021` logs
  `fabricserver.bridge.public_passcode`. Reopens B27
  (`docs/by_design.md`).
- Without `--listen` and without `$XDG_RUNTIME_DIR` the start stops
  instead of placing the socket in the temporary directory. A live socket
  at the `--listen` path (another instance) stops the start instead of
  being replaced; a stale one is still replaced. A failed `chmod` of the
  socket stops the start.
- The storage directory is made 0700 (an existing one of the daemon's
  user is tightened; another user's that group or others may write stops
  the start). `nodes.json` and `bridge-credentials.json` are written
  through `os.CreateTemp`, synced, renamed and the directory synced.
- `--seal-key-file` inside `--storage-path` stops the start; a key file
  of another user logs `fabricserver.seal.key_foreign_owner`.
- `--trust development` and `--enable-test-net-dcl` log
  `fabricserver.trust.development`, saying `--enable-test-net-dcl` wins
  over `--trust production`.
- `FABRIC_SERVER_BLUETOOTH_PROXY` takes a list, one entry per line (an
  entry keeps its spaces, as one `--bluetooth-proxy` argument did); the
  add-on passes the proxies' keys that way, off the command line.
- The API and the pages' servers close a keep-alive connection idle for
  120 s and read a request within 30 s (`IdleTimeout`, `ReadTimeout`);
  WebSocket connections are not affected.
- `Authorization: bearer <token>` is accepted with the scheme in any case.
- The add-on's pages bind the hassio gateway `172.30.32.1:8099` when the
  host has that address; `addon/Dockerfile`'s `BUILD_FROM` defaults to a
  base pinned by digest.
- A tokenless TCP listener's `Host` check takes brackets only around an
  IPv6 literal, as written: an unbalanced bracket, a bracketed name or
  IPv4 address, or a trailing dot inside the brackets (`[::1`,
  `[localhost]`, `[127.0.0.1]`, `[::1.]`) is refused instead of trimmed
  into a loopback one (`FuzzAllowHosts`, now in `make fuzz-smoke`).
- `/bridge` refuses a declaration or patch nested deeper than 32 levels
  (`InvalidArguments` naming the cap), and its duplicate-member check is
  linear: one deep frame of a few MiB could take the daemon's memory, the
  controller half with it.
- Both halves close a connection that leaves more than 16 MiB of replies
  unread (twice its largest reply when that is larger), logged as
  `fabricserver.ws.terminate` and counted in `ws.closed_overflow`; a
  client that sent requests and read no answer held that memory until the
  5-minute watchdog.
- A `--web-admin-source` that every local process shares — a loopback,
  unspecified or host address (one of the host's own interfaces, as read
  at start) — stops the start unless `--web-admin-unauthenticated` (now
  also for this mode) accepts it, with the start warning
  `fabricserver.web.admin_unauthenticated` (with a source only a proxy
  produces the flag has no effect, logged as
  `fabricserver.web.admin_unauthenticated_unused`): every local process
  would be the pages' admin and read the API token from the status page.
  Such a `--web-proxy-source` stops the start with no override: a page of
  any site rebound to the host would pass the pages' host check. Breaking
  for a stand-alone set-up with its authenticating proxy on the same host
  (`--web-admin-source 127.0.0.1`): move the proxy to another address (a
  container) or add `--web-admin-unauthenticated`, and drop a loopback
  `--web-proxy-source`. The add-on (`172.30.32.2`) is not affected. The
  refusal of `--web-admin` names a proxy on another address.
- `--token` and `FABRIC_SERVER_TOKEN` are trimmed as `--token-file` is;
  white space only stops the start, and so does a token, from the flag or
  the file, shorter than 16 bytes (breaking for a shorter stand-alone
  token: use `--token-file`, which creates 64 hex digits). The add-on's
  token is not affected.
- The default socket's `$XDG_RUNTIME_DIR` must be a directory of the
  daemon's user (not a symlink) that others, or a group other than the
  daemon user's, may not write; otherwise the start stops, as without the
  variable (breaking for an inherited or misset variable such as
  `XDG_RUNTIME_DIR=/tmp`: name the socket with `--listen`).

## [0.10.0] - 2026-11-25

The first release under `github.com/thingfabric` (see *Changed*); 0.10.0
was never tagged before, so this section holds everything since 0.9.3.

**Back up `--storage-path` before upgrading from 0.9.3.** The first start
upgrades the device stores (`bridge.db`, `bridge-<key>.db`, schema v7 →
v12) and the controller's registry in `fabric-server.db` (v1 → v3) one
way; the upgraded files do not run on 0.9.3 (`docs/operations.md`,
Files).

### Added

- `--web-allowed-hosts name[,name…]` (`FABRIC_SERVER_WEB_ALLOWED_HOSTS`):
  the DNS names the pages answer under (go-fabric-ui
  `Options.AllowedHosts`); an entry with a port, scheme, path or wildcard
  stops the start, naming the flag.
- `--controller-keep-onboarding-codes` (#70): the controller keeps the
  pairing code of a device paired in its own (Basic) commissioning mode; the code of a window another controller opened (an Enhanced Commissioning Window), of a pairing by address and of a pairing that replaced the passcode is not kept (go-fabric `controller/controller.go:147-158`), and the controller pages show
  them in the onboarding inventory to an admin by `--web-admin-source`
  (501 in token mode). The database then holds one setup code per device,
  unsealed until the sealing follow-up. Add-on option
  `keep_onboarding_codes`. Without `--web` the start warns
  (`fabricserver.onboarding_codes.unserved`): nothing shows the codes.
- `--web-proxy-source` (`FABRIC_SERVER_WEB_PROXY_SOURCE`): the address of
  a proxy that forwards the browser's `Host` unchanged and authenticates
  the user; its requests pass the pages' host check under any name
  (go-fabric-ui `Options.AllowHost`). The add-on sets it, with
  `--web-admin-source`, to the Ingress proxy.
- The isSecret marks of go-fabric's snapshot in `protocol/schema`
  (`Field.Secret`, `Attribute.Secret`) and `"x-secret": true` in
  `GET /schema` and `GET /schema/declaration`. The generator resolves the
  datatypes of the snapshot's definition sets
  (`WebRtcTransportDefinitions.ICEServerStruct` and the other WebRTC
  transport types), so they and their mark are in the tables and schemas.
- The argument log: `fabricserver.ws.request` carries `args` at debug for
  `device_command` and `write_attribute`, a secret value `"[redacted]"`,
  what the model cannot judge `"[unjudged]"` (a top-level member no
  handler reads included), the `ice-ufrag`/`ice-pwd` lines of an SDP
  masked; `fabricserver.ws.error`
  logs these commands' details `"[redacted]"` when their target holds a
  secret.

- The first device node without a network at first boot (go-fabric ADR 0031):
  `--bridge-bluetooth-adapter <adapter>` gives the `--bridge-*` node a BLE
  peripheral (go-fabric `ble/bluez`, `node.Network.BLE`; `0` is `hci0`), so
  while it has no fabric it is commissioned over Bluetooth LE and its QR
  code names BLE discovery; `--bridge-wifi-interface <ifname>` gives it a
  Wi-Fi driver through wpa_supplicant (go-fabric `wifi/wpasupplicant`,
  `node.Network.WiFi`), so it serves NetworkCommissioning's Wi-Fi feature
  and joins the network a commissioner provisions. Each works alone; both
  need `--bridge`, the node an erase brings back gets the same ones, and the
  nodes the pages create never do. Either flag without `--bridge`,
  `--bridge-bluetooth-adapter` with the public test passcode `20202021`
  (`--bridge-passcode`'s default: anyone in Bluetooth range could
  commission the node; no override), the adapter of `--bluetooth-adapter`
  named again with `--controller` (`0` and `hci0` alike), or a port that
  cannot be opened stops the start, naming the flags. One log line
  per port (`fabricserver.node_ble`, `fabricserver.node_wifi`); the Wi-Fi
  credential is never logged. Standalone daemon only: the add-on has no
  option and no `host_dbus` ([docs/operations.md](docs/operations.md),
  [docs/by_design.md](docs/by_design.md) B24–B27).
- Dependency `thingfabric.dev/go-fabric/wifi/wpasupplicant` (Apache-2.0;
  its D-Bus library godbus is already in through `ble/bluez`).

### Changed

- **The project moved to `github.com/thingfabric/go-fabric-server`** (the
  old URLs redirect). Breaking for anyone who builds, pulls or installs it:
  - the module path is `thingfabric.dev/go-fabric-server`
    (`go install thingfabric.dev/go-fabric-server/cmd/fabric-server@latest`;
    an import of `client` or `protocol` changes its path);
  - the images are `ghcr.io/thingfabric/go-fabric-server` and
    `ghcr.io/thingfabric/go-fabric-server-addon-{arch}` (the old
    namespace gets no new image);
  - the add-on repository to add in Home Assistant is
    `https://github.com/thingfabric/go-fabric-server`;
  - the JSON Schemas' `$id` (`GET /schema`, `GET /schema/declaration`)
    starts with `https://thingfabric.dev/go-fabric-server/`.
- go-fabric-ui under its new module path `thingfabric.dev/go-fabric-ui`
  (from v0.14.0): the pages' problem `type` URIs are
  `https://thingfabric.dev/go-fabric-ui/problems#problem-<code>` — a client
  that compares `type` as a string matches the new base, or better `code`
  (`X-Problem-Code`), which did not change.
- go-fabric 0.22.2 → 0.26.0 under its new module path
  `thingfabric.dev/go-fabric` (with `ble/bluez`, `ble/esphome`,
  `wifi/wpasupplicant`); go-fabric-ui 0.9.1 → 0.14.1. The DCL ledger
  client of `get_vendor_names` is go-fabric's `dcl` package (moved from
  `controller/dcl` in 0.26.0). The first node's
  Bluetooth peripheral is go-fabric's `contract.GATTPeripheral`
  (`node.Network.GATT`).
- `server_info`'s go-fabric version and `GET /schema`'s provenance
  (`x-go-fabric-version`, `x-matter-source-commit`) name go-fabric v0.26.0
  and matter.js `b25ed960`.
- `--web` without `--web-admin` or `--web-admin-source` shows the status
  only: go-fabric-ui 0.13.0 makes most reading routes an admin's. Every
  request passes go-fabric-ui's host check: a DNS name only with
  `--web-allowed-hosts`, or from `--web-admin-source`'s address (the
  Ingress proxy). An admin request carries `X-Fabric-UI: 1`, a body
  `Content-Type: application/json`.
- `/bridge` `host` applies `label` first, then the host statements, then
  `reachable`, and answers go-fabric's refusal: `InvalidArguments` for
  `device.ErrNotBridged`, `UnknownError` for any other (the node's store
  refusing the label), `host: <text>`; a refused label changes nothing.
  `declare` refuses what go-fabric 0.25.0's kit refuses
  (`docs/protocol.md`, `declare`).
- The device nodes state the Aggregator as their device type, so the
  commissionable record names it before a device is declared.
- `--default-fabric-label` is trimmed (blank is no pin) and, with the
  controller, refused at start beyond 32 bytes, naming the flag and the
  byte count; matterjs-server cuts it.
- `--web-admin-source` alone no longer passes go-fabric-ui's host check
  under any name; that is `--web-proxy-source`'s.
- `--bridge-label` beyond 32 bytes stops the start with `--bridge`; a
  registry node's label (64 characters) is served cut to 32 bytes on a
  rune boundary.

- An erase of a device node whose stop does not end within the erase's
  30 s budget now fails as an erase (`node_erase_failed`; erase again to
  retry) instead of starting the replacement node, which could meet the old
  node's Bluetooth service still registered.
- `--bluetooth-adapter`'s help says it takes an adapter name as well as an
  HCI id (it always did).

### Fixed

- `declare` replacing a served device by a withheld one under the same
  key: one step (go-fabric 0.26.0 `Batch.Replace`, #585; 0.25.0 refused
  it); the key keeps its endpoint number for the device served after, and
  a replacement the node refuses leaves the served device served and
  declared, its entry carrying the `error`.
- `declare` when the node refuses a device at the batch's commit (go-fabric
  0.26.0 judges a batch at its end, e.g. a key another endpoint of the node
  serves): that device's entry carries the `error` and the others' results
  stand; before, the whole `declare` answered `UnknownError` and the half
  listed the refused device as declared. The half's devices follow what the
  node serves: a key the node could not forget stays declared (and in the
  listening dump), and the `declare` answers `UnknownError` naming why.
- The fabric label is cut to 32 bytes on a rune boundary, not to 32
  characters, when it is set (#73); a label of 0.9.3 beyond 32 bytes in
  `server.json` is cut at load, logged at Warn (`fabricserver.label.cut`)
  and saved back. A fabric label beyond 32 bytes stored in
  `fabric-server.db` (0.9.3 admitted 32 characters, so a label with
  umlauts or CJK characters may exceed it) is cut to 32 bytes between two
  characters when the controller loads it, with a warning, and saved back
  (go-fabric 0.26.0, #587).
- A camera command after the camera service closed answers `NodeNotReady`
  (#73).
- The first device node's radios (go-fabric 0.26.0): Wi-Fi through
  wpa_supplicant no longer leaves a network with its credential behind when
  `AddNetwork` went unanswered, and the BLE peripheral registers its GATT
  application and advertisement again after its adapter returns (a
  re-plugged controller, a bluetoothd restart).

### Security

- go-fabric 0.26.0's security fixes, which the daemon's device nodes get
  with the update: a CASE session is installed from the handshake step that
  established it; the DiagnosticLogs a controller retrieves carry peer
  addresses and session ids of the accessing fabric's own sessions only;
  a secret-bearing value whose wire form is another type than its model
  is redacted instead of passed through.
- `GET /metrics` publishes the daemon's `fabricserver.*` variables and
  `memstats` only; expvar's `cmdline` published the daemon's arguments,
  `--token` and `--bridge-passcode` among them when given as flags.

## [0.9.3] - 2026-11-12

### Fixed

- go-fabric `v0.22.1` → `v0.22.2`, `ble/esphome` `v0.22.1` → `v0.22.2`
  (`ble/bluez` stays at `v0.22.1`, go-fabric tagged no
  `v0.22.2` of it). What reaches the daemon: a device that leaves BLE the
  moment it is told to join its network (`ConnectNetwork`) no longer fails
  its commissioning through an ESPHome Bluetooth proxy — the proxy's GATT
  error for the pending write (`GATT write on handle … failed (error 0x85)`
  or `0x103`) is the peripheral's disconnect, and the commissioner goes on
  to find the node on its operational network (go-fabric #512). go-fabric's
  root module has no code change in `v0.22.2`. `protocol/schema`'s
  `x-go-fabric-version` moves to `v0.22.2` (`make generate`; nothing else
  in the schema moved).

## [0.9.2] - 2026-11-12

### Changed

- Built with Go 1.27.4: `GO-2026-6859` (`net/http`, fixed in 1.27.4); `go.mod`, the workflows and the Dockerfiles move together.
- go-fabric `v0.21.0` → `v0.22.1`, `ble/bluez` and `ble/esphome`
  `v0.21.0` → `v0.22.1` (first `v0.22.0`): go-fabric's BLE and Wi-Fi
  commissioning on the device side (not wired here). What
  reaches the daemon: `Controller.Pair` without a context deadline bounds
  only the device search by `DefaultPairTimeout`, the commissioner resets
  the fail-safe after the caller's context ended, and the mDNS responder
  joins interfaces that come up after start. `protocol/schema`'s
  `x-go-fabric-version` moves to `v0.22.1` (`make generate`; nothing else
  in the schema moved). The proxy commissioning test moves from the removed
  `fabrictest.UseWiFiCommissioning` to `node.Network.WiFi.Driver` and gives
  the site device its radio with `fabrictest.Topology.BLE`; with the radio
  the node's QR code names BLE (go-fabric `node/credentials.go`), so the
  test's QR attempt now chooses BLE instead of logging `code_without_ble`
  (that reason stays covered by `controllerapi`'s `TestBLEChoice`).
- go-fabric-ui `v0.9.0` → `v0.9.1`: the dependency only (go-fabric `v0.22.1`, Go 1.27.4; contract stays 0.9.0).
- go-fabric `v0.22.1` (patch, issue 507): the controller reconnects to a
  Thread node behind a border router whose SRV set flips to the border
  router's own host — the proven host's last addresses and their attempts
  outlive the foreign SRV (`Timing.ProvenAddressRetention`, default 10
  minutes, not configurable here), and a Busy answer's delay is held per
  peer; new Info log lines `matter.controller.peer.address_retained` and
  `matter.controller.peer.address_retention_expired`.

## [0.9.1] - 2026-11-10

### Changed

- go-fabric `ble/bluez` `v0.12.1` → `v0.21.0` (a bump): the BlueZ connection reports the ATT_MTU exchange from BlueZ's
  `MTU` property (BlueZ 5.62 and later), so a BLE commissioning sizes its
  BTP segments from the exchanged MTU instead of the pre-exchange 23 for
  the whole session; an older BlueZ settles at the minimum (go-fabric
  issue 426).
- go-fabric `ble/esphome` `v0.13.10` → `v0.21.0`: the same tag line; the
  ESPHome proxy needs no exchange report, and the module records why.

## [0.9.0] - 2026-11-10

### Added

- The controller pages' Diagnostics tab (go-fabric-ui 0.9.0 over go-fabric
  0.21.0's controller diagnostics, #60): the sessions per peer with the
  peer's connection state, address, DNS-SD names and ICD Check-Ins, the
  mDNS findings (`no_operational_names` among them) and the bounded trace
  of pairing, session, discovery, reachability, ICD, OTA and camera
  events. The `/ws` wire does not change.
- Controller metrics on `GET /metrics` under `fabricserver.controller.`:
  `sessions.open`, `mrp.retransmits`, `pair.failures`, `case.unresponsive`,
  `reachability.probes`, `icd.checkins_missed`.
- `--controller-diagnostics-capacity`
  (`FABRIC_SERVER_CONTROLLER_DIAGNOSTICS_CAPACITY`): the events the
  controller's diagnostic trace keeps; `0` is go-fabric's default (256), a
  negative value stops the start.

### Changed

- go-fabric `v0.20.0` → `v0.21.0` (no new module; `ble/bluez` and
  `ble/esphome` have no newer tag): the residual reconnect cases of #488 —
  a node's proven operational host is learnt from discovery, a reconnect
  tries the last operational address first while another responder's
  cache flush hid that host, a link-local address leaves every interface
  it was heard on, and `matter.controller.peer.probe` names the probed
  address (`target`).
- go-fabric `v0.21.0` also serves the controller's diagnostics
  (`Controller.SessionDiagnostics`, `DiagnosticEvents`, `DiagnoseMDNS`) and
  its metrics (go-fabric #483), which the Diagnostics tab and
  `GET /metrics` read. `protocol/schema` regenerated (provenance only).
- go-fabric-ui `v0.8.1` → `v0.9.0` (contract 0.9.0): the controller
  family's Diagnostics tab.

## [0.8.1] - 2026-11-10

### Changed

- go-fabric `v0.19.1` → `v0.20.0` (no new module): the fabric-leaving flush
  of an erase sends one report and waits at most 500 ms (0.19.2, #473); the
  controller reconnects to a node through the host its last session proved
  first, a failed attempt moves to the next address at once, and the
  discovery log carries the SRV targets (`targets`,
  `matter.discovery.srv_target_changed`) — a Thread node behind a border
  router that answers its instance with its own host no longer costs each
  reconnect 45 s (0.20.0). `protocol/schema` regenerated (provenance only).
- go-fabric-ui `v0.8.0` → `v0.8.1`: the controller pages' node page shows
  the node's operational host. The `/ws` wire does not change.

### Fixed

- Erasing a device node no longer waits about 14 s for a report the
  controller never answers (go-fabric #473).

## [0.8.0] - 2026-11-09

### Added

- `get_network_topology`: a Thread neighbour that go-fabric's border-router
  registry knows (a passive `_meshcop`/`_trel` browse, on by default) is a
  `border_router` node with `host_name`, `vendor_name`, `model_name` and
  `last_seen`, in matterjs-server's shape, and a Thread node without a
  network name of its own takes the registry's for its extended PAN id
  (#56 a). The controller pages' Network page draws them (go-fabric-ui
  0.8.0).
- `--bridge-mdns-interfaces` (`FABRIC_SERVER_BRIDGE_MDNS_INTERFACES`): the
  host interfaces every device node announces and answers mDNS on,
  comma-separated; empty is every multicast-capable interface — for a
  dual-homed host behind an mDNS reflector (#57). An empty or repeated
  name stops the start.

### Changed

- go-fabric `v0.18.0` → `v0.19.1`, go-fabric-ui `v0.7.1` → `v0.8.0` (no new
  module). `protocol/schema` regenerated (provenance only).
- A camera hint stated as `0` below its field's floor of 1
  (`video.min_frame_rate: 0`, `audio.channel_count: 0`, …) is refused with
  error 8, as matterjs-server refuses it; it was taken as unstated (#56 b).
- The camera's wire names, the ICE candidate conversion and the
  `send_webrtc_provider_command` response come from go-fabric
  (`controller/camera`, `client.ValueOf`); the server's own copies are gone
  (#56 c). Two refusal wordings follow go-fabric's: an empty
  `ice_candidates` is "ice_candidates must be an array of 1 or more
  entries", an unknown candidate key lists the accepted keys as go-fabric
  spells them.
- A registry node's rename in the pages reaches the running node as its
  NodeLabel (go-fabric `Node.SetNodeLabel`): controllers see it without a
  restart.
- `get_thread_border_routers` names what it waits for: go-fabric's
  border-router registry carrying matter.js's whole entry.

### Fixed

- `get_nodes` drops a node when it leaves the server's fabric (its Leave
  event, a device node's erase) at once, with `node_removed`, as
  matterjs-server does; the node could stay listed until a restart, since
  the controller deletes it only after the hook the server refreshed on
  (#54).

## [0.7.0] - 2026-11-08

### Added

- The camera API of schema 14 on `/ws`, on go-fabric's `controller/camera`
  (issue #40): `camera_get_capabilities`, `camera_start_stream`,
  `camera_stop_stream`, `camera_snapshot`, `camera_release_stream`,
  `camera_provide_answer`, `camera_provide_ice_candidates` and
  `send_webrtc_provider_command`, in matterjs-server's shapes. A session
  belongs to the connection that started it: its `webrtc_callback` events
  follow the start's response and reach only that connection, a
  `client_session_key` names it in place of the id, and candidates sent by
  key while the start runs wait for it (at most 64). The events
  `webrtc_callback`, `camera_session_ended` and `camera_stream_evicted`
  reach the connections that issued a camera command. `device_command`
  `EndSession` on a WebRTC provider ends the session's records too.
- The error codes 104 `CameraStreamInUse`, 105 `CameraNotSupported` and 106
  `CameraPrivacyMode`; 102 and 103 are raised now, all five with
  matterjs-server's JSON details.
- `controllerapi.Services{Topology, Camera}`: `Server.Start` takes the
  controller's services in one struct (was `Start(ctx, b, topo)`), and
  `Server.CameraObserver` is the camera service's observer.

### Changed

- The controller serves a Camera Controller endpoint (endpoint 1) and opens
  outgoing Matter TCP to a peer that serves it, falling back to UDP; there
  is no flag, as matterjs-server composes its camera controller always.
- `server_info.capabilities` lists the eight camera commands; they no longer
  answer `InvalidCommand` ("not planned").

## [0.6.2] - 2026-11-08

### Added

- Erase a device node from the pages (#50): the fabrics page's Erase
  (admin, go-fabric-ui's `POST …/maintenance/erase`) removes every fabric,
  erases the node's store and endpoint records and brings the node back in
  place — same key, port, discriminator and passcode, a new UniqueID,
  uncommissioned — for the `--bridge-*` node and each registry node. The
  bridge client receives `server_shutdown` and dials the same path back.
  A failed erase or a new node that fails to start keeps the daemon up and
  shows as the warning `node_erase_failed` or `node_restart_failed` on
  every status page; Erase again retries.

### Changed

- go-fabric-ui `v0.6.1` → `v0.7.1` (contracts 0.7.0 and 0.7.1, on go-fabric
  `v0.18.0` as before; no new module). What the server sees: the node
  pages' erase (`Options.Erase`, `NodeEntry.Erase`, `Status.erase`), the
  re-announce route and the status page's attestation error, boot reason
  and session parameters, all served from `*node.Node` as is; the update
  manager's events now from go-fabric-ui's adapter; `fabricui.NodeSwitch`,
  the source that follows a node replaced by an erase; the commissioning's
  Bluetooth LE statement on the Commission page (go-fabric-ui#49). The
  pages preselect the `default` credential entry (the one an id-less
  `set_wifi_credentials` or `set_thread_dataset` stores):
  `controllerapi.Credential.Default`, mapped to go-fabric-ui's
  `Credential.Default`. `protocol/schema` unchanged.

### Fixed

- `commission_with_code` says why it uses or skips Bluetooth LE (#48):
  `fabricserver.commission.ble` (`network`, `wifi_id`/`thread_id` as named
  or `default`; never an SSID or a dataset) when BLE is handed to
  go-fabric, `fabricserver.commission.ble_skipped` with `reason`
  `network_only`, `code_without_ble` or `no_network` (plus a `hint`) when
  the daemon has a central and BLE was left out — the reason names of
  go-fabric-ui 0.7.1's Commission page. The rule itself is unchanged
  (`by_design.md` B20). `docs/protocol.md` names `--bluetooth-proxy`
  beside `--bluetooth-adapter` for the BLE route.

## [0.6.1] - 2026-11-07

Dependency release: go-fabric `v0.18.0`, go-fabric-ui `v0.6.1`.

### Changed

- go-fabric `v0.17.0` → `v0.18.0` (milestone 10 phases 36–39, the matter.js
  pin lift 862ad75f → db021da0). `protocol/schema` regenerated from the
  `v0.18.0` snapshot: the go-fabric version and the matter.js source commit
  move, no table changes. What this server sees of the breaks: none of the
  removed symbols was used — `controller.OwnNode`, `node/controllernode` and
  `OTAConfig.StartNode`/`Listen`/`Advertiser`/`ProductID` (the controller's
  second node; the OTA provider is the controller itself at
  `controller.OTAProviderEndpoint`, `softwareupdate.Config.ProviderNodeID`
  is RootNodeID), `CommissionOptions.CaseAuthenticatedTags` and
  `Record.CaseAuthenticatedTags` (no CAT field on the wire), and
  `transport/tcp`'s `MaxPayloadSize` (not set here; a session now sends at
  most the MAX_TCP_MESSAGE_SIZE its peer announced). The daemon never
  configured an OTA provider, so the own-node migration has nothing to move
  in `fabric-server.db`; `check_node_update`, `update_node` and
  `initiate_ota_upload` stay stubs. The controller side of cameras
  (`Config.Camera`, `Controller.CameraRequestor`) and groups
  (`Controller.Groups`, `SetGroupKey`, `Config.GroupTransport`) is new in
  go-fabric and not composed: the `camera_*` commands stay "not planned",
  and no protocol field changes meaning.
- go-fabric-ui `v0.6.0` → `v0.6.1`: on go-fabric `v0.18.0`; no removed
  symbol was used there.
- golang.org/x/net `v0.61.0` → `v0.62.0` (indirect, required by go-fabric
  `v0.18.0`).

## [0.6.0] - 2026-11-06

Device nodes created in the pages from a registry, on go-fabric-ui v0.6.0 (`--bridge-node` and `--node-default` removed), and the add-on's list options passed in full, so ESPHome Bluetooth proxies work.

### Added

- Device nodes created in the pages (#42, go-fabric-ui contract 0.6.0):
  the first node stays the configuration of the `--bridge-*` flags; every
  further node is registry state in `nodes.json` under `--storage-path`
  (`{"nodes": [{"key", "label", "listen", "discriminator", "passcode",
  "created_at"}]}`, mode 0600), which an admin creates, renames and deletes
  through the node selector (`POST /api/v1/nodes`, `PUT
  /api/v1/nodes/<key>/label`, `DELETE /api/v1/nodes/<key>`). The daemon
  allocates the key (a slug of the label), the next free UDP port after the
  default node's, a random discriminator no other node holds and a random
  valid passcode, starts the node and serves `/bridge/<key>` at once;
  `server_info` names the node as before. Deleting a node is final: its
  client receives `server_shutdown`, `/bridge/<key>` answers 404, the node
  leaves every fabric (each controller that paired it loses it) and stops,
  and its store `bridge-<key>.db` and its entry are deleted. Every registry
  node starts with the daemon. `--node-limit` (default 8) caps the
  registry. Each node's status page shows its configuration block,
  `source` `configuration` (the `--bridge-*` flags) or `registry`, never the
  passcode.

### Changed

- go-fabric-ui `v0.5.0` → `v0.6.0` (contract 0.6.0: the node registry,
  per-node selection, the configuration block).

### Removed

- `--bridge-node` and `--node-default` (0.5.0), and `Config.BridgeNodes`
  and `Config.NodeDefault`: one source for the node list — the first node
  is configuration, every further node registry state. A daemon started
  with either flag, or with `FABRIC_SERVER_BRIDGE_NODE` or
  `FABRIC_SERVER_NODE_DEFAULT` set, refuses with a message naming the
  pages. Migration: start with `--web` and `--web-admin` (or
  `--web-admin-source`) and create each further node in the pages' node
  selector ("Create node…"); it gets a new port, discriminator and passcode
  and is paired again. The old nodes' stores (`bridge-<key>.db`) are left on
  disk, never adopted, and can be deleted.

### Fixed

- Add-on: the last entry of every list option was dropped, so a single
  `bluetooth_proxies` entry never reached the daemon (`capabilities.ble`
  stayed `false`) and a single `surface_extensions` or `surface_profiles`
  entry was passed as an empty value (#45, broken since 0.4.1). `run.sh`
  read bashio's list output with `while read`, which loses a last line that
  has no newline after it. The add-on now logs how many Bluetooth proxies it
  passes, or that none are configured.

## [0.5.0] - 2026-11-05

The milestone-9 release of the daemon: several device nodes per daemon, the operation and ping ports of go-fabric-ui 0.5.0, `logring`, on go-fabric v0.17.0 and go-fabric-ui v0.5.0.

### Added

- Several device nodes per daemon: each `--bridge-node
  key,listen=ADDR[,discriminator=N][,passcode=N][,vendor-id=N][,product-id=N][,label=TEXT]`
  runs one more Matter node beside the `--bridge-*` one (key `default`),
  with its own port, discriminator, passcode, fabrics, mDNS advertisement
  and store `bridge-<key>.db`; a client feeds it at `/bridge/<key>`
  (`/bridge` is the default node, `--node-default`), `server_info` on
  `/bridge` names the node (`node`), and the Go client dials one with
  `client.Options.Node`. A daemon configured as before runs its one node
  unchanged. The pages list every node in their node selector, the
  default first.
- The pages' Operation page (go-fabric-ui contract 0.5.0): the log level,
  the log ring with its stream (go-fabric's `logring` in front of the
  stderr handler) and the version and uptime. Its level and `/ws`
  `get_loglevel`/`set_loglevel` are one source; `file_loglevel` stays
  `null`.
- The controller pages ping a node (go-fabric-ui's adapter, one Matter
  read); the node pages' selection says why there is
  none: "the server keeps no host item model; selection is the client's".
- `/ws` `ping_node` takes `details: true` (an extension) and answers one
  result per address — `[{ip, port, reachable, round_trip_ms?, error?}]`;
  the Go client's `PingNodeAddresses`.

### Changed

- go-fabric `v0.16.1-0.20261103161943-af164eb2aa1e` →
  `v0.16.1-0.20261104200735-c2dc83da3d2a` (main at `c2dc83da`, `logring`)
  and go-fabric-ui `v0.3.1-0.20261103135546-2d326bdcf180` →
  `v0.3.1-0.20261104202028-11bd64b23b6a` (main at `11bd64b`, contract
  0.5.0): pseudo-versions until both modules tag, the next release lifts
  them to the tags; `protocol/schema` regenerated (`GoFabricVersion`
  only).
- `/health`'s `device_count` sums the devices of every device node.
- `/ws` `ping_node` probes every address of the node's record with
  go-fabric's `client.Node.PingAddress` (go-fabric #398), in parallel and
  up to `attempts` times each, and answers each IP with its own outcome;
  before, one read through the session answered every address alike. A
  node without a session falls back to that session-opening read, whose
  outcome answers every address, as matterjs-server's ICMP ping needs no
  session.
- go-fabric `v0.16.1-0.20261104200735-c2dc83da3d2a` →
  `v0.16.1-0.20261105055107-8feaa508792d` (main at `8feaa508`,
  `Node.PingAddress`); `protocol/schema` regenerated (`GoFabricVersion`
  only).
- go-fabric `v0.16.1-0.20261105055107-8feaa508792d` → `v0.17.0` (the tag
  of milestones 8 and 9; nothing moved since `8feaa508` but the TBRM golden
  and the harness image); `protocol/schema` regenerated (`GoFabricVersion`
  only).
- go-fabric-ui `v0.3.1-0.20261104202028-11bd64b23b6a` → `v0.5.0` (the tag of
  milestone 9: U4 device details, U5 operation; contract 0.5.0).

- The add-on's side panel is titled **Fabric Controller** (was `Fabric`,
  `panel_title` in `addon/config.yaml`), the role the add-on plays for Home
  Assistant's Matter integration; go-ha2fabric's panel is `Fabric Bridge`.
- The add-on image workflow refuses a tag whose version differs from
  `addon/config.yaml` or `internal/version`, as the release workflow does;
  a misplaced tag no longer publishes an add-on image under a version its
  manifest contradicts.
- go-fabric `v0.15.6` → `v0.16.1-0.20261103161943-af164eb2aa1e` (main at
  `af164eb2`, `controller/topology` with `Service.AddSource`) and
  go-fabric-ui `v0.2.9` → `v0.3.1-0.20261103135546-2d326bdcf180` (main at
  `2d326bdc`, its changelog's v0.4.1, contract 0.3.1): pseudo-versions
  until both modules tag, the next release lifts them to the tags. The
  build list follows them: `modernc.org/sqlite` 1.61.0, `modernc.org/libc`
  1.79.0, `go-humanize` 1.1.0, `go-strftime` 1.1.0; `grandcat/zeroconf`
  and `cenkalti/backoff` leave it (go-fabric's own DNS-SD responder).
  `protocol/schema` regenerated (`GoFabricVersion` only).
- The bridge half's `node_info` always carries `commissioning_window`
  (`open`, `own` from go-fabric's `Node.Window`), `false`/`false` before
  the node runs, where it was absent while the node had no window state.
- The topology is go-fabric's `controller/topology`: `get_network_topology`,
  `network_topology_updated` and the controller pages' `/controller/topology`
  answer one service, rebuilt 2 s after the last node change (debounced)
  and every 60 s, its `refresh` reading the diagnostics of the available
  Thread and Wi-Fi nodes four at a time within 30 s, as matterjs-server;
  the server's own build, its per-cache-pass update and its hash gate
  are gone. The imported test nodes join the graph as a
  `topology.Source`; they carry no `ip_addresses` now. The wire shape is
  otherwise unchanged.
- **Breaking for a host of `controllerapi`:** `Server.Start(ctx, backend)`
  is `Start(ctx, backend, topo)`, `topo` the `*topology.Service` built
  over the same controller (`topology.Changes.Install` on its
  configuration before `controller.New`, `topology.New` after); the host
  closes it after `Shutdown`.

## [0.4.9] - 2026-11-01

### Changed

- The add-on's entry in Home Assistant's sidebar is titled "Fabric" (the
  manifest's `panel_title`), as the go-*2mqtt add-ons name theirs; the
  add-on itself keeps its name.

## [0.4.8] - 2026-11-01

Dependency release: go-fabric `v0.15.6`, go-fabric-ui `v0.2.9`.

- go-fabric `v0.15.4` → `v0.15.6`: the camera's signals to a controller's
  requestor (`camera.Provider.Offer`, `Answer`, `IceCandidates`, `End`;
  go-fabric #351) and `camera.ErrPayloadTooLarge` (#356); a port's
  `contract.StatusError` answers its own status instead of FAILURE through
  the kit servers (#356); the colour conversions give the same values on
  arm64 as on amd64 (the add-on's aarch64 image); `bridge.ConnectPeer`; the
  device-side CASE initiator's address resolution logged at Debug; test and
  fuzz fixes. `protocol/schema` regenerated from the `v0.15.6` snapshot;
  nothing composed changes.
- go-fabric-ui `v0.2.8` → `v0.2.9`: the response schemas of the surface
  report are open to unknown fields again, so the web UI's client no longer
  rejects the whole `GET /node/surface` answer when go-fabric adds a field
  (go-fabric-ui #27); oapi-codegen runtime `v1.8.0`.

## [0.4.7] - 2026-10-31

### Added

- The add-on icon and logo (`addon/icon.svg`, `addon/logo.svg`, rendered to
  `icon.png` and `logo.png` with rsvg-convert): the server and the fabric's
  three threads with their node, go-fabric-ui's motif as go-ha2fabric's
  icon uses it. No Connectivity Standards Alliance mark.
- Option labels for the add-on's configuration page in English and German
  (`addon/translations/en.yaml`, `de.yaml`): the page shows "API port" and
  "Bridge node extensions" rather than the raw keys.

### Fixed

- `/ws` and `/bridge` ping every client every 30 seconds, so proxies and
  remote access relays no longer close idle connections; a client that
  answers neither a ping nor sends a message for three pings in a row is
  disconnected, a ping sent while the connection queues does not count
  (matterjs-server #1217, `WebSocketConnection.ts` at `0bd06f22`). The
  closes count in `ws.closed_overflow`.
- `set_default_fabric_label` with the label the server already holds, as
  Home Assistant sends on every connect, no longer pushes the label to
  every node again (matterjs-server #1227).
- A device with a test Certification Declaration, such as a go-ha2fabric
  bridge or a development kit, is commissioned again: the attestation
  policy is now matterjs-server's (`ControllerCommandHandler.ts:305-314`,
  `:2041-2052`), which refuses a test certificate the trust store does not
  accept (with the hint to enable `--enable-test-net-dcl`, the add-on's
  `enable_test_net_dcl`) and any error-level finding, and proceeds on info
  and warning findings. Before, go-fabric's `Reject` policy refused every
  finding, the test Certification Declaration included, so such a device
  failed with "Device attestation produced 1 finding(s) and was rejected by
  policy" even with the test roots trusted. That policy was
  not matterjs-server's.

### Changed

- The matterjs-server pin of the `/ws` contract: `a7922e85` (1.5.5) →
  `0bd06f22` (1.5.6-alpha.0-20261031-362f4cc). The API documentation is
  unchanged between the two; the line citations into
  `ControllerCommandHandler.ts` follow the two insertions of #1227.

## [0.4.6] - 2026-10-30

Dependency release: go-fabric `v0.15.4`, go-fabric-ui `v0.2.8`.

### Changed

- A `/bridge` device whose type or mandated cluster the specification
  level (`--bridge-spec-level`) does not know is withheld instead of
  refusing the whole declaration, as go-fabric's reference daemon does: the
  declaration succeeds, the device serves no endpoint, the node records it
  as withheld (the `surface` report lists it), the daemon logs the warning
  `fabricserver.bridge.withheld` once, and `declare`'s answer gains
  `withheld: [{key, device_type, spec_level}]`, absent when none. The Go
  client's `DeclareResult` gains `Withheld`.
- The Python compatibility job's test dependencies: pytest `8.4.2` →
  `9.0.3` (Dependabot alert 1).
- go-fabric `v0.15.3` → `v0.15.4`: `node.Observers.OnSurfaceChanged` announces
  an endpoint whose served surface an assembly changed; a withheld key's
  record leaves `Node.Surface().Withheld` on `Remove` and `Forget`; two test
  flakes (#306). Nothing composed changes.
- go-fabric-ui `v0.2.7` → `v0.2.8`: `surface_changed` comes from the node's
  observer, so a reassembly the host runs on its own reaches the stream too;
  the status page's warning count text is neutral; the Surface page shows the
  root endpoint.

## [0.4.5] - 2026-10-30

Dependency release: go-fabric `v0.15.3`, go-fabric-ui `v0.2.7`.

### Added

- The bridge node's surface policies (go-fabric's `node.Config.Surface`,
  its ADR 0030): `--bridge-extensions id[,id…]` enables features go-fabric
  implements ahead of matter.js by register ID (Thermostat's
  `MatterScheduleConfiguration` is `BD-chip-Thermostat-Schedules`),
  `--bridge-spec-level` sets the specification level and
  `--bridge-profile name[,name…]` the controller profiles. Each has its
  `FABRIC_SERVER_` variable; an unknown value stops the start with the
  known ones. Every declared device is built under the node's policies.
- The `/bridge` command `surface`: the node's surface report, go-fabric's
  `surface.Report` JSON unchanged (policies, level, profiles, extensions,
  the effective surface, decisions, withheld elements, changes).
- Add-on options `surface_extensions`, `surface_level` and
  `surface_profiles`, passed as the three flags.

### Changed

- A `/bridge` declaration that selects an ahead-of-matter.js feature the
  node does not enable is still `InvalidArguments`, and its details now
  name the register IDs and the `--bridge-extensions` value that enables
  them; a device type the specification level withholds names the level
  and `--bridge-spec-level`.
- go-fabric `v0.15.2` → `v0.15.3`: `surface.Warn`, the verdict of a policy that
  keeps an element and flags it; a controller profile's Reported or Inherited
  row is a `Warn` decision. Nothing composed changes.
- go-fabric-ui `v0.2.6` → `v0.2.7`: the node's surface report gets its own page
  (`GET /node/surface`: effective surface per endpoint, decisions, withheld
  elements, announced changes), a Surface tab in the shell, the stream event
  `surface_changed` and a marker on the Endpoints page for an endpoint whose
  surface changed; the status page counts warnings by the `Warn` verdict.

## [0.4.4] - 2026-10-30

Dependency release: go-fabric `v0.15.2`, go-fabric-ui `v0.2.6`.

### Changed

- go-fabric `v0.15.1` → `v0.15.2`: `surface.Report.Extensions` lists the enabled ahead-of-matter.js register IDs in the node's surface report, for go-fabric-ui's status page (its 0.2.6). Nothing composed changes. `protocol/schema` regenerated: only the go-fabric version stamp moves.
- go-fabric-ui `v0.2.5` → `v0.2.6`: the node status page shows the surface
  policies the node composes under — the specification level with its
  origin, the controller profiles, the enabled extensions — and, when
  non-zero, the counts of withheld elements, profile warnings and
  announced surface changes (`GET /node/status` gains `surface`).

## [0.4.3] - 2026-10-30

Dependency release: go-fabric `v0.15.1`, go-fabric-ui `v0.2.5`.

### Changed

- go-fabric `v0.14.0` → `v0.15.1`. The daemon builds and its tests pass
  without a code change. go-fabric v0.15.0 serves each endpoint's surface
  (device types, clusters, features, the global lists) as a value under
  node-level policies (its ADR 0030): a specification level, opt-ins for
  the features it implements ahead of matter.js, and controller profiles,
  all in `node.Config.Surface`, which this daemon leaves at its zero
  value. Through go-fabric, for the bridge half: when an endpoint comes
  back after a restart with a different surface, the node raises its and
  the root's ConfigurationVersion in one change and bumps the changed
  clusters' data versions, so a paired controller reloads it. **A
  `/bridge` declaration that selects a feature go-fabric implements ahead
  of matter.js** — Thermostat's `MatterScheduleConfiguration` or its
  events feature, TimeSynchronization's time-zone, NTP client, NTP server
  and time-sync-client features — **is now refused** by go-fabric
  (`surface.ErrExtensionNotEnabled`) because the daemon does not yet
  expose the opt-in; every other feature selection is unchanged. The
  opt-in in the daemon's configuration is a follow-up. v0.15.1: a bridged
  endpoint whose device has no name keeps its Descriptor; three race-job
  test flakes fixed in go-fabric.
- go-fabric-ui `v0.2.4` → `v0.2.5`: the selection page hides items whose
  verdict is unmappable until the toggle above the list shows them.
- `protocol/schema` regenerated from go-fabric `v0.15.1`'s snapshot: only
  the go-fabric version stamp moves (`x-go-fabric-version`,
  `GoFabricVersion`); no id, name or type changes.

## [0.4.2] - 2026-10-29

Dependency release: go-fabric `v0.14.0` (its `ble/esphome` at `v0.13.10`),
go-fabric-ui `v0.2.4`.

### Changed

- go-fabric `v0.13.5` → `v0.14.0`. go-fabric v0.13.7 removed
  `controller/thread`; the Thread dataset codec of `set_thread_dataset`,
  `get_all_credentials` and the pages' Thread credentials is now
  `github.com/SukramJ/go-fabric/thread`, every identifier unchanged, and
  the import guard allows `thread` in its place. What a dataset must be
  to be accepted does not change. Through go-fabric, for this daemon:
  the controller rotates its operational key on every start (a new key
  pair and NOC under the same fabric, saved over the stored record);
  `commission_with_code` commissions every matching device it finds in
  parallel and keeps the first to establish PASE, and with a BLE backend
  searches DNS-SD as well; single invokes within one batch window share
  one InvokeRequest when the device accepts several paths; the bridge
  half's node answers TimeSynchronization's SetUTCTime with
  connectedhomeip's statuses instead of accepting every request (the
  clock is still not set). The camera, Thread Border Router, Joint
  Fabric, TLS and AmbientContextSensing servers it adds are not composed
  by this daemon.
- `/bridge`: a declaration of a `VideoDoorbell` device is accepted; it was
  refused as a type go-fabric's device kit does not build. go-fabric
  v0.13.12 builds the composite, and v0.14.0 builds every device type of
  the snapshot, so no declared type is refused for that reason any more.
- go-fabric `ble/esphome` from a pseudo-version of 2026-10-27 to its tag
  `v0.13.10`. `ble/bluez` stays at `v0.12.1`, its latest tag.
- go-fabric-ui `v0.2.1` → `v0.2.4`: the pages take Home Assistant's theme
  from the first frame (v0.2.2), build-tooling updates (v0.2.3), the
  go-fabric `v0.14.0` build and the exported `NodeObservers` (v0.2.4),
  which this daemon does not use.
- `protocol/schema` regenerated from go-fabric `v0.14.0`'s snapshot: only
  the go-fabric version stamp moves (`x-go-fabric-version`,
  `GoFabricVersion`); no id, name or type changes.

## [0.4.1] - 2026-10-27

On go-fabric v0.13.5 and its nested module `ble/esphome`.

### Added

- `--bluetooth-proxy host[:port][,key]`, repeatable: `commission_with_code` and the pages commission BLE devices through ESPHome Bluetooth proxies (go-fabric `ble/esphome`), so the host needs no Bluetooth adapter or D-Bus. Not together with `--bluetooth-adapter` (a start-up error); a proxy that refuses (wrong or missing key, no `bluetooth_proxy: active: true`) or none answering stops the start. A pairing that fails at a proxy (another API client took it, usually Home Assistant) reports the module's error text as it is.
- The add-on's option `bluetooth_proxies` (a list, empty by default), passed as repeated `--bluetooth-proxy`; the add-on still has no `host_dbus`.

### Fixed

- `server_info.bluetooth_enabled` is true when a BLE backend is configured (matterjs-server's `ble.enable`); it was always false, also with `--bluetooth-adapter`.

### Changed

- The BLE central is closed before the controller on shutdown.

## [0.4.0] - 2026-10-27

On go-fabric-ui v0.2.1 (the controller family of v0.2.0, building on 32-bit targets; go-fabric stays v0.13.3).

### Added

- `--web` serves go-fabric-ui's controller pages beside the node pages, over the daemon's controller (`fabricui/gofabric.ControllerOf`): the fabric, the commissioned nodes with their attributes, commands, ACL, bindings, ICD and fabrics, commissioning by code or from a discovery, decommissioning, the fabric label, the Wi-Fi and Thread credentials and software updates. `--controller=false` shows the family as disabled. The admin rule of `--web-admin` and `--web-admin-source` covers the controller's admin routes too; read-only by default.
- The pages and `/ws` share the controller half's state: one credential list (`server.json`; an entry set on either side is listed on the other by name only, a dataset set on the pages must be MeshCoP TLVs, every change broadcasts `server_info`), one fabric label (a change on the pages is stored as `set_default_fabric_label` stores it; refused with 409 under `--default-fabric-label`) and one pairing template (the attestation policy, `--disable-auto-subscription`, the BLE central of `--bluetooth-adapter`).
- `controllerapi.Server` gains the host side of that state: `Credentials`, `SetWiFiCredential`, `SetThreadDataset`, `RemoveCredential`, `WiFiCredential`, `ThreadDataset`, `SetFabricLabel` and `PairOptions`, with `ErrInvalidCredential`, `ErrUnknownCredential` and `ErrLabelPinned`.

### Changed

- The add-on's Ingress shows the controller pages, and the bridge node's pages with **bridge** on.
- With `--web`, go-fabric-ui's node hooks are chained after the controller half's (`gofabric.Hooks.Wrap`) and closed (`Hooks.Close`) before the controller closes.

## [0.3.2] - 2026-10-26

### Added

- `/bridge` `forget` (`{"device": "<key>"}`, answering `{"device": "<key>"}`): removes the device if it is still declared and frees the endpoint number stored under its key (`Aggregator.Forget`), so a later `declare` of the key gets a fresh number. `remove` keeps the number, so a later `declare` of the key gets it back; `declare` is unchanged and still forgets a key the document no longer names. `forget` is idempotent and may name a key the daemon has never seen in this run (one `remove` dropped before a restart); only an empty key is `InvalidArguments`. The client package gains `Bridge.Forget`.

## [0.3.1] - 2026-10-26

On go-fabric v0.13.3, go-fabric-ui v0.1.2 and go-fabric's BlueZ central
`github.com/SukramJ/go-fabric/ble/bluez` v0.12.1.

### Added

- `--bluetooth-adapter` works: the daemon opens go-fabric's BlueZ central on the adapter (`0` is `hci0`) and `commission_with_code` commissions over BLE with a stored Wi-Fi or Thread credential. The start fails when the adapter cannot be opened (no BlueZ, no system-bus rights to `org.bluez`).

### Changed

- `/bridge` `declare`: a key the document no longer names is forgotten (`Batch.Forget`), so its endpoint number is freed at once; go-fabric v0.13.0 removed `Batch.MarkComplete`, which freed it before. `remove` keeps the number stored under the key, so a later `declare` of the key gets it back (until v0.3.0 the next `declare` freed it).
- The node pages (go-fabric-ui v0.1.2) observe the bridge node themselves; the daemon no longer wires `Events.Observers` into the node's config. `GET /node/status` gains `window_kind` and `window_deadline`, `GET /node/endpoints` the clusters' names and revisions.
- `GET /schema/declaration` and `protocol/schema` regenerated from go-fabric v0.13.3's snapshot: the device kit builds Camera, SnapshotCamera, AudioDoorbell, Intercom, Chime, CameraController, ThreadBorderRouter, NetworkInfrastructureManager and JointFabricAdministrator, so `declare` no longer refuses them as types the kit does not build; the camera, WebRTC, push AV, zone, Thread border router and directory, Thread network diagnostics, Joint Fabric and TLS clusters have typed packages and are declarable (AccessControl, OperationalCredentials and GroupKeyManagement stay the only ones that are not).

## [0.3.0] - 2026-10-25

On go-fabric v0.12.1 (the controller facade routes of its bundle CJ).

### Added

- `/ws`: `parse_onboarding_payload`, `batched_device_commands` (one InvokeRequest, refused above the node's MaxPathsPerInvoke), `enable_auto_subscription`/`disable_auto_subscription` (with `--disable-auto-subscription`), `open_commissioning_window` (an enhanced window with its pairing codes), `discover`/`discover_commissionable_nodes` and `commission_on_network` on the controller's own discovery.
- `/ws`: the ICD commands `get_icd_state`, `register_icd`, `resync_icd`, `unregister_icd` (go-fabric's ICD client; a multi-admin refusal is error 100 with matterjs-server's JSON details).
- `/ws`: `get_network_topology` and the `network_topology_updated` event (Thread links from the neighbor tables, Wi-Fi access points, the nodes' addresses as `ip_addresses`).
- `/ws`: `import_test_node` — the nodes of a diagnostics dump as test nodes, answered from memory as matterjs-server answers them.
- `commission_with_code` reports an attestation the policy rejects with reason `attestation-rejected`, and an undecodable code with `Invalid pairing code: …` (error 8, `invalid-payload`); with `--bluetooth-adapter` and a stored credential it commissions over BLE (the flag refuses to start until go-fabric releases its BlueZ central on v0.12).
- `get_all_credentials` names the Thread dataset's `networkName` and `extPanId`.
- `set_default_fabric_label` pushes the label to every connected node (and at start, when the fabric's label differs).
- `get_vendor_names` answers from go-fabric's embedded vendor snapshot when the ledger is offline, the ledger's names over it otherwise.
- `/bridge`: a host's refusal with a status reaches the controller with that status, a missed deadline as TIMEOUT (go-fabric's `contract.StatusError`); a bridged device's Identify takes the host's handlers.
- The node pages: `--web`, `--web-admin`, `--web-admin-source` serve go-fabric-ui v0.1.1's pages of the bridge node.
- `--enable-test-net-dcl` (matterjs-server's flag: the CSA test roots).
- The Home Assistant add-on (`addon/`, `repository.yaml`, the add-on image workflow) and `make version-check`, `make addon-image`.
- The CI job `compat-python`: matter-python-client 1.4.0 (Home Assistant's pin) against the daemon and a commissioned reference bridge. Docs: `docs/home-assistant.md`, `docs/addon.md`, `docs/compat.md`.

### Changed

- Values go through go-fabric's JSON route (`client.EncodeJSON`/`DecodeJSON`); `internal/wire` and its import-guard exception are gone. A command's mandatory field left out now takes matter.js's fallback instead of being refused; a 4-byte float renders as its shortest decimal (`0.1`).
- `set_thread_dataset` refuses a dataset that is not MeshCoP TLVs; the messages of a bad dataset are matterjs-server's.
- `discover` listens 3 seconds (matterjs-server's window), not 5.
- The daemon opens its database with `controller.OpenDB` and the production trust with `controller.ProductionTrust`, and gives every node its own hooks (`controller.Config.HooksFor`): `node_event` is forwarded in production.
- The InvalidCommand details of the commands not answered name the go-fabric work they wait for, or "not planned".

### Removed

- The bridge node's pairing codes from the log (they carry the passcode); `pairing_codes` on `/bridge` and the node pages show them.
- `modernc.org/sqlite` as a direct dependency (go-fabric's opener carries it).

## [0.2.1] - 2026-10-25

The release of 0.2.0: its tag pointed at the commit before the version bump, so the release workflow refused it; this version carries the same code with the constant and the changelog in step.

## [0.2.0] - 2026-10-25

The bridge half, on go-fabric v0.11.0.

### Added

- The bridge half at `/bridge` (`--bridge`): a bridge node whose devices a
  client declares by name (`declare`, one Aggregator batch, validated through
  go-fabric's typed `Patch` structs), changes (`set`, `host`, `remove`) and
  answers (`result`); the events `changed`, the opt-in `write` and `command`
  with correlation and deadline, `result_timeout`, `fabric_added`,
  `fabric_removed`, `commissioning_window`, `subscriptions`,
  `server_shutdown`; one bridge client at a time; its own `server_info`
  with `bridge_schema_version` 1. `GET /schema/declaration` serves the JSON
  Schema of the declaration. Flags `--bridge-listen`, `--bridge-passcode`,
  `--bridge-discriminator`, `--bridge-vendor-id`, `--bridge-product-id`,
  `--bridge-label`, `--bridge-result-timeout`.
- The controller half answers `set_acl_entry`, `set_node_binding` and
  `get_vendor_names` (the production DCL's vendor records).
- The Go client's `DialBridge`; a Python example client
  (`examples/bridge-python/`).
- `docs/by_design.md`: the deliberate differences B1–B13.

### Changed

- The ICD commands' `details` name go-fabric v0.12.0, the OTA commands'
  go-fabric OTA push; `import_test_node` stays planned.

### Fixed

- A derived cluster's inherited commands are requests again
  (RvcOperationalState's and OvenCavityOperationalState's Pause, Stop,
  Start, Resume): `device_command` found no such command.

## [0.1.0] - 2026-10-25

The server core, on go-fabric v0.11.0.

### Added

- The controller half at `/ws`, wire-compatible with matterjs-server's
  WebSocket API at schema 14 (minimum 11): `server_info` on connect,
  `start_listening`, the node, attribute, command, subscription, commissioning,
  credential, fabric and log-level commands, the node, attribute,
  endpoint, subscription and server events. Commands without a go-fabric
  facade route yet answer `InvalidCommand` naming the route; commands
  planned for a later version answer `InvalidCommand` saying so.
- `capabilities` in `server_info`; `GET /health`, `GET /metrics` (expvar) and
  `GET /schema` (the JSON Schema of the node data values, generated from
  go-fabric's snapshot of the matter.js model).
- The protocol package: the envelope, one JSON codec with exact 64-bit
  numbers, matterjs-server's backpressure send path with metrics.
- Authentication: a Unix socket by default, an optional bearer token,
  required on a TCP listener beyond loopback.
- A Go client (`client/`), the daemon `fabric-server`, a distroless image,
  a hardened systemd unit, the release matrix linux/amd64, linux/arm64,
  linux/arm/v7.
