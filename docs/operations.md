# Operations

## Running

```sh
fabric-server --listen 127.0.0.1:5580 --storage-path /var/lib/fabric-server
```

Home Assistant's Matter integration then connects to
`ws://localhost:5580/ws`.

### Verifying a release

From 0.11.0 on, every release archive, `SHA256SUMS`, the container image
and each add-on image carry a build provenance attestation (Sigstore,
signed by the release workflow on a tag whose commit is on `main` and
passed every required check there).
Verify one with the GitHub CLI before installing it:

```sh
gh attestation verify go-fabric-server-0.28.0-linux-amd64.tar.gz --repo thingfabric/go-fabric-server
gh attestation verify oci://ghcr.io/thingfabric/go-fabric-server:0.28.0 --repo thingfabric/go-fabric-server
gh attestation verify oci://ghcr.io/thingfabric/go-fabric-server-addon-amd64:0.28.0 --repo thingfabric/go-fabric-server
```

A pass names the workflow (`release.yml` or `addon-image.yml`) and the
commit it built; `sha256sum -c SHA256SUMS` then checks the other archives
against the attested list. The archives and both images also carry the
licence texts of every linked module (`licenses/`,
`THIRD-PARTY-NOTICES.md`; in the images under `/usr/share/doc/fabric-server/`).

### What a start does

The daemon consists of parts that start on their own, and one that does not
start takes no other down:

| Part | What it is |
| --- | --- |
| `controller` | the controller half, `/ws` |
| `bridge` | the default device node, `/bridge` |
| `bridge/<key>` | a device node of the registry, `/bridge/<key>` |
| `nodes` | the node registry, `nodes.json`: without it the registry's nodes do not run and the pages create none |
| `bridge-files` | what is written once the default node's store opened: the drawn passcode, `nodes.json` sealed, a deletion finished |
| `bluetooth` | the controller's Bluetooth (`--bluetooth-adapter`, `--bluetooth-proxy`) |
| `ota` | the OTA image store; not tried again, the controller runs without updates until the daemon is restarted |
| `web` | the pages |
| `backup` | the backup socket |

A part that did not start is in one of two states:

- **`retrying`**: the reason can pass — a port in use, an interface, an
  address or an adapter the host does not have yet, a Bluetooth proxy that
  does not answer, a full or read-only file system, a locked database. The
  daemon tries again in the background, after a pause that grows from a second
  to a minute, until it works (`fabricserver.part.recovered`).
- **`failed`**: a further try would change nothing — a damaged file, a wrong
  key, a setting the daemon refuses. The reason says what to do, and the part
  starts with the daemon's next start.

