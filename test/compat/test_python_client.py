# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from Home Assistant Core, Copyright The Home Assistant Authors, Apache-2.0. Portions derived from connectedhomeip, Copyright 2020-2026 Project CHIP Authors, Apache-2.0.
"""The python-client compatibility job.

matterjs-server's python client at the version Home Assistant's Matter
integration pins (matter-python-client==1.6.1, core 2026.12.0) against a
running fabric-server: the calls the integration makes after connect, the
camera commands its camera platform calls, the commands of schema 14 the
client has no method for, sent through its generic send_command, and schema
15's write_atomic_attribute on the device's thermostat.
FABRIC_SERVER_URL names the server, with the add-on's ?token= query
(the client hands the URL to aiohttp verbatim, so the query reaches the
upgrade); FABRIC_SERVER_URL_NO_TOKEN the same without it, which the server
refuses. With FABRIC_SERVER_BRIDGE_DISCRIMINATOR
and FABRIC_SERVER_BRIDGE_PASSCODE a commissionable device with a simulated
camera is on the network and is commissioned first; COMPAT_APP_PIPE is its
test-control pipe (a button press, a bridged light added and removed).

Home Assistant core 2026.12.0's whole path through the client is in
ha-commands.txt; conftest.py records what the tests exercise and, with
COMPAT_REQUIRE_HA_PATH=1, fails the run when an entry was not.
"""

from __future__ import annotations

import asyncio
import json
import os

import aiohttp
import pytest
import pytest_asyncio
from chip.clusters import Objects as Clusters
from matter_server.client import MatterClient
from matter_server.client.exceptions import CannotConnect
from matter_server.common.errors import (
    InvalidArguments,
    InvalidCommand,
    MatterError,
    NodeNotExists,
    UpdateError,
)
from matter_server.common.models import EventType

URL = os.environ.get("FABRIC_SERVER_URL", "ws://127.0.0.1:5580/ws")
URL_NO_TOKEN = os.environ.get("FABRIC_SERVER_URL_NO_TOKEN")
BRIDGE_DISCRIMINATOR = os.environ.get("FABRIC_SERVER_BRIDGE_DISCRIMINATOR")
BRIDGE_PASSCODE = os.environ.get("FABRIC_SERVER_BRIDGE_PASSCODE")
APP_PIPE = os.environ.get("COMPAT_APP_PIPE")

# A Thread operational dataset, hex as Home Assistant sends it: the
# OpenThreadDemo example of connectedhomeip
# (examples/lighting-app/telink/README.md line 167 at 043d5633) with another
# mesh-local prefix and security policy.
THREAD_DATASET = (
    "0e080000000000010000000300000f35060004001fffe0020811111111222222220708fdabcdef0000000005"
    "1000112233445566778899aabbccddeeff030e4f70656e54687265616444656d6f010212340410445f2b5ca6"
    "f2a93a55ce570a70efeecb0c0402a0f7f8"
)


@pytest_asyncio.fixture
async def session():
    """An aiohttp session for a second client in the same test."""
    async with aiohttp.ClientSession() as s:
        yield s


async def listening(session) -> MatterClient:
    """A second connected, listening client, as another integration instance."""
    c = MatterClient(URL, session)
    await c.connect()
    ready = asyncio.Event()
    c.listen_task = asyncio.create_task(c.start_listening(ready))
    await asyncio.wait_for(ready.wait(), 30)
    return c


class Waiter:
    """The first event a subscription matches, as a future: subscribed
    before the call that causes it, as Home Assistant subscribes."""

    def __init__(self, client, event, node_id=None, attr_path=None, match=None):
        self.future = asyncio.get_running_loop().create_future()
        self.match = match

        def on_event(ev, data):
            if not self.future.done() and (self.match is None or self.match(data)):
                self.future.set_result(data)

        self.unsubscribe = client.subscribe_events(on_event, event, node_id, attr_path)

    async def wait(self, timeout=30):
        try:
            return await asyncio.wait_for(self.future, timeout)
        finally:
            self.unsubscribe()


def app_pipe(name, **fields):
    """One command on the reference bridge's test-control pipe."""
    assert APP_PIPE, "COMPAT_APP_PIPE not set"
    with open(APP_PIPE, "w", encoding="utf-8") as pipe:
        pipe.write(json.dumps({"Name": name, **fields}) + "\n")


