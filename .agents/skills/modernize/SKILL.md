---
name: modernize
description: Bring an old pull request or branch up to date, or show that it is no longer needed. Use when the owner says "modernize" or asks to update or rebase an old PR.
---

# Modernize

Update the idea, not only the branch. A clean merge does not prove that the change still belongs.

The owner's request allows local work on this branch: merging `origin/main` into it, fixing what that breaks, and launching the local review. It also allows one task lead in its own worktree if the current checkout is dirty or in use. Pushing follows `AGENTS.md` Section 8 and [publishing](../../../.agents/publishing.md). Closing, retargeting, and comments need the owner's OK.

**No rebase of pushed commits.** `AGENTS.md` forbids rewriting pushed history, and the owner's squash merge gives a clean history anyway. If the owner asked for a rebase, say this in one line and merge instead.

## Check the intent

If the checkout is dirty or in use, do not switch branches there. Launch a task lead with `isolation: "worktree"`, as `routing.md` describes. Otherwise continue here. Fetch, and note the PR's head SHA. Read its goal, reviews, and full diff, and what changed on `main` since the branch started:

- Is the problem already solved or replaced?
- Did the interfaces, data formats, or responsibilities change?
- Was the touched code removed, moved, or simplified on purpose?
- Would this bring back old behaviour, or create a second way to do the same thing?

## Decide

- **MODERNIZE:** the goal and the design still fit. Merge `origin/main`, and resolve conflicts so that both the intent and the newer rules hold. Compare the final diff with the old one, run `make check`, and get a local review of the new commit.
- **REWORK:** the goal still holds, but the design no longer fits. Describe the smallest rewrite and stop.
- **CLOSE:** it is solved, obsolete, or not worth its cost. Give the evidence and stop.

## Report

Start with `MODERNIZE`, `REWORK`, or `CLOSE` and the reason. Then give the PR link, what changed on `main` that matters, the new SHA, the review and checks, whether it was pushed, and the decision that is left for the owner.
