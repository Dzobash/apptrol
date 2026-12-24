# Publish, Ready, Clean Up, and Handoffs

Part of the rules in [`AGENTS.md`](../AGENTS.md), Section 8. That section says what needs the owner's OK. This file says how to do it.

## Before a push

- **Review:** the exact commit has a local `APPROVE` ([`AGENTS.md` Section 7](../AGENTS.md#7-review)).
- **Conflicts:** run `git fetch origin`, then compare `git diff --name-only origin/main...HEAD` with `git diff --name-only HEAD...origin/main`. Merge `origin/main` (`git pull --no-rebase --no-commit origin main`) only when overlapping changes conflict. Commit the merge with its `Co-Authored-By:` line, and run a local review round on it before you push.

## Pull request

- **Open it as a draft** with `gh pr create --draft`. Fill out `.github/pull_request_template.md` if it exists.
- **Include the local review block:** the exact SHA, the reviewer model and route, the `APPROVE` verdict, the checks that ran, and those `NOT RUN`. Update it whenever a newer reviewed commit is pushed. An unchanged SHA needs no new review just because it was pushed.
- **If `gh pr edit` fails silently,** use `gh api -X PATCH repos/<owner>/<repo>/pulls/<n> -F body=@<file>` with the owner's approval, and read the result back.

## CI

- **Check that it started:** run `gh pr checks <n> --required` after the push. All required checks must appear before you start a background watch. If some are missing, look for `CONFLICTING` or `UNKNOWN` in `gh pr view <n> --json mergeable`.
- **Never wait without a limit.** If you end a turn while CI is pending, give the owner a time 30 minutes ahead: `"Required checks pending at 14:10; if no update by 14:40, ask me to check"`.

## Ready

Before `gh pr ready <n>`:

- The current HEAD SHA has a clean local `APPROVE` recorded in the PR description.
- All required CI checks are green on that SHA (`AGENTS.md` Section 9, `CONTRIBUTING.md`).
- `mergeable` is `MERGEABLE`, and the PR explains every failing check that is not required.
- All blocking findings are resolved, and every non-blocking finding has a recorded result ([`AGENTS.md` Section 7](../AGENTS.md#7-review)).
- **If the PR touches rules** (`AGENTS.md`, `.agents/*.md`, `CONTRIBUTING.md`, skills, or tool settings), read the whole resulting file again on top of `origin/main`, to catch contradictions with PRs that were merged in the meantime.

The owner does the final review and merges.

## Clean up a merged branch

Delete your own merged branch without asking in the chat once all of this is true: `gh pr list --state merged --head <branch>` confirms the merge, its content is in `origin/main`, and no agent uses the branch.

- **Main checkout:** `git switch main && git pull && git branch -D <branch>`
- **Worktree:** remove the worktree with its tool first, then run `git branch -D <branch>` from `main`.

## Handoff file

Write one **only when the owner asks** to pause or hand over a task, or at a [coordinator stop](routing.md#coordinator-stop).

- **Name:** `.tmp/handoffs/<branch-slug>.md`, or `.tmp/handoffs/coordinator-<date>-<time>.md` for a coordinator. The folder is in `.gitignore`. Never commit a handoff, and never leave a `HANDOFF.md` in the repository root.
- **Content:** every field below.

  ```text
  Branch & last commit SHA:
  Issue / ADR / Requirement IDs:
  Uncommitted changes & why:
  Running background watches or live-setup locks:
  Running children (link, role, branch, plan), including helpers, and all reserved slots:
  Open review findings:
  Decisions logged (including any full-auto recommendations used):
  Owner approvals granted so far (plan, push, PR):
  Definition of Done / exact next step:
  ```

- **Then stop modifying the branch.** A coordinator covers all its open tasks in one file and adds results until every running child has reported ([routing: Coordinator stop](routing.md#coordinator-stop)). Leads that are still running finish their branch.
- **Delete it when it is done:** the thread that the owner pointed to the file deletes it after completing the task, so that old instructions never pile up. After a coordinator stop, it deletes the file only once every listed child has reported.
