# The protocol

go-fabric-server speaks one WebSocket/JSON protocol in two halves: the
controller half at `/ws`, compatible with matterjs-server, and the bridge
half at `/bridge`, our own, for a host that declares devices
([the bridge half](#the-bridge-half-bridge)).

## Compatibility statement

`/ws` is wire-compatible with matterjs-server's WebSocket API at schema 15
(matterjs-server 1.6.2, commit `8e5c5ea4`), the contract of
python-matter-server that Home Assistant's Matter integration speaks:

- the same envelope, error codes, event names and shapes;
- `server_info` reports `schema_version` 15 and `min_supported_schema_version` 11;
- every command of matterjs-server's dispatch is answered: the implemented
  ones as matterjs-server answers them — the OTA commands and the upload
  route `POST /ota-upload/<upload_id>` included, on go-fabric's OTA push
  ([OTA](#ota)) and the Thread diagnostics as far as they need no MeshCoP
  credentials ([Thread networks](#thread-networks));

The test `controllerapi/compat_internal_test.go` holds the server's types
against matterjs-server's documented examples
(`protocol/testdata/compat/`) and against the shapes of its python client
(`protocol/testdata/compat/python/`); the CI job `compat-python` runs the
python client Home Assistant pins (`matter-python-client==1.6.1`) against
the daemon and a commissioned device ([compat.md](compat.md)).

## Envelope

| Frame | Shape |
| --- | --- |
| request | `{"message_id": "…", "command": "…", "args": {…}}` |
| success | `{"message_id": "…", "result": …}` |
| failure | `{"message_id": "…", "error_code": n, "details": "…", "status"?: n, "cluster_status"?: n, "reason"?: "…", "report_id"?: "…", "terms"?: {…}, "certificate"?: "…"}` |
| event | `{"event": "…", "data": …}` |

- On connect the server sends the bare `server_info` object, before any
  response.
- `args` may be absent or `null` (the empty set); any other non-object is
  refused with `InvalidArguments` (8) naming the command. Unknown argument
  keys are ignored, as python-matter-server ignores them.
- A `message_id` is answered as sent: a string as the string, a number as
  the same number literal — matterjs-server echoes the parsed value
  (`WebSocketControllerHandler.ts:939`, `:1147`, `:1159` at `8e5c5ea4`);
  absent or `null` is answered `""`. The same holds on `/bridge`. A frame
  with anything but white space after its object is refused with
  `InvalidArguments` (8).
- Events reach a connection only after its `start_listening` was answered;
  `subscription_report` and `subscription_ended` reach the owning connection
  whether or not it listens; `server_info_updated` and `server_shutdown`
  reach every connection.

### Numbers

64-bit values (node ids, fabric ids, event numbers) are plain JSON integers
at full width (`18446744069414584320`). The server decodes every number
exactly; send ids as integer literals, never in exponent form.

### Error codes

| Code | Name | Raised by this server for |
| --- | --- | --- |
| 0 | UnknownError | a device's status answer (with `status`, `cluster_status`), any unclassified failure; on `/bridge`, a `host` statement go-fabric refuses for another reason than `ErrNotBridged` (the node's store refusing a label), `host: <go-fabric's text>` |
| 1 | NodeCommissionFailed | a failed commissioning, with `reason`, and `report_id` when go-fabric kept a pairing report of it ([Diagnostic reports](#diagnostic-reports)); `terms` with reason `terms-required` ([Terms and conditions](#terms-and-conditions)) |
| 2 | NodeInterviewFailed | `interview_node` failing |
| 3 | NodeNotReady | a node not commissioned, disabled or closed; a camera command after the server's camera service closed (`<command>: the camera service is closed`, go-fabric `camera.ErrClosed`); `/bridge` `surface` without a bound node |
| 4 | NodeNotResolving | a node not reached (timeout, network failure), or a sleeping one that did not wake for the command |
| 5 | NodeNotExists | a `node_id` the controller does not hold |
| 7 | SDKStackError | `read_attribute` without any value |
| 8 | InvalidArguments | malformed or missing arguments; `reason: "invalid-payload"` for a pairing code of the wrong form; on `/bridge`, a `host` statement go-fabric refuses with `device.ErrNotBridged` (`host: <go-fabric's text>`), a declaration the kit or the node's surface policies refuse (an ahead-of-matter.js feature not enabled, naming the register IDs and `--bridge-extensions`) — a device type the specification level withholds is no refusal, `declare` names it in `withheld` |
| 9 | InvalidCommand | an unknown or not yet implemented command |
| 10 | UpdateCheckError | `check_node_update` with `--disable-ota`: "OTA is disabled" ([OTA](#ota)) |
| 11 | UpdateError | `update_node`: "OTA is disabled" with `--disable-ota`; a node not connected, one updating, one without an update; the update manager's refusal with its text ([OTA](#ota)) |
| 101 | OtaUploadError | `initiate_ota_upload`: "OTA is disabled", too many uploads in flight, the staging directory unusable; the upload route's 400 answer `{error_code: 101, message}` ([OTA](#ota)) |
| 100 | IcdMultiAdmin | `register_icd` refused for a node with administrators of other vendors, with matterjs-server's JSON details |
| 102 | CameraStreamIncompatible | no stream fits the camera, the SDP offer and the request together; `details` the JSON `{message, reason, track?, feature?, device, requested, bound?, device_status?}` in matterjs-server's key order (types.ts:274-301) |
| 103 | CameraResourceExhausted | the camera cannot take another stream; `details` `{message, allocated, max_concurrent_encoders?, max_encoded_pixel_rate?}` (types.ts:303-315) |
| 104 | CameraStreamInUse | `camera_release_stream` refused while the stream is referenced; `details` `{message, stream_id, reference_count?}` (types.ts:317-324) |
| 105 | CameraNotSupported | the endpoint lacks the camera clusters; `details` `{message, missing_clusters}` (types.ts:335-341) |
| 106 | CameraPrivacyMode | the camera's privacy mode is on, so it gives neither a session nor a snapshot; `details` `{message, modes, device_status}` (types.ts:326-333) |
| 6 | VersionMismatch | defined, not raised |
| 200 | BridgeClientConnected | `/bridge` only: a second bridge client (our own code) |

`reason` (commissioning): `not-discovered`, `passcode-mismatch`,
`invalid-payload`, `timeout`, `attestation-rejected`, `other`, and this
server's own `terms-required` ([Terms and conditions](#terms-and-conditions)).

The camera citations on this page are matterjs-server at `8e5c5ea4`:
`types.ts`
`packages/ws-controller/src/types/WebSocketMessageTypes.ts`, `wireNames.ts`,
`cameraCommands.ts`, `cameraFieldRanges.ts` and `wireArgumentChecks.ts`
`packages/ws-controller/src/camera/`, `handler.ts`
`packages/ws-controller/src/server/WebSocketControllerHandler.ts`,
`startingSessionSignalling.ts`
`packages/ws-controller/src/server/startingSessionSignalling.ts`,
`ControllerNode.ts` `packages/ws-controller/src/controller/ControllerNode.ts`.

## Commands

| Command | Status | Notes |
| --- | --- | --- |
| `server_info` | implemented | plus `capabilities` |
| `start_listening` | implemented | the dump (test nodes after the real ones), then events |
| `get_nodes`, `get_node` | implemented | |
| `commission_with_code` | implemented | QR or manual code decoded by `controller.ParsePairingCode` (an undecodable code: 8, reason `invalid-payload`); over BLE with `--bluetooth-adapter` or `--bluetooth-proxy` and a stored Wi-Fi or Thread credential (go-fabric's BlueZ or ESPHome central, see operations; the log says whether BLE was used, `fabricserver.commission.ble`, or why not, `fabricserver.commission.ble_skipped`); an attestation the policy rejects: 1, reason `attestation-rejected`; the commissioning of the device found is bounded at 15 minutes (`CommissionBackstop`, go-fabric `PairOptions.CommissionTimeout`), which matterjs-server does not bound; `tc_version` and `tc_acknowledgements` ([Terms and conditions](#terms-and-conditions)) |
| `commission_on_network` | implemented | go-fabric's pairing pipeline (`Controller.Pair` with `ByPasscode`): the passcode is tried on every device the filter selects and the first to accept it is commissioned; when none does, the answer comes at the end of the search (`discovery_timeout_s`, else three minutes) with reason `passcode-mismatch`; with `ip_addr` the device at that address, port 5540, is tried first, and the search follows when none was commissioned there; the filter is not checked at that address, and a passcode the device there refuses is tried again by the search, so it costs the device two attempts; an IPv6 link-local `ip_addr` (fe80::/10) is ignored, as matterjs-server ignores one whose string starts with `fe80` (`WebSocketControllerHandler.ts:1410-1411` at `8e5c5ea4`); each commissioning is bounded at 15 minutes as `commission_with_code`'s; a passcode go-fabric's setup codes refuse (`node.ValidateSetupPIN`, the rule the pairing applies) is 8, reason `invalid-payload` (`Invalid passcode: …`, as an undecodable pairing code), refused before the search, where matterjs-server lets the handshake fail; go-fabric's other refusals of the pairing (a closed controller among them) are 1 with reason `other`, as matterjs-server's `commissionFailureOf` answers a failure it does not classify (`ControllerCommandHandler.ts:447-471` at `8e5c5ea4`); `filter_type` 1 to 4 need a `filter` within the field's width (15, 4095, 65535, 4294967295), any other `filter_type` commissions without a filter, as matterjs-server's `case 0: default:` (`WebSocketControllerHandler.ts:1435-1439` at `8e5c5ea4`); `tc_version` and `tc_acknowledgements` ([Terms and conditions](#terms-and-conditions)) |
| `parse_onboarding_payload` | implemented | `{type: "qr", payloads: […]}` or `{type: "manual", …}`; `vendor_id`/`product_id` left out where the code says 0 |
| `discover_commissionable_nodes`, `discover` | implemented | `Controller.Discover`, 3 seconds |
| `read_attribute` | implemented | wildcards, batches of 9, unfiltered unless `fabric_filtered` |
| `read` | implemented | strict paths, `attribute_status`, `event_status`, `data_versions` |
| `write_attribute` | implemented | `*` endpoint, `timed_request_timeout_ms`; one entry per endpoint, for a list its first failure; `156` (BUSY) for an attribute with the Atomic quality while the server holds an atomic write of the cluster ([Atomic writes](#atomic-writes)); a fabric-scoped list takes only our fabric's entries ([Fabric-scoped lists](#fabric-scoped-lists)); a Group Node ID as `node_id` writes to the group ([Groups](#groups)) |
| `write_atomic_attribute` | implemented | schema 15: BeginWrite, the write, CommitWrite or RollbackWrite for one attribute with the Atomic quality ([Atomic writes](#atomic-writes)) |
| `device_command` | implemented | `command_name` in any case, with or without separators (`MoveToLevel`, `move_to_level`), payload by field names; a mandatory field left out takes matter.js's fallback; a Group Node ID as `node_id` sends to the group ([Groups](#groups)); a camera session opened with a WebRTC provider's `ProvideOffer` or `SolicitOffer` ends when the connection that opened it closes ([by_design.md](by_design.md) B41) |
| `batched_device_commands` | implemented | one InvokeRequest (`client.Node.InvokeBatch`), never split: more commands than the node's MaxPathsPerInvoke are refused (8); `[{status, cluster_status?, response?}]` |
| `subscribe`, `unsubscribe` | implemented | only with `--disable-auto-subscription`; refused while the server itself subscribes to the node; a subscription that ends while `subscribe` is still being set up is its error, one that ends after that is a `subscription_ended` behind the answer |
| `enable_auto_subscription`, `disable_auto_subscription` | implemented | only with `--disable-auto-subscription` (`client.Node.SetAutoSubscribe`); enabling answers once the subscription is active, or fails as matterjs-server does (`docs/websockets_api.md:924-941`), and ends the node's `subscribe` subscriptions |
| `remove_node` | implemented | `client.Registry.Decommission`; a node that failed to load, or whose earlier removal was cut short and that is not reached, `client.Registry.Forget` (see the differences); `forget: true`, our extension, drops the node without its device |
| `interview_node` | implemented | a full read without version filters |
| `update_operational_certificate` | implemented | our extension: a new operational certificate for the node ([Renewing a node's certificate](#renewing-a-nodes-certificate)) |
| `ping_node` | implemented | each address probed with go-fabric's `client.Node.PingAddress` instead of ICMP (see below); `details` answers one result per address |
| `get_node_ip_addresses` | implemented | from the node's record |
| `open_commissioning_window` | implemented | an enhanced window (`client.Node.OpenCommissioningWindow`), `timeout` in seconds; `iteration`, `option`, `discriminator` accepted and not used, as matterjs-server; with `basic: true` a basic window ([Basic commissioning window](#basic-commissioning-window)) |
| `set_/remove_wifi_credentials`, `get_all_credentials` | implemented | secrets are write-only; an SSID of 1 to 32 bytes, a password of at most 64, an id of at most 64 and 100 entries, else `InvalidArguments` ([B46](by_design.md)) |
| `set_/remove_thread_dataset` | implemented | the dataset must be hex and MeshCoP TLVs of at most 254 bytes, with the bounds of the Wi-Fi entries' id and count; `get_all_credentials` names its `networkName` and `extPanId`, and beyond matterjs-server its channel, PAN ID and active timestamp; a dataset older than a known one of the same network is stored with a `warning` ([Thread datasets](#thread-datasets)) |
| `set_group`, `remove_group`, `get_groups` | our extension | the groups the controller sends to; keys are write-only ([Groups](#groups)) |
| `set_default_fabric_label`, `get_fabric_label` | implemented | trimmed, empty is `HomeAssistant`, at most 32 bytes, cut on a rune boundary; stored and pushed to every connected node in the background; a node that is not connected then, but was since the server started, shows the old label until the server starts again |
| `get_matter_fabrics`, `remove_matter_fabric` | implemented | a removal the node refuses in its NOCResponse is `UnknownError` with the status's name, `InvalidFabricIndex` for an index the node does not have ([by_design.md](by_design.md) B42); `device_command` `RemoveFabric`, which the Home Assistant integration sends, answers with the NOCResponse as before |
| `diagnostics` | implemented | `{info, nodes, events}`, the last 25 node events |
| `get_loglevel`, `set_loglevel` | implemented | console level — the daemon's one level source, shared with the pages' Operation page (`PUT /api/v1/operation/log/level`); `file_loglevel` stays `null`: no log file, the pages' log ring is in memory |
| `set_acl_entry` | implemented | the whole ACL of our fabric in one write, the entries without a FabricIndex; a subject naming the node itself is left out; a list without an administrator entry for this controller is `InvalidArguments` (see the differences); result `[{path: {endpoint_id, cluster_id, attribute_id}, status}]`; `135` while the node's index for our fabric is not recorded ([Fabric-scoped lists](#fabric-scoped-lists)) |
| `set_node_binding` | implemented | the whole Binding list of `endpoint`, the entries without a FabricIndex; the same result shape and `135` |
| `get_vendor_names` | implemented | the production DCL's vendor records, kept for a day; `filter_vendors` narrows them |
| `get_icd_state`, `register_icd`, `resync_icd`, `unregister_icd` | implemented | go-fabric's ICD client; `IcdStateData` with every key; a multi-admin refusal is `IcdMultiAdmin` (100) with matterjs-server's JSON details |
| `get_network_topology` | implemented | go-fabric's `controller/topology` graph with the test nodes as a source: Thread links from the neighbor tables, Wi-Fi access points, our `ip_addresses`; opts the connection in to `network_topology_updated` |
| `import_test_node` | implemented | a diagnostics dump's nodes as test nodes (ids from `0xFFFFFFFE00000000`), in memory, answered as matterjs-server's TestNodeCommandHandler answers |
| `check_node_update`, `update_node`, `initiate_ota_upload` | implemented | on go-fabric's OTA push (`controller.Config.OTA`, the update manager `Controller.SoftwareUpdates`); see [OTA](#ota) |
| `get_thread_border_routers` | implemented | the border routers DNS-SD announces, in matter.js's `BorderRouterEntry` ([Thread networks](#thread-networks)) |
| `get_thread_diagnostics` | implemented | over the border routers' REST API, with `--thread-diagnostics` only; not over MeshCoP ([Thread networks](#thread-networks)) |
| `camera_get_capabilities`, `camera_snapshot`, `camera_release_stream` | implemented | go-fabric `controller/camera`'s `Capabilities`, `Snapshot`, `ReleaseStream`; the codecs in matterjs-server's SDP spellings (`H264`, `H265`, `H266`, `AV1`, `OPUS`, `AAC`, `JPEG`, `HEIC`, wireNames.ts:16-31), the usages and talkback modes the enum's member names; strict arguments: an unknown key is 8 naming it and the accepted keys (docs/websockets_api.md:1941) |
| `camera_start_stream`, `camera_stop_stream` | implemented | `StartStream` with the connection as the session's owner and `client_session_key` its key; `StopSession` by id or `StopByKey` by the connection's key (a running start is cancelled); every range and limit is go-fabric's |
| `camera_provide_answer`, `camera_provide_ice_candidates` | implemented | by id on the provider's raw route (`Provider.ProvideAnswer`, `Provider.ProvideICECandidates`), the id need not be one this server opened; by key to the connection's session, queued while its start is unanswered (at most 64) and sent after the response |
| `send_webrtc_provider_command` | implemented | the payload's JSON form is this server's, as matterjs-server's `toProviderCommandFields` (webRtcProviderArguments.ts:52-344): a key matches in any case and with any word separators, an unknown key or two spellings of one field refused, `originatingEndpointId` dropped, `null` on an optional field that is not nullable unset, every mandatory field required, each value of its field's JSON type; the request then goes to go-fabric's typed method of the command (`Provider.ProvideOffer`, `SolicitOffer`, `ProvideAnswer`, `ProvideICECandidates`), which holds it to the cluster's model, fills the originating endpoint and registers an offer's session with the controller's requestor. A value past its field's bounds is refused with go-fabric's text, which names the field by its matter.js property (`videoStreams takes 1 to 16 entries`, `iceCandidates[0].sdpMid must be at least 1 characters`), error 8 either way; a JSON refusal names the key the client sent. The response is rendered as `device_command` renders one. `device_command` `EndSession` on a WebRTC provider goes through `Provider.EndSession`, so the camera service's records go with it. A session opened this way ends when the connection that opened it closes ([by_design.md](by_design.md) B41) |

| `get_diagnostic_reports`, `get_diagnostic_report`, `diagnose` | our extension | go-fabric's diagnostic reports of the controller and the server's own; see [Diagnostic reports](#diagnostic-reports) |

The controller pages of `--web` call the same operations: their
decommission is `remove_node`, and their credential list is the store of
the credential commands ([operations.md](operations.md#the-pages)).

A command the server does not answer is absent from `capabilities`.

`camera_start_stream` has no time limit of its own. It is several commands to the
camera in a row (allocations, perhaps with retries, then the offer), and each
fails when the camera does not answer it, a silent offer after about 35 seconds
(measured on a simulated camera). A second start on the same camera endpoint
waits for the first (go-fabric `controller/camera/manager_session.go:126-133` at
v0.52.0); other cameras and commands do not. `camera_stop_stream` with the
start's `client_session_key` ends a running one.

A command to a registered long-idle-time device (LIT ICD) that sleeps is held
until the device checks in, and sent then: a read, a write or an invoke that a
client asked for long before can switch something late. It waits for one idle
period of the device at most, longer when the next check-in is known to be later
(go-fabric `icd/peer_wakefulness.go:219-231` at v0.52.0), which can be hours; a
device that did not wake by then is `NodeNotResolving` (4), and nothing was sent.
A client that does not want to wait closes its connection: that ends the command
unsent, `remove_node` within two minutes. matterjs-server answers `UnknownError` (0) for such a device, as for every
error that is not its own (`WebSocketControllerHandler.ts:1153-1168` at
`8e5c5ea4`).

The search of `commission_with_code` and `commission_on_network`, and the
attempts to open a session with the passcode, end when the client that asked
disconnects; matterjs-server searches on (`docs/by_design.md` B44). From the
moment a device took the passcode its commissioning runs to its end without the
client, and the new node is announced to the others as ever.

A commissioning that fails after the device joined the fabric, in the node's
first read or in a save, answers the node all the same: the device no longer
takes its code. The node can be unavailable until it is reached. The log has
what failed (`fabricserver.commission.incomplete`): a node the store refused is
unknown after a restart unless a later save succeeds.

### Terms and conditions

Our extension. A device can require that its user accepts terms and conditions
before it is commissioned. `commission_with_code` and `commission_on_network`
take the user's acknowledgement in two arguments, both numbers from 0 to 65535,
given together or not at all (else `InvalidArguments`):

- `tc_version`: the version of the terms the user accepted;
- `tc_acknowledgements`: the bits of the accepted ones.

Send them only after a refusal with `terms-required`, and for that device: they
go to the device the command commissions, whichever that is. A search by
passcode, also the one after a failed `ip_addr`, can find another device that
takes the same passcode, and the refusal does not name the device.

The server accepts nothing on its own. A device that requires terms and gets no
acknowledgement, or one of a lower version, is refused with
`NodeCommissionFailed` (1), reason `terms-required` and what the device states:

```json
{"message_id": "7", "error_code": 1, "details": "Commissioning failed: …",
 "reason": "terms-required", "terms": {"version": 2, "deadline": 852076800}}
```

`version` is the lowest version the device takes. `deadline` is the time by
which it expects the acceptance of a new version, in seconds since
2000-01-01T00:00:00Z as the attribute has it, or `null`. The device is not
changed by the refused attempt, so the client shows the terms and sends the
command again with the acknowledgement. With `ip_addr` the refusal of the device
at that address is the answer; no search follows.

The answer names neither the texts nor the bits the device requires: no attribute
of the device does; they come from its vendor. An acknowledgement that lacks a
required bit is refused by the device, reason `other`, with
`RequiredTcNotAccepted` in `details`.

matterjs-server has neither the arguments nor the reason. Its
`commissionFailureOf` answers a failure it does not classify with `other`
(`packages/ws-controller/src/controller/ControllerCommandHandler.ts:447-472` at
`8e5c5ea4`). A client that does not know `terms-required` can read it as `other`.
The Go client has `CommissionWithCodeAndTerms`, `CommissionOnNetworkWithTerms`
and `protocol.Error.Terms`.

### Basic commissioning window

Our extension. `open_commissioning_window` opens an enhanced window: the server
draws a passcode and answers with its codes. With `basic: true` it opens a basic
window, in which the node takes its own code, the one printed on it, for
`timeout` seconds. The answer has the same keys:

```json
{"setup_pin_code": null, "setup_manual_code": null, "setup_qr_code": null,
 "discriminator": null, "vendor_id": 65521, "product_id": 32769,
 "commissioning_timeout": 300}
```

The codes are `null` because the server does not know the node's own code. One
it keeps with `--controller-keep-onboarding-codes` is not served here either
([Extensions](#extensions)). `vendor_id` and `product_id` are `null` when the
server has not read them from the node.

A node whose AdministratorCommissioning cluster lacks the Basic feature has no
such window: `InvalidArguments`, and nothing is opened. Codes in the answer say
that the window is an enhanced one. matterjs-server always opens an enhanced one
(`WebSocketControllerHandler.ts:2516-2531`,
`ControllerCommandHandler.ts:2851-2866` at `8e5c5ea4`). Why `option` does not
select the window: `docs/by_design.md` B35. The Go client has
`OpenBasicCommissioningWindow`.

### Renewing a node's certificate

Our extension. `update_operational_certificate` with `node_id` gives the node a
new operational key pair and a new certificate, issued by the server's own
certificate authority. The node stays who it is: its node id, its fabric, its
data and its place in other devices' lists do not change. The command answers
`null` once the node uses the new certificate and the server has a session with
it on that certificate. It can take minutes when the node is slow or not
reached; a client that disconnects meanwhile does not end it, the server's
shutdown does.

An error has the code of any other command to a node (`NodeNotReady`,
`NodeNotResolving`, `UnknownError`) and says in `certificate` what the node has
now:

| `certificate` | The node |
| --- | --- |
| `not-touched` | was not reached or not asked; nothing changed |
| `previous-kept` | keeps the previous certificate and never had the new one |
| `reverted` | had the new certificate and is back at the previous one |
| `new-in-place` | has the new certificate, although the update ended with an error |
| `unknown` | could not be read; it has one of the two |

```json
{"message_id": "8", "error_code": 0, "details": "update_operational_certificate: …",
 "certificate": "previous-kept"}
```

A node that is being commissioned or changed by another administrator is
`previous-kept`; a later call can succeed. The key is absent when the command
was refused for its arguments or the node does not exist. The server renews no
certificate unasked (`docs/by_design.md` B36). The Go client has
`UpdateOperationalCertificate` and `protocol.Error.Certificate`.

### Fabric-scoped lists

In a fabric-scoped list — the ACL `0/31/0`, a Binding `*/30/0`, any list
whose entries carry a FabricIndex (tag `254`) — a write touches the entries
of the controller's own fabric and no other, as in matterjs-server 1.6.2
(`ourFabricEntriesOf`, `ControllerCommandHandler.ts:417-441`,
`#attributeWriteOf` `:1784-1817` at `8e5c5ea4`;
`docs/websockets_api.md:608-617`). The index the node gave that fabric is
go-fabric's record of it (`client.Record.FabricIndexOnPeer`), filled at
commissioning and from the node's `CurrentFabricIndex` once a report
carried it. matter.js reads `CurrentFabricIndex` live when it has no
record (`packages/node/src/node/ClientNode.ts:98-105` at matter.js
`db91886c`); go-fabric copies it into the record only for a node with a
peer address, after a report — a node restored without the record
has no known index until then. A fabric-scoped list is an array whose
fabric access is scoped (`F`) or sensitive (`S`), matter.js's
`AttributeModel.fabricScopedList`
(`packages/model/src/models/AttributeModel.ts:30-33`, `:42-44` at
`db91886c`). The FabricIndex member is matched by its name in any case,
as go-fabric's encoder reads a member; matterjs-server matches the
property case-sensitively (`Converters.ts:160-168` at `8e5c5ea4`).

- The FabricIndex of an entry is absent, `0`, `null` or the recorded index.
  The CHIP Python cluster classes put `0` or `null` there by default; the
  server drops either, and the device fills in the writing fabric.
- Every other FabricIndex refuses the whole write, and nothing is sent. The
  same happens to any index at all while none is recorded, to a value that
  cannot be read as an index, and to a list whose members are not all
  objects (`docs/by_design.md` B29). The refusal is `Status` `135`
  (CONSTRAINT_ERROR) where the path names an endpoint and
  `InvalidArguments` where it has the wildcard
  (`ControllerCommandHandler.ts:1849-1862`).
- With no index recorded, an untimed write to a named endpoint is `135` in
  every case, its entries without a FabricIndex included
  (`docs/websockets_api.md:615-617`); a timed write and one to the wildcard
  endpoint go out when no entry states an index.
- `set_acl_entry` and `set_node_binding` send their entries without a
  FabricIndex (`FabricIndex.OMIT_FABRIC`, `ControllerCommandHandler.ts:3106`,
  `:3160`), and answer `135` while no index is recorded: matterjs-server
  writes them through the node's state (`:3131`, `:3165`), whose writer
  requires the index for a fabric-scoped list
  (`packages/node/src/storage/client/RemoteWriter.ts:111-114` at `db91886c`,
  `FabricScopedListWrite.requireFabricIndex`,
  `packages/node/src/storage/client/FabricScopedListWrite.ts:59-68` at
  matter.js `db91886c`).
- `write_atomic_attribute` answers `135` for such a refusal before it
  takes the lock (`ControllerCommandHandler.ts:1984-1986`); no attribute
  with the Atomic quality is fabric-scoped today.
- a write to a group ([Groups](#groups)) takes `0` and `null` only, and
  answers `InvalidArguments` for the controller's own index too, since each
  member may have given that fabric another index, as in matterjs-server
  (`ControllerCommandHandler.ts:2235-2241`, `docs/websockets_api.md:613-615`).

### Groups

`device_command` and `write_attribute` take a Group Node ID as `node_id`, as
in matterjs-server (`docs/websockets_api.md:630-636`, `:996-1005`): the request
is sent to the group once, and the result is `null`. No member answers, so
`null` says that the request left and nothing about what the members did.

- `device_command` takes no `endpoint_id`, no `timed_request_timeout_ms` and
  no `interaction_timeout_ms`, 0 included, and no command that must be timed.
  `write_attribute` takes `*` as the endpoint and no
  `timed_request_timeout_ms` and no attribute that must be written timed. A
  cluster, attribute or command the model does
  not know is refused. Each is `InvalidArguments`, and nothing is sent.
- The path of a group write is read as strictly as that of a write to a node.
  matterjs-server reads a malformed endpoint as `*` there
  (`WebSocketControllerHandler.ts:1661-1666`).
- A `node_id` that can name neither a node nor a group is `InvalidArguments` in
  these two commands: the Null Group ID, a CASE Authenticated Tag, a PAKE key
  identifier, a reserved id, 0 (`WebSocketControllerHandler.ts:354-363`).
- A request that could not be sent is `UnknownError` (0) with a message naming
  the group: a group without a key (`docs/websockets_api.md:1003-1005`), a key
  set whose epochs all start later, no network for the multicast address.

The controller sends only to a group it holds a key set for. matterjs-server
has no command for that (`docs/websockets_api.md:1003-1005`); these are this
server's own, on go-fabric's `controller.Groups`:

| Command | Args | Result |
| --- | --- | --- |
| `set_group` | `{group_id, key_set_id, epoch_key0, epoch_start_time0, epoch_key1?, epoch_start_time1?, epoch_key2?, epoch_start_time2?, key_security_policy?, address_policy?}` | `{}` |
| `remove_group` | `{group_id}` | `{}`, also for a group the controller does not hold |
| `get_groups` | — | `[{group_id, key_set_id, key_security_policy, epoch_start_time0, epoch_start_time1?, epoch_start_time2?, address_policy}]`, by `group_id` |

- **`group_id`**, **`key_set_id`**: 1 to 65535. A key set belongs to the
  fabric: groups that name the same `key_set_id` share it, and the keys set
  last count for all of them. `set_group` replaces what was held for the group.
- **`epoch_key0`** to **`epoch_key2`**: 32 hex digits each, with their start
  times. A key is in no answer, no error, no log line and no diagnostic report.
- **`epoch_start_time0`** to **`epoch_start_time2`**: microseconds,
  the first at least 1, each later one greater than the one before, and epoch
  2 only with epoch 1; anything else is `InvalidArguments`, as a member
  refuses such a key set. go-fabric compares them with the Unix time, so a start that
  must count as still to come is stated in Unix time.
- **`key_security_policy`**: `TrustFirst` (the default) or `CacheAndSync`;
  **`address_policy`**: `PerGroup` (the default), the group's own multicast
  address, or `IanaAddr`, the one address such groups share. The names are the
  model's (`GroupKeySecurityPolicyEnum`, `MulticastAddrPolicyEnum`). The policy
  has to be the one the members joined with, or they do not hear the group.
- The groups are kept in the controller's database and survive a restart.
- `set_group` makes no node a member. The client writes the same key set to
  each member (`KeySetWrite`), maps the group to it and adds the endpoints
  (`JoinGroup`, or `GroupKeyMap` and `AddGroup`), and gives the group access.
  A member that joined with Groupcast's `JoinGroup` and no `mcastAddrPolicy`
  listens on `IanaAddr`: state `address_policy` `IanaAddr` here, or
  `mcastAddrPolicy` `PerGroup` in the `JoinGroup`. A member of the Groups
  cluster is always on `PerGroup`.

### Atomic writes

`write_atomic_attribute {node_id, attribute_path, value, data_version |
skip_data_version_check, ignore_data_version_mismatch?,
timed_request_timeout_ms?, atomic_timeout_ms?}` (schema 15) is for the
attributes the model gives the Atomic quality, today the Thermostat's
`Presets` and `Schedules` and the `ApplePresetParticipationList` Apple adds to
it ([clusters outside the model](#clusters-outside-the-matter-model)). The server runs the atomic write around the
value itself, as matterjs-server does (`docs/websockets_api.md:638-711`;
`ControllerCommandHandler.ts:1932-2183`):

- The arguments are checked in the order of matterjs-server's WebSocket
  handler and refused with its texts (`WebSocketControllerHandler.ts:1700-1762`): one attribute on
  one endpoint, no wildcard; an attribute the model knows and that has the
  Atomic quality (the snapshot's `quality.atomic`, `schema.Attribute.Atomic`);
  the flags `true`, `false` or `null`; `data_version` (0 to 4294967295)
  unless `skip_data_version_check`, not both; `atomic_timeout_ms` 1 to
  65535; and no `data_version` on a timed write (a stated
  `timed_request_timeout_ms`, or an attribute the model marks timed).
  Then this server looks the node up, checks the value, and checks that the
  endpoint has the cluster (`#clusterEndpoint`,
  `ControllerCommandHandler.ts:1640-1650`); matterjs-server converts the
  value first (`#attributeWriteOf`, `ControllerCommandHandler.ts:1797`) and
  looks the node up afterwards (`:1807` for a fabric-scoped list, else
  `:1987`). Both refuse before anything is sent. A missing `value` is refused here; matterjs-server does not check
  it and hands the absent value to matter.js after the BeginWrite
  (`convertWebSocketTagBasedToMatter`, `Converters.ts:135-142`).
- The server invokes the cluster's `AtomicRequest` BeginWrite with the
  attribute and `atomic_timeout_ms` (30 000 when not given), writes the
  value through go-fabric's `client.Node.Write` with the data version
  (a list as REPLACE-ALL and appends, go-fabric's default), and invokes
  CommitWrite with the attributes the BeginWrite answered. A write the
  device refuses is followed by RollbackWrite; with
  `ignore_data_version_mismatch` a `146` is first answered by the same
  write without the data version. The command, the request types and the
  answer's fields are the snapshot's, by name (`AtomicRequest`,
  `AtomicRequestTypeEnum`, `AtomicAttributeStatusStruct`). A timeout the
  BeginWrite's answer grants replaces the requested one, a granted 0
  included (`ControllerCommandHandler.ts:2102-2104`).
- The answer is one entry in `write_attribute`'s shape: `Status` 0 once
  the device committed, else the status of the step that failed first,
  BeginWrite, write or CommitWrite. Where that step's answer names the
  attribute it failed for, the attribute's own status counts. A step the device did not
  answer with a status is the command's error (`UnknownError`, or
  `NodeNotResolving` for a node not reached).
- To the device all clients of the server are the controller's one node id,
  hence one writer, so the server itself has to separate them: while an
  atomic write is open on an endpoint's cluster, a second `write_atomic_attribute`, or a
  `write_attribute` to an Atomic attribute of that cluster, answers `156`
  (BUSY) without anything sent — a wildcard endpoint for every endpoint
  with the cluster. A group write is not checked
  (`docs/websockets_api.md:700-701`), here as there. When the
  device may keep an atomic write open — a
  BeginWrite or CommitWrite without an answer, a RollbackWrite it refused
  other than with `203` (INVALID_IN_STATE) — the server keeps answering
  BUSY until the device's timeout has passed, counted from the
  BeginWrite's answer.
- The BeginWrite goes on the client's request: a client gone before it
  was sent leaves nothing to hold. From the BeginWrite's answer on, the
  handshake runs to its end when the client's connection closes — a write
  the device took is committed or rolled back — each step bounded by the
  device's timeout plus 5 seconds.
- A status the device answered holds nothing: a refused BeginWrite opened
  no atomic write, and a refused CommitWrite discarded it; neither is
  rolled back (`ControllerCommandHandler.ts:2093-2097`, `:2141-2148`).
- A test node checks the arguments and answers status 0 without a write
  (`TestNodeCommandHandler.ts:205-211`).

### OTA

The OTA commands run on go-fabric's update manager and its provider at the
controller's own endpoint 2 (`controller/ota.go:38-76`,
`controller/serve.go:64` at v0.34.0), over the daemon's file-backed image
store (operations, *OTA*), as matterjs-server's handlers
(`ControllerCommandHandler.ts:3178-3287`, `OtaUploadRegistry.ts`,
`OtaUploadHandler.ts` at `8e5c5ea4`) answer them:

- `check_node_update` `{node_id}` → `MatterSoftwareVersion` or `null`
  (`packages/ws-client/src/models/model.ts:1829-1839`): the update cached
  from the manager's `UpdateAvailable`, else a check of the node over the
  ledgers and the stored images (`Manager.QueryUpdates`), its hit cached;
  the cache drops a node's entry when its update is done, failed or was
  cancelled (`ControllerCommandHandler.ts:843-851`), and a product's
  entries when an image of it is uploaded. `min_applicable_software_version`
  is 0 and `max_applicable_software_version` the version minus one
  (`ControllerCommandHandler.ts:3304-3320`); `update_source` is
  `main-net-dcl`, `test-net-dcl` or `local`.
- `update_node` `{node_id, software_version}` forces the update to that
  version and answers the update found, without waiting for it. Its
  refusals in matterjs-server's order (`ControllerCommandHandler.ts:3230-3287`):
  `NodeNotExists` (5); `UpdateError` (11) for a node not connected, one
  whose requestor reports an update under way (`0/42/2` not Idle), one
  without an update ("No update available for this node").
- `initiate_ota_upload` `{}` → `{upload_id, expires_in: 60, max_size}`
  (`OtaUploadRegistry.ts:140-175`): 32 hex digits, single use, bound to the
  client's address (loopback addresses are one client), at most
  `--ota-upload-max-in-flight` at once.
- `POST /ota-upload/<upload_id>` with the raw image (behind the token as
  every route): 200 with the image's `MatterSoftwareVersion` (`local`, its
  header's applicable range), 400 `{error_code: 101, message}` for an id
  that is unknown, spent, expired or another client's and for an image that
  does not store or would take the uploaded images beyond 1 GiB in all
  ([B46](by_design.md)), 404 without an id, 405 for another method, 413 over
  `--ota-upload-max-size-mb` (by `Content-Length` or as the body streams;
  the connection is closed), 500 when writing the staging file fails,
  503 once the server shuts down (`OtaUploadHandler.ts:47-239`). Not served
  with `--disable-ota` (404), as matterjs-server
  (`packages/matter-server/src/MatterServer.ts:235-238`). Our own: the
  HTTP server's `ReadTimeout` does not bound the body; 408 when it sends
  nothing for 30 seconds, 400 `{error}` when it ends early. The route sits
  behind the token as every route: a client sends `?token=` or
  `Authorization: Bearer`. The python client's `upload_ota_file`
  (matter-python-client 1.6.1, `test/compat/requirements.txt:322`) does
  neither — `ota_upload_url` rebuilds the URL without its query
  (`matter_server/client/connection.py:147-154`) and `post_ota_upload`
  sends no `Authorization` (`:164-169`) — so it is refused with 401 by a
  server with a token (the add-on always has one); the CI job
  `compat-python` holds that. An uploaded image is offered whenever OTA
  is on, with or without `--enable-test-net-dcl`: the
  server sets `controller.OTAConfig.AllowLocalImages`, which go-fabric
  gates apart from `AllowTestImages`
  (`controller/softwareupdate/manager.go:214-229` at v0.35.0); the flag
  adds the test-net ledger and its images only.
- With `--disable-ota` the three commands answer "OTA is disabled" with
  `UpdateCheckError` (10), `UpdateError` (11) and `OtaUploadError` (101),
  as matterjs-server (`ControllerCommandHandler.ts:3179-3180`, `:3231-3232`,
  `OtaUploadRegistry.ts:141-143`), and are left out of `capabilities`.
- No event of its own, as matterjs-server has none: a client follows an
  update through `attribute_updated` of the requestor's `0/42/2`
  UpdateState and `0/42/3` UpdateStateProgress and BasicInformation's
  SoftwareVersion. The server logs each state change of an update
  (`fabricserver.ota.update`).
- The consent to an update is given by `update_node` only, never by the
  server on its own, and survives a restart: go-fabric's
  controller keeps it in its database (`controller/ota_consents.go:16-19`,
  `controller/softwareupdate/consents.go:58-65` at v0.35.0). The update
  is queued again at the start only for a node the manager finds
  applicable then, which needs the server's subscription to be active
  (`consents.go:161-162`, `announcements.go:261` at v0.35.0); otherwise
  the next check takes it up — the periodic one, or `check_node_update`
  and `update_node` (`controller/softwareupdate/manager.go:1953`,
  `:2053-2055` at v0.35.0), and on
  request only with `--disable-auto-subscription`.

### Test nodes

`import_test_node {dump}` takes a JSON string of a Home Assistant
diagnostics dump (`data.node`, `data.server.nodes` or `data.nodes`) and adds
each node under the next free id from `0xFFFFFFFE00000000` (`node_added`).
A test node answers `get_node`, `read_attribute` (from the dump, wildcards
too), `write_attribute` (status 0, nothing written; a wildcard endpoint is
8), `write_atomic_attribute` (its arguments checked, then status 0,
nothing written), `device_command` (`null`), `batched_device_commands` (status 0 each),
`get_node_ip_addresses` and `ping_node` (matterjs-server's two placeholder
addresses), `interview_node` (`node_updated`) and `remove_node`
(`node_removed`); `read` and `subscribe` are 8, the ICD and
auto-subscription commands 8, every other node command 5. Test nodes are
lost on a restart, as in matterjs-server. A node whose JSON nests deeper than
66 levels is refused (8): a value of 64 levels, as in the node data below,
inside `attributes`. The server keeps at most 1000 test nodes and 128 MiB of
them (their JSON, and 64 bytes more for each of its elements), which
matterjs-server does not bound; an import past either is refused (8) and adds
none of its nodes, and `remove_node` makes room.

### Thread datasets

A Thread entry of `get_all_credentials` says which dataset is stored. `id`,
`networkName` and `extPanId` are matterjs-server's; the others are this
server's addition ([by_design.md](by_design.md) B30). A field the dataset
does not carry is absent.

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | string | the entry; `default` is always listed, alone when nothing is stored in it |
| `networkName` | string | the network's name |
| `extPanId` | string | the Extended PAN ID, 16 upper-case hex digits |
| `channel` | number | the channel |
| `panId` | string | the PAN ID, 4 upper-case hex digits |
| `activeTimestamp` | number | the active timestamp's 64-bit value, the one a diagnostic report names `thread_active_timestamp`; a client that reads JSON numbers as doubles has it exactly only below 2^53 (seconds below 2^37); absent for the invalid timestamp (every bit set) |
| `activeTimestampSeconds` | number | its seconds, the upper 48 bits: the number OpenThread's command line prints; absent for the invalid timestamp |
| `unreadable` | `true` | the stored entry is not an operational dataset (a damaged `server.json`); absent otherwise |
| `damaged` | `true` | the entry decodes, but is not well formed: a field occurs twice, the PSKc is not 16 bytes, or the network name is longer than 16 bytes or no printable text. A wrong length byte can put bytes of a key into another field, so only `id` stands beside it; absent otherwise |

The network key, the PSKc and the raw dataset are in no answer and no log
line.

A dataset is stale when another known one has the same Extended PAN ID and a
newer active timestamp, as after the network moved to another channel.
`set_thread_dataset` stores such a dataset all the same and answers
`{"warning": "<text>"}` in place of `{}`; the dataset it replaces counts as
known. A commissioning that uses one goes on. Both log
`fabricserver.thread.stale` ([operations.md](operations.md)), and the log is
the only place of the warning for a commissioning (the answer of
`commission_with_code` is the node's data). The controller pages show it when a
dataset is stored there.

### The network topology

`get_network_topology {refresh}` answers `{collected_at, nodes,
connections}` from go-fabric's `controller/topology` service, which the
daemon builds over its controller and the imported test nodes join as a
source (matterjs-server's `NetworkTopologyService` and its test-node
source): a node per commissioned and test node (`kind: "matter"`,
`network_type` from the root's NetworkCommissioning FeatureMap, Thread
before Wi-Fi before Ethernet), a Thread node's role, extended address,
RLOC16, extended PAN id and network name, a Wi-Fi node's SSID and BSSID;
one connection per pair of Thread nodes that see each other (each
direction's LQI and RSSI, dead links dropped), unknown Thread neighbours as
`thread_unknown` nodes, a neighbour go-fabric's border-router registry knows
(`Controller.BorderRouters`, a passive `_meshcop`/`_trel` browse, on by
default) as a `border_router` node — `role: "router"`, its extended address
and PAN id, network name, `host_name` (the mDNS host name without the
trailing dot and `.local`), `vendor_name`, `model_name` and `last_seen` in
epoch ms (NetworkTopologyService.ts:454-469 at 8e5c5ea4) — and a Thread node
or neighbour without a network name of its own given the registry's for its
extended PAN id (:309-317), one `wifi_ap` node per BSSID with a link from
each station. `refresh` reads the network diagnostics of every available
Thread and Wi-Fi node first, four at a time, 30 s at most; a refresh that
fails answers the graph as it stands. The graph is rebuilt 2 s after the
last node change (a report, a connection state, a commission, a removal,
a test node imported or removed) and every 60 s, matterjs-server's
defaults. The connection then gets `network_topology_updated` whenever a
rebuild moved the graph (the latest one wins on a slow connection). Ahead
of matterjs-server, whose `getTopology` is a pure read
(NetworkTopologyService.ts:179-182 at 8e5c5ea4), the graph
`get_network_topology` answers is the one the next rebuild is compared
against (go-fabric's `topology.Service.Snapshot`, go-fabric#676): a node a
client was shown and that is removed before its commissioning's rebuild
ran is told as removed. The
same graph serves the controller pages' `/controller/topology`. What
matterjs-server adds from route tables is left out, in go-fabric too.

### Thread networks

`get_thread_border_routers` answers the Thread border routers go-fabric's
registry knows from DNS-SD, each with the keys of matter.js's
`BorderRouterEntry` (`packages/thread-br-client/src/discovery/BorderRouterEntry.ts:15-54`
at `2fc8945be`). What a border router does not state is absent; `addresses`
and `sources` are always there.

`get_thread_diagnostics {ext_pan_id?, force?}` answers as matterjs-server's
(`WebSocketControllerHandler.ts:2394-2418` at `8e5c5ea4`). With `ext_pan_id` (16
hex digits, else 8) it waits for that network's batch, some seconds, and a first
part of it when the collection takes longer; without, it answers the cached
batches of all networks at once and starts collecting. `force` passes over the
cache, which holds a batch for an hour. `null`, or the empty list, when the
server asks no border router (without `--thread-diagnostics`).

Either command, answered or refused, opts the connection in to
`thread_diagnostics_updated`: every batch as it is collected, the latest of a
network winning on a slow connection.

A batch has the shape of matterjs-server's `ThreadDiagnosticsBatch`
(`packages/ws-client/src/models/model.ts:199-226` at `8e5c5ea4`). `source` is
`otbr-rest`, or `none` when no border router was asked. The values that belong to
MeshCoP do not occur, since the server does not use it, whatever dataset
is stored: `source` `meshcop` and the reasons `petition_rejected`,
`dtls_failed`, `no_credentials` and `meshcop_no_responses_yet`. The reasons that
do are `border_router_unreachable` (no border router with an address is known),
`no_source` (none of them has the REST API, where matterjs-server says
`no_credentials`), `rest_unreachable`, `rest_protocol`, `timeout`, `in_progress`
and `rest_no_responses_yet`. A batch that broke off after the first nodes keeps
them, has its reason and expires like a complete one; matterjs-server sends it as
complete.

### Diagnostic reports

Our extension (go-fabric's diagnostic reports; matterjs-server has no such
command), the same on `/ws` and on `/bridge/<key>`: `/ws` serves the
controller's reports, `/bridge/<key>` that device node's, both the
server's own kind `server` ([operations](operations.md#diagnostic-reports)).
A report is go-fabric's (schema `go-fabric.diagreport/v1`), its JSON
passed through unchanged; its meaning is go-fabric's
(`docs/guides/diagnostic-reports.md` at v0.41.0).

| Command | Args | Result |
| --- | --- | --- |
| `get_diagnostic_reports` | `{kind?, node_id?, fabric_index?, endpoint?, limit?}`, each a filter | `[summary]`, newest first; `[]` for none |
| `get_diagnostic_report` | `{report_id, variant?, format?}` | `{summary, variant, format, report}` |
| `diagnose` | `{kind, node_id?, fabric_index?, endpoint?, since?, variant?, format?}` | the new report, kept, as `get_diagnostic_report` answers |

- **`summary`**: `{id, kind, role, start, end, outcome, code?,
  responsibility?, summary?, trigger?, vendor_id?, product_id?, node_id?,
  fabric_index?, endpoint?}` — go-fabric's `diagreport.Summary`, with
  what the report concerns flattened: `node_id` an integer as every node
  id here (the controller's commissioned node; on `/bridge` the requestor
  of the node's OTA provider), `fabric_index`, `endpoint` (a command
  report). `kind` is go-fabric's (`pairing`, `reachability`,
  `composition`, `command`, `ota`, `camera`, `startup`; a later go-fabric
  may add one) or `server`; `role` is `controller`, `device` or `server`.
- **`variant`**: `public` (the default: every identifier replaced by a
  salted hash, fit for a public issue) or `full` (as recorded: every
  identifier, no secret). **`format`**: `json` (the default: `report` is
  go-fabric's report object) or `markdown` (`report` is go-fabric's issue
  text, a string).
- **`diagnose`'s `kind`**: on `/ws` `startup`, `reachability` and `update`
  with `node_id`, and `server`; on `/bridge` `startup`, `composition`,
  `reachability` with `fabric_index`, `command` with `endpoint` and
  optionally `since` (RFC 3339), `update` — the node's own without
  members, a requestor's with `node_id` and `fabric_index` — and
  `server`. The kinds and refusals are go-fabric-ui's report port
  (`fabricui.NodeReports`, `DiagnosticReportsOf` at v0.24.1), which the
  pages answer from too.
- **Refusals**: a kind the side does not cut, a member it does not take, a
  report not kept, an endpoint or fabric the side does not know and an
  update with nothing recorded are `InvalidArguments` (8); a node the
  controller does not hold, a missing `node_id` (0) included, is
  `NodeNotExists` (5). `InvalidCommand` (9) means one of two things: the
  side has no recorder for the kind asked (an error frame on a command
  that is in `capabilities`), or it has no report source at all (a test
  backend: the commands are then not in `capabilities`).
- **`report_id` on a failed commissioning**: the error frame of a
  `commission_with_code` or `commission_on_network` whose pairing go-fabric
  recorded carries `report_id`, the `id` of that pairing report, which
  `get_diagnostic_report` serves — so a client fetches the report that
  explains the failure without listing first. A failure go-fabric kept
  no report of has no `report_id` — among them a passcode refused before
  the search, which never reaches the pairing. With `ip_addr` it is the
  report of the last attempt. The key is
  additive, without an opt-in: matter-python-client parses an error frame
  into its `ErrorResultMessage` with `dataclass_from_dict`, which reads
  only the dataclass's fields unless `strict` is set, and the connection
  never sets it (`python_client/matter_server/client/connection.py:242-247`,
  `python_client/matter_server/common/helpers/util.py:303-336`,
  `python_client/matter_server/common/models.py:218-225` at `8e5c5ea4`;
  the same in the released 1.5.5 and 1.6.1), and matterjs-server's
  ws-client reads the keys it knows
  (`packages/ws-client/src/client.ts:1069-1078` at `8e5c5ea4`).
- **`diagnostic_report`** (`{event, data: summary}`): the head of every
  report kept from then on, to a connection that issued one of the three
  commands — an opt-in, as `get_network_topology`'s, so a client that does
  not know the event never receives it.
- **The server's kind** records each connection of both halves — its
  half (`/ws` or `/bridge`), the product tokens of its upgrade request's
  `User-Agent` (the name and version a consumer gives of itself; comments
  in parentheses and control characters dropped, cut to 160 bytes) and
  how it ended: the close status a client sent (not its reason text), the
  server's reason for ending it, or the read error of a dropped one
  without the connection's addresses — and lists the server's protocol
  numbers. A client's address and a `/bridge` node's key (the slug of its
  label) are attributes, hashed in the public variant and in its free
  text.

## Node data and values

The node data is matterjs-server's `MatterNodeData`: `node_id`,
`date_commissioned` and `last_interview` (local time,
`YYYY-MM-DDTHH:mm:ss.SSS000`), `interview_version` 6, `available`
(matterjs-server's rule, `Nodes.ts:122-137` at `8e5c5ea4`: the node's
connection state is Connected or Reconnecting, and a node restored from
storage at start has reported once — it was Connected since the server
started; a node commissioned while the server runs does not wait), `is_bridge` (an Aggregator in any endpoint's
DeviceTypeList), `attributes`, `attribute_subscriptions` (always `[]`),
`matter_version` (from SpecificationVersion, else estimated from
DataModelRevision) and `endpoint_parents`.

A stored node that failed to load (go-fabric keeps it in the registry with
its `LoadError`, not commissioned) is not a node on `/ws`: not in
`get_nodes`, `start_listening` or the node count, and every command
answers `NodeNotExists` for it — as matterjs-server, which registers only
matter.js's `peers.commissioned` at start (`ControllerCommandHandler.ts:1257-1274`
at `8e5c5ea4`) — except `remove_node`, which forgets it (see the
deliberate differences). The controller pages show it with its load error.

Values follow matterjs-server's conversion:

- the types and names are those of the Matter version the node states (1.6 or
  1.7, the newest served one that is not newer than the node), not those of the
  controller; what is sent to a group goes by the controller's version, 1.6;
- attribute values are tag-based: a struct is an object keyed by field id;
- command responses and event data are keyed by the camelCase field name;
- bytes are base64, enums and bitmaps numbers, epoch times the raw value;
- what go-fabric's model does not know, cluster or attribute, keeps the form
  its TLV decodes to (structs keyed by tag); the FeatureMap of such a cluster
  is `{}`;
- a value nested deeper than 64 levels, which no type of the model comes near,
  is `null`, in node data, answers and events; the log names the first one of
  a node (`fabricserver.node.value_too_nested`).

The conversion is go-fabric's (`client.EncodeJSON`/`DecodeJSON`, typed by
its generated cluster definitions). For the 16 clusters go-fabric has no
generated definition of (AccessControl, OperationalCredentials,
GroupKeyManagement, the Thread, camera, TLS and Joint Fabric clusters) the
server shapes go-fabric's untyped form by the snapshot's tables: names for
command responses and events, field ids for attributes, and on the way in
chip's typed prefixes for bytes, signed and float values.

The JSON Schema of the values is served at `GET /schema`
(`protocol/schema/schema.json`, generated with the go-fabric version in
`x-go-fabric-version`).

### Clusters outside the Matter model

The server also knows, always and without a flag, the clusters outside the
Matter model it has a definition of ([custom clusters](custom-clusters.md), and
go-fabric's `unittesting`), and reads and writes them by their types as it does the
standard ones: `read` and `write_attribute` by the attribute's type,
`device_command` by the command's name.

| Source | Clusters |
| --- | --- |
| Aqara | `0x115FFC0A`, `0x115FFC0B`, `0x115FFC0C`, `0x115FFC0F` |
| Eve | `0x130AFC01` |
| Heiman | `0x120BFC01`, `0x120BFE90`, `0x120BFE91`, `0x120BFE92`, `0x120BFE93`, `0x120BFEFF` |
| IKEA | `0x117CFC01` |
| Inovelli | `0x122FFC31` |
| NEO | `0x125DFC11` |
| TCL | `0x1334FC03` |
| ThirdReality | `0x130DFC02` |
| WAGO | `0x1534FC00` |
| Yeelight | `0x1312FC00`, `0x1312FC01`, `0x1312FC02`, `0x1312FC05`, `0x1312FC11` |
| ZIMI | `0x1522FC00`, `0x1522FC01` |
| draft, no vendor | `0x00000B04`, electrical measurement |
| connectedhomeip, for tests | `0xFFF1FC05`, UnitTesting |

Two vendors add attributes to a standard cluster: WAGO five to WindowCovering
(`0x15340001` to `0x15340005`), Apple twelve to Thermostat (`0x1349xxxx`).

- The `FeatureMap` of such a cluster is a number, not the `{}` of an unknown
  one.
- The definitions are matterjs-server's and, for UnitTesting, matter.js's, not
  the vendors' own; a device may differ.
- `GET /schema` has them. A cluster whose source states no revision says so in
  its description.
- The server's Debug log shows a value written to one of them as
  `[unjudged]`: the sources do not mark which values are secret.
- They are the controller half's alone. `/bridge` declares clusters of the
  Matter model only, and `GET /schema/declaration` has none of these.

## Events

`node_added`, `node_updated`, `node_removed`, `attribute_updated`
(`[node_id, "e/c/a", value]`, `null` for a removed attribute),
`endpoint_added`, `endpoint_removed`, `node_event`, `subscription_report`,
`subscription_ended`, `server_info_updated`, `server_shutdown` — matterjs-server's
shapes. The values of a node's first report after a start or a commissioning
are not sent as `attribute_updated`; they arrive in a `node_updated`. A
restored node becomes available in that `node_updated`; a commissioned node
can already be available in the commissioning's answer (it is Reconnecting
until its subscription is up). A node that was Connected and drops to
Reconnecting stays available and raises no event
(`ControllerCommandHandler.ts:1181-1200`). A change of a global attribute
(`AcceptedCommandList`, `GeneratedCommandList`, `AttributeList`,
`FeatureMap`, `ClusterRevision`) is an `attribute_updated` like any
other: the node data holds every attribute the device reports by its id,
as matterjs-server 1.6.2 forwards one by the id of matter.js's
`Global.attributes` (`PeerChangeBus.ts:27-28`, `:35-43` at `8e5c5ea4`).

Wherever an event appears — `node_event`, `subscription_report`, the answers
of `read` and `subscribe` — its `timestamp` and `timestamp_type` follow
matterjs-server's `convertEventToWebSocket` (`Converters.ts:769-779` at
`8e5c5ea4`): the epoch timestamp as type 1, else the system timestamp as
type 0, else the reception time in POSIX milliseconds as type 2. An event
that carried a delta goes out resolved when go-fabric resolved it
(`EventData.ResolvedTimestamp`: the delta added to the absolute time of the
last event before it in that ReportData message, on the same clock) — type 1
for a delta epoch, type 0 for a delta system timestamp —, else at its
reception time as type 2. A raw delta never goes out as a POSIX time. Where
this differs from matterjs-server's resolver, see the deliberate
differences.

The camera's events (schema 14) are not tied to `start_listening`; a
connection opts in by the commands it issues, before they run:

- `webrtc_callback` (`{event_type, webrtc_session_id, node_id, endpoint_id,
  fabric_index, data, client_session_key?}`, the key last as handler.ts:786
  spreads it after the data): only the
  connection whose `camera_start_stream` opened a session hears its
  signalling, with its key on every event, and gets the response naming the
  session before the first of them (`docs/websockets_api.md:1508`,
  `:2360-2364`). A session
  nobody owns — opened on the raw route — reaches every connection that
  issued `camera_start_stream`, `camera_provide_answer`,
  `camera_provide_ice_candidates` or `send_webrtc_provider_command`, without
  a key (`docs/websockets_api.md:2366-2374`; the order on the raw route:
  [Not yet adopted](#not-yet-adopted)). A camera command the controller's requestor
  refuses for a session it does not hold (go-fabric
  `camera.SignalRefused`, v0.19.0) is no event: matterjs-server forwards
  the requestor's offer, answer, ICE candidates and end alone
  (`packages/ws-controller/src/controller/WebRtcCallbackBridge.ts:51-122`
  at 8e5c5ea4); go-fabric logs it (`camera.requestor.refused`).
- `camera_session_ended` (`{node_id, endpoint_id, webrtc_session_id, cause,
  reason?, client_session_key?}`): to the session's owner, held while its
  start is unanswered and after the session's last `webrtc_callback`; a
  session nobody owns — one that ended because the connection that opened it
  closed included — to every connection that issued a `camera_*` command
  (`send_webrtc_provider_command` is none,
  `docs/websockets_api.md:2399`). Three endings
  send nothing (`docs/websockets_api.md:2404-2410`): the requester's own `camera_stop_stream`
  or `device_command` `EndSession`, the owner's connection closing (its
  sessions end on the camera), the server shutting down. An end of a
  session whose start failed is dropped: the client never learned its id.
- `camera_stream_evicted` (`{node_id, endpoint_id, kind, stream_id}`): to
  every connection that issued a `camera_*` command, the requester included
  (`docs/websockets_api.md:2431`).

## Delivery to slow clients

The send path works as matterjs-server's
(`packages/ws-controller/src/server/WebSocketConnection.ts` at `8e5c5ea4`): frames go to the socket at once until the
bytes in flight pass 1 MiB; then events wait in an ordered outbox drained
with a window. `node_updated` and `attribute_updated` coalesce (the latest
per node, per path); past the cap (1000, or 20 per node) the waiting
`attribute_updated` of a node that has more than 20 of them become one
`node_updated`, which holds their values; then the oldest
`node_event` and `subscription_report` frames are dropped, and a subscription
that lost a report ends with `subscription_ended` (see the
[differences](#deliberate-differences-from-matterjs-server)); `node_added`,
`node_removed`, `endpoint_added`, `endpoint_removed` and
`subscription_ended` are never dropped, and more of them than the cap close
the connection, as do more waiting `thread_diagnostics_updated` of different
networks, and a write without progress for 5 minutes. Responses
are never queued, but they are bounded: a client that leaves more than 16
MiB of responses unread (twice its largest response, when that is
larger) is disconnected (`ws.closed_overflow`); one response always goes.
A camera's `webrtc_callback` events are not queued either, and do not count as
responses: up to 1 MiB of them is under way to a connection. A session's owner
that is further behind gets the next one when there is room; what the camera
sends meanwhile waits, up to 1024 signals and 1 MiB, and past that the session
ends with the cause `signal_overflow`, and only the session. The signals of a
session nobody owns are dropped for a connection that is further behind
(`ws.dropped`), its `end` never.
A ping goes to every connection every 30 seconds, which
keeps an idle one open through a proxy; a client that
answers neither a ping nor sends a message for three pings in a row is
disconnected (a ping sent while the connection queues, or while the server
does not read from it, does not count).
Metrics: `ws.connections`, `ws.queued_bytes`, `ws.dropped`,
`ws.closed_overflow` (expvar, prefix `fabricserver.`). When a connection has
caught up, the log says how many events it lost (`fabricserver.ws.drained`).

At most `--max-connections` clients (32 by default,
`controllerapi.Options.MaxConnections`) are served at once; one more gets
HTTP 503 before the upgrade, a limit matterjs-server does not have.

Requests are answered concurrently, at most 64 at once per connection, and
within a budget of 32 MiB of requests per connection: a request holds
its bytes until it is answered, and 64 bytes more for each element of its JSON,
which is what decoding makes of a list of small ones. On `/ws` a request whose
`args` hold more than 65,536 elements is refused (8); no message to a device
has room for as many. A request of at most 64 KiB that finds the
64 slots or the budget taken runs in a lane of its own, at most 16 such
requests at once, so a short request (a bridge host's `result`) is answered
while long ones wait — as long as fewer than 16 short requests wait in
that lane: the lane is keyed on size, not on the command, so a bridge host
that pipelines 79 or more `set`s behind a running `declare` (63 slots + 16)
fills it, and a `result` behind them waits for the declaration, whose
duration is go-fabric's batch cost (go-fabric#694). Only when that lane is
full too, or a larger request
does not fit, does the server stop reading from that connection until one
is answered (backpressure; requests are read in arrival order, so one
behind the request that waits waits as well; one request always runs,
however large). Nothing is closed: while the server is not reading, the
pings it sends do not count (it reads no pong then); a client that died
meanwhile is found once it reads again. With the response bound above,
the camera signals' 1 MiB, the lane's 1 MiB of frames (about 33 MiB decoded,
when they are nothing but small elements) and the one frame of up to 16 MiB
the reader holds while it waits, a `/ws` connection holds at most about 98
MiB, and one of ordinary requests far less. Both halves, `/ws` and
`/bridge`, read this way.

## Extensions

Ignorable by a client that does not know them:

- `capabilities` in `server_info`: the commands this server answers;
- `details: true` on `ping_node`: one result per address of the record
  instead of `{ip: reachable}`, ordered by IP, then port —
  `[{ip, port, reachable, round_trip_ms?, error?}]`, `round_trip_ms` the
  answered attempt's round trip (fractional milliseconds), `error` the last
  attempt's error when none answered (Go client: `PingNodeAddresses`);
- `tc_version` and `tc_acknowledgements` on the commissioning commands, and
  `terms` on their error ([Terms and conditions](#terms-and-conditions));
- `basic` on `open_commissioning_window`
  ([Basic commissioning window](#basic-commissioning-window));
- `forget: true` on `remove_node`: the node is removed even when its device
  does not answer or refuses (see the
  [differences](#deliberate-differences-from-matterjs-server); Go client:
  `ForgetNode`);
- the command `update_operational_certificate`, and `certificate` on its error
  ([Renewing a node's certificate](#renewing-a-nodes-certificate));
- `ip_addresses` on a commissioned `matter` node of
  `get_network_topology`: the node's known addresses (a test node has
  none);
- `GET /schema`: the JSON Schema of the values; a property whose value
  the snapshot marks secret (matter.js's `isSecret`: a credential, a PIN,
  a key) carries `"x-secret": true`, also in `GET /schema/declaration`;
- `GET /health`: `{version, healthy, status, node_count}`, with the bridge half
  `device_count`, and `missing` while a part does not serve (`part`, `state`,
  `reason`, `since`). `healthy` is true, and the answer 200, while one half
  serves; `status` tells `ok` from `degraded`, and names `unavailable` and
  `stopping`, which answer 503 ([operations.md](operations.md#what-a-start-does));
- 503 on `/ws`, `/bridge` and `/ota-upload/<id>` while their half does not run;
- the diagnostic report commands and their event `diagnostic_report`
  ([Diagnostic reports](#diagnostic-reports)), on both halves;
- the bearer token (see operations).

Not on `/ws`: the controller's kept onboarding codes
(`--controller-keep-onboarding-codes`, #74). `/ws` has only the optional
bearer token, weaker than the pages' admin gate, and matterjs-server at
`8e5c5ea4` has no command for it (no hit for `onboarding` outside the
payload decoder in `packages/ws-controller/src` and
`packages/matter-server/src`); the inventory is served by the controller pages only, with
`Options.Admin` (501 in token mode).

## Not yet adopted

What matterjs-server 1.6.2 states and this server does not do yet; each waits
on go-fabric ([#215](https://github.com/thingfabric/go-fabric-server/issues/215)):

- `send_webrtc_provider_command`: matterjs-server holds the events of a session
  the command opens, on the connection that sent it, until the response is out
  (`docs/websockets_api.md:1508`, `:1998`). Here a `webrtc_callback` of that
  session can come before the response that names it.
- `camera_provide_ice_candidates` by `webrtc_session_id`: matterjs-server sends
  the candidates in as few invokes as fit one Matter message
  (`docs/websockets_api.md:1785`). Here they go out as one; by
  `client_session_key` they are split.
- `camera_provide_ice_candidates` by `client_session_key`: matterjs-server
  checks before each invoke that the key still names the session
  (`docs/websockets_api.md:1785`). Here it is checked before the first.

## Deliberate differences from matterjs-server

- `commission_on_network` refuses a `filter` beyond its field (a 4-bit
  short or 12-bit long discriminator, a 16-bit vendor id, a 32-bit device
  type) with `InvalidArguments`; matterjs-server passes the number on
  (`WebSocketControllerHandler.ts:1415-1433`).

- `camera_provide_ice_candidates` by key while the start runs: the queued
  candidates go to the camera in one go-fabric `Session.ProvideICECandidates`
  after the response, which go-fabric splits into messages that fit
  (`controller/camera/session.go:186-258` at v0.18.0), and every queued
  command is answered with that call's one outcome; matterjs-server answers
  each command with the first failure among the sends that carried its
  candidates (startingSessionSignalling.ts:178-227). The queue keeps the
  arrival order (`docs/websockets_api.md:1784`): a connection reads its next
  frame once the previous one registered its start or its keyed candidates.
  For a session that is open, the candidates of a later command go out after
  those of an earlier one, by key and by id, as in matterjs-server
  (`docs/websockets_api.md:1785`).
- A backend started without a camera service (`controllerapi.Services.Camera`
  nil) leaves the eight camera commands out of `capabilities` and answers
  them `InvalidCommand` naming the missing service. matterjs-server composes
  its camera controller endpoint unconditionally (ControllerNode.ts:147) and
  reaches its camera streams on every camera command (handler.ts:714,
  :2016, :2218, :2248, :2259, :2277); the daemon always composes the service
  (`internal/daemon/run.go`, the controller block of `Run`: `cfg.Camera`
  and `camera.New`), so the state is a test backend's only.

- `ping_node` answers `{ip: reachable}` from go-fabric's
  `client.Node.PingAddress`, not from ICMP echoes: the daemon runs without
  raw sockets. Each address of the node's record is probed in parallel, up
  to `attempts` times, with an empty Matter read over the session the
  server holds, sent to that address; nothing migrates. An IP is reachable
  when any of its ports answered. matterjs-server's `pingIp` is an ICMP
  echo (the system `ping`/`ping6`, `packages/ws-controller/src/util/network.ts:19-37`), independent of any Matter session
  (`packages/ws-controller/src/controller/ControllerCommandHandler.ts:2748-2787`
  at `8e5c5ea4`: `getNodeIpAddresses(nodeId, false)`, then
  `pingIp(ip, 10, attempts)` per IP; a connected node without an answered
  ping is only logged), so a node without a session does not fail closed:
  the server falls back to one session-opening read of
  `DataModelRevision`, up to `attempts` times, and its outcome answers
  every address (with `details`, the read's round trip, or its error). A
  closed or uncommissioned node keeps its errors.
- `commission_with_code` and `commission_on_network` answer the node when
  something fails after the device joined ([Commands](#commands)).
  matterjs-server answers `NodeCommissionFailed` then
  (`ControllerCommandHandler.ts:2549-2553`, `:2593-2598` at `8e5c5ea4`).
- `remove_node` of a node that failed to load forgets it locally (go-fabric
  `client.Registry.Forget`: its rows and its peer go, no fabric operation
  reaches it) and answers success, without `node_removed` (no `node_added`
  announced it); matterjs-server answers `NodeNotExists`
  (`ControllerCommandHandler.ts:2789-2792` at `8e5c5ea4`: such a node never
  enters its `#nodes`), so its record stays for good there (#75).
- `remove_node` keeps a node whose device was not told: when the device is not
  reached or refuses, the command answers the error and the node stays
  listed. matterjs-server then removes the node locally and answers success:
  at once for a node that is not connected, without contacting it, and after
  a failed attempt for any other; with `--disable-auto-subscription` it
  always makes the attempt first
  (`ControllerCommandHandler.ts:2789-2820` at `8e5c5ea4`). The device keeps
  the fabric there until a factory reset. Here a client asks for that with
  `forget: true`, which the `details` of the failed command name: for a device
  that is broken, gone or was reset. The server tries the device once more, for
  30 seconds at most, and then drops the node whether the device was not reached
  or refused, with a warning in the log. A device that still holds the fabric
  needs a factory reset before it can be commissioned again. Without the
  argument nothing changes.
- A removal goes on without the client that asked for it, for two minutes at
  most after it disconnected. One the server's stop cut short is not forgotten:
  after the restart
  the node is listed with `available: false` and not connected
  (go-fabric `client.Node.DecommissionUnfinished`), because its device may
  have left the fabric. Another `remove_node` removes it from the device or,
  when the device is not reached, forgets it locally with a warning in the
  log. A device that was only switched off then still holds the fabric and
  needs a factory reset. A device that refuses keeps its node.
- `set_acl_entry`, and `write_attribute` to the same list (`0/31/0`), refuse a
  list that would lock this controller out of the device, with
  `InvalidArguments` and before anything is sent. One entry has to give
  `controller_node_id`, or with no subjects every node of the fabric,
  `Administer` (5) through `CASE` (2) without targets. matterjs-server writes
  such a list (`ControllerCommandHandler.ts:3095-3144` at `8e5c5ea4`); the
  device then refuses it everything, `remove_node` too, until a factory reset.
- A subscription of a client (`subscribe`) that lost a `subscription_report`
  because the client read too slowly ends with `subscription_ended`, after the
  reports still queued. matterjs-server drops the report and goes on
  (`docs/websockets_api.md:2248-2250` at `8e5c5ea4`), so a value reported only
  once stays wrong at the client. A client subscribes again, as after every
  `subscription_ended`, and the answer has the current values.
- A connection that leaves more than 16 MiB of responses unread (twice its
  largest response when that is larger) is closed; matterjs-server sends
  responses without a bound until its 5-minute watchdog
  (`WebSocketConnection.ts:155-158` `sendReliable` → `#directSend`,
  watchdog `:68`, at `8e5c5ea4`).
- The requests of one connection hold at most 32 MiB, counted as decoded,
  while they are answered; beyond it the server stops reading from the
  connection until one is answered. matterjs-server has no
  such budget.
- A missing or non-numeric `node_id` is `InvalidArguments` for every command
  (matterjs-server answers `UnknownError` for some), as python-matter-server
  does. A `node_id` of a class that can never name a node is
  `NodeNotExists`, not `InvalidArguments`: the node id classes are go-fabric's
  to name.
- Path ids are checked against their width (endpoint ≤ 0xFFFE, cluster and
  element ≤ 0xFFFFFFFE), not against matter.js's id classes.
- Name-based struct keys are the matter.js property names only;
  matterjs-server additionally writes chip's acronym-preserving alias where
  it differs.
- `write_attribute` changes the node data with the device's next report;
  matterjs-server does at once what it wrote to a named endpoint without a
  timed timeout (`docs/websockets_api.md:622-624`).
- A fabric-scoped list's value is checked fail-closed: a FabricIndex
  that is no index (other than a number or a decimal or `0x` string),
  another value in the list's place and an entry in another form than an
  object answer the refusal, where matterjs-server leaves them to its converter and the
  write (`docs/by_design.md` B29).

- `enable_auto_subscription`'s choice persists in the node's settings
  (go-fabric's `SetAutoSubscribe`) while the server runs with
  `--disable-auto-subscription`; matterjs-server forgets it on a restart. A
  start without the flag switches every node on, as matterjs-server's does.
  It also stays on when a `resync_icd` cannot switch it back on;
  matterjs-server's node is then off (`docs/websockets_api.md:939-941`). When
  the switch itself fails — the first read of a node just paired — the setting
  is on without a subscription: `disable_auto_subscription`, then
  `enable_auto_subscription` tries again.
- A field a command's payload has and the model does not name is refused with
  `InvalidArguments`; matterjs-server keeps it
  in the payload it hands to matter.js
  (`packages/ws-controller/src/server/Converters.ts:215-217`). A misspelt
  field is an error, not a command without it.
- Two identical `device_command`s in flight on one connection are two
  commands to the device; matterjs-server sends one and answers both with its
  result
  (`packages/ws-controller/src/controller/ControllerCommandHandler.ts:2408-2444`).
  Two `Toggle`s toggle twice.
- `set_thread_dataset` refuses a dataset that is hex but no MeshCoP TLVs;
  matterjs-server checks the hex only.
- `get_all_credentials` and `set_thread_dataset` answer more about a Thread
  dataset than matterjs-server does ([Thread datasets](#thread-datasets)).
- `get_thread_diagnostics` has diagnostics only with `--thread-diagnostics` and
  only over REST; a stored Thread dataset does not help it
  ([Thread networks](#thread-networks), [by_design.md](by_design.md) B39).
- `commission_on_network` with `ip_addr` answers a refused attestation of
  the device at that address at once; matterjs-server searches first and
  answers the same reason unless the search commissions a device. An IPv6 link-local address is ignored here
  (fe80::/10), as matterjs-server ignores one whose string starts with
  `fe80`.
- `data_versions` leaves out a cluster whose version the device did not
  state; matterjs-server answers 0 for it. A version of 0 the device did
  state is in both.
- `discover` answers the keys a device announced; matterjs-server fills
  absent ones with defaults (`""`, `0`, `-1`). The python client's
  `CommissionableNodeData` has a default for every key.
- A float value of the TLV's 4-byte form is the shortest decimal that reads
  back as that float (`0.1`), not the double expansion matter.js's
  JavaScript number prints (`0.10000000149011612`).
- `--default-fabric-label` is trimmed (blank is no pin) and refused at
  start beyond 32 bytes, naming the flag; matterjs-server trims the pin and
  cuts it to 32 bytes (`packages/matter-server/src/MatterServer.ts:178-181`,
  `normalizeFabricLabel` in `ConfigStorage.ts:50-53`). A
  pin is the operator's statement: a silently different label on every
  device's fabric list is what a pin exists to prevent.
- `camera_session_ended` may carry `cause: "signal_overflow"`: go-fabric's
  own end cause (`camera.EndSignalOverflow`, the session ended because its
  signals were not read while the camera kept signalling,
  `controller/camera/service.go:117-122`, `controller/camera/types.go:233-236` at v0.25.0),
  which matterjs-server does not spell. A camera command after the
  server's camera service closed answers `NodeNotReady`; matterjs-server
  has no command error for a stopping server, it closes the socket 1001
  "server shutting down" (WebSocketControllerHandler.ts:424-426).
- The argument log: matterjs-server logs every request at debug with its
  `args` masked by a list of field names (`"[redacted]"`,
  `packages/ws-client/src/logging-redaction.ts:25-48`, `:151-154`,
  `:238-244`; called at WebSocketControllerHandler.ts:934-937), plus the
  WebRTC secrets: an ICE server's `username` and `credential`
  (`logging-redaction.ts:87`) and the SDP's `a=ice-ufrag`/`a=ice-pwd`
  lines (`logging-redaction.ts:103-107`, `:180-185`). This server
  logs `args` at debug for `device_command`, `write_attribute` and
  `write_atomic_attribute` only,
  judged by the model: a payload member or attribute the snapshot marks
  `isSecret` is `"[redacted]"` (null stays null), structs and lists are
  walked, a member is matched by every spelling the encoder accepts, and
  what the model cannot judge (an unknown cluster, command or attribute, a
  value of another shape, a struct the tables do not resolve, a member the
  model does not define, a top-level member no handler reads) is
  `"[unjudged]"`; the `ice-ufrag`/`ice-pwd` lines of an SDP string are
  masked as matterjs-server masks them, and the text is cut after 4 KiB. The ICE server's `Credential`
  carries the snapshot's mark and is `"[redacted]"`; its `Username` has no
  mark and is logged. Every other command logs no argument; the raw frame
  is never logged. `fabricserver.ws.error` logs an error's details as the
  client gets them: no refusal of an argument quotes the value, in the answer
  or in the log, whichever command it is; it names the place and what was
  expected (`pinCode: want bytes as base64`, `argument setup_pin_code: number
  is not a valid uint32`). matterjs-server logs every response at debug as
  well, its secrets masked by a second list of field names, except those of
  `start_listening`, `get_network_topology`, `camera_snapshot` and
  `open_commissioning_window`, whose content it leaves out
  (`packages/ws-client/src/logging-redaction.ts:69-79`, `:157-160`,
  `:250-252`; called at `WebSocketControllerHandler.ts:1138-1144`); this
  server logs no response.
- A controller's image of a node is bounded: go-fabric's
  `client.DefaultMaxImageBytesPerNode`, 32 MiB (`controller.Config.MaxImageBytesPerNode`
  0, `controller/controller.go:292-305`, `controller/client/image_bounds.go:28`
  at v0.25.0). A report above it is not applied and is logged once per
  node at Warn,
  `matter.controller.client.image_quota_reached`; the server sets no
  other bound and has no flag for it.
- A controller's write that leaves its cluster as it was advances no
  DataVersion and is reported to no subscriber (go-fabric
  `CHANGELOG.md:620-621` at v0.25.0), so it raises no `attribute_updated`.

- On a commissioning, `node_added` can say `available: false` while the
  answer says `true`: go-fabric fires `Hooks.Commissioned`
  (`controller/client/fabricops.go:273-275` at v0.28.0), which adds the
  node to the cache, before it starts the node (`:277`); a `node_updated`
  with `true` follows. matterjs-server sends `node_added` and the answer
  with the same `available`, read at registration after the commission
  returned (`ControllerCommandHandler.ts:2595`, `:2600`;
  `WebSocketControllerHandler.ts:515-519`, `:1362`; `Nodes.ts:104-106` via
  `ControllerCommandHandler.ts:1096`). To align later.
- A change that lands in the same refresh pass as a node's first
  Connected goes out in `node_updated` only: the pass diffs against the
  entry before it, which was not yet primed (`controllerapi/cache.go`,
  `applyLocked`). matterjs-server forwards every change after its change
  bus latched the peer as `attribute_updated` (`PeerChangeBus.ts:137-148`,
  `:190-194` at `8e5c5ea4`). No value is lost: `node_updated` carries all
  attributes.
- The latch that ends a node's wait for its first report is go-fabric's
  Connected, which needs a session besides the active subscription
  (go-fabric `controller/client/network.go:668` at v0.28.0); matterjs-server
  latches on the subscription becoming active (`PeerChangeBus.ts:84-90`).
- The network topology's `available` stays go-fabric's, Connected only
  (`controller/topology/image.go:68` at v0.28.0), where the node data's `available`
  counts Reconnecting too. Whether matterjs-server's topology differs is
  open: it reads `node.available` (`NetworkTopologyService.ts:221`, `:328`),
  and where that node comes from was not traced.

- `update_node`'s `software_version` is checked before the node and
  refused with `InvalidArguments` (8) naming it when it is missing or
  null, a string other than decimal digits, a JSON number that is no
  integer (`2.0`, `1e3`, `2.5`), 0, or above 4294967295 — so a bad version
  on an unknown node is 8, not 5. matterjs-server reads a string with
  `parseInt`, so `"1.2.3"` updates to version 1, and passes a number
  through (`WebSocketControllerHandler.ts:2629-2633`, `:2631`).
- A `node_id` that names no node (a group id) is `NodeNotExists` (5) in
  `check_node_update`, `update_node` and `write_atomic_attribute`, as in
  every command here but `device_command` and `write_attribute`, which take a
  group ([Groups](#groups)); matterjs-server answers `InvalidArguments` (8) for
  them (`WebSocketControllerHandler.ts:339-347`, `:2626`, `:2632`).
- Error texts name a node by its decimal id (`Node 5 is not connected`),
  in every command (`controllerapi/cmd_node.go`); matterjs-server's OTA
  texts write `@<fabric index>:<node id in hex>`, `?` for an unknown
  fabric index (`ControllerCommandHandler.ts:3238`, `:3248` via
  `formatNode`, `:646-648`, and
  `packages/ws-controller/src/util/formatNodeId.ts:18-22`).
- Attestation stays strict with `--enable-test-net-dcl` (`docs/by_design.md` B28): a Certification Declaration whose
  VendorID or ProductID cannot be checked against a device that did not
  report them refuses the commissioning; matterjs-server 1.6.2 accepts it
  in test-net mode (`isTestNetAcceptedError` and `attestationRefusalOf`,
  `ControllerCommandHandler.ts:360-394`).
- A device certificate is checked for revocation against the sets of
  `--revocation-sets-dir` only, never against the ledger; a listed one refuses
  the commissioning with reason `attestation-rejected`, the details naming
  `CertificateRevoked`. A missing directory stops the start, and the files of
  `--certificates-dir` stay after they are read (`docs/by_design.md` B32).
- An uploaded image is offered and delivered without
  `--enable-test-net-dcl` (going ahead of matterjs-server):
  matterjs-server 1.6.2 runs on matter.js v0.18.2, whose update check and
  provider take a local image only when test images are allowed
  (`packages/protocol/src/dcl/DclOtaUpdateService.ts:394-407` and
  `packages/node/src/behavior/system/software-update/SoftwareUpdateManager.ts:649-655`,
  both at v0.18.2), and refuses `initiate_ota_upload` without the option
  (`OtaUploadRegistry.ts:144-148`, `docs/websockets_api.md:2082-2084`).
  Here the check and the provider select the same images
  (`controller/softwareupdate/manager.go:1793-1805` at v0.35.0), so an
  offered upload is one the device gets.
- `check_node_update` answers `null` for a check that failed, as
  matterjs-server does (`ControllerCommandHandler.ts:3219-3222`; an unknown
  node is `NodeNotExists` in both, `:3189`); here the failure is logged at
  warning with the products whose check failed
  (`fabricserver.ota.check_failed`).
- `update_node`: the update manager's refusal (a node not applicable, its
  vendor or product not the update's) is `UpdateError` (11) with go-fabric's
  text, which Home Assistant's update entity handles; matterjs-server 1.6.2
  answers matter.js's refusal (`OtaUpdateError`) with `UpdateError` too, with
  matter.js's text (`ControllerCommandHandler.ts:3271-3284`). A node whose
  update the manager already runs is refused with `UpdateError` ("already
  in the process of updating (state: in-progress)") besides the `0/42/2`
  check.
- A consent given by `update_node` survives a restart of the server
  (going ahead of matterjs-server): matter.js keeps it in
  memory (`Internal.consents`,
  `packages/node/src/behavior/system/software-update/SoftwareUpdateManager.ts:1557-1558`
  at v0.18.2); go-fabric keeps it in the controller's database
  (`controller/ota_consents.go:16-19` at v0.35.0). It goes when the
  update is done, 24 hours after a failed one, or when its node is deleted
  or gone (`controller/softwareupdate/manager.go:295-302`, `:2456-2457` at
  v0.35.0).
- UnitTesting's `structAttr`: every field is optional and there is no field 8;
  in matterjs-server the fields 0 to 7 are mandatory and field 8 is optional
  (`packages/custom-clusters/src/clusters/unit-testing.ts:30-55`). A write that
  leaves a field out goes to the device here.
- No `--ota-provider-dir`: matterjs-server's imports the directory's
  images and deletes them, and needs the test net
  (`packages/matter-server/src/ota.ts:14-61`); the upload route covers a
  local image.

`docs/by_design.md` keeps each deliberate difference with its reason.

# The bridge half (`/bridge`)

The door for a host that is not written in Go: it declares devices by name,
sends state deltas and answers what a controller asks of them. The daemon
runs one bridge node per device node — the `--bridge-*` one and each node
of its registry, created in the pages (see operations) — each with its own bridge half, and a half drives
go-fabric's device kit one-to-one: a declaration is `device.New` with the
typed `<cluster>def.Declare` of each cluster, a delta is the typed server's
`Set`, a write veto is `OnWrite`, a host-answered command is
`Handle<Command>`, a change is `OnChanged` with its `contract.Change.Origin`.
A Go host embeds go-fabric instead (go-fabric's `docs/guides/host-view.md`).

## Connection

- The same envelope, codec and send path as `/ws`, the same token rule.
- **One path per device node.** `/bridge/<key>` feeds the node of that key
  (`default` for the `--bridge-*` node, a registry node's key for another);
  `/bridge` feeds the default node. A registry node's path answers from its
  creation in the pages to its deletion; an unknown key is 404, and a
  connected client of a node that is deleted receives `server_shutdown`.
  An erase in the pages sends `server_shutdown` too; the same path
  answers again once the new node runs (uncommissioned, its endpoints
  assigned anew on the next `declare`). Which bridged device goes to which
  node is the client's decision.
- On connect the bare `server_info`: `{bridge_schema_version: 5,
  sdk_version, capabilities, node}`; `node` is the key of the node the
  connection feeds (additive, so it did not move the number). The bridge
  half's schema number counts on its own, from 1, and moves on a change a
  client must follow: 2 since 0.14.0 (`device_key` in place of
  `device_address` and `channel_address`), 3 since 0.25.0 (a node opens its
  pairing window on request, and `pairing_codes` is `null` while none is open),
  4 since a `result` has to say what it answers and the server checks a
  lock's PIN codes before it asks the host (below), 5 since a declaration no
  longer frees what is kept of the keys it leaves out, and refuses a device it
  cannot build in that device's entry instead of whole; its values apply also
  when it is the same as the last one.
- **One bridge client at a time, per node.** A node has one author. A second
  connection gets one error frame, `{"error_code": 200, "details": "the
  bridge half has a client; one bridge client at a time"}`, and the close
  status 4409; the holder's connection id, address and connect time are
  logged server side only (`fabricserver.bridge.refused`). The next client is
  served once the holder is gone: at once when its connection was closed, within
  2 minutes when it died without a close (a ping every 30 seconds, closed once
  three in a row go unanswered), and within 5 when more than 1 MiB waited to be
  sent to it.
  Clients of different nodes do not exclude each other. At most four such
  refusals run at once; a further second client gets HTTP 503 before the
  upgrade (`fabricserver.bridge.refused`, logged at most once per 10
  seconds with the count not logged).
- Events reach the client after its `start_listening` was answered;
  `server_shutdown` reaches it either way.
- A node that holds a fabric is pending after the daemon's start until
  its client's first `declare` is applied (operations, *A device node's
  start*): the node starts with that declaration, so the subscriptions it
  re-establishes are primed with the declared devices, and the `declare`
  answers once it runs, with the endpoint numbers. Until then the client
  is served as usual, but `node_info` lists no device and no window (the
  node serves no topology before its start). Without a `declare` the node
  starts after 2 minutes.

- **Without a client for 2 minutes** the devices are not reachable: no one
  would switch anything. `reachable` is served false, and what the server
  would otherwise answer itself, a controller's command or write of a device's
  cluster, fails with FAILURE, as what the host answers does at once without a
  client. The time starts when the last client that spoke for the devices is
  gone, or with the daemon, and ends with the next `start_listening`, `declare`,
  `set` or `host`; a connection alone does not end it. From then on the devices
  are served as their client states them (`reachable` as last stated), after a
  `declare` with the values it states. The log says
  `fabricserver.bridge.client_away` and `client_back`. What go-fabric serves
  beside the device's own clusters goes on: NodeLabel, Identify, group
  membership, scenes and bindings. A write of the value an attribute already has
  succeeds, since it changes nothing.

### What a host does after a lost connection

The daemon restarts, a network drops, a container is updated: a host's
connection ends sooner or later, and the devices depend on the host coming back.

1. **Connect again, with a growing pause.** Start at a second, double up to a
   minute, and shorten each pause by a random part, so many hosts do not come
   back at once. Start over at a second after a `declare` was answered. Notice a
   dead connection too: send pings, or take the daemon's (every 30 seconds) as
   the sign of life.
2. **A refused second connection is no fatal error.** The error frame with code
   200 and the close status 4409, or HTTP 503 before the upgrade, mean that the
   node has a client. It is often the host's own former connection, which the
   daemon has not yet given up (above). Wait and connect again. If it lasts
   longer than five minutes, another host feeds the same node: tell the user.
3. **Listen, then declare.** `start_listening` answers what the daemon serves,
   including what controllers changed while the host was away and the daemon ran
   on; no `changed` event comes for that later. The host decides what it takes
   over and switches its devices. After a restart of the daemon the list is
   empty.
4. **Declare every device with its current values**, `reachable` included, not
   with those of the host's own start: what a declaration states wins over what
   the daemon holds, also when the declaration is the same as before. Declare
   once the devices are known; what is missing leaves the node (below).
5. **Read the `error` of every entry**, and go on with `changed`, `write` and
   `command` events as before. A call unanswered when the connection ended may
   or may not have taken effect; the declaration settles it.

[`examples/bridge-python/`](../examples/bridge-python/) does this.

## Commands (host → node)

`declare`, `set`, `host`, `remove` and `forget` take effect in the order a
connection sent them, whether or not the client waits for each answer: the
commands of one device one after the other, and a `declare` after everything
before it and before everything behind it. The commands of different devices
run beside each other, so one slow device holds up only its own. Every other
command is answered as it comes and may overtake them: a `start_listening`
sent behind an unanswered `set` need not show its value.

| Command | Args | Result |
| --- | --- | --- |
| `server_info` | — | the `server_info` object |
| `start_listening` | — | `{devices: [{key, type, endpoint, reachable, clusters: {<Cluster>: <state>}}]}`, then events |
| `declare` | the declaration document (below) | `{devices: [{key, action, endpoint, error?}], removed: [key], withheld?: [{key, device_type, spec_level}]}` |
| `set` | `{device, cluster, patch}` | `{}` |
| `host` | `{device, name?, reachable?, label?}` | `{}` |
| `remove` | `{device}` | `{}` |
| `forget` | `{device}` | `{device}` |
| `result` | `{correlation, ok? \| error: {status?, cluster_status?}, response?}` | `{}`; `status` and `cluster_status` are 0–255, another value is refused and the event stays pending, as is a result with none of `ok`, `error` and a command's `response` |
| `pairing_codes` | — | `{qr_code, manual_code, window, generation}`: the codes that pair now, those of the open window. `window` is go-fabric's `WindowKind` (`none`, `own`, `basic`, `enhanced` or `administrator-basic`), `generation` its `WindowSnapshot.Generation`, the last window's while none is open; it counts within one run of the node and starts again after a daemon restart, so a client compares it only within one run. The codes are the fresh window's own for a window opened with `open_pairing_window` or on the pages, the configured ones for the node's own window (`--bridge-window-while-unpaired`) and an administrator's basic window. They are `null` while no window is open, since no code pairs then, and for an administrator's enhanced window, of which the node holds only the verifier |
| `open_pairing_window` | `{timeout?}` | as `pairing_codes`, of the window it opened: on a fresh passcode and discriminator, for `timeout` seconds (180–900, default 900). The window closes on its timeout, once a controller has paired, or with `close_pairing_window`. It replaces an open window of the node's own, one opened on the pages included; while an administrator's window is open it is refused (`UnknownError`), and `NodeNotReady` before the node has started |
| `close_pairing_window` | — | `{}`; closes the open window, whoever opened it; without one it does nothing |
| `node_info` | — | `{aggregator_endpoint, devices: [{key, endpoint, device_type, name, reachable}], fabrics: [...], commissioning_window: {open, own}, subscriptions}` |
| `surface` | — | the node's surface report, go-fabric's `surface.Report` (below) |
| `get_diagnostic_reports`, `get_diagnostic_report`, `diagnose` | as on `/ws` | the node's diagnostic reports and the server's own ([Diagnostic reports](#diagnostic-reports)); `NodeNotReady` (3) before the half is bound to its node |

### `declare`

Names, not ids; every name is matched without regard to case. A device
whose declaration states the same as the last one — members in any
order, names in any case — is `unchanged`: it stays in place, with its
subscriptions. A declaration states current values, so those of an `unchanged`
device are applied as well: the attributes in `initial`, `name` and `reachable`
win over what a `set`, `host` or a controller left since, and only what differs
is reported. What the declaration does not state stays as it is. A device that
does not take the values (a limit changed since) is `replaced`. A member given
twice in an object is refused:

```json
{"devices": [
  {"key": "zendure-1", "type": "ElectricalSensor", "name": "Zendure", "vendor": "Zendure",
   "device_key": "SN1", "reachable": true,
   "clusters": {
     "PowerTopology": {"features": ["NodeTopology"]},
     "ElectricalPowerMeasurement": {"features": ["AlternatingCurrent"],
       "initial": {"powerMode": 2, "numberOfMeasurementTypes": 1, "activePower": 1234, "accuracy": [...]}},
     "PowerSource": {"features": ["Battery"], "initial": {"order": 0, "batPercentRemaining": 180}}}},
  {"key": "light-1", "type": "OnOffLight", "name": "Lamp",
   "clusters": {"OnOff": {"initial": {"onOff": false}, "handle_writes": false, "handle_commands": ["Toggle"]}}}
]}
```

- `key` is the host's stable key: the device keeps its endpoint number under
  it across restarts; at most 256 bytes. `device_key` (optional, at most
  256 bytes) groups the declarations that are one physical device
  (go-fabric's `device.Options.DeviceKey`, `device.KeyOf`): their endpoints
  share one ConfigurationVersion raise. It is opaque, never served, and
  part of what a declaration declares (a changed key replaces the device);
  absent or empty, the device is its own. A bridged device's
  BridgedDeviceBasicInformation serves only what the declaration states
  (go-fabric v0.37.0): VendorName from `vendor`, NodeLabel from `name` (or
  a written `label`), and VendorID, ProductID, ProductName and
  ProductLabel from the `initial` of a declared
  `BridgedDeviceBasicInformation` cluster (`vendorId`, `productId`,
  `productName`, `productLabel`); a stated VendorID of 0 or above 0xFFF4,
  or ProductID 0, refuses the device. A `uniqueId` stated there is served in
  place of the one go-fabric derives (from v0.46.0); it must not be empty,
  and no other bridged endpoint of the node may have it. A stated empty
  string is served as one; leave the member out for "not stated". A
  declaration holds at most 8192
  devices. The state a host states is bounded as well, counted as the JSON
  text each attribute was last given in, by `initial` or by `set`: 256 KiB
  per device, and 16 MiB for the devices of a node together, which only a
  `set` that grows the state can meet. A `name` (and `host`'s `label`) is at
  most 4096 bytes, of which 32 are served. A declaration's cost grows about linearly with its device
  count (8192 devices about 16 s on a desktop); the host's `set` and host
  calls wait for it. `type` is a device type of the snapshot that
  go-fabric's kit builds.
- Per cluster: `initial` (a patch, below), `features` (titles or codes of
  the cluster's features), `handle_writes`, `handle_commands`. A cluster the
  type does not mandate is mounted by being declared.
- The document is the whole topology and is applied as one
  `Aggregator.Batch`: a new key is added, a changed device replaced, an
  unchanged one (the same declaration) left in place, a key the document no
  longer names removed (`{"devices": []}` removes every device).
- **What stays of a device that is no longer declared.** A key a declaration
  names no more, and one `remove` dropped, leaves the node at once. Its
  endpoint number, the values stored under it and, for a lock, its users, codes
  and schedules stay for 30 days: declared again in that time, the device is
  the one the controllers knew. After a restart this holds for the keys of the
  earlier run too, so a client that declares before it has loaded all its
  devices costs no number and no code. It does cost a removal: every controller
  sees the missing devices leave and return, and may drop their rooms and
  automations. A client declares once it knows its devices.
  - The 30 days count the time the daemon ran, in hours, from the moment the
    key was no longer declared; no date is stored. A clock that is set, or a
    daemon that was off for weeks, frees nothing early. Declared in between,
    the key starts anew.
  - At most 32768 such keys are kept per node; beyond that the ones longest
    undeclared are freed early. With the 8192 devices of a declaration they
    stay below the 65533 endpoint numbers of a node, so a new device gets one;
    only devices of several endpoints, which take a number each, could still
    use them up, and then a new device is refused until `forget` frees some.
  - `forget` frees everything kept under a key at once, and drops the device if
    it is still declared; a later `declare` of the key gets a fresh number. It
    is idempotent and may name a key the daemon has not seen in this run: it
    answers the same whether anything was stored or not; only an empty `device`
    is `InvalidArguments`. A host that gives a key to another physical device
    forgets it first: a declaration that leaves the key out does not free it.
  - The log names the keys at level Info: `fabricserver.bridge.undeclared` when
    they are no longer declared, `fabricserver.bridge.freed` with the reason
    when what was kept of them is deleted.
- `removed` lists the keys this declaration took away: devices that were
  declared, and keys of an earlier run it does not name. A key `remove` dropped
  before is not among them.
- **A device that cannot be built is refused alone**; the others are applied.
  Its entry in `devices` carries the `error`, and `action` says what was tried
  (`added`, or `replaced` for a key that is served). The error names the path
  (`devices[0].clusters.OnOff.initial.nope: the OnOff cluster has no attribute
  "nope"`) or is the kit's own refusal with its message (a cluster the type
  does not allow, a missing mandatory server, a feature selection it refuses:
  `devices[1] (light-1): device: configuration refused: …`), and the daemon
  logs it without the client's values as the warning
  `fabricserver.bridge.device_refused`. A client reads the `error` of every
  entry: an answered `declare` does not say that all devices are served.
  - A refused device that is served stays served as it was declared before.
  - After a restart a refused device is not served, and the controllers see it
    leave; its endpoint number and a lock's codes stay, without a limit of time
    as long as the declarations name its key.
  - When every device of the first declaration is refused, a node that waits
    for its client goes on waiting (operations, *A device node's start*).
- A document whose devices cannot be told apart is refused whole with
  `InvalidArguments`, and nothing is applied: one that does not parse, a member
  given twice, a list beyond the cap, a device without a `key`, with one
  beyond the cap, or with the key of another.
- A declaration or a patch nested deeper than 32 levels (the outer object
  is level 1) is refused with `InvalidArguments` naming the cap
  (`declare.x.…: nested deeper than 32 levels`), before any other check.
- A refusal by the node's surface policies is such a device's `error` as well,
  with how the operator lifts it: a feature go-fabric implements ahead of
  matter.js whose register row the node does not enable
  (`surface.ErrExtensionNotEnabled`) gains `; the node does not enable
  <ids>: enable them with --bridge-extensions <value> (go-fabric
  notes/parity/by_design.md, Ahead-of-matter.js register)`, where
  `<value>` is the enabled IDs and the refused ones. The policies are the
  operator's (operations, §Surface policies); a declaration cannot change
  them.
- go-fabric v0.25.0 refuses declarations 0.9.3 accepted (go-fabric
  `CHANGELOG.md` at v0.25.0): a device whose kit server lists an attribute
  matter.js requires a value of at initialisation, built bare or with the
  named feature selections (`:665`); an optional command selected for a
  cluster served by the generated default server without a handler
  (`:487`); a BridgedDeviceBasicInformation value beyond the generated
  definition's constraint, `Options.Vendor` included, a string counted in
  UTF-16 code units (`:787`); an `initial` struct value whose fields break
  their conformance (`:731`); and Thermostat's MatterScheduleConfiguration
  schedules held to the content rules a controller's write is held to
  (`:148`). Each is the kit's refusal above.
- A device whose type or mandated cluster the node's specification level
  (`--bridge-spec-level`) does not know is **withheld**, not refused: a
  node never dies of an operator choice (go-fabric ADR 0030,
  mirrored from its reference daemon, `examples/reference-bridge/surface.go`
  `withheldOr`, `addAll`). The device is declared like any other key —
  its entry in `devices` has its `action`, no `endpoint` and no `error` —
  but serves nothing: the node records it as withheld (go-fabric
  `node.Aggregator.Add`), `node_info` does not list it, `start_listening`
  lists it without `endpoint` and with no clusters, and the `surface`
  report names its withheld elements. The answer's `withheld` lists every
  declared device the level withholds, `{key, device_type, spec_level}`
  (`device_type` the declared type's name, `spec_level` the level the
  node composes at); it is absent when there is none. The daemon logs
  each withheld device once, when it is added, as the warning
  `fabricserver.bridge.withheld` (`key`, `device_type`, `spec_level`).
  `remove`, `forget` and a re-`declare` treat a withheld key as any
  other: declared again as a type the level knows, it gets its endpoint;
  a served key declared as a withheld type leaves the node and keeps its
  endpoint number, as a replaced device does — in one step (go-fabric
  `Batch.Replace`, #585): a replacement the node refuses leaves the served
  device served and declared, its entry carrying the `error`. A removed
  withheld key leaves the node's surface report with its removal (go-fabric
  `node/surface.go:422-433` `dropWithheld`, which a Remove or Forget of the
  key runs, `node/aggregator.go:1080-1110`, at v0.32.0; since v0.15.4).
- The node judges the batch at its commit (go-fabric v0.26.0,
  `node.Partition.Batch`): a device that collides with a key another
  endpoint of the node serves is refused then, not at its call. Its entry
  carries the `error` (`the node refused it when the batch committed: …`,
  go-fabric's `ErrDuplicateKey` text, or `ErrUniqueIDShared`'s for a
  `uniqueId` another endpoint has); an added device so refused is not
  declared, a replaced one leaves the device it replaced declared, and the
  other devices' results stand. What the half lists afterwards is what the
  node serves or records withheld. A commit error that is no key refusal
  (the node's store, its reassembly), and a key the node could not remove,
  answer `UnknownError` (`declare: the node's batch: …`), the devices —
  that key included — listed as the node holds them.
- `GET /schema/declaration` serves the JSON Schema of the document
  (`protocol/schema/declaration.schema.json`, generated from go-fabric's
  snapshot and its typed cluster packages): `$defs/patch.<Cluster>` is a
  patch, `$defs/cluster.<Cluster>` a cluster entry.

### Patches

A patch is an object of attributes by property name (`activePower`) —
decoded into the cluster's generated `<cluster>def.Patch` through
go-fabric's codec of generated values (`cluster/spec/specjson`, since
go-fabric v0.33.0), so the definition's fields decide: integers by width,
enums and bitmaps as numbers, bytes base64, structs by camelCase member
name (the model name is taken too, without regard to case), lists as
arrays. `null` sets a nullable attribute to null (the Patch's `Null`
list) and is a nullable struct member's null; an attribute or struct
member the cluster does not have is refused with its path. `set` applies a
patch through the typed server's `Set`: every value is checked, and all of
them are stored or none; the controllers' subscriptions report the change.
A patch that would grow the device's or the node's state past its cap
(`declare`, above) is `InvalidArguments` and stores nothing.

A refused value is quoted in the answer's `details`, which only the host
gets; the server's log names the command and the member and shows
`[redacted]` in place of the reason.

The same codec writes what goes to the host — a `changed` event's and
`dump`'s `state`, a `write` event's `value`, a `command` event's `fields` —
and reads a command's `response`: a nullable value that is null is `null`
(never `{"Null": …, "Value": …}`), an optional member that is absent is
left out, and in a `response` a member left out stays absent while `null`
is null (thingfabric/go-fabric#664).

### `surface`

No arguments. The answer is the bridge node's surface report,
`node.Node.Surface()`, encoded by go-fabric's own
[`surface.Report`](https://pkg.go.dev/thingfabric.dev/go-fabric@v0.52.0/surface#Report) JSON (`MarshalJSON`) and passed
through unchanged: `version`, `version_state`, `policies`, `level`, `level_origin`, `profiles`,
`extensions`, `effective`, `decisions`, `withheld`, `assembled`,
`changed`. The shape and its meaning are go-fabric's; this document does
not restate them. Before the node has assembled its topology the report
is the device-level view (`assembled: false`). Without a bound node the
answer is `NodeNotReady`.

### `host`

`name` is the host's statement (`device.Device.Update`): it is served
while no label is written and is not persisted. `device_address` and
`channel_address`, which 0.13 took, are refused with `InvalidArguments`
(a device's grouping is the declaration's `device_key`). `label` renames the device persistently
(`Device.Rename`), as a controller's write of NodeLabel does. `reachable`
is `Device.SetReachable`.

The statements apply in this order — `label`, then the host statements,
then `reachable` — and the command stops at the first refusal, answering
it as a command error: `device.ErrNotBridged` (a part,
`device/lifecycle.go:34-40` at go-fabric v0.25.0) is `InvalidArguments`,
any other refusal `UnknownError`, with `details` `host: <go-fabric's
text>`. go-fabric stores a label before it serves it; when the node's
store refuses, `Rename` returns the refusal, the label is not served and
the device keeps its name (`:289-309`) — so a refused label changes
nothing of the statement. A label is served as the NodeLabel, cut by
go-fabric to 32 UTF-8 bytes on a rune boundary
(`device.ComposeNodeLabel`, `:388-394`).

## Events (node → host)

| Event | Data |
| --- | --- |
| `changed` | `{device, endpoint, cluster, state, attributes, origin}` after every change the host did not make with `set`: `origin` is `controller_write`, `command` (a command the kit answered from state, and what the kit does after it, such as a transition, or the OnOff switch of a LevelControl "with On/Off" command — MoveToLevelWithOnOff, MoveWithOnOff, StepWithOnOff: one `changed` of `OnOff` beside the `LevelControl` ones, from go-fabric v0.32.0 on; before, go-fabric reported that switch as the host's own `set` and the host never saw it) or `unknown` |
| `write` | `{correlation, device, cluster, attribute, value, deadline, timeout_ms}` — only for a cluster declared with `handle_writes: true` |
| `command` | `{correlation, device, cluster, command, fields, deadline, timeout_ms}` — only for a command named in `handle_commands`, and for every operation of a lock whose host named one (below) |
| `result_timeout` | `{correlation, device, cluster, attribute \| command}`: the deadline passed without a result |
| `fabric_added`, `fabric_removed` | `{fabric_index, fabric_id, node_id, vendor_id, label, compressed_fabric_id}` |
| `commissioning_window` | `{open, own, commissioning_mode, discriminator, window_status, qr_code, manual_code, window, generation}`, the last four as `pairing_codes` answers them for this window (the generation per run, as there) |
| `subscriptions` | `{count}` when the node's subscription count moved (read every 5 s) |
| `server_shutdown` | `{}` |
| `diagnostic_report` | a report's `summary`, once the client issued a report command ([Diagnostic reports](#diagnostic-reports)); additive, so it did not move `bridge_schema_version` |

`state` is the cluster's served attributes by property name, `attributes`
the names of those that changed.

### Writes and commands the host answers

Without opt-in the kit applies a controller's write itself and answers a
command from its state; the host sees `changed`. With
`handle_writes: true` the kit asks the host before it stores a write
(`OnWrite`): the `write` event carries the value written; `result` with
`ok` stores it, with `error` refuses it. A `result` that says neither is
`InvalidArguments` and leaves the event pending: it approves nothing. For a
command a `response` alone is an answer too. With `handle_commands` the host
answers the named commands in place of the kit (`Handle<Command>`): the
`command` event carries the request fields by name, `result` answers with
a `response` (the response fields by name). The `response` may be left out
only when the command's response has no mandatory member, or the command
is answered with a status only: a result without one is read as `{}`, so
it is refused (`InvalidArguments`, the event stays pending) where `{}`
would be. Each `result` is read on its own: a refused one leaves nothing
behind for the next. A command the host
answers changes no state by itself: the host `set`s what the command
changed.

A command the host answers is the host's whole: beyond the request gate, the
ACL and the timed interaction, which run for every command, go-fabric's own
checks for it do not. So a host that names ClosureControl's `MoveTo` decides
itself whether `latchControlModes` lets a controller latch or unlatch, and one
that names WindowCovering's commands whether the covering is in maintenance.

**A lock.** DoorLock's `LockDoor`, `UnlockDoor`, `UnlockWithTimeout` and
`UnboltDoor` are the exception: the server authorizes them first — accessing
fabric, operating mode, wrong-code lockout, PIN code, the user's status and
schedule — and only then asks the host. A refused one sends no event.

- Naming any of the four makes the host the lock's actuator, so every admitted
  operation reaches it: as `LockDoor`, `UnlockDoor` or `UnboltDoor`, with empty
  `fields`. An `UnlockWithTimeout` is an `UnlockDoor`; the server runs the
  timeout, and its relock (as `autoRelockTime`'s) is a `LockDoor`, sent while
  the host's `lockState` is not `Locked`.
- `result` decides whether the lock moved; `lockState` reads what the host last
  stated, so it `set`s the new one, before or after the `result`. The `changed`
  that follows an operation shows that `lockState`: it is no request to move the
  lock. `Unlatched` reads as `Unlocked`.
- A host that checked PIN codes itself no longer gets them. Either the codes
  are the server's: the controllers store them with `SetCredential`, `SetUser`
  and the schedule commands, which then must not be in `handle_commands`, and
  the declaration states `requirePinForRemoteOperation` and the capacities
  (`numberOfTotalUsersSupported`, `numberOfPinUsersSupported`,
  `numberOfCredentialsSupportedPerUser`, the PIN lengths). Or the lock requires
  none: without `requirePinForRemoteOperation` an operation without a code is
  admitted; one with a code the server does not know is refused either way.
- The server keeps users, codes and schedules in the node's store under the
  device's key, for every declared lock, whether or not the host operates it.
  They survive a restart, a declaration that replaces the device, and a `remove`
  whose key comes back. They are deleted by `forget`, by a declaration of the
  key without DoorLock, when the key was not declared for 30 days (above), and
  by an erase of the node, so another lock under the key starts without codes.
  A host that gives a key to another physical lock therefore forgets it first.
  No event and no answer carries a code.
- Records that do not load (damaged, sealed under another key, or with a value
  the model does not know) leave the lock
  without users: no code opens it and none is taken, the log says
  `fabricserver.bridge.lock_records`, and the other devices are served. The
  records are kept and read again at every `declare`, one that states the same
  included, and at a restart: once they load, the lock is `replaced` and has its
  codes back. Only for records that are damaged for good: `forget` deletes the
  lock's users, codes and schedules, and a new `declare` starts anew. When the node's one credential key is what is damaged,
  every lock is so until the node is erased.

Correlation and deadline are mandatory: the host answers before
`deadline` (`--bridge-result-timeout`, 5 s by default). A result past the
deadline, a second result and an unknown correlation are refused with
`InvalidArguments`; at the deadline the controller is answered and the host
gets `result_timeout`; the endpoint stays.

A host that misses a deadline is not asked again at once. go-fabric handles
the messages of one controller session one after the other, so commands wait
behind one that waits for the host; were each given its own 5 s, the last
would reach the host long after its controller gave up. After a missed
deadline further events of the same device are therefore answered TIMEOUT
without an event for as long as a deadline is, and after two devices in a row
went unanswered those of every device. The first event after that asks the
host again, and any `result` ends the pause of the others at once
(`fabricserver.bridge.silent_host` in the log).

Without a listening client a
`write` or `command` is refused at once, and a client that disconnects
answers its pending events.

**The status of a refusal.** A refusal reaches the controller with the
status the host names: the host's `error` with a `status` of 1–255 is
answered with that status, and with its `cluster_status` when given
(go-fabric `contract.StatusError`, v0.12.1); a
`status` of 0 is answered FAILURE, as go-fabric answers every error
(`contract/status.go:21-22` at v0.33.0: an error never answers Success); a
missed deadline is TIMEOUT. A refusal without a status (`ok: false`, an
`error` without `status`) and a `write` or `command` without a listening
host are FAILURE.

**Identify.** The kit refuses a host's Identify declaration on a bridged
device, whose Identify the endpoint assembler mounts itself: `handle_commands: ["Identify"]` is the kit's refusal.
