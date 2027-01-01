# Compatibility fixtures in the python client's shape

Requests, results, events and errors of the commands that
matterjs-server's `docs/websockets_api.md` has no example of (or only a
partial one), recorded in the shape of matterjs-server's python client
(`python_client/matter_server/common/models.py` at
`8e5c5ea482efa94053919495a03b6c133452ce6d`, 1.6.2; the file is the same at 1.6.1, the source of
`matter-python-client` 1.6.1, Home Assistant's pin from 2026.12.0). The
messages in the `details` of the errors 100 and 102 to 106 are the server's own
texts (`packages/ws-controller/src/types/WebSocketMessageTypes.ts`).
Copyright 2025-2026 Open Home Foundation, Apache-2.0:

| File | Model (models.py) | Server source (matterjs-server) |
| --- | --- | --- |
| `parse_onboarding_payload.value.manual21.json` | `ManualOnboardingPayloadResult` :933-944 | `WebSocketControllerHandler.ts:1371-1380` |
| `open_commissioning_window.request.python.json` | `open_commissioning_window` (`matter_server/client/client.py:437-460`) | `WebSocketControllerHandler.ts:2516-2530` |
| `batched_device_commands.value.response.json` | `BatchedCommandResult` :903-909 | `ControllerCommandHandler.ts:2308-2393` |
| `icd_state.unsupported.value.json` | `IcdStateData` :293-303 | `ControllerCommandHandler.ts:3062-3075` |
| `register_icd.error.json` | `ErrorResultMessage` :216-224, code 100 | `WebSocketMessageTypes.ts:266-272` |
| `commission_with_code.error.attestation.json` | `ErrorResultMessage`, reason `attestation-rejected` | `ControllerCommandHandler.ts:447-470` |
| `get_network_topology.value.json` | `NetworkTopology` :369-380 and its nodes and connections :306-366, a `border_router` node with `host_name`, `vendor_name`, `model_name`, `last_seen` :343-347 | `NetworkTopologyService.ts:304-430`, the border router `:454-469` |
| `network_topology_updated.event.json` | `EventType.NETWORK_TOPOLOGY_UPDATED` :28 | `NetworkTopologyService.ts` |
| `import_test_node.request.python.json` | `import_test_node` (client.py, `APICommand.IMPORT_TEST_NODE`) | `TestNodeCommandHandler.ts:118-186` |
| `get_all_credentials.value.json` | `get_all_credentials` (`matter_server/client/client.py:333-336`) | `WebSocketControllerHandler.ts:2450-2502` |
| `discover.value.json` | `CommissionableNodeData` :256-277 | `ControllerCommandHandler.ts:2622-2672` |
| `camera_get_capabilities.value.json` | `CameraCapabilities` :666-679 | `cameraCommands.ts`, `toWireCapabilities` |
| `camera_start_stream.value.json` | `CameraStartStreamResult` :744-757, with `evicted_stream_ids` and `narrowed_by_encoder_budget` | `packages/ws-client/src/models/model.ts:704-764` |
| `camera_stop_stream.value.json` | `CameraStopStreamResult` :759 | `docs/websockets_api.md:1793-1821` |
| `camera_snapshot.value.json` | `CameraSnapshotResult` :769-780 | `docs/websockets_api.md:1846-1851` |
| `camera_start_stream.error.json` | error 102, `reason: "bounds"` with `bound` (errors.py:134-241) | `WebSocketMessageTypes.ts:274-301` |
| `camera_snapshot.error.json` | error 103 | `WebSocketMessageTypes.ts:303-315` |
| `camera_release_stream.error.json` | error 104 | `WebSocketMessageTypes.ts:317-324` |
| `camera_get_capabilities.error.json` | error 105 | `WebSocketMessageTypes.ts:335-341` |
| `camera_start_stream.error.privacy.json` | error 106 | `WebSocketMessageTypes.ts:326-333` |
| `webrtc_callback.event.ice_candidates.json` | `WebRTCCallbackData`, with a null `sdpMLineIndex` and `client_session_key` last | `packages/ws-controller/src/controller/WebRtcCallbackBridge.ts:94-107` (the event), `packages/ws-controller/src/server/WebSocketControllerHandler.ts:786` (the key) |

`controllerapi/compat_internal_test.go` round-trips each through the type
the server encodes it with, as it does the documented examples.
