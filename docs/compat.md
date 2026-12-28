# The python-client compatibility job

`compat-python` (`.github/workflows/ci.yml`, required for merge from v0.3.0
on) runs matterjs-server's python client at the version Home Assistant's
Matter integration pins — `matter-python-client==1.6.1` (core `2026.12.0`,
`manifest.json:13`; 1.5.5 up to core 2026.11) — against the built daemon:

1. `test/compat/requirements.txt` (generated from `requirements.in` with
   `uv pip compile --generate-hashes --python-version 3.13 --no-header`) is installed with `--require-hashes`
   into a fresh virtual environment;
2. `test/compat/run.sh` builds `fabric-server`, starts it with a temporary
   store on a free loopback port (`--enable-test-net-dcl`), and with
   `COMPAT_BRIDGE=1` builds go-fabric's `examples/reference-bridge` at the
   go-fabric version of `go.mod` from the module cache and starts it as a
   commissionable device with its simulated camera (`--camera-sim
   --camera-test-videosrc`) on TCP (`--tcp true`), its bridge simulation
   (`--bridge-sim`, a bridged light to add and remove) and its
   test-control pipe (`--app-pipe`, a button press);
3. `test/compat/test_python_client.py` connects as the integration's
   adapter does and runs Home Assistant's path through the client (below)
   plus `get_vendor_names`, `parse_onboarding_payload` (the documented
   examples), `get_fabric_label`, the error classes on a missing node and
   of an unimplemented command, the refusal of a URL without the
   token, and `write_atomic_attribute` on the bridge's thermostat
   (below).

## Home Assistant's path

`test/compat/ha-commands.txt` lists every client call Home Assistant core
`2026.12.0`'s Matter integration makes that reaches `/ws`, and every event
it subscribes to, each with its call sites. With the bridge
the job runs all of them and fails when one was not exercised:
`test/compat/conftest.py` records a call when it returned or the server
answered it with an error, and an event when the client parsed and
signalled it.

- **Commands:** `connect` and `start_listening`,
  `set_default_fabric_label`, `commission_on_network`,
  `commission_with_code` (the device again, by its window's manual code),
  `set_wifi_credentials`, `set_thread_operational_dataset`,
  `node_diagnostics`, `ping_node`, `open_commissioning_window`,
  `remove_matter_fabric`, `interview_node`, `get_network_topology`,
  `remove_node`, `send_device_command` (OnOff `Toggle`),
  `write_attribute` (the node label), `get_diagnostics`,
  `check_node_update` and `update_node` (answered `null` and with
  `UpdateError`: neither a ledger nor a stored image has an update for the
  device), and the camera's `camera_snapshot`,
  `camera_start_stream`, `camera_provide_ice_candidates` and
  `camera_stop_stream`.
- **Events:** `attribute_updated` (after the toggle and the write),
  `node_added`, `node_updated` (after the interview), `node_removed`,
  `endpoint_added` and `endpoint_removed` (the bridged light),
  `node_event` (the button), `network_topology_updated`, `webrtc_callback`
  (the camera's answer) and `camera_session_ended` (a session another
  connection stopped).

Not on the path: the client's local accessors (`get_node`, `get_nodes`,
`server_info`, `subscribe_events`), and the `/ble` endpoint the
integration opens only when `server_info.ble_proxy_enabled` is true, which
this server never states.

## Schema 15: `write_atomic_attribute`

