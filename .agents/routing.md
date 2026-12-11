# T3 Code Model Routing & Parallel Delegation

> **When to read this file:** Read this file whenever you act as **Coordinator** (planning parallel work, spawning a builder/helper, retrying a failed model, or selecting a cross-provider reviewer in T3 Code). Worker sub-agents do not spawn further agents unless told. Every rule in [`AGENTS.md`](../AGENTS.md) still governs boundaries, approvals, commits, and publishing.

## 1. Model Catalog (Exact T3 IDs)

Use these exact IDs in `target.providerInstanceId`, `target.model`, and `target.options`. Set the effort option **only** to a value in the **Use** column (Artificial Analysis score in brackets). Any other value is forbidden, even if T3 accepts it.

Scores: Artificial Analysis Intelligence Index v5.0.2, checked 2026-12-05; recheck monthly.

| Short name | `providerInstanceId` | `model` | Effort option | Use | `Co-Authored-By:` trailer (for commits) |
|---|---|---|---|---|---|
| **opus** | `claudeAgent` | `claude-opus-5-5` | `effort` | high (52) | `Claude Opus 5.5 <noreply@anthropic.com>` |
| **sonnet** | `claudeAgent` | `claude-sonnet-5-5` | `effort` | high (41) | `Claude Sonnet 5.5 <noreply@anthropic.com>` |
| **haiku** | `claudeAgent` | `claude-haiku-5-5` | `effort` | low (19) · medium (25) · high (30) | `Claude Haiku 5.5 <noreply@anthropic.com>` |
| **sol** | `codex` | `gpt-6.2-sol` | `reasoningEffort` | low (41) · high (55) · xhigh (56) | `GPT-6.2-Sol <noreply@openai.com>` |
| **terra** | `codex` | `gpt-6.1-terra` | `reasoningEffort` | medium (38) · high (43) | `GPT-6.1-Terra <noreply@openai.com>` |
| **neon** | `antigravity` | `gemini-4-neon` | `thought_level` | medium (55) · high (60) · low (44) only as overflow | `Gemini 4 Neon <noreply@google.com>` |
| **hydrogen** | `antigravity` | `gemini-4-hydrogen` | `thought_level` | medium (41) · high (51) · low (27) only for triage | `Gemini 4 Hydrogen <noreply@google.com>` |
| **ag-orch-neon** | `antigravity` | `gemini-pro-orchestrator-neon` | — | No option. Neon plans, Hydrogen executes | `Gemini Pro Orchestrator Neon <noreply@google.com>` |
| **grok** | `grok` | `grok-4.7` | `reasoningEffort` | low (31) | *(Never used for coding or review)* |
| **large4** | `acpRegistry_mistral_vibe` | `mistral-large-4-0` | `thinking` | Leave unset (default: high) (26) | `Mistral Large 4 <noreply@mistral.ai>` |
| **glm** | `acpRegistry_mistral_vibe` | `zai-glm-5-3` | `thinking` | Leave unset (default: max) (32) | `GLM-5.3 <noreply@z.ai>` |
| **glm-flash** | `acpRegistry_mistral_vibe` | `zai-glm-5-3-flash` | `thinking` | Leave unset (default: high) | `GLM-5.3-Flash <noreply@z.ai>` |
| **deepseek** | `acpRegistry_mistral_vibe` | `deepseek-v4-1-flash-1017` | `thinking` | Leave unset (default: max) (32) | `DeepSeek V4.1 Flash <noreply@deepseek.com>` |

- **Always set effort explicitly** on Claude, OpenAI, Google, and Grok models. Defaults are often wrong (`sol` and `terra` default to `low`).
- **Never set `thinking`** on Mistral Vibe models. Omit it from `target.options` so the subscription default applies, even where that is `max`.
- **Notation:** `model@value` means `model` with its effort option set to `value` (e.g., `sol@high` = `gpt-6.2-sol` with `reasoningEffort: "high"`). Mistral Vibe models have no `@value` because they always use their subscription default.

**Do not use:** `gpt-6.2-astra` (too expensive; use `sol@xhigh`), `claude-fable-5-2` (needs credits), `grok-4.7-build-fast` (same model as `grok-4.7` at ~2× the usage), `gemini-4-carbon` and `gemini-pro-orchestrator` (`neon@high` matches Carbon at under half the cost and time), `gpt-6-luna`, `muse-*`, `gemini-pro-orchestrator-argon`.

---

## 2. Model Notes

Only facts that Section 4 does not already show:

- **Weak at:** `haiku`: deep reasoning · `sol`: doesn't always report missing files or tools unasked (the task template in Section 5.5 explicitly asks for them) · `grok`: coding (Terminal-Bench 24%), so **never** coding or review · `glm-flash`: anything time-sensitive (very slow) · `deepseek`: routing and triage (slow at its default).
- **Scores:** Terminal-Bench: `sonnet` 65% at max (highest), `glm` 41%. AutomationBench: `sol` 71% (best tool use), `deepseek` 68.9%. `opus`: top coding-agent score, long tasks. `terra`: lowest hallucination at OpenAI.
- **Context:** `neon` 512K · `deepseek` 1M, up to 384K output.
- **Also good at:** `large4`: security work, documents and images, 160+ languages · `glm`: security · `glm-flash`: images, video, documents, charts.
- **`large4` in T3** always runs inside Vibe, its strongest setting. Its ~25% Terminal-Bench is from other tools and doesn't apply. `TODO`: verify an in-Vibe score.

