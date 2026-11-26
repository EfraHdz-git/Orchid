"""Orchid FastAPI backend — hook interception + WebSocket for the VS Code extension.

Architecture:
  Claude hook → POST to /hooks/pre-tool-use → Orchid holds request →
  broadcasts via WebSocket to VS Code extension → user clicks Approve/Reject →
  extension POSTs to /hooks/respond → hook request unblocks → Claude gets decision.
"""

from __future__ import annotations

import asyncio
import json
import os
import uuid
from collections import deque
from datetime import datetime
from pathlib import Path

from fastapi import FastAPI, WebSocket, WebSocketDisconnect

from .cloud_forwarder import (
    forward_event, run_reply_listener, cloud_enabled,
    is_runtime_disabled, set_runtime_disabled,
)

app = FastAPI(title="Orchid", version="0.3.0")

# ── State ──

# WebSocket clients (VS Code extensions connect here)
_ws_clients: list[WebSocket] = []
_recent_ws_events: deque[dict] = deque(maxlen=100)

# Pending hook approvals: request_id -> asyncio.Event
_pending_approvals: dict[str, asyncio.Event] = {}
_approval_responses: dict[str, dict] = {}

# Supervised sessions: keyed by agent name (set by VS Code extension)
_supervised_sessions: dict[str, dict] = {}

# Subagents that inherited supervision from a parent Task call.
# Keyed by the subagent's session_id. Survives extension re-syncs so the child
# stays supervised until it finishes (Stop hook removes it).
_subagent_supervised: dict[str, dict] = {}

# FIFO queue of Task calls made by supervised parents. The next unknown session
# whose tool calls arrive within the window claims the oldest pending spawn.
# Each entry: {"parent_session_id": str, "parent_info": dict, "expires_at": float}
_pending_subagent_spawns: list[dict] = []
_SUBAGENT_SPAWN_WINDOW_SECONDS = 30.0

# Per-session counters: session_id -> {auto, escalated, denied}
_session_counters: dict[str, dict] = {}


# ── WebSocket broadcast ──

async def broadcast_event(event_data: dict) -> None:
    """Push an event to all connected WebSocket clients AND mirror to cloud."""
    _recent_ws_events.append(event_data)
    dead = []
    for ws in _ws_clients:
        try:
            await ws.send_json(event_data)
        except Exception:
            dead.append(ws)
    for ws in dead:
        _ws_clients.remove(ws)

    # Fire-and-forget mirror to cloud (no await on the coro — don't block hooks)
    try:
        asyncio.create_task(forward_event(event_data))
    except RuntimeError:
        # No running loop (shouldn't happen inside FastAPI handlers) — skip
        pass


# ── Health ──

@app.get("/api/status")
async def get_status():
    return {
        "status": "running",
        "supervised_count": len(_supervised_sessions),
        "pending_approvals": len(_pending_approvals),
    }


# ── Hooks: PreToolUse (the core gate) ──

