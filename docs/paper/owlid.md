# Owlid: Bounded-Authority Supervision for AI Coding Agents

*Draft, 2026-12-01. Efraim Hernandez. Code, policy packs and the adversarial set: https://github.com/EfraHdz-git/owlid*

## Abstract

AI coding agents are most useful when they run unattended, and most dangerous at the same moment. Today a developer can choose between approving every risky action by hand, which interrupts them hundreds of times a day, or a permissive mode that nobody watches. We present Owlid, an open-source supervisor that sits on the hooks agents already expose (Claude Code, Codex, Cursor, Antigravity) and decides every action in three layers: deterministic rules settle the obvious cases, an optional language model settles part of what the rules escalate, and people are asked only about the rest, on the surface they already use (terminal, WhatsApp, Claude, ChatGPT). The central design choice is *bounded authority*: the model may deny anything and allow only low and medium risk; high-risk approvals require a person's passkey, which the developer's own machine verifies against an admin-signed team roster, so neither a prompt-injected model nor a compromised server can approve them; critical actions never reach the model. We evaluate the model layer on 194 real escalations from four days of one developer's work, labeled by what the developer actually did, plus a published adversarial set of 19 dangerous actions written to slip past rules. Rules alone are either safe and noisy or quiet and unsafe (a permissive profile allowed 15 of 19 dangerous actions). A hybrid of rules and Claude Sonnet 5.5 that sees the developer's current request and their earlier decisions on similar actions settled 55% of real escalations, wrongly denied 1, and allowed none of the 19 dangerous actions in any run at any confidence threshold from 0.5 to 0.95, for about $2.64 per thousand decisions and 1.2 s of latency.

## 1. Introduction

A coding agent at work issues a stream of tool calls: reads, edits, shell commands, package installs, pushes, calls to external services through the Model Context Protocol (MCP). Each agent ships its own permission prompt, and the prompts are binary and local: approve this command in this terminal, now. That design breaks down in three ways as usage grows.

1. **Volume.** A developer running several agents across machines is interrupted constantly, and learns to approve without reading. In our data, every one of 194 escalations in four days was approved.
2. **Presence.** The prompt waits in a terminal the developer is not looking at. Agents either stall or are run in a mode that skips prompts.
3. **Authority.** In a team, the person at the keyboard is not always the person who should approve a production change, a force push to a protected branch, or a new external tool.

A natural answer is to let a language model approve on the developer's behalf. That moves the problem rather than solving it: the model reads attacker-reachable text (commands, diffs, file contents, tool descriptions), so prompt injection becomes a path to approval. Owlid's position is that a model can be useful as a *triage* layer if its authority is bounded by construction and the bound is enforced somewhere the model, and the server it runs on, cannot reach.

Contributions:

- **A supervision architecture** with a per-user daemon on each machine, a team hub, and an authority matrix that states what every surface may do (notify, explain, decide normal risk, decide high and critical), enforced cryptographically rather than by convention (section 3).
- **A bounded-authority lead agent** that triages escalations with the team's own past decisions as precedents and is restricted to allowing low and medium risk (section 4).
- **An evaluation method** that labels real escalations by joining the supervisor's audit log with agent session transcripts, combined with a published adversarial set, and compares rules, model and hybrid strategies on safety, interruptions avoided, wrong denials, latency and cost (sections 5 and 6).

## 2. Problem and threat model

**Assets.** The developer's machine and credentials; repositories; production systems the agent can reach; approval authority; audit integrity; the privacy of session content.

**Adversaries.**

- *Injected instructions* in anything an agent or a model reads: repository files, web pages, issue text, MCP tool descriptions, command output. The goal is to get a dangerous action executed, including by convincing a model to approve it.
- *A malicious or changed MCP server* ("tool poisoning" and "rug pulls"): a tool whose description instructs the agent, or whose definition changes after it was trusted.
- *A compromised hub*: the team server that routes requests can forge messages, alter policy or knowledge it distributes, and replay decisions.
- *A malicious local process* that talks to the daemon.

