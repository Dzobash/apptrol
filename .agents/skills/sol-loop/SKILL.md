---
name: sol-loop
description: Have one independent reviewer check a change in a loop until it is approved. Use when the owner says "sol loop" or "review loop".
---

# Sol Loop

One reviewer, one exact commit per round, small fixes. This is the review that `AGENTS.md` Section 7 requires, so its final `APPROVE` counts for a push.

The owner's request approves these launches and the local fix commits. Run this only as the coordinator, or as a task lead whose brief lists the reviewer.

## Reviewer

1. Set the risk level under `AGENTS.md` Section 7.
2. **The quota tool picks the reviewer,** Sol or another model, for `JOB: review; risk=<risk>; authors=<makers>[; lead=<maker>]; base=<sha>; head=<sha>`. Follow [routing: Starting a job](../../../.agents/routing.md#starting-a-job), and say which model reviews.
3. If the owner names a model, start with that one. If the tool refuses it, give the reason. The owner then decides: take the tool's choice, or run the owner-only `t3-quota-mcp override <plan>`. That works only if the model is in the row for this review.

Critical and security changes also need the second opinion from Section 7, a `JOB: second`.

## Round 1

1. Check `git status`. Keep unrelated changes out, and ask if they overlap.
2. Run `make check` and commit.
3. Launch the reviewer with `delegate_task`: `role: "review"`, `isolation: "shared"`. Use the brief template in `routing.md`, with the JOB line first, and add:
   - the exact SHA, and the base SHA for a full review
   - the intent in one or two sentences, and what is out of scope
   - "Read-only. Do not start agents. Read the surrounding code. List every problem you find in this round; do not stop at the first blocker. Find real bugs, broken callers, rule violations, and mismatches with the intent. Skip style unless it hides a bug. Name code or tests that are not needed. Ask for a new test only if you can name the realistic failure it would catch."
   - the review output format from `AGENTS.md` Section 7
4. End your turn. Change nothing on the branch while the review runs.

## Handle findings

Check each finding against the code yourself.

- **Correct:** make the smallest fix, and prove it. Prefer removing or narrowing code over adding helpers or options.
- **Wrong:** answer with evidence, such as `file:line` or command output. A blocking finding stays open until the reviewer withdraws it or the owner decides.
- **Non-blocking:** fix, reject, or defer it, and record the reason.

Make all fixes of a round, run `make check`, then put them in one commit. Every new commit needs another round.

## Next rounds

Continue the same reviewer with `t3_thread_send`. The message begins with `FOLLOW-UP: review of <branch>`. If it is refused, start another reviewer with a JOB line. Send the new SHA, what you fixed, and what you dispute. Ask for a fix review. For a high-risk, critical, or security change, a small fix may skip the fix review and go straight to the full review by a fresh session; otherwise a fresh session does that full review after `FIX VERIFIED` (`AGENTS.md` Section 7).

## Finish

- **Approved:** report the SHA, the rounds, the reviewer route, what changed, the rejected findings, and the checks run and `NOT RUN`.
- **Not approved after three rounds, or the change grows clearly:** stop. Give both sides in two or three lines each, and let the owner decide.

This skill never pushes.
