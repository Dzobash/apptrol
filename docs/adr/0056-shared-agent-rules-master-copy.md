# 0056. Shared agent rules have their master copy in another repository

- **Status:** Proposed
- **Date:** 2026-12-22

Extends [ADR 0040](0040-where-agent-rules-live.md).

## Context

ADR 0040 gives every rule one home, and the home of the agent rules is this repository.
The owner now uses the same rules in several projects. If each project edits its own
copy, the copies drift apart, which is the problem ADR 0040 set out to solve.

## Decision

The shared rules have their master copy in `agentrol`, a private repository of the owner.
Apptrol holds an exact copy, so an agent or contributor still finds every rule here.

```
AGENTS.md, Sections 1–8     shared: change in agentrol first, then copy unchanged
.agents/routing.md          shared: the same
AGENTS.md, Section 9        Apptrol's own: change it here
everything else             as ADR 0040 says
```

- A shared rule that is wrong or does not fit Apptrol is reported to the owner and
  changed in agentrol. It is not changed only here.
- Each update is a normal pull request with a review. It names the agentrol commit and
  the SHA-256 of both shared parts, so the reviewer can check that the copy is exact:

  ```bash
  sed '/^## 9/,$d' AGENTS.md | sha256sum
  sha256sum .agents/routing.md
  ```

Options considered:

| Option | Cost | To undo it |
|---|---|---|
| Exact copy, updated by hand (chosen) | a pull request per project for each update | edit the copy here again |
| Each project keeps its own version | the copies drift apart | compare and merge them later |
| Git submodule, or a link to the master copy | readers of this public repository cannot open a private one | copy the files back |

## Consequences

- The rules stay the same across projects, and a fix in one reaches the others.
- Contributors cannot see the master copy. They can still propose a change to a shared
  rule in an issue here.
- No automatic check compares the copy with agentrol: CI cannot read a private
  repository. An out-of-date copy is noticed only when someone compares the two.

## Skills are shared too — 2026-12-23

The master copy now also holds skills: short instructions for one way of working, such
as reviewing a change or checking a backup. Apptrol copies them unchanged, like the two
parts above. Its own skill stays its own:

```
.agents/skills/ and .claude/skills/   shared: change in agentrol first, then copy
.agents/skills/wrap-up/               Apptrol's own: change it here
```

`.claude/skills/` holds only links into `.agents/skills/`, so the text exists once.
Skills adapted from other projects keep their credits in
`.agents/skills/LICENSE-third-party.md`.

An update also names one checksum for all shared skills. It covers names, contents,
file modes and links, and gives the same result in both repositories:

```bash
git ls-tree -r <commit> -- .agents/skills .claude/skills | grep -v /wrap-up/ | sha256sum
```

## More shared files, and the quota check — 2026-12-24

The master copy moved the steps for publishing and for checking dependencies out of
`AGENTS.md` into files of their own, and added a check that refuses to start an agent on a
subscription that is too low. Apptrol copies these unchanged too:

```
.agents/publishing.md, .agents/dependencies.md   shared: Section 8 and Section 6 point to them
.agents/hooks/, .agents/hooks.json               shared: the quota check and its entry for Antigravity
.codex/hooks.json, .vibe/hooks.toml,             shared: its entries for the other agent tools
.cursor/hooks.json, .grok/hooks/
"hooks" in .claude/settings.json                 shared; the rest of that file stays Apptrol's own
.agents/skills/shared.json                       records the agentrol commit of the last copy
```

agentrol's copy command writes all of these, keeps `wrap-up`, and stops instead of
overwriting a shared file that was changed here. `AGENTS.md` must stay below 24,000 bytes,
because Gemini reads no more of it.

Since the next copy on the same day, the check does more: a program on the owner's computer
chooses the subscription and the model for each job, and every other start is refused. If the
program is missing or too old, no agent can start another one. All other work goes on.
