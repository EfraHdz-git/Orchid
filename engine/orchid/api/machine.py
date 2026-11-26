"""Stable per-machine identity for multi-device users.

Each machine this user runs Orchid on gets a unique, stable ID written once to
~/.orchid/machine_id. Cloud uses this to route replies from mobile back to the
specific machine that emitted the event.
"""

from __future__ import annotations

import os
import socket
import uuid
from pathlib import Path


_MACHINE_ID_PATH = Path.home() / ".orchid" / "machine_id"


def get_machine_id() -> str:
    """Load or generate a stable UUID for this machine."""
    try:
        if _MACHINE_ID_PATH.exists():
            mid = _MACHINE_ID_PATH.read_text(encoding="utf-8").strip()
            if mid and len(mid) >= 8:
                return mid
    except Exception:
        pass

    mid = uuid.uuid4().hex
    try:
        _MACHINE_ID_PATH.parent.mkdir(parents=True, exist_ok=True)
        _MACHINE_ID_PATH.write_text(mid, encoding="utf-8")
    except Exception:
        pass
    return mid


def get_machine_name() -> str:
    """Friendly display name for this machine. Overridable via env var."""
    return os.getenv("ORCHID_MACHINE_NAME") or socket.gethostname()
