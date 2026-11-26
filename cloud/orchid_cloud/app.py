"""Orchid Cloud API — FastAPI entrypoint."""

from __future__ import annotations

import logging

from fastapi import Depends, FastAPI, Header, HTTPException
from fastapi.responses import StreamingResponse
from pydantic import BaseModel, Field

from . import __version__
from .bedrock_classifier import classify_with_bedrock
from .events import find_event, get_hub, stream_events, stream_replies
from .settings import ORCHID_CLOUD_API_KEYS

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s %(message)s")
logger = logging.getLogger("orchid_cloud")

app = FastAPI(title="Orchid Cloud", version=__version__)


# ── Auth ──

def _bearer_key(authorization: str | None) -> str:
    if not authorization or not authorization.lower().startswith("bearer "):
        raise HTTPException(status_code=401, detail="Missing Bearer token")
    token = authorization.split(" ", 1)[1].strip()
    if token not in ORCHID_CLOUD_API_KEYS:
        raise HTTPException(status_code=403, detail="Invalid API key")
    return token


async def require_api_key(authorization: str | None = Header(default=None)) -> str:
    return _bearer_key(authorization)


# Query-string auth for SSE (EventSource in browsers/iOS can't set headers)
async def require_api_key_qs(
    authorization: str | None = Header(default=None),
    key: str | None = None,
) -> str:
    if authorization:
        return _bearer_key(authorization)
    if key and key in ORCHID_CLOUD_API_KEYS:
        return key
    raise HTTPException(status_code=401, detail="Missing API key (header or ?key=)")


# ── Models ──

class ClassifyRequest(BaseModel):
    message: str = Field(..., min_length=1, max_length=8000)


class ClassifyOption(BaseModel):
    label: str
    reply: str


class ClassifyResponse(BaseModel):
    is_waiting: bool
    action_type: str = "remote_answerable"
    summary: str
    options: list[ClassifyOption]
    confidence: float
    tier: str


class IngestRequest(BaseModel):
    # Opaque event payload from local backend. Cloud doesn't inspect — just relays.
    type: str
    machine_id: str                     # stable per-machine ID for reply routing
    machine_name: str = ""              # friendly display name ("Eve's MBP")
    payload: dict


class ReplyRequest(BaseModel):
    reply_text: str
    source: str = "mobile"              # 'mobile' | 'web' | 'cli'
    meta: dict = Field(default_factory=dict)


# ── Routes ──

@app.get("/health")
async def health():
    return {"status": "ok", "version": __version__}


@app.post("/v1/classify", response_model=ClassifyResponse)
async def classify(req: ClassifyRequest, _: str = Depends(require_api_key)):
    try:
        result = classify_with_bedrock(req.message)
    except RuntimeError as e:
        logger.warning("bedrock_classifier failed: %s", e)
        raise HTTPException(status_code=502, detail="Classifier unavailable")
    return result


@app.post("/v1/events/ingest")
async def ingest_event(req: IngestRequest, api_key: str = Depends(require_api_key)):
    """Local backend pushes events here (approval_needed, followup_needed, agent_done, ...)."""
    hub = get_hub(api_key)
    payload = {"type": req.type, "machine_name": req.machine_name, **req.payload}
    evt = hub.publish_event(req.machine_id, payload)
    return {"id": evt.id, "ok": True}


@app.get("/v1/events/stream")
async def stream_events_endpoint(api_key: str = Depends(require_api_key_qs)):
    """Mobile / web subscribes to this to receive live events as SSE."""
    hub = get_hub(api_key)
    return StreamingResponse(
        stream_events(hub),
        media_type="text/event-stream",
        headers={
            "Cache-Control": "no-cache",
            "Connection": "keep-alive",
            "X-Accel-Buffering": "no",  # for nginx / proxies
        },
    )


@app.get("/v1/replies/stream")
async def stream_replies_endpoint(
    machine_id: str,
    api_key: str = Depends(require_api_key_qs),
):
    """Local backend subscribes here to receive replies targeted at its machine.

    `machine_id` MUST be passed as a query-string parameter so each machine
    only gets replies routed to it — critical for multi-machine setups.
    """
    if not machine_id or len(machine_id) < 4:
        raise HTTPException(status_code=400, detail="machine_id required")
    hub = get_hub(api_key)
    return StreamingResponse(
        stream_replies(hub, machine_id),
        media_type="text/event-stream",
        headers={
            "Cache-Control": "no-cache",
            "Connection": "keep-alive",
            "X-Accel-Buffering": "no",
        },
    )


@app.post("/v1/events/{event_id}/reply")
async def reply_to_event(
    event_id: str,
    req: ReplyRequest,
    api_key: str = Depends(require_api_key),
):
    """Mobile/web sends a user's decision back. Fans out on the replies SSE stream."""
    hub = get_hub(api_key)
    target = find_event(hub, event_id)
    if target is None:
        raise HTTPException(status_code=404, detail=f"Event {event_id} not found")
    # Route back to the machine that originally sent the event. Include the
    # ORIGINAL payload so the local backend can correlate (request_id for
    # approvals, conversation_file for followups, etc.) without extra state.
    original = target.payload
    reply = hub.publish_reply(
        target_machine_id=target.machine_id,
        event_id=event_id,
        payload={
            "reply_text": req.reply_text,
            "source": req.source,
            "meta": req.meta,
            "original_event_type": original.get("type", ""),
            "original": original,
        },
    )
    return {"id": reply.id, "machine_id": target.machine_id, "ok": True}


@app.get("/v1/events/recent")
async def recent_events(api_key: str = Depends(require_api_key), limit: int = 20):
    """Simple HTTP pull for mobile app first-load / non-SSE clients."""
    hub = get_hub(api_key)
    items = list(hub.events)[-limit:]
    return {
        "events": [
            {"id": e.id, "kind": e.kind, "created_at": e.created_at, **e.payload}
            for e in items
        ],
    }
