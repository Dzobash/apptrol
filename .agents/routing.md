# T3 Code Model Routing & Parallel Delegation

Read this file when you plan delegated work, pick a builder or reviewer, lead a task, or retry a failed run. The receiving repository's [`AGENTS.md`](../AGENTS.md) governs scope, approvals, privacy, verification, and publishing. These routes apply within those rules.

**Goal:** use every paid plan evenly, so none runs dry in the middle of a working day and none resets with quota unused.

## 1. Model Catalog

Use the exact IDs below and always set the effort option. Use only the listed values. `sol@high` means `gpt-6.2-sol` with `reasoningEffort: "high"`.

| Route | `providerInstanceId` | `model` | Maker | Effort option | Allowed values | `Co-Authored-By:` trailer |
|---|---|---|---|---|---|---|
| `opus` | `claudeAgent` | `claude-opus-5-6` | Anthropic | `effort` | `medium` by default, `high` for hard work | `Claude Opus 5.6 <noreply@anthropic.com>` |
| `sonnet` | `claudeAgent` | `claude-sonnet-5-6` | Anthropic | `effort` | `medium`, `high` | `Claude Sonnet 5.6 <noreply@anthropic.com>` |
| `haiku` | `claudeAgent` | `claude-haiku-5-5` | Anthropic | `effort` | `medium`, `high`, overflow only | `Claude Haiku 5.5 <noreply@anthropic.com>` |
| `astra` | `codex` | `gpt-6.3-astra` | OpenAI | `reasoningEffort` | `medium` by default, `high` for hard work and reviews | `GPT-6.3-Astra <noreply@openai.com>` |
| `sol` | `codex` | `gpt-6.2-sol` | OpenAI | `reasoningEffort` | `high` for standard work, `max` for demanding work | `GPT-6.2-Sol <noreply@openai.com>` |
| `terra` | `codex` | `gpt-6.1-terra` | OpenAI | `reasoningEffort` | `medium`, `high` | `GPT-6.1-Terra <noreply@openai.com>` |
| `neon` | `antigravity` | `gemini-4-neon` | Google | `thought_level` | `medium`, `high` | `Gemini 4 Neon <noreply@google.com>` |
| `helium` | `antigravity` | `gemini-helium` | Google | `thought_level` | `medium` for light work, `xhigh` for standard work | `Gemini Helium <noreply@google.com>` |
| `hosted-opus` | `antigravity` | `claude-opus-5-5` | Anthropic | `thought_level` | `high` | `Claude Opus 5.5 <noreply@anthropic.com>` |
| `large4` | `acpRegistry_mistral_vibe` | `mistral-large-4-0` | Mistral | `thinking` | `medium`, `high` | `Mistral Large 4 <noreply@mistral.ai>` |
| `glm` | `acpRegistry_mistral_vibe` | `zai-glm-5-3` | Z.ai | `thinking` | `low`, `high`, `max` with justification | `GLM-5.3 <noreply@z.ai>` |
| `glm-flash` | `acpRegistry_mistral_vibe` | `zai-glm-5-3-flash` | Z.ai | `thinking` | `low`, `high` | `GLM-5.3-Flash <noreply@z.ai>` |
| `deepseek` | `acpRegistry_mistral_vibe` | `deepseek-v4-1-flash-1017` | DeepSeek | `thinking` | `low`, `high`, `max` with justification | `DeepSeek V4.1 Flash <noreply@deepseek.com>` |
| `m5-flash` (**Public-only**) | `acpRegistry_mistral_vibe` | `mistral-5-0-flash` | Mistral | `thinking` | `high`, `max` with justification | `Mistral 5 Flash <noreply@mistral.ai>` |
| `m5-nano` (**Public-only**) | `acpRegistry_mistral_vibe` | `mistral-5-0-nano` | Mistral | `thinking` | `low`, `high` | `Mistral 5 Nano <noreply@mistral.ai>` |
| `grok` (**Public-only**, trial) | `cursor` | `grok-4.7` | xAI | `reasoning_effort` | `medium`, read-only work | — (never commits) |

