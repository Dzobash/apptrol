---
name: writing-for-agents
description: How to write rules and skills that agents follow reliably. Use when creating or changing a skill, AGENTS.md, routing.md, or another file that instructs agents.
---

# Writing for Agents

This guide gives no extra permissions. Changes to agent rules are at least high risk in review.

## Before you add anything

1. **Is it needed?** Name the mistake it prevents. If agents already do it right without being told, leave it out.
2. **Can a check do it?** A fixed pattern belongs in `make check`, not in a rule.
3. **Does it already exist?** Each rule has one home. Improve that place, and link to it from others.

## Where it belongs

| Kind | Place |
|---|---|
| Needed in almost every task | `AGENTS.md` |
| Models, plans, delegation | `.agents/routing.md` |
| Steps for a push, PR, clean-up, or handoff | `.agents/publishing.md` |
| Checks for libraries, tools, and forge security | `.agents/dependencies.md` |
| A way of working for some tasks | A skill |
| Details that only some cases need | A file next to the skill, linked with the condition: "Read X when Y" |
| Which commands an agent tool may run | The settings of every agent tool, kept the same: `.claude/settings.json`, `.codex/rules/*.rules`, `.vibe/config.toml`, `opencode.jsonc`. OpenCode falls back to Claude's |
| Why something was decided | An ADR |

`AGENTS.md` and all skill descriptions are loaded in every thread, so every line there costs quota each time. Some agent tools also cut off a long `AGENTS.md` without a warning: Gemini after 24,000 bytes, Codex after 32,768. `make check` refuses more than 24,000 bytes. Each project's own Section 9 counts too, so keep room for it.

## How to write it

- Say what to do. Use "never" only for hard limits, and then also say what to do instead.
- Give every step an end that can be checked: "every finding has a recorded outcome", not "review carefully".
- Say who may do it, what it approves, and where it stops.
- Cover the unhappy path: what happens when a tool fails, a plan is blocked, or nobody answers.
- Use the same word for the same thing everywhere.
- Link to facts that change, such as model names, instead of copying them.
- Keep personal, host, and project data out of shared files.

## Skills

- The folder name equals `name`. The description says what the skill does, then the words that start it. Keep it to one to three sentences, and check that it does not start for ordinary sentences.
- Mark it as a **command** or a **guide** in the [skills table](../../../.agents/skills/README.md). A guide says "This guide gives no extra permissions". A command says what it approves, or that it is read-only.
- Give a new guide a row in the [guide table](../../../.agents/routing.md#guides-for-a-task), so that briefs name it, or say there why it has none.
- Keep `SKILL.md` to about one page.
- Link to files outside the skill's own folder from the top, such as `../../../.agents/routing.md`. The same link then also works in a copy under `.claude/skills/`.
- Add the link in `.claude/skills/`, and update the skills table, and `HOW-TO.md` if the project has one.
- Adapted from someone else? Check the licence and add the source to the [third-party notices](../../../.agents/skills/LICENSE-third-party.md).

## Check it

Read the whole file again as an agent that knows nothing else. Look for contradictions with `AGENTS.md`, `routing.md`, and other skills. Try it on one real case, and record that as `NOT RUN` if you could not.
