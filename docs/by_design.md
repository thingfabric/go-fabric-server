# Deliberate differences

Each entry is a difference from matterjs-server's wire behaviour (the
controller half, `/ws`) or a design rule of the bridge half (`/bridge`)
that a reader could take for a defect. A matterjs-server path is read from
its repository root at `8e5c5ea4` (1.6.2). A gap that is not deliberate is
no entry here.

## Controller half

**B1 — `ping_node` is a Matter read.** Each address of the node is
probed with go-fabric's `client.Node.PingAddress` — an empty read over the
held session sent to that address, nothing migrated (go-fabric
`controller/client/ping.go:32-51` at `8feaa508`) — not with ICMP echoes:
the daemon runs non-root in a distroless image, without the raw sockets an
echo needs. matterjs-server runs the system `ping` (on macOS `ping6` for IPv6) per address
(`packages/ws-controller/src/controller/ControllerCommandHandler.ts:2748-2787`,
`pingIp` in `packages/ws-controller/src/util/network.ts:19-37`), whatever
Matter session it holds. So that a node without a session is not reported
unreachable for that alone, this server falls back to the session-opening
`DataModelRevision` read, whose one outcome answers every address — the
rule go-fabric-ui's ping follows too.

**B2 — a missing `node_id` is `InvalidArguments` for every command.** A
missing or non-numeric `node_id` answers error 8 everywhere; in
matterjs-server the commands that hand it straight to the Matter
conversion, `get_node` and `ping_node` among them, answer error 0
(`docs/websockets_api.md:2634-2639`). python-matter-server's argument check
is the contract Home Assistant was written against, and one rule for every
command is the smaller surface.

**B3 — a `node_id` that can never name a node is `NodeNotExists`.** A group,
CAT or reserved node id answers error 5, as python-matter-server does,
where matterjs-server answers error 8 naming the class
(`docs/websockets_api.md:2640-2650`): the node id classes are go-fabric's
to name, and the server has no table of them. `device_command` and
`write_attribute` are the exception: they take a group, so they have to tell
the ids apart, and answer error 8 for one that names neither a node nor a
group, without naming its class. The layout of a group's id is the one class the
server states itself (`groupOf`), since go-fabric exports no function for it.

**B4 — path ids are checked by width.** Endpoints up to 0xFFFE, clusters
and elements up to 0xFFFFFFFE are accepted; matterjs-server refuses a number
outside matter.js's range for its kind (`docs/websockets_api.md:2444-2445`).
The ranges are Matter knowledge the server does not keep; the node answers
an id it does not have.

**B5 — name-based structs carry the property name only.** Command responses
and event data key a struct member by its matter.js property name;
matterjs-server writes chip's field name, which keeps acronyms, and beside it
the property name where the two differ
(`packages/ws-controller/src/server/Converters.ts:492-496`,
`packages/ws-client/src/wire-naming.ts`): chip's names are not in
go-fabric's snapshot, and one name per member is what a client matches.

**B6 — `write_attribute` waits for the device's report.** The node data
changes with the device's next report, never when the write is answered.
matterjs-server does so for a wildcard or timed write and updates its node
data at once after a write to one endpoint without a timed timeout
(`docs/websockets_api.md:622-624`): the device decides what it stored, and
the report is its word.

**B7 — closed.** `get_all_credentials`' Thread entries carry
`networkName` and `extPanId` (go-fabric's `thread.DecodeDatasetHex`), as
matterjs-server's do.

**B8 — closed.** `set_default_fabric_label` is pushed to the
connected nodes (`client.Registry.SetFabricLabel`).

**B9 — `get_matter_fabrics` carries no `vendor_name`.** The entries name
the vendor id only (`vendor_name` is optional,
`packages/ws-client/src/models/model.ts:1882-1888`): a name needs the vendor table, which this server
reads from the DCL on `get_vendor_names` only, not on every fabric listing.

**B10 — closed.** `get_vendor_names` answers the vendors of
go-fabric's embedded ledger snapshot with the live ledger's over them.

**B14 — `enable_auto_subscription` persists.** The choice is kept in the
node's settings across a restart (go-fabric `controller/client/node.go`,
`SetAutoSubscribe`); matterjs-server keeps it until its next start
(`packages/ws-controller/src/controller/ControllerCommandHandler.ts:2967-3049`,
`setAutoSubscription`). The facade has one switch and stores it, so a node a
client chose to read itself stays without the server's subscription after a
restart with `--disable-auto-subscription`. A start without the flag switches
every node on, as matterjs-server's does
(`packages/ws-controller/src/controller/restoredPeers.ts:98-116`).

