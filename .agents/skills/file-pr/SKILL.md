---
name: file-pr
description: Push a reviewed branch and open a concise draft pull request. Use when the owner asks to file, open, or create a PR.
---

# File PR

The owner's request to file a PR is the OK to push this one branch and open its draft PR. It does not cover code changes. Only the coordinator does this, on a route that [routing: Hard rules](../../../.agents/routing.md#6-hard-rules) allows for external actions.

## Before the push

1. Check that no PR exists for this branch. If one does, update it instead.
2. Follow the conflict check in [publishing: Before a push](../../../.agents/publishing.md#before-a-push). If a merge is needed, ask first, unless the running skill or mode already covers it.
3. The exact HEAD needs a local `APPROVE` under `AGENTS.md` Section 7. If it is missing, stop, name the reviewer you would use, and ask for the OK to run `sol-loop` first.
4. Read the whole diff against `origin/main`. It must match the goal and contain no private data or secrets. Check the title, description, quotes, and attachments too.

## Title

The owner squashes, so the title becomes the commit message. Use Conventional Commits and say why the change matters.

- Bad: `perf(server): negotiate permessage-deflate on the websocket`
- Good: `perf(server): cut websocket frame size by 70% with compression`

## Description

Fill in `.github/pull_request_template.md` if it exists. Start with the problem in plain words, then the solution. Do not start with a list of changed files or functions.

- Bad: "Removed implicit workspace carry-over from every entry point. Deleted three helper functions."
- Good: "New threads ignored my default setting when I started them from an existing worktree. Now the setting always applies."

Then add:

1. **Verification:** how the change was proven, and the checks run and `NOT RUN`
2. **Local review:** the review block from Section 7 with the exact SHA, and the council table if there was a council
3. **Models:** the models that wrote part of the change. Use the names from the commit trailers, and never guess one.

## Open it

Open it as a **draft**. Use T3's `pull_request_create` if it is available, otherwise `gh pr create --draft`. Then check that CI has started, as [publishing: CI](../../../.agents/publishing.md#ci) describes.

If the owner also wants it watched, continue with `babysit-pr`. Add no comment to the PR unless the owner asks.
