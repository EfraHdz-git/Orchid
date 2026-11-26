#!/usr/bin/env python3
"""Orchid Stop hook — fires when Claude finishes a turn.

Reads the last assistant message from the transcript and sends a "task done"
notification to Orchid backend. This is the trigger for "agent X is done" alerts.
"""

import json
import sys
import os
import datetime
import urllib.request
import urllib.error

ORCHID_URL = "http://127.0.0.1:8420/hooks/stop"
LOG_FILE = os.path.join(os.path.expanduser("~"), ".orchid", "hook.log")


def log(msg):
    os.makedirs(os.path.dirname(LOG_FILE), exist_ok=True)
    with open(LOG_FILE, "a", encoding="utf-8") as f:
        ts = datetime.datetime.now().strftime("%H:%M:%S")
        f.write(f"[{ts}] STOP: {msg}\n")


def extract_last_assistant_message(transcript_path: str) -> str:
    """Read the JSONL and return the text of the last assistant message."""
    if not transcript_path or not os.path.exists(transcript_path):
        return ""

    last_text = ""
    try:
        with open(transcript_path, "r", encoding="utf-8", errors="ignore") as f:
            for line in f:
                if not line.strip():
                    continue
                try:
                    data = json.loads(line)
                except Exception:
                    continue
                msg = data.get("message", {})
                if msg.get("role") == "assistant":
                    content = msg.get("content", "")
                    if isinstance(content, list):
                        for block in content:
                            if isinstance(block, dict) and block.get("type") == "text":
                                text = block.get("text", "")
                                if text:
                                    last_text = text
                                    break
                    elif isinstance(content, str):
                        last_text = content
    except Exception:
        pass

    return last_text


def main():
    try:
        raw = sys.stdin.read()
        if not raw.strip():
            sys.exit(0)

        hook_input = json.loads(raw)
        transcript = hook_input.get("transcript_path", "")
        session_id = hook_input.get("session_id", "")

        log(f"Stop fired for session {session_id[:12]}")

        # Extract last assistant message
        last_msg = extract_last_assistant_message(transcript)
        if last_msg:
            log(f"Last message: {last_msg[:100]}")

        # Send to backend
        payload = {
            "session_id": session_id,
            "transcript_path": transcript,
            "last_message": last_msg[:500],  # cap at 500 chars
        }

        data = json.dumps(payload).encode("utf-8")
        req = urllib.request.Request(
            ORCHID_URL, data=data,
            headers={"Content-Type": "application/json"}, method="POST",
        )
        urllib.request.urlopen(req, timeout=5)
    except Exception as e:
        log(f"error: {e}")

    sys.exit(0)


if __name__ == "__main__":
    main()
