# Orchid for VS Code

The primary Orchid client. It installs and manages the Claude Code hooks, starts the local engine, and gives each Claude Code session a supervision policy and an approval UI inside VS Code.

## Features

- **Setup wizard** (`Orchid: Setup (first-time install)`): locates the engine and Python, installs engine dependencies, optionally verifies and stores an Orchid Cloud API key, writes five hook wrappers to `~/.claude/hooks/` and registers them in `~/.claude/settings.json` after a timestamped backup.
- **Session sidebar**: lists recent Claude Code conversations, marks supervised ones, supports search and filtering.
- **Policy panel** per session: auto-approved tools, Bash command categories (with an always-escalate safety net), and subagent (`Task`) tools.
- **Notifications**: approve or reject held tool calls, and answer `AskUserQuestion` prompts by picking one of the options.
- **Soft stop** for a single session or all supervision.
- **Cloud credentials** stored in VS Code SecretStorage (per machine, not synced).

## Build

```bash
npm install
npm run build        # or: npm run watch
npm run package      # produces a .vsix; requires @vscode/vsce
```

Press F5 with this folder open to launch an Extension Development Host.

## Settings

| Setting | Default | Purpose |
|---|---|---|
| `orchid.enginePath` | auto-detected | Folder that contains `engine/orchid/cli.py` |
| `orchid.pythonPath` | auto-detected | Python used to run the engine |
| `orchid.port` | `8420` | Engine port |
| `orchid.cloudMode` | `remote` | `remote`, `local-spawn` (run `cloud/` locally) or `disabled` |
| `orchid.cloudUrl` | `https://orchid.codetrend.com` | Orchid Cloud base URL |
| `orchid.cloudPort` | `8421` | Port for `local-spawn` |
| `orchid.machineName` | hostname | Name shown on mobile for this machine |
| `orchid.conversationsWindowHours` | `168` | Sidebar history window |

## Uninstall

`Orchid: Uninstall hooks` removes Orchid entries from `~/.claude/settings.json` (after a backup) and deletes the hook scripts. Then remove the extension from the Extensions view.