Each is logged once per reason, at error level
(`fabricserver.part.retrying`, `fabricserver.part.failed`, with `part`,
`error` and a `hint`), and is in `GET /health` ([HTTP routes](#http-routes)),
on the pages' status page (`part_retrying`, `part_failed`) and in the
server's diagnostic report. The daemon ends with the error when no half that
it was asked to run can start.

What every part needs is waited for before any of them starts: the storage
directory, its lock and the API's listener (`fabricserver.start.waiting`). A
setting that is wrong for the whole daemon, such as an unusable token file,
still stops the start.

### A missing database

A database that is missing, or empty, beside other files of an installation
— after a partial restore, a file system repair, or with a storage that is
not mounted — does not come back by itself: the half starts as a new one,
without the devices and fabrics it held. The daemon says so in the log
(`fabricserver.store.missing`), on the status page (`store_missing`) and in
the server's diagnostic report. Stop it, and restore a backup, before
anything is paired again.

`--require-existing-store` refuses such a start: a half or a device node
whose database is missing or empty is `failed` and creates nothing. It holds
for `fabric-server.db`, `bridge.db` and every registry node's store. Set it
once the installation runs; the first start, the first one with `--bridge`
and a new beginning on purpose need it off.

With the database there and `server.json` gone, the controller keeps its
fabric's label (`fabricserver.label.adopted`); the Wi-Fi and Thread
credentials have to be stored again.

## Flags

Every flag has an environment variable `FABRIC_SERVER_<FLAG>` (upper case,
`-` as `_`), used when the flag is not given — except `--version`,
`--health-check` and `--backup`, which are actions, not configuration: the
environment does not set them (`FABRIC_SERVER_VERSION`,
`FABRIC_SERVER_HEALTH_CHECK` and `FABRIC_SERVER_BACKUP` are ignored), so a
variable left in a unit or a container cannot turn the daemon into a probe
or a backup hook or make it print its version and exit.
A `FABRIC_SERVER_` variable that belongs to no flag, a mistyped one for
example, is named in the log at the start (`fabricserver.env.unknown`, never
its value).

Where a row says that a value stops the start, it does so for the part the flag
belongs to: with another half serving, the daemon runs on and names the part as
`failed` ([What a start does](#what-a-start-does)).

| Flag | Default | Meaning |
| --- | --- | --- |
| `--listen` | `unix:$XDG_RUNTIME_DIR/fabric-server.sock` | the API listener: `host:port` or `unix:/path`; without `--listen` and without `$XDG_RUNTIME_DIR` the start stops (no default in a shared directory such as `/tmp`), and so it does when `$XDG_RUNTIME_DIR` is not a directory of the daemon's user (a symlink is not followed) or others, or a group other than the daemon user's, may write it. A runtime directory the daemon user's own group may write is accepted: that group may connect to the socket (mode 0660) anyway, and it can also remove and replace the socket, so a local client then talks to whatever a member bound there; keep it 0700 (a login session's is). A socket already at the path is dialled first: a live one (another instance) stops the start, a stale one is replaced |
| `--token` | — | the bearer token every HTTP request must carry, white space trimmed, at least 16 bytes (empty, white space only, or a shorter token, stops the start: leave the flag and its variable out for an API without a token); required on a TCP listener beyond loopback, and with `--bridge` on any TCP listener. Prefer `--token-file` or `FABRIC_SERVER_TOKEN`: a flag is on the command line every local user can read |
| `--token-file` | — | read the token from this file instead (white space trimmed); created with a new random token (64 hex digits, mode 0600) when missing, refused when group or others may read it, when it holds white space only, when larger than 64 KiB or when shorter than 16 bytes; one without any content, which a power cut during its creation leaves, is drawn again (`fabricserver.token.blank`); one of another user logs `fabricserver.token.foreign_owner`; not with `--token` |
| `--max-connections` | `0` (32) | the `/ws` clients served at once (`controllerapi.Options.MaxConnections`); one more is answered 503 before the upgrade; negative stops the start |
| `--listen-allowed-hosts` | — | the DNS names a TCP `--listen` without a token answers under, `name[,name…]` (host names only); loopback IP literals, `localhost` and names under `.localhost` always pass, any other `Host` is 403 on every route ([Authentication](#authentication)) |
| `--storage-path` | `$STATE_DIRECTORY`, else `$XDG_STATE_HOME/fabric-server`, else `./data` | the controller's database and the server's settings |
| `--require-existing-store` | `false` | start no half and no device node whose database is missing or empty ([A missing database](#a-missing-database)); add-on option `require_existing_store` |
| `--matter-listen` | `[::]:0` | the controller's UDP address for Matter; the controller also opens outgoing TCP to a peer that serves it (a camera's offers need it) and serves a Camera Controller endpoint (endpoint 1) |
| `--primary-interface` | — | the host interfaces the controller finds devices on, `name[,name…]` (`eth0`); empty is every interface; an empty or repeated name is refused, and with one the host does not have the controller waits for it ([What a start does](#what-a-start-does), [Ports and network](#ports-and-network)); add-on option `primary_interface` |
| `--vendor-id` | `0xFFF1` | our fabric's vendor id, on the first run |
| `--trust` | `production` | attestation roots: `production` (the DCL snapshot go-fabric embeds) or `development` (plus the CSA test roots) |
| `--log-level` | `info` | `critical`, `error`, `warning`, `notice`, `info`, `debug`; `set_loglevel` changes it until the next start |
| `--default-fabric-label` | — | pins the fabric label, trimmed (blank is no pin); `set_default_fabric_label` then has no effect. Beyond 32 bytes the start stops, naming the flag and the byte count (with `--controller`) |
| `--disable-auto-subscription` | `false` | new nodes are paired without the server's subscription; `subscribe`/`unsubscribe` become available. A camera's reports then never arrive: only a reissued session id ends a camera session (`camera_restarted`) |
| `--enable-time-sync` | `false` | give the nodes that have a clock this host's time; only on a host whose clock a reliable service sets ([Time for the nodes](#time-for-the-nodes)); add-on option `enable_time_sync` |
| `--time-zone` | — | with `--enable-time-sync`: the time zone the nodes get too, a name of the IANA database (`Europe/Berlin`); empty sends none, an unknown name stops the start; add-on option `time_zone` |
| `--custom-cluster-poll-interval` | `60` | the seconds between two reads of the energy values an Eve plug does not report: 60 to 86400, `0` for no reads; any other value stops the start ([Values a device does not report](#values-a-device-does-not-report)); add-on option `custom_cluster_poll_interval` |
| `--disable-thread-table-refresh` | `false` | do not read the tables of the Thread nodes once a day ([Values a device does not report](#values-a-device-does-not-report)); add-on option `disable_thread_table_refresh` |
| `--thread-diagnostics` | `false` | ask the Thread border routers around for the diagnostics of their networks: each one DNS-SD announces gets HTTP requests ([Thread diagnostics](#thread-diagnostics)); add-on option `thread_diagnostics` |
| `--thread-rest-probe-port` | `8081` | with `--thread-diagnostics`: the TCP port of the border routers' REST API; a value that is no port stops the start, `0` is the default; add-on option `thread_rest_probe_port` |
| `--regulatory-location` | `indoor-outdoor` | where the devices are used, told to a device with Wi-Fi or Thread at commissioning: `indoor`, `outdoor` or `indoor-outdoor`; another value stops the start ([Regulatory location and country code](#regulatory-location-and-country-code)); add-on option `regulatory_location` |
| `--country-code` | `XX` | the country the devices are used in, told to a device with Wi-Fi or Thread at commissioning: two letters A-Z (`DE`), `XX` for none; another value stops the start; add-on option `country_code` |
| `--controller` | `true` | run the controller half (`/ws`) |
| `--bridge` | `false` | run the bridge half (`/bridge`) and its bridge node |
| `--bridge-listen` | `:5540` | the bridge node's UDP address for Matter |
| `--bridge-passcode` | drawn | the bridge node's setup passcode; unset, a random one is drawn on the first start (go-fabric `node.NewCommissioningCredentials`) and kept in `bridge-credentials.json` under `--storage-path`; the flag overrides it, and the public test passcode `20202021` logs a warning (`fabricserver.bridge.public_passcode`) |
| `--bridge-discriminator` | `3840` | the bridge node's discriminator |
| `--bridge-window-while-unpaired` | `false` | keep every device node's commissioning window open, on its configured passcode, while the node has no fabric; without it a node is commissionable only once a `/bridge` client (`open_pairing_window`) or the pages open a window ([The pages](#the-pages)) |
| `--bridge-vendor-id`, `--bridge-product-id` | `0xFFF1`, `0x8001` | the bridge node's vendor and product (the CSA test vendor) |
| `--bridge-label` | `fabric-server bridge` | the bridge node's NodeLabel, at most 32 bytes: a longer one stops the start with `--bridge` (naming the byte count). A registry node's label holds the pages' 64 characters and the node serves it cut to 32 bytes on a rune boundary |
| `--bridge-mdns-interfaces` | — | the host interfaces every device node (the bridge node and each registry node) announces and answers mDNS on, `name[,name…]`; empty is every multicast-capable interface ([Ports and network](#ports-and-network)); an empty or repeated name stops the start |
| `--bridge-result-timeout` | `5s` | how long a `write` or `command` event waits for the bridge client's `result` |
| `--bridge-extensions` | — | the features go-fabric implements ahead of matter.js that the bridge node serves, by register ID, `id[,id…]`: `BD-Thread-NetComm-ThreadVariant`, `BD-chip-ClosureControl-RulesInServer`, `BD-chip-GeneralCommissioning-TermsAndConditions`, `BD-chip-Thermostat-Events`, `BD-chip-TimeSynchronization-Features`, `BD-chip-Valve-RulesInServer` (go-fabric's `node.AheadRows`; `--help` lists the binary's) ([Surface policies](#surface-policies)); an ID that never existed stops the bridge node's start with the known ones; one an earlier release took and go-fabric has removed since (BD-chip-Thermostat-Schedules, BD-chip-Thermostat-Suggestions) has no effect and is named in the log (`fabricserver.bridge.extension_dropped`) |
| `--bridge-spec-level` | `1.6.1` | the Matter specification level the bridge node composes at: `1.4`, `1.4.1`, `1.4.2`, `1.5.1`, `1.6.0`, `1.6.1`; another value, one of a later Matter version included, stops the start with the list |
| `--bridge-profile` | — | the controller profiles the bridge node composes for, `name[,name…]`: `alexa`, `apple-home`, `google-home`, `home-assistant`, `smartthings` at go-fabric v0.32.0; an unknown name, or two whose levels differ without `--bridge-spec-level`, stops the start |
| `--bridge-bluetooth-adapter` | — | the BLE adapter of the first device node (the `--bridge-*` one): `0` is `hci0`, an adapter name is taken as it is. While that node has no fabric and its pairing window is open it is commissioned over Bluetooth LE; a node without a network at first boot, which nobody can ask to open the window, needs `--bridge-window-while-unpaired`. Needs `--bridge`, a `--bridge-passcode` other than the public test passcode `20202021` (refused: anyone in Bluetooth range could commission the node), and with `--controller` an adapter other than `--bluetooth-adapter`'s; the host runs bluetoothd and lets the daemon use `org.bluez` on the system bus; the start fails when the adapter cannot be opened. Registry nodes never get it. Standalone daemon only, no add-on option ([A node without a network](#a-node-without-a-network-bluetooth-and-wi-fi-on-the-daemons-host)) |
| `--bridge-wifi-interface` | — | the Wi-Fi interface (`wlan0`) the first device node joins the network a commissioner provisions on, through wpa_supplicant; the node then serves NetworkCommissioning with the Wi-Fi feature. Needs `--bridge`; the host runs wpa_supplicant with its D-Bus interface (`fi.w1.wpa_supplicant1` on the system bus) and NetworkManager does not manage the interface; the start fails when the driver cannot be opened. Registry nodes never get it. Standalone daemon only, no add-on option ([A node without a network](#a-node-without-a-network-bluetooth-and-wi-fi-on-the-daemons-host)) |
| `--node-limit` | `8` | the most device nodes the pages may create beside the `--bridge-*` one ([Several device nodes](#several-device-nodes)); `0` creates none |
| `--controller-keep-onboarding-codes` | `false` | keep the pairing code of a device paired in its own (Basic) commissioning mode; the code of a window another controller opened (an Enhanced Commissioning Window), of a pairing by address and of a pairing that replaced the passcode is not kept (go-fabric `controller.Config.KeepOnboardingCodes`, `controller/controller.go:147-158`) and show it in the controller pages' onboarding inventory, to an admin by `--web-admin-source`, or in token mode to a request that carries the API token (501 in token mode without one). The database then holds one setup code per paired device, unsealed unless `--seal-key-file` ([Sealing at rest](#sealing-at-rest)); without `--web` the start warns, nothing shows them; without `--seal-key-file` the start warns (`fabricserver.seal.off`); add-on option `keep_onboarding_codes` |
| `--seal-key-file` | — | seal the secrets of `fabric-server.db` and of every device node's store, and the files `server.json` and `nodes.json`, at rest under the key in this file: 64 hex digits, created with a new random key (mode 0600) when missing; a file readable by group or others stops the start (not checked on Windows, which has no such bits), and so does a file inside `--storage-path` (it would be in the same backup); a file of another user logs `fabricserver.seal.key_foreign_owner`. One-way: the controller's database, a commissioned device node's store and the sealed `server.json` and `nodes.json` do not open again without the same file ([Sealing at rest](#sealing-at-rest)); add-on option `seal_databases` (the add-on passes `/config/seal.key`, its config folder's, through `FABRIC_SERVER_SEAL_KEY_FILE`) |
| `--seal-key-previous-file` | — | rotate the key: at start each store is resealed from the key in this file to `--seal-key-file`'s; needs `--seal-key-file`; a store already under the new key is left as it is ([Sealing at rest](#sealing-at-rest)) |
| `--seal-key-previous-remove` | `false` | remove the `--seal-key-previous-file` file once everything in `--storage-path` is under `--seal-key-file`'s key, before the daemon serves (`fabricserver.seal.previous_removed`): every store file there (`fabric-server.db`, each device node's `*.db`) opened in this start, and every sealed settings file (`server.json`, `nodes.json`, `bridge-credentials.json`) opens under the new key. A reseal that ended with an error (the scrub owed), a store this start did not open (a half that is off, a registry node that did not start) or a settings file still under the old key keeps it (`fabricserver.seal.previous_kept`, with the reasons); a later start with the file and the halves on finishes the rotation. Needs `--seal-key-previous-file`; the add-on sets it when it rotates |
| `--controller-diagnostics-capacity` | `0` (go-fabric's `256`) | the events the controller's diagnostic trace keeps, the oldest dropped first (the controller pages' Diagnostics tab, [The pages](#the-pages)); `0` is go-fabric's `diag.DefaultDiagnosticsCapacity`; a negative value stops the start. No add-on option |
| `--bridge-node`, `--node-default` | — | removed: further device nodes are created in the pages; either flag (or its environment variable) stops the start with that message |
| `--enable-test-net-dcl` | `false` | trust the CSA test roots besides the production DCL (as `--trust development`; matterjs-server's flag); wins over `--trust production`. Either logs `fabricserver.trust.development` at start: the test roots' keys are public, so attestation no longer tells a counterfeit apart. OTA then also asks the test-net ledger and offers its test images; uploaded images are offered without it ([OTA](#ota)) |
| `--disable-ota` | `false` | turn the OTA push off: no update manager, no OTA provider, no `/ota-upload` route; the OTA commands answer "OTA is disabled"; add-on option `disable_ota` |
| `--dcl-offline` | `false` | ask no CSA ledger: OTA offers the stored images only, `get_vendor_names` answers from the embedded snapshot; add-on option `dcl_offline` |
| `--revocation-sets-dir` | — | refuse to commission a device whose certificate a revocation set in this directory lists: every `*.json`, read at every start. A directory or a file that cannot be read stops the start; without the flag nothing checks revocation ([Revocation sets and own PAA certificates](#revocation-sets-and-own-paa-certificates)); the add-on passes its folder `/config/revocation-sets` when it is there |
| `--certificates-dir` | — | trust the PAA certificates in this directory, `*.paa.der` and `*.paa.pem` as test roots, `*.prod.paa.der` and `*.prod.paa.pem` as production roots; read at every start, the files stay ([Revocation sets and own PAA certificates](#revocation-sets-and-own-paa-certificates)); the add-on passes its folder `/config/certificates` when it is there |
| `--ota-upload-max-in-flight` | `5` | the upload ids `initiate_ota_upload` has issued and not yet finished at once; `0` is the default, negative stops the start |
| `--ota-upload-max-size-mb` | `64` | the largest image `POST /ota-upload/<id>` accepts, in MiB; `0` is the default, negative stops the start |
| `--bluetooth-adapter` | — | the BLE adapter `commission_with_code` may commission over, an HCI id or an adapter name (matterjs-server's flag; `0` is `hci0`, `hci1` is taken as it is): go-fabric's BlueZ central over the system bus, which needs rights to `org.bluez` (the `bluetooth` group or a polkit rule); while the adapter cannot be opened, commissioning over Bluetooth is off and it is tried again; the BTP segment size follows the ATT_MTU BlueZ reports (BlueZ 5.62 and later; an older BlueZ settles at the minimum, 23) |
| `--bluetooth-proxy` | — | an ESPHome Bluetooth proxy `commission_with_code` may commission through, `host[:port][,key]` (port 6053; `key` the base64 API encryption key, none for a plaintext API); repeatable; the environment variable gives a list, one entry per line (an entry keeps its spaces), which keeps the keys off the command line; not with `--bluetooth-adapter`. go-fabric's `ble/esphome` central, pure Go, no adapter or D-Bus; the start fails when a proxy refuses (wrong or missing key, no active connections) or none answers ([Bluetooth through ESPHome proxies](#bluetooth-through-esphome-proxies)) |
| `--web` | — | serve go-fabric-ui's pages on this address: the device nodes' with `--bridge`, the controller's with `--controller`, the Operation page always; without `--web-admin` or `--web-admin-source` the status only ([The pages](#the-pages)) |
| `--web-admin` | `false` | the pages may write, show the pairing code and use the controller's admin routes (the page's token mode): with an API token (`--token-file`, `--token`) the pages ask for it and an admin request carries it; without one the start stops unless `--web-admin-unauthenticated` accepts a token mode without a credential; a token with a byte outside visible ASCII stops the start; not with `--web-admin-source` |
| `--web-admin-unauthenticated` | `false` | accept an admin without a credential: `--web-admin` without an API token (with one it has no effect), where every client that reaches the pages, over plain HTTP, is their admin — every local process on a loopback `--web`, every network client beyond it —, or a `--web-admin-source` every local process shares (loopback, unspecified, an address of this host at start) |
| `--web-admin-source` | — | answer only requests from this IP address, as an admin (an Ingress proxy: `172.30.32.2` in a Home Assistant add-on); a loopback, unspecified or host address stops the start unless `--web-admin-unauthenticated` accepts it; not with `--web-admin` |
| `--web-admin-homeassistant` | `false` | with `--web-admin-source`: that proxy is Home Assistant's Ingress and the daemon an add-on, so of its requests only a Home Assistant administrator's is an admin's, by the user's groups Supervisor 2026.10.4 or later states; every other user, and everyone on an older Supervisor, sees the status only ([addon.md](addon.md#network-and-ingress)); without `--web-admin-source` it stops the start |
| `--web-proxy-source` | — | the IP address of a proxy that forwards the browser's `Host` unchanged and authenticates the user (the Ingress proxy, `172.30.32.2`): its requests pass the pages' host check under any name (go-fabric-ui `Options.AllowHost`, which hands the check to such a proxy, `fabricui/options.go:333-343` at v0.17.0). Never an address a browser connects from itself: every name would pass, and a page of another site under a name that resolves to it would get the pages' rights; a loopback, unspecified or host address stops the start, with no override |
| `--issue-url` | `https://github.com/thingfabric/go-fabric-server/issues/new?template=bug_report.yml&title={title}&report={body}` | where the pages' **Open issue** files an issue about a diagnostic report (go-fabric-ui `Options.IssueURL`): an `http` or `https` URL with a host and no credentials, `{title}` and `{body}` its placeholders, filled with the report's public variant; `off` offers only **Copy issue text**. The default opens the bug form with the text in its report field, since the issue guard closes an issue with a free body and the form's report field stands in for the raw log and report uploads; the former default (`…/issues/new?title={title}&body={body}`), which an add-on's stored options keep, is read as the new one. Another scheme, a URL without a host or with credentials stops the start, the value named in its redacted form ([Diagnostic reports](#diagnostic-reports)); add-on option `issue_url` |
| `--web-allowed-hosts` | — | the DNS names the pages answer under, `name[,name…]`, host names only (no scheme, port, path or wildcard; go-fabric-ui refuses one and the start stops naming the flag). Loopback names and IP addresses always pass; any other `Host` is 403 `host_not_allowed` |
| `--health-check` | — | with the value `listen`, probe the `/health` of `--listen` (a Unix socket too; an unspecified address on loopback), else of the URL given, and exit 0 when healthy, instead of running; the token settings give the token |
| `--version` | — | print the version and exit |
| `--backup` | — | `snapshot` or `remove`: a host's pre- or post-backup hook instead of running — asks the daemon running on `--backup-socket` for the stores' snapshots, or to remove them ([Hot backup](#hot-backup)); `snapshot` waits up to 90 s for the socket and exits 1 on any failure, `remove` exits 0 also when the daemon does not answer |
| `--backup-socket` | — | the hot backup's Unix socket: the daemon serves the stores' snapshots on it (its directory created 0700, the socket 0600, a socket a former run left replaced; a running daemon's socket, any other file there and a directory group or others may write are refused: the daemon then runs without a hot backup and logs `fabricserver.backup.listen_failed`), `--backup` asks it; empty serves none ([Hot backup](#hot-backup)) |
| `--snapshot-on-stop` | `false` | copy every store to its snapshot (`<store>.snapshot`) once the controller and the device nodes stopped, for a host that backs up a stopped daemon's directory without the live stores; the next start removes them ([Hot backup](#hot-backup)) |

### Regulatory location and country code

A commissioning tells a device with Wi-Fi or Thread where it is used:
`--regulatory-location` and `--country-code`. Both apply to every
commissioning, from `/ws` and from the pages, and are no argument of a `/ws`
command. A device that is commissioned already keeps what
it was told, and a device on Ethernet alone is told nothing.

Without the flags the server sends indoor and outdoor, and `XX`, which names no
country. matterjs-server sends these two values and has no setting for them
(`packages/ws-controller/src/controller/ControllerCommandHandler.ts:2513-2514`
at `8e5c5ea4`).

- A device that states it is for indoor use only, or for outdoor use only, gets
  that one, whatever the flag says.
- A device that does not take the country code is asked once more with `XX`,
  and the commissioning goes on.

### Time for the nodes

Some devices have a clock and no way to set it: a thermostat with a schedule,
a lock that logs. With `--enable-time-sync` the server gives every node with the
TimeSynchronization cluster this host's time: at commissioning, some minutes
after the server's start, once a day, when a node reconnects (at most once a
day) and when it reports that it has no time. Each of these sends UTC.

A node judges certificates and schedules by what it is given, so the option is
off by default and belongs on a host whose clock a reliable service sets. The
server cannot notice a clock that is ahead. While the clock reads a time before
the server was built, it sends nothing.

`--time-zone` adds the time zone and its daylight saving changes for the nodes
that take one; after a change of the clocks they get the next ones. It replaces
the zone a node has, also one another controller gave it, so the server sends
none unless the flag names one. The host's own zone is not used: that of a
container is often UTC. `--time-zone` alone has no effect, which the start logs
(`fabricserver.time.zone_unused`).

matterjs-server has `--enable-time-sync` too, off by default
(`packages/matter-server/src/cli.ts:340-349` at `8e5c5ea4`); it sends the
host's zone always and has no option for it
([by_design.md](by_design.md), B38). A new node gets the time there when it
connects (`packages/ws-controller/src/controller/TimeSyncManager.ts:9-13`).

### Values a device does not report

The server subscribes to its nodes and learns of a change by their reports.
Two kinds of values do not come that way, so it reads them on a schedule. What
it reads reaches a client as any other change, with `attribute_updated`.

- **Eve plugs.** An Eve plug with older firmware keeps its consumption in Eve's
  own cluster (`0x130AFC01`) and does not report it. The server reads power,
  energy, voltage and current every `--custom-cluster-poll-interval` seconds,
  the first time 30 to 60 s after the first such plug connected. It leaves a plug alone
  whose firmware has the standard ElectricalPowerMeasurement cluster, and every
  node of another vendor. This is matterjs-server's rule and its option
  (`packages/ws-controller/src/controller/CustomClusterPoller.ts:76-128`,
  `packages/matter-server/src/cli.ts:375-383` at `8e5c5ea4`); it has no value
  that turns the reads off, which `0` does here.
- **Thread tables.** The neighbour and route tables of a Thread node change
  without a report. The server reads them and the network interfaces once a
  day, the first time some minutes after the start, so that
  `get_network_topology` shows the mesh of today. `--disable-thread-table-refresh`
  turns it off. matterjs-server does the same
  (`packages/ws-controller/src/controller/ThreadDetailsPoller.ts:30-42` at
  `8e5c5ea4`) and turns it off together with its Thread diagnostics.

With `--disable-auto-subscription` only the nodes `enable_auto_subscription`
switched on are read ([by_design.md](by_design.md), B40). A battery device that sleeps for long is read when it wakes.

### Thread diagnostics

`get_thread_border_routers` lists the Thread border routers DNS-SD announces.
The server only listens for that, and does so without any option. The
diagnostics of a Thread network, its nodes with their links and counters, have
to be asked for, and the ones to ask are border routers that may belong to
somebody else. So `get_thread_diagnostics` has none until `--thread-diagnostics`
turns the requests on.

With it, every border router that is announced is asked whether it has the REST
API of OpenThread Border Router on `--thread-rest-probe-port`: up to three GET
requests to each of at most four addresses. One that has it is asked for its
network's nodes when a client wants them; a complete answer serves every client
for an hour, unless one forces a new collection. On a border router with the
newer form of that API a collection first deletes the results it kept of the last
one. Requests go only to addresses on this host's networks and through no proxy;
`--primary-interface` does not hold them.

Neither the announcement nor the API is authenticated. Any host on the network
can announce itself as a border router, of any Thread network, and name an
address on this host's networks, its own or another's; the server then sends its
requests there. Such a host can answer with false data for that network, which
the clients get as the network's diagnostics. The server itself uses them for
nothing else. What goes out is bounded: only the paths of the REST API, on the
one port, to at most four addresses per border router, with no redirect
followed, four border routers asked at a time and answers limited in size and
time. Every client of `/ws` can start a collection and force another; those of
one network run one after the other, and callers share them.

A border router without the REST API gives no diagnostics; when a network has no
other, the answer says `no_source`. matterjs-server can also ask with
the credentials of a stored Thread dataset (MeshCoP); this server does not, and
there the option is on unless `--disable-thread-diagnostics` turns it off
([by_design.md](by_design.md), B39).

### The controller's vendor id on paired devices

Commissioning writes the fabric's vendor id to the device, and every other
controller of that device can read it. By default it is `0xFFF1`, a CSA test
vendor id, so other ecosystems see this server as a test controller: Apple
Home has been seen to list it as another paired controller named
"Matter Test". This is expected. The fabric label is a separate value, which
Home Assistant sets to its location name. That the name comes from the vendor
id is inferred from these values; Apple Home's naming is not documented here
and has not been verified.

A different name needs a vendor id of your own, assigned by the CSA. The other
test ids, `0xFFF2` to `0xFFF4`, are test vendors as well, and another vendor's
id must not be used. `--vendor-id` only applies when the fabric is first
created: an existing fabric keeps its id, and devices already paired keep the
id they were given, so changing it means a new fabric and pairing again.

## The bridge node

With `--bridge` the daemon runs a Matter bridge node besides (or, with
`--controller=false`, instead of) the controller: an Aggregator whose
bridged devices the `/bridge` client declares (`docs/protocol.md`, the
bridge half). To pair it, the client opens a pairing window
(`open_pairing_window`) and gets the codes, or an admin does on the pages; the
codes are never logged. Its configured passcode is drawn at
random on the first start and kept in `bridge-credentials.json`
(`--bridge-passcode` overrides it); a daemon that ran on the former
default `20202021` gets new codes once. The node carries the CSA test
vendor and go-fabric's test attestation chain, so a controller may warn
that it is uncertified.
The declared devices are not stored by the server: the client declares
them after every connect, and each keeps its endpoint number under its key.
On a host with more than one network, `--bridge-mdns-interfaces` names the
interfaces the device nodes advertise on ([Ports and network](#ports-and-network)).

### A device node's start

The declared devices are not stored, so after a restart a device node has
them only once its client declared them again. A controller's subscription
is re-established by the node's start, and its first report names the
devices the node serves at that moment (go-fabric
`docs/guides/embed-in-a-daemon.md:170-180` at v0.38.2): a node that started
before its client declared would tell every controller that it bridges no
device, which a controller such as Apple Home may take as every device
removed (go-fabric#754, #132). So a device node waits for its client:

- **Without a fabric** it starts with the daemon, as nothing of it is held
  by a controller. One that fails to start is listed not enabled, with the
  reason ([What a start does](#what-a-start-does)).
- **With a fabric** it is **pending** from the daemon's start on: its
  `/bridge` path serves the client, the pages show the node pending with
  the reason (its node routes answer `503 node_pending`), and
  `fabricserver.node.pending` is logged. It starts when the client's first
  `declare` is applied; that `declare` answers once the node runs, with
  the endpoint numbers. A client that does not declare within **2
  minutes** does not hold the node back: it starts without the devices
  (`fabricserver.node.start_undeclared`), and the controllers then see the
  Aggregator without them until the client declares, as before.
- A start that fails keeps the daemon and the other nodes running: the
  pages carry the warning `node_start_failed` with the reason. The node is
  started again in the background when the reason can pass, a port in use
  for example; otherwise correct what the message names and restart the
  daemon. Its fabrics stay in its store.
- A start of which a step failed closed, for example one fabric whose
  identity did not load, leaves the node running with the rest: it is not
  stopped, and the pages carry the warning `node_start_incomplete`
  (`fabricserver.node.start_incomplete`).
- A pending node is not erased or deleted (the pages answer that it has not
  started yet); `/health` stays `200` while a node is pending, because the
  daemon serves.

### Several device nodes

The first node is configuration: the `--bridge-*` flags configure the
node under the key `default` (store `bridge.db`, `/bridge`), and a daemon
configured as before runs that one node unchanged. Every further node is
registry state: an admin creates it in the pages (`--web` with
`--web-admin` or `--web-admin-source`, the node selector's "Create node…",
go-fabric-ui contract 0.6.0) by naming it, and renames or deletes it there.
No restart, and no port, discriminator or passcode by hand: the daemon
allocates them —

- the **key** from the label (lower-case letters and digits, every other
  run one `-`, at most 24 characters; `Küche Süd` is `kueche-sued`), with a
  suffix `-2`, `-3`, … when the default node, a page name, another
  registry node or a store file left on disk holds it;
- the **port**: the next UDP port after the default node's (`--bridge-listen`,
  5540) that no registry node holds and the host can bind, on the default
  node's host; a default node on port 0 gives every registry node an
  ephemeral port too;
- the **discriminator**: random 12 bits, no other node's (a commissioner
  tells the nodes apart by it); the **passcode**: random, of the valid set
  (go-fabric's `node.NewCommissioningCredentials`).

Every node is a Matter node of its own: its port, its discriminator, its
passcode, its fabrics, its mDNS advertisement, its store `bridge-<key>.db`
and its SerialNumber `FSB-<key>`; vendor and product are the `--bridge-*`
node's. The surface policies (`--bridge-extensions`, `--bridge-spec-level`,
`--bridge-profile`) are the same for all. A client feeds a node at
`/bridge/<key>` from the moment it is created (`/bridge` is the default
node); which bridged device goes to which node is the client's decision,
and `server_info` names the node it feeds (`node`). Every registry node
starts with the daemon; one that fails to start is logged
(`fabricserver.part.failed` or `.retrying`, `part=bridge/<key>`) and listed
as not enabled, so the pages can still delete it. One that holds the default
node's port or discriminator fails alone. `--node-limit` (8) caps the registry; above it
the pages answer `node_limit`.

The key is the node's identity (`docs/by_design.md` B23): a rename changes
the label only, which the pages show at once and the running node takes as
its NodeLabel (go-fabric `Node.SetNodeLabel`: persisted and reported to the
controllers' subscriptions, so a controller sees it without a restart). A
label beyond NodeLabel's 32 bytes is cut for the node on a rune boundary; one
the node cannot store stays the registry's label and is logged (`fabricserver.registry.rename_label`). **Deleting a node is final**: its client
receives `server_shutdown`, `/bridge/<key>` answers 404, the node removes
every fabric it holds (go-fabric's `node.FactoryReset`: each controller
that paired it loses it) and stops, and its store files and its entry are
deleted (the database, its journal files, its instance lock and pid file
and its backup snapshot). The entry's removal and a tombstone for the store (`removing` in
`nodes.json`: the key and the time it was saved, the node stopped) are
saved together before the files go, and the tombstone is cleared once
they are gone; a removal that failed is finished by the next start,
before the registry nodes start (`fabricserver.registry.removal_finished`;
`removal_failed` while it cannot be). The deletion itself is recorded in
`nodes.json` (`deleting`) before the first fabric is removed: one the daemon
did not survive is finished by the next start, which does not start the node
again (`fabricserver.registry.deletion_finished`). A controller that was not
told by then still shows the node; remove it there. The start removes a tombstone's
files only if none was modified after the tombstone's time: a newer file
is a later node's of the same key (an older `nodes.json` copy restored
alone after the key was used again) and is kept, as are the files of a
tombstone without a time (written before tombstones had one); the
tombstone is cleared and `fabricserver.registry.tombstone_stale` names
the file. The daemon
removes no other store file: a `bridge-<key>.db` that no node and no
tombstone in `nodes.json` names — a `nodes.json` lost or replaced by an
older copy, a file copied in by hand, a stale tombstone's file — is kept
and logged at every start (`fabricserver.registry.unnamed_store`, naming the
file), and it keeps a rotation's previous key
(`fabricserver.seal.previous_kept` names it). It may be a node's store
with its fabrics: restore the `nodes.json` that names it, or, once it is
known to be no node's, remove it by hand.

#### Erasing a node

The fabrics page of every device node — the `--bridge-*` one and each
registry node, the add-on's one node included — offers **Erase** to an
admin, behind two confirmations (`POST /api/v1/node/maintenance/erase`,
`/api/v1/nodes/<key>/maintenance/erase`, body `{"confirm":"erase-node"}`).
It returns the node to its factory state and brings it back in place:

- every fabric is removed (go-fabric's `node.FactoryReset`: every
  controller that paired the node loses it), the node stops, and its store
  and endpoint records are erased. A controller learns of the erase through
  the Leave event when its subscription to the node is live; else it learns
  when it next finds the node unreachable. This server's own controller
  (`/ws`) drops the node from `get_nodes` with `node_removed` when the Leave
  reaches it;
- a new node starts on the erased store under the same key, port,
  discriminator and passcode, uncommissioned and with a new UniqueID; the
  pages follow it (they poll the status until it answers again);
- the bridge client receives `server_shutdown`, dials the same path back
  and declares again — the endpoint numbers are assigned anew;
- the node's expvar counters continue the old node's (one prefix per key).

The log says `fabricserver.node.erased` with `node=<key>`. Either failure
keeps the daemon up, and every status page carries a warning naming the
key until an erase succeeds: when the erase itself fails, or the old
node's stop outlasts the erase's 30 s budget
(`fabricserver.node.erase_failed`, warning `node_erase_failed`), nothing is
restarted; when the new node does not start
(`fabricserver.node.restart_failed`, warning `node_restart_failed`) the
pages read the stopped node. **Erase** again retries both, and after a
failed restart a restart of the daemon also brings the node back (its
store is erased). An erase that removed every fabric and erased the store, but
could not have the node's Wi-Fi left or the erased bytes overwritten, counts
as an erase: the node comes back, with the warning `node_erase_incomplete`
naming what is left. Deleting a node takes it the same way
(`fabricserver.registry.reset_incomplete`).

The registry is `nodes.json` under `--storage-path` ([Files](#files)).
The Home Assistant add-on runs the one `--bridge-*` node only.

In 0.5.0 further nodes came from `--bridge-node`; that flag and
`--node-default` are removed, and a daemon started with either refuses with
a message naming the pages. Create the nodes in the pages instead; the
store files of the old nodes (`bridge-<key>.db`) are left as they are, never
adopted by a new node, and can be deleted.

### Surface policies

go-fabric serves each endpoint's surface — device types, clusters,
features — as a value composed under node-level policies (its
[ADR 0030](https://github.com/thingfabric/go-fabric/blob/v0.15.2/docs/adr/0030-the-served-surface-is-a-value-under-policies.md)),
the bridge node's `node.Config.Surface`. Three flags set them:

- `--bridge-extensions` enables features go-fabric implements ahead of
  matter.js, by their row in go-fabric's
  [Ahead-of-matter.js register](https://github.com/thingfabric/go-fabric/blob/v0.15.2/notes/parity/by_design.md).
  A declaration that selects such a feature while its row is not enabled
  — Thermostat's events feature (`BD-chip-Thermostat-Events`) — is refused
  whole with `InvalidArguments`; the details name the device, the register
  IDs and the flag value that enables them besides the enabled ones:

  ```text
  declare: devices[0] (t): Thermostat: surface: composition refused (surface: ahead-of-matter.js extension not enabled: BD-chip-Thermostat-Events): …; the node does not enable BD-chip-Thermostat-Events: enable them with --bridge-extensions BD-chip-Thermostat-Events (go-fabric notes/parity/by_design.md, Ahead-of-matter.js register)
  ```

  Thermostat's `MatterScheduleConfiguration` needs no row since go-fabric
  v0.29.0 (matter.js released it): its former ID
  `BD-chip-Thermostat-Schedules` was retired and, since go-fabric v0.36.0
  removed it, is an unknown ID that stops the start.

- `--bridge-spec-level` composes at an earlier specification level: the
  optional surface the level does not know is removed, what Matter 1.6
  mandates is kept, and a device whose type or mandated cluster the level
  does not know is withheld: the declaration succeeds, the device serves
  no endpoint, `declare`'s answer names it in `withheld` with the level,
  the log has one `fabricserver.bridge.withheld` warning for it, and the
  `surface` report lists its withheld elements. The node runs on with
  the devices the level knows.
- `--bridge-profile` selects controller profiles: each removes what a
  Reproduced row of go-fabric's profile register names (a mandatory
  element is kept) and records a warning for every other row
  (`surface.Policies.Profiles`); a profile's level applies when
  `--bridge-spec-level` is not given.

The policies are the operator's: they hold for the whole node, and a
`/bridge` client cannot ask for an extension per declaration (go-fabric's
Aggregator refuses a device composed under other policies,
`node.ErrPolicyMismatch`). The `/bridge` command `surface` answers the
node's surface report — the policies, the effective surface, every
decision, the withheld elements — and the node pages show the policies
on the status page. Changing a policy changes what the node serves: a
paired controller is told through the endpoint's ConfigurationVersion at
the next start.

## Files

Under `--storage-path`: a new directory is created with mode 0700, an
existing one of the daemon's user is tightened to 0700 at start
(`fabricserver.storage.tightened`); one of another user is refused when
group or others may write it, else kept with a warning
(`fabricserver.storage.foreign_owner`). One daemon at a time uses the
directory: it holds a lock on `storage.lock` from its start to its end, and a
second one, whichever halves it runs, stops before it touches a file there.

`server.json`, `nodes.json` and `bridge-credentials.json` are written through a
new temporary file (`<name>.tmp-…`), synced, renamed into place and the
directory synced; one a crash left is removed at the next start
(`fabricserver.storage.leftover_removed`; `leftover_kept` where it cannot be,
which does not stop the start). One of the three that group or
others may read, a restored copy for example, is tightened to 0600 at start
(`fabricserver.storage.tightened`).

| File | Content |
| --- | --- |
| `storage.lock` | the directory's instance lock, an empty file (`flock`; not on Windows, where the stores' own locks refuse a second daemon); it stays after a stop |
| `fabric-server.db` (+ `-wal`, `-shm`) | the controller's SQLite database: our fabric and its CA, the paired nodes and their attribute images, the groups of `set_group` with their keys (go-fabric's stores) |
| `server.json` (mode 0600) | the server's settings: the fabric label, the stored Wi-Fi credentials and Thread datasets; sealed whole with `--seal-key-file` ([Sealing at rest](#sealing-at-rest)) |
| `bridge.db` | with `--bridge`: the bridge node's SQLite store — its fabrics, ACLs, the endpoint numbers of the declared keys and the users, codes and schedules of the declared locks; an erase in the pages empties it and keeps the file |
| `nodes.json` (mode 0600) | with `--bridge`: the node registry, `{"nodes": [{"key", "label", "listen", "discriminator", "passcode", "created_at", "deleting"}], "removing": [{"key", "at"}, …]}` — the nodes created in the pages, in their order, and the tombstones of the stores being removed, with the time each was saved (left out when none; a file without it, or with a plain key as a tombstone, loads); it holds their passcodes; sealed whole with `--seal-key-file` ([Sealing at rest](#sealing-at-rest)) |
| `bridge-<key>.db` | per registry node: that node's store, the same content |
| `<store>.lock`, `<store>.pid` | beside every store (`fabric-server.db`, `bridge.db`, `bridge-<key>.db`): go-fabric's instance lock (`flock`) and the pid of its holder; a second process on the same store fails at start (go-fabric v0.40.0). They stay after a stop; deleting a node removes them with its store |
| `bridge-credentials.json` (mode 0600) | with `--bridge` and no `--bridge-passcode`: `{"passcode"}`, the default node's drawn passcode; sealed whole with `--seal-key-file` ([Sealing at rest](#sealing-at-rest)) |
| `ota/` (mode 0700) | without `--disable-ota`: the OTA image store, files of mode 0600 — `<vid hex>.<pid hex>.<mode>.<version>` per image (`prod`, `test` or `local`) with its `.meta` and `.origin` records; `ota/uploads/` stages the uploads. Not sealed: firmware images are no secrets ([OTA](#ota)) |

Back up the whole directory with the daemon stopped, or while it runs
through its hot backup ([Hot backup](#hot-backup)). Losing
`fabric-server.db` loses the fabric: every node must be commissioned again.
With `--seal-key-file`, the key file is backed up separately, not with the
directory ([Sealing at rest](#sealing-at-rest)).

### Hot backup

With `--backup-socket` the daemon writes a consistent copy of every store
while it runs, go-fabric's recipe (`docs/guides/persistence.md`, "Hot
backup of a running node", at v0.38.0), in the shape go-ha2fabric's hot
backup has:

1. **Before the copy**, `fabric-server --backup snapshot --backup-socket
   <path>` asks the daemon for the snapshots: `<store>.snapshot` beside
   each store (`fabric-server.db.snapshot`, `bridge.db.snapshot`,
   `bridge-<key>.db.snapshot`). The running controller's database is copied
   with go-fabric's `Controller.SnapshotStore`, a running device node's with
   `Node.SnapshotStore` (one read transaction: rows still in the
   write-ahead log are in the copy, writers wait under the busy timeout);
   a store no running node holds (a node an erase stopped, a store no node
   names) is copied as the closed file it is, and refused when a journal or
   a write-ahead log lies beside it. One store after the other, one backup
   at a time, no node created or deleted meanwhile; all or nothing: a
   failure removes the snapshots written and the hook exits 1. A snapshot
   of a sealed store stays sealed.
2. **The copy leaves the live stores out**: `*.db`, `*.db-journal`,
   `*.db-wal`, `*.db-shm`, and the snapshots' temporary files
   (`*.snapshot.tmp-*`). The snapshots' names match none of these.
3. **After the copy**, `fabric-server --backup remove --backup-socket
   <path>` removes them; it exits 0 also when the daemon does not answer
   (the next start removes what is left).
4. **At start**, before any store opens, a snapshot whose store is missing
   — the state a restore of such a backup leaves — becomes the store (a
   `-wal`, `-shm` or `-journal` of the missing store is removed first,
   `fabricserver.backup.orphan_removed`, so no log of another file is
   played into it), logged as `fabricserver.backup.adopted`. A snapshot beside its live
   store is removed (`fabricserver.backup.snapshot_dropped`), as are the
   temporary files of a snapshot that did not finish.

A snapshot is a copy of the keys outside the erase: an erase of a device
node in the pages and a node's deletion remove its snapshot with its
store; the controller has no erase of its own here. Deleting only the live
store files by hand while a snapshot lies beside them brings the old
fabric back at the next start, which adopts the snapshot as after a
restore. `--snapshot-on-stop` writes the snapshots at every stop, for a
host whose backup of a stopped daemon still leaves the live stores out
(the Home Assistant add-on's); the next start removes them.

**The stores upgrade one way.** The first start on go-fabric v0.25.0 or
later (this server from 0.10.0, upgrading from 0.9.3) upgrades the device
stores (`bridge.db`, `bridge-<key>.db`) from schema v7 to v12 (go-fabric
`CHANGELOG.md:513`, `:635`, `:647`, `:693`, `:142` at v0.25.0) and the
controller's registry in `fabric-server.db` from v1 to v3 (`:483`). Back up `bridge*.db` and
`fabric-server.db` before the upgrade: there is no way back to 0.9.3 with
the upgraded files (this server has no downgrade). The same holds for
0.14.0 (go-fabric v0.37.0): its first start moves the controller's
registry in `fabric-server.db` from schema v3 to v4 (go-fabric
`controller/client/sqlstore`, `matter_client_entries`), which 0.13 does
not read; back up `fabric-server.db` before the update. 0.22.0 (go-fabric
v0.47.0) moves the device stores to schema v13. 0.16.0 to 0.21.0 refuse such
a store (`store.ErrSchemaNewer`); 0.15.0 and older do not look at the schema
version and open it: never start them on it. Back up `bridge*.db` before the
update.

A fabric label of 0.9.3 beyond 32 bytes in `server.json` is cut to 32
bytes on a rune boundary at the first start, logged at Warn
(`fabricserver.label.cut`) and saved back. The fabric label stored in
`fabric-server.db` is go-fabric's: beyond 32 bytes — 0.9.3 admitted 32
characters, so a label with umlauts or CJK characters may exceed it — it is
cut to 32 bytes between two characters when the controller loads it, with
a warning, and the record saved back (go-fabric `CHANGELOG.md:149` at
v0.26.0, #587).

With `--controller-keep-onboarding-codes`, `fabric-server.db` holds one
setup code per paired device: secrets of the fabric keys' class (with a
code and a factory reset anyone can commission the device), stored
unsealed unless `--seal-key-file` is set. Treat the file and its backups
like the fabric's keys.

### Sealing at rest

`--seal-key-file <path>` seals the secrets of the stores at rest with
go-fabric's AES-256-GCM sealer, one key for all of them
(`controller.Config.Sealer` is the same sealer `node.Store.Sealer` takes,
go-fabric `controller/controller.go:159-168` at v0.32.0):

- in `fabric-server.db`: the CA, the controller's fabric, the CASE
  resumption records, the group key sets, the kept onboarding codes and
  the ICD Check-In keys; certificates, fabric and node ids and the nodes'
  attribute values stay readable (`controller/controller.go:162-168` at go-fabric v0.32.0);
- in `bridge.db` and every `bridge-<key>.db`: the node's credential store
  (`node/config.go:803-817` at go-fabric v0.32.0), with the codes of the declared
  locks and the key they are encrypted with. Without a sealing key that key lies
  beside the codes in the same file, so whoever reads the file, or its backup,
  can read them; the names and schedules of a lock's users are never sealed.

`server.json` (the Wi-Fi credentials and Thread datasets), `nodes.json`
(the registry nodes' passcodes) and `bridge-credentials.json` (the first
node's drawn passcode) are sealed whole under the same key, with the same
sealer (#85): the file is then
`{"sealed": "v1", "data": "<base64>"}`, its JSON sealed and bound to the
file's name (`internal/sealfile`). A file in clear is read and sealed in
place once the store it belongs beside opened under the key —
`server.json` when the controller's database did, `nodes.json` and
`bridge-credentials.json` when the first device node's store did — and
logs `fabricserver.seal.sealed`; a passcode drawn on the first start is
held in memory and written once that store opened, sealed under the key
(in clear only without one), so a start that fails before writes none; a
rotation seals each file under the new key the same
way. What belongs to a half that is off, or to a node that did not start, is
not sealed by that start and stays as it was, in clear if it was written before
the key was set: every start with a key names such stores and files
(`fabricserver.seal.incomplete`; a store a half that is off left sealed is
named too, since only opening it tells). Run once with that half on to seal
them. A sealed file under another key, or without the key, stops the start
with the messages below, naming the file.

The key file holds 32 bytes as 64 hex digits (white space around them is
ignored), the format of go-fabric's reference controller
(`examples/reference-controller/cli/sealkey.go:22-87` at go-fabric v0.32.0). A missing file is
created with a new random key, mode 0600, and the start logs
`fabricserver.seal.key_created` at Warn; a file readable by group or
others stops the start. Each key file is synced to the disk before anything
is sealed under it; where the file system refuses that, the start goes on and
logs `fabricserver.seal.key_unsynced`. A key file without any content, which a
power cut during its creation leaves, is replaced by a new key
(`fabricserver.seal.key_blank`) only while `--storage-path` holds no database
and no sealed file; else the start ends and asks for the copy of the key. Keep a copy of the key outside the storage
directory's backup: a backup that carries its key protects nothing, and
the sealed controller's database and a commissioned node's sealed store do
not open without it (an uncommissioned node's store opens and reads its
secrets as `ErrNoSealer`, `node/config.go:813-815` at go-fabric v0.32.0).

**Turning it on is one-way.** The first start with the key seals every
secret it finds in clear and scrubs the file, so the deleted clear values
do not stay in its free pages (`controller/controller.go:168-170`,
`node/config.go:803-806`, `store/seal.go:147-148` at go-fabric v0.32.0). There is no unseal: the way back to a clear
database is a restore or a factory reset (`controller/reseal.go:35-38`).
Back up the directory before the first sealed start; copies taken before
keep the clear values (`store/seal.go:151-152`). A scrub that cannot
finish — a reader holding the `-wal`, a full disk, or a process that ended
first (`controller/controller.go:171-172`) — does not stop
the start: it stays owed, is logged once at Warn
(`matter.store.seal_scrub_owed`) and the next start runs it again
(`controller/controller.go:171-174`); restart once nothing else reads the
file.

**Starts that fail.** The daemon never deletes a store:

- under another key: `the database is sealed under another key than
  --seal-key-file's` (for the three files after the file's
  path and `the file is sealed under another key`), nothing written (`controller/controller.go:177-181`,
  `node/config.go:811-813` at go-fabric v0.32.0). When this start created the key file — the
  stores were sealed under a key that is gone — the new file is removed
  again and the message says so;
- without the key on the sealed controller's database, a commissioned
  node's sealed store or a sealed `server.json`, `nodes.json` or
  `bridge-credentials.json`: `the
  database is sealed: set --seal-key-file to its key` — the controller's database fails reading
  its sealed CA (`controller/seal.go:16-19`, `controller/controller.go:180-181`), and a commissioned device
  node's store fails loading its group key sets (measured,
  `internal/daemon/sealkey_test.go`, `TestSealedNodeStore`).

A lost key loses the sealed secrets: remove the stores (`fabric-server.db`
with its `-wal` and `-shm`, `bridge*.db`) and commission every device
again — a device node whose sealed store does not open is erased by
removing its file, and the next start is uncommissioned (go-fabric
`docs/security.md:174-179` at v0.32.0).

**Rotation.** With the daemon stopped, keep the old key file, then start
with `--seal-key-previous-file <old>` and `--seal-key-file <new>` (a
missing new file is created). Before each store opens, it is resealed from
the old key to the new one: `fabric-server.db` in one transaction over
both of its stores (`controller.Reseal`, `controller/reseal.go:16-39` at go-fabric v0.32.0),
each device node's file on its own (`node.Reseal`, `node/facade.go:132-153` at go-fabric v0.32.0).
Each store logs `fabricserver.seal.rotated`, or
`fabricserver.seal.not_rotated` when Reseal refuses it — a store already
rotated, or a never-sealed store holding a secret in clear (a controller's
database, its CA; `controller/reseal.go:29-31`), which the open under the
new key then seals. A never-sealed store without a secret in clear (an
uncommissioned node's) is moved to the new key and logs
`fabricserver.seal.rotated` (measured, `TestResealNeverSealed`). A
start that ends between two files is safe: start again with the same
flags. **The old key is retired on the daemon's proof only**: add
`--seal-key-previous-remove`, and the rotation is done when a start logs
`fabricserver.seal.previous_removed` — every store file and every sealed
settings file in `--storage-path` was then under the new key, and the
daemon removed the old key file itself. A start that logs
`fabricserver.seal.previous_kept` names what still needs the old key (a
half that is off, a node that did not start, a settings file under the
old key) and keeps the file: start again with every half on and the same
flags. The per-store lines above are no retire criterion — a store of a
half that is off logs neither.

Sealing gives confidentiality, not integrity: it does not detect a store
replaced by an older copy, and deleting its seal mark makes it count as
never sealed (`store/seal.go:122-126` at v0.32.0, `:137-138` at v0.32.0).

## Revocation sets and own PAA certificates

`--revocation-sets-dir` and `--certificates-dir` give the controller's device
attestation what the embedded DCL snapshot does not have. Both directories are
read at every start, before a device can be commissioned; what they say is in
memory only, so the files stay where they are, a changed file counts from the
next start, and removing a file removes what it said. Files in subdirectories
are not read; links are followed, so a Kubernetes ConfigMap or Secret can be
mounted there, read-only too. Without `--controller` neither is read.

**Revocation sets.** A device whose Device Attestation Certificate or Product
Attestation Intermediate a set lists is refused at commissioning: error 1,
reason `attestation-rejected`, the details naming `CertificateRevoked`.

- **These sets are the only revocation source of this server.** It asks no
  ledger for revocations, with or without `--dcl-offline`, and the embedded
  snapshot holds none: without `--revocation-sets-dir` a revoked certificate
  is not noticed.
- Every `*.json` file is one set, in the format connectedhomeip's
  `credentials/generate_revocation_set.py` writes. That script fetches the
  revocation lists the ledger names; from a connectedhomeip checkout:

  ```sh
  python3 credentials/generate_revocation_set.py from-dcl --use-main-net-http --output revocation-set.json
  ```

  A set is as old as its file: run the script again from time to time, replace
  the file and restart the server.
- Nothing in a set is signed: take one only from a source you trust. A set can
  only add revocations, so a wrong one refuses devices and admits none.
- A file that is no valid set is logged
  (`fabricserver.trust.revocation_set_skipped`, with the entry at fault) and
  skipped; the others are in force. A directory that is missing
  and a directory or file that cannot be read stop the start, so that a
  mistyped path or a wrong mode does not switch the check off.
- The log has one line per set (`fabricserver.trust.revocation_set`: `file`,
  `entries`, `serials`, and `added`, the serial numbers no set before it had)
  and a summary (`fabricserver.trust.revocation_sets`), a warning when no set
  is in force.

**PAA certificates.** A device passes attestation only when its chain ends at
a Product Attestation Authority (PAA) the server trusts. The name of a file
says what it holds:

| Name | Content | Trusted |
| --- | --- | --- |
| `<name>.paa.der`, `<name>.paa.pem` | test roots | with `--enable-test-net-dcl` or `--trust development` only |
| `<name>.prod.paa.der`, `<name>.prod.paa.pem` | production roots | always |

- A `.der` file is one certificate, a `.pem` file one or more. A file is taken
  whole or not at all: with a certificate that is no PAA, or a PEM block of
  another kind, none of it is
  (`fabricserver.trust.certificate_skipped`), and the other files are.
- With a production root you vouch for its authority: every device it attests
  is genuine to this server. Each one the server did not have yet is
  logged as a warning (`attestation.paa.production`), which says so when it is a CSA test root,
  whose key is public.
- The root is one part of the attestation. A device whose Certification
  Declaration has the test signer's signature is still refused without
  `--enable-test-net-dcl`, whatever its root.
- The log has one line per certificate (`fabricserver.trust.certificate`:
  `file`, `outcome`, `production`, the subject and its key identifier, never
  the certificate) and a summary (`fabricserver.trust.certificates`).
- A missing directory is a warning (`fabricserver.trust.certificates_unread`)
  and the server starts: without the certificates it trusts less, not more.

The add-on has no option for either: it passes the folders `revocation-sets`
and `certificates` of its config folder (`app_configs/<slug>/`) when they are
there ([the add-on's page](../addon/DOCS.md#revocation-sets-and-own-certificates)).

## Ports and network

- The API: `--listen` (5580 in the image and the unit).
- Matter: UDP on `--matter-listen` (the controller), `--bridge-listen`
  (the bridge node, 5540) and each registry node's port (the next free ones after it, `nodes.json`), IPv6 link-local and site addresses; DNS-SD on UDP
  5353 (multicast). The host needs IPv6 and multicast on the interface
  the devices are on; in a container, use host networking.
- Matter over TCP: the controller dials out to a peer that serves TCP (a
  camera: its offers and answers carry the Large Message quality) and
  falls back to UDP for a peer without; it listens on no TCP port.
- A dual-homed host behind an mDNS reflector (a VM on two VLANs, the
  gateway relaying one VLAN's records onto the other) leaves controllers
  with two addresses for each device node, one of them behind the router.
  `--bridge-mdns-interfaces enp1s0` (`FABRIC_SERVER_BRIDGE_MDNS_INTERFACES`)
  makes every device node announce and answer on the named interfaces
  alone, with their addresses (go-fabric `node.MDNSResponder.Interfaces`); empty
  keeps every multicast-capable interface. go-fabric's container filter
  still applies (a named `docker0` or `hassio` stays filtered), the UDP
  listen socket is not scoped, and the controller is not affected. A name the host does not have is accepted: the pages' node
  Diagnostics (`GET …/node/mdns`, go-fabric `Node.DiagnoseMDNS`) report it, a named bridge and a
  named interface without an advertised address.
- `--primary-interface enp1s0` holds the controller to the named interfaces, on
  a host with VLANs or container bridges for one. Its mDNS queries go out there
  and an answer from any other interface is dropped, its group messages and
  announcements go there, and it reaches a device's IPv6 link-local address only
  there. The interface has to exist when the server starts, or the start stops:
  a VLAN or a USB adapter has to be there first. One that is down is taken, and
  used once it is up. It is no
  firewall: every other address is reached as the host's routing table says, and
  a device's messages are taken on every interface `--matter-listen` covers. It
  does not hold the connections that are no Matter, to the DCL and to Bluetooth
  proxies. The device nodes have `--bridge-mdns-interfaces`. matterjs-server's
  option of this name takes one interface
  (`packages/matter-server/src/cli.ts:249-253` at `8e5c5ea4`).
- A Thread node behind a border router that also answers the node's
  operational instance with an SRV to its own host (seen with a tvOS
  border router) has two hosts in discovery, one of them the router's
  link-local address. Since go-fabric v0.20.0 the controller records the
  host that owned the session's address when the node was last reached
  (`client.Record.OperationalHost`, shown on the controller pages' node
  page) and tries its addresses first while discovery still advertises it;
  the other hosts stay candidates after it, and a failed attempt moves to
  the next address at once. In the log the two hosts show as
  `targets` on `matter.discovery.status.resolved` and as
  `matter.discovery.srv_target_changed` when the answer flips (Logs).

## Authentication

The server trusts the client that holds its credential, which for `/ws` is
Home Assistant: it may use the whole controller. It trusts nobody else:
neither other services and users of the host, nor the local network, nor a
paired device.

- A loopback TCP listener without a token admits **every local user and
  every process in the host's network namespace** (another container with
  host networking, a host service). Prefer a Unix socket in a directory of
  the daemon's own (mode 0700; the socket itself is 0660, so the daemon
  user's group may connect) or a token.
  A start without a token on TCP says so (`fabricserver.api.no_token`).
- A TCP listener beyond loopback requires `--token` or `--token-file`; the
  daemon refuses to start without one, and refuses a tokenless listener
  whose bound address is not loopback (a `localhost` the resolver maps
  elsewhere). Clients send `Authorization: Bearer <token>` (the scheme in
  any case) or the query parameter `?token=<token>`. Every route (`/ws`,
  `/health`, `/metrics`, `/schema`, `/bridge`) is behind it.
- Wrong tokens are throttled per address: after 5 within a minute it is
  answered 429 with `Retry-After` until the minute ends, with the right token
  too; no other address is affected. Loopback and a Unix socket are shared by
  every program of the host, so there the right token always passes and a
  wrong one beyond the limit gets its 429 a second late. A request without a
  token is a plain 401 and not counted. The first wrong token of an address
  and the one that reaches the limit are logged
  (`fabricserver.api.token_refused`: the address and the count, never the
  token).
- `--bridge` on a TCP listener needs a token, loopback included: `/bridge`
  hands its client every node's pairing codes and the bridged devices'
  writes. A Unix socket needs none.
- A TCP listener without a token answers only a `Host` that is a loopback
  IP literal, `localhost`, a name under `.localhost` or a name of
  `--listen-allowed-hosts`; any other `Host` is 403, on every route, before
  the WebSocket upgrade. A web page in a browser on the host that rebinds
  its own name to `127.0.0.1` still sends that name and is refused; the
  WebSocket's own origin rule alone (an `Origin` equal to `Host` passes)
  would not stop it. A client naming the host otherwise (Debian's
  `127.0.1.1` hostname) is listed in `--listen-allowed-hosts`.
- The listener is plain HTTP: beyond the host, the token and every frame
  (pairing codes, Wi-Fi credentials, Thread datasets) cross the network in
  clear. Put a TLS proxy or an SSH tunnel in front, and prefer the header
  to `?token=`, which lands in URLs and whatever logs them. A TCP
  listener beyond loopback with a token is accepted with a start warning
  (`fabricserver.api.plain_ws`).
- **Bounds of the listeners.** The API's and the pages' listener each hold a
  limited number of connections, before a request is read: 256 in all and 64
  from one address, the API's plus `--max-connections`. Loopback, a Unix
  socket and the address of `--web-admin-source` or `--web-proxy-source` stand
  for many clients and have no share of their own. One more is closed at once
  (`fabricserver.http.connection_refused`, at most one line a minute). A
  request's headers may have 32 KiB (431 beyond), and must arrive within 10 s;
  a client that takes no 64 KiB of its answer within 30 s loses the connection.
  Event streams and WebSockets stay open.
- `--token` does not cover the pages, except as their admin secret in
  `--web-admin`: `--web` is a server of its own with its own admin modes
  ([The pages](#the-pages)).
- Home Assistant's Matter integration takes the token in the URL:
  `ws://localhost:5580/ws?token=<token>` (the add-on's form, [addon.md](addon.md)).
- The pages' admin in `--web-admin-source` mode reads the API URL with
  the token and the token itself on the status page (go-fabric-ui
  `Options.HostSecrets`, 0.17.0): the URL's host is `localhost` for a
  loopback or unspecified listener address, else that address, and its
  port the bound one; on a Unix socket the socket's path replaces the
  URL. Without a token there is nothing to show; in `--web-admin` (token
  mode) a request that carries the token reads them too ([The pages](#the-pages)). The token is in no log line.

## HTTP routes

| Route | Answer |
| --- | --- |
| `/ws` | the controller half (WebSocket), 503 while it does not run; at most `--max-connections` clients at once (32 by default), one more is answered 503 before the upgrade |
| `/bridge` | the bridge half (WebSocket), with `--bridge`; one client at a time; 503 while the node does not run |
| `POST /ota-upload/<upload_id>` | the controller half's OTA upload, the raw image for an id of `initiate_ota_upload` ([protocol.md](protocol.md#ota)); not served with `--disable-ota` |
| `GET /health` | `{"version", "healthy", "status", "node_count"}`, with `--bridge` also `"device_count"`. 200 while the controller or a device node serves: `status` is `ok`, or `degraded` when a part does not, and `missing` lists each with `part`, `state` (`pending`, `retrying`, `failed`), `reason` and `since` ([What a start does](#what-a-start-does)). 503 while nothing serves (`unavailable`) and during the stop (`stopping`): a restart does not repair a half that cannot start, so a health check does not ask for one |
| `GET /metrics` | the daemon's expvar variables — those under `fabricserver.` and the Go runtime's `memstats`, nothing else (not expvar's `cmdline`, which would publish `--token` and `--bridge-passcode` given as flags): `fabricserver.ws.connections`, `fabricserver.ws.queued_bytes`, `fabricserver.ws.dropped`, `fabricserver.ws.closed_overflow`; the controller's (go-fabric `controller.Config.Metrics`) under `fabricserver.controller.`: `sessions.open` (a gauge), `mrp.retransmits`, `pair.failures`, `case.unresponsive`, `reachability.probes`, `icd.checkins_missed` (counters) — the expvar adapter publishes every go-fabric metric name under the prefix, the others stay `0` on the controller; the bridge nodes' under `fabricserver.bridge.`; the Go runtime's `memstats` |
| `GET /schema` | the JSON Schema of the node data values; header `X-Go-Fabric-Version` |
| `GET /schema/declaration` | the JSON Schema of the bridge half's declaration and patches |

## Container

```sh
docker run -d --name fabric-server --network host \
  --restart unless-stopped --stop-timeout 60 \
  -v fabric-server:/data ghcr.io/thingfabric/go-fabric-server:0.28.0
```

`--restart unless-stopped` brings the daemon back after a reboot of the host
and after an end on an error; `--stop-timeout 60` gives it the time its stop
needs ([Stopping](#stopping)). In Compose:

```yaml
services:
  fabric-server:
    image: ghcr.io/thingfabric/go-fabric-server:0.28.0
    network_mode: host
    restart: unless-stopped
    stop_grace_period: 60s
    volumes:
      - fabric-server:/data
volumes:
  fabric-server:
```

A directory of the host in place of the volume has to belong to the image's
user, 65532: `install -d -m 0700 -o 65532 -g 65532 /srv/fabric-server`, then
`-v /srv/fabric-server:/data`. A volume gets that owner from the image.

Host networking is what the device nodes advertise on; on a dual-homed
host, name the LAN interface beside it:

```sh
docker run -d --name fabric-server --network host \
  --restart unless-stopped --stop-timeout 60 \
  -e FABRIC_SERVER_BRIDGE=true -e FABRIC_SERVER_BRIDGE_MDNS_INTERFACES=enp1s0 \
  -e FABRIC_SERVER_TOKEN_FILE=/data/api_token \
  -v fabric-server:/data ghcr.io/thingfabric/go-fabric-server:0.28.0
```

The image (`deploy/Dockerfile`) is distroless and runs as `nonroot`; it
listens on `127.0.0.1:5580` (`FABRIC_SERVER_LISTEN`), keeps its state in
`/data` and checks itself with `--health-check listen`, which follows
`FABRIC_SERVER_LISTEN` and the token settings of the environment; a `--listen`
or `--token-file` given as an argument instead is not seen by the check. `--bridge` on that TCP
listener needs a token, as in the example above:
`-e FABRIC_SERVER_TOKEN_FILE=/data/api_token` (created on the first start;
the health check reads it too). Without a
token every process on the host's network reaches the controller. Architectures: linux/amd64,
linux/arm64.

### Stopping

On SIGTERM or SIGINT — or when the API's listener fails — the daemon
cancels an erase or a node deletion a page started, shuts the API down —
every half at once, each within 5 s: `server_shutdown` to its clients, the
clients closed, the calls in flight ended — and the API's server within
5 s more, then stops the pages' server (a request in flight gets 5 s), the
camera service, the controller and the device nodes, and closes the radios
and the databases. All of it has one deadline of **50 s**. No single part takes
more than half of the time that is left, so that one which hangs leaves the
databases time to close. After 40 s
`fabricserver.teardown.budget_exceeded` is logged and the stops still running
give up waiting, an erase or a deletion among them; one that does not return
even then is left behind and named (`fabricserver.stop.failed`), so that the
last ten seconds stay for the stores' snapshots. A second signal ends the
process at once. A clean stop logs `fabricserver.stopped` when the API is
down and `fabricserver.teardown.done` as the daemon's last line (an exit on an
error, a failed listener's included, logs it too, without
`fabricserver.stopped`, and the process exits 1); a supervisor or a test reads
the pair as "the shutdown finished". Docker's default stop timeout is 10 s,
after which it kills the process in the middle of the teardown: the container
needs the `--stop-timeout 60` of the commands above, or `docker stop -t 60
fabric-server` where it was started without.

Compose: `stop_grace_period: 60s`.the
Supervisor (its default is 10 s) and lets s6-overlay, the add-on image's
PID 1, hand the signal to the daemon at once (`S6_CMD_RECEIVE_SIGNALS=1`;
without it s6 signalled the daemon last and killed it 3 s later); the
systemd unit sets `TimeoutStopSec=60`.

A commissioning in progress when the daemon stops is given up as a
caller's cancellation: go-fabric expires the device's fail-safe (it waits
at most 2 s for that), so the device rolls back to where it was before
and can be commissioned again; one that already sent
CommissioningComplete finishes. `resync_icd`'s restore of the server's
subscription is cut off too; the choice was stored before, so the node
keeps its subscription after the restart.

## systemd

`deploy/systemd/fabric-server.service` runs the binary from
`/usr/local/bin` as a dynamic user with its state in
`/var/lib/fabric-server`, no capabilities and a read-only system. Settings go
into `systemctl edit fabric-server` as `Environment=FABRIC_SERVER_…` lines.
A token file belongs in the state directory,
`FABRIC_SERVER_TOKEN_FILE=/var/lib/fabric-server/api_token`: under
`ProtectSystem=strict` the daemon can create a file nowhere else, and a file
root puts elsewhere is not readable by the dynamic user (and refused when
group or others may read it). The first start creates it with a random
token; root reads it there for the integration URL. The unit gives a stop
`TimeoutStopSec=60` (Stopping, above).

Sealing the stores ([Sealing at rest](#sealing-at-rest)) is off in the
unit; turn it on with `systemctl edit fabric-server` and
`Environment=FABRIC_SERVER_SEAL_KEY_FILE=/var/lib/fabric-server-seal/seal.key`,
the unit's second `StateDirectory`: outside `--storage-path` (where the
key is refused) and writable by the dynamic user. The first sealed start
creates the key there, mode 0600, owned by the dynamic user
(`fabricserver.seal.key_created`), and seals the stores under it; later
starts open them with it. Back the key up as root, from
`/var/lib/private/fabric-server-seal/seal.key` (with `DynamicUser=` the
state directories live under `/var/lib/private`, `/var/lib/fabric-server-seal`
links there): without it the sealed stores cannot be opened. Sealing is
one-way — there is no way back to stores in clear. A key handed in with
`LoadCredential=` is refused: systemd grants the dynamic user an ACL on the
credential file, which the daemon's mode check reads as group bits.
Verified on systemd 259 with the unit's hardening unchanged.

## Logs

slog text lines on stderr (journald, `docker logs`); the message keys follow
go-fabric's convention (`fabricserver.*` for the server, `matter.*` for the
stack); a record of a registry node carries `node=<key>`. The same
records go through go-fabric's log ring (`logring`, the newest 1000 in
memory), which the pages' Operation page shows and streams. One level gates
both: `--log-level` at start, then `set_loglevel` over `/ws` or the
Operation page, each seen by the other's `get_loglevel`/level read; no log
file is written (`file_loglevel` is `null`).

At debug, `fabricserver.ws.request` carries `args` for `device_command`
and `write_attribute`: a value the model marks secret is `"[redacted]"`,
one the model cannot judge `"[unjudged]"` ([protocol](protocol.md),
Deliberate differences); every other command logs no argument. Give the
token as `--token-file` or `FABRIC_SERVER_TOKEN`, a passcode as
`FABRIC_SERVER_BRIDGE_PASSCODE` and the Bluetooth proxies (their keys) as
`FABRIC_SERVER_BLUETOOTH_PROXY` rather than as flags: a flag is in the
process's command line, which other users of the host can read.

go-fabric's DCL client connects to public addresses only for a URL a
ledger record names and for the development-certificate mirror: a
loopback, private, link-local, unspecified or multicast destination is
refused at the dial (go-fabric `CHANGELOG.md:644` at v0.25.0). A DCL
mirror on a private address is not reached.

The controller's operational discovery (go-fabric `client/discovery`)
logs the SRV targets it resolves a node's instance to:
`matter.discovery.status.resolving` and `matter.discovery.status.resolved`
carry `targets`, the service's current SRV targets, and a change of them
is `matter.discovery.srv_target_changed` with `service`, `from` and `to`
— two responders answering one instance show as a target flipping
between two hosts, without a packet capture. The address monitor's probe,
`matter.controller.peer.probe`, carries `target`, the address it probed,
beside `address`, the session's current one: its walk of a node's
alternates reads from the log (go-fabric 0.21.0, #488).

## The pages

`--web host:port` serves go-fabric-ui's pages (`fabricui.NewHandler`,
go-fabric-ui 0.13.0), both families and the Operation page in one handler. The terms
the pages use are defined in go-fabric's [glossary](https://docs.thingfabric.dev/reference/glossary/):

- **The node pages** for every device node — the `--bridge-*` one and the
  registry's — under a node selector that lists the default node first
  (`GET /api/v1/nodes`, `/api/v1/nodes/<key>/…`): status with the node's
  read-only configuration block (`source` `configuration` for the
  `--bridge-*` node, `registry` for the others; never the passcode),
  pairing, fabrics, the commissioning window, diagnostics; an admin
  creates, renames and deletes the registry's nodes there
  ([Several device nodes](#several-device-nodes)) and erases any node in
  place ([Erasing a node](#erasing-a-node)). Without `--bridge` the
  node family is shown as disabled. The client decides what is exposed over
  `/bridge`, so the pages have no exposure selection; the selection page
  says so ("the server keeps no host item model; selection is the
  client's").
- **The Operation page**: the log level (the one `/ws` `set_loglevel`
  moves; changing it is an admin route), the log ring and its stream, the
  version, the go-fabric version and the uptime.
- **The controller pages** for the controller half (`--controller`, on by
  default): the fabric, the commissioned nodes (attributes, commands, ACL,
  bindings, ICD, fabrics, the commissioning window, a ping — one Matter
  read through go-fabric-ui's adapter; `/ws` `ping_node` probes each
  address instead),
  commissioning by code
  or from a discovery, the fabric label, the Wi-Fi and Thread credentials —
  a Thread entry with its channel, PAN IDs and active timestamp, and the
  warning of an older dataset as it is stored —,
  the links between devices ([Links](#links)) and software updates, and a
  Diagnostics tab (go-fabric-ui 0.9.0, from
  go-fabric's controller diagnostics): the sessions per peer with each
  peer's connection state, operational address and host, DNS-SD names and
  ICD Check-Ins; the mDNS findings (among them `no_operational_names`, a
  browse that finds no operational record); and the bounded trace of
  pairing, session, discovery, reachability, ICD, OTA and camera events,
  live on the stream (`--controller-diagnostics-capacity` sizes it). With
  `--controller=false` the family is shown as disabled. The source is go-fabric-ui's adapter
  (`fabricui/gofabric.ControllerOf`) over the daemon's controller.

Three admin modes, the same for both families — a controller route marked
admin (commissioning, discovery, a write, decommissioning, the credentials,
the label, and since go-fabric-ui 0.13.0 most reading routes and the
controller and log streams) follows the rule a node page's write follows:

- default — the status only: `GET /api/v1/node/status`,
  `/nodes/<key>/status`, `/nodes`, `/operation/info`,
  `/operation/log/level`, `/controller/status` and the node stream stay
  open, trimmed (no `config.store`, warnings by code only); every other
  route is 403 `forbidden` (go-fabric-ui `changelog.md`, 0.13.0, "Admin
  rights on the reading routes");
- `--web-admin` with an API token — the page's token mode with the API
  token as its admin secret (go-fabric-ui 0.18.0 `Options.AdminSecret`): the page asks for the token once, keeps it in the
  tab and sends it with every request; a request without it, or with a
  wrong one, is no admin (403 on an admin route). A request that carries
  it also reads the API URL with the token and the token itself (the
  status page's host secrets) and the kept onboarding codes. Wrong tokens
  are throttled per source: after 5 within a minute every request of that
  source that carries one answers 429 with `Retry-After` until the minute
  ends, the right one included (behind a proxy every request shares the
  proxy's address). One credential for the API and the pages, so no
  acceptance is needed, on loopback or beyond; the pages are plain HTTP,
  as `ws://` is — beyond the host, put a TLS proxy in front; a `--web`
  beyond loopback in this mode logs a start warning
  (`fabricserver.web.plain_http`). The token
  must be visible ASCII (the one `--token-file` creates is hex), else the
  start stops (the token in no message);
- `--web-admin` without an API token — a random per-process token in
  `GET /api/v1/node/status` and `GET /api/v1/controller/status` the page
  sends with every write. That token is in an open answer, so whoever
  reaches the pages is their admin — on a loopback `--web` every local
  process, which is not trusted (as `--bridge` on a
  tokenless TCP listener, which hands out the same pairing codes, is
  refused): the start stops on every `--web` unless
  `--web-admin-unauthenticated` accepts it, with a start warning
  (`fabricserver.web.admin_unauthenticated`);
- `--web-admin-source IP` — only requests from that address are answered,
  each as an admin, for a proxy that lets only administrators through. Behind
  Home Assistant's Ingress `--web-admin-homeassistant` narrows it to the users
  Home Assistant calls administrators ([addon.md](addon.md)). A source address is a
  credential only where the proxy alone can produce it: a loopback,
  unspecified or host address (one of the host's own interfaces, as read at
  start) is the
  source of every local process too, which would be the pages' admin and
  read the API token from the status page. The start stops on such an
  address unless `--web-admin-unauthenticated` accepts it, with the same
  start warning; with a source only another host or container connects
  from, the flag has no effect and the start says so
  (`fabricserver.web.admin_unauthenticated_unused`, info). An authenticating proxy on the same host reaches the
  pages from another address (a container's, as the add-on's Ingress), or
  the pages use `--web-admin` with the API token instead. With an API
  token the pages hand it to the source's requests (the status page's
  host secrets) over plain HTTP, and to no other peer: a `--web` beyond
  loopback in this mode logs one info line naming the source
  (`fabricserver.web.token_to_source`), not the warning of
  token mode — the operator named the only peer the token goes to.

`--web-admin` and `--web-admin-source` together stop the start: one admin
mode. The pages are plain HTTP, behind the API token only in `--web-admin`
with one; beyond the host, put a TLS proxy in front.

An admin request carries `X-Fabric-UI: 1` (the shipped page sends it); a
writing request's body is `Content-Type: application/json`. Every request
passes go-fabric-ui's host check first: `localhost` and names under
`.localhost`, an IP address, a name of `--web-allowed-hosts`; any other
`Host` is 403 `host_not_allowed`. Behind the Ingress the browser's `Host`
and `Origin` arrive unchanged and the peer is the proxy, `172.30.32.2`:
with `--web-proxy-source` a request from that address passes the check
under any name (go-fabric-ui `Options.AllowHost`, `fabricui/options.go:333-343` at v0.17.0:
the host check is then the proxy's — its authentication of the user and
its server names). `--web-admin-source` alone keeps the check. A
loopback, unspecified or host `--web-proxy-source` stops the start, with no
override: a browser on the host connects from it, so a page of any site
whose name is rebound to the host would pass the check. A proxy in
front of Home Assistant that rewrites `Host` makes the browser's `Origin`
differ from it, and go-fabric-ui refuses an admin write with 403
`origin_not_allowed`: such a proxy must forward `Host` unchanged.

A device node opens its commissioning window on request: a `/bridge` client
with `open_pairing_window`, an admin on the pages. Each window has a fresh
passcode and discriminator and closes when a controller has paired, when it is
closed, or when its time is up; then the node accepts no pairing and is not
announced as commissionable, over the network or Bluetooth, whether or not it
has a fabric. While the page's window runs, `/bridge`'s `pairing_codes` names
that window (`basic`, its generation) with its codes (go-fabric's
`node.Node.WindowCodes`); an administrator's enhanced window has `null` codes
(the node holds only its verifier).

`--bridge-window-while-unpaired` keeps the window of every device node open
while the node has no fabric, on the configured passcode, as before 0.25.0: for
a node that nobody can reach to ask, such as one without a network that is
commissioned over Bluetooth. After a window opened on fresh credentials closes,
such a node reopens its own. The page's "open window" replaces it in place
(go-fabric-ui `Options.ReplaceOwnWindow`); a window the page opened that still
runs, and another administrator's window, are 409.
The device nodes state the Aggregator as their device type
(`ProductDescription.DeviceType`), so the commissionable record names it
before a device is declared, and keep go-fabric's `LocationCapability`
default, IndoorOutdoor.

The controller pages and `/ws` share the controller half's state:

- **One credential list.** The pages' credentials are `server.json`'s, the
  entries `set_wifi_credentials` and `set_thread_dataset` store and
  `get_all_credentials` lists: an entry set on either side is listed on
  the other, by name only (SSID, the dataset's network name; over `/ws` also
  the dataset's channel, PAN ID and active timestamp,
  [protocol.md](protocol.md#thread-datasets)); a secret is
  never read back. A dataset set on the pages must be MeshCoP TLVs, as
  over `/ws`; removing an entry the store does not hold is 404 on the pages
  (the commands succeed without effect). Every change broadcasts
  `server_info`, as the commands do.
- **One label.** The pages' fabric label is `set_default_fabric_label`'s:
  stored for the next start, set on the fabric and pushed to the nodes in
  the background; with `--default-fabric-label` the pages' change is
  refused (409).
- **One pairing template.** A commissioning on the pages uses the half's
  attestation policy, its subscription mode
  (`--disable-auto-subscription`) and the BLE central of
  `--bluetooth-proxy` or `--bluetooth-adapter` (the status'
  `capabilities.ble`).
- **One event stream per side.** go-fabric-ui's hooks (`gofabric.Hooks`)
  observe the controller's registry beside the half's own observers,
  so `/ws` keeps its events and the pages get theirs. On shutdown the
  daemon closes the pages' hooks (`gofabric.Hooks.Close`) before it closes
  the controller.

### Links

The controller pages' tab **Links** lets a switch control a light without the
server: a Binding on the switch names the light, and an entry in the light's
access control lets the switch in. The daemon passes go-fabric-ui's adapter on
(`fabricui/gofabric.ControllerOf`) and keeps nothing of a link itself: the list
comes from what the devices report, so a link made by another program shows
too, and a link works while the server is off.

- Every route of the links is an admin's, the reading ones included.
- Creating shows first what is written on which device. A switch that sleeps is
  waited for, two minutes unless the page asks for another time (at most 15);
  press a button on it. The operation goes on when the page is closed.
- `/ws` has no command for a link. A client reads the result from the Binding
  and AccessControl attributes, and what it writes there itself
  (`set_node_binding`, `set_acl_entry`) shows in the tab.
- A stop of the server cancels a running operation, which takes back what it
  wrote; the server waits up to four seconds for that, before the controller
  stops. What a device did not confirm in that time may stand; the tab shows it
  after the next start, a permission without a link under "Clean up".

## Diagnostic reports

go-fabric keeps a diagnostic report of an operation that failed or that
someone asked to explain (schema
`go-fabric.diagreport/v1`, go-fabric's `docs/guides/diagnostic-reports.md`): a
pairing, a node's reachability, a device node's composition and
commands, an update, a camera session, a start — each with a diagnosis
(a stable code, who acts first, guided steps, the evidence) in a full
variant (every identifier, no secret) and a public one (every identifier
replaced by a salted hash, fit for a public issue). The newest 20 of each
kind are kept in the store and survive a restart. The daemon serves them
in three places, from one source per role:

- **`/ws`**: the controller's reports (`get_diagnostic_reports`,
  `get_diagnostic_report`, `diagnose`, the event `diagnostic_report`;
  [protocol](protocol.md#diagnostic-reports)).
- **`/bridge/<key>`**: that device node's reports, the same commands.
- **The pages** (`--web`): the Diagnostics pages of both families list,
  show and download them, cut one on demand, and open an issue with the
  public variant's Markdown at `--issue-url`.

**The server's own kind, `server`.** The daemon keeps reports of itself:
its version and go-fabric's and go-fabric-ui's, the protocol numbers of
both halves (`/ws` schema 15, `/bridge` schema 2), the consumers connected
now with the product tokens of the `User-Agent` each sent (its comments
in parentheses dropped), and how the connections of both
halves ended since the start — closed by the client, closed with an error
status, **dropped** (no close frame: a network, proxy or crashed client),
**terminated** by the server (a client that stopped reading or answered no
ping) or closed by the server's shutdown. A report is cut on demand
(`diagnose` with `kind: "server"`) and when a connection drops or is
terminated, at most once per 10 minutes; the newest 20 are kept in memory
(a restart starts a new history). Its diagnosis is
`ws-connections-dropped` or `ws-consumer-unresponsive` when such an end
happened within the last 24 hours. A client's close reason text is not
kept (its status code is), and a dropped connection's read error is kept
without the connection's addresses. A client's address and a `/bridge`
node's key (the slug of its label; the text says `/bridge`) are
attributes, hashed in the public variant, and any mention of either in a
free text is replaced there too; the versions and counts stay. The server kind is listed on
`/ws`, on every `/bridge/<key>` and on the pages of both families.

**The server in every report.** Every report go-fabric keeps carries a
section of the daemon (`go-fabric-server`, go-fabric's
`AddDiagnosticSection`): the versions and the consumers connected when it
was cut, so a failed pairing names the client that asked for it and its
version.

## Bluetooth through ESPHome proxies

`--bluetooth-proxy` commissions devices that are still on BLE through
ESPHome Bluetooth proxies (ESP32 boards that scan and hold GATT connections
for the daemon, reached over the ESPHome native API on TCP), so the host
needs neither an adapter nor system-bus rights. go-fabric's guide
[`docs/guides/ble-proxies.md`](https://github.com/thingfabric/go-fabric/blob/main/docs/guides/ble-proxies.md)
is the full description.

- **The proxy needs `bluetooth_proxy: active: true`.** Without it the proxy
  only forwards advertisements and Bluetooth stays off ("the proxy has no
  active connections"), until the daemon's next start.
- **The API key.** `api: encryption: key:` is the `key` after the comma;
  with a wrong key, a key at a plaintext proxy or none at an encrypted one
  Bluetooth stays off; the message names the proxy.
- **One API subscriber per proxy.** A proxy serves its Bluetooth to the
  last API client that subscribed — usually Home Assistant's Bluetooth
  integration. While the daemon scans or pairs it takes the proxy over
  (`ble.esphome.proxy_taken` in the log), and Home Assistant takes it back.
  Dedicate a proxy to commissioning, or accept that Home Assistant's use of
  it flaps while a device is paired; a proxy taken over twice during a
  pairing fails it with "the Bluetooth proxy is in use by another API
  client", which `commission_with_code` reports as it is.
- **Several proxies** are scanned together; the connect goes through the
  one that saw the device with the strongest signal. One that is only
  unreachable at start is retried in the background; while none answers,
  commissioning over Bluetooth is off and everything else runs
  ([What a start does](#what-a-start-does), part `bluetooth`).
- `server_info.bluetooth_enabled` and the pages' `capabilities.ble` are
  true once a proxy answers (`server_info_updated` tells the clients); commissioning over BLE still needs a stored Wi-Fi or Thread
  credential ([by_design.md](by_design.md) B20, B22).
- **The log says whether a pairing used BLE** (with a proxy or an adapter
  alike). `commission_with_code` logs `fabricserver.commission.ble` when
  it hands BLE to go-fabric — `network=wifi|thread|wifi+thread` and
  `wifi_id`/`thread_id` as the request named them or `default`; with Thread
  also which dataset it hands over (`thread_network_name`, `thread_channel`,
  `thread_pan_id`, `thread_ext_pan_id`, `thread_active_timestamp`,
  `thread_active_timestamp_seconds`); never an SSID, a password, a Thread
  network key, a PSKc or the raw dataset — and `fabricserver.commission.ble_skipped`
  with `reason` when the daemon has a central and BLE was left out:
  `network_only` (the request's flag), `code_without_ble` (a QR code
  without the BLE capability) or `no_network` (no credential named and no
  `default` entry stored; the line's `hint` says how to store one). Without
  a central there is no line: `server_info.bluetooth_enabled` is false.
  `/ws` needs no selection: without `wifi_credentials_id` or
  `thread_dataset_id` it falls back to the `default` entry, the one an
  id-less `set_wifi_credentials` or `set_thread_dataset` stores. The pages
  (go-fabric-ui 0.7.1, #49) report the same decision with the same four
  reason names (`no_central`, `network_only`, `code_without_ble`,
  `no_network`): the Commission page preselects the host's default or only
  credential, hints while none is picked on a host with a central, and the
  commissioning's progress says whether BLE was used and why not (`ble` on
  `commissioning_progress`, `fabricui.pair.ble_skipped` in the log). A
  Thread dataset a page's commissioning names is logged as
  `fabricserver.commission.thread_dataset` with the same `thread_…` fields.
- **A stale Thread dataset is warned about.** When the dataset a
  commissioning uses, or one being stored, has the Extended PAN ID of
  another known dataset and an older active timestamp, the log has
  `fabricserver.thread.stale` at warning level: the dataset's fields, the
  newer entry's id (`newer_id`) and its fields (`newer_channel`, …). Nothing
  is refused. Store the border routers' current dataset under the entry the
  commissioning uses.

```sh
fabric-server --bluetooth-proxy proxy-office.local,<base64 key> --bluetooth-proxy 10.0.0.42:6053,<key>
```

## A node without a network: Bluetooth and Wi-Fi on the daemon's host

The daemon's first device node (the `--bridge-*` one) can be commissioned
like a device that leaves the box: over Bluetooth LE, and onto the Wi-Fi
network the commissioner provisions. Two flags give it go-fabric's two host
ports (go-fabric's guide
[`docs/guides/first-boot-without-network.md`](https://github.com/thingfabric/go-fabric/blob/main/docs/guides/first-boot-without-network.md)):

| Flag | Port | go-fabric module |
| --- | --- | --- |
| `--bridge-bluetooth-adapter` | the node's BLE peripheral (`node.Network.GATT`) | `ble/bluez` |
| `--bridge-wifi-interface` | the node's Wi-Fi driver (`node.Network.WiFi`) | `wifi/wpasupplicant` |

Each works alone. BLE without Wi-Fi commissions the node over BLE onto the
network the host already has (the node serves the Ethernet
NetworkCommissioning). Wi-Fi without BLE serves NetworkCommissioning's
Wi-Fi feature on a node reached over IP. Both together are the first boot
without a network. Adding `--bridge-wifi-interface` to a node that is
already commissioned changes its composition — NetworkCommissioning
switches from the Ethernet to the Wi-Fi feature and the root endpoint
gains Wi-Fi network diagnostics (go-fabric `node/config.go`
`Network.WiFi`) — so its paired controllers see a changed root endpoint.

```sh
fabric-server --bridge --bridge-window-while-unpaired --bridge-bluetooth-adapter hci1 --bridge-wifi-interface wlan0
```

- **When the node is on the radio.** Only while it has no fabric and its
  pairing window is open: with `--bridge-window-while-unpaired` at the
  first start, and again after its last fabric is removed or the pages
  erase it; without it, while a window opened on request runs (the node an erase brings back gets the same adapter and
  driver). An erase that does not stop the old node within its 30 s
  budget fails as an erase (`node_erase_failed` on the status page; erase
  again to retry) rather than putting a replacement on a radio the old
  node may still hold. Should a replacement still find the service taken,
  it stays off the radio and go-fabric reports it only as a warning in the
  log (`commissioning.ble.start`, `node/commissioning.go:399-400` at
  v0.33.0); restart the daemon. With the adapter set, its QR code names BLE discovery; the
  manual code names none, so commission with the QR code. Once commissioned,
  the node leaves the radio and the advertisement stops.
- **The host.** bluetoothd runs and the adapter is powered on; the daemon
  may use `org.bluez` on the system bus (the `bluetooth` group or a polkit
  rule). wpa_supplicant runs with its D-Bus interface (`wpa_supplicant -u`
  or the distribution's service), NetworkManager does not manage the
  interface (`nmcli device set wlan0 managed no`), and the daemon may talk
  to `fi.w1.wpa_supplicant1` on the system bus. Addressing is the host's:
  the driver runs no DHCP client. The joined network lives in the node's
  store (`bridge.db`), not in wpa_supplicant's configuration, and the node
  rejoins it at every start.
- **One adapter per role.** With `--controller` (the default),
  `--bridge-bluetooth-adapter` and `--bluetooth-adapter` naming the same
  adapter (`0` and `hci0` alike) keep the device nodes from starting: the node's peripheral and the controller's central on one
  adapter are not proven, so the daemon refuses it until they are
  ([by_design.md](by_design.md) B26). Use two adapters, or commission
  through ESPHome proxies (`--bluetooth-proxy`).
- **The first node only.** The nodes the pages create are built without
  the radio and the driver ([by_design.md](by_design.md) B24).
- **Security.** Anyone in radio range can attempt PASE on the node while
  it has no fabric: the BLE link is neither paired nor encrypted, and what
  protects the node is the passcode under PASE's attempt limit. So the
  daemon refuses to start with `--bridge-bluetooth-adapter` and the public
  test passcode `20202021` given as `--bridge-passcode`, naming both
  flags: anyone in Bluetooth range could commission the node. There is no
  override; set a passcode of your own ([by_design.md](by_design.md) B27).
  One central at a time. The Wi-Fi credential arrives inside the PASE
  session, goes to wpa_supplicant and is never logged (go-fabric
  [`docs/security.md`](https://github.com/thingfabric/go-fabric/blob/main/docs/security.md),
  [ADR 0031](https://github.com/thingfabric/go-fabric/blob/main/docs/adr/0031-ble-and-wifi-provisioning-on-the-device-side.md)).
- **The log.** One line per port at start: `fabricserver.node_ble`
  (`adapter`) and `fabricserver.node_wifi` (`interface`). While a port cannot
  be opened the node does not start, and is tried again; the message names
  the flag.
- **Not in the add-on.** The Home Assistant add-on has no option for either
  flag and no `host_dbus`: its host already has a network, and the add-on
  keeps no system-bus access ([by_design.md](by_design.md) B25).

## OTA

The controller updates its nodes over the air (go-fabric's OTA push: the
update manager and the OTA provider on the controller's own identity,
endpoint 2), on by default; `--disable-ota` turns it off. The wire is
[protocol.md](protocol.md#ota).

- **Where the images come from.** The CSA's production ledger
  (`https://on.dcl.csa-iot.org`), with `--enable-test-net-dcl` also the
  test net (`https://on.test-net.dcl.csa-iot.org`), and the images
  uploaded through `POST /ota-upload/<id>`, which are offered whenever
  OTA is on (the upload is the user's own act). `--dcl-offline` asks no
  ledger.
- **Egress.** The ledger is asked when an update is checked
  (`check_node_update`, and the update manager's own check, the first within 10 minutes of the
  start, no earlier than 5, and then once a day; none with
  `--disable-auto-subscription`), and an image found there is
  downloaded from the HTTPS URL its record names, at most 256 MiB, within
  5 minutes (go-fabric `dcl.DefaultMaxImageSize`, `DefaultDownloadTimeout`).
  A check can wait for such a download. The same ledger client serves
  `get_vendor_names`.
- **The store.** `ota/` under `--storage-path` ([Files](#files)): each
  image is written to a temporary file, synced and renamed into place, so
  a crash leaves no half image under a real name; the temporary files and
  the staged uploads of an earlier run are removed at start. An image is
  served to a node from the file, never held whole in memory; a ledger
  download is written to the file as it arrives and checked from there. An
  upload is staged in `ota/uploads/` and then streamed from there into the
  store, checked on the way, never held whole in memory either (go-fabric
  `Images.StoreFrom`, `controller/softwareupdate/images.go:595-613` at
  v0.35.0); `--ota-upload-max-size-mb` bounds its size on disk.
- **Disk use.** A ledger image stays until every node of its product runs
  that version or a newer one (go-fabric
  `controller/softwareupdate/manager.go:1742-1747` at v0.34.0); test images are removed while
  `--enable-test-net-dcl` is off; uploaded images are never removed
  automatically — delete their files under `ota/` with the daemon stopped.
  They may take 1 GiB in all: an upload beyond is
  refused with the size and that advice (`OtaUploadError`), so uploads do not
  take the disk the databases need. Images stored before stay.
- **Consent.** Only `update_node` starts an update (Home Assistant's
  install); the server never consents on its own. The consent is kept in
  `fabric-server.db` (the settings key `controller.ota.consents`) and
  survives a restart; the update is taken up again at the start when the
  node is subscribed then, otherwise by the next check (the periodic one,
  or `check_node_update`/`update_node`; with `--disable-auto-subscription`
  only those). go-fabric at v0.35.0:
  `controller/softwareupdate/consents.go:161-162` at v0.35.0,
  `controller/softwareupdate/announcements.go:261` at v0.35.0,
  `controller/softwareupdate/manager.go:2053-2055` at v0.35.0. It is not
  sealed by `--seal-key-file`, as it names no secret (a node, a
  product and a version; go-fabric `controller/ota_consents.go:35-38`,
  `store/seal.go:293-302` at v0.35.0).
- **The periodic check.** Off with `--disable-auto-subscription`, as in
  matterjs-server: updates are then checked only on request
  (`check_node_update`, `update_node`; go-fabric
  `softwareupdate.CheckOnRequestOnly`,
  `controller/softwareupdate/check_policy.go:45-56` at v0.35.0). The
  removal of stored images no node needs runs with the periodic check
  only, so it does not run then.
- **Logs.** `fabricserver.ota.update` per state change of an update
  (`kind`: `available`, `consent_changed`, `check_finished`, `queued`,
  `transfer_started`, `applying`, `done`, `failed`), with `node_id` and the
  version; `fabricserver.ota.check_failed` (warning) when a check of a node
  failed, with the products; `fabricserver.ota.uploaded` per stored upload.

## Home Assistant

[home-assistant.md](home-assistant.md) says how the Matter integration is
pointed at the server; [addon.md](addon.md) is the add-on.
