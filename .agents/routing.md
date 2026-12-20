# T3 Code Model Routing & Parallel Delegation

Read this file when planning delegated work, assigning a builder or reviewer, or retrying a failed run. The receiving repository's [`AGENTS.md`](../AGENTS.md) governs scope, approvals, privacy, verification, and publishing. Apply these operational routes within those rules.

## 1. Model Catalog

Use the exact `target.providerInstanceId`, `target.model`, and `target.options` entries below. Set the listed effort option explicitly, including Vibe's `thinking`. Use only the listed values and their stated purposes. `sol@high` means `gpt-6.2-sol` with `reasoningEffort: "high"`.

| Route | `providerInstanceId` | `model` | Maker | Effort option | Allowed values | `Co-Authored-By:` trailer |
|---|---|---|---|---|---|---|
| `opus` | `claudeAgent` | `claude-opus-5-5` | Anthropic | `effort` | `high` | `Claude Opus 5.5 <noreply@anthropic.com>` |
| `sonnet` | `claudeAgent` | `claude-sonnet-5-5` | Anthropic | `effort` | `high` | `Claude Sonnet 5.5 <noreply@anthropic.com>` |
| `haiku` | `claudeAgent` | `claude-haiku-5-5` | Anthropic | `effort` | `medium`, `high` | `Claude Haiku 5.5 <noreply@anthropic.com>` |
| `sol` | `codex` | `gpt-6.2-sol` | OpenAI | `reasoningEffort` | `high` for standard engineering, `xhigh` for demanding work | `GPT-6.2-Sol <noreply@openai.com>` |
| `terra` | `codex` | `gpt-6.1-terra` | OpenAI | `reasoningEffort` | `medium`, `high` | `GPT-6.1-Terra <noreply@openai.com>` |
| `neon` | `antigravity` | `gemini-4-neon` | Google | `thought_level` | `medium`, `high`, `low` only for overflow | `Gemini 4 Neon <noreply@google.com>` |
| `hydrogen` | `antigravity` | `gemini-4-hydrogen` | Google | `thought_level` | `medium`, `high`, `low` only for triage | `Gemini 4 Hydrogen <noreply@google.com>` |
| `ag-orch-neon` | `antigravity` | `gemini-pro-orchestrator-neon` | Google | — | No effort option. Neon plans and Hydrogen executes. | `Gemini Pro Orchestrator Neon <noreply@google.com>` |
| `hosted-opus` | `antigravity` | `claude-opus-5-5` | Anthropic | `thought_level` | `high` | `Claude Opus 5.5 <noreply@anthropic.com>` |
| `hosted-sonnet` | `antigravity` | `claude-sonnet-5-5` | Anthropic | `thought_level` | `high` | `Claude Sonnet 5.5 <noreply@anthropic.com>` |
| `grok` | `cursor` | `grok-4.7` | xAI | `reasoning_effort` | `medium` only | — |
| `large4` | `acpRegistry_mistral_vibe` | `mistral-large-4-0` | Mistral | `thinking` | `medium`, `high` | `Mistral Large 4 <noreply@mistral.ai>` |
| `m5-flash` (**Preview**) | `acpRegistry_mistral_vibe` | `mistral-5-0-flash` | Mistral | `thinking` | `high`, `max` with justification | `Mistral 5 Flash <noreply@mistral.ai>` |
| `m5-nano` (**Preview**) | `acpRegistry_mistral_vibe` | `mistral-5-0-nano` | Mistral | `thinking` | `low`, `high` | `Mistral 5 Nano <noreply@mistral.ai>` |
| `glm` | `acpRegistry_mistral_vibe` | `zai-glm-5-3` | Z.ai | `thinking` | `low`, `high`, `max` with justification | `GLM-5.3 <noreply@z.ai>` |
| `glm-flash` | `acpRegistry_mistral_vibe` | `zai-glm-5-3-flash` | Z.ai | `thinking` | `low`, `high` | `GLM-5.3-Flash <noreply@z.ai>` |
| `deepseek` | `acpRegistry_mistral_vibe` | `deepseek-v4-1-flash-1017` | DeepSeek | `thinking` | `low`, `high`, `max` with justification | `DeepSeek V4.1 Flash <noreply@deepseek.com>` |

