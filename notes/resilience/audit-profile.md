# Resilience audit profile

What a resilience audit of this repository starts from: what a user would lose,
where it is kept, what the documentation promises, and how the code is cut into
slices. It is the input of the owner's `resilience-audit` method, which is
shared by several repositories and kept outside this one.

This page describes structure, promises and decisions. It never names an open
finding. "Not stated" means that neither the documentation nor the code answers
the question. Attackers are the subject of the
[security profile](../security/audit-profile.md). Read at `6d83b70`, after
v0.28.0, and brought up to date with what the first audit changed.

go-fabric-server is one daemon with two halves: the Matter controller behind
`/ws`, and, with `--bridge`, device nodes behind `/bridge`. It runs as a Home
Assistant add-on, a container or a systemd service. What go-fabric keeps inside
a store, and the sessions and subscriptions, are audited in go-fabric; here only
how they are used.

## What a user would lose

1. **The controller's fabric** (`fabric-server.db`). Without it every paired
   device has to be reset and commissioned again, and Home Assistant's entities
   start anew.
2. **A device node's fabrics and endpoint numbers** (`bridge.db`,
   `bridge-<key>.db`). Every ecosystem pairs the bridge again; rooms, names and
   automations there are gone. Wrong endpoint numbers show one device as another.
3. **The seal key**, where sealing is on: its loss is the loss of 1 and 2.
4. **The users, codes and schedules of bridged locks**, in the node's store.
5. **`nodes.json`**: without it the further device nodes do not start; their
   stores stay.
6. **The API token**: Home Assistant's Matter integration is refused until its
   URL is changed.
7. **Wi-Fi credentials and Thread datasets** (`server.json`): typed in again.
8. **Uploaded firmware images**: uploaded again.

## State

All under `--storage-path` (add-on and container: `/data`; systemd:
`/var/lib/fabric-server`) unless the row says otherwise.

| State | Where it is kept | Written when | Can it be recreated | Version mark | Code |
|---|---|---|---|---|---|
| Controller: CA, fabric, paired nodes, attribute images, groups, ICD keys, OTA consents, kept onboarding codes, reports | `fabric-server.db` with `-wal`, `-shm` | by go-fabric, on each change | no | go-fabric's store schema and the schema of its node registry | `internal/daemon/run.go` (`controller.OpenDB`, `controller.New`) |
| First device node: fabrics, access control, endpoint numbers, lock records, reports | `bridge.db` | by go-fabric, on each change; lock records by `bridgeapi` | no | go-fabric's store schema | `internal/daemon/bridgepart.go`, `bridgeapi/lockrecords.go` |
| Further device nodes | `bridge-<key>.db` each | the same | no | the same | `internal/daemon/registry.go`, `nodes.go` |
| Node registry and tombstones of deleted nodes | `nodes.json` | create, rename, delete; temporary file, sync, rename, directory sync | by hand only | none; older forms are read | `internal/daemon/registry.go` (`registryData`, `removal`) |
| Passcode of the first node, when drawn | `bridge-credentials.json` | once, after its store opened; the same way | a new one is drawn; the fabrics do not need it | none | `internal/daemon/guard.go` (`bridgePasscode`) |
| Fabric label, Wi-Fi credentials, Thread datasets | `server.json` | on a change, the same way | by the user | none | `controllerapi/settings.go` (`settingsStore`) |
| API token | `--token-file`; add-on: `/data/api_token`, a copy in the config folder | first start, or on the user's request | a new one; the clients need it | none | `internal/daemon/guard.go` (`apiToken`), `script/run.sh` |
| Seal key and, during a rotation, the previous one | `--seal-key-file`, outside the storage directory; add-on: config folder, with the mark `/data/sealed` | first sealed start, rotation | no | none | `internal/daemon/sealkey.go`, `script/run.sh` |
| OTA images with `.meta` and `.origin`, staged uploads | `ota/`, `ota/uploads/` | download, upload; temporary file, sync, rename | ledger images by the next check; uploads by the user | the file name | `internal/otastore/otastore.go` |
| Backup snapshots | `<store>.snapshot` | before a hot backup; with `--snapshot-on-stop` at the stop of a daemon that served | from the live store | the store's | `internal/daemon/backup.go` |
| Instance locks | `storage.lock`, `<store>.lock`, `<store>.pid` | start | yes | none | `internal/daemon/storage.go` (`lockStorage`), go-fabric |
| Declared bridged devices and their values | memory; the client has them | each `declare` and `update` | yes, by the client after every start | `/bridge` schema 5 | `bridgeapi/declare.go` |
| How long each key of a device node has not been declared | the node's store, setting `fabricserver.bridge.undeclared` | each running hour, and when a key leaves or comes back | starts anew, which keeps the keys longer | none | `bridgeapi/retention.go` |
| Test nodes, server reports, log ring, subscriptions of `subscribe` | memory | while running | no; they end with the process | none | `controllerapi/testnodes.go`, `cmd_subscribe.go`, `internal/daemon/serverreport.go` |
| Configuration | flags and `FABRIC_SERVER_*`; add-on: `/data/options.json`, written by the Supervisor | by the user | by the user | none | `ParseFlags`, `addon/config.yaml` |