---

## 3. Tiers and Stand-Ins

Models in the same row can replace each other. Use them to run parallel tasks across subscriptions and to switch when one provider hits usage limits.

| Tier | Models | Use for |
|---|---|---|
| **Premium** | `opus@high` ↔ `neon@high` ↔ `sol@xhigh` | Planning, hard problems, main local review, final check |
| **Workhorse** | `sol@high` ↔ `sonnet@high` ↔ `neon@medium` | Everyday implementation and research |
| **Overflow** | `glm` ↔ `large4` ↔ `neon@low` · `grok@low` last resort only, never for coding or review | Parallel side tasks, second opinions |
| **Light / bulk** | `sol@low` ↔ `haiku@medium` / `haiku@high` ↔ `hydrogen@medium` ↔ `deepseek` ↔ `glm-flash` | Small edits, scanning, extraction |
| **Specialist** | `terra@high` (visual, computer use) · `terra@medium` (writing) | Screenshots, UI, computer use, prose |

`glm` vs. `large4`: near-equal coders (coding-agent score 48.9 vs. 48). `glm` has a security focus; `large4` costs about ¼ as much per coding task and is the default inside Vibe, where T3 runs it. When one is busy or out of limits, use the other.

### Subscriptions

Load is balanced per **subscription**, because each has its own usage limit. Models inside Mistral Vibe share one subscription, whoever made them. Review independence is different: it counts each model by its **maker** (Section 5.9).

| Subscription | `providerInstanceId` | Models |
|---|---|---|
| Claude | `claudeAgent` | `opus`, `sonnet`, `haiku` |
| Codex | `codex` | `sol`, `terra` |
| Antigravity | `antigravity` | `neon`, `hydrogen`, `ag-orch-neon` |
| Mistral Vibe | `acpRegistry_mistral_vibe` | `large4`, `glm`, `glm-flash`, `deepseek` |

`grok` is not counted: it never codes or reviews.

---

## 4. Routing Table

Pick the **first** option. Use the **alternates** (in order) for extra parallel tasks of the same kind, when the first is unavailable, or when provider independence requires another maker (Section 5.9).

| Task | First choice | Alternates |
|---|---|---|
| Plan / split a large task | `opus@high` | `neon@high`, `sol@xhigh` |
| Architecture, hard debugging, concurrency, risky multi-file refactor | `opus@high` | `neon@high`, `sol@xhigh` |
| Self-contained coding task that needs plan + execute in one child | `ag-orch-neon` | — |
| Normal feature implementation | `sonnet@high` | `sol@high`, `neon@medium`, then `glm`, `large4` |
| Small fixes, scaffolding, dependency bumps, quick scripts | `sol@low` | `hydrogen@medium`, `haiku@high`, then `deepseek`, `large4` |
| Unit tests for existing code | `sol@low` | `hydrogen@medium`, `haiku@high`, then `glm`, `large4` |
| Docs, README, comments | `terra@medium` | `sol@low`, `haiku@high`, then `large4` |
| Main code review (local, exact SHA before every push) | `opus@high` | `neon@high`, `sol@xhigh` |
| Second-opinion review (in parallel with the main local review) | `glm` | `large4` |
| Security review | `neon@high` | `opus@high`, `sol@xhigh`; second opinion `glm` |
| Codebase exploration / mapping (read-only) | `sol@low` | `haiku@medium`, `neon@medium` (very large repos), then `deepseek` |
| Web or documentation research | `sol@high` | `neon@medium`, `deepseek`, `sonnet@high` |
| Tool-heavy automation (many tools, MCP or API calls) | `sol@high` | `deepseek`, `neon@medium` |
| Very long output (huge files, long reports) | `deepseek` | `sonnet@high`, `sol@high` |
| Real-time news, trends, X/social information ⚠️ | `grok@low` | `sol@high`, `hydrogen@medium`, both with web search (news only, no X/social) |
| Bulk extraction, classification, log triage, scanning many files | `haiku@medium` | `terra@medium`, `sol@low`, `deepseek` |
| Screenshots, UI, diagrams, visual checks ⚠️ | `terra@high` | `opus@high`; charts and documents: `glm-flash` |
| Browser / computer use ⚠️ | `terra@high` | `opus@high` |
| Non-English text or translation ⚠️ | `large4` | `sol@high`, `sonnet@high` |
| Triage / route incoming requests | `haiku@low` | `hydrogen@low` |
| Final check of combined results | `opus@high` | `neon@high`, `sol@xhigh` |

⚠️ These rows follow vendor positioning, not independent tests. If results look poor, move to the next alternate.

---

## 5. How to Run Parallel Work

