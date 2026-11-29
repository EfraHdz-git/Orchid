# Owlid

**An open-source supervision layer for AI coding agents.** Rules settle the obvious, a lead agent triages the ambiguous, and humans are asked only about what is actually risky, wherever they are: the terminal, a phone, Slack, or their AI assistant (Claude, ChatGPT, Gemini).

> **Status: early development (v1 rewrite in Go).** Nothing here is usable yet. The design is complete and the build is starting; follow along in [docs/ROADMAP.md](docs/ROADMAP.md).
>
> Owlid was previously developed as *Orchid*, a Python prototype for Claude Code only. That code is preserved under the [`v0-python`](https://github.com/EfraHdz-git/owlid/tree/v0-python) tag.

## Why

Developers now run many agents at once (Claude Code, Codex, Cursor, Antigravity) across several machines. Each one either interrupts constantly or runs with permissions nobody is watching. Owlid sits on the hooks those agents already expose and makes one decision per action:

1. **Rules** decide the obvious cases instantly and explainably. Shell commands are parsed into a syntax tree, so `ls; git push --force` cannot hide behind `ls`.
2. **A lead agent** (optional, bring your own model) explains, triages and answers routine questions.
3. **A human** approves what is risky, on whatever surface they already use. Unanswered requests park safely instead of failing open.

Every decision lands in a tamper-evident audit log. In team mode, risky actions route to whoever owns that risk, which makes Owlid change management for AI agents.

## Principles

- **The model advises, the human decides.** No LLM can approve a risky action.
- **Supervise actions, never people.** No prompts, keystrokes or productivity metrics are collected.
- **Local-first.** Session content never leaves the machine.
- **Fail safe, not open.** If anything is down, critical rules still hold.

## Documentation

- [Architecture](docs/ARCHITECTURE.md): components, policy model, decision routing, threat model
- [Roadmap](docs/ROADMAP.md): phases and the demo that closes each one

## Building

Requires Go 1.26 or newer.

```sh
go build ./cmd/owlid
./owlid version
```

## License

[Apache-2.0](LICENSE)
