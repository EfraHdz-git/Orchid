"""Forward local broadcast events to Orchid Cloud + listen for mobile replies.

Architecture:
  - Every broadcast_event() call in the local backend is mirrored to cloud via
    POST /v1/events/ingest (fire-and-forget, never blocks the hook path).
  - A background task holds an SSE connection to /v1/replies/stream filtered
    to THIS machine's ID — when mobile replies (approve/reject/snooze/dismiss/
    stop_session), we resolve the pending hook locally and echo the outcome
    back as a `mobile_action_result` event.

Failure philosophy: cloud is a best-effort mirror. If cloud is down, local
flow keeps working (VS Code notifications still fire). We just skip forward /
stop listening until reconnected.
"""

from __future__ import annotations

import asyncio
import json
import logging
import os
from typing import Awaitable, Callable

import httpx

from .machine import get_machine_id, get_machine_name

logger = logging.getLogger("orchid.cloud_forwarder")


def cloud_enabled() -> bool:
    return bool(os.getenv("ORCHID_CLOUD_URL")) and bool(os.getenv("ORCHID_CLOUD_API_KEY"))


# Runtime flag that lets the sidebar/extension flip cloud forwarding off without
# restarting the Python process. Persisted only in memory — env vars still
# determine whether cloud is *configured*; this flag determines whether it's
# *active*. Both must be true for outbound events to be forwarded.
#
# Defaults to TRUE (disabled) — privacy-first. The user must explicitly flip the
# sidebar toggle on each session to enable cloud forwarding. Trades a click for
# a guarantee that nothing leaves the machine without intent.
_runtime_disabled: bool = True


def is_runtime_disabled() -> bool:
    return _runtime_disabled


def set_runtime_disabled(value: bool) -> None:
    global _runtime_disabled
    _runtime_disabled = bool(value)
    logger.info("Cloud forwarding %s (runtime toggle)", "DISABLED" if value else "ENABLED")


def _base_url() -> str:
    return os.getenv("ORCHID_CLOUD_URL", "http://127.0.0.1:8421").rstrip("/")


def _api_key() -> str:
    return os.getenv("ORCHID_CLOUD_API_KEY", "dev-local-key")


# ── Event forwarding (local → cloud) ──

# Event types that live only inside the local machine's fan-out and must not be
# re-published to cloud — otherwise they'd clutter the mobile event feed.
_LOCAL_ONLY_EVENT_TYPES = {
    "subagent_supervised",     # internal: parent↔child supervision registration
}


async def forward_event(event_payload: dict) -> None:
    """Best-effort POST to /v1/events/ingest. Never raises."""
    if not cloud_enabled() or _runtime_disabled:
        return
    event_type = event_payload.get("type", "")
    if not event_type or event_type in _LOCAL_ONLY_EVENT_TYPES:
        return

    body = {
        "type": event_type,
        "machine_id": get_machine_id(),
        "machine_name": get_machine_name(),
        "payload": {k: v for k, v in event_payload.items() if k != "type"},
    }
    try:
        async with httpx.AsyncClient(timeout=4.0) as client:
            await client.post(
                f"{_base_url()}/v1/events/ingest",
                headers={"Authorization": f"Bearer {_api_key()}"},
                json=body,
            )
    except Exception as e:
        logger.debug("cloud ingest failed: %s", e)


# ── Reply listener (cloud → local) ──

ReplyHandler = Callable[[dict], Awaitable[None]]


async def _consume_sse(handler: ReplyHandler) -> None:
    """Hold an SSE connection to /v1/replies/stream?machine_id=<us>.
    On any disconnect, the outer loop reconnects with backoff.
    """
    url = f"{_base_url()}/v1/replies/stream?machine_id={get_machine_id()}"
    headers = {"Authorization": f"Bearer {_api_key()}"}
    async with httpx.AsyncClient(timeout=None) as client:
        async with client.stream("GET", url, headers=headers) as resp:
            if resp.status_code != 200:
                logger.warning("cloud SSE refused: %s", resp.status_code)
                return
            buffer = ""
            async for chunk in resp.aiter_text():
                buffer += chunk
                # SSE frames end with \n\n
                while "\n\n" in buffer:
                    raw, buffer = buffer.split("\n\n", 1)
                    data = _parse_sse_data(raw)
                    if data is None:
                        continue
                    try:
                        await handler(data)
                    except Exception as e:
                        logger.exception("reply handler raised: %s", e)


def _parse_sse_data(raw: str) -> dict | None:
    for line in raw.split("\n"):
        if line.startswith("data:"):
            try:
                return json.loads(line[5:].strip())
            except json.JSONDecodeError:
                return None
    return None


async def run_reply_listener(handler: ReplyHandler) -> None:
    """Background task: keep the SSE reply listener alive, reconnect on failure.

    Honors the runtime-disabled flag — when private mode is on we keep the loop
    alive but don't connect to cloud. Polling every 2s means flipping the toggle
    brings cloud back online within 2 seconds.
    """
    if not cloud_enabled():
        logger.info("cloud reply listener disabled (no ORCHID_CLOUD_URL)")
        return
    backoff = 2.0
    while True:
        if _runtime_disabled:
            await asyncio.sleep(2.0)
            continue
        try:
            await _consume_sse(handler)
            backoff = 2.0  # reset after a clean session
        except Exception as e:
            logger.debug("reply listener error: %s", e)
        await asyncio.sleep(backoff)
        backoff = min(backoff * 1.6, 30.0)