@app.post("/hooks/pre-tool-use")
async def hook_pre_tool_use(request: dict):
    """Claude calls this BEFORE every tool use. We decide allow/deny/ask.

    For supervised sessions with tools not in the bypass list, we hold the
    request open and broadcast to the VS Code extension for user approval.
    """
    tool_name = request.get("tool_name", "")
    tool_input = request.get("tool_input", {})
    session_id = request.get("session_id", "")
    cwd = request.get("cwd", "")

    # If no sessions are supervised, allow everything (Orchid is off)
    if not _supervised_sessions:
        return {"decision": "allow", "reason": "Orchid: no supervised sessions"}

    # Match this hook's session against our supervised list
    # session_id from hook = Claude conversation UUID (matches JSONL filename)
    matched_info = None
    for sid, info in _supervised_sessions.items():
        supervised_file = (info.get("conversationFile", "") or "").replace("\\", "/").lower()
        if supervised_file:
            file_uuid = supervised_file.rsplit("/", 1)[-1].replace(".jsonl", "")
            if session_id and file_uuid == session_id.lower():
                matched_info = info
                break
            cwd_normalized = cwd.replace("\\", "/").lower() if cwd else ""
            if cwd_normalized and (cwd_normalized in supervised_file or supervised_file in cwd_normalized):
                matched_info = info
                break

    # Subagent already registered (inherited from a parent earlier)
    if matched_info is None and session_id and session_id in _subagent_supervised:
        matched_info = _subagent_supervised[session_id]

    # No match yet — maybe this is a newly-spawned subagent of a supervised parent.
    # Claim the oldest pending spawn inside the time window.
    if matched_info is None and _pending_subagent_spawns:
        now = datetime.now().timestamp()
        _pending_subagent_spawns[:] = [
            s for s in _pending_subagent_spawns if s["expires_at"] > now
        ]
        if _pending_subagent_spawns:
            spawn = _pending_subagent_spawns.pop(0)
            parent = spawn["parent_info"]
            display = parent.get("customName") or parent.get("agentName", "agent")
            inherited = {
                **parent,
                "agentName": f"subagent ({display})",
                "customName": f"subagent ({display})",
                "isSubagent": True,
                "parentSessionId": spawn["parent_session_id"],
            }
            _subagent_supervised[session_id] = inherited
            matched_info = inherited
            await broadcast_event({
                "type": "subagent_supervised",
                "subagent_session_id": session_id,
                "parent_session_id": spawn["parent_session_id"],
                "display_name": inherited["customName"],
            })

    if matched_info is None:
        return {"decision": "allow", "reason": "Orchid: session not supervised"}

    # Soft-stop kill switch: user flipped the stop flag from mobile or VS Code.
    # Deny all tools with a clear reason so Claude wraps up the turn gracefully.
    if matched_info.get("stopped"):
        return {"decision": "deny", "reason": "Session stopped by user via Orchid."}

    # Track Task invocations from supervised sessions so the spawned subagent
    # inherits the parent's bypass/categories config when it starts calling tools.
    if tool_name == "Task":
        _pending_subagent_spawns.append({
            "parent_session_id": session_id,
            "parent_info": matched_info.copy(),
            "expires_at": datetime.now().timestamp() + _SUBAGENT_SPAWN_WINDOW_SECONDS,
        })

    # Init counters for this session
    if session_id not in _session_counters:
        _session_counters[session_id] = {"auto": 0, "escalated": 0, "denied": 0}
    counters = _session_counters[session_id]

    summary = _tool_summary(tool_name, tool_input)

    # Always-safe tools (no side effects — can't be disabled).
    # Note: AskUserQuestion is intentionally NOT here — it needs Orchid's question UI
    # so remote users see options as buttons rather than hitting a terminal prompt.
    # Note: Task / TaskOutput / TaskStop / Monitor are intentionally NOT here — they
    # belong to the dedicated Subagent config section so users can gate them explicitly.
    ALWAYS_SAFE = {
        "TodoWrite", "BashOutput", "KillBash", "ToolSearch",
        "EnterPlanMode", "ExitPlanMode",
        "ScheduleWakeup",  # /loop self-pacing — Claude scheduling a wake-up has no side effects
    }
    if tool_name in ALWAYS_SAFE:
        counters["auto"] += 1
        return {"decision": "allow", "reason": f"{tool_name} (always safe)"}

    bypass_tools = set(matched_info.get("bypassTools", []) or [])

    # Bash has its own decision logic (checkbox + categories + safety net)
    if tool_name == "Bash":
        command = (tool_input.get("command", "") or "").strip()
        bash_categories = matched_info.get("bashCategories", []) or []

        # 1. "Auto-approve ALL bash" checkbox → bypass everything (including dangerous)
        if "Bash" in bypass_tools:
            counters["auto"] += 1
            return {"decision": "allow", "reason": "Bash auto-approved (ALL bash setting enabled)"}

        if command:
            # 2. Always-escalate safety net — UNLESS user selected "Dangerous" category
            if _bash_always_escalate(command) and "dangerous" not in bash_categories:
                counters["escalated"] += 1
                # fall through to user approval
            # 3. Category match → auto-approve
            elif _bash_matches_categories(command, bash_categories):
                counters["auto"] += 1
                return {"decision": "allow", "reason": "Bash auto-approved (matches allowed category)"}
        # Fall through to user approval (no category matched, no bypass)

    # AskUserQuestion always routes through Orchid's question UI so remote users
    # can answer — never auto-bypass it, even if a stale config has it in bypassTools.
    elif tool_name == "AskUserQuestion":
        pass  # fall through to broadcast path
    # Non-Bash tools: check bypass list
    elif tool_name in bypass_tools:
        counters["auto"] += 1
        return {"decision": "allow", "reason": f"{tool_name} auto-approved (user bypass)"}

    counters["escalated"] += 1

    # Hold the hook request, broadcast to extension
    request_id = uuid.uuid4().hex[:12]
    event = asyncio.Event()
    _pending_approvals[request_id] = event
    _approval_responses[request_id] = {}

    await broadcast_event({
        "type": "approval_needed",
        "request_id": request_id,
        "tool_name": tool_name,
        "tool_input": tool_input,
        "summary": summary,
        "session_id": session_id,
        "cwd": cwd,
    })

    # Wait for user response. Fail closed on timeout — supervised sessions
    # chose to supervise specifically so silent fail-open would defeat the purpose.
    try:
        await asyncio.wait_for(event.wait(), timeout=600)
    except asyncio.TimeoutError:
        _pending_approvals.pop(request_id, None)
        _approval_responses.pop(request_id, None)
        counters["denied"] += 1
        timeout_reason = "Mobile approval timed out — task paused. Reply at desk or retry."
        await _emit_mobile_action_result(request_id, "expired", timeout_reason, "deny")
        return {"decision": "deny", "reason": timeout_reason}

    response = _approval_responses.pop(request_id, {})
    _pending_approvals.pop(request_id, None)

    decision = response.get("decision", "ask")
    reason = response.get("reason", "")

    if decision == "deny":
        counters["denied"] += 1

    return {"decision": decision, "reason": reason}


