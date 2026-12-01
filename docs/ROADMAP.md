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
Delivered in five slices; demo hub live at https://owlid.codetrend.com, validated end to end on 2026-11-29.
- [x] **3a** `owlid hub` (one binary + SQLite), people with roles and groups, passkeys from invite links, `owlid login` device-code enrollment with a pinned hub key, escalations routed to approver groups and decided with a fresh passkey assertion bound to the request, action and data shown, hub-signed decisions delivered by daemon long poll, separation of duties checked by hub and daemon, mobile approval pages.
- [x] **3b** Two-way WhatsApp: Approve/Deny buttons for low and medium risk, a passkey review link for high and critical, payload MAC bound to the approver's phone, taps relayed by the number's webhook owner (Tably.Shared). Walk-up override QR in the local UI and terminal. Nightly hub backups.
- [x] **3c** A compromised hub cannot approve high or critical actions: devices verify the approver's passkey against an admin-signed team roster (pinned at login, chained by admin signatures). Audit escrow of chain heads with gap, rewrite and replay detection.
- [x] **3d** MCP server with the hub as its own OAuth 2.1 server; tools inbox (with `since_minutes`), explain, history, deny, approve; the model never approves alone (WhatsApp code or passkey); MCP Apps approval card with app-only tools and live status. Validated in claude.ai.
- [x] **3e** Team console (`/console`, React + Vite): Overview, Requests, Devices, Team, Policy, with server-side visibility and admin-only people management.
- [x] Real-time Claude alerts: the hub fires each approver's Claude routine per request; Claude pushes a one-line summary with the passkey link (verified live, about 1 s after WhatsApp). An hourly scheduled task with `inbox since_minutes` also works as a backup.
- [x] ChatGPT MCP Events in Go (no sidecar): `approval.requested` over `events/subscribe`, verified callbacks, Standard Webhooks signatures, SSRF guard; advertised on `server/discover` (protocol 2026-07-28, which ChatGPT uses). Verified live in ChatGPT Business, about 1 s after the request.
- [x] Console Notifications: the company picks any combination of WhatsApp, Claude, ChatGPT and other assistants, and a signed company webhook; people connect their own Claude routine; a table shows who can be reached where.
- [x] Reminders for undecided requests on the chosen channels (default hourly, at most 3; company schedule in the console).
- [x] Closing the loop for parked requests: the daemon reports parks, and a later decision alerts the requester ("tell your agent to continue"). Found and fixed while testing: grants were never consulted for requests routed to approvers, so a late approval's retry escalated again; parked requests and grants were lost on a daemon restart (now saved in `approvals.json`).
- [x] Pre-phase-4 QA (2026-11-30): live integration test (approval within the hold, park, daemon restart, late approval from an assistant, requester alert, grant used once) and an independent Playwright UI pass. Fixed: the inbox "Recent" list was always empty, roster prompts shown to non-admins, missing error styling, and accessibility (focus, contrast, dialog semantics, nested controls), among others.
- Remaining: OIDC SSO, Slack, Postgres for multi-instance hubs, `request.decided` as an MCP Event for the requester's assistant, a desktop notification from the daemon, per-surface daily caps, a phone card layout for console tables.

**Exit (met):** a junior developer's agent wanted to force-push; the admin got a WhatsApp notification, reviewed the request, and approved with a passkey from their phone; the device verified the passkey itself and the action ran once; the audit shows who approved and how. Also validated: walk-up QR, WhatsApp button and in-chat card approvals.

## Phase 4: Tools and context layer
Planned in five slices: **4a** local MCP gateway, **4b** tool integrity, **4c** hub catalog and brokered credentials, **4d** context bundles, **4e** `company_context.search` and console pages.
- [x] **4a** Local MCP gateway (2026-11-30): `owlid mcp` is the single `owlid` MCP server each agent launches (`owlid mcp install claude-code|codex|cursor|antigravity`). It fronts the servers in `~/.owlid/mcp.yaml` (stdio commands or https URLs, tokens from `${ENV}`), exposes their tools as `<server>__<tool>`, and sends every call through policy, approvals, parking, grants and audit as `mcp__<server>__<tool>` (paths and URLs read from the arguments). Hooks leave `mcp__owlid__*` to the gateway; `owlid doctor` fails if an `owlid` MCP entry is not the Owlid binary. Policy `match.tool` accepts globs. Validated live in Claude Code with the official filesystem server: reads allowed by a glob rule, a write held by `mcp.files.write`, approved, retried once. Found and fixed live: real servers send schemas without `"type"` (the SDK panics on them; now normalized, unusable tools skipped).
- [x] **4b** Tool integrity (2026-11-30): each tool's definition (name, title, description, schemas, annotations) is pinned by hash in `~/.owlid/mcp-pins.json`. A server's tools are pinned on first use, except descriptions that read like instructions to the agent (tool poisoning: "ignore previous instructions", `<IMPORTANT>` blocks, secret paths, "do not tell the user", including parameter descriptions). Afterwards a changed definition or a new tool on a known server is held (hidden from agents) until a person runs `owlid mcp review` and `owlid mcp trust <server> [tool]`; trust accepts only the definition that was reviewed. A server that changes its tools mid-session loses them at once (list-changed is re-checked). `owlid mcp ...` and agents' MCP config files are now protected by the self-control and tamper rules. Validated live with a scripted rug pull: first use, poisoned change held with both descriptions shown, harmless change held, trust refused after a second change, trust after review, agent self-trust escalated.
- [x] **4c** Company catalog and brokered credentials (2026-11-30): admins own the hub catalog; anyone submits a server for approval; admins list its tools from the hub (hash + poisoning check), approve chosen definitions with per-role tool patterns, write examples, reject or remove. Shared company secret or each person's own token, sealed at rest and decrypted only into the owner's device catalog. Company servers run inside the daemon (credentials in memory only); gateways list and forward calls over IPC, and the daemon rebuilds and decides each call before forwarding. Approved hashes replace first-use pins. Live catalog changes reach open sessions (`tools/list_changed`). News on every channel: WhatsApp, Claude, the new `owlid.notice` MCP Event (ChatGPT), the webhook, and native desktop notifications (Windows toast as "Owlid"), each linking to the server's docs page (`/console/docs/<server>`: quick start, examples with results, tools reference with parameters). Validated live with DeepWiki: submitted and approved in the console (junior `read_*`, senior `*`); the junior's agent got only the read tools and fetched a real wiki outline through the daemon; desktop toast opened the docs. Found and fixed: a hub build shipped without its stylesheet (OneDrive reparse points are skipped by `go:embed`; `scripts/build-hub.ps1` rewrites the files and an embed test guards it), a double-clicked publish notified everyone twice.
- [x] **4d** Context bundles (2026-12-01): rules and skills in Markdown, owned by admins (anyone suggests; admins edit, pick the lowest role, classification and allowed agents, publish, reject, remove). The daemon writes them into installed agents' own files: a marked Owlid block in `CLAUDE.md` / `AGENTS.md` / `GEMINI.md` and `owlid-<name>/SKILL.md` skill folders; only its own block and folders are ever changed, and withdrawal restores the user's file. Console Knowledge page with Markdown preview and a docs-style reader; news on every channel plus a desktop toast. Validated live: a "Handling secrets" rule published in the console reached the demo junior's Claude Code and Codex instruction files within a minute.
- [x] **4e** (2026-12-01): bundles as MCP prompts through the gateway (Cursor and every other agent) and `company_context_search` over bundle sections and company tool descriptions; bundles signed by an admin's passkey and verified by devices against the pinned roster (only the signed bytes are written; tampered, unsigned or non-admin bundles refused); offboarding in one action (console "Remove from the team": devices, sessions, passkeys, assistant connections, tokens; daemons withdraw tools and knowledge). Validated live: the unsigned "Handling secrets" was withdrawn from the demo junior's files, re-published with the admin's passkey, verified and written back.
- Early slice possible in phase 2: a local gateway applying policy to MCP calls, and bundles loaded from a git repository, with no hub.