@pytest_asyncio.fixture
async def client():
    """A connected, listening client, as the integration's adapter runs it."""
    async with aiohttp.ClientSession() as session:
        c = MatterClient(URL, session)
        await c.connect()
        ready = asyncio.Event()
        task = asyncio.create_task(c.start_listening(ready))
        await asyncio.wait_for(ready.wait(), 30)
        try:
            yield c
        finally:
            await c.disconnect()
            task.cancel()


@pytest.mark.asyncio
async def test_token_required():
    """The URL without the token is refused at the upgrade (401)."""
    if not URL_NO_TOKEN:
        pytest.skip("FABRIC_SERVER_URL_NO_TOKEN not set")
    async with aiohttp.ClientSession() as session:
        c = MatterClient(URL_NO_TOKEN, session)
        with pytest.raises(CannotConnect, match="401"):
            await c.connect()


@pytest.mark.asyncio
async def test_server_info(client):
    """Schema 15, minimum 11: the numbers the client and the integration check."""
    info = client.server_info
    assert info is not None
    assert info.schema_version == 15
    assert info.min_supported_schema_version == 11
    assert info.sdk_version.startswith("go-fabric-server/")
    assert info.fabric_id > 0
    assert info.compressed_fabric_id > 0


@pytest.mark.asyncio
async def test_nodes_and_vendor_names(client):
    """get_nodes after start_listening; get_vendor_names answers a map."""
    nodes = client.get_nodes()
    raw = await client.send_command("get_nodes")
    assert len(raw) == len(nodes)
    vendors = await client.send_command("get_vendor_names", filter_vendors=[65521])
    assert isinstance(vendors, dict)


@pytest.mark.asyncio
async def test_fabric_label(client):
    """set_default_fabric_label as the integration calls it, and back.

    The label set first differs from the default, so the reset with None
    is seen to act (a reset that does nothing would pass otherwise)."""
    await client.set_default_fabric_label("compat-label")
    assert await client.get_fabric_label() == "compat-label"
    await client.set_default_fabric_label(None)
    assert await client.get_fabric_label() == "HomeAssistant"


@pytest.mark.asyncio
async def test_discover(client):
    """discover answers a list; with a commissionable device on the
    network, the list holds it."""
    found = await client.discover_commissionable_nodes()
    assert isinstance(found, list)
    if BRIDGE_DISCRIMINATOR is None:
        return
    for _ in range(3):
        if any(n.long_discriminator == int(BRIDGE_DISCRIMINATOR) for n in found):
            break
        found = await client.discover_commissionable_nodes()
    assert any(n.long_discriminator == int(BRIDGE_DISCRIMINATOR) for n in found), found


@pytest.mark.asyncio
async def test_parse_onboarding_payload(client):
    """The documented examples (docs/websockets_api.md), sent generically."""
    qr = await client.send_command("parse_onboarding_payload", require_schema=14, code="MT:Y.K90AFN00KA0648G00")
    assert qr == {
        "type": "qr",
        "payloads": [
            {
                "version": 0,
                "vendor_id": 65521,
                "product_id": 32768,
                "flow_type": 0,
                "discovery_capabilities": 4,
                "discriminator": 3840,
                "setup_pin_code": 20202021,
            }
        ],
    }
    manual = await client.send_command("parse_onboarding_payload", require_schema=14, code="34970112332")
    assert manual == {"type": "manual", "short_discriminator": 15, "setup_pin_code": 20202021}
    with pytest.raises(InvalidArguments):
        await client.send_command("parse_onboarding_payload", require_schema=14, code="34970112333")


@pytest.mark.asyncio
async def test_open_commissioning_window_on_a_missing_node(client):
    """The error shape the integration's open_commissioning_window meets."""
    with pytest.raises(NodeNotExists):
        await client.open_commissioning_window(4242)


@pytest.mark.asyncio
async def test_not_implemented(client):
    """A command the server does not know is InvalidCommand (9)."""
    with pytest.raises(InvalidCommand):
        await client.send_command("no_such_command", node_id=1)


@pytest.mark.asyncio
async def test_thread_networks(client):
    """The border routers around, and no diagnostics without the server's
    --thread-diagnostics."""
    assert isinstance(await client.send_command("get_thread_border_routers"), list)
    assert await client.send_command("get_thread_diagnostics") == []
    assert await client.send_command("get_thread_diagnostics", ext_pan_id="1122334455667788") is None


@pytest.mark.asyncio
async def test_camera_on_a_missing_node(client):
    """A camera command on a node the server does not hold."""
    with pytest.raises(NodeNotExists):
        await client.camera_get_capabilities(4242, 1)