## Supported upgrades

Releases exist from v0.1.0 (2026-10-25) to v0.28.0 (2027-01-01).

| From | To | Way back | Where it is promised |
|---|---|---|---|
| before 0.10.0 | 0.10.0 or later: device stores schema v7 to v12, controller's registry v1 to v3; a fabric label beyond 32 bytes is cut; the API of the add-on needs a token, so the integration's URL changes | only the copy made before | `docs/operations.md`, Hot backup; `docs/addon.md`. Both name 0.9.3 as the start; older ones: not stated |
| before 0.14.0 | controller's registry v3 to v4 | only the copy made before; 0.13 does not read it | `docs/operations.md`, Hot backup |
| before 0.22.0 | device stores v13 | only the copy made before; an older version refuses the store | the same |
| 0.27.0 | 0.28.0: the databases keep their schema; an empty token setting stops the start; one daemon per directory; the add-on's administrator needs Supervisor 2026.10.4 | not stated | `changelog.md` |
| unsealed | sealed | none: a copy from before, or a reset | `docs/operations.md`, Sealing at rest |
| any other pair, versions skipped | not stated | not stated | |

The daemon makes no copy of its own before a store is upgraded; the
documentation asks the user for one.

## Decided by the owner

Decided on 2027-01-01. Where a table on this page says "not stated" on one of
these points, the documentation does not state it yet and this decision counts.

- **Upgrade:** from every release since v0.1.0. Versions may be skipped.
- **Power cut, hard end, full disk:** what was confirmed stays, files stay
  readable, and the service goes on without a person or a restart.
- **A missing or emptied database beside other data of an installation:** the
  daemon goes on with a new identity, warns in the log and in the diagnostic
  report, and has a setting that makes an existing database mandatory
  (`--require-existing-store`).
- **One half does not take the other down.** What can pass is tried again;
  `/health` answers 200 with `degraded` while one half serves.
- **Devices of `/bridge`:** what a device that is no longer declared had is kept
  for 30 days of running; the client's values win; one device that cannot be
  built is refused alone; after two minutes without a client the devices are not
  reachable.
- **A device that is broken or was reset** is removed by an explicit,
  confirmed local removal.

## Dependencies