**B15 — `set_thread_dataset` reads the dataset.** A dataset must be hex
and MeshCoP TLVs (go-fabric `thread.DecodeDatasetHex`); matterjs-server
checks the hex only
(`packages/ws-controller/src/server/WebSocketControllerHandler.ts:2373-2392`):
a dataset no device can join fails at commissioning time otherwise, far
from its cause.

**B16 — `commission_on_network` stops at a refused attestation.** With
`ip_addr` the server commissions at that address first, port 5540, and
searches when no device was commissioned there, as matterjs-server does
(`packages/ws-controller/src/controller/ControllerCommandHandler.ts:2539-2589`).
matterjs-server searches after every such failure, a refused attestation
included, and answers `attestation-rejected` all the same when the search
commissions no device, whatever the search's own error
(`packages/ws-controller/src/controller/ControllerCommandHandler.ts:2522`,
`:2597`); this server answers it at once.

**B17 — `discover` answers what a device announced.** Absent TXT keys are
absent; matterjs-server fills them with `""`, `0` or `-1`
(`packages/ws-controller/src/controller/ControllerCommandHandler.ts:2622-2673`): a default of its own would read
as an announced value, and every key of the python client's
`CommissionableNodeData` has a default
(`python_client/matter_server/common/models.py:257-278`).

**B18 — a 4-byte float is its shortest decimal.** A TLV float32 renders
as the shortest decimal that reads back as that float (`0.1`,
go-fabric `client.DecodeJSON`); matterjs-server prints the double
expansion of the JavaScript number matter.js decodes it into
(`0.10000000149011612`): the shorter form is the device's value, and a
client parses both to the same float32.

**B19 — `get_network_topology` adds `ip_addresses`.** A commissioned
`matter` node carries the node's known addresses; matterjs-server's node
has none (`python_client/matter_server/common/models.py:319-348`): the topology page is where an operator looks
for an address, and an old client ignores the key. An imported test node
carries none: go-fabric's graph holds addresses as `netip.Addr`, which the
placeholders matterjs-server answers for a test node
(`packages/ws-controller/src/controller/TestNodeCommandHandler.ts:238-240`) are not.

**B20 — BLE commissioning needs a reason to use BLE.** With an adapter,
`commission_with_code` takes BLE only when the code does not rule it out
(a QR code without the BLE capability does) and a stored Wi-Fi or Thread
credential can put the device on its network; matterjs-server takes BLE
whenever it is enabled and `network_only` is false
(`packages/ws-controller/src/controller/ControllerCommandHandler.ts:2507-2510`): go-fabric's BLE route requires a
network to provision (`controller.PairOptions.BLE`), and a device already
on the network is found over DNS-SD.

**B21 — `open_commissioning_window`'s `timeout` is at most 65535.** Above
it the command is `InvalidArguments`; matterjs-server sets no maximum and
leaves the error to matter.js
(`packages/ws-controller/src/server/WebSocketControllerHandler.ts:2516-2531`):
the command's field is 16 bits (go-fabric `client.Node.OpenCommissioningWindow`).

**B22 — `--bluetooth-proxy` is ESPHome's API, and one BLE backend.** The
daemon reaches ESPHome Bluetooth proxies itself over their native API
(go-fabric `ble/esphome`); matterjs-server's `--ble-proxy` instead opens a
`/ble` WebSocket a remote BLE client connects to
(`docs/ble-proxy-protocol.md`), which this server does not serve, so
`server_info.ble_proxy_enabled` stays false while `bluetooth_enabled` is
true with either backend, two separate members in matterjs-server as well
(`packages/ws-controller/src/server/WebSocketControllerHandler.ts:1187-1188`).
`--bluetooth-proxy` with `--bluetooth-adapter` is a start-up error where
matterjs-server warns and takes `--ble-proxy`
(`packages/matter-server/src/MatterServer.ts:85-90`): the two flags name
different mechanisms, and here the operator chooses one.

