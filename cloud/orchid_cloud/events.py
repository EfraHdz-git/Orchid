"""Per-user in-memory event hub with machine-aware reply routing.

One API key = one user. A user may have multiple machines (laptop, desktop,
work PC) each running a local Orchid backend. Each machine identifies itself
with a `machine_id`. Events carry the originating machine's ID, and replies
from mobile are routed back to ONLY that machine — the other two don't see
the reply and won't try to send it to Claude.

V1 is in-memory: one cloud process, restart == everyone reconnects. Swap the
hub for Redis pub/sub when we need multi-instance durability.
"""

from __future__ import annotations

import asyncio
import json
import time
import uuid
from collections import deque
from dataclasses import dataclass, field
from typing import AsyncIterator


@dataclass
class HubEvent:
    id: str
    kind: str                    # 'event' (agent→user) or 'reply' (user→agent)
    created_at: float
    machine_id: str              # originating machine for events, target machine for replies
    payload: dict

    def to_sse_frame(self) -> bytes:
        data = json.dumps(
            {
                "id": self.id,
                "kind": self.kind,
                "created_at": self.created_at,
                "machine_id": self.machine_id,
                **self.payload,
            }
        )
        return f"id: {self.id}\nevent: {self.kind}\ndata: {data}\n\n".encode("utf-8")


@dataclass(eq=False)   # eq=False → identity-based hash, required for set membership
class Subscriber:
    """One live SSE connection. `machine_filter` is set for reply streams so a
    machine only receives replies targeted at it (not other machines' replies).
    """
    queue: asyncio.Queue
    machine_filter: str | None = None  # None = receive all (events stream)


@dataclass
class UserHub:
    api_key: str
    events: deque = field(default_factory=lambda: deque(maxlen=200))
    replies: deque = field(default_factory=lambda: deque(maxlen=200))
    event_subscribers: set[Subscriber] = field(default_factory=set)
    reply_subscribers: set[Subscriber] = field(default_factory=set)

    def publish_event(self, machine_id: str, payload: dict) -> HubEvent:
        evt = HubEvent(
            id=_new_id(),
            kind="event",
            created_at=time.time(),
            machine_id=machine_id,
            payload=payload,
        )
        self.events.append(evt)
        _fanout(self.event_subscribers, evt)
        return evt

    def publish_reply(self, target_machine_id: str, event_id: str, payload: dict) -> HubEvent:
        merged = {**payload, "event_id": event_id}
        reply = HubEvent(
            id=_new_id(),
            kind="reply",
            created_at=time.time(),
            machine_id=target_machine_id,
            payload=merged,
        )
        self.replies.append(reply)
        _fanout(self.reply_subscribers, reply)
        return reply


def _new_id() -> str:
    return uuid.uuid4().hex[:16]


def _fanout(subscribers: set[Subscriber], evt: HubEvent) -> None:
    dead = []
    for sub in subscribers:
        # Respect machine filter (reply streams route by originating machine)
        if sub.machine_filter and sub.machine_filter != evt.machine_id:
            continue
        try:
            sub.queue.put_nowait(evt)
        except asyncio.QueueFull:
            dead.append(sub)
    for sub in dead:
        subscribers.discard(sub)


# ── Hub registry ──

_hubs: dict[str, UserHub] = {}


def get_hub(api_key: str) -> UserHub:
    hub = _hubs.get(api_key)
    if hub is None:
        hub = UserHub(api_key=api_key)
        _hubs[api_key] = hub
    return hub


# ── SSE streamers ──

def _backlog_matches(evt: HubEvent, machine_filter: str | None) -> bool:
    return machine_filter is None or evt.machine_id == machine_filter


async def _stream(sub: Subscriber, backlog: list[HubEvent]) -> AsyncIterator[bytes]:
    """Yield SSE frames: backlog first (matching filter), then live forever."""
    for evt in backlog[-20:]:
        if _backlog_matches(evt, sub.machine_filter):
            yield evt.to_sse_frame()

    keepalive = 15.0
    while True:
        try:
            evt = await asyncio.wait_for(sub.queue.get(), timeout=keepalive)
            yield evt.to_sse_frame()
        except asyncio.TimeoutError:
            yield b": keepalive\n\n"


async def stream_events(hub: UserHub) -> AsyncIterator[bytes]:
    """Mobile/web: get every event across every machine this user owns."""
    sub = Subscriber(queue=asyncio.Queue(maxsize=100))
    hub.event_subscribers.add(sub)
    try:
        async for frame in _stream(sub, list(hub.events)):
            yield frame
    finally:
        hub.event_subscribers.discard(sub)


async def stream_replies(hub: UserHub, machine_id: str) -> AsyncIterator[bytes]:
    """Local backend on a given machine: only receive replies targeted at it."""
    sub = Subscriber(queue=asyncio.Queue(maxsize=100), machine_filter=machine_id)
    hub.reply_subscribers.add(sub)
    try:
        async for frame in _stream(sub, list(hub.replies)):
            yield frame
    finally:
        hub.reply_subscribers.discard(sub)


def find_event(hub: UserHub, event_id: str) -> HubEvent | None:
    for evt in hub.events:
        if evt.id == event_id:
            return evt
    return None