@app.post("/hooks/respond")
async def hook_respond(request: dict):
    """VS Code extension sends the user's decision here. Unblocks the waiting hook
    AND broadcasts mobile_action_result so other devices (e.g. mobile) can mark
    the same approval as decided."""
    request_id = request.get("request_id", "")
    decision = request.get("decision", "ask")
    reason = request.get("reason", "")
    if await _resolve_approval(request_id, decision, reason):
        return {"ok": True}
    return {"ok": False, "error": "No pending request with that ID"}


# ── Hooks: PostToolUse / Stop / Notification / SessionStart ──

@app.post("/hooks/post-tool-use")
async def hook_post_tool_use(request: dict):
    """Track tool completion for progress feedback."""
    tool_name = request.get("tool_name", "")
    tool_response = request.get("tool_response", {})
    session_id = request.get("session_id", "")
    summary = _tool_summary(tool_name, request.get("tool_input", {}))

    if not _supervised_sessions:
        return {"ok": True}

    has_error = "error" in str(tool_response).lower()
    await broadcast_event({
        "type": "tool_completed",
        "tool_name": tool_name,
        "summary": summary,
        "session_id": session_id,
        "success": not has_error,
    })
    return {"ok": True}


def _strip_markdown(text: str) -> str:
    """Best-effort inline markdown strip for notification previews."""
    import re
    s = text or ""
    s = re.sub(r"```[\s\S]*?```", "[code]", s)         # fenced code blocks
    s = re.sub(r"`([^`]+)`", r"\1", s)                  # inline code
    s = re.sub(r"^\s*#{1,6}\s*", "", s, flags=re.M)     # headings
    s = re.sub(r"\*\*([^*]+)\*\*", r"\1", s)            # bold
    s = re.sub(r"(?<!\*)\*([^*]+)\*(?!\*)", r"\1", s)   # italic
    s = re.sub(r"^\s*[-*+]\s+", "", s, flags=re.M)      # bullets
    return s.strip()


@app.post("/hooks/stop")
async def hook_stop(request: dict):
    """Agent finished a turn — notify the user with the full last message.

    No classification, no summarization. The user sees exactly what Claude said
    and decides whether to act on it. Mobile shows a preview; tapping opens the
    full text + deep-links to the desk.
    """
    session_id = request.get("session_id", "")
    transcript_path = request.get("transcript_path", "")
    last_message = (request.get("last_message") or "").strip()

    if not _supervised_sessions:
        return {"ok": True}

    matched_info = None
    for sid, info in _supervised_sessions.items():
        supervised_file = (info.get("conversationFile", "") or "").replace("\\", "/").lower()
        if supervised_file:
            file_uuid = supervised_file.rsplit("/", 1)[-1].replace(".jsonl", "")
            if session_id and file_uuid == session_id.lower():
                matched_info = info
                break
            tp = (transcript_path or "").replace("\\", "/").lower()
            if tp and (tp == supervised_file or tp in supervised_file):
                matched_info = info
                break

    if matched_info is None and session_id and session_id in _subagent_supervised:
        matched_info = _subagent_supervised.pop(session_id)

    if matched_info is None:
        return {"ok": True}

    display = matched_info.get("customName") or matched_info.get("agentName", "Agent")
    stripped = _strip_markdown(last_message)
    first_line = stripped.split("\n", 1)[0] if stripped else ""
    preview = first_line[:140] if len(first_line) >= 40 else stripped[:140]

    await broadcast_event({
        "type": "session_stopped",
        "session_id": session_id,
        "agent_name": matched_info.get("agentName", ""),
        "custom_name": matched_info.get("customName", ""),
        "display_name": display,
        "preview": preview,
        "raw_text": last_message,
        "conversation_file": matched_info.get("conversationFile", ""),
    })
    return {"ok": True}


