---
name: wrap-up
description: End-of-session check for the Apptrol repository. Use when the owner asks whether everything is done, saved or remembered before stopping for the day (e.g. "is everything done?", "wrap up", "/wrap-up", "$wrap-up"). Do not use in the middle of a task.
---

# Wrap-up: is everything done?

The owner asks this at the end of a session. Check every point below, then give one short
report: a line per point, `✓` when it is in order, `→` with what is open. Change nothing
that needs the owner's OK without asking first (AGENTS.md › Publish): pushing, opening
or merging a PR, deleting any branch AGENTS.md › Clean up does not cover, creating
issues.

## 1. Other agents first

- Tasks delegated to another agent that are still running (in T3 Code: `task_status`,
  `t3_thread_list`), and the branches and worktrees they use. Name each one and what it
  is waiting for; don't stop it unasked. Nothing an active agent uses is cleaned up in
  point 2, even when its PR is merged.

## 2. Code

```bash
git status --short --branch                      # uncommitted changes, unpushed commits
git fetch --prune origin
git branch --list -vv                            # local branches; "gone" = deleted on GitHub (not proof of a merge)
git worktree list                                # .worktrees/, .claude/worktrees/, ~/.t3/worktrees/apptrol/
```

- Uncommitted or unpushed work: say on which branch, and ask what should happen to it.
- A merged branch of your own task: clean it up as
  AGENTS.md › Clean up says (its checks, `-D`, and what to
  do in a worktree). Any other branch: name it in the report and ask.
- The main checkout should end on `main`, equal to `origin/main`, unless another agent
  is working in it: then leave it as it is.

## 3. GitHub

```bash
gh pr list                                       # open PRs: draft, CI, review, merge?
gh run list --branch main --limit 3              # CI on main
gh issue list --state all --search "created:$(date +%F)"   # issues opened today
git tag --sort=-creatordate | head -3            # releases and candidates
```

- An open PR: say what it waits for (the review, CI, the owner's merge).
- A tagged candidate without a
  [passed](../../../docs/testing/how-to-run-release-tests.md#what-passed-means) run record
  in `docs/testing/runs/` on `origin/main`: the test run is still open.

## 4. Rules & Hygiene

- **Rules for every agent** belong in `AGENTS.md`, in the repository, never in tool-local notes or auto-memory (AGENTS.md › Instruction & Memory Hygiene). A new rule from today that is not there yet: suggest the PR.
- **Automatic agent memory is OFF** (AGENTS.md › Instruction & Memory Hygiene). Do not read or write tool-local memory directories outside the repository and its worktrees (AGENTS.md › Boundaries).
- Nothing private in the repository (AGENTS.md › Boundaries).

## 5. Handover

- The state of open work goes where every agent finds it (AGENTS.md › Start): git, its PR, its issue, or a handoff file in `.tmp/handoffs/`, written only when the owner asks or at a coordinator stop (AGENTS.md › Done Report & Thread Handoffs). If an open item has none of these, suggest one (ask before opening a PR or an issue).

## The report

```text
✓ Agents    nothing running
✓ Code      main clean, equal to origin/main; no other branches or worktrees
✓ GitHub    no open PRs; CI on main green; v0.2.2 released
✓ Hygiene   no new rule missing from AGENTS.md; no private data or stale handoffs
→ Next      0.3.0: an ADR for #86 first
```
