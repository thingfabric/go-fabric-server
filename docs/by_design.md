# Deliberate differences

Each entry is a difference from matterjs-server's wire behaviour (the
controller half, `/ws`) or a design rule of the bridge half (`/bridge`)
that a reader could take for a defect. Citations: the read map
`notes/reads/read-v8-matterjs-server.md` ("map *line*") and the
matterjs-server clone at `8ceddf9a` ("clone *file:line*"). A gap that is
not deliberate is a question in a bundle report, not an entry here.

## Controller half

**B1 — `ping_node` is a Matter read.** Each address of the node is
probed with go-fabric's `client.Node.PingAddress` — an empty read over the
held session sent to that address, nothing migrated (go-fabric
`controller/client/ping.go:32-51` at `8feaa508`) — not with ICMP echoes
(clone `packages/ws-controller/src/controller/ControllerCommandHandler.ts:2748-2787`;
map 1795-1806): the daemon runs non-root in a distroless image, without the
raw sockets an echo needs. matterjs-server's `pingIp` is that ICMP echo
(the system `ping`/`ping6`, `packages/ws-controller/src/util/network.ts:19-37`),
independent of any Matter session (`getNodeIpAddresses(nodeId, false)` →
`pingIp(ip, 10, attempts)` per IP at clone `8ceddf9a`), so a node without a
session falls back to the session-opening `DataModelRevision` read, whose
one outcome answers every address, instead of answering unreachable — the
rule go-fabric-ui's ping follows too.

**B2 — a missing `node_id` is `InvalidArguments` for every command.** A
missing or non-numeric `node_id` answers error 8 everywhere; matterjs-server
answers `UnknownError` for some node-targeted commands (map 4196-4201).
python-matter-server's argument check is the contract Home Assistant was
written against, and one rule for every command is the smaller surface.

**B3 — a `node_id` that can never name a node is `NodeNotExists`.** A group,
CAT or reserved node id answers error 5, not error 8 (map 4202-4211): the
node id classes are go-fabric's to name, and the server has no table of
them.

**B4 — path ids are checked by width.** Endpoints up to 0xFFFE, clusters
and elements up to 0xFFFFFFFE are accepted, not checked against matter.js's
id classes (map 2382-2383): the classes are Matter knowledge the server
does not keep; the node answers an id it does not have.

**B5 — name-based structs carry the property name only.** Command responses
and event data key a struct member by its matter.js property name;
matterjs-server also writes chip's acronym-preserving alias where it differs
(map 2504-2516, `wire-naming.ts`): the alias table is not in go-fabric's
snapshot, and one name per member is what a client matches.

**B6 — `write_attribute` waits for the device's report.** The node data
changes with the device's next report, not when the write is answered
(clone `docs/websockets_api.md:622-624`): the device decides what it
stored, and the report is its word.

**B7 — retired in S3.** `get_all_credentials`' Thread entries carry
`networkName` and `extPanId` again (go-fabric's `controller/thread`
dataset codec).

**B8 — retired in S3.** `set_default_fabric_label` is pushed to the
connected nodes (`client.Registry.SetFabricLabel`).

**B9 — `get_matter_fabrics` carries no `vendor_name`.** The entries name
the vendor id only (clone `packages/ws-client/src/models/model.ts:1882-1888`,
`vendor_name` optional): a name needs the vendor table, which this server
reads from the DCL on `get_vendor_names` only, not on every fabric listing.

**B10 — retired in S3.** `get_vendor_names` answers the vendors of
go-fabric's embedded ledger snapshot with the live ledger's over them, as
matterjs-server merges its static table under the DCL's.

**B14 — `enable_auto_subscription` persists.** The choice is kept in the
node's settings across a restart (go-fabric `controller/client/node.go`,
`SetAutoSubscribe`); matterjs-server keeps it in memory only (clone
`ControllerCommandHandler.ts:2969`, "not kept across a restart", the
docblock of `:2975-3049`): the
facade has one switch, and a server that forgets what a client switched
off would resubscribe a node the client chose to read itself.

**B15 — `set_thread_dataset` reads the dataset.** A dataset must be hex
and MeshCoP TLVs (go-fabric `controller/thread.DecodeDatasetHex`, the port
of matter.js `OperationalDataset.ts`); matterjs-server checks the hex only
(clone `WebSocketControllerHandler.ts:2255-2282`): a dataset no device can
join fails at commissioning time otherwise, far from its cause.