Vibe offers `low`, `high`, and `max` for both Mistral 5 routes and defaults to `high`. The catalog limits which settings may be used for each route. Apply the preview data gate in Section 6.

**Luxury routes require an explicit owner request.** Verify route availability and confirm the effort and any required credit use with the owner. These routes have no automatic assignment or fallback role.

| `providerInstanceId` | `model` | Maker | Effort option | `Co-Authored-By:` trailer |
|---|---|---|---|---|
| `codex` | `gpt-6.3-astra` | OpenAI | `reasoningEffort` | `GPT-6.3-Astra <noreply@openai.com>` |
| `claudeAgent` | `claude-fable-5-2` | Anthropic | `effort` | `Claude Fable 5.2 <noreply@anthropic.com>` |

**Excluded models:** `gpt-6.2-astra`, `grok-4.7-build-fast`, `gemini-4-carbon`, `gemini-pro-orchestrator`, `gpt-6-luna`, `muse-*`, and `gemini-pro-orchestrator-argon`.

## 2. Tiers and Task Fit

| Tier | Routes | Use |
|---|---|---|
| Premium | `opus@high`, `neon@high`, `sol@xhigh` | Architectural decisions, hard engineering, high-risk and critical main reviews |
| Workhorse | `sol@high`, `sonnet@high`, `neon@medium` | Standard engineering, ordinary research, low-risk and normal main reviews |
| Light | `haiku@medium` / `haiku@high`, `hydrogen@medium` | Focused edits, triage, and bulk tasks |
| Bounded Vibe | `glm`, `deepseek`, `large4`, `glm-flash`, `m5-flash`, `m5-nano` | Choose by task and effort below |
| Specialist and overflow | `terra@medium` / `terra@high`, `ag-orch-neon`, `neon@low`, `grok@medium` | Use only where the routing table permits |

`hosted-opus@high` and `hosted-sonnet@high` are eligible alternatives where their native counterparts appear. Apply Section 6 first. Keep both Claude hosts under the Anthropic maker for review.

Actively assign Vibe work when its scope is bounded and the result is immediately verifiable.

- `glm@high` for bounded code, tests, and second opinions. Use `glm@low` for straightforward work.
- `deepseek@high` for focused investigations and isolated fixes. Use `deepseek@low` for straightforward work.
- `large4@high` for focused docs, research, and bounded implementation. Use `large4@medium` for routine work.
- `glm-flash@low` for extraction, classification, or visual document inspection. Use `glm-flash@high` for demanding analysis within the same bounded scope.
- `m5-flash@high` for bounded code, tests, technical writing or research, focused analysis, and targeted second opinions.
- `m5-nano@low` for bulk text extraction or classification, repetitive docs edits or simple text transforms, and request triage. Use `m5-nano@high` for harder bounded text work.
- Use `max` only where Section 1 allows it and the plan records a concrete need.

### Hosting and usage limits