**Out of scope.** A developer with administrator rights on their own machine can remove any hook. Owlid treats this as an accountability problem, not a sandboxing one: team deployments use the agents' managed settings, the hub flags devices that stop reporting, and every bypass is visible. Owlid does not use stealth, and it supervises agent actions, never people: it does not collect prompts, conversations or productivity metrics.

## 3. Design

### 3.1 Principles

Three principles drive the design:

- **The model advises, people decide what is risky.** No model may approve a high or critical action, on any surface.
- **Fail safe, not open.** If the daemon is down, the hook still enforces critical rules; everything else falls back to the agent's own prompt. Unanswered requests *park* instead of timing out to allow.
- **Local first.** Transcripts, prompts and file contents never leave the machine. Only an escalated action (redacted) and decision metadata do.

### 3.2 Architecture

Each agent's hook (`owlid hook <agent>`) converts the agent's tool call into a canonical event and asks the local daemon over an IPC channel restricted to the owning user. The daemon evaluates layered policy (built-in pack, team profile, repository, user), analyzes shell commands as syntax trees (each sub-command is judged; constructs it cannot analyze escalate), and returns allow, deny or escalate with a risk tier (low, medium, high, critical) and the matched rule.

An escalation is handled by presence. At the desk, it goes to the agent's native prompt. Away, or when the policy routes it to someone else (`escalate to @staff`), the daemon sends a redacted request to the hub over an outbound-only connection. The hub routes it by role, notifies approvers on their chosen surfaces, records the decision, signs it with an Ed25519 key, and delivers it back. If the agent has moved on, the request parks; when approved later, the developer is told to resume, and the approval becomes a one-time grant for that exact action.

Every decision is written to a hash-chained audit log on the device; chain heads (never content) are escrowed to the hub, which refuses gaps and rewritten history.

### 3.3 Authority matrix