Client 1.6.1 adds `write_atomic_attribute` (`APICommand.WRITE_ATOMIC_ATTRIBUTE`,
BeginWrite, write and CommitWrite in one command, for the Thermostat's
presets for instance), sent with `require_schema=15`. This server states
schema 15, the schema of the matterjs-server pin of the `/ws` contract
(1.6.1, [protocol.md](protocol.md#atomic-writes)), and serves the command;
Home Assistant core `2026.12.0` does not call it. The job checks two
argument refusals without a device (`test_write_atomic_attribute_refusals`)
and, on the reference bridge's thermostat, a commit with the data version
from `read`, a stale version refused with 146 and a commit without the
version check (`atomic_leg` in `test_commission_a_device`). Every other difference
between 1.5.5 and 1.6.1 is client-side: typing, docstrings and the
vendor cluster definitions the client parses attribute values with (the
Aqara clusters), which the server forwards by numeric path unchanged.

## The other `/ws` commands

Home Assistant does not send these; the pinned client still parses some of
them in the job (marked "job"). Each one's shape is held by Go tests:
`TestCompatFixtures` (`controllerapi/compat_internal_test.go`) decodes
matterjs-server's documented example of the command
(`protocol/testdata/compat/<command>.request.json`, where the document has
one) and round-trips the documented results and events through the
server's types, and the behaviour test named
here runs the command against a fixture controller.

| Command | Fixture | Behaviour test |
| --- | --- | --- |
| `batched_device_commands` | yes | `TestNodeCommands` (`controllerapi/commands_test.go`) |
| `camera_get_capabilities` (job) | yes | `TestCameraCommands` (`controllerapi/camera_test.go`) |
| `camera_provide_answer` | yes | `TestCameraRawRoute` (`controllerapi/camera_session_test.go`) |
| `camera_release_stream` | yes | `TestCameraCommands` |
| `disable_auto_subscription` | — | `TestNodeCommands` |
| `discover`, `discover_commissionable_nodes` (job) | yes | `TestServerCommands` (`controllerapi/commands_test.go`) |
| `enable_auto_subscription` | yes | `TestNodeCommands` |
| `get_all_credentials` | yes | `TestServerCommands` |
| `get_fabric_label` (job) | yes | `TestControllerCommands` (`client/client_test.go`) |
| `get_icd_state` (job) | yes | `TestICDCommands` (`controllerapi/s3_test.go`) |
| `get_loglevel`, `set_loglevel` | yes | `TestOperationPages` (`internal/daemon/operation_test.go`) |
| `get_matter_fabrics` (job) | yes | `TestNodeCommands` |
| `get_node`, `get_nodes` (job) | yes | `TestNodeCommands`, `TestErrors` (`controllerapi/commands_test.go`) |
| `get_thread_border_routers`, `get_thread_diagnostics` | yes | `TestThreadCommands`, `TestThreadDiagnosticsOff` (`controllerapi/thread_test.go`) |
| `get_vendor_names` (job) | yes | `TestGetVendorNames` (`controllerapi/acl_test.go`) |
| `import_test_node` (job) | yes | `TestImportTestNode` (`controllerapi/s3_test.go`) |
| `initiate_ota_upload` | yes | `TestOTAEndToEnd` (`controllerapi/ota_e2e_test.go`), `TestErrors` (`--disable-ota`) |
| `parse_onboarding_payload` (job) | yes | `TestNodeCommands` |
| `read`, `read_attribute` | yes | `TestNodeCommands`, `TestImportTestNode` |
| `register_icd`, `unregister_icd`, `resync_icd` | yes | `TestICDCommands` |
| `remove_thread_dataset`, `remove_wifi_credentials` (job) | `remove_wifi_credentials` | `TestServerCommands` |
| `send_webrtc_provider_command` | yes | `TestCameraRawRoute` |
| `server_info` | yes | `TestServerInfoShape` (`controllerapi/inprocess_test.go`) |
| `set_acl_entry`, `set_node_binding` | yes | `TestSetACLEntryAndBinding` (`controllerapi/acl_test.go`) |
| `subscribe`, `unsubscribe` | yes | `TestNodeCommands`, `TestOperationsAdapter` (`internal/daemon/operation_test.go`) |

## Locally

Python 3.12 or later, a virtual environment outside the repository:

```sh
python3 -m venv /tmp/compat && /tmp/compat/bin/pip install --require-hashes -r test/compat/requirements.txt
COMPAT_BRIDGE=1 PYTHON=/tmp/compat/bin/python make compat-python
```

The bridge needs mDNS on the host's network (the commissioning finds it by
its long discriminator). Without `COMPAT_BRIDGE=1` the device half is
skipped and the path is not checked.