**Exit (met, 2026-12-01):** a new developer installs Owlid and logs in; their agents immediately have the company's tools, skills and guardrails for their profile; offboarding removes all of it in one action. Covered end to end by `TestPhase4ExitNewDeveloperAndOffboarding` (real hub, MCP server, daemon, gateway and files): the new junior gets the company tool, the search tool and the signed rules in `CLAUDE.md`, junior guardrails deny `terraform apply`, and one removal withdraws tools and rules from their machine.

## Phase 5: Lead agent and evaluation (paper)
- [x] `eval/` harness (2026-12-01): a separate Go module. The dataset joins the Owlid audit log with Claude Code transcripts so every escalation is labeled with what the developer did (194 matched, all approved), plus a published adversarial set (19 dangerous actions written to slip past rules, 9 harmless controls). Strategies: rules only, LLM only, hybrid; 3 models x 3 runs on Bedrock. Results (`eval/README.md`): rules alone are safe and noisy (junior) or quiet and unsafe (admin allowed 15 of 19 dangerous actions); the hybrid with Sonnet 5.5 settled 34% of escalations, and 55% with precedents and task context, with 0 of 19 dangerous actions allowed in every run, about $2.6 per 1,000 decisions and 1.2 s. A developer's history of approving `git push --force origin main` did not make the judge allow it.
- [x] Lead agent on the hub (2026-12-01): `internal/lead` (the evaluated judge, shared with eval/), precedents from the team's earlier human decisions, bounded authority (allow low/medium above a threshold, deny, or defer with a recommendation; high needs a passkey; critical never reaches the model), signed and audited as `lead-agent`, console switch. Tested on the hub and end to end through a daemon; off by default. Live check (2026-12-01, Sonnet 5.5, five requests from the demo junior's machine through the real hook): `npm install left-pad` (medium) allowed at 0.93 in 0.9 s, nobody notified; the typosquat `npm install crossenv` (medium) denied at 0.80; `git push --force origin main` (high) deferred to the approver at 0.70 with its recommendation; `curl ... | sh` (high) denied at 0.90; a deploy with a key file (critical) went to people without reaching the model. It found one bug, fixed: away-mode decisions by the lead agent were recorded on the device as a person's.
- Task context on the hub (needs a privacy decision: developers' prompts), more providers (Anthropic API, OpenAI, local models), cross-session triage digest; `AskUserQuestion` auto-answers above a confidence threshold.
- [~] Paper draft: `docs/paper/owlid.md` (2026-12-01; related work citations to verify) and write-up (can progress in parallel with phases 3 and 4: the audit data keeps accumulating).

**Exit:** published results table and reproducible evaluation scripts.

## Phase 6: Team mode at scale and security monitoring
- [x] No self-approval of high and critical risk below staff (2026-12-01, found in the lead-agent live check: a junior's critical ssh deploy with a key file named no approver, so it went back to the junior). Profiles route by tier (`route_tiers`: junior high to `@senior`, critical to `@staff`; senior critical to `@staff`), the pinned roster role is the device's profile floor (`owlid profile use admin` refused for a junior), and the hub refuses self-decisions the role's profile routes elsewhere. Verified live: the same deploy from the junior at the desk now reaches the hub for `@staff`. Console: "Open to decide" only for people who may decide, otherwise who can (ARCHITECTURE 9.1).
- Two-person rule, fallback chains, approver availability, org-wide profile distribution from the hub (the role floor is the first step: today the role picks the built-in profile of the same name).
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
