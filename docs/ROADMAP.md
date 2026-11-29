# Owlid v1 Roadmap

Each phase ends with a demo that works end to end. Later phases are direction, not commitment. See [ARCHITECTURE.md](ARCHITECTURE.md) for the design.

## Phase 0: Foundations
- Name: Owlid (decided). License: Apache-2.0.
- Go module, CI (lint, test, race detector), goreleaser skeleton, signed releases.
- Canonical event model and protocol docs (`docs/protocol.md`).

**Exit:** `owlid version` builds and releases for Windows, macOS and Linux.

## Phase 1: Local core (solo, Claude Code)
- [x] `owlid hook claude-code` adapter with timeout derived from hook config.
- [x] Policy engine: YAML policies, most-severe-wins, shell syntax-tree analysis, path rules, last-good policy.
- [x] Daemon over local IPC; SQLite audit with hash chain and signatures.
- [x] Offline enforcement of critical rules in the hook.
- [x] Parking and one-time grants (exact action, same session, single use, 24 h).
- [x] ntfy notifier with signed action buttons; replies over a private topic (no inbound port); redaction.
- [x] Manual desk/away switch (`owlid away` / `owlid desk`), local `approvals` / `approve` / `deny`. Presence detection replaces the switch in phase 2.
- [x] CLI: `init`, `uninstall`, `policy test`, `audit verify` / `audit tail`.
- [x] CLI: `doctor` (exit 0 healthy, 1 degraded, 2 unhealthy), `replay` (re-evaluate the audit log or a JSONL dataset under the current policy).
- [x] Built-in policy pack and a test corpus of tricky shell commands (chaining, `sh -c`, substitution).

**Exit:** an agent's `ls; git push --force` is escalated, approved from a phone through ntfy, and the audit chain verifies. With the daemon stopped, `.env` reads are still blocked.

### Phase 1 wrap-up
- [x] WhatsApp notifier (Cloud API, template messages, redacted one-line summary); fan-out to every configured channel.
- [x] Daemon autostart: `owlid service install|uninstall|status` (Windows per-user logon entry, launchd agent, systemd user unit); `owlid daemon --log`.
- [x] Merge the test-hardening branch: about 90 new tests and a fuzz target, 105 new evasion corpus cases (52 former allows now escalate or deny), variable propagation, glob-aware path checks; 4 of 5 bugs it found fixed.

Known policy gaps (from adversarial review), scheduled for phase 2:
- [x] Shell writes outside the working directory: write targets are tracked per command; `shell.write_outside_cwd` escalates them (temp directories and `/dev/null` exempt).
- [x] Recursive reads (`grep -r`, `rg --hidden`, `cp -r`, `tar c`, `zip -r`) escalate when the tree contains secrets (`secrets.recursive_read`, checked on disk); Grep tool `glob` filters are checked as path patterns.
- [x] `PATH` hijack: prepending a relative or temp directory ahead of the inherited `PATH` is a risky assignment (escalates unless the profile relaxes unanalyzable commands); `$HOME/...`, absolute and appended entries stay allowed.
- [x] Interpreter code naming protected files: string literals in `-c`/`-e` code, heredoc and here-string programs are checked as paths, and opaque commands are still subject to path rules, so critical rules hold even under the admin profile (the exact command seen live is a regression test).
- Running repo-controlled scripts (`npm run`, `make`, `python x.py`) is allowed by design and is the largest indirect-execution surface.
- Periodic fuzzing in CI.