# The offer of the camera leg: one H.264 video section the client only
# receives on.
CAMERA_OFFER = (
    "v=0\r\no=- 0 0 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\n"
    "m=video 9 UDP/TLS/RTP/SAVPF 96\r\na=rtpmap:96 H264/90000\r\na=recvonly\r\n"
)

# CameraAvStreamManagement, as the attribute paths of the node data name it.
AVSM_CLUSTER = 0x0551


async def camera_leg(client, other, node_id, attributes):
    """The camera platform's calls on the simulated camera: capabilities, a
    JPEG snapshot, a live view with an offer and a key, its answer as
    webrtc_callback, ICE candidates by the key, a stop by the key; then a
    second live view that another connection stops, which its owner learns
    as camera_session_ended (homeassistant/components/matter/camera.py:98, :105)."""
    endpoints = sorted({int(path.split("/")[0]) for path in attributes if int(path.split("/")[1]) == AVSM_CLUSTER})
    assert endpoints, "the reference bridge serves no camera"
    endpoint = endpoints[0]
    caps = await client.camera_get_capabilities(node_id, endpoint)
    assert caps.features is not None
    assert caps.limits.supported_stream_usages
    snap = await client.camera_snapshot(node_id, endpoint, codec="JPEG")
    assert snap.codec == "JPEG"
    assert snap.data
    answer = Waiter(client, EventType.WEBRTC_CALLBACK, node_id, match=lambda d: d["event_type"] == "answer")
    started = await client.camera_start_stream(
        node_id, endpoint, "LiveView", sdp=CAMERA_OFFER, client_session_key="compat-live"
    )
    assert started.mode == "provide_offer"
    assert started.video is not None
    got = await answer.wait()
    assert got["webrtc_session_id"] == started.webrtc_session_id
    assert got["data"]["sdp"]
    await client.camera_provide_ice_candidates(
        node_id,
        endpoint,
        None,
        [{"candidate": "candidate:1 1 UDP 2122252543 192.0.2.1 50000 typ host", "sdpMid": "0", "sdpMLineIndex": 0}],
        client_session_key="compat-live",
    )
    stopped = await client.camera_stop_stream(node_id, endpoint, client_session_key="compat-live")
    assert stopped.ended is True

    second = await client.camera_start_stream(
        node_id, endpoint, "LiveView", sdp=CAMERA_OFFER, client_session_key="compat-other"
    )
    ended = Waiter(client, EventType.CAMERA_SESSION_ENDED, node_id)
    await other.camera_get_capabilities(node_id, endpoint)  # opts the other connection in
    by_other = await other.camera_stop_stream(node_id, endpoint, second.webrtc_session_id)
    assert by_other.ended is True
    data = await ended.wait()
    assert data.webrtc_session_id == second.webrtc_session_id
    assert data.cause == "other_connection"
    assert data.client_session_key == "compat-other"


@pytest.mark.asyncio
async def test_event_subscription(client):
    """subscribe_events: set_wifi_credentials as the integration's API
    sends it, and the server_info_updated that states it."""
    got = Waiter(client, EventType.SERVER_INFO_UPDATED, match=lambda d: d["wifi_credentials_set"])
    try:
        await client.set_wifi_credentials("compat-ssid", "compat-pass")
        data = await got.wait(10)
        assert data["wifi_credentials_set"] is True
    finally:
        await client.remove_wifi_credentials()


@pytest.mark.asyncio
async def test_thread_dataset(client):
    """set_thread_operational_dataset as the integration's API sends it."""
    got = Waiter(client, EventType.SERVER_INFO_UPDATED, match=lambda d: d["thread_credentials_set"])
    try:
        await client.set_thread_operational_dataset(THREAD_DATASET)
        data = await got.wait(10)
        assert data["thread_credentials_set"] is True
    finally:
        await client.remove_thread_dataset()


@pytest.mark.asyncio
async def test_ota_upload_without_the_token(client):
    """upload_ota_file reserves an id over the WebSocket, but its POST
    (matter_server/client/connection.py:147-154, :164-169 in 1.6.1) drops
    the URL's ?token= and sends no Authorization header: the server's token
    refuses it (401). The image is never read."""
    with pytest.raises(MatterError) as err:
        await client.upload_ota_file(b"not read")
    assert "401" in str(err.value)


