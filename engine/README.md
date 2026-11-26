# Orchid engine

Local FastAPI backend that Claude Code hooks talk to. It holds the approval gate, keeps per-session supervision state, pushes events to the VS Code extension over WebSocket and, when enabled, mirrors them to Orchid Cloud.

## Layout

| Path | Purpose |
|---|---|
| `orchid/cli.py` | `watch` command that starts the server (default `127.0.0.1:8420`) |
| `orchid/api/routes.py` | Hook endpoints, approval gate, soft stop, subagent inheritance, WebSocket hub |
| `orchid/api/cloud_forwarder.py` | Fire-and-forget event mirror and per-machine reply listener (SSE) |
| `orchid/api/machine.py` | Stable `machine_id` in `~/.orchid/machine_id` and friendly machine name |
| `orchid/hooks/` | Claude Code command hooks (stdlib only): PreToolUse, PostToolUse, Notification, Stop, SessionStart |

## Endpoints

| Method and path | Called by | Purpose |
|---|---|---|
| `POST /hooks/pre-tool-use` | PreToolUse hook | Returns `allow`, `deny` with reason, or holds the request for a human |
| `POST /hooks/respond` | VS Code extension | Resolves a held approval |
| `POST /hooks/post-tool-use` | PostToolUse hook | Progress events |
| `POST /hooks/notification` | Notification hook | Forwards `permission_prompt` and `idle_prompt` |
| `POST /hooks/stop` | Stop hook | End-of-turn event with the agent's last message |
| `POST /hooks/session-start` | SessionStart hook | Announces a new session to the sidebar |
| `POST/GET /hooks/supervised-sessions` | VS Code extension | Syncs which sessions are supervised and their policy |
| `POST /hooks/stop-session` | Extension or cloud reply | Soft stop: next tool call is denied with a reason |
| `GET /api/conversations`, `/api/session-stats` | VS Code extension | Sidebar data |
| `GET /api/cloud-status`, `POST /api/cloud-toggle` | VS Code extension | Cloud forwarding state (off by default at runtime) |
| `WS /ws` | VS Code extension | Live event stream |

## Run

```bash
python -m venv .venv
source .venv/bin/activate            # Windows: .venv\Scripts\activate
pip install -r requirements.txt
python -m orchid.cli watch --port 8420
```

Environment variables are listed in [`.env.example`](.env.example). The cloud forwarder reads them from the process environment, so export them before starting the engine by hand. The `--no-voice` flag is accepted only for backward compatibility and has no effect.

Hook activity is logged to `~/.orchid/hook.log`.
