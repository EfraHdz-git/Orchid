#!/usr/bin/env python3
"""Orchid PreToolUse hook — local command hook for Claude Code.

Reads tool details from stdin (JSON), POSTs to Orchid backend,
returns the decision to Claude. If Orchid is unreachable, falls
through to Claude's normal permission prompt ("ask").

Install: add to ~/.claude/settings.json:
{
  "hooks": {
    "PreToolUse": [{
      "matcher": ".*",
      "hooks": [{
        "type": "command",
        "command": "python path/to/orchid_hook.py"
      }]
    }]
  }
}
"""

import json
import sys
import os
import datetime
import urllib.request
import urllib.error

ORCHID_URL = "http://127.0.0.1:8420/hooks/pre-tool-use"
TIMEOUT = 120  # seconds — Orchid may hold the request while waiting for user
LOG_FILE = os.path.join(os.path.expanduser("~"), ".orchid", "hook.log")


def log(msg):
    os.makedirs(os.path.dirname(LOG_FILE), exist_ok=True)
    with open(LOG_FILE, "a", encoding="utf-8") as f:
        ts = datetime.datetime.now().strftime("%H:%M:%S")
        f.write(f"[{ts}] {msg}\n")


def main():
    try:
        # Read hook input from stdin
        raw = sys.stdin.read()
        log(f"HOOK FIRED — raw input length: {len(raw)}")

        if not raw.strip():
            log("Empty input, allowing")
            sys.exit(0)  # No input, allow

        hook_input = json.loads(raw)
        tool_name = hook_input.get("tool_name", "?")
        tool_input = hook_input.get("tool_input", {})
        log(f"Tool: {tool_name} | Input: {json.dumps(tool_input)[:120]}")

        # POST to Orchid backend
        data = json.dumps(hook_input).encode("utf-8")
        req = urllib.request.Request(
            ORCHID_URL,
            data=data,
            headers={"Content-Type": "application/json"},
            method="POST",
        )

        log(f"POSTing to {ORCHID_URL}...")
        with urllib.request.urlopen(req, timeout=TIMEOUT) as resp:
            result = json.loads(resp.read().decode("utf-8"))

        decision = result.get("decision", "ask")
        reason = result.get("reason", "")
        log(f"Orchid responded: decision={decision}, reason={reason[:80]}")

        if decision == "allow":
            output = {
                "hookSpecificOutput": {
                    "hookEventName": "PreToolUse",
                    "permissionDecision": "allow",
                    "permissionDecisionReason": reason or "Approved by Orchid",
                }
            }
            json.dump(output, sys.stdout)
            sys.exit(0)

        elif decision == "deny":
            # Exit code 2 = blocking error
            print(reason or "Blocked by Orchid policy", file=sys.stderr)
            sys.exit(2)

        else:
            # "ask" — fall through to Claude's normal permission prompt
            if reason:
                output = {
                    "hookSpecificOutput": {
                        "hookEventName": "PreToolUse",
                        "permissionDecision": "ask",
                        "permissionDecisionReason": reason,
                    }
                }
                json.dump(output, sys.stdout)
            sys.exit(0)

    except (urllib.error.URLError, ConnectionRefusedError, TimeoutError) as e:
        log(f"Orchid unreachable: {e} — falling through to Claude prompt")
        sys.exit(0)
    except Exception as e:
        log(f"Hook error: {e}")
        sys.exit(0)


if __name__ == "__main__":
    main()
