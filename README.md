# Orchid

Human-in-the-loop supervision for Claude Code agents: a synchronous approval gate on every tool call, answerable from VS Code or a phone.

**Live demo:** [orchid.codetrend.com](https://orchid.codetrend.com) (animated replay of a supervised session; no install required)

## Overview

Autonomous coding agents are most useful when they run unattended, and most dangerous at the same moment. Claude Code's built-in permission prompt only works if someone is sitting at the terminal. Disabling it trades safety for throughput.

Orchid sits between those two options. It registers Claude Code hooks that route every tool call of a supervised session through a local engine. Routine, side-effect-free work is approved immediately according to per-session rules. Anything risky is held open while Orchid asks a human, in VS Code or on a phone, and the decision is returned to Claude Code as the hook's answer. The agent keeps working; the human stays in control of what matters.

What it does today:

- Gates every tool call of a supervised session (allow, deny with a reason Claude can read, or escalate to a human).
- Lets each session define its own policy: auto-approved tools, Bash command categories, and how subagents spawned with `Task` are handled. Subagents inherit the parent's policy.
- Keeps a hard safety net for Bash: commands matching an always-escalate list are routed to a human unless the session explicitly opts into the "dangerous" category.
- Surfaces `AskUserQuestion` prompts as structured options instead of a terminal prompt, so they can be answered remotely.
- Streams progress (`PostToolUse`), Claude Code notifications and end-of-turn summaries (`Stop`) to every connected client.
- Supports a soft stop from VS Code or the phone: the session's next tool call is denied with a clear reason, so Claude ends its turn cleanly instead of being killed mid-edit.
- Mirrors events through Orchid Cloud, with replies routed back only to the machine that emitted the event (multi-machine aware).

## Architecture

```mermaid
flowchart LR
    CC["Claude Code session"] -->|"PreToolUse / PostToolUse / Stop /<br/>Notification / SessionStart"| H["Hook scripts<br/>(~/.claude/hooks)"]
    H -->|"HTTP, held open<br/>for PreToolUse"| E["Local engine<br/>FastAPI :8420"]
    E <-->|"WebSocket"| VS["VS Code extension<br/>sidebar + notifications"]
    E -->|"POST /v1/events/ingest"| C["Orchid Cloud<br/>FastAPI on AWS"]
    C --- B["Amazon Bedrock<br/>Claude Haiku 4.5<br/>/v1/classify"]
    C -->|"SSE /v1/events/stream"| P["Phone / web client"]
    P -->|"POST /v1/events/{id}/reply<br/>approve / reject / snooze / answer / stop"| C
    C -->|"SSE /v1/replies/stream<br/>(per machine_id)"| E
    VS -->|"POST /hooks/respond"| E
    E -->|"allow / deny + reason / ask"| H
    H -->|"permissionDecision"| CC
```

Request path for a gated tool call:

1. Claude Code invokes the `PreToolUse` hook, which POSTs the tool call to the local engine.
2. The engine matches the call to a supervised session. Always-safe tools and tools allowed by the session policy return `allow` immediately.
3. Otherwise the engine holds the HTTP request open, broadcasts `approval_needed` to the VS Code extension over WebSocket and, when cloud forwarding is on, to Orchid Cloud.
4. The first answer wins, whether it comes from VS Code (`/hooks/respond`) or from the phone (cloud reply stream). The engine resolves the pending request and broadcasts `mobile_action_result` so every other client marks it as decided.
5. The hook translates the decision into Claude Code's hook output: `allow`, a blocking `deny` whose reason Claude reads as feedback, or `ask` to fall back to Claude's own prompt.

If the engine is unreachable, the hook falls through to Claude Code's normal permission prompt. On the engine side, a supervised approval that is not answered within 10 minutes is denied rather than allowed.

## Key design decisions

**Synchronous gate, not a monitor.** Supervision is enforced in `PreToolUse`, before the tool runs. Watching transcripts after the fact can report damage but cannot prevent it. Holding the hook request open is what makes remote approval a real control rather than a notification.

**Structured answers only.** Remote replies are limited to approve, reject, snooze, dismiss, stop, and choosing one of an `AskUserQuestion`'s options. Free-text replies were removed. The earlier implementation injected text by running `claude --resume` against a live session, which races the running client on the same conversation file and corrupted a real session log. Every remote action now resolves a pending hook decision, which is the one channel Claude Code already expects input on.

**Soft stop over kill.** Stopping a session flips a flag in the engine. The next `PreToolUse` returns `deny` with "Session stopped by user via Orchid", so Claude finishes its turn with files and state consistent. Killing the process risks half-applied edits.

**Fail-closed for supervised work, fail-open for everything else.** Unsupervised sessions are never affected. A supervised approval that times out is denied, because a user who opted into supervision should never be silently bypassed.

**Privacy-first cloud.** Cloud forwarding requires both a URL and an API key, and starts disabled at runtime until toggled on from the sidebar. The local loop (engine plus VS Code) works with the cloud off. API keys are kept in VS Code SecretStorage, not in settings.

**Per-machine reply routing.** Each engine has a stable `machine_id`. Cloud events carry the origin machine, and replies are delivered only on that machine's reply stream, so one user can supervise sessions on several computers from one phone without cross-talk.

**Model-assisted triage on Bedrock.** Orchid Cloud exposes `/v1/classify`, which sends an agent's final message to Claude Haiku 4.5 on Amazon Bedrock and returns a normalized result (`is_waiting`, `action_type`, summary, up to five answer options, confidence) with an in-memory LRU cache. Model output is validated and clamped server side; options are dropped for non-answerable results.

## Tech stack

| Layer | Technology |
|---|---|
| Agent integration | Claude Code hooks (command hooks, Python 3 stdlib only) |
| Local engine | Python 3.11+, FastAPI, Uvicorn, WebSockets, httpx, Click, pydantic-settings |
| VS Code extension | TypeScript, VS Code API (webviews, SecretStorage), esbuild |
| Desktop shell | Electron 33, TypeScript, node-pty, xterm.js |
| Cloud | Python, FastAPI, Server-Sent Events, boto3, Amazon Bedrock (Claude Haiku 4.5) |
| Hosting | AWS EC2, systemd, TLS reverse proxy |
| Showcase | Static HTML, CSS and JavaScript |

## Repository structure

```
Orchid/
├── engine/     Local backend: hook endpoints, approval gate, WebSocket hub, cloud forwarder, hook scripts
├── vscode/     VS Code extension: setup wizard, session sidebar, per-session policy panel, notifications
├── cloud/      Orchid Cloud: event hub with SSE, per-machine reply routing, Bedrock classifier, deploy files
├── desktop/    Electron shell that launches Claude Code sessions in embedded terminals (experimental)
└── showcase/   Static animated replay published at orchid.codetrend.com
```

## Getting started

### Prerequisites

- Claude Code CLI installed and working
- Python 3.11 or newer
- Node.js 20 or newer and npm (to build the extension or desktop shell)
- VS Code 1.85 or newer
- Bash on the PATH for the generated hook wrappers (Git Bash or WSL on Windows)
- For Orchid Cloud with classification: an AWS account with Bedrock access to Claude Haiku 4.5

### 1. Engine

```bash
cd engine
python -m venv .venv
source .venv/bin/activate            # Windows: .venv\Scripts\activate
pip install -r requirements.txt
python -m orchid.cli watch --port 8420
```

Configuration is documented in [`engine/.env.example`](engine/.env.example). The VS Code extension starts the engine for you, so running it by hand is only needed for development.

### 2. VS Code extension

```bash
cd vscode
npm install
npm run build          # or: npm run watch
npm run package        # optional, produces a .vsix (requires @vscode/vsce)
```

Open the `vscode/` folder in VS Code and press F5 to run an Extension Development Host, or install the packaged `.vsix`. Then run **Orchid: Setup (first-time install)** from the command palette. The wizard locates the engine and Python, installs the engine dependencies, optionally stores a cloud API key, writes five hook wrappers to `~/.claude/hooks/` and registers them in `~/.claude/settings.json` after taking a timestamped backup. **Orchid: Uninstall hooks** reverses it.

Supervise a session from the Orchid sidebar and configure its policy in the session panel.

### 3. Orchid Cloud (optional)

```bash
cd cloud
python -m venv .venv
source .venv/bin/activate
pip install -r requirements.txt
export ORCHID_CLOUD_API_KEYS=dev-local-key AWS_REGION=us-east-1   # see cloud/.env.example
uvicorn orchid_cloud.app:app --host 127.0.0.1 --port 8421 --reload
```

For local development the extension can also spawn the cloud itself (`orchid.cloudMode = "local-spawn"`), or run fully local (`orchid.cloudMode = "disabled"`). Production deployment files for EC2 and systemd are in [`cloud/deploy/`](cloud/deploy).

### 4. Desktop shell (optional)

```bash
cd desktop
npm install
npm run dev
```

### 5. Showcase

`showcase/` is a static site. Serve the folder with any static file server, for example `python -m http.server 8080 --directory showcase`.

## Status

Portfolio project, used privately by the author to supervise his own Claude Code sessions. The VS Code extension, local engine and Orchid Cloud are the active path. The Electron desktop shell is an earlier experiment and is not maintained at the same level. The cloud event hub is in-memory by design for a single instance; a shared pub/sub layer would be required for horizontal scaling. There is no automated test suite in the current working tree; earlier tests targeted modules that were removed during the move to the hook-based architecture.

> **About this repository.** This is a public snapshot of a project I develop privately. It was published with credentials, account identifiers and private data removed, so its history starts at publication.

## Author

Built by Efraim Hernandez · https://efraprojects.com