@app.post("/hooks/notification")
async def hook_notification(request: dict):
    """Forward Claude notification events (permission_prompt, idle_prompt)."""
    notification_type = request.get("notification_type", request.get("matcher", ""))
    message = request.get("message", "")
    session_id = request.get("session_id", "")

    if not _supervised_sessions:
        return {"ok": True}

    await broadcast_event({
        "type": "claude_notification",
        "notification_type": notification_type,
        "message": message,
        "session_id": session_id,
    })
    return {"ok": True}


@app.post("/hooks/session-start")
async def hook_session_start(request: dict):
    """New Claude session detected — refresh the sidebar in the extension."""
    session_id = request.get("session_id", "")
    transcript = request.get("transcript_path", "")
    cwd = request.get("cwd", "")
    source = request.get("source", "")

    await broadcast_event({
        "type": "session_started",
        "session_id": session_id,
        "transcript_path": transcript,
        "cwd": cwd,
        "source": source,
    })
    return {"ok": True}


# ── Supervised sessions sync (from VS Code extension) ──

@app.post("/hooks/supervised-sessions")
async def update_supervised_sessions(request: dict):
    global _supervised_sessions
    _supervised_sessions = request.get("sessions", {})
    return {"ok": True, "count": len(_supervised_sessions)}


@app.get("/hooks/supervised-sessions")
async def get_supervised_sessions():
    return {"sessions": _supervised_sessions}


@app.post("/hooks/stop-session")
async def hook_stop_session(request: dict):
    """Soft-stop a supervised session.

    Sets `stopped=True` on the matched session. Next PreToolUse returns deny
    with a clear reason so Claude ends its turn gracefully. Matches by
    session_id (conversation UUID) OR agent_name.
    """
    session_id = (request.get("session_id") or "").lower()
    agent_name = request.get("agent_name") or ""
    matched_key = None

    for key, info in _supervised_sessions.items():
        supervised_file = (info.get("conversationFile", "") or "").replace("\\", "/").lower()
        file_uuid = supervised_file.rsplit("/", 1)[-1].replace(".jsonl", "") if supervised_file else ""
        if session_id and file_uuid == session_id:
            matched_key = key
            break
        if agent_name and info.get("agentName") == agent_name:
            matched_key = key
            break

    if matched_key is None and session_id in _subagent_supervised:
        _subagent_supervised[session_id]["stopped"] = True
        return {"ok": True, "scope": "subagent"}

    if matched_key is None:
        return {"ok": False, "error": "Session not supervised"}

    _supervised_sessions[matched_key]["stopped"] = True
    display = _supervised_sessions[matched_key].get("customName") or _supervised_sessions[matched_key].get("agentName", "")
    await broadcast_event({
        "type": "session_stopped_by_user",
        "agent_name": _supervised_sessions[matched_key].get("agentName", ""),
        "display_name": display,
    })
    return {"ok": True, "scope": "session"}


# ── Sidebar data ──

