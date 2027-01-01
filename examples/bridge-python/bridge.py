# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
"""A bridge host in Python: one lamp on go-fabric-server's /bridge half.

The host declares an OnOffLight whose Toggle it answers itself, prints the
pairing codes, answers each command event before its deadline and takes over
what a controller changed. It connects again whenever the connection ends.
Needs `pip install websockets` and a daemon run with --bridge.
docs/protocol.md describes every message.
"""
import asyncio
import itertools
import json
import os
import random

import websockets

URL = os.environ.get("FABRIC_SERVER_URL", "ws://127.0.0.1:5580/bridge")
TOKEN = os.environ.get("FABRIC_SERVER_TOKEN")
KEY = "lamp-1"
FIRST_PAUSE, LONGEST_PAUSE = 1, 60  # seconds between two attempts to connect

ids = itertools.count(1)
lamp_on = False
pairing_shown = False


def switch(on):
    global lamp_on
    lamp_on = on  # switch the real lamp here


def declaration():
    """The lamp as it is now: what a declaration states is what controllers see."""
    return {"devices": [{
        "key": KEY, "type": "OnOffLight", "name": "Python lamp", "reachable": True,
        "clusters": {"OnOff": {"initial": {"onOff": lamp_on}, "handle_commands": ["Toggle"]}},
    }]}


async def session(ws, on_declared):
    """Serves one connection until it ends."""
    global pairing_shown
    hello = json.loads(await ws.recv())  # server_info, or why there is none
    if "error_code" in hello:
        raise ConnectionError(hello["details"])  # another client holds the bridge
    print("server:", hello)
    waiting = {}
    tasks = set()  # the event loop itself keeps no strong reference

    async def call(command, args=None):
        mid = str(next(ids))
        waiting[mid] = asyncio.get_running_loop().create_future()
        await ws.send(json.dumps({"message_id": mid, "command": command, "args": args or {}}))
        return await waiting[mid]

    async def on_event(name, data):
        if name == "command" and data["command"] == "Toggle":
            switch(not lamp_on)
            await call("result", {"correlation": data["correlation"], "ok": True})
            await call("set", {"device": data["device"], "cluster": "OnOff", "patch": {"onOff": lamp_on}})
        elif name == "changed" and data["cluster"] == "OnOff":
            print("controller changed", data["device"], data["state"], data["origin"])
            switch(data["state"]["onOff"])
        elif name == "result_timeout":
            print("missed a deadline:", data)

    def ran(task):
        tasks.discard(task)
        if not task.cancelled() and task.exception():
            print("event not handled:", task.exception())

    async def reader():
        async for raw in ws:
            msg = json.loads(raw)
            if "event" in msg:
                task = asyncio.create_task(on_event(msg["event"], msg["data"]))
                tasks.add(task)
                task.add_done_callback(ran)
            elif msg.get("message_id") in waiting:
                fut = waiting.pop(msg["message_id"])
                if "error_code" in msg:
                    fut.set_exception(RuntimeError(f'{msg["error_code"]}: {msg["details"]}'))
                else:
                    fut.set_result(msg.get("result"))

    def ended(_):
        for fut in waiting.values():
            if not fut.done():
                fut.set_exception(ConnectionError("the connection ended"))

    read = asyncio.create_task(reader())
    read.add_done_callback(ended)  # no call waits for an answer that cannot come
    try:
        # What the daemon serves comes before the declaration, which replaces
        # it: a controller may have switched the lamp while this host was away.
        for device in (await call("start_listening"))["devices"]:
            if device["key"] == KEY and "OnOff" in device["clusters"]:
                switch(device["clusters"]["OnOff"]["onOff"])
        declared = await call("declare", declaration())
        print("declared:", declared)
        for device in declared["devices"]:
            if device.get("error"):
                print("refused:", device["key"], device["error"])
        on_declared()
        if not pairing_shown:
            # Opens the pairing window for 15 minutes; a product does it when
            # its user asks to pair.
            print("pair with:", await call("open_pairing_window"))
            pairing_shown = True
        await read
    finally:
        read.cancel()


async def main():
    headers = {"Authorization": f"Bearer {TOKEN}"} if TOKEN else {}
    pause = FIRST_PAUSE

    def on_declared():
        nonlocal pause
        pause = FIRST_PAUSE

    while True:
        try:
            # The library pings the daemon, so a dead connection ends too.
            async with websockets.connect(URL, additional_headers=headers) as ws:
                await session(ws, on_declared)
            why = "the connection ended"
        except (OSError, RuntimeError, asyncio.TimeoutError, websockets.WebSocketException) as err:
            why = err
        wait = random.uniform(pause / 2, pause)  # hosts do not come back all at once
        print(f"{why}; connecting again in {wait:.1f} s")
        await asyncio.sleep(wait)
        pause = min(2 * pause, LONGEST_PAUSE)


if __name__ == "__main__":
    asyncio.run(main())
