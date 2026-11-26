"""Bedrock-backed classifier — calls Haiku 4.5 with a tight structured prompt."""

from __future__ import annotations

import hashlib
import json
from collections import OrderedDict
from typing import Any

import boto3
from botocore.exceptions import BotoCoreError, ClientError

from .settings import (
    AWS_REGION,
    BEDROCK_MAX_TOKENS,
    BEDROCK_MODEL_ID,
    CLASSIFIER_CACHE_SIZE,
)


# ── LRU cache (per-message, keyed by content hash) ──

_cache: "OrderedDict[str, dict]" = OrderedDict()


def _cache_get(key: str) -> dict | None:
    if key not in _cache:
        return None
    _cache.move_to_end(key)
    return _cache[key]


def _cache_put(key: str, value: dict) -> None:
    _cache[key] = value
    _cache.move_to_end(key)
    while len(_cache) > CLASSIFIER_CACHE_SIZE:
        _cache.popitem(last=False)


# ── Bedrock client (lazy) ──

_client = None


def _get_client():
    global _client
    if _client is None:
        _client = boto3.client("bedrock-runtime", region_name=AWS_REGION)
    return _client


# ── Prompt ──

SYSTEM_PROMPT = """You classify the final message of a coding agent's turn for a
remote-supervision tool. The USER may be away from their desk — so the key question
is not just "is the agent waiting" but "can the user actually answer remotely."

Return STRICT JSON with exactly these fields, no prose outside the JSON:
{
  "is_waiting": boolean,
  "action_type": "remote_answerable" | "manual_required" | "informational",
  "summary": string,                     // <=140 chars, describes the ask (or "done" summary)
  "options": [                            // 0..4 suggested replies (empty for manual/informational)
    {"label": "short button text", "reply": "what to send back to the agent"}
  ],
  "confidence": number                    // 0.0..1.0
}

action_type rubric:
- "remote_answerable": the user can answer with a click or one-liner — yes/no,
  pick a/b/c, approve/reject, continue/stop. Provide options.
- "manual_required": the agent asked the user to do something PHYSICAL on their
  machine that cannot be done via a text reply — restart a service, open a
  browser, copy a file manually, run a command in a specific terminal, test a
  UI and report back. DO NOT invent action-buttons for these: set options = [].
  The user can only dismiss or type a custom reply once they are at the desk.
- "informational": agent is just reporting completion with no implicit or
  explicit ask. is_waiting should be false. options = [].

Additional guidelines:
- If the message contains both a report AND an ask, classify by the ask.
- If the ask is "let me know what you see" after manual steps → manual_required
  (user has to DO the steps first).
- For enumerated options (a/b/c, 1/2/3) that are ANSWERABLE, extract verbatim
  into options. For enumerations describing manual steps, leave options empty.
- Never invent options the agent didn't imply.
- Keep summary short and focused on WHAT the agent wants, not the full message."""


def _hash(message: str) -> str:
    return hashlib.sha256(message.strip().encode("utf-8")).hexdigest()[:24]


def _parse_response(text: str) -> dict | None:
    """Extract the JSON object from the model's response."""
    text = text.strip()
    # Strip code fences if the model wrapped it
    if text.startswith("```"):
        lines = text.splitlines()
        text = "\n".join(lines[1:-1]) if len(lines) >= 3 else text
    try:
        data = json.loads(text)
    except json.JSONDecodeError:
        # Try to locate the first JSON object in the string
        start = text.find("{")
        end = text.rfind("}")
        if start == -1 or end == -1 or end <= start:
            return None
        try:
            data = json.loads(text[start : end + 1])
        except json.JSONDecodeError:
            return None

    if not isinstance(data, dict):
        return None
    if "is_waiting" not in data:
        return None

    # Normalize fields
    data.setdefault("summary", "")
    data.setdefault("options", [])
    data.setdefault("confidence", 0.8)
    # action_type defaults: informational when not waiting, else remote_answerable
    default_action = "informational" if not data.get("is_waiting") else "remote_answerable"
    raw_action = str(data.get("action_type") or default_action).strip().lower()
    if raw_action not in {"remote_answerable", "manual_required", "informational"}:
        raw_action = default_action
    data["action_type"] = raw_action
    # Force empty options for non-answerable cases — the prompt asks for this,
    # but the model occasionally includes hallucinated buttons anyway.
    if raw_action in {"manual_required", "informational"}:
        data["options"] = []
    # Keep only the fields we care about and clamp shapes
    options: list[dict[str, Any]] = []
    for opt in data.get("options", []) or []:
        if isinstance(opt, dict) and "label" in opt:
            options.append(
                {
                    "label": str(opt.get("label", ""))[:60],
                    "reply": str(opt.get("reply", opt.get("label", "")))[:200],
                }
            )
        elif isinstance(opt, str):
            options.append({"label": opt[:60], "reply": opt[:200]})
    data["options"] = options[:5]
    data["confidence"] = float(max(0.0, min(1.0, float(data.get("confidence", 0.8)))))
    return data


def classify_with_bedrock(message: str) -> dict:
    """Call Bedrock Haiku for classification. Returns the uniform classifier shape.

    Raises RuntimeError on unrecoverable failure (caller should fall back to rules).
    """
    key = _hash(message)
    cached = _cache_get(key)
    if cached is not None:
        out = dict(cached)
        out["tier"] = "cloud-cache"
        return out

    body = {
        "anthropic_version": "bedrock-2023-05-31",
        "max_tokens": BEDROCK_MAX_TOKENS,
        "system": SYSTEM_PROMPT,
        "messages": [
            {
                "role": "user",
                "content": f"Agent's final message:\n\n{message[:4000]}",
            }
        ],
    }

    try:
        response = _get_client().invoke_model(
            modelId=BEDROCK_MODEL_ID,
            body=json.dumps(body),
            contentType="application/json",
            accept="application/json",
        )
    except (BotoCoreError, ClientError) as e:
        raise RuntimeError(f"Bedrock invoke failed: {e}") from e

    payload = json.loads(response["body"].read())
    # Anthropic Messages API response shape
    content = payload.get("content") or []
    text = ""
    for block in content:
        if isinstance(block, dict) and block.get("type") == "text":
            text = block.get("text", "")
            break

    parsed = _parse_response(text)
    if parsed is None:
        raise RuntimeError(f"Could not parse Bedrock response: {text[:200]!r}")

    parsed["tier"] = "cloud"
    _cache_put(key, parsed)
    return parsed