Use confirmed subscription groupings to distribute load. Do not infer remaining quota from model availability. Check headroom with the [quota gate](#quota-gate-coordinator-role-only) in Section 4, using each group's quota target below. Use the maker column to establish review independence.

| Route group | `providerInstanceId` | Quota target | Routes and limits |
|---|---|---|---|
| Claude subscription | `claudeAgent` | `claude` | `opus`, `sonnet`, `haiku` |
| Codex subscription | `codex` | `codex` | `sol`, `terra` |
| Antigravity Gemini subscription | `antigravity` | `antigravity:gemini` | `neon`, `hydrogen`, `ag-orch-neon` |
| Antigravity hosted Claude | `antigravity` | `antigravity:claude-gpt` | `hosted-opus`, `hosted-sonnet`. Metered by the Antigravity Claude and GPT pool, separate from Gemini. Do not assume native Claude capacity. |
| Mistral Vibe subscription | `acpRegistry_mistral_vibe` | `mistral-vibe` | `large4`, `glm`, `glm-flash`, `deepseek`, `m5-flash`, and `m5-nano` share one subscription across makers. |
| Cursor | `cursor` | `cursor` and `grok`; both must allow the launch | `grok` can take current or social-information work only. |

## 3. Routing Table

Use the first eligible route. Use alternates for parallel work, unavailability, or maker independence. Apply the selection and isolation rules in Sections 4–6, including the Section 6 data gate before choosing any **Preview** route.

When these writing or research rows overlap, match repetitive docs edits or simple text transforms first, then focused technical writing or bounded technical research, then general docs or research. Risk requirements and hard rules take precedence over task fit.

| Task | First choice | Alternates |
|---|---|---|
| Routine plan or final evidence check | Capable coordinator already assigned to the task | — |
| Split architectural or demanding work | `opus@high` | `neon@high`, `sol@xhigh` |
| Architecture, hard debugging, concurrency, risky multi-file refactor | `opus@high` | `neon@high`, `sol@xhigh` |
| Self-contained child that needs plan and execution | `ag-orch-neon` | `sonnet@high`, `sol@high` |
| Standard implementation | `sol@high` | `sonnet@high`, `neon@medium` |
| Bounded implementation, small fixes, scaffolding or scripts | `glm@high` or `glm@low` by complexity | `m5-flash@high`, `large4@high` / `large4@medium`, `deepseek@high` / `deepseek@low`, `hydrogen@medium`, `haiku@high`, `neon@low` for overflow |
| Bounded tests for existing code | `glm@high` or `glm@low` by complexity | `m5-flash@high`, `hydrogen@medium`, `haiku@high`, `large4@medium` |
| Repetitive docs edits or simple text transforms | `m5-nano@low` or `m5-nano@high` by complexity | `large4@medium`, `haiku@high`, `terra@medium` |
| Focused technical writing or bounded technical research | `m5-flash@high` | `large4@high`, `terra@medium` or `haiku@high` for writing, `neon@medium` or `sonnet@high` for research, `sol@high` |
| General docs, README, comments | `large4@medium` for routine work or `large4@high` for focused writing | `terra@medium`, `haiku@high`, `sol@high` |
| Codebase exploration or mapping | `sol@high` | `haiku@medium`, `neon@medium` for larger codebases, `deepseek@high` for a bounded investigation |
| Focused investigation or isolated fix | `deepseek@high` | `m5-flash@high`, `glm@high`, `sonnet@high`, `sol@high` |
| General web or documentation research | `sol@high` | `neon@medium`, `sonnet@high`, `large4@high` for bounded research |
| Tool-heavy automation or long reports | `sol@high` | `neon@medium`, `sonnet@high` |
| Current news, trends, or X/social information | `grok@medium` | `sol@high` or `hydrogen@medium` with web search for news |
| Bulk text extraction or classification | `m5-nano@low` or `m5-nano@high` by complexity | `glm-flash@low`, `haiku@medium`, `hydrogen@medium`, `terra@medium` |
| Visual document inspection | `glm-flash@low` | `glm-flash@high` for demanding bounded analysis, `haiku@medium`, `hydrogen@medium`, `terra@medium` |
| Screenshots, UI, diagrams, visual checks | `terra@high` | `opus@high`. For bounded chart or document analysis, `glm-flash@high`. |
| Browser or computer use | `terra@high` | `opus@high` |
| Non-English text or translation | `large4@high` for focused work or `large4@medium` for routine work | `sol@high`, `sonnet@high` |
| Request triage | `haiku@medium` | `m5-nano@low`, `hydrogen@low` |
| Low-risk main review | `sol@high` | `sonnet@high`, `neon@medium` |
| Normal main review | `sol@high` | `sonnet@high`, `neon@medium`, `neon@high` |
| High-risk or critical main review | `opus@high` | `neon@high`, `sol@xhigh` |
| Security main review | `neon@high` | `opus@high`, `sol@xhigh` |
| Targeted second opinion | `glm@high` | `m5-flash@high`, `large4@high`, `deepseek@high`, or an eligible main-review route for the risk |

## 4. Scheduling and Delegation

1. **Plan and get approval.** Apply the plan depth, execution mode, and gates in the receiving repository's `AGENTS.md`. A capable coordinator can do routine work and check the evidence.
2. **Distribute eligible work.** For every parallel round, list ready independent assignments with the work, model, effort, isolation, and concurrent count per subscription, including the coordinator. Spread suitable work across eligible subscriptions before assigning more work to one of them. Reserve eligible reviewer capacity. Hard task and privacy rules, maker independence, and actual dependencies take priority over an even count. Explain unavoidable imbalance or serialization.
3. **Launch before waiting.** Launch the ready independent assignments concurrently after any required approval, then wait. Start exact-SHA reviews as builders finish. Show how reviews fit alongside the remaining work.
4. **Isolate writes.** Use `isolation: "worktree"` for edits and `isolation: "shared"` for read-only exploration, research, and reviews. Give each branch and each file one writer at a time, including shared docs. Assign shared files to one builder or schedule their updates serially.
5. **Write a self-contained task.** Children receive zero parent chat history. Worker agents may only delegate when expressly assigned a coordinator role. Keep secrets and personal data out of prompts. Fill in the actual boundaries, allowed commands, and gates from the receiving repository's `AGENTS.md`:

   ~~~text
   Goal:
   Branch / base commit:
   Files to read/edit:
   Do not touch: <repository restrictions from AGENTS.md and task-specific boundaries>
   Allowed commands and approval gates: <applicable rules from AGENTS.md and owner instructions>
   Preview data scope and approval: <permitted scope and any applicable owner approval per Section 6, without sensitive details>
   Commit trailer: Co-Authored-By: <exact string from Section 1>
   How to verify:
   Report: commit SHA, what changed, checks run, checks NOT RUN, missing files or tools
   ~~~

6. **Diagnose failures.** Identify the likely cause and retry once when there is a concrete reason the retry can succeed. Use an eligible alternate when the route contributed to the failure. Justify any further attempt. During an outage, skip routes on the affected provider or shared subscription. During a [quota gate](#quota-gate-coordinator-role-only) block, skip only the routes mapped to the blocked quota target in Section 2. For example, a blocked `antigravity:gemini` leaves `hosted-opus` and `hosted-sonnet` eligible.
7. **Respect runtime mode.** Leave `runtimeMode` at its default unless the owner says otherwise. Vibe defaults to `mode: "accept-edits"`. Check for a pending approval when diagnosing a stalled run.

### Quota gate (coordinator role only)

When you coordinate other agents, use the `t3-agent-quotas` MCP tool `check_dispatch_eligibility`. Call it with its default thresholds (more than 15% left in the 5-hour session window, more than 10% in the weekly window). The quota target for each route group is listed in Section 2.

- Check right before assigning any new task, and every 5 minutes while you are actively coordinating. Never use `sleep` or a timer only to recheck.
- Assign new tasks only to targets in `can_start` or `can_start_unknown_quota`. Both count as eligible.
- The gate only filters. Among eligible routes, Section 3's route order and Section 4's distribution across subscriptions still decide, even when the first choice has unknown quota (for example a Vibe route). Prefer `can_start` over `can_start_unknown_quota`, and more headroom over less (`can_start` lists the best first), only to choose between otherwise equal options.
- Never assign a new task to a target in `blocked` before its `eligible_again_at`. Use its alternates from Section 3, and record skipped targets and their `eligible_again_at` in the round's plan (Section 4, step 2).
- Antigravity is two separate targets: `antigravity:gemini` (Gemini models) and `antigravity:claude-gpt` (Claude and GPT models). One can be blocked while the other is free.
- Never stop or interrupt a task that is already running because of quota. A task started above the threshold is allowed to finish.

### Seven independent assignments

Assuming all routes are available, the coordinator on `sol@high` can launch the seven jobs below before waiting. Use disjoint implementation and test files and assign one writer per shared document.

| Subscription | Concurrent count | Work |
|---|---|---|
| Codex | 2 including coordinator | `sol@high` coordinates. A second `sol@high` handles a standard engineering task. |
| Claude | 2 | Two `sonnet@high` builders handle separate standard changes. |
| Antigravity Gemini | 2 | `neon@medium` handles a standard change and `hydrogen@medium` handles a focused light task. |
| Mistral Vibe | 2 | `glm@high` handles bounded tests and `deepseek@high` investigates a separate issue. |

Reserve eligible review capacity when planning the round. For example, a workhorse slot can take an approved review as its builder finishes, using an Anthropic reviewer for an OpenAI-authored SHA and a Google or OpenAI reviewer for an Anthropic-authored SHA. Adjust the assignment if availability, risk, or maker independence calls for a different route.

## 5. Exact-SHA Reviews

- **Select by risk and maker.** Follow the receiving repository's `AGENTS.md` and use Section 3 for the main review. Where the repository leaves risk levels unspecified, use the highest applicable default below. Keep main reviews on the listed workhorse or premium routes. Vibe can provide a bounded second opinion.
  - **Low** for mechanical edits and **normal** for ordinary behaviour changes.
  - **High** for architecture, concurrency, lifecycle, permissions, or agent rules.
  - **Critical** for changes to security controls or where a failure could cause irreversible data loss. Critical changes always need a targeted independent second opinion. For security changes such as altering access enforcement or isolation, use **Security main review** plus the second opinion.
- **Establish independence.** Every reviewer must be from a different eligible maker than the author, regardless of hosting. Native and hosted Claude are both Anthropic. Vibe hosts models from Mistral, Z.ai, and DeepSeek. `large4`, `m5-flash`, and `m5-nano` count as the same Mistral maker. If the author's maker is the only eligible maker available, use a fresh session with zero chat history and document the reason and route in the review and PR. Prefer a second-opinion maker distinct from both the author and main reviewer when available. Give the second reviewer the task, files, and objective context, and keep the first reviewer's findings blind.
- **Review one exact commit.** Freeze the branch during review or point reviewers at an immutable SHA. Any change, including a docs-only fix, starts a new round for the new SHA.
- **Report and close findings.** Follow the receiving repository's review format in `AGENTS.md`, including the route, finding severity, and checks run or `NOT RUN`. `APPROVE` requires zero blocking findings. Record each non-blocking finding as fixed, rejected with evidence, or deferred with justification before marking the PR ready.

## 6. Hard Rules

These apply before tiers, alternates, or retries.

- **Irreversible or external actions** (pushes, PRs or issues, deploys, payments, emails, production data, deleting unmerged resources) require explicit owner approval under `AGENTS.md` and may be executed only through `opus@high`, `neon@high`, or `sol@xhigh`. Hosted Claude alternatives do not inherit this permission. A coordinator outside these routes must hand off only the authorized action to an approved eligible agent, preserving the exact reviewed SHA and all applicable gates. If none is approved, pause for the owner.
- **Vibe work stays bounded and immediately verifiable.** Vibe has no long autonomous runs, browser or computer use, or external actions.
- **Grok is Cursor-only for current or social information.** Use `grok@medium` for that purpose. Grok has no coding, review, browser, or computer-use role.
- **Data boundaries:** Apply the receiving repository's `AGENTS.md` to every route. Keep secrets out of all models and prompts. Permanent personal or customer data may go only to a local model running on the owner's machine and only if the repository permits it.
- **Preview data gate:** Routes tagged **Preview** may access only public project material unless the owner explicitly approves the specific route for the short-lived private project material in scope. Public project material must be free of confidentiality restrictions and embargoes and either already published or intended for public release. Establish that status for unpushed work before treating it as public. This default applies even when the receiving repository's `AGENTS.md` has no preview clause. Follow all stricter repository privacy rules. [AGENTS.md §1](../AGENTS.md#1-boundaries)
  - Before every launch on a Preview route, including first choices, alternates, and retries, the coordinator must establish from permitted evidence that everything reachable meets this gate and the repository's rules. Use verified isolation or access limits, known data scope, or both. A public task, a clean working tree, and zero parent history are insufficient to establish the reachable scope.
  - Account for prompts, shared context, all accessible checkouts and worktrees, ignored files such as those under `.tmp/`, and all tool access. Worktrees share Git refs, objects, and stashes, including refs to local branches beyond the checked-out branch. Include grants such as Vibe's T3 thread search, thread read, and project read tools, which can expose context from work by other models.
  - Keep the check within existing boundaries. Do not open restricted files or private threads or scan for secrets to establish eligibility. If the check fails or the reachable scope is uncertain, use an eligible non-preview route or pause if none is eligible. Never broaden access to make a route eligible.
  - Record the basis for the check, the data class, and any route- and scope-specific owner approval in the plan. Include the permitted data scope and any applicable approval in the Section 4 brief. Keep sensitive details out of both.

## 7. Periodic Benchmark Reference

Recheck these historical figures periodically. Use Sections 1–6 for day-to-day routing and effort selection.

### Catalog snapshot checked 2026-12-05

- **Artificial Analysis Intelligence Index v5.0.2.** Opus high 52, Sonnet high 41, Haiku low 19 / medium 25 / high 30, Sol low 41 / high 55 / xhigh 56, Terra medium 38 / high 43, Neon low 44 / medium 55 / high 60, Hydrogen low 27 / medium 41 / high 51, Grok low 31, Large 4 26, GLM 32, DeepSeek 32.
- **Terminal-Bench.** Sonnet 65% at max, GLM 41%, Grok 24%, Large 4 roughly 25% in other tools. The catalog had no in-Vibe Large 4 score.
- **AutomationBench.** Sol 71%, DeepSeek 68.9%. The catalog also noted Opus's top coding-agent score and Terra's lowest hallucination result among OpenAI models.
- **Other recorded comparisons.** GLM and Large 4 coding-agent scores were 48.9 and 48, respectively. Large 4 cost roughly a quarter as much per coding task in that comparison. Grok build-fast was listed at roughly twice Grok's usage. Neon high was described as matching Carbon at under half the cost and time.
- **Context and capabilities recorded at the time.** Neon 512K context, DeepSeek 1M context and up to 384K output. Large 4 was listed with document and image support and 160+ languages. GLM Flash was listed with image, video, document, and chart support.

### Mistral 5 preview snapshot checked 2026-12-19

The scores in both benchmarks apply to the tested settings. Use Sections 1–6 to determine route and effort eligibility.

- Mistral 5 Flash and Mistral 5 Nano entered public preview on 2026-12-17. [Mistral release announcement](https://mistral.ai/news/mistral-5/)
- **Artificial Analysis Intelligence Index.** Rounded scores at `max` were 40 for Flash and 36 for Nano. [Artificial Analysis model results](https://artificialanalysis.ai/articles/mistral-5-flash-and-nano)
- **Artificial Analysis Coding Agent Index v2.1.** In Vibe, Flash scored 43 at `max`, Large 4 scored 41 at `high`, and Nano scored 31 at `max`. [Artificial Analysis Vibe results](https://artificialanalysis.ai/agents/coding-agents/comparisons/opencode-vs-mistral-vibe)