**B28 — attestation stays strict with `--enable-test-net-dcl`.** A
Certification Declaration whose VendorID or ProductID cannot be checked
against the device's, because the device did not report them, refuses the
commissioning also when the test-net DCL is on. matterjs-server accepts that
mismatch in test-net mode, and its refusal names the option only when every
finding that refuses is one the option accepts (`isTestNetAcceptedError` and
`attestationRefusalOf`,
`packages/ws-controller/src/controller/ControllerCommandHandler.ts:360-394`):
attestation is a security path, and here the test-net option adds a second
ledger and leaves the checks as they are. This server's refusal lists every finding that
refuses, and names the option only when all of them are test certificates:
beside any other finding the option would not get the device accepted.

**B29 — a fabric-scoped list's value is checked fail-closed, before it is
encoded.** The write's fabric pass refuses (`135`, or `InvalidArguments`
for a wildcard endpoint) what it cannot read as a list of entry objects
and a FabricIndex it cannot read as an index — besides a number, the
decimal or `0x` hex string and the object key in any base that go-fabric's
JSON encoder would send as tag 254. matterjs-server checks only the
FabricIndex its converter produced (`ourFabricEntriesOf`,
`packages/ws-controller/src/controller/ControllerCommandHandler.ts:417-441`) and leaves another
shape to the write, which answers its own status; and it converts the
value first (`:1797`), so a value its converter rejects — the converter
throws only where `BigInt()` or `Bytes.fromBase64` does
(`packages/ws-controller/src/server/Converters.ts:86-128`, `:135-178`) — answers that error where this
server answers the refusal. go-fabric's encoder takes no `null` for a
FabricIndex, so the pass must run first; a FabricIndex it would send and
the pass could not check is the case to exclude, and either answer sends
nothing.

**B30 — a stored Thread dataset says which one it is.** The Thread entries
of `get_all_credentials` add `channel`, `panId`, `activeTimestamp`,
`activeTimestampSeconds`, `unreadable` and `damaged` to matterjs-server's `id`,
`networkName` and `extPanId` (clone `WebSocketControllerHandler.ts:2450-2469`),
and `set_thread_dataset` answers `{warning}` instead of `{}` (clone
`WebSocketControllerHandler.ts:2373-2392`) when a dataset known until then is
a newer one of the same network. A network that moved to another channel
keeps its name and Extended PAN ID, so those two do not tell a stale dataset
from the current one, and a device commissioned with the stale one may form
a network of its own. Both are additions an old client ignores: the python
client returns the entries as a plain dict (clone
`python_client/matter_server/client/client.py:333-336`) and drops the answer
of `set_thread_dataset` (clone
`python_client/matter_server/client/client.py:302-309`), as matterjs-server's
own `ws-client` does (clone `packages/ws-client/src/client.ts:400-405`). A
damaged entry, one that decodes but is not well formed, leaves out the
`networkName` and `extPanId` matterjs-server would answer: they may hold
bytes of a key. The warning never refuses: the server cannot know which dataset
the border routers run. The network key and the PSKc are in no answer.

**B31 — links between devices are on the pages, not on `/ws`.** A link is a
Binding on one device and an access-control entry on another, written as one
operation. The controller pages have it through go-fabric's `controller/link`;
`/ws` keeps the two commands matterjs-server has for the halves,
`set_node_binding` and `set_acl_entry`, and no third one that only this server
would answer. A client sees a link made on the pages as changed attributes of
the two devices.

