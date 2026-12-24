# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
"""Records Home Assistant's path through the client.

Every method and event of ha-commands.txt is wrapped on MatterClient: a
method counts as exercised when it returned or the server answered it with
an error (MatterError), an event when the client signalled it to its
subscribers, i.e. parsed it. With COMPAT_REQUIRE_HA_PATH=1 (run.sh sets it
with COMPAT_BRIDGE=1, as CI runs the job) the session fails when one was
not exercised, so a test that stops exercising a command, or a new entry
without a test, turns the job red.
"""

from __future__ import annotations

import functools
import os
from pathlib import Path

import pytest
from matter_server.client import MatterClient
from matter_server.common.errors import MatterError

HA_PATH = Path(__file__).with_name("ha-commands.txt")


def _entries() -> list[tuple[str, str]]:
    out = []
    for line in HA_PATH.read_text().splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        kind, name = line.split()[:2]
        out.append((kind, name))
    return out


ENTRIES = _entries()
EXERCISED: set[tuple[str, str]] = set()


def _wrap(name: str) -> None:
    original = getattr(MatterClient, name)

    @functools.wraps(original)
    async def wrapper(self, *args, **kwargs):
        try:
            result = await original(self, *args, **kwargs)
        except MatterError:
            EXERCISED.add(("method", name))
            raise
        EXERCISED.add(("method", name))
        return result

    setattr(MatterClient, name, wrapper)


for _kind, _name in ENTRIES:
    if _kind == "method":
        _wrap(_name)

_signal = MatterClient._signal_event  # noqa: SLF001 - the one place every parsed event passes


def _recording_signal(self, event, *args, **kwargs):
    EXERCISED.add(("event", getattr(event, "value", str(event))))
    return _signal(self, event, *args, **kwargs)


MatterClient._signal_event = _recording_signal  # noqa: SLF001


def pytest_sessionfinish(session: pytest.Session, exitstatus: int) -> None:
    """Fail the session when Home Assistant's path was not exercised whole."""
    if os.environ.get("COMPAT_REQUIRE_HA_PATH") != "1":
        return
    missing = [f"{kind} {name}" for kind, name in ENTRIES if (kind, name) not in EXERCISED]
    reporter = session.config.pluginmanager.get_plugin("terminalreporter")
    if missing:
        if reporter:
            reporter.write_line(f"ha-commands.txt: not exercised: {', '.join(missing)}", red=True)
        session.exitstatus = pytest.ExitCode.TESTS_FAILED
    elif reporter:
        reporter.write_line(f"ha-commands.txt: all {len(ENTRIES)} entries exercised")