## Phase 2: Any agent, at the desk, with profiles
- [x] Profiles: built-in packs `admin`, `staff`, `senior`, `junior` (`owlid profile list|show|use|clear`), **locked layers** (user and repo layers can tighten, never loosen), `allow:` and `route:` in the policy schema, `approvers` on escalations.
- [x] Protocol: `approvers` on rules, verdicts and decisions; `requester` on approval requests; the requester cannot approve a routed request (role checks on the approver arrive with hub identities).
- [x] Codex CLI adapter (`owlid init codex`): no-native-prompt agents park escalations locally instead of receiving `ask`.
- [x] Cursor adapter (`owlid init cursor`): shell, MCP, file reads, edits, deletes, searches and subagents; installed `failClosed`; live-validated in `--force` mode (found and fixed: `--force` runs a hook's `ask`, so escalations are parked).
- [x] Antigravity CLI adapter (`owlid init antigravity`; Antigravity CLI replaced Gemini CLI on 2026-06-18): all tools; live-validated with skip-permissions on (found and fixed: live tool names differ from the docs, and skip-permissions runs a `force_ask`, so escalations are parked).
- [x] `owlid doctor` checks every installed agent's hook; tamper rules cover Cursor and Antigravity hook files (user and workspace).
- [x] `owlid run [--wait] -- <cmd>`: launch-time policy for tools without hooks (the program name comes from the real target, so it cannot be disguised; `--wait` blocks until a parked request is answered; with no prompt to fall back on, anything short of allow exits 126). `owlid shim add|remove|list|dir` writes PATH shims (a POSIX script; on Windows a copy of `owlid.exe` plus a sidecar, never a `.cmd`); `owlid shim` is a critical self-control command; `owlid run -- X` is judged as `X` in agents' hooks.
- [x] Presence detection: idle time from the OS (Windows GetLastInputInfo, macOS ioreg, Linux xprintidle); `auto` mode by default with a configurable `away_after`; `owlid away`/`desk` become manual overrides; a remote request is withdrawn and moved to the desk when the user returns; presence recorded on every audit entry.
- [x] Attention router, from pre-action hooks only: parked requests waiting 5 min or more, two sessions writing the same file within 30 min, a session retrying the same blocked action 3 times in 10 min. Shown in `owlid status` and the UI overview (dismissable). Failure patterns (a test failing N times) need post-action hooks: later.
- [x] Local web UI (`owlid ui`): overview, approvals, activity, sessions, policy tester; loopback, Host/Origin checks, in-memory session token, strict CSP; no Node toolchain (plain HTML/JS embedded).
- [x] PowerShell analyzer: cmdlets translated to the rule vocabulary; aliases, abbreviated parameters, script blocks, Invoke-Expression and -EncodedCommand analyzed; 40-case corpus and a fuzz target.

- [x] Pre-phase-3 QA (2026-11-29): adversarial code review and a Playwright UI pass, both by independent agents. Fixed: cmd.exe injection through `.cmd` shims and `.bat`/`.cmd` targets of `owlid run`; `owlid run` launching non-critical escalations while the daemon was down; grants usable in any directory; an Antigravity agent-chosen `Cwd` shifting where policy evaluated; tools whose target could not be read being allowed as plain writes; hook input with a UTF-8 BOM rejected; and 19 UI issues (phone layout, empty and error states, drawer behavior, dark-mode controls). Verified: Claude Code holds an escalation even in bypass-permissions mode.

**Exit:** the same policy governs Claude Code, Codex, Cursor and Antigravity sessions; a `junior` profile cannot loosen its rules locally; at the desk Owlid stays quiet except for meaningful signals.

## Phase 3: Hub, identity and supervisor approval
Delivered in slices. **3a (done, live at https://owlid.codetrend.com):** `owlid hub` (one binary + SQLite), people with roles and groups, passkeys (WebAuthn, user verification required) from invite links, `owlid login` device-code enrollment with a pinned hub key, escalations routed to approver groups and decided with a fresh passkey assertion bound to the request, action and data shown, hub-signed decisions delivered by daemon long poll, separation of duties checked by hub and daemon, WhatsApp to approvers with a link, mobile approval pages. **3b (done, live):** WhatsApp Approve/Deny buttons through the number's webhook (a relay in the webhook owner forwards owlid: payloads, HMAC-signed); payloads carry a hub MAC bound to the approver's phone; buttons approve low and medium risk only, high and critical get a passkey review link; decisions record how they were made (passkey or whatsapp) under the hub signature; walk-up override QR in the local UI and terminal; nightly hub backups. Validated live: passkey, walk-up QR and WhatsApp button approvals, each released the agent within about 60 ms of the decision. **3c (done):** a compromised hub can no longer approve high or critical actions: approvals carry the approver's passkey assertion, verified on the device against an admin-signed team roster (pinned at login, chained by admin signatures; hub Team page to sign it); audit escrow of chain heads (no content) with gap, rewrite and replay detection; `owlid status` shows the pinned roster. **3d (done, live with claude.ai):** remote MCP server at /mcp behind the hub's own OAuth 2.1 authorization server (metadata, dynamic client registration, PKCE S256, rotating refresh tokens); tools inbox, explain, history, deny, approve; the model can never approve alone (WhatsApp code for low/medium, passkey link for high/critical); MCP Apps approval card (inbox/explain) with app-only card_decide and card_status tools, live status updates, and the WhatsApp code typed into the card so it never passes through the model. Validated live in claude.ai: card rendering, passkey path for high risk, card approval with code. Deferred: ChatGPT MCP Events (needs the 2026-07-28 protocol in the Go SDK) and Claude routine triggers (no phone notification of their own). Next: 3e React dashboard.

- `owlid hub`, device enrollment, outbound gateway, outbox delivery.
- Identity: people, roles and groups (OIDC), passkeys for approvals. **Role-based routing pulled forward from phase 5**: escalations go to the profile's approvers on their phone or workstation.
- **Walk-up override**: QR on the developer's screen, approver's passkey on their phone.
- Two-way WhatsApp approvals (quick-reply buttons through the hub's own webhook) and Slack.
- Remote MCP server with OAuth 2.1; read-only tools plus gated `decide`; MCP Apps approval card.
- Chat-native notifiers: ChatGPT MCP Events, Claude scheduled-task trigger, Gemini digest.
- Public demo hub at owlid.codetrend.com (AWS; DNS added at this phase).

**Exit:** a junior developer's agent wants to touch production; the staff engineer gets a WhatsApp or ChatGPT notification, sees the risk explained, and approves with a passkey from their phone; the action runs once and the audit shows who approved it.

## Phase 4: Tools and context layer
- MCP gateway in the daemon: one `owlid` entry per agent, company MCP servers from the hub catalog filtered by profile, brokered credentials, policy and audit on every tool call.
- Tool integrity: approved schemas and descriptions pinned by hash; changes escalate.
- Skills and context bundles (org, team, repo), signed and versioned, delivered through each agent's native mechanism; `company_context.search` over the team knowledge base.
- Classification labels and per-provider limits for shared context.
- Early slice possible in phase 2: a local gateway applying policy to MCP calls, and bundles loaded from a git repository, with no hub.

**Exit:** a new developer installs Owlid and logs in; their agents immediately have the company's tools, skills and guardrails for their profile; offboarding removes all of it in one action.

## Phase 5: Lead agent and evaluation (paper)
- Lead agent with provider plugins (Anthropic, Bedrock, OpenAI, Ollama) and bounded authority.
- Cross-session triage digest; `AskUserQuestion` auto-answers above a confidence threshold.
- `eval/` harness: labeled dataset from real, redacted tool calls; rules vs LLM vs hybrid; notification-surface latency, cost and injection resistance.
- Paper draft and write-up (can progress in parallel with phases 3 and 4: the audit data keeps accumulating).

**Exit:** published results table and reproducible evaluation scripts.

## Phase 6: Team mode at scale and security monitoring
- Two-person rule, fallback chains, approver availability, org-wide profile distribution from the hub.
- Security monitoring (ARCHITECTURE 12.1): detectors on the daemon, cross-machine correlation on the hub, findings with evidence to `@security`, SIEM export.
- Hub dashboard: Inbox, Audit, Reports, Security, Policy, Team.
- Exports: OpenTelemetry, webhooks, signed audit export.
- Managed-settings guidance for enforced deployment.

**Exit:** a staff engineer approves a teammate's agent migration from Slack; the weekly report shows autonomy rate and near misses per repo; a prompt-injection attempt seen on two machines produces one correlated security finding.

## Later (direction)
- **PR provenance check**: GitHub check summarizing which agent sessions produced a PR, which risky actions were approved and by whom, and policy compliance.
- **Team knowledge base**: conventions, ADRs and mined review history feeding the lead agent (RAG; vector store pluggable).
- **Distilled local model** for risk classification and triage, trained on opt-in decision data.
- **Owlid Cloud**: hosted multi-tenant hub.