**Public-only** routes must pass the data gate in [Section 6](#6-hard-rules) before every launch.

**Only on explicit owner request:** `claude-fable-5-2` (`claudeAgent`, trailer `Claude Fable 5.2 <noreply@anthropic.com>`), and any effort above the allowed values. First check that it is available, and confirm the effort and any credit use with the owner. No automatic or fallback use.

**Excluded:** `gemini-4-hydrogen` (replaced by Helium), hosted `claude-sonnet-5-5`, `gemini-4-carbon`, `gemini-pro-orchestrator*`, `gpt-6-luna`, `gpt-6.1-sol`, `gpt-6.2-astra`, `grok-4.6`, `composer-*`, and every `muse` and `opencode` model.

If T3 no longer lists a model above, skip that route and tell the owner. Never guess a replacement ID.

## 2. Tiers and Plans

| Tier | Routes | Use |
|---|---|---|
| Premium | `opus@medium`, `opus@high`, `astra@medium`, `astra@high`, `neon@medium`, `neon@high`, `sol@max` | Coordination, architecture, hard engineering, high-risk reviews (`opus@high`, `astra@high`, `neon@high`, or `sol@max` only) |
| Workhorse | `sol@high`, `sonnet@medium`, `sonnet@high`, `helium@xhigh`, `hosted-opus@high` | Task leads, standard engineering, research, low-risk and normal reviews |
| Bounded | `glm`, `deepseek`, `large4`, `m5-flash`, `terra`, `helium@medium` | Small, clearly scoped work whose result is easy to check |
| Bulk | `m5-nano`, `glm-flash` | Extraction, classification, simple text edits |
| Overflow and trial | `haiku`, `grok@medium` | Only where Section 3 lists them |

Each plan has its own limits. Gate and pace use these quota targets:

| Plan | Quota target | Routes |
|---|---|---|
| Claude | `claude` | `opus`, `sonnet`, `haiku` |
| Codex | `codex` | `astra`, `sol`, `terra` |
| Antigravity, Gemini pool | `antigravity:gemini` | `neon`, `helium` |
| Antigravity, Claude and GPT pool | `antigravity:claude-gpt` | `hosted-opus` |
| Mistral Vibe | `mistral-vibe` (always unknown) | `large4`, `glm`, `glm-flash`, `deepseek`, `m5-flash`, `m5-nano` |
| Grok | `cursor` | `grok` |

Ignore the quota targets `muse`, which is no longer used, and `grok`. T3 no longer lists a provider for `grok`, and its data stopped on 2026-12-05. `cursor` is the live one.

## 3. Routing Table

Every route in a row is good enough for that row. Pick among them by plan, as [Section 4](#choosing-a-plan) describes. The order is only the last tie-breaker.

| Task | Routes |
|---|---|
| Coordinator (main thread) | `opus@medium`, `astra@medium`, `neon@medium` |
| Task lead for standard work | `sol@high`, `sonnet@high`, `helium@xhigh`, `sonnet@medium`, `hosted-opus@high` |
| Task lead for architecture, hard debugging, concurrency, or risky refactors | `opus@high`, `astra@high`, `neon@high`, `sol@max` |
| Builder: bounded code, small fixes, scripts, or tests | `glm@high`, `deepseek@high`, `m5-flash@high`, `helium@medium`, `large4@high`, `haiku@high` |
| Codebase exploration or focused investigation | `deepseek@high`, `grok@medium`, `helium@medium`, `sol@high` |
| Technical writing, docs, README | `large4@medium`, `m5-flash@high`, `terra@medium`, `sonnet@medium` |
| Web or documentation research, long reports | `helium@xhigh`, `sol@high`, `sonnet@medium`, `large4@high` for bounded topics |
| Current news or X/social information | `grok@medium`, `sol@high` with web search |
| Bulk extraction, classification, simple text edits | `m5-nano@low`, `glm-flash@low`, `haiku@medium` |
| Screenshots, UI, diagrams, visual checks | `terra@high`, `opus@medium`, `glm-flash@high` for documents and charts |
| Browser or computer use | `terra@high`, `opus@medium` |
| Non-English text or translation | `large4@high`, `sol@high`, `sonnet@medium` |
| Low-risk or normal main review | `sol@high`, `helium@xhigh`, `sonnet@high`, `astra@medium`, `neon@medium` |
| High-risk, critical, or security main review | `astra@high`, `neon@high`, `opus@high`, `sol@max` |
| Second opinion | `glm@high`, `deepseek@high`, `grok@medium`, `large4@high` |

## 4. Scheduling and Delegation

### Roles

```text
Owner
  └─ Coordinator (main thread): plans, splits, launches, decides, reports
       ├─ Task lead A (sub-agent, own worktree): builds, gets reviews, fixes → one short report
       │    ├─ Builder (sub-agent, optional): writes one bounded part in the lead's worktree
       │    └─ Reviewer (sub-agent, read-only, different maker)
       ├─ Task lead B (sub-agent, own worktree) …
       └─ Helper (sub-agent, read-only): research or exploration
```

- **Coordinator:** keeps the overview and stays small. It does not build large changes, read long logs, or manage review rounds. For a routine change that is quicker to make than to brief, it may act as the task lead itself, on a branch and with the same review.
  - When a [command](skills/README.md#commands) clearly fits, it may end its answer with one line, such as "This would be a good moment for `council`: say 'council'." At most one per answer, and not again for the same work if the owner does not take it up. It never starts the command itself.
- **Task lead:** owns one task and one branch until a review says `APPROVE`. It normally builds the change itself, so it already knows the code when fixes are needed. It launches the reviewer.
- **Builder:** writes one bounded part, such as tests or a small fix, in the lead's worktree. The lead edits nothing while the builder runs, then checks the result and commits it with the builder's trailer. One builder at a time.
- **Reviewer and helper:** read-only, one job each.
- **Depth limit:** builders and helpers never start agents. A reviewer may start read-only helpers for its own review, on the plan it runs on, and they start none. It checks their results itself and gives one verdict. The [quota gate](#quota-gate) and [Section 6](#6-hard-rules) apply to them too.

Every change has a lead and a review. Read-only work needs only a helper.

### Choosing a plan

**First remove** every route in the row that:

1. fails [Section 6](#6-hard-rules);
2. is on a plan the quota gate blocks;
3. is on a plan that already runs two tasks, counting the coordinator (more only if the owner asks, or for the Vibe seats of an [opinion council](#councils));
4. for reviews: comes from a maker that wrote any part of the change;
5. is an overflow route (`haiku`), unless nothing else in the row is left.

**Then choose** from what is left:

1. Take the first of these groups that is not empty:
   1. plans with a `weekly_pace` of −15 or higher, without the coordinator's own plan. Include that plan if its pace is above +20 and more than 50% of its 5-hour window is left;
   2. the coordinator's own plan, if its pace is −15 or higher;
   3. plans below −15.
2. Find the highest pace in that group. Every plan within 10 points of it is a candidate.
3. Among the candidates, take the plan that has received the fewest tasks from this coordinator so far. This rotates work, also to plans without quota data. If still equal, use the row's order.

Count a plan without a pace entry as 0 in every step.

**Only the coordinator chooses plans.** It alone sees every running task. It reserves a plan for each builder and reviewer in the lead's brief, and a reserved slot counts as a running task until the lead reports. A lead that needs another plan, because its reserved one is blocked or failing, asks the coordinator by reporting back (see [Coordinator stop](#coordinator-stop) for the format). It never switches plans on its own. Another allowed route on the same reserved plan is fine.

If nothing remains, wait for a running task to finish, or tell the owner which plan becomes eligible first and when. For reviews, only then consider the same-maker exception in [Section 5](#5-exact-sha-reviews).

### Councils

The owner starts a council with the [`council`](skills/council/SKILL.md) or [`council-opinion`](skills/council-opinion/SKILL.md) skill. A council uses **every** seat below instead of choosing one route, so pace does not decide. Section 6, the quota gate, and the limit of two running tasks per plan still apply.

| Council | Seats, one per maker |
|---|---|
| Review (`council`), core seats | `opus@high`, `astra@high`, `neon@high` |
| Review (`council`), extra seats | `large4@high`, `glm@high`, `deepseek@high`, and if the public-only gate allows it `grok@medium` |
| Opinion (`council-opinion`) | `opus@medium`, `astra@medium`, `neon@medium`, `large4@high`, `glm@high`, `deepseek@high`, and if the public-only gate allows it `grok@medium` |

- **Quota:** check before each round, and again before a seat that starts later. Leave out a seat whose plan is blocked, and name it in the report.
- **Missing core seat:** `hosted-opus@high` may replace `opus@high`, for low and normal risk only. The other two have no stand-in. With two core seats left, continue only if at least one is from a maker that wrote no part of the change. With one, use a normal review.
- **Extra seats** have no stand-in, and the council goes on without a missing one. They never give the main review, whatever their verdict.
- **Mistral Vibe** may run its three opinion seats at the same time, because they are short and read-only. This is the only exception to the limit, and only while no other task runs there. A review council keeps the normal limit, so its Vibe seats wait until a slot is free.
- **Full plan:** a seat whose plan has no free slot waits. Launch it as soon as a slot is free, and tell the owner that it is waiting. The round ends when every seat has reported.
- **Opinion seats are helpers.** Their answers are never a main review.

### Guides for a task

Before launching a lead, builder, reviewer, or helper, look the task up here and write the matching [guides](skills/README.md#guides) in the brief. The builder and the reviewer get the same ones.

| The task is about | Guide |
|---|---|
| A bug that came back after a fix, has no clear cause, or a slowdown | `diagnose` |
| Keyboard, screen reader, zoom, or contrast in a user interface | `accessibility-engineering` |
| Services in containers on one computer, without a cluster | `podman` |
| A Kubernetes or k3s cluster, also with one computer | `kubernetes` |
| Home server or home network | `homelab` |
| OpenTofu or Terraform files | `opentofu` |
| Ansible files | `ansible` |
| Bash scripts, not plain `sh` | `bash-scripts` |
| GitHub Actions | `secure-ci` |
| Backups, or adding, moving, or upgrading a service that stores data | `backup-restore` |
| `AGENTS.md`, a file directly in `.agents/`, or a skill | `writing-for-agents` |

- **At most two** guides per brief. If more match, take the two where a mistake would do the most damage. If none match, write "none".
- **Look at the work, not at words.** A text that only mentions Kubernetes needs no guide.
- **The coordinator or a lead that builds the change itself** uses the same table. A lead passes the guides from its own brief on to its builder and reviewer.
- **Guides are not extra rules for the review.** A reviewer uses them to know what to check. A finding still needs a real problem, not only a difference from the guide.
- A guide gives no permission, and commands such as `council` never go in this table.
- **Not in the table:** `incident`, because the coordinator handles that directly with the owner, and `leaving-pr-comments`, because other skills name it when they need it.

### Quota gate

**Work starts only on a plan with more than 15% of its 5-hour window and more than 10% of its week left.** This holds for everyone who starts work, on any plan, and there is no "just this once".

| This is a start | This is not a start |
|---|---|
| A sub-agent, a delegated task, or a new thread | Going on with work that has started, even when its plan falls below the limit |
| A new task or a new PR for a thread that already exists | A follow-up of the task that already runs in that thread, such as a fix for a review finding |
| Each new task the coordinator does itself, however small | Reading, waiting, and stopping |

**Before each start:**

1. Call the `t3-agent-quotas` tool `check_dispatch_eligibility` with its default limits and `detail: true`. Do not reuse an earlier result. Never use `sleep` or a timer only to recheck.
2. Compare the plans again as [Choosing a plan](#choosing-a-plan) describes. This includes every review round.
3. Use only a target in `can_start` whose data is at most 60 minutes old (`data_age_seconds`), or Mistral Vibe, which never reports quota. For another target without data or with older data, refresh the data first, as described below.
4. Write one line that the owner can see: `Start: <task> on <plan> (<n>% of 5 hours, <n>% of the week left), because <reason>. Blocked: <plans, or none>.` A lead puts these lines in its report.

**If the plan is too low** (for the coordinator's own plan, see [Coordinator stop](#coordinator-stop)), use another plan that this file allows, or wait and tell the owner when it is free again (`eligible_again_at`, or "unknown" if it is `null`).

- **A follow-up for a thread on that plan** goes to another allowed plan too, with the branch, the SHA, and the open findings in the brief. The old thread then changes nothing more on that branch. Only if no other plan is free, send it to the old thread, with `FOLLOW-UP: <the task that runs there>` as its first line.
- **To stop a thread,** use T3's own stop, or a message with only the word `STOP`. That always works. A reason or anything else in the message can get it refused.
- **Never stop, pause, or interrupt running work because of quota.**

**The quota check enforces this.** It runs before the tool call, in every agent tool that can do so ([which ones](hooks/README.md)), and refuses a start on a plan that is too low.

- A refusal is final. Do what it says, and never look for another way to start the same work on that plan, such as a shell command.
- **To refresh missing or old data,** send exactly `QUOTA-REFRESH: Reply with OK only. Do nothing else.` to one new agent on that plan, on its smallest model. Then check again. A plan gets one such task in 10 minutes. Until its data is fresh, the check refuses every other start there.
- It cannot see a new task that an agent does itself, nor a scheduled task when it fires. There the rule counts alone, so the prompt of a scheduled task begins with the quota check. It refuses every start on another machine, so ask the owner for that.
- **If the quota tool is missing or fails, start nothing.** Ask the owner to repair it.

`weekly_pace` is weekly % left minus % of the week left. Positive means quota would go unused, negative means it runs out early. It never blocks.

### Coordinator stop

The last 15% (5-hour) and 10% (weekly) belong to the owner's small questions and urgent work. This is a soft stop: work that has started may run below the limit, and nothing is interrupted.

When the **main coordinator's own** plan appears in `blocked`, the coordinator:

1. Starts no new task on any plan, including small fixes of its own. Running leads finish their task, including its reviews.
2. Writes a handoff to `.tmp/handoffs/` right away, as [publishing: Handoff file](publishing.md#handoff-file) describes. This stop counts as the owner's request for it. The file lists every running child: leads with their reserved slots, helpers, reviewers, and builders. Builders and reviewers launched by a lead report to that lead, so they are listed under it. If any child is still running, it tells the owner the file name and what it is waiting for, and ends its turn. Otherwise it goes straight to step 4.
3. Adds each result to the file when T3 wakes it, and does no other work on it. It stays stopped, even if its plan becomes eligible again, unless the owner tells it to continue.
4. Once every child has reported, gives the owner a prompt for a new thread. It names the actual handoff file and the coordinator route to use: the eligible one among `claude`, `codex`, and `antigravity:gemini` with the highest pace. If none is eligible, it says which one is free first, and when.

**Only one coordinator works at a time.** The new coordinator starts from the finished file, and the two threads never message each other.

**If the old coordinator cannot finish this,** for example because its plan is completely empty, the owner can start the new thread early with the same file. Before it reads or waits for any listed child, the new coordinator checks two things in T3's own data, not in the handoff file. `t3_thread_list` with `includeSubagents: true` (all pages) shows each thread's project, `parentThreadId`, and who started it (`createdBy`), without opening messages.

- **The old coordinator** is the one thread in this project that the owner started and that is the parent of all children the file lists as launched directly. Tell the owner its title and wait for a yes, because a wrong file can point to another thread. If no single thread fits, ask which one it is.
- **Each child** is in this project too, and its parent is the old coordinator, or a lead whose own parent is the old coordinator.

If any of this cannot be confirmed, the new coordinator neither opens that thread nor waits for it, and asks the owner.

It then reads each missing result directly from the child's thread with `t3_thread_read`. If a child or its reviewer is still running, it waits with `t3_thread_wait` and `untilDelegatedWorkSettled: true`, and launches nothing until all have finished. It never edits the handoff file, and the old coordinator does nothing more than step 3 allows.

A **task lead** never does this. If its own plan is blocked, it finishes its task. If its reserved review plan is blocked or failing, it commits, ends its turn, and reports the SHA, `Review: NOT RUN`, the reason, and `eligible_again_at` (or "unknown"). The active coordinator then reserves another plan and continues the same lead with `t3_thread_send` if the [quota gate](#quota-gate) allows it, or starts the review itself.

Also offer a fresh thread after each milestone, or once the thread passes about 150,000 tokens. Every wake-up rereads the whole thread, so long threads burn quota even when little happens.

### Launching

1. **Plan and get approval** as `AGENTS.md` requires. The plan lists:
   - each task with its lead, builder, reviewer, effort, subscription, and isolation;
   - whether other routes from the same row are allowed as stand-ins (normally yes). The coordinator picks a stand-in on another plan;
   - how many tasks run on each subscription, counting the coordinator, and which one is kept free for reviews;
   - what must wait for what, any uneven spread and why, and blocked plans with their `eligible_again_at`.
2. **Launch everything that is ready together, then end the turn.** T3 wakes the coordinator when a child finishes. Do not poll. Start each review as soon as its build is finished.
3. **Keep wake-ups short:** record the result, launch what it unblocks, and end the turn. Report to the owner when a task is done or a decision is needed.
4. **Isolate writes:** `isolation: "worktree"` for leads, `isolation: "shared"` for everyone else. A lead's children then see the lead's worktree. Each branch and each file has one writer at a time, including shared docs. The lead edits nothing while a reviewer runs.
5. **Write a complete brief.** Children see none of the chat. Leave out secrets and personal data.
   - The `Approved by the owner:` line quotes the approved plan and never lists more than the owner approved.
   - A lead may launch only the builders and reviewers that this line lists, or a stand-in from the same routing row, on the reserved plan, if the line allows it. In `strict` mode it reports back before each launch, and the coordinator asks the owner.
   - Name the off-limits paths from `AGENTS.md` Sections 1 and 9, files that belong to sibling tasks, and the allowed commands, including `make check` for changes.

   ~~~text
   Role: <task lead | builder | reviewer | helper>. <Leads: "You are expressly assigned the task-lead role.">
   Mode: <normal | strict | full-auto>
   Approved by the owner: <plan or issue, the exact launches and steps it covers, and allowed stand-in routes>
   Still needs the owner's OK: <live setup, tool configuration, gated container runs, push, or "everything outside the line above">
   Goal:
   Branch / base commit:
   Files to read/edit:
   Guides to open first: <up to two paths from "Guides for a task", such as .agents/skills/podman/SKILL.md, or "none">
   Do not touch: <restrictions from AGENTS.md and this task>
   Allowed commands and approval gates:
   Public-only data scope: <scope and any owner approval per Section 6, or "not used">
   Reserved builder and reviewer (route and plan), risk level: <leads only>
   Commit trailer: Co-Authored-By: <exact string from Section 1>
   How to verify:
   Report: at most 15 lines. Commit SHA, what changed, review verdict and reviewer, checks run, checks NOT RUN, open decisions. No logs.
   ~~~

6. **Diagnose failures.** Find the likely cause. Retry once if there is a concrete reason it can work, or use one approved stand-in route. A lead's stand-in stays on the reserved plan. After a second failure, stop and report to the coordinator, who needs a stated reason for any further attempt. A provider outage removes all routes on that provider. A quota block removes only that quota target, so one Antigravity pool may still be usable. After three review rounds without `APPROVE`, the lead stops and reports. A [council](skills/council/SKILL.md) has its own limit.
7. **Runtime mode:** leave `runtimeMode` at its default unless the owner says otherwise. If a child stalls, check for a pending approval.

### Sub-agent or separate thread?

Leads, reviewers, and helpers are **sub-agents** (`delegate_task`). T3 wakes the parent when the child's work is done, and the owner can still open the child from its link.

Start a **separate thread** (`t3_thread_launch`) only when the owner asks for one, for example to steer a long task personally.

## 5. Exact-SHA Reviews

- **Select by risk and maker.** Follow `AGENTS.md` Section 7 for risk levels, and take the reviewer from Section 3.
  - **High-risk, critical, and security changes** use the row "High-risk, critical, or security main review".
  - **Critical and security changes** also need someone from the row "Second opinion".
- **Establish independence.** The reviewer's maker must differ from the maker of every model that wrote part of the change, regardless of hosting. Native and hosted Claude are both Anthropic. `large4`, `m5-flash`, and `m5-nano` are all Mistral. If only the author's maker is available, use a fresh session with zero chat history and document why. Prefer a third maker for the second opinion, and never show it the first reviewer's findings.
- **Review one exact commit.** The first round is a full review. Later rounds may be fix reviews, but a high-risk, critical, or security change needs a full review of the final SHA to get `APPROVE`. `AGENTS.md` Section 7 defines both. Name the scope and the starting SHA in the brief. For a fix review, continue the same reviewer thread (`t3_thread_send`) if its plan passes the [quota gate](#quota-gate) and is still among the candidates in [Choosing a plan](#choosing-a-plan), because it already knows the change. Otherwise use another reviewer. Give a full final review to a fresh session. Freeze the branch or review an immutable SHA. Any change starts a new round.
- **Report and close findings** in the `AGENTS.md` format. `APPROVE` requires zero blocking findings.
- **Bounded, bulk, and trial routes** never do main reviews.

## 6. Hard Rules

These apply before tiers, plans, pace, or retries.

- **Irreversible or external actions** (pushes, PRs or issues, deploys, payments, emails, production data, deleting unmerged resources) need explicit owner approval under `AGENTS.md`. Only the coordinator performs them, and only on a premium route from Section 2. Leads, builders, reviewers, and helpers never do. If the coordinator is not on a premium route, or has reached the coordinator stop, it pauses and gives the owner the exact action, the reviewed SHA, and the open gates.
- **Vibe work stays bounded and easy to check.** No long autonomous runs, browser or computer use, external actions, or task-lead role. Its routes may be builders, helpers, or second reviewers.
- **Grok is read-only.** It may do current information, exploration, and second opinions on trial. No edits, main reviews, browser, or computer use. Use it only through the owner's Cursor account, never through an API key, and only after the owner has confirmed that Privacy Mode (no training) is on. It is not confirmed that this setting covers use through T3 Code, so Grok stays Public-only.
- **Helium output needs evidence.** For code changes, require tests that would fail without the change. For research and exploration, require sources or `file:line` references, and spot-check them. Do not accept its own claim of success.
- **Data boundaries:** `AGENTS.md` applies to every route. Keep secrets out of all models and prompts. Permanent personal or customer data may go only to a local model on the owner's machine, and only if the repository permits it.
- **Public-only gate:** Routes tagged **Public-only** may reach only public project material, unless the owner approves that route for a defined scope of short-lived private project material. Public means free of confidentiality limits and embargoes, and already published or intended for release. Establish that for unpushed work first. This applies even if the repository's `AGENTS.md` does not mention it.
  - Before every launch, the coordinator or lead establishes what the route can reach: the prompt, shared context, checkouts and worktrees, ignored files such as `.tmp/`, every Git ref, object, and stash (worktrees share them, including unpublished branches), and every tool grant, such as reading other T3 threads or projects. A public task or a clean working tree is not enough.
  - Do not open restricted files or private threads, or scan for secrets, to decide this. Never widen access to make a route eligible. If the scope is uncertain, use a route without the tag, or pause if there is none.
  - Record the basis, data class, and any owner approval in the plan and the brief, without sensitive details.

## 7. Periodic Benchmark Reference

Snapshot checked 2026-12-22. Use Sections 1–6 for daily routing. Prices are API prices, so they only hint at how fast a subscription drains.

**[CursorBench 4.1](https://cursor.com/cursorbench)** (score, cost per task):

| Route | Score | Cost | Route | Score | Cost |
|---|---|---|---|---|---|
| `neon@high` | 63.7% | $6.54 | `hosted-opus@high` | 54.5% | $3.87 |
| `astra@high` | 62.1% | $4.27 | `sonnet@high` | 53.7% | $1.57 |
| `opus@high` | 61.0% | $3.25 | `sol@high` | 53.0% | $1.06 |
| `opus@medium` | 58.6% | $2.56 | `sonnet@medium` | 51.1% | $0.92 |
| `neon@medium` | 57.7% | $3.07 | `terra@high` | 46.7% | $0.55 |
| `helium@xhigh` | 57.4% | $2.01 | `helium@medium` | 45.3% | $0.78 |
| `sol@max` | 57.3% | $1.67 | `grok@medium` | 42.5% | $5.52 |
| `astra@medium` | 56.5% | $1.86 | `haiku@high` / `haiku@medium` | 37.5% / 34.2% | $0.31 / $0.17 |

The benchmark has no Mistral, GLM, or DeepSeek rows. Small differences may be noise.

**Artificial Analysis Intelligence Index v5.1:** Opus 5.6 medium 59 / high 61, Sonnet 5.6 medium 49 / high 54 ([source](https://artificialanalysis.ai/providers/anthropic)). Helium 55 at `xhigh` ([source](https://antigravity.google/blog/gemini-helium-in-google-antigravity/)). Older v5.0.2 scores are not comparable: GLM 32, DeepSeek 32, Large 4 26.

**Recheck** when T3 lists a new model, and at least monthly.