| Needs | If it is gone at start | If it goes while running | Code |
|---|---|---|---|
| Storage directory, writable | waited for when the reason can pass; else the start ends with an error | a refused change of `server.json` is answered as an error and memory stays as the file; the stores: go-fabric | `await`, `prepareStorage`, `settingsStore.update` |
| Storage directory free of another daemon | the start ends with an error | does not apply | `lockStorage` |
| Readable `server.json`, `nodes.json`, `bridge-credentials.json`, token and key file | a damaged one fails the part that needs it, named in the error; the token and key files, which every part needs, end the start; a missing `server.json` keeps the fabric's label | read at start only | `openSettings`, `openRegistry`, `apiToken` |
| Free API address | waited for, before a store opens | a listener that fails stops the daemon in order, exit 1 | `Run`, `await` |
| First node's UDP port (`--bridge`) | the node is tried again in the background; the controller runs | go-fabric | `internal/daemon/starts.go`, `nodes.go` |
| A further node's UDP port | the same | go-fabric | `nodeRegistry.startAll` |
| Interface of `--primary-interface` | the controller half is tried again; an interface that is only down is taken | go-fabric | `controllerhalf.go` |
| `/bridge` client | a node with fabrics waits two minutes for the first `declare`, then starts without devices | commands and writes of handled clusters are refused at once; after two minutes the devices are not reachable and refuse the rest | `primeBound`, `bridgeapi/presence.go`, `hooks.go` |
| `/ws` client | nothing waits | connection ended after three unanswered pings (30 s apart) or a stalled write | `protocol/conn.go` |
| ESPHome Bluetooth proxies | tried again in the background, the controller runs without Bluetooth until then; a wrong key fails Bluetooth alone | go-fabric `ble/esphome` | `bleCentral` |
| BlueZ adapter, wpa_supplicant (off by default, not in the add-on) | tried again in the background | go-fabric | `adapterCentral`, `noderadio.go` |
| Revocation directory and its files | one that cannot be read stops the start; an invalid file is skipped and logged | read at start only | `internal/daemon/trustfiles.go` |
| Ledger, image server | vendor names come from the snapshot; a failed check is logged | the next check | `internal/daemon/ota.go`, go-fabric `dcl` |
| Supervisor | the pages have no administrator until its version was read; read again in intervals | what was read stays | `supervisorGate` |
| Ingress gateway `172.30.32.1` (add-on) | the pages' listener is tried again until the address is there | the same | `internal/daemon/web.go` |
| Who starts it again | systemd: `Restart=on-failure` after 5 s; container: `--restart unless-stopped` in the documented command; add-on: the Supervisor's watchdog, only when the user turned it on | the same | `deploy/`, `docs/operations.md`, `addon/config.yaml` |

`/health` answers 200 while the controller or a device node serves, `degraded`
with the parts that do not, and 503 when none does and while the daemon stops. A
device that is offline or a node that is pending does not change it. `/livez` on
the pages' listener says only that the pages are served.

## Promises

| Event | What the documentation promises | Where |
|---|---|---|
| Restart | fabrics, groups, nodes, lock codes, OTA consents and endpoint numbers stay; devices connect again | `docs/operations.md`, Files; `docs/protocol.md` |
| Restart with a paired bridge | the ecosystems do not see an empty bridge, as long as the client declares within two minutes | `docs/operations.md`, A device node's start |
| Stop | within 50 s, no part more than half of what is left; the unit, the add-on and the documented container command allow 60 s | `docs/operations.md`, Stopping |
| Crash during a write of a JSON file or an image | no half file; the temporary file is removed at the next start | `docs/operations.md`, Files and OTA |
| Node deletion cut short | the next start finishes it; a newer store of the same key is kept | `docs/operations.md`, Several device nodes |
| `remove_node` cut short by the stop or the client's end | the node stays listed as not available until it is removed again | `docs/protocol.md`, Deliberate differences |
| Commissioning cut short by the stop | the device rolls back and can be commissioned again | `docs/operations.md`, Stopping |
| Hot backup | one consistent copy of each store, all or none; a failed copy fails the add-on's part of the backup | `docs/operations.md`, Hot backup; `addon/DOCS.md` |
| Backup of a stopped add-on | holds the copies written at the stop | `addon/DOCS.md` |
| Restore | starts from the copies; the controllers do not pair again; with sealing the key comes back with the backup | `addon/DOCS.md` |
| Power cut or `SIGKILL` and the stores | not stated | |
| Full or read-only disk | at the start: waited for; while running: not stated | `docs/operations.md` |
| A missing or emptied `fabric-server.db` or `bridge.db` with other state beside it | a new one is begun and reported in the log, `/health` and the pages; refused with `--require-existing-store` | `docs/operations.md`, A missing database |
| Seal rotation that ends between two files | start again with the same flags | `docs/operations.md`, Sealing at rest |
| Lost seal key | the start is refused, nothing is deleted | the same |

