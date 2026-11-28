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

## Phase 2: Any agent, at the desk
- Adapters: Codex CLI, Gemini CLI, Cursor; `owlid run` and shims.
- Presence detection and per-state policy.
- Attention router (waiting sessions, repeated failures, cross-session file conflicts).
- Local UI (embedded React): sessions, pending, audit, policy tester.
- PowerShell analyzer.

**Exit:** the same policy governs Claude Code and Codex sessions; at the desk Owlid stays quiet except for meaningful signals.

## Phase 3: Hub and AI assistants (single user)
- `owlid hub` (single-user mode), device enrollment, outbound gateway, outbox delivery.
- Remote MCP server with OAuth 2.1; read-only tools plus gated `decide` with one-time codes.
- MCP Apps approval card.
- Passkey approval page.
- Chat-native notifiers: ChatGPT MCP Events, Claude scheduled-task trigger, Gemini digest; Slack.
- Public demo hub at owlid.codetrend.com (AWS; DNS added at this phase).

**Exit:** a Codex agent on one machine wants to force-push; a ChatGPT notification on the phone explains the risk; approval via the card or passkey; the push proceeds after "continue".

## Phase 4: Lead agent and evaluation (paper)
- Lead agent with provider plugins (Anthropic, Bedrock, OpenAI, Ollama) and bounded authority.
- Cross-session triage digest; `AskUserQuestion` auto-answers above a confidence threshold.
- `eval/` harness: labeled dataset from real, redacted tool calls; rules vs LLM vs hybrid; notification-surface latency, cost and injection resistance.
- Paper draft and write-up.

**Exit:** published results table and reproducible evaluation scripts.

## Phase 5: Team mode
- Identities (OIDC), groups, repo-defined escalation routing, two-person rule, fallback chains.
- Hub dashboard: Inbox, Audit, Reports, Policy, Team.
- Exports: OpenTelemetry, webhooks, signed audit export.
- Managed-settings guidance for enforced deployment.

**Exit:** a staff engineer approves a teammate's agent migration from Slack; the weekly report shows autonomy rate and near misses per repo.

## Later (direction)
- **PR provenance check**: GitHub check summarizing which agent sessions produced a PR, which risky actions were approved and by whom, and policy compliance.
- **Team knowledge base**: conventions, ADRs and mined review history feeding the lead agent (RAG; vector store pluggable).
- **Distilled local model** for risk classification and triage, trained on opt-in decision data.
- **Owlid Cloud**: hosted multi-tenant hub.
