#!/usr/bin/env python3
"""Orchid Notification hook — forwards permission_prompt and idle_prompt to backend."""

import json
import sys
import os
import datetime
import urllib.request
import urllib.error

ORCHID_URL = "http://127.0.0.1:8420/hooks/notification"
LOG_FILE = os.path.join(os.path.expanduser("~"), ".orchid", "hook.log")


def log(msg):
    os.makedirs(os.path.dirname(LOG_FILE), exist_ok=True)
    with open(LOG_FILE, "a", encoding="utf-8") as f:
        ts = datetime.datetime.now().strftime("%H:%M:%S")
        f.write(f"[{ts}] NOTIFY: {msg}\n")


def main():
    try:
        raw = sys.stdin.read()
        if not raw.strip():
            sys.exit(0)

        hook_input = json.loads(raw)
        notification_type = hook_input.get("notification_type", hook_input.get("matcher", "?"))
        message = hook_input.get("message", "")
        log(f"{notification_type}: {message[:80]}")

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
