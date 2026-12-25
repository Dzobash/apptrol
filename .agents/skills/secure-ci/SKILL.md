---
name: secure-ci
description: Write or check GitHub Actions workflows so that strangers and hacked actions cannot steal secrets or change code. Use for any change under .github/workflows, or when the owner asks if the CI is safe.
---

# Secure CI

This guide gives no extra permissions. Changing workflow rights or secrets is a security change under `AGENTS.md` Section 7. In a public repository, tell the owner about a hole privately first (`SECURITY.md`).

GitHub changes these rules from time to time. Check its official docs before you call something safe or dangerous.

## Check in this order

1. **Who can start it?** `pull_request` from a fork normally gets a read-only token and no secrets, so running its code there is acceptable on GitHub's own runners. Others can be started by strangers and still have the repository's rights and secrets, such as `pull_request_target`, `workflow_run`, `issues`, `issue_comment`, and the review and discussion triggers.

2. **Do strangers' files run with those rights?** A workflow with such a trigger must never check out and run code from a fork, and that includes installing its packages. Split the work: one workflow without rights builds and tests, a second one with rights uses only the result, as data.

3. **Is foreign text pasted into a command?** `${{ … }}` is inserted before the shell starts. A PR title, branch name, issue text, comment, or commit message can therefore become a command. Pass it as a variable:

   ```yaml
   # Wrong
   - run: echo "${{ github.event.pull_request.title }}"

   # Right
   - env:
       TITLE: ${{ github.event.pull_request.title }}
     run: echo "$TITLE"
   ```

   The same is true for `script:` in `actions/github-script`. Never write foreign text directly to `$GITHUB_ENV` or `$GITHUB_OUTPUT`.

4. **How much may the token do?** Put `permissions: {}` or `contents: read` at the top. Give single jobs only the extra rights they need. Never use `write-all`.

5. **Can an action change without us noticing?** Pin every action to its full commit SHA, with the version in a comment: `uses: owner/action@<40-character sha> # v1.2.3`. Do the [dependency check](../../../.agents/dependencies.md#dependency-check) for each new one. Let Dependabot or a similar tool suggest updates.

6. **Where can secrets leak?** Only the job that needs a secret gets it. No `set -x` and no printing. Use short-lived cloud logins (OIDC) instead of stored cloud keys. Set `persist-credentials: false` for `actions/checkout` unless the job pushes.

7. **Whose computer runs it?** Never use your own computer as a runner for a public repository. Caches and files from an untrusted run stay untrusted.

8. **Does it stop?** Set `timeout-minutes` for each job. Cancel older runs of the same branch if that is safe.

Required checks should run the same command as local work: `make check`. Never skip or weaken a check to make it green.

## Report

| Severity | Meaning |
|---|---|
| Critical | A stranger can steal secrets or run code with write rights |
| High | A hacked action or a too powerful token could do that |
| Medium | Only dangerous together with something else |
| Low | Good practice is missing |

For each finding: file and line, what could happen in plain words, and the exact change. If all is well, list what you checked.