@app.get("/api/conversations")
async def list_conversations(since_hours: int = 168):
    """List Claude conversations from ~/.claude/projects/, grouped by project."""
    projects_dir = Path.home() / ".claude" / "projects"
    if not projects_dir.exists():
        return {"projects": []}

    now = datetime.now().timestamp()
    cutoff = now - (since_hours * 3600)

    results = {}
    try:
        for project_hash_dir in projects_dir.iterdir():
            if not project_hash_dir.is_dir():
                continue

            hash_name = project_hash_dir.name
            decoded = hash_name
            if len(decoded) > 1 and decoded[1] == "-" and decoded[0].isalpha():
                decoded = decoded[0].upper() + ":" + os.sep + decoded[2:]
            decoded = decoded.replace("---", " - ")
            decoded = decoded.replace("-", os.sep)
            project_path = decoded if os.path.exists(decoded) else hash_name

            normalized = decoded.replace("\\", "/")
            name_parts = [p for p in normalized.split("/") if p and not (len(p) == 2 and p.endswith(":"))]
            project_name = name_parts[-1] if name_parts else "root"

            conversations = []
            for jsonl_file in project_hash_dir.glob("*.jsonl"):
                try:
                    stat = jsonl_file.stat()
                    if stat.st_mtime < cutoff or stat.st_size < 10:
                        continue

                    uuid_str = jsonl_file.stem
                    last_msg = ""
                    last_msg_role = ""
                    message_count = 0
                    try:
                        with open(jsonl_file, "r", encoding="utf-8", errors="ignore") as f:
                            for line in f:
                                if not line.strip():
                                    continue
                                try:
                                    data = json.loads(line)
                                except Exception:
                                    continue
                                msg = data.get("message", {})
                                role = msg.get("role", "")
                                if role not in ("user", "assistant"):
                                    continue
                                content = msg.get("content", "")
                                extracted = ""
                                if isinstance(content, list):
                                    for block in content:
                                        if isinstance(block, dict) and block.get("type") == "text":
                                            extracted = block.get("text", "")
                                            break
                                elif isinstance(content, str):
                                    extracted = content
                                if extracted and not extracted.startswith("<"):
                                    last_msg = extracted[:120]
                                    last_msg_role = role
                                    message_count += 1
                    except Exception:
                        pass

                    if not last_msg or message_count == 0:
                        continue

                    conversations.append({
                        "uuid": uuid_str,
                        "file": str(jsonl_file),
                        "goal": last_msg,
                        "last_message_role": last_msg_role,
                        "last_modified": datetime.fromtimestamp(stat.st_mtime).isoformat(),
                        "age_seconds": int(now - stat.st_mtime),
                        "active": (now - stat.st_mtime) < 600,
                        "size_bytes": stat.st_size,
                        "message_count": message_count,
                    })
                except Exception:
                    continue

            if conversations:
                conversations.sort(key=lambda c: c["age_seconds"])
                results[project_path] = {
                    "project": project_path,
                    "project_name": project_name,
                    "hash": hash_name,
                    "conversations": conversations,
                    "active_count": sum(1 for c in conversations if c["active"]),
                }
    except Exception as e:
        return {"projects": [], "error": str(e)}

    projects_list = sorted(results.values(), key=lambda p: -p["active_count"])
    return {"projects": projects_list}


@app.get("/api/session-stats")
async def get_session_stats():
    """Per-session counters (auto-approved / escalated / denied)."""
    return {"stats": _session_counters}


@app.get("/api/cloud-status")
async def get_cloud_status():
    """Sidebar reads this to render the cloud toggle state."""
    return {
        "configured": cloud_enabled(),
        "active": cloud_enabled() and not is_runtime_disabled(),
        "runtime_disabled": is_runtime_disabled(),
    }


@app.post("/api/cloud-toggle")
async def post_cloud_toggle(request: dict):
    """Sidebar flips this to enter/leave private mode without restarting backend."""
    disabled = bool(request.get("disabled", False))
    set_runtime_disabled(disabled)
    return {
        "ok": True,
        "active": cloud_enabled() and not is_runtime_disabled(),
        "runtime_disabled": is_runtime_disabled(),
    }


# ── Helpers ──

# ── Bash command categorization ──