**B32 — the files of `--revocation-sets-dir` and `--certificates-dir` stay,
and a revocation directory or set that cannot be read stops the start.**
matterjs-server deletes a certificate file once it is imported
(`packages/matter-server/src/certificates.ts:94-98`), because its store keeps
the certificate; go-fabric's trust store keeps what a host adds in memory
only, so this server reads both directories at every start and changes
nothing in them. The directory is then the one place that says what is
trusted: removing a file removes the trust, and a read-only mount works. Both
are read before the controller exists, so no commissioning runs without them;
matterjs-server's import of certificates is not awaited
(`packages/matter-server/src/MatterServer.ts:204-211`). For a missing
revocation directory matterjs-server logs an error and starts
(`packages/matter-server/src/revocation-sets.ts:35-39`); here the sets are the
only revocation source, and a mistyped path or a file
the server may not read would switch the check off unnoticed. A missing certificates directory is a warning in both: without it
the server trusts less.

**B33 — clusters outside the Matter model are known without a flag.** The controller half registers every
definition of `cluster/custom` and go-fabric's UnitTesting
(`controllerapi.RegisterClusters`): a controller cannot know its devices in advance, every id but the draft electrical
measurement cluster's begins with a vendor's, so none takes the place of
another cluster, and UnitTesting behind a flag would make the certification
suite pass in one mode only. matterjs-server registers its own without a flag
as well (`packages/custom-clusters/src/register.ts:13-16`). `/bridge` declares none of them, for
go-fabric has no server for one.

**B34 — the group keys come from commands, not from a file.** `set_group`,
`remove_group` and `get_groups` are this server's own. matterjs-server has no
command to provision a group key (`docs/websockets_api.md:1003-1005`); it reads
the keys from a file at the start, for certification runs only and to be
removed again (`packages/ws-controller/src/controller/certContext.ts:7-8`). A
client that makes devices members of a group writes the key to them at run
time and has to give it to the controller at the same moment, and go-fabric
keeps it with the fabric. The certification runs' wrapper (`test/cert/dut`)
reads the file and applies it through the same commands, so the server has one
way in.