**B16 — `commission_on_network`'s `ip_addr` prefers, it does not dial.**
The server searches DNS-SD for the device of the filter that announces the
address and, when the filter's device answers without it, commissions
that device once a later 2-second round finds it again (a round that
finds nothing searches on; at the window's end the first answer is taken);
an IPv6 link-local address (fe80::/10) is ignored, as matterjs-server
ignores one whose string starts with `fe80`
(`WebSocketControllerHandler.ts:1403-1404` at `8ceddf9a`). matterjs-server
commissions at the address first and falls back to discovery (clone
`ControllerCommandHandler.ts:2539-2582`): go-fabric's registry commissions
a discovered device (`Registry.ForDevice`), and the facade has no
commissioning by bare address.

**B17 — `discover` answers what a device announced.** Absent TXT keys are
absent; matterjs-server fills them with `""`, `0` or `-1` (clone
`ControllerCommandHandler.ts:2622-2672`): a default of its own would read
as an announced value, and every key of the python client's
`CommissionableNodeData` has a default (models.py:257-278).

**B18 — a 4-byte float is its shortest decimal.** A TLV float32 renders
as the shortest decimal that reads back as that float (`0.1`,
go-fabric `client.DecodeJSON`); matterjs-server prints the double
expansion of the JavaScript number matter.js decodes it into
(`0.10000000149011612`): the shorter form is the device's value, and a
client parses both to the same float32.

**B19 — `get_network_topology` adds `ip_addresses`.** A commissioned
`matter` node carries the node's known addresses (brief S3 §3); matterjs-server's node
has none (models.py:319-348): the topology page is where an operator looks
for an address, and an old client ignores the key. An imported test node
carries none: go-fabric's graph holds addresses as `netip.Addr`, which the
placeholders matterjs-server answers for a test node
(`TestNodeCommandHandler.ts:238-251`) are not (brief S §4).

**B20 — BLE commissioning needs a reason to use BLE.** With an adapter,
`commission_with_code` takes BLE only when the code does not rule it out
(a QR code without the BLE capability does) and a stored Wi-Fi or Thread
credential can put the device on its network; matterjs-server takes BLE
whenever it is enabled and `network_only` is false (clone
`ControllerCommandHandler.ts:2447-2602`): go-fabric's BLE route requires a
network to provision (`controller.PairOptions.BLE`), and a device already
on the network is found over DNS-SD.

**B21 — `open_commissioning_window`'s `timeout` is at most 65535.** Above
it the command is `InvalidArguments`; matterjs-server sets no maximum and
leaves the error to matter.js (clone `WebSocketControllerHandler.ts:2398-2412`):
the command's field is 16 bits (go-fabric `client.Node.OpenCommissioningWindow`).

**B22 — `--bluetooth-proxy` is ESPHome's API, and one BLE backend.** The
daemon reaches ESPHome Bluetooth proxies itself over their native API
(go-fabric `ble/esphome`); matterjs-server's `--ble-proxy` instead opens a
`/ble` WebSocket a remote BLE client connects to (read map §4,
`docs/ble-proxy-protocol.md`), which this server does not serve, so
`server_info.ble_proxy_enabled` stays false while `bluetooth_enabled` is
true with either backend (`WebSocketControllerHandler.ts:1180`, `ble.enable`).
`--bluetooth-proxy` with `--bluetooth-adapter` is a start-up error where
matterjs-server warns and prefers `--ble-proxy` (`MatterServer.ts:88-91`):
the two flags name different mechanisms, so neither silently wins.

**B28 — attestation stays strict with `--enable-test-net-dcl`.** A
Certification Declaration whose VendorID or ProductID cannot be checked
against the device's, because the device did not report them, refuses the
commissioning also when the test-net DCL is on (owner decision
2026-12-16). matterjs-server 1.6.1 accepts that mismatch in test-net mode
and names the option in its refusal hint only when every refusing finding
is one the option accepts (`isTestNetAcceptedError` and
`attestationRefusalOf`, clone `ControllerCommandHandler.ts:359-393` at
`8ceddf9a`): attestation is a security path, and the test-net option
opens a second ledger, not a weaker check.

**B29 — a fabric-scoped list's value is checked fail-closed, before it is
encoded.** The write's fabric pass refuses (`135`, or `InvalidArguments`
for a wildcard endpoint) what it cannot read as a list of entry objects
and a FabricIndex it cannot read as an index — besides a number, the
decimal or `0x` hex string and the object key in any base that go-fabric's
JSON encoder would send as tag 254. matterjs-server checks only the
FabricIndex its converter produced (`ourFabricEntriesOf`, clone
`ControllerCommandHandler.ts:416-440` at `8ceddf9a`) and leaves another
shape to the write, which answers its own status; and it converts the
value first (`:1797`), so a value its converter rejects — the converter
throws only where `BigInt()` or `Bytes.fromBase64` does
(`Converters.ts:86-128`, `:135-178`) — answers that error where this
server answers the refusal. go-fabric's encoder takes no `null` for a
FabricIndex, so the pass must run first; a FabricIndex it would send and
the pass could not check is the case to exclude, and either answer sends
nothing.

