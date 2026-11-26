# Orchid desktop (experimental)

Electron shell that predates the VS Code extension. It starts the local engine, opens Claude Code sessions in embedded terminals (node-pty and xterm.js) or as background `stream-json` processes, and correlates each session with its Claude Code conversation file.

This shell is kept for reference. Active development happens in `vscode/`, `engine/` and `cloud/`. In particular, its follow-up reply path still uses a one-shot `claude --resume`, the approach the main product removed because it races a live session.

## Run

```bash
npm install
npm run dev          # build main + renderer, then launch Electron
```

`npm run dist` packages a Windows installer with electron-builder and bundles `../engine` as an extra resource. Python is discovered from `ORCHID_PYTHON_PATH`, a local venv, or the system PATH.
