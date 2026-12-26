---
name: council
description: Review a change with models from every available maker, and fix it until the three strongest agree. Use when the owner says "council" about code, docs, a branch, or a PR. For a question or decision without a change to review, use council-opinion.
---

# Council

Independent reviewers check one exact commit. You fix what is real and repeat until they are satisfied.

- **Core seats:** three premium models from three makers. They review in every round, and only their verdicts can approve.
- **Extra seats:** one model from every other available maker. They are there for a different view, not a better one. They cannot approve, but a confirmed finding from them counts like any other.

**Independent maker** means here: a maker that wrote no part of the change. For a high-risk, critical, or security change it is also not the maker of the task lead, even if the lead wrote no code. A core seat whose maker is not independent still reviews, but its approval does not count as the independent one.

The owner's request approves these launches and the local fix commits. Run this only as the coordinator. If a task lead built the change, it keeps its branch: it commits, reports the SHA, and ends its turn. Whenever this skill says to fix something, the coordinator sends the lead those confirmed fixes and improvements as a `FOLLOW-UP:`. If that is refused, [routing: Existing threads](../../../.agents/routing.md#existing-threads) says who makes them. The lead makes them, runs `make check`, commits, and reports the new SHA and the check results. It launches no reviewers itself.

## Prepare

1. Handle known findings, run `make check`, and commit. Skip fixes to code that is about to be replaced.
2. Set the risk level under `AGENTS.md` Section 7.
3. Seat one route per maker as [routing: Councils](../../../.agents/routing.md#councils) describes. Tell the owner which seats run and which are missing.

The owner can change the size: "council, only the big three" leaves out the extra seats, and "council, everyone every round" keeps them all in every round.

## Each round

1. In round 1, launch the seats together with `delegate_task` (a seat without a free slot follows as soon as it can): `role: "review"`, `isolation: "shared"`, fresh sessions, the same brief. The JOB line is `JOB: council-core; risk=<risk>; authors=<makers>[; lead=<maker>]; base=<sha>; head=<sha>; seat=<route name>`, with `council-extra` for an extra seat. Add `lead=<maker>` if the change had a task lead. The quota tool names the route of each seat. It also seats the lead's maker, so you apply the rule for the [independent maker](#council) yourself. Later rounds [continue those sessions](#next-rounds). Then end your turn. Do not edit until every seat has reported.
2. Use the brief template in `routing.md` and add:
   - the exact SHA, the scope with its starting SHA, and the risk level
   - how to read that SHA, if it [is not checked out](#a-change-in-another-worktree) in your checkout
   - the intent in one or two sentences, and what is out of scope
   - "Read-only. Do not start agents. Read the surrounding code. List every problem you find in this round; do not stop at the first blocker. Report real bugs, broken callers, rule violations, and mismatches with the intent. Name code or tests that are not needed. Ask for a new test only if you can name the realistic failure it would catch."
   - the review output format from `AGENTS.md` Section 7, and the [score](#scores) table with "Add the line `Score: <n>/10`, and name the one change that would raise it most, or `none`."
3. Never tell a seat what another seat found or answered. The only exceptions are the two checks by a core seat described below.
4. Check every finding against the files yourself, above all those that only one seat reports. Merge duplicates and note who found what.
5. Record every rejected or deferred finding with its reason. Never reject a blocking finding on your own: follow [Disputed findings](#disputed-findings).
6. If the council is not done and [another round](#how-many-rounds) is allowed, fix the confirmed findings and the improvements that count for the [next round](#how-many-rounds) with the smallest change, run `make check`, and commit. Otherwise change nothing, so that the branch stays on the reviewed commit.

### A change in another worktree

Seats open your checkout. If the change is on a lead's branch in its own worktree, that checkout holds other files. Every brief and message to a seat, also for the fresh full review, must then say:

- `<sha>` is not checked out here. Read the change with `git diff <base> <sha>`, and whole files with `git show <sha>:<path>`. Do not switch branches. (`<base>` is the starting SHA of the scope: for a fix review, the last SHA that this seat reviewed.)
- Do not run `make check` here, because it would test other files. Report it as `NOT RUN`, and add the lead's result for `<sha>`: `<result>`.

Check findings against `<sha>` in the same way yourself. The branch stays frozen until every seat has reported.

### Next rounds

Continue the same seats with `t3_thread_send` for a fix review. The message begins with `FOLLOW-UP: council review of <branch>`. A seat that is refused because its plan is too low is [missing](../../../.agents/routing.md#councils) in this round. Send each seat only its own open findings, your evidence, and the new SHA. All core seats return. An extra seat returns only to check the fix of its own confirmed finding. If a seat with a confirmed blocking finding cannot return, ask a core seat from an independent maker to check that fix, without saying who found the problem. If there is none, ask the owner.

### Disputed findings

Do this when you think that a blocking finding is wrong. It does not count as a round, and the SHA stays the same.

- **From an extra seat:** let a core seat from an independent maker decide. If there is none, ask the owner. After that seat has reported its own round, ask it whether the problem is real, without saying who found it or what you think.
- **From a core seat or the fresh full review:** send that seat your evidence once with `t3_thread_send`, and ask it to withdraw or keep the finding and to repeat its verdict and score for the same SHA. If it withdraws the finding, record it as rejected and use the new verdict. If it keeps it, ask the owner to decide. If the owner rejects the finding, record that decision. The seat then no longer holds up the council, but its verdict is not an `APPROVE`. A [fresh full review](#fresh-full-review) may then be needed.

Settle disputes before you fix anything else from that round.

### Fresh full review

Two cases need one more step, once everything else under [Finish](#finish) is true:

- A high-risk, critical, or security change got a new commit after round 1.
- No core seat from an independent maker says `APPROVE` for the final SHA, for example because the owner rejected its finding.

Launch a new session for a full review of the final SHA, as a `JOB: review` with the risk, authors, `lead=<maker>` (if there was a task lead), and commits. It must come from an independent maker, so do not use the tool's exception for an author's maker here. This does not count as a round. Settle its disputed findings first, then:

- **It says `APPROVE`:** the step is done.
- **It has a confirmed blocking finding:** fix it, and let every core seat check the new SHA in a fix review, which does not count as a round either. If that leaves no blocking finding open, launch a second fresh full review if one of the two cases still applies.
- **The owner rejected its finding:** launch a second fresh full review of the same SHA.

Run at most two. Ask the owner if the second one does not end with `APPROVE`, if the fix review finds something blocking, or if no such route is available.

## Scores

Every seat scores the whole change in every round:

| Score | Meaning |
|---|---|
| 10 | Nothing worth changing |
| 8–9 | Good. Only small notes |
| 6–7 | Works, but one named improvement is worth making before the merge |
| 4–5 | At least one blocking finding |
| 1–3 | The approach is wrong |

- **The target is 8 from every core seat.** "council 9" sets it to 9.
- **The verdict decides, not the score.** With an open blocking finding, a high score changes nothing.
- **A low score needs a reason.** Without a named improvement that you can confirm, record the score and go on.
- **Compare a seat only with itself.** Models judge differently, so never average scores. Extra seats' scores are shown, but do not have to reach the target.
- Never invent a score or ask a seat to raise it. Write `no score` if a seat gives none.

## How many rounds

**At most five.** Stop as soon as the council is done. The owner can name another limit, such as "council, up to 7 rounds".

- **Rounds 2 and 3** run only for a confirmed blocking finding, or for a confirmed improvement that a core seat below the target named.
- **Round 4 and later** run only for a confirmed blocking finding. Record other improvements as deferred.

## Finish

The council is done when all of this is true for one exact SHA:

- No blocking finding is open, and every other finding has a recorded outcome.
- Every core seat that takes part in the last round says `APPROVE`, or `FIX VERIFIED` where Section 7 asks for that. The only exception is a seat whose remaining blocking findings [the owner rejected](#disputed-findings).
- Every core seat reaches the target score, or named no improvement that you could confirm, or its improvement is recorded as rejected, or as deferred with a reason. A missing score does not hold up the council.
- At least one `APPROVE` comes from a core seat or the fresh full review, from an independent maker.
- For a high-risk, critical, or security change that got a new commit after round 1, that `APPROVE` comes from the fresh full review.

Critical and security changes also need the second opinion from Section 7. A council seat, also an extra one, counts as one only if it is independent, has reviewed the final SHA, and comes from another maker than the main `APPROVE`. Otherwise get a separate second opinion with `JOB: second`.

**Stop and ask the owner** when the last round ends without agreement, when two rounds in a row bring no new confirmed finding but the core seats still disagree, when a core seat or the fresh full review keeps a [disputed finding](#disputed-findings), or when fixes make the change clearly larger. Reaching the limit is not approval. A council never pushes.

## Report

Give the final SHA, what was fixed, what was rejected and why, and which confirmed findings only an extra seat saw. Add this table, also to the evidence block when a PR is opened or updated:

```markdown
## Council review

| Seat | Round 1 | Round 2 |
|---|---|---|
| <core route> | CHANGES, 2 blocking, 5/10 | APPROVE, 9/10 |
| <extra route> | APPROVE, 8/10 | not needed |
```
