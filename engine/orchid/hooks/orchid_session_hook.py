#!/usr/bin/env python3
"""Orchid SessionStart hook — fires when a Claude session starts.

Notifies the backend immediately so the sidebar can show new sessions
without waiting for JSONL polling or user interaction.
"""

import json
import sys
import os
import datetime
import urllib.request
import urllib.error

ORCHID_URL = "http://127.0.0.1:8420/hooks/session-start"
LOG_FILE = os.path.join(os.path.expanduser("~"), ".orchid", "hook.log")


def log(msg):
    os.makedirs(os.path.dirname(LOG_FILE), exist_ok=True)
    with open(LOG_FILE, "a", encoding="utf-8") as f:
        ts = datetime.datetime.now().strftime("%H:%M:%S")
        f.write(f"[{ts}] SESSION: {msg}\n")


def main():
    try:
        raw = sys.stdin.read()
        if not raw.strip():
            sys.exit(0)

        hook_input = json.loads(raw)
        session_id = hook_input.get("session_id", "")
        transcript = hook_input.get("transcript_path", "")
        cwd = hook_input.get("cwd", "")
        source = hook_input.get("source", "startup")

        log(f"New session: {session_id[:12]} cwd={cwd} source={source}")

        payload = {
            "session_id": session_id,
            "transcript_path": transcript,
            "cwd": cwd,
            "source": source,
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