## Growth

| What grows with time or use | Limit | Code |
|---|---|---|
| `/ws` connections, connections per source and in all | 32; 64 and 256 | `controllerapi/api.go`, `internal/daemon/listener.go` |
| Requests and answers of one connection | 64 at once, 32 MiB; 16 MiB unread | `protocol/serve.go`, `protocol/conn.go` |
| Devices, keys and state of one device node | 8192 devices, 16 MiB, 256 KiB a device | `bridgeapi/declare.go`, `limits.go` |
| Endpoint numbers and lock records of devices no longer declared | freed by `forget`, after 30 days of running, and beyond 32768 keys the longest undeclared first | `bridgeapi/retention.go` |
| Device nodes | 8 beside the first (`--node-limit`) | `internal/daemon/registry.go` |
| Wi-Fi and Thread entries | 100 | `controllerapi/settings.go` |
| Test nodes | 1000, 128 MiB | `controllerapi/testnodes.go` |
| Uploaded images | 1 GiB in all, removed by hand only | `controllerapi/ota.go` (`DefaultOTAStoredUploads`) |
| Ledger images | removed once no node needs them, by the periodic check only | go-fabric `controller/softwareupdate` |
| Diagnostic reports | 20 of each kind | go-fabric `diagreport`, `internal/daemon/serverreport.go` |
| Log ring | 1000 records; no log file | go-fabric `logring` |
| Stores of deleted or unnamed nodes | never removed when unnamed, logged at every start | `internal/daemon/registry.go` (`unnamedStores`) |
| Size of `fabric-server.db` and the device stores, and of their `-wal` | not stated | go-fabric |

## Checks that already run

| Check | Covers | Does not cover |
|---|---|---|
| `TestAdoptSnapshots`, `TestHotBackupNodes`, `TestHotBackupAllOrNothing`, `TestRunHotBackup`, `TestBackupHook` | snapshots while running and at the stop, adoption at start | a daemon that did not stop in order |
| `TestStoreCrashLeftovers`, `TestSettingsSaveAtomic`, `TestWriteFileAtomic`, `TestUpdateAfterAFailedDirectorySync` | left-over temporary files, a failed save | a full disk, a killed process |
| `TestTombstone…`, `TestStaleTombstone…`, `TestCreateRollback…`, `TestStoresKeptWithoutNodesJSON`, `TestRegistryLoadsWithoutTombstones` | node creation and deletion cut at named steps, older `nodes.json` forms | |
| `internal/daemon/sealkey_test.go` | sealing, rotation, wrong and missing key | `script/run.sh`'s own steps |
| `TestTeardownBudget`, `TestShutdown…`, `TestStopBounded…`, `TestWholeDaemonStalledPeers` | the bounds of a stop, clients that stopped reading | |
| `TestRestartPrimesTheDeclaredDevices`, `TestStoredNodeConnectsAfterRestart`, `TestGroupsSurviveARestart`, `TestOTAConsentSurvivesRestart`, `TestLockRecordsPersist` | what an orderly restart keeps | a hard end |
| `TestNoGoroutineLeakPerClient` in both halves | goroutines per connection | |
| `ci.yml`: race tests, coverage floors, `test-addon`, the add-on image's start and stop | the above on Linux | a Supervisor, real devices |
| `nightly.yml` | the race run on macOS; `test/soak`: goroutines, open files, heap, rows and database size over nine cycles of use, 20 minutes | days of running, real devices |
| `TestUpgrade…` over `internal/daemon/testdata/upgrade` | installations written by v0.2.1, v0.9.3 (killed), v0.13.1 clear and sealed, v0.21.0 and v0.28.0 start, keep identity, nodes, labels, credentials, endpoint numbers and lock codes; sealing and rotation in the updating start | a real device on the old fabric; adoption of a snapshot of an old release |
| `internal/daemon/{starts_internal,parts_run}_test.go` | each part that fails at the start alone, for a passing and a lasting reason | a Supervisor, a real radio |
| `test/addon/run_test.sh` | the add-on's start script with bashio's shell options: token, key and option files cut short, a config folder that refuses writes | the Supervisor itself |

