---
name: catch-up
description: Summarize an old thread or piece of work so the owner can continue quickly, and find out if it is still needed. Use when the owner says "catch up" or "catch me up".
---

# Catch Up

Bring the owner back into old work with little reading. This skill is read-only until the owner decides.

## Check if it is still needed

Do the start checks from `AGENTS.md` Section 3. Then compare this thread's work with the live state of `origin/main` and GitHub:

- Is its PR merged or closed?
- Does the problem still exist?
- Is there newer work that solves it?
- Is it still worth the owner's time?

Look at other threads only if the owner names them. Open a handoff file only if the owner names its exact path.

Say **DROP** only when the evidence is clear. If it is close, say **CONTINUE**.

## Answer

Make it readable in 15 seconds, without commit lists:

- **What this is:** one sentence on the problem and why it still matters
- **Where it stands:** what is built, the PR link, and the review and CI state
- **What is left:** one to three points
- **Next step:** one action or decision, with your recommendation first

For **CONTINUE**, say if `main` changed something this work depends on. Offer `modernize` if so.

For **DROP**, give the evidence and list exactly what you would clean up: PRs and issues to close, the branch and worktree, and processes this thread started. Then wait for the owner's OK.

## Clean up after the OK

- Close only what this project's agents opened and the owner approved. Never close someone else's PR. If a newer PR replaces this one, keep the shared issue open until that PR is merged.
- Stop processes only by the task ID or handle this thread recorded, never by name or port.
- Leave files with uncommitted changes and everything you did not create.
- Call `unwatch_pull_request` if you watch the PR.
- Settle the thread with `t3_thread_organize` as the last step, only if the owner approved it and everything else worked. Otherwise name the blocker.
