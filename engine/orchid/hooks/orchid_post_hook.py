#!/usr/bin/env python3
"""Orchid PostToolUse hook — sends tool results to backend for progress tracking."""

import json
import sys
import os
import datetime
import urllib.request
import urllib.error

ORCHID_URL = "http://127.0.0.1:8420/hooks/post-tool-use"
LOG_FILE = os.path.join(os.path.expanduser("~"), ".orchid", "hook.log")


def log(msg):
    os.makedirs(os.path.dirname(LOG_FILE), exist_ok=True)
    with open(LOG_FILE, "a", encoding="utf-8") as f:
        ts = datetime.datetime.now().strftime("%H:%M:%S")
        f.write(f"[{ts}] POST: {msg}\n")


def main():
    try:
        raw = sys.stdin.read()
        if not raw.strip():
            sys.exit(0)

        hook_input = json.loads(raw)
        tool_name = hook_input.get("tool_name", "?")
        log(f"PostToolUse: {tool_name}")

        data = json.dumps(hook_input).encode("utf-8")
        req = urllib.request.Request(
            ORCHID_URL, data=data,
            headers={"Content-Type": "application/json"}, method="POST",
        )
        urllib.request.urlopen(req, timeout=5)
    except Exception:
        pass

    sys.exit(0)


if __name__ == "__main__":
    main()