A release whose stores have a new schema gets a fixture of its own
(`README.md`, Development).

## Accepted by decision

| Limit | Where it is recorded |
|---|---|
| no downgrade: the stores upgrade one way | `docs/operations.md`, Hot backup |
| sealing is one way, and a lost key loses the stores | `docs/operations.md`, Sealing at rest |
| the daemon deletes no store it cannot open, and none that `nodes.json` does not name | `docs/operations.md` |
| a part that does not start does not stop the daemon while another can serve | `docs/operations.md` |
| a node starts without its devices after two minutes without a client | `docs/operations.md`, A device node's start |
| uploaded images are left out of the add-on's backup and are never removed automatically | `docs/addon.md`; `docs/operations.md`, OTA |
| test nodes end with the process, as in matterjs-server | `docs/protocol.md` |
| the stores of v0.5.0's `--bridge-node` are not taken over: its further nodes pair again | decided 2027-01-01; `changelog.md`, 0.6.0 |
| the Go client does not connect again by itself: the host decides what it repeats | `client/client.go`, package comment |
| `/health` and the pages name the reason of a failed part with its paths, to whoever may read them | `docs/operations.md` |
| an update store that does not open is not tried again before the next start | `docs/operations.md` |
| scenes, groups and Identify of a bridged device go on without its client | `docs/by_design.md` B47 |

## Slices

Topics are the letters of the method's catalogue.

| # | Slice (event, process) | Files | Topics | Last audit |
|---|---|---|---|---|
| 1 | Upgrade of an installation from an older release, every half | `internal/daemon/{run,registry,guard}.go`, `controllerapi/settings.go`, `changelog.md`, go-fabric's `store` and `controller/client/sqlstore` | A, K | 2027-01-01, `6d83b70` |
| 2 | Backup and restore, hot, stopped and after a crash | `internal/daemon/backup.go`, `addon/config.yaml`, `addon/DOCS.md` | B, C, K | 2027-01-01, `6d83b70` |
| 3 | Killed process, full or read-only disk, damaged or missing files | `internal/daemon/{run,guard,storage,registry}.go`, `controllerapi/settings.go`, `internal/{sealfile,otastore}/`, `bridgeapi/lockrecords.go` | C, I | 2027-01-01, `6d83b70` |
| 4 | Start that fails and stop that takes long, the daemon | `internal/daemon/{run,teardown,nodes,http,web}.go` | D, I, G | 2027-01-01, `6d83b70` |
| 5 | Delivery: update, token, seal key and watchdog, add-on, container, unit | `script/run.sh`, `addon/`, `deploy/` | J, D, A | 2027-01-01, `6d83b70` |
| 6 | Device nodes: client gone, node created, erased, deleted, restarted | `internal/daemon/{nodes,registry,noderadio}.go`, `bridgeapi/` | D, E, G, K | 2027-01-01, `6d83b70` |
| 7 | Controller half: devices, network, ledger and proxies lost and back | `controllerapi/` without the camera, `internal/daemon/{ota,refresh,timesync,threaddiag,ingress}.go` | E, G, K | 2027-01-01, `6d83b70` |
| 8 | Commissioning, removal and firmware update cut short | `controllerapi/{cmd_commission,cmd_node,cmd_acl,cmd_group,cmd_ota,ota,ota_upload}.go` | C, D, K | 2027-01-01, `6d83b70` |
| 9 | Months of running and ten times the load | `protocol/`, `controllerapi/{cache,events,testnodes,cmd_subscribe,cmd_atomic}.go`, `bridgeapi/`, `internal/daemon/{listener,serverreport}.go` | F, G, H | 2027-01-01, `6d83b70` |
| 10 | Camera sessions after a lost client, camera or server | `controllerapi/{cmd_camera,camera_events,camera_wire,provider_payload}.go` | E, F, G | 2027-01-01, `6d83b70` |
| 11 | Go client and example host | `client/`, `examples/` | E, F, G | 2027-01-01, `6d83b70` |