BASH_CATEGORIES: dict[str, list[str]] = {
    "navigate": ["cd ", "cd\n", "cd$", "ls", "pwd", "echo ", "cat ", "which ", "whoami", "date", "hostname", "env", "head ", "tail ", "wc "],
    "git-read": ["git status", "git diff", "git log", "git branch", "git show", "git remote", "git stash list", "git blame", "git rev-parse", "git ls-files", "git config --get"],
    "git-write": ["git add", "git commit", "git pull", "git fetch", "git checkout", "git stash", "git merge", "git rebase", "git cherry-pick", "git tag", "git reset"],
    "git-push": ["git push"],
    "package-read": ["npm list", "npm ls", "npm info", "npm view", "pip list", "pip show", "pip freeze", "yarn list", "yarn info", "pnpm list", "cargo show"],
    "package-install": ["npm install", "npm i ", "npm ci", "yarn add", "yarn install", "pnpm install", "pip install", "pip3 install", "cargo add", "cargo install", "go get", "go install"],
    "build-test": ["npm test", "npm run", "yarn test", "yarn run", "pnpm run", "pytest", "jest", "mocha", "vitest", "make ", "make\n", "make$", "cargo build", "cargo test", "go build", "go test", "dotnet build", "dotnet test", "python -m pytest"],
    "file-safe": ["cp ", "mv ", "mkdir", "touch ", "ln -s"],
    "network-read": ["curl ", "wget ", "ping ", "nslookup ", "dig ", "host ", "traceroute"],
    "process": ["ps ", "ps\n", "ps$", "top", "netstat", "lsof", "kill "],
    "docker-read": ["docker ps", "docker images", "docker logs", "docker inspect", "docker stats", "docker version"],
    "docker-run": ["docker run", "docker build", "docker exec", "docker-compose", "docker compose"],
}

# Commands that ALWAYS trigger user approval, regardless of category selection.
# Matched anywhere in the command (not just the start).
BASH_ALWAYS_ESCALATE_SUBSTRINGS = [
    "rm -rf", "rm -fr",
    "sudo ",
    "dd if=", "dd of=",
    "mkfs",
    "> /dev/", ">/dev/",
    ":(){ :|:",
    "| sh",   # curl ... | sh, wget ... | sh
    "| bash", # piped to bash
    "chmod -R 777",
    "chown -R",
]

BASH_ALWAYS_ESCALATE_WORDS = ["ssh", "scp", "rsync"]


def _bash_always_escalate(command: str) -> bool:
    """Check if the command should always be escalated regardless of category."""
    lower = command.lower()
    # Substring match
    for pat in BASH_ALWAYS_ESCALATE_SUBSTRINGS:
        if pat in lower:
            return True
    # Word-boundary match (ssh as standalone command, not substring like "assh")
    import re
    for word in BASH_ALWAYS_ESCALATE_WORDS:
        if re.search(r"(^|[\s;|&])" + re.escape(word) + r"(\s|$)", lower):
            return True
    return False


def _bash_matches_categories(command: str, enabled_categories: list[str]) -> bool:
    """Check if the command matches any pattern in the enabled categories.

    Patterns are matched against the command PREFIX (after trim).
    """
    cmd = command.strip().lower()
    if not cmd:
        return False
    for cat_id in enabled_categories:
        patterns = BASH_CATEGORIES.get(cat_id, [])
        for pat in patterns:
            # Handle special terminators ($ = end of string, \n = newline)
            if pat.endswith("$"):
                if cmd == pat[:-1].lower():
                    return True
            elif pat.endswith("\n"):
                if cmd == pat[:-1].lower() or cmd.startswith(pat[:-1].lower() + " "):
                    return True
            elif cmd.startswith(pat.lower()):
                return True
    return False


def _tool_summary(tool_name: str, tool_input: dict) -> str:
    if tool_name == "Bash":
        cmd = tool_input.get("command", "")[:80]
        return f"Run command: {cmd}"
    if tool_name in ("Write", "Edit"):
        path = tool_input.get("file_path", "")
        short = path.split("/")[-1].split("\\")[-1] if path else "file"
        return f"{tool_name}: {short}"
    if tool_name in ("WebSearch", "WebFetch"):
        q = tool_input.get("query", tool_input.get("url", ""))[:60]
        return f"Web: {q}"
    return f"Tool: {tool_name}"


# ── WebSocket endpoint ──

# ── Cloud reply handling (replies from mobile / web reach this machine) ──

async def _emit_mobile_action_result(
    request_id: str,
    status: str,
    detail: str,
    final_decision,
    mobile_action_id: str = "",
) -> None:
    """Tell every device the approval was resolved.

    `request_id` is always set (correlates with the original approval_needed).
    `mobile_action_id` is set only when a mobile tap initiated the resolution.
    `status`: applied | expired | session_gone | failed | stopped.
    """
    if not request_id and not mobile_action_id:
        return
    await broadcast_event({
        "type": "mobile_action_result",
        "request_id": request_id,
        "mobile_action_id": mobile_action_id,
        "status": status,
        "detail": detail,
        "final_decision": final_decision,
    })


