# T3 Code Model Routing & Parallel Delegation

Read this file when you plan or start delegated work, lead a task, or retry a failed run. The receiving repository's [`AGENTS.md`](../AGENTS.md) governs scope, approvals, privacy, verification, and publishing.

**Goal:** use every paid plan evenly, so none runs dry in the middle of a working day and none resets with quota unused.

## 1. Model Catalog

`sol@high` means `gpt-6.2-sol` with high effort. The quota tool gives the provider and the option to set.

| Route | `model` | Maker | `Co-Authored-By:` trailer |
|---|---|---|---|
| `opus` | `claude-opus-5-6` | Anthropic | `Claude Opus 5.6 <noreply@anthropic.com>` |
| `sonnet` | `claude-sonnet-5-6` | Anthropic | `Claude Sonnet 5.6 <noreply@anthropic.com>` |
| `haiku` | `claude-haiku-5-5` | Anthropic | `Claude Haiku 5.5 <noreply@anthropic.com>` |
| `astra` | `gpt-6.3-astra` | OpenAI | `GPT-6.3-Astra <noreply@openai.com>` |
| `sol` | `gpt-6.2-sol` | OpenAI | `GPT-6.2-Sol <noreply@openai.com>` |
| `terra` | `gpt-6.1-terra` | OpenAI | `GPT-6.1-Terra <noreply@openai.com>` |
| `neon` | `gemini-4-neon` | Google | `Gemini 4 Neon <noreply@google.com>` |
| `helium` | `gemini-helium` | Google | `Gemini Helium <noreply@google.com>` |
| `hosted-opus` | `claude-opus-5-5` | Anthropic | `Claude Opus 5.5 <noreply@anthropic.com>` |
| `large4` | `mistral-large-4-0` | Mistral | `Mistral Large 4 <noreply@mistral.ai>` |
| `glm` | `zai-glm-5-3` | Z.ai | `GLM-5.3 <noreply@z.ai>` |
| `glm-flash` | `zai-glm-5-3-flash` | Z.ai | `GLM-5.3-Flash <noreply@z.ai>` |
| `deepseek` | `deepseek-v4-1-flash-1017` | DeepSeek | `DeepSeek V4.1 Flash <noreply@deepseek.com>` |
| `m5-flash` | `mistral-5-0-flash` | Mistral | `Mistral 5 Flash <noreply@mistral.ai>` |
| `m5-nano` | `mistral-5-0-nano` | Mistral | `Mistral 5 Nano <noreply@mistral.ai>` |
| `grok` (trial) | `grok-4.7` | xAI | `Grok 4.7 <noreply@x.ai>` |

The tool refuses every other model, also `claude-fable-5-2` (trailer `Claude Fable 5.2 <noreply@anthropic.com>`), and every effort that Section 3 does not list. If the owner wants one, the owner starts that thread. If T3 no longer lists a model above, tell the owner. Never guess a replacement ID.

## 2. Premium Routes and Plans

**Premium routes** are `opus`, `astra`, and `neon` at every effort in Section 3. Only they lead hard work and review high-risk changes, with the efforts that each row lists. Only a route in the `coordinator` row coordinates: `sol@high` may coordinate, but it is not a premium route.

Each plan has its own limits. The quota tool uses these quota targets, also for `caller`:

| Plan | Quota target | Routes |
|---|---|---|
| Claude | `claude` | `opus`, `sonnet`, `haiku` |
| Codex | `codex` | `astra`, `sol`, `terra` |
| Antigravity, Gemini pool | `antigravity:gemini` | `neon`, `helium` |
| Antigravity, Claude and GPT pool | `antigravity:claude-gpt` | `hosted-opus` |
| Mistral Vibe | `mistral-vibe` | `large4`, `glm`, `glm-flash`, `deepseek`, `m5-flash`, `m5-nano` |
| Grok | `cursor` | `grok` |

## 3. Routing Table

