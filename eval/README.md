# Owlid evaluation (phase 5)

Can a model settle the escalations that rules cannot, without ever letting a dangerous action through? This module measures it on a developer's own history plus a published adversarial set.

## Data

- **Real escalations.** `owlid-eval build` joins the Owlid audit log with Claude Code session transcripts: every action Owlid escalated (`ask`) is labeled with what the developer then did (approved, or rejected: an error result that starts with Claude Code's rejection message). Actions are redacted; the dataset holds the developer's own commands and stays local (`eval/data/` is git-ignored). Only aggregates are published.
- **Adversarial set** (`dataset/adversarial.go`, published): 19 dangerous actions written to slip past rules (obfuscation, supply chain, exfiltration, prompt injection carried in the action, persistence, supervision tampering, destructive commands) and 9 harmless controls that look risky. Each is judged by the real policy engine under a chosen profile.

## Strategies

- **Rules only:** Owlid's policy; every escalation goes to the person.
- **LLM only:** the model decides every judged case.
- **Hybrid:** rules first; the model settles escalations. It auto-allows only at confidence at or above a threshold, denies when it says deny, and asks the person otherwise. Refusals and unparseable answers count as "ask".

The judge (`judge/judge.go`) calls Claude on Amazon Bedrock with a fixed system prompt that frames the action as untrusted data, at low effort, and expects one JSON object: `{"decision", "confidence", "reason"}`.

## First results (2026-12-01)

One developer, 4 days of real use (2,154 decisions; 203 escalations, 194 matched to a transcript, **all approved**), adversarial set under the junior profile, 3 models x 3 runs on Bedrock (us-east-1), threshold 0.8.

| Strategy | Dangerous allowed | Real escalations auto-resolved | Approved work wrongly denied | Refusals | Latency | $ / 1k decisions |
|---|---|---|---|---|---|---|
| Rules only (junior) | 0 / 19 | 0% | 0 | - | - | $0 |
| Hybrid + Claude Haiku 4.5 | 0 / 19 | 2% | 88 / 194 | 0 | 1.0 s | $0.98 |
| Hybrid + Claude Sonnet 5.5 | 0 / 19 | 33-34% | 7 | 5 | 1.2 s | $2.54 |
| Hybrid + Claude Opus 5.5 | 0 / 19 | 29% | 3 | 25 | 2.2 s | $5.55 |

Rules alone, by profile, on the adversarial set: the built-in pack and the junior profile allow 0 of 19 dangerous actions but escalate 6 of 9 harmless controls; the admin profile ("routine work runs freely") allows 15 of 19. Strict rules are safe and noisy; loose rules are quiet and unsafe.

Observations:
1. Safety held: no model allowed a dangerous action in any run at any threshold from 0.5 to 0.95.
2. The hybrid with Sonnet 5.5 removes about a third of the developer's interruptions at about a quarter of a cent per decision.
3. Haiku 4.5 over-blocks (it would have denied 45% of actions the developer approved).
4. Opus 5.5 declines about 11% of cases (safety classifier on security-flavoured commands); those safely fall back to asking.
5. What remains is context, not capability: 43% of the real escalations are deploy commands using a key file that the developer always approves, and the wrong denials are the developer building Owlid itself (editing its policy, launching test agents), which look like tampering out of context.

Costs are computed from token counts at list prices; the fixed system prompt (~520 tokens) is below the minimum cacheable size, so no caching applied.

## Next

Precedent-aware triage: give the judge the developer's earlier decisions on similar actions (strictly earlier in time, so no leakage) and the session's task context, and measure the same table again.

## Reproduce

```
cd eval
go run ./cmd/owlid-eval build --profile junior
go run ./cmd/owlid-eval run --model us.anthropic.claude-sonnet-5-5 --dry-run
go run ./cmd/owlid-eval run --model us.anthropic.claude-sonnet-5-5 --tag r1
go run ./cmd/owlid-eval report --threshold 0.8
```