@pytest.mark.asyncio
async def test_write_atomic_attribute_refusals(client):
    """write_atomic_attribute (schema 15, matter_server/client/client.py:961-1002
    in 1.6.1) reaches the server, which checks its arguments before the node:
    an attribute without the Atomic quality and a missing data version are
    InvalidArguments. Home Assistant core 2026.12.0 does not call it."""
    with pytest.raises(InvalidArguments):
        await client.write_atomic_attribute(1, "1/6/0", False, 1)
    with pytest.raises(InvalidArguments):
        await client.write_atomic_attribute(1, "1/513/80", [], None)


async def atomic_leg(client, node_id, attributes):
    """write_atomic_attribute on the reference bridge's thermostat, whose
    Presets go only inside an atomic write: the list written back with the
    cluster's data version from read commits (0); with a stale version the
    device refuses the write (146) and the server rolls back; without a
    version check it commits."""
    endpoint = min(int(p.split("/")[0]) for p in attributes if p.split("/")[1:] == ["513", "80"])
    path, cluster = f"{endpoint}/513/80", f"{endpoint}/513"
    report = await client.read(node_id, [path])
    presets, version = report.attributes[path], report.data_versions[cluster]
    assert presets
    result = await client.write_atomic_attribute(node_id, path, presets, version)
    assert result[0]["Status"] == 0, result
    assert result[0]["Path"] == {"EndpointId": endpoint, "ClusterId": 513, "AttributeId": 80}
    result = await client.write_atomic_attribute(node_id, path, presets, (version - 1) % 2**32)
    assert result[0]["Status"] == 146, result
    result = await client.write_atomic_attribute(node_id, path, presets, None, skip_data_version_check=True)
    assert result[0]["Status"] == 0, result


@pytest.mark.asyncio
async def test_server_diagnostics(client):
    """get_diagnostics, as the integration's diagnostics download: the
    client parses ServerDiagnostics whole."""
    diag = await client.get_diagnostics()
    assert diag.info.schema_version == 15
    assert isinstance(diag.nodes, list)
    assert isinstance(diag.events, list)