1. **Plan first** with a premium model (`opus@high`, `neon@high`, or `sol@xhigh`). Split the work into independent tasks with **no shared files**.
   - **Approval gate (`AGENTS.md` §4):** In `normal` mode, show the plan (naming each child's model, `@effort`, and isolation) and wait for the owner's OK before spawning builders. In `full-auto` mode (only when the owner wrote `full-auto`), proceed immediately with recommended choices and stop before any `git push` or forge write.
   - **Load check before showing the plan or spawning children:** Count the children that run at the same time, per subscription (Section 3, Subscriptions), counting the coordinator's own subscription as one. No subscription may take more than its share: *children + 1, divided by the number of eligible subscriptions, rounded up*. A subscription is eligible when it is available and at least one task of the round may run there under Section 4's rows and Section 6 (e.g. Mistral Vibe is not eligible for main reviews or long runs). If one is over, move a task to the next alternate in its row **on another subscription**. Section 6, Section 5.9 and the Section 4 rows always win: if no task can legally move, spread as evenly as they allow and name the exception in the plan. Show the count in the plan, for example: `Claude 1+coord · Codex 2 · Antigravity 2 · Vibe 2`. Reviews that run at the same time get the same check in their own round.
   - **Coordinator placement:** Run the coordinator on a premium model, preferably from a subscription that is **not** doing most of the child work and is **not** closest to exhausting its subscription limit.
2. **Spread tasks across subscriptions.** Each subscription has separate limits. Step across the alternates column until the load check in step 1 passes. Give Mistral Vibe only small, immediately verifiable tasks (Section 6).
3. **Keep premium models for the top of the pipeline:** planning, hard problems, main local review, and final check. Send everyday and bulk work to workhorse, overflow, and light models.
4. **Isolation:**
   - Child edits files → `isolation: "worktree"`.
   - Child only reads, researches, or reviews → `isolation: "shared"`.
   - Never let two children edit the same files or the same branch.
5. **Write self-contained tasks.** Children see zero parent chat history. Never put secrets or personal data in `task`. Every delegated `task` uses this template:
   ```text
   Goal:
   Branch / base commit:
   Files to read/edit:
   Do not touch: design/, .tmp/handoffs/, files outside this repo/worktree, <other sibling files>
   Allowed commands: make check, <repo targets from AGENTS.md §1 & §9>
   Commit trailer: Co-Authored-By: <exact string from routing.md §1>
   How to verify:
   Report: commit SHA, what changed, checks run, checks NOT RUN, missing files or tools
   ```
   *(The "missing files or tools" field specifically guards against `sol` omitting them unasked.)*
6. **Review every change locally before push (`AGENTS.md` §7).** Output from `grok`, `large4`, `glm`, `deepseek`, `glm-flash`, or `ag-orch-neon` (where Hydrogen executes) **must** be reviewed by a workhorse or premium model from another company.
7. **On failure or rate limits,** retry the task on the next alternate in its row. Never retry the exact same model more than once.
   - **Mistral Vibe drops runs under load:** Retry a failed Vibe run first on another Vibe model (`large4`, `glm`, `deepseek`). Treat Vibe as down only when all three fail; then move to another provider.
8. **Runtime mode:** Leave `runtimeMode` at its default unless the owner says otherwise. Vibe's `mode` option defaults to `accept-edits`, which may make a delegated run pause for an approval nobody sees. `TODO`: test one default-mode delegated run; if it stalls, decide whether to set `mode` explicitly.
9. **Reviews:**
   - **Company independence:** The reviewer must be a different model from the author and, whenever available, made by a **different company**. Pick the first reviewer in the row whose maker differs from the author's maker. Models hosted inside Mistral Vibe count by their **maker**: Mistral (`large4`), Z.ai (`glm`, `glm-flash`), DeepSeek (`deepseek`).
   - **Exact commit:** Every review covers one exact commit SHA. Any new commit requires a new local review round.
   - **Output format (`AGENTS.md` §7):** Start with `APPROVE · sha <sha>` (0 blocking findings) or `CHANGES · <N> blocking · sha <sha>`, name the reviewer model/route, list each finding as `blocking` or `non-blocking`, and list both `Checks run` and `Checks NOT RUN`.

---

## 6. Hard Rules

These override every routing, tier, and retry rule above:

- **Irreversible or external actions** (pushes, PRs/issues, deploys, payments, emails, production data, deleting unmerged resources) may only be executed by `opus@high`, `neon@high`, or `sol@xhigh`, and **only with explicit owner approval** (`AGENTS.md` §4 & §8). No other model may perform them.
- **No long autonomous runs** on Mistral Vibe models (`large4`, `glm`, `glm-flash`, `deepseek`). Keep their tasks small and immediately verifiable.
- **No browser or computer use** on Grok or Mistral Vibe models.
- **Data by kind** (applies to every model in this file):
  - **Public code and docs:** any model in this file.
  - **Short-lived private project material** (e.g., a pre-advisory security fix): any model in this file.
  - **Secrets** (tokens, passwords, keys, credentials): **never** to any model, and **never** in a `task`.
  - **Permanent personal or customer data:** **no model in this file** — only a local model running on the owner's machine.