async def _resolve_approval(
    request_id: str,
    decision: str,
    reason: str,
    mobile_action_id: str = "",
) -> bool:
    """Single entry point for resolving a pending PreToolUse approval.

    Sets the response, unblocks the waiting hook, and broadcasts
    mobile_action_result so every device (mobile + VS Code on other machines)
    can mark the approval as decided. Returns False if the request_id is gone
    (already resolved or timed out).
    """
    if request_id not in _pending_approvals:
        if mobile_action_id:
            await _emit_mobile_action_result(request_id, "expired",
                "Hook already decided or timed out before reply arrived.",
                None, mobile_action_id)
        return False
    _approval_responses[request_id] = {"decision": decision, "reason": reason}
    _pending_approvals[request_id].set()
    await _emit_mobile_action_result(request_id, "applied", reason, decision, mobile_action_id)
    return True


async def _handle_cloud_reply(reply: dict) -> None:
    """A reply arrived from cloud. Route it into the right local flow."""
    original_type = reply.get("original_event_type", "")
    reply_text = (reply.get("reply_text") or "").strip()
    original = reply.get("original", {}) or {}
    meta = reply.get("meta", {}) or {}
    action = (meta.get("action") or "").lower()
    mobile_action_id = meta.get("mobile_action_id", "")

    # Soft-stop kill switch from mobile — independent of any pending approval
    if action == "stop_session":
        result = await hook_stop_session({
            "session_id": original.get("session_id") or meta.get("session_id") or "",
            "agent_name": original.get("agent_name") or "",
        })
        if result.get("ok"):
            await _emit_mobile_action_result(mobile_action_id, "stopped",
                "Session stopped — Claude will wind down on the next tool call.", None)
        else:
            await _emit_mobile_action_result(mobile_action_id, "session_gone",
                "Session no longer supervised.", None)
        return

    if original_type == "approval_needed":
        request_id = original.get("request_id", "")
        if not request_id:
            await _emit_mobile_action_result("", "failed",
                "Reply missing original.request_id — can't route to a hook.",
                None, mobile_action_id)
            return

        # Structured action (new contract) takes precedence over text matching.
        if action == "approve":
            decision, reason = "allow", "Approved via mobile"
        elif action == "reject":
            decision = "deny"
            reason = f"Rejected via mobile: {reply_text}" if reply_text else "Rejected via mobile"
        elif action == "answer":
            # AskUserQuestion answer from mobile. The user picked an option or
            # typed a custom answer; pass it through as the deny reason so Claude
            # reads it as feedback on the AskUserQuestion call (matches the
            # extension's local AskUserQuestion path).
            answer = (meta.get("answer") or reply_text or "").strip()
            decision = "deny"
            reason = f"User answered via Orchid — {answer}" if answer else "User dismissed Orchid question"
        elif action == "snooze":
            decision, reason = "deny", "User snoozed — please end this turn; we'll resume later."
        elif action == "dismiss":
            decision, reason = "deny", "User dismissed on mobile."
        else:
            # Legacy text-match fallback for older mobile clients
            lower = reply_text.lower()
            if lower in {"yes", "y", "approve", "allow", "ok"}:
                decision, reason = "allow", "Approved via mobile reply"
            elif lower in {"no", "n", "reject", "deny"}:
                decision, reason = "deny", "Rejected via mobile reply"
            else:
                decision, reason = "deny", f"Mobile reply: {reply_text}"

        await _resolve_approval(request_id, decision, reason, mobile_action_id)
        return

    # Other event types ignored. Followup text replies removed — Orchid is a
    # supervisor, not a chat imitation.


@app.on_event("startup")
async def _startup_cloud_listener() -> None:
    if cloud_enabled():
        asyncio.create_task(run_reply_listener(_handle_cloud_reply))


@app.websocket("/ws")
async def websocket_endpoint(websocket: WebSocket):
    """Real-time event stream for the VS Code extension."""
    await websocket.accept()
    _ws_clients.append(websocket)
    try:
        for evt in _recent_ws_events:
            await websocket.send_json(evt)
        while True:
            await websocket.receive_text()  # keep alive
    except WebSocketDisconnect:
        pass
    finally:
        if websocket in _ws_clients:
            _ws_clients.remove(websocket)