**B30 — a stored Thread dataset says which one it is.** The Thread entries
of `get_all_credentials` add `channel`, `panId`, `activeTimestamp`,
`activeTimestampSeconds`, `unreadable` and `damaged` to matterjs-server's `id`,
`networkName` and `extPanId` (clone `WebSocketControllerHandler.ts:2332-2351`),
and `set_thread_dataset` answers `{warning}` instead of `{}` (clone
`WebSocketControllerHandler.ts:2255-2274`) when a dataset known until then is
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

## Bridge half

**B11 — one bridge client at a time, per node.** A second connection to
one node's `/bridge/<key>` (or `/bridge`) gets an error frame naming the
holder (error 200) and the close status 4409 (brief S2 §1.1): two authors
of a node's topology would undo each other's declarations; a reconnecting
host is served once the old connection is gone. Clients of different nodes
(brief S-U5 §2) do not exclude each other.

**B12 — writes and commands reach the host only on opt-in.** Without
`handle_writes`/`handle_commands` the kit applies a write and answers a
command from its state, and the host sees `changed` (brief S2 §1.2,
correcting concept v8 C.3's command-only model): a host that only mirrors
state would otherwise have to answer every controller request in time, and
a host that is slow or away would make every command fail.

**B13 — a declaration is the whole topology.** `declare` replaces the
topology: a key the document no longer names is removed and its endpoint
number forgotten (go-fabric `node/reserve.go`, `Batch.Forget`): a host
that restarts declares what it has, and the node
forgets the endpoint numbers of what it no longer has without a second
command; an unchanged device is left as it is, so its subscriptions and
endpoint stay.

**B23 — a device node's key is its registry name.** The `--bridge-*`
node is `default`, a registry node's key is allocated once from its label
when the pages create it and kept in `nodes.json`
(`internal/daemon/registry.go` `allocKey`), not an id derived from its
store (issue #34, open question 1; issue #42): the key is known before the
node starts, the pages' routes (`/nodes/<key>`, go-fabric-ui
`NodeEntry.Key`, "stable across restarts") and `/bridge/<key>` name it,
it survives a factory reset of the store, and it names the store file
(`bridge-<key>.db`), so a rename changes the label only — the one identity
the registry can hold steady.

**B24 — the radio and Wi-Fi are the first node's only.**
`--bridge-bluetooth-adapter` and `--bridge-wifi-interface` give their
ports to the `--bridge-*` node (`internal/daemon/noderadio.go`
`nodeRadio.apply`, key `default`); the registry's nodes are built without
them and the registry has no field for them (brief S13, decision 3): one
adapter advertises one node at a time (go-fabric `ble/bluez`
`ErrServing`, a second `Serve` while one runs), one Wi-Fi interface joins
one network, and a node the pages create is a further bridge on the
host's network, not a device that leaves the box. matterjs-server's server
has no device-side BLE at all.

**B25 — the node's radio is the standalone daemon's.** The Home Assistant
add-on has no option for `--bridge-bluetooth-adapter` or
`--bridge-wifi-interface`, no `host_dbus`, and `script/run.sh` passes
neither (brief S13, decision 1): the add-on's host already has a network,
so the node is reached over IP, and the add-on keeps no system-bus access
(`addon/config.yaml`), which both ports would need (go-fabric
`docs/guides/operations.md` §BLE commissioning, §Wi-Fi provisioning).

**B26 — one adapter in both roles is refused.** With `--controller`,
`--bridge-bluetooth-adapter` and `--bluetooth-adapter` naming the same
adapter after normalisation (`0` is `hci0`) stop the start (without it the
central is never opened), naming both flags (`checkNodeRadio`; brief S13,
decision 4): the node's GATT peripheral and the controller's central on
one BlueZ adapter at once are not proven by go-fabric's tests or the
owner's hardware test, so the daemon refuses it until they are; there is
no override.

**B27 — no radio with the public test passcode.** `--bridge-bluetooth-adapter`
with `--bridge-passcode 20202021` — the passcode of every Matter test
device and the flag's default — stops the start, naming both flags
(`checkNodeRadio`; owner decision 2026-11-13): on the radio the node is
reachable by anyone in Bluetooth range while it has no fabric, and PASE
with a published passcode is no protection. There is no override; the
Wi-Fi flag alone is not refused. Reopened by the security review of
2026-11-28 (decision 19, SR-P0-cfg-45): the host's network is not trusted
either, so `20202021` is no longer the default anywhere — the default
node's passcode is drawn once with go-fabric's
`node.NewCommissioningCredentials` and kept in `bridge-credentials.json`
beside the store, as registry nodes keep theirs in `nodes.json`;
`--bridge-passcode` overrides it, and `20202021` given over IP logs
`fabricserver.bridge.public_passcode`. The pages' admin sees the pairing
codes.
