---
name: sol-loop
description: Have one independent reviewer check a change in a loop until it is approved. Use when the owner says "sol loop" or "review loop".
---

# Sol Loop

One reviewer, one exact commit per round, small fixes. This is the review that `AGENTS.md` Section 7 requires, so its final `APPROVE` counts for a push.

The owner's request approves these launches and the local fix commits. Run this only as the coordinator, or as a task lead whose brief lists the reviewer.

## Reviewer

1. Set the risk level under `AGENTS.md` Section 7.
2. **A task lead, or another skill, uses the reviewer reserved in the brief or plan.** If that plan is blocked or failing, a lead reports back as [routing: Coordinator stop](../../../.agents/routing.md#coordinator-stop) describes. It never picks another plan.
3. **When the owner says "sol loop" or "review loop",** the coordinator uses `sol@high` for low or normal risk and `sol@max` for high risk and above. Codex must pass the quota gate and have a free slot.
4. If Sol is not possible, or an OpenAI model wrote any part of the change, the coordinator picks from the matching review row in [`routing.md`](../../../.agents/routing.md#3-routing-table) in the normal way and says so. The maker must differ from every author's maker.
5. A model that the owner names wins, if it passes the same rules. If it does not, explain why and ask.

Critical and security changes also need the second opinion from Section 7.

## Round 1

1. Check `git status`. Keep unrelated changes out, and ask if they overlap.
2. Run `make check` and commit.
3. Launch the reviewer with `delegate_task`: `role: "review"`, `isolation: "shared"`. Use the brief template in `routing.md` and add:
   - the exact SHA, and the base SHA for a full review
   - the intent in one or two sentences, and what is out of scope
   - "Read-only. Do not start agents. Read the surrounding code. Find real bugs, broken callers, rule violations, and mismatches with the intent. Skip style unless it hides a bug. Name code or tests that are not needed. Ask for a new test only if you can name the realistic failure it would catch."
   - the review output format from `AGENTS.md` Section 7
4. End your turn. Change nothing on the branch while the review runs.

## Handle findings

Check each finding against the code yourself.

- **Correct:** make the smallest fix, and prove it. Prefer removing or narrowing code over adding helpers or options.
- **Wrong:** answer with evidence, such as `file:line` or command output. A blocking finding stays open until the reviewer withdraws it or the owner decides.
- **Non-blocking:** fix, reject, or defer it, and record the reason.

Run `make check` and commit. Every new commit needs another round.

## Next rounds

Check the [quota gate](../../../.agents/routing.md#quota-gate), then continue the same reviewer with `t3_thread_send`. If its plan is too low, do what the gate says. Send the new SHA, what you fixed, and what you dispute. Ask for a fix review. For a high-risk, critical, or security change, a fresh session then does the full review that can give `APPROVE`.

## Finish

- **Approved:** report the SHA, the rounds, the reviewer route, what changed, the rejected findings, and the checks run and `NOT RUN`.
- **Not approved after three rounds, or the change grows clearly:** stop. Give both sides in two or three lines each, and let the owner decide.

This skill never pushes.