**B35 — `basic` opens a basic window, not `option`.** `open_commissioning_window`
has an argument `option`, which matterjs-server does not read: its window is
always an enhanced one
(`packages/ws-controller/src/server/WebSocketControllerHandler.ts:2516-2531`).
Its values are numbered in two ways: matterjs-server's model describes 0 as
enhanced and 1 as basic (`packages/ws-client/src/models/model.ts:1086-1090`); in
connectedhomeip's Python controller 0 is the device's original code and 1 a
random one
(`src/controller/python/matter/ChipDeviceCtrl.py:1427-1430` at `2167b72585a`).
matterjs-server's python client sends 1 unless told otherwise
(`python_client/matter_server/client/client.py:437-444`), and Home Assistant
names the node only (`api.py:295` at core 2026.12.0), so each of its calls carries `option: 1`.
Reading that as the model does would open a window without codes for Home
Assistant. This server therefore ignores `option` as matterjs-server does and has
an argument of its own, `basic`. The answer to it has no codes: the
node's own code is not known here, and a kept one stays off `/ws`
([protocol.md](protocol.md#extensions)).

**B36 — a node's certificate is renewed by command, never unasked.**
`update_operational_certificate` replaces the operational certificate of a node
(go-fabric `client.Registry.UpdateOperationalCertificate`); matterjs-server at
`8e5c5ea4` has no such command. The server has no schedule for it: the
certificates it issues are valid until ten years after their issue
(go-fabric `controller/ca/ca.go:42-43` at v0.50.0), as matter.js's are
(`packages/protocol/src/certificate/CertificateAuthority.ts:304-305` at
`2fc8945be`), and matter.js does not renew a node's by itself either. The
command is for the case an operator knows of, such as a key that may have
leaked.

**B37 — a vendor cluster's definition states what its source states.** The
definitions of `cluster/custom` are generated from matterjs-server's package
`custom-clusters` ([custom clusters](custom-clusters.md)), which knows more
about some of them than it states in the model it builds. Three things follow.
Values the source types as a plain `enum8` or `uint8` have no names here: it
has their names as TypeScript constants beside the model, and none is copied
by hand. The source's comments, observations on single firmware versions among
them, are not taken over; a definition names its lines instead. A request out
of its constraints is refused by the definition's decoder and not before it is
sent, for the controller holds no request to its model, those of the standard
clusters included; the device answers it. The parity tests of `cluster/custom`
are written accordingly.

**B38 — the nodes get a time zone only when `--time-zone` names one.**
matterjs-server's `--enable-time-sync` sends the zone of its host
(`packages/ws-controller/src/controller/timeSyncCommands.ts:75`,
`packages/ws-controller/src/util/hostTimeZone.ts:47-50`), and UTC where the host
states none. Here `--enable-time-sync` vouches for the clock alone. A zone set at a
node replaces the one it has, another administrator's too, and a process does
not know whether its host's zone is where the devices are: a container's is UTC
unless somebody set it. UTC itself is right on any host, so it needs no second
word.

**B39 — Thread diagnostics are asked for only with `--thread-diagnostics`, and
over REST alone.** matterjs-server collects them unless
`--disable-thread-diagnostics` says no
(`packages/matter-server/src/cli.ts:357-366` at `8e5c5ea4`). It sends requests to
every border router the network announces, devices the operator of this server
need not own, so here the operator turns them on. Off, the answers are the ones
matterjs-server gives with its feature off, `null` and the empty list, but the
border routers are listed all the same, for that costs no request. go-fabric has
no MeshCoP client, by its own decision, so a dataset stored with
`set_thread_dataset` opens no way to a network's diagnostics. A network none of
whose border routers has the REST API is `no_source` on the wire and not
`no_credentials`, which would tell the user to store a dataset.

**B40 — with `--disable-auto-subscription` a node switched on is kept up to
date.** matterjs-server then polls no node and gives none the time, also not one
whose subscription a client switched on
(`packages/ws-controller/src/controller/ControllerCommandHandler.ts:628-634` at
`8e5c5ea4`), so that the client alone decides what is sent. Here the choice is
the node's: `enable_auto_subscription` hands it to the server, which then reads
what it does not report ([operations](operations.md#values-a-device-does-not-report))
and, with `--enable-time-sync`, gives it the time; a node without the server's
subscription gets neither. go-fabric asks the node's own setting for both, and
the setting outlives a restart (B14).

**B41 — a session opened with `send_webrtc_provider_command` or
`device_command` ends with the connection that opened it.** matterjs-server
ends the sessions of `camera_start_stream` when their connection closes
(`packages/ws-controller/src/server/WebSocketControllerHandler.ts:810-812` at
`8e5c5ea4`); one opened on the raw route registers nothing with its camera
subsystem (`docs/websockets_api.md:2367-2369`), so it runs on in the camera and
holds its stream there after the client that opened it left. Here the server
remembers which connection sent the `ProvideOffer` (without a session id) or
the `SolicitOffer`, on either command, and sends the camera an `EndSession`
when that connection closes. An offer still unanswered then is waited for up to
ten seconds, since only the answer names the session to end; that goes for the
offer of a `camera_start_stream` too. An `EndSession` that fails is tried again
after the camera's next reports, three times at most and 30 seconds apart, as
go-fabric does for a `camera_start_stream`
(`controller/camera/service.go:543-547` at v0.52.0); without the server's
subscription to the camera there are no reports and no further try. Everything else
about such a session stays as there: it has no owner, its signals go to every
connection opted in, any client can answer, signal for and stop it, and its end
is a `camera_session_ended` to the connections that hear those. A new offer in
an open session does not move it to another connection. A client that hands a
session over to another one keeps its own connection open for as long as the
session is to last.

**B42 — `remove_matter_fabric` fails when the node refuses the removal.** A
node answers `RemoveFabric` with a `NOCResponse`, whose status says whether the
fabric is gone; the command itself succeeds either way. matterjs-server does not
look at it and answers `{}`
(`packages/ws-controller/src/server/WebSocketControllerHandler.ts:2593-2600`,
`packages/ws-controller/src/controller/ControllerCommandHandler.ts:2904-2906` at
`8e5c5ea4`), so a client that takes an access away from another controller is
told that it is gone while it stands. Here a status other than `Ok` is
`UnknownError` (0), the details naming it and the node's own text; an answer
that is no `NOCResponse` is one too. The status is in the details only: the
`status` member of an error is an interaction status, and this is none.

**B43 — for a client that is far behind, a node's `attribute_updated` frames
become one `node_updated`.** matterjs-server keeps one waiting frame per
attribute path and bounds only the others, since the paths are those of a finite
data model (`packages/ws-controller/src/server/WebSocketConnection.ts:229-232`
at `8e5c5ea4`). A device states its own paths, though, in its attribute lists,
and can state new ones for as long as it runs. Here an outbox above its cap
turns the waiting frames of a node that has more than its share of the cap (20)
into one `node_updated` with the node's newest data, before any event of another
node is dropped for them; if that is not enough, those of the other nodes
follow. A client that keeps the node data, as the Home Assistant integration
does, ends with the same values. Frames under other keys a device or the network
chooses, one per Thread network, end the connection above the cap, as node and
endpoint changes do.

**B44 — the search of a commissioning ends with the client that asked for
it.** matterjs-server does not tie a commissioning to its connection: on a
close it releases the connection's subscriptions and camera sessions
(`packages/ws-controller/src/server/WebSocketControllerHandler.ts:800-818` at
`8e5c5ea4`), and the search goes on until its time is up, which
`discovery_timeout_s` sets as high as 48 hours. A device that shows up then is
commissioned with nobody waiting for it. Here the search and the attempts on the
passcode end with the connection. Once a device took the passcode the
commissioning goes on, since one ended half-way leaves the device to wait for
its fail-safe.

## Bridge half

**B11 — one bridge client at a time, per node.** A second connection to
one node's `/bridge/<key>` (or `/bridge`) gets an error frame
(error 200) and the close status 4409: two authors
of a node's topology would undo each other's declarations; a reconnecting
host is served once the old connection is gone. Clients of different nodes
do not exclude each other.

**B12 — writes and commands reach the host only on opt-in.** Without
`handle_writes`/`handle_commands` the kit applies a write and answers a
command from its state, and the host sees `changed`: a host that only mirrors
state would otherwise have to answer every controller request in time, and
a host that is slow would make every command fail. A host that
opted in and misses a deadline is not asked for a while (protocol.md, *Writes
and commands the host answers*): a command handed on after its controller gave
up would move a device nobody expects to move.

**B47 — devices without a client are not reachable.** The server holds the state
of a host's devices and could go on answering for them. It does for 2 minutes,
which spans a restart of the host; then every device is served as not reachable
and its commands and writes fail, also those the host did not opt into: a
controller told Success where nothing switches is worse off than one told
FAILURE. A write of the value an attribute already has changes nothing and still
succeeds. NodeLabel, Identify, group membership, scenes and bindings are mounted
by go-fabric beside the device's servers (`endpoint/materialize.go:88-92`,
`:170-177`, `:213-218` at v0.52.0) and go on, so a recalled scene can still change
served values where go-fabric applies them itself
(`cluster/core/scenes_attributes.go:418-423` at v0.52.0); the host's next
declaration puts them right.

**B45 — a lock's PIN codes are the server's to check.** A command in
`handle_commands` is the host's whole, go-fabric's checks for it included
(go-fabric `cluster/specserver/typed.go`, `CommandRegistrar`). The four DoorLock
commands that move the bolt are not handed over so: a lock that tells its
controllers it requires a PIN code would otherwise open without one whenever a
host forgot the check. The host is the lock's actuator instead
(`doorlockdef.StateSource`), asked after the server's authorization, and does not
get the code. A host that checked codes itself lets the controllers store them in
the server, or declares a lock that requires none (protocol.md, *A lock*).
The server keeps them in the node's store (`doorlockdef.AuthStore`), for as long
as the declaration keeps the key: a lock that forgot its codes at each restart
would refuse its users. Where go-fabric refuses a lock whose stored records do
not decrypt (`cluster/lock/doorlock_server.go`, `takeRecords`), the lock here is
served without any, since a declaration is applied whole and one damaged record
would take every other device off the network.

**B46 — what a client stores with the server is bounded.** matterjs-server keeps
every Wi-Fi and Thread credential it is given, of any length and number
(`packages/ws-controller/src/server/ConfigStorage.ts:266-307` at `8e5c5ea4`).
Here a value no node could take, an SSID over 32 bytes, a password over 64 or a
dataset over 254, is `InvalidArguments` when it is stored and not when a device
is commissioned with it, and there are at most 100 entries of a kind with an id
of at most 64 bytes, for every change writes the settings file whole. Uploaded
OTA images may take 1 GiB in all: nothing removes them by itself, and they lie
on the disk of the databases. What was stored before stays usable.

**B13 — a declaration is the whole topology.** `declare` replaces the
topology: a key the document no longer names is removed, so a host that
restarts declares what it has and needs no second command for what it no
longer has; an unchanged device is left in place, so its subscriptions and
endpoint stay, and takes the values the document states: after a pause only the
host knows what its devices are, and a lamp switched off meanwhile must not stay
on for the controllers. What the node keeps of a key — its endpoint number, a lock's
codes — is not the document's to delete: a host that declares before its
devices are loaded looks like one that lost them, and a deleted number or code
does not come back. It is kept for 30 days of the daemon's running time
(protocol.md, *What stays of a device that is no longer declared*), which
bounds it, and freed at once only by `forget`. One device the half cannot build
does not take the others with it: it is refused in its own entry, and one that
is served stays as it was.

**B23 — a device node's key is its registry name.** The `--bridge-*`
node is `default`, a registry node's key is allocated once from its label
when the pages create it and kept in `nodes.json`
(`internal/daemon/registry.go` `allocKey`), not an id derived from its
store (issues #34, #42): the key is known before the
node starts, the pages' routes (`/nodes/<key>`, go-fabric-ui
`NodeEntry.Key`, "stable across restarts") and `/bridge/<key>` name it,
it survives a factory reset of the store, and it names the store file
(`bridge-<key>.db`), so a rename changes the label only — the one identity
the registry can hold steady.

**B24 — the radio and Wi-Fi are the first node's only.**
`--bridge-bluetooth-adapter` and `--bridge-wifi-interface` give their
ports to the `--bridge-*` node (`internal/daemon/noderadio.go`
`nodeRadio.apply`, key `default`); the registry's nodes are built without
them and the registry has no field for them: one
adapter advertises one node at a time (go-fabric `ble/bluez`
`ErrServing`, a second registration while one stands), one Wi-Fi interface joins
one network, and a node the pages create is a further bridge on the
host's network, not a device that leaves the box. matterjs-server's server
has no device-side BLE at all.

**B25 — the node's radio is the standalone daemon's.** The Home Assistant
add-on has no option for `--bridge-bluetooth-adapter` or
`--bridge-wifi-interface`, no `host_dbus`, and `script/run.sh` passes
neither: the add-on's host already has a network,
so the node is reached over IP, and the add-on keeps no system-bus access
(`addon/config.yaml`), which both ports would need (go-fabric
`docs/guides/operations.md` §BLE commissioning, §Wi-Fi provisioning).

**B26 — one adapter in both roles is refused.** With `--controller`,
`--bridge-bluetooth-adapter` and `--bluetooth-adapter` naming the same
adapter after normalisation (`0` is `hci0`) stop the start (without it the
central is never opened), naming both flags (`checkNodeRadio`): the node's GATT peripheral and the controller's central on
one BlueZ adapter at once are not proven by go-fabric's tests or by
a test on hardware, so the daemon refuses it until they are; there is
no override.

**B27 — no radio with the public test passcode.** `--bridge-bluetooth-adapter`
with `--bridge-passcode 20202021`, the passcode of the examples of
connectedhomeip and matter.js, stops the start, naming both flags
(`checkNodeRadio`): on the radio the node is reachable by anyone in Bluetooth
range while it has no fabric, and PASE with a published passcode is no
protection. There is no override; the Wi-Fi flag alone is not refused. The
host's network is not trusted either, so `20202021` is no default: the
default node's passcode is drawn once with go-fabric's
`node.NewCommissioningCredentials` and kept in `bridge-credentials.json`
beside the store, as registry nodes keep theirs in `nodes.json`;
`--bridge-passcode` overrides it, and `20202021` given over IP logs
`fabricserver.bridge.public_passcode`. The pages' admin sees the pairing
codes.