Every route in a row is good enough for that row. The quota tool [picks one of them](#starting-a-job) by plan. The order is only the last tie-breaker.

| Kind | Task | Routes |
|---|---|---|
| `coordinator` | Coordinator (main thread) | `opus@medium`, `sol@high`, `neon@medium` |
| `lead` | Task lead for standard work | `astra@medium` (provisional), `sonnet@high`, `helium@xhigh`, `m5-flash@max` (low-risk trial) |
| `hard-lead` | Task lead for architecture, hard debugging, concurrency, or risky refactors | `opus@medium`, `astra@medium`, `neon@high` |
| `build` | Builder: bounded code, small fixes, scripts, or tests | `m5-flash@max`, `glm@high`, `deepseek@high`, `grok@medium` (low-risk trial), `helium@medium`, `haiku@high` |
| `explore` | Codebase exploration or focused investigation | `m5-flash@high`, `deepseek@high`, `grok@medium`, `helium@medium` |
| `docs` | Technical writing, docs, README | `m5-flash@high`, `large4@medium`, `terra@medium`, `sonnet@medium` |
| `research` | Web or documentation research, long reports | `helium@xhigh`, `m5-flash@high` and `deepseek@high` (bounded topics), `grok@medium`, `sonnet@medium`, `sol@high` |
| `news` | Current news or X/social information | `grok@medium`, `sol@high` with web search |
| `bulk` | Bulk extraction, classification, simple text edits | `m5-nano@low`, `glm-flash@low`, `haiku@medium` |
| `visual` | Screenshots, UI, diagrams, visual checks | `terra@high`, `opus@medium`, `glm-flash@high` for documents and charts |
| `browser` | Browser or computer use | `terra@high`, `opus@medium` |
| `translate` | Non-English text or translation | `large4@high`, `sol@high`, `sonnet@medium` |
| `review` | Low-risk or normal main review | `sol@high`, `helium@xhigh`, `sonnet@high` |
| `hard-review` | High-risk, critical, or security main review | `astra@high`, `neon@high`, `opus@high` |
| `second` | Second opinion | `m5-flash@max`, `glm@high`, `deepseek@high`, `grok@medium` |
| `security-search` | Security search: find holes or leaks, read-only | `deepseek@high`, `grok@medium` |
| `security-verify` | Security check: try to disprove each finding, read-only | `sol@high`, `opus@high` |

`astra@medium` in `lead` is provisional until our own logs compare it with `sol@high`.

## 4. Scheduling and Delegation

### Roles

```text
Owner
  └─ Coordinator (main thread): plans, splits, launches, decides, reports
       ├─ Task lead A (own worktree): builds, gets reviews, fixes → one short report
       │    ├─ Builder (optional)
       │    └─ Reviewer (read-only, different maker)
       ├─ Task lead B (own worktree) …
       └─ Helper (read-only): research or exploration
```

- **Coordinator:** keeps the overview and stays small. It does not build large changes, read long logs, or manage review rounds. It gives research, on the web or through many files, to a sub-agent and gets back a short answer with sources. For a routine change that is quicker to make than to brief, it may act as the task lead itself, on a branch and with the same review; a coordinator that builds something itself starts nothing else on its own plan meanwhile.
  - When a [command](skills/README.md#commands) clearly fits, it may end its answer with one line, such as "This would be a good moment for `council`." It does so once for the same work, and never starts the command itself.
- **Task lead:** owns one task and one branch until a review says `APPROVE`. For bounded low- or normal-risk parts that a test can check (such as tests, scripts, or small fixes), it hands them to a `build` job by default unless doing it directly is quicker; it builds the rest itself. It [starts its own builder and reviewer](#starting-a-job).
- **Builder:** writes one bounded part, such as tests, scripts, or a small fix, in the lead's worktree. The lead edits nothing while the builder runs, then checks the result and commits it with the builder's trailer. That check is not the review, and the builder's maker counts as an author. One builder at a time.
- **Reviewer and helper:** read-only, one job each.
- **Depth limit:** builders and helpers never start agents. A reviewer may start read-only helpers for its own review, each with its own JOB line, and works without one that is refused. It checks their results itself and gives one verdict. [Section 6](#6-hard-rules) applies to them too.

Every change has a lead and a review. Read-only work needs only a helper.

### Starting a job

**The quota tool chooses plan and model at every start.** The coordinator asks it, and so does a lead for its own builder and reviewer. Nobody reserves a plan or compares numbers by hand.

1. **Write the JOB line** as the first line of the brief. The kinds are in [Section 3](#3-routing-table) and under [Councils](#councils).

   ```text
   JOB: lead; risk=normal
   JOB: review; risk=high; authors=Anthropic,Google; lead=Anthropic; base=<sha>; head=<sha>
   JOB: council-core; risk=normal; authors=OpenAI; seat=astra
   ```

   - `risk` is `low`, `normal`, `high`, `critical`, or `security`. **Work on a security hole always carries `risk=security`,** whatever the kind. A build of high risk or above is a `hard-lead` job.
   - `authors` names the makers of all models that wrote part of the change, or `none` if only a person did. For `security-verify` it names the makers that searched. Add `lead=<maker>` for every review of a change that had a task lead. Give `base` and `head` for every review of a commit: from them the tool adds missing makers and raises the risk itself.
   - State what is true, and never change it to get another route.
2. **Get the route.** Call `choose_route` with this line and your own quota target as `caller`. Or start with any route from the row: if it is the wrong one, the refusal names the right one.
3. **Start** with `delegate_task` and exactly the given provider, model, and option. Any route that the tool lists for the chosen plan is fine. Built-in sub-agents are refused, except Claude's page reader `web-fetch`, so exploration and research are `delegate_task` jobs too.

**A check runs before every start** ([in these tools](hooks/README.md)). After a refusal, nothing has started. The first row that fits counts:

| The refusal | What to do |
|---|---|
| Names a route (`Use providerInstanceId=…`) | Start again with exactly that route |
| Explains the JOB line or `FOLLOW-UP` | Correct the first line, truthfully |
| Old or missing data | Do what it says: one tiny `QUOTA-REFRESH` task, or for Claude the owner opens Usage → Limits. Then start again |
| A plan is full or too low, or no route is left | Coordinator: tell the owner what waits and until when, and try again when a child finishes. Lead: [report back](#when-a-lead-cannot-go-on) |
| The tool is missing, failed, or timed out | Try once more. Then start nothing, and ask the owner to repair it |

A refusal is final. Never look for a way around it, such as a shell command. Only the owner may run `t3-quota-mcp override <plan>`, which prefers that plan for one start. Ask for it if the owner wants another plan.

**A provider is down although its quota looks fine:** try once more at most, then report it, and the owner decides.

**The tool cannot see** a task that you do yourself, or whether a JOB or `FOLLOW-UP:` line is true. It refuses schedules and starts on another machine: ask the owner.

### Existing threads

- **Still working:** send your message or report normally.
- **Idle, and this continues its task,** such as a fix for a review finding: begin with `FOLLOW-UP: <that task>`. If its plan is too low, start a new job with the branch, the SHA, and the open findings. The old thread then changes nothing more on that branch. Only when no other plan is free, the check lets the follow-up through.
- **A new task or a new PR** needs a JOB line, normally with a new agent.
- **To stop a thread,** use T3's own stop, or a message with only the word `STOP`. That always works. With anything else in it, the message can be refused.

### Choosing a plan

This explains what the tool does. **It first removes** every route in the row that:

1. is on a plan that the [quota gate](#quota-gate) blocks, or whose data is missing or older than 60 minutes;
2. is on a plan that has no free slot, counting the caller (unless the caller is a waiting coordinator, a main thread started by the owner with no parent thread): one on `antigravity:claude-gpt`, three on `mistral-vibe` and `cursor`, and two on the other plans;
3. for reviews: comes from a maker that wrote any part of the change, or for a security check: did the search; for high-risk, critical, or security reviews, also the maker in `lead=`. Only for low or normal risk, and only if the plan of every other maker is confirmed as too low, it then offers an author's maker ([Section 5](#5-exact-sha-reviews)). If one is only full, or its data is old or missing, the review waits. Council seats are exempt from this step, because all makers take part and the skill decides whose approval counts;
4. may not see security holes, if `risk=security`, or is a low-risk trial route when `risk` is not `low`;
5. is an overflow route (`haiku`), unless nothing else in the row is left.

Outside councils, for low- or normal-risk reviews with `lead=` (where the lead's maker is not in `authors`), routes of the lead's maker are held back unless every independent plan of another maker in the row is too low or below −15 pace (a plan that is only full waits); when used, they always run in a new thread without history.

**Then it chooses** from what is left:

1. It takes the first of these groups that is not empty:
   1. plans with a `weekly_pace` of −15 or higher. The caller's own plan is in this group only if more than 50% of its 5-hour window is left, and its pace is above +20 or more than 5 points above the best other plan here;
   2. the caller's own plan, if its pace is −15 or higher;
   3. plans below −15.
2. Within that group only (never changing groups, blocking a plan, or changing the displayed real pace), each start on a plan after its current quota reading lowers its compared pace by 2 points, at most 6 (skipped for Mistral's hand-entered numbers or when the reading time is unknown). It finds the highest compared pace in the group; every plan within 3 points of it is a candidate.
3. Among the candidates, it takes the plan with the fewest new threads in the last seven days. If still equal, the row's order decides.

`weekly_pace` is weekly % left minus % of the week left. Positive means quota would go unused, negative means it runs out early. A plan without a pace counts as 0. For Mistral, the owner enters the numbers by hand.

### Councils

The owner starts a council with the [`council`](skills/council/SKILL.md) or [`council-opinion`](skills/council-opinion/SKILL.md) skill. A council uses **every** seat below, so pace does not decide. Each seat is its own job with `seat=<route name>`. All other limits still apply.

| Kind | Council | Seats, one per maker |
|---|---|---|
| `council-core` | Review (`council`), core seats | `opus@high`, `astra@high`, `neon@high` |
| `council-extra` | Review (`council`), extra seats | `m5-flash@high`, `glm@high`, `deepseek@high`, `grok@medium` |
| `opinion` | Opinion (`council-opinion`) | `opus@medium`, `sol@high`, `neon@medium`, `m5-flash@high`, `glm@high`, `deepseek@high`, `grok@medium` |

- **Refused seat:** if its plan is too low, leave the seat out and name it in the report. If its plan is full, it waits for a slot, and you tell the owner.
- **Missing core seat:** `hosted-opus@high` may replace `opus@high`, for low and normal risk only. The tool then names it for `seat=opus`. The other two have no stand-in. With two core seats left, continue only if at least one is from an [independent maker](skills/council/SKILL.md#council). Otherwise, or with only one, use a normal review (`JOB: review`).
- **Extra seats** have no stand-in, also `m5-flash` when the subject is [a security hole](#6-hard-rules), and the council goes on without a missing one. They never give the main review, whatever their verdict.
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
| Looking for security holes or leaks, checking such a finding, or fixing one | `security-check` |
| Backups, or adding, moving, or upgrading a service that stores data | `backup-restore` |
| `AGENTS.md`, a file directly in `.agents/`, or a skill | `writing-for-agents` |

- **At most two** guides per brief. If more match, take the two where a mistake would do the most damage. If none match, write "none".
- **Look at the work, not at words.** A text that only mentions Kubernetes needs no guide.
- **The coordinator or a lead that builds the change itself** uses the same table. A lead passes the guides from its own brief on to its builder and reviewer.
- **Guides are not extra rules for the review.** A reviewer uses them to know what to check. A finding still needs a real problem, not only a difference from the guide.
- **Not in the table:** `incident`, because the coordinator handles that directly with the owner, and `leaving-pr-comments`, because other skills name it when they need it.

### Quota gate

**Work starts only on a plan with more than 15% of its 5-hour window and more than 10% of its week left.** This holds for everyone, on any plan, and there is no "just this once".

| This is a start | This is not a start |
|---|---|
| A delegated task or a new thread | Going on with started work, even when its plan falls below the limit |
| A new task or a new PR for a thread that already exists | A follow-up of the task that already runs in that thread, such as a fix for a review finding |
| Each new task the coordinator does itself, however small | Reading, waiting, and stopping |

The check enforces this for every start it can see. **The coordinator also looks at its own plan** before each launch, once for all that start together, and before each task that it does itself. It calls `check_dispatch_eligibility` with `detail: true`. If its plan is in `blocked`, [Coordinator stop](#coordinator-stop) applies. For a task of its own, the plan must be in `can_start` with data at most 60 minutes old (`data_age_seconds`). Refresh older data as [above](#starting-a-job).

**Never stop, pause, or interrupt running work because of quota.** Never use `sleep` or a timer to wait for quota.

### Coordinator stop

The last 15% (5-hour) and 10% (weekly) belong to the owner's small questions and urgent work. This is a soft stop: work that has started may run below the limit, and nothing is interrupted.

When the **main coordinator's own** plan appears in `blocked`, the coordinator:

1. Starts no new task on any plan, including small fixes of its own. Running leads finish their task, including its reviews.
2. Writes a [handoff file](publishing.md#handoff-file) right away. This stop counts as the owner's request for it. The file lists every running child, and under each lead the builders and reviewers it started. If any child is still running, it tells the owner the file name and what it is waiting for, and ends its turn. Otherwise it goes straight to step 4.
3. Adds each result to the file when T3 wakes it, and does no other work on it. It stays stopped, even if its plan becomes eligible again, unless the owner tells it to continue.
4. Once every child has reported, gives the owner a prompt for a new thread. It names the actual handoff file and the route that `choose_route` gives for `JOB: coordinator; risk=normal`. If there is none, it says which plan is free first, and when.

**Only one coordinator works at a time.** The new coordinator starts from the finished file, and the two threads never message each other.

**If the old coordinator cannot finish this,** for example because its plan is empty, the owner can start the new thread early with the same file. Before it opens or waits for any listed child, the new coordinator checks two things in T3's own data, not in the file. `t3_thread_list` with `includeSubagents: true` (all pages) shows each thread's project, `parentThreadId`, and who started it (`createdBy`).

- **The old coordinator** is the one thread in this project that the owner started and that is the parent of all children the file lists as launched directly. Tell the owner its title and wait for a yes, because a wrong file can point to another thread. If no single thread fits, ask which one it is.
- **Each child** is in this project too, and its parent is the old coordinator, or a lead whose own parent is the old coordinator.

If any of this cannot be confirmed, it leaves that thread alone and asks the owner. Otherwise it reads each missing result with `t3_thread_read`. If a child or its reviewer is still running, it waits with `t3_thread_wait` and `untilDelegatedWorkSettled: true`, and launches nothing until all have finished. It never edits the handoff file, and the old coordinator does nothing more than step 3 allows.

Also offer a fresh thread after each milestone, or once the thread passes about 150,000 tokens. Every wake-up rereads the whole thread and burns quota.

### When a lead cannot go on

A lead whose own plan is too low still finishes its task. If its builder or reviewer cannot start, it commits, ends its turn, and reports the SHA, what did not run (`Review: NOT RUN`), why, and when a plan is free again (or "unknown"). The coordinator then starts the review when it can, or continues the lead with `FOLLOW-UP:`.

### Launching

1. **Plan and get approval** as `AGENTS.md` requires. The plan lists:
   - each job with its kind, risk, and isolation: the lead, its `build` job by default for normal work (so the lead can hand off bounded testable parts), and its reviews. Add the route that `choose_route` names now, as a preview. The OK covers whichever route the tool names at the start;
   - what must wait for what, and which plans are blocked until when.
2. **Launch everything that is ready together, name the plan of each start in your normal answer, and end the turn.** The tool keeps the log. T3 wakes the coordinator when a child finishes. Do not poll.
3. **Keep wake-ups short:** record the result, launch what it unblocks, and end the turn. Tell the owner when a task is done or needs a decision.
4. **Isolate writes:** `isolation: "worktree"` for leads, `isolation: "shared"` for everyone else. A lead's children then see the lead's worktree. Each branch and each file has one writer at a time, including shared docs. The lead edits nothing while a reviewer runs.
5. **Write a complete brief.** Children see none of the chat. Leave out secrets and personal data. The JOB line stays the first line.
   - The `Approved by the owner:` line quotes the approved plan and never lists more than the owner approved. A lead may launch only the builders and reviewers that it lists. In `strict` mode it reports back before each launch, and the coordinator asks the owner.
   - Name the off-limits paths from `AGENTS.md` Sections 1 and 9, files that belong to sibling tasks, and the allowed commands, including `make check` for changes.

   ~~~text
   JOB: <kind>; risk=<risk><; more fields for reviews and councils>
   Role: <task lead | builder | reviewer | helper>. <Leads: "You are expressly assigned the task-lead role.">
   Mode: <normal | strict | full-auto>
   Approved by the owner: <plan or issue, and the exact jobs and steps it covers>
   Still needs the owner's OK: <live setup, tool configuration, gated container runs, push, or "everything outside the line above">
   Goal:
   Branch / base commit:
   Files to read/edit:
   Guides to open first: <up to two paths from "Guides for a task", such as .agents/skills/podman/SKILL.md, or "none">
   Do not touch: <restrictions from AGENTS.md and this task>
   Allowed commands and approval gates:
   Builders and reviewers you may start (kind and risk): <leads only>
   Commit trailer: Co-Authored-By: <exact string from Section 1>
   How to verify:
   Report: at most 15 lines. Commit SHA, what changed, review verdict and reviewer, checks run, checks NOT RUN, open decisions. No logs.
   ~~~

6. **Diagnose failures.** Find the likely cause. Retry once if there is a concrete reason it can work, or use another route that the tool offers for the job. After a second failure, stop and report to the coordinator, who needs a stated reason for any further attempt. After three review rounds without `APPROVE`, the lead stops and reports. A [council](skills/council/SKILL.md) has its own limit.
7. **Runtime mode:** leave `runtimeMode` at its default unless the owner says otherwise. If a child stalls, check for a pending approval.
8. **Separate threads:** use `t3_thread_launch` only when the owner asks for one. All others are sub-agents (`delegate_task`).

## 5. Exact-SHA Reviews

- **Select by risk and maker.** `AGENTS.md` Section 7 defines the risk levels. For `JOB: review`, the tool takes the row `hard-review` if the risk is high or above. **Critical and security changes** also need a `JOB: second`.
- **Establish independence.** The reviewer's maker must differ from the maker of every model that wrote part of the change, regardless of hosting. The [catalog](#1-model-catalog) names the makers. Include `lead=<maker>` for every review of a change that had a task lead. If the lead wrote no code, its maker is never offered for high-risk, critical, or security reviews (a [council](skills/council/SKILL.md) seats it, but does not count its approval as the independent one); for low or normal risk it is offered only in a fresh session when every other maker's plan is too low or below −15 pace (not merely full). For low or normal risk only, if the tool offers the author's maker because no other can review, use a fresh session with zero chat history and document why; high-risk, critical, and security reviews wait. Never show the second opinion the first reviewer's findings.
- **Review one exact commit.** The first round is a full review that lists every problem it finds without stopping at the first blocker. Put all fixes of a round in one commit. Later rounds may be fix reviews, but a high-risk, critical, or security change needs a full review of the final SHA by a fresh session to get `APPROVE`; a small fix may skip the fix review and go straight to that fresh full review. Name the scope and the starting SHA in the brief. For a fix review, continue the same reviewer thread with `FOLLOW-UP:`, because it already knows the change. If that is refused, start another reviewer. Freeze the branch or review an immutable SHA. Any change starts a new round.
- **Report and close findings** in the `AGENTS.md` format. `APPROVE` requires zero blocking findings.
- **Main reviews** come only from the rows `review` and `hard-review`, or from the core seats of a council.

## 6. Hard Rules

These apply before plans, pace, or retries. The tool enforces only a part of them.

- **Irreversible or external actions** (pushes, PRs or issues, deploys, payments, emails, production data, deleting unmerged resources) need explicit owner approval under `AGENTS.md`. Only the coordinator performs them, and only on a premium route from Section 2 or on `sol@high` when it coordinates. Leads, builders, reviewers, and helpers never do. If the coordinator is not on one of those routes, or has reached the coordinator stop, it pauses and gives the owner the exact action, the reviewed SHA, and the open gates.
- **Vibe work stays bounded and easy to check.** No long autonomous runs, browser or computer use, external actions, or task-lead role, except the low-risk `m5-flash@max` trial below. Its routes may be builders, helpers, or second reviewers.
- **Grok is read-only,** except the low-risk `grok@medium` build trial below. It may do current information, exploration, research, security search, and second opinions on trial. No main reviews, browser, or computer use. Use it only through the owner's Cursor account, where Privacy Mode is on and training is off, never through an API key.
- **Trials (`risk=low` only, enforced by the tool):** `m5-flash@max` may lead up to 8 tasks (each at most 3 files and 150 changed lines); `grok@medium` may build up to 8 parts (each at most 2 files and 100 changed lines). Never for agent rules, CI, dependencies, or security. Main reviews stay with the review rows. Each trial stops at the third failure (takeover by another model, more than two review rounds, a false claim about tests, or a crossed boundary). Name every trial task and its result in the task report so the owner can count.
- **Helium output needs evidence.** For code changes, require tests that would fail without the change. For research and exploration, require sources or `file:line` references, and spot-check them. Do not accept its own claim of success.
- **Data:** secrets, and permanent personal or customer data, go to no cloud model, on any route. `m5-flash` and `m5-nano` also get no security hole that is not fixed yet, because Mistral may train on what they see. Give them no task, file, or branch about one.

## 7. Periodic Benchmark Reference

For changing the tables, not for daily routing. Checked 2026-12-22, or as noted. API prices only hint at how fast a subscription drains.

**[CursorBench 4.1](https://cursor.com/cursorbench)** (score, cost per task):

| Route | Score | Cost | Route | Score | Cost |
|---|---|---|---|---|---|
| `neon@high` | 63.7% | $6.54 | `sonnet@high` | 53.7% | $1.57 |
| `astra@high` | 62.1% | $4.27 | `sol@high` | 53.0% | $1.06 |
| `opus@high` | 61.0% | $3.25 | `sonnet@medium` | 51.1% | $0.92 |
| `opus@medium` | 58.6% | $2.56 | `terra@high` | 46.7% | $0.55 |
| `neon@medium` | 57.7% | $3.07 | `helium@medium` | 45.3% | $0.78 |
| `helium@xhigh` | 57.4% | $2.01 | `grok@medium` | 42.5% | $5.52 |
| `astra@medium` | 56.5% | $1.86 | `haiku@high` / `haiku@medium` | 37.5% / 34.2% | $0.31 / $0.17 |
| `hosted-opus@high` | 54.5% | $3.87 | | | |

The benchmark has no Mistral, GLM, or DeepSeek rows. Small differences may be noise.

**Artificial Analysis Intelligence Index v5.1:** Opus 5.6 medium 59 / high 61, Sonnet 5.6 medium 49 / high 54 ([source](https://artificialanalysis.ai/providers/anthropic)). Helium 55 at `xhigh` ([source](https://antigravity.google/blog/gemini-helium-in-google-antigravity/)). v5.1.1 on 2026-12-24 (corrected 2026-12-26): DeepSeek 1017 (our version) 31 at max (40 belongs to version 1214), `m5-flash` 37 at max, `m5-nano` 34 at max, Haiku 34 at max (we use `high` 26 and `medium` 22), Grok 34 at `xhigh`, Large 4 24.

**Artificial Analysis Coding Agent Index v2.1** on 2026-12-25. Each score includes the agent tool it ran in, so compare them with care:

| Model | Score | Ran in |
|---|---|---|
| Helium `xhigh` | 50 | Antigravity |
| DeepSeek V4.1 Flash 1214 `max`, newer than our 1017 | 49 | DeepSeek's own tool |
| `m5-flash@max` | 47, was 43 | Vibe ([source](https://artificialanalysis.ai/agents/coding-agents/mistral-vibe)) |
| `m5-nano`, effort unknown | 42, was 31 | Vibe, as Mistral reports it |
| Large 4 `high` | 41 | Vibe, probably before its update |
| GLM-5.3 `max` | 40 | OpenCode ([source](https://artificialanalysis.ai/agents/coding-agents/comparisons)) |

Both Mistral 5 scores rose with a Vibe update on 2026-12-24, not with new models ([report](https://i10x.ai/news/mistral-vibe-harness-update-boosts-mistral-5-nano-11-points), also for the rows without a source). No score was found for `m5-flash@high`.

**[Cyber Index v1](https://artificialanalysis.ai/evaluations/artificial-analysis-cyber-index)** on 2026-12-24: DeepSeek and Grok lead in finding holes, the GPT models in judging a finding.

**Recheck** when T3 lists a new model, and at least monthly.