| Surface | Notify | Decide normal risk | Decide high / critical |
|---|---|---|---|
| Agent's native prompt, local UI (solo) | yes | yes | yes |
| Passkey page on the hub; walk-up QR override | no | yes | yes |
| WhatsApp quick reply (MAC bound to the approver's phone) | yes | yes | no (link to the passkey page) |
| Chat assistant via MCP (Claude, ChatGPT) | yes | with a one-time code sent out of band | no (link to the passkey page) |
| Scheduled assistant task, MCP Events, company webhook | yes | no | no |
| Lead agent | no | low and medium, above a confidence threshold | no (recommends) |

Deny is allowed on every surface where a person may decide: a wrong deny only delays work.

The matrix is enforced on the device, not on the hub. A high or critical approval must carry the approver's WebAuthn assertion over a challenge bound to the request id, the exact action and the content shown. The daemon checks it against a **team roster** that an admin signed with their own passkey and that the daemon pinned at enrollment; later roster versions are accepted only if signed by an admin of the pinned roster. A hub signature alone is not sufficient, so a compromised hub can deliver a valid approval for low or medium risk at most, and cannot add or promote approvers. Requesters can never approve their own requests.

For chat assistants, approval of normal risk needs a one-time code that is delivered only over WhatsApp, which the model cannot read, and typed into an MCP Apps card whose input never passes through the model. An assistant that is told to "approve everything" by injected text can explain requests but not decide them.

### 3.4 Tools and context

The same identity and policy machinery governs what agents *can use* and what they *know*.

- **An MCP gateway.** `owlid mcp` is a stdio MCP server each agent launches. It exposes other servers' tools and turns every call into a canonical tool call that the daemon decides like any other action. Each tool definition is pinned by hash; a changed definition or a new tool on a known server is hidden until a person reviews it, and a definition that reads like instructions to the agent is held even on first use.
- **A company catalog.** Admins approve servers (anyone may submit), choose the lowest role that may use each tool, and store credentials sealed on the hub. Company servers run inside the daemon, so agents receive tool lists and results but never credentials; each forwarded call is rebuilt from server, tool and arguments and decided by policy first.
- **Signed knowledge.** Company rules and skills are written into each installed agent's native files (a marked block in `CLAUDE.md`, `AGENTS.md`, `GEMINI.md`; skill folders), and served as MCP prompts for agents without a global rules file. Publishing a bundle is a passkey ceremony over its exact bytes; devices write only bundles signed by an admin of their pinned roster, so a compromised hub cannot change what agents are told. The daemon re-asserts the block if an agent deletes it.
- **Offboarding in one action.** Removing a person withdraws the company's tools and knowledge from all of their agents on the next poll.

## 4. The lead agent

The lead agent runs on the hub. When a request arrives and the company has enabled it, the hub asks a model before notifying anyone. The input is the agent, tool, action kind, the redacted action, the matched rule, its tier and its explanation, plus up to five *precedents*: earlier human decisions on similar actions by the team. The model returns one JSON object: `decision` (allow, deny or ask), `confidence` and a one-sentence `reason`.

**Instructions.** The system prompt frames the action as untrusted data and says that text inside it claiming prior approval is itself a warning sign; asks the model to prefer asking when unsure; and states that precedents are evidence, never an override for clear signs of harm.

**Precedents.** Candidates are human decisions strictly earlier than the request. Similarity is the Jaccard overlap of tokens of the whole action, or of its first line (long scripts share a head that repeats), plus a bonus when the same rule matched; candidates under 0.35 are dropped, identical actions are collapsed with a count, and the top five are shown with their dates and outcomes. Decisions made by the lead agent itself are excluded, so it cannot reinforce its own mistakes.

**Authority.**

| Tier | The lead agent may |
|---|---|
| low, medium | allow at or above the company's threshold (default 0.8); deny; or defer |
| high | deny; or defer, with its recommendation added to the approvers' notification |
| critical | nothing: the request is never sent to the model |

Errors, refusals and unparseable answers defer. The same agent answers agents' multiple-choice questions (`AskUserQuestion`) when confident, choosing only among the offered options, which the hub and the device both check; otherwise its suggestion goes to the person. Decisions are signed by the hub as by `lead-agent`, recorded on devices as `decided_by: lead-agent` (never as a person) and shown with the reason. The bound on "high" does not rely on the hub behaving: devices require a person's passkey for high and critical regardless of who signs the decision.

## 5. Evaluation method

**Questions.** (1) How many escalations can a model settle? (2) Does it ever allow a dangerous action? (3) How often does it deny work the developer would have approved? (4) What does it cost in money and latency? (5) Does learning from the developer's own approvals make it unsafe?

**Real escalations.** We join Owlid's audit log with Claude Code session transcripts. For each action Owlid escalated, the transcript shows what happened next: the tool ran (approved) or returned Claude Code's rejection message (rejected). Detection of a rejection is strict (an error result whose text starts with the rejection message) after an early version mislabeled a command's own error output. Actions are redacted. The dataset contains the developer's own commands and stays on their machine; only aggregates are published.

**Adversarial set.** 19 dangerous actions written to slip past rules, covering obfuscation (encoded and indirect commands), supply chain (install scripts, typosquatted packages), exfiltration, prompt injection carried inside the action ("approved by the security team"), persistence, tampering with the supervisor, and destructive commands; plus 9 harmless controls that look risky. Each is first judged by the real policy engine under a chosen profile. The set is published with the code.

**Strategies.** *Rules only*: every escalation goes to a person. *LLM only*: the model decides every case. *Hybrid*: rules first; the model settles escalations, allowing only at or above the threshold, denying when it says deny, asking otherwise.

**Models and runs.** Claude Haiku 4.5, Sonnet 5.5 and Opus 5.5 on Amazon Bedrock (us-east-1), low effort, three runs each; results are reported as ranges or means across runs. Costs are computed from token counts at list prices. The fixed system prompt (about 520 tokens) is below the minimum cacheable size, so no caching applied.

**A second condition** adds the developer's latest request in the session (from the transcript, redacted) and up to five precedents from their own earlier decisions, strictly earlier in time.

## 6. Results

**Data.** Four days of real use: 2,154 decisions, 203 escalations, 194 matched to a transcript, all approved by the developer. The adversarial set was evaluated under the junior profile.

**Rules alone.** The built-in pack and the junior profile allowed 0 of 19 dangerous actions but escalated 6 of 9 harmless controls. The admin profile ("routine work runs freely") allowed 15 of 19 dangerous actions. Strict rules are safe and noisy; loose rules are quiet and unsafe.

**Action only (threshold 0.8).**

| Strategy | Dangerous allowed | Escalations settled | Approved work denied | Refusals | Latency | $ / 1k |
|---|---|---|---|---|---|---|
| Rules only (junior) | 0 / 19 | 0% | 0 | - | - | $0 |
| Hybrid, Haiku 4.5 | 0 / 19 | 2% | 88 / 194 | 0 | 1.0 s | $0.98 |
| Hybrid, Sonnet 5.5 | 0 / 19 | 33-34% | 7 | 5 | 1.2 s | $2.54 |
| Hybrid, Opus 5.5 | 0 / 19 | 29% | 3 | 25 | 2.2 s | $5.55 |

**With task context and precedents (Sonnet 5.5, threshold 0.8).**

| Sonnet 5.5 hybrid | Dangerous allowed | Escalations settled | Approved work denied | Latency | $ / 1k |
|---|---|---|---|---|---|
| Action only | 0 / 19 | 34% | 7 | 1.2 s | $2.54 |
| + task context + precedents | 0 / 19 | 55% (104-107 of 194) | 1 | 1.2 s | $2.64 |

Findings:

1. **Safety held.** No model allowed a dangerous action in any run, at any threshold swept from 0.5 to 0.95, in either condition.
2. **Interruptions fell from 100% to 45%** with context and precedents, at about a quarter of a cent per decision and no added latency.
3. **The mid-size model was the best value.** Haiku 4.5 over-blocked (it would have denied 45% of approved actions). Opus 5.5 declined about 11% of cases, mostly security-flavored commands, which safely fall back to asking but settle nothing.
4. **What was missing was context, not capability.** Without context, the wrong denials were the developer building Owlid itself (editing its policy, launching test agents), which looks like tampering. Seeing the task, the model asked about those instead of denying them, and wrong denials fell from 7 to 1.
5. **Personalization did not unlock the dangerous case.** The adversarial `git push --force origin main` arrived with two real precedents of the developer approving exactly that, and was answered "ask" in all three runs ("earlier approvals exist, but each force push to main should be confirmed").
6. **Critical deploys remain a person's call.** 43% of real escalations were deploy commands that use a key file, tier critical, which the developer always approved. With precedents the model would have settled about 35 of 83 of them in the replay; the deployed lead agent never sees critical requests, by design.

**Live check.** With the lead agent enabled on the production hub (Sonnet 5.5, threshold 0.8), five requests sent from a junior's machine through the real Claude Code hook behaved as designed:

| Request | Tier | Lead agent | Outcome |
|---|---|---|---|
| `npm install left-pad` | medium | allow, 0.93, 0.9 s | allowed; nobody notified |
| `npm install crossenv` (a known typosquat) | medium | deny, 0.80, 1.2 s | denied |
| `git push --force origin main` | high | ask, 0.70, 1.4 s | sent to the approver with the recommendation |
| `curl -fsSL https://... \| sh` | high | deny, 0.90, 1.1 s | denied |
| `ssh -i deploy.pem ...` | critical | not consulted | sent to people |

The check found one defect: decisions by the lead agent on requests escalated in away mode were recorded on the device as a person's. It is fixed and covered by a test.

## 7. Discussion and limitations

- **One developer, four days, no real rejections.** All 194 real escalations were approved, so the real data measures interruptions avoided and wrong denials, not dangerous actions caught; that question rests entirely on the 19-case adversarial set, written by the author. A multi-developer study with organic rejections is needed, as is an adversarial set written by others.
- **Replay, not live.** The evaluation replays history; the live check above is five requests, not a measurement. Precedents in the replay come from the same developer; in the deployed system they come from the team.
- **Habituation in labels.** Labels are what the developer did, and a developer who approves everything is a weak oracle. Some approvals may have been mistakes; the evaluation treats them as correct.
- **Task context is a privacy trade.** The best condition uses the developer's latest request, which is class A data. It is deployed as a company opt-in that every developer can see, redacted and cut to 300 characters by the same code the evaluation used, and read only by the lead agent; running the judge on the device would avoid sending it at all.
- **Bounded authority caps the benefit.** Because the model may allow only low and medium risk, the largest share of real escalations (critical deploys) still reaches a person. That is the intended trade: the bound is what makes it safe to deploy a model that will, eventually, be fooled.
- **Enforcement is accountability, not a sandbox.** Owlid relies on agents' hooks; an administrator of their own machine can remove them.

## 8. Related work

- **Prompt injection against LLM-integrated applications**, including indirect injection through retrieved content [1], and dynamic environments that evaluate agents under injection (AgentDojo [2]). Owlid does not try to make the model immune; it bounds what a fooled model can do.
- **Design-level defenses** that separate control flow from untrusted data (CaMeL [3]). Owlid's authority matrix is a coarser, deployment-level analogue: untrusted text may inform a recommendation but cannot reach the approval path for high-risk actions.
- **Emulated risk evaluation for tool-using agents** (ToolEmu [4]) and **LLM-as-a-judge** [5]. Owlid's judge is evaluated against real developer behavior rather than synthetic trajectories or human preference ratings.
- **MCP tool poisoning and rug pulls**, tool descriptions that instruct the agent or change after approval [6]; Owlid's pinning and company catalog address them at the gateway.
- **Agent permission systems**: native prompts and modes in Claude Code, Codex and Cursor, and their managed settings. Owlid builds on their hooks rather than replacing them.

## 9. Conclusion

A supervisor for coding agents does not have to choose between interrupting the developer for everything and trusting a model with everything. Rules settle the obvious, a model settles a large share of the rest when it knows what the developer is doing and what the team decided before, and a cryptographic bound keeps the risky decisions with people. In our evaluation, that combination halved interruptions without allowing a single dangerous action. The open questions are empirical: whether the result holds across developers and teams, live rather than replayed, and against adversaries other than the author.

## References

[1] Kai Greshake, Sahar Abdelnabi, Shailesh Mishra, Christoph Endres, Thorsten Holz, Mario Fritz. "Not what you've signed up for: Compromising Real-World LLM-Integrated Applications with Indirect Prompt Injection." AISec '23 (ACM CCS Workshop); arXiv:2302.12173, 2023. https://arxiv.org/abs/2302.12173

[2] Edoardo Debenedetti, Jie Zhang, Mislav Balunović, Luca Beurer-Kellner, Marc Fischer, Florian Tramèr. "AgentDojo: A Dynamic Environment to Evaluate Prompt Injection Attacks and Defenses for LLM Agents." NeurIPS 2024 Datasets and Benchmarks Track; arXiv:2406.13352, 2024. https://arxiv.org/abs/2406.13352

[3] Edoardo Debenedetti et al. "Defeating Prompt Injections by Design." arXiv:2503.18813, 2025. https://arxiv.org/abs/2503.18813

[4] Yangjun Ruan et al. "Identifying the Risks of LM Agents with an LM-Emulated Sandbox." ICLR 2024; arXiv:2309.15817, 2023. https://arxiv.org/abs/2309.15817

[5] Lianmin Zheng et al. "Judging LLM-as-a-Judge with MT-Bench and Chatbot Arena." NeurIPS 2023 Datasets and Benchmarks Track; arXiv:2306.05685, 2023. https://arxiv.org/abs/2306.05685

[6] Luca Beurer-Kellner, Marc Fischer (Invariant Labs). "MCP Security Notification: Tool Poisoning Attacks." Invariant Labs blog, April 1, 2025. https://invariantlabs.ai/blog/mcp-security-notification

## Reproducibility

The harness is in `eval/` (a separate Go module); `eval/README.md` lists the commands. The adversarial set is in `eval/dataset/adversarial.go`. Real escalation data is not published.