@pytest.mark.asyncio
async def test_commission_a_device(client, session):
    """Home Assistant's path on a commissioned device: commission_on_network,
    the node's data, device control and its attribute_updated, a write, a
    button's node_event, a bridged endpoint added and removed, the
    diagnostics, the update check, the camera, the commissioning window, a
    removal, and the same device commissioned again by its code."""
    if BRIDGE_DISCRIMINATOR is None or BRIDGE_PASSCODE is None:
        pytest.skip("no commissionable device in this run")
    added = Waiter(client, EventType.NODE_ADDED)
    # The filter by long discriminator keeps the job to its own device; the
    # raw node data the camera leg reads comes from get_node.
    commissioned = await client.commission_on_network(
        int(BRIDGE_PASSCODE), filter_type=2, filter=int(BRIDGE_DISCRIMINATOR)
    )
    await added.wait()
    node_id = commissioned.node_id
    assert node_id > 0
    data = await client.send_command("get_node", node_id=node_id)
    assert data["attributes"]
    node = client.get_node(node_id)
    assert node.node_id == node_id
    assert await client.get_node_ip_addresses(node_id)
    # ping_node answers {address: reachable}; a non-empty map of False is
    # truthy, so at least one address must answer.
    pinged = await client.ping_node(node_id)
    assert any(pinged.values()), pinged

    # The topology the integration's panel shows; the command also makes this
    # connection one that hears its updates (homeassistant/components/matter/api.py:444).
    topology = await client.get_network_topology()
    assert any(n.node_id == node_id for n in topology.nodes)

    updated = Waiter(client, EventType.NODE_UPDATED, node_id)
    await client.interview_node(node_id)
    assert (await updated.wait()).node_id == node_id

    fabrics = await client.get_matter_fabrics(node_id)
    assert len(fabrics) >= 1
    icd = await client.get_icd_state(node_id)
    assert icd.supported is False

    # Device control as an entity sends it (homeassistant/components/matter/entity.py:478 at core
    # 2026.12.0), and the attribute_updated an entity listens for on its path
    # (homeassistant/components/matter/entity.py:299 at core 2026.12.0).
    light = min(int(p.split("/")[0]) for p in data["attributes"] if p.split("/")[1:] == ["6", "0"])
    path = f"{light}/6/0"
    was = node.get_attribute_value(light, None, Clusters.OnOff.Attributes.OnOff)
    toggled = Waiter(client, EventType.ATTRIBUTE_UPDATED, node_id, path)
    await client.send_device_command(node_id, light, Clusters.OnOff.Commands.Toggle())
    assert await toggled.wait() is (not was)

    # A write as an entity sends it (homeassistant/components/matter/entity.py:497 at core 2026.12.0): the node's label.
    label = Waiter(client, EventType.ATTRIBUTE_UPDATED, node_id, "0/40/5")
    result = await client.write_attribute(node_id, "0/40/5", "compat")
    assert result[0]["Status"] == 0
    assert await label.wait() == "compat"

    # A fabric-scoped list takes only our fabric's entries (docs/websockets_api.md:608-617): an
    # ACL entry of another fabric fails with CONSTRAINT_ERROR before anything is sent, so the
    # node's ACL stays as it is.
    acl = Clusters.AccessControl
    ours = node.get_attribute_value(0, None, Clusters.OperationalCredentials.Attributes.CurrentFabricIndex)
    foreign = acl.Structs.AccessControlEntryStruct(
        privilege=acl.Enums.AccessControlEntryPrivilegeEnum.kAdminister,
        authMode=acl.Enums.AccessControlEntryAuthModeEnum.kCase,
        subjects=[1],
        fabricIndex=ours + 1,
    )
    result = await client.write_attribute(node_id, "0/31/0", [foreign])
    assert result[0]["Status"] == 135

    # A button press as the event platform hears it (homeassistant/components/matter/event.py:103 at core 2026.12.0).
    if APP_PIPE:
        pressed = Waiter(client, EventType.NODE_EVENT, node_id)
        app_pipe("SimulateMultiPress", ButtonId=1, MultiPressNumPresses=1,
                 MultiPressPressedTimeMillis=100, MultiPressReleasedTimeMillis=100)
        event = await pressed.wait()
        assert event.cluster_id == Clusters.Switch.id

        # A bridged light added and removed, as the adapter follows the
        # node's endpoints (homeassistant/components/matter/adapter.py:300, :306 at core 2026.12.0; it subscribes to
        # endpoint_added without a node filter, and the client signals that
        # event without a node id).
        ep_added = Waiter(client, EventType.ENDPOINT_ADDED, match=lambda d: d["node_id"] == node_id)
        app_pipe("addBridgedLight")
        new_ep = (await ep_added.wait())["endpoint_id"]
        assert new_ep in client.get_node(node_id).endpoints
        ep_removed = Waiter(client, EventType.ENDPOINT_REMOVED, node_id)
        app_pipe("removeBridgedLight")
        assert (await ep_removed.wait())["node_id"] == node_id

    diag = await client.node_diagnostics(node_id)
    assert diag.node_id == node_id
    assert diag.ip_adresses

    # The OTA push is on: the update entity's check
    # (homeassistant/components/matter/update.py:157 at core 2026.12.0) finds no update for
    # a device no ledger and no stored image has one for, and answers
    # null; its install (homeassistant/components/matter/update.py:275)
    # is then refused with UpdateError (11), a class the entity handles.
    assert await client.check_node_update(node_id) is None
    with pytest.raises(UpdateError):
        await client.update_node(node_id, 2)

    await atomic_leg(client, node_id, data["attributes"])

    other = await listening(session)
    try:
        await camera_leg(client, other, node_id, data["attributes"])
    finally:
        await other.disconnect()
        other.listen_task.cancel()

    # Removing another fabric, as the integration's API does (homeassistant/components/matter/api.py:319):
    # an index the device does not hold, so this fabric stays.
    await client.remove_matter_fabric(node_id, 254)

    window = await client.open_commissioning_window(node_id)
    assert window.setup_pin_code > 0
    assert window.setup_qr_code.startswith("MT:")
    # The topology update the panel follows
    # (homeassistant/components/matter/api.py:446) on a real node's
    # removal (server #106): the graph the client was just handed holds
    # the node, so the removal's rebuild moves it.
    topology = await client.get_network_topology()
    assert any(n.node_id == node_id for n in topology.nodes)
    topology_moved = Waiter(
        client, EventType.NETWORK_TOPOLOGY_UPDATED, match=lambda t: all(n.node_id != node_id for n in t.nodes)
    )
    removed = Waiter(client, EventType.NODE_REMOVED, match=lambda d: d == node_id)
    await client.remove_node(node_id)
    await removed.wait()
    with pytest.raises(MatterError):
        await client.send_command("get_node", node_id=node_id)
    await topology_moved.wait()

    # The device, its window still open, commissioned again by the window's
    # manual code, as the integration's commission command sends it
    # (homeassistant/components/matter/api.py:155).
    again = await client.commission_with_code(window.setup_manual_code, network_only=True)
    assert again.node_id not in (0, node_id)
    await client.remove_node(again.node_id)
