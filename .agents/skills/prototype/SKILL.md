---
name: prototype
description: Build a quick throwaway version to answer one design question. Use when the owner says "prototype", or asks for a throwaway version or clickable demo.
---

# Prototype

A prototype is throwaway code that answers **one question**. It is never the first version of the real thing.

This command approves creating files in `.tmp/prototypes/` only. Anything else, such as a branch, a new dependency, a push, or a change to the app's code, needs the owner's OK first.

## Start

Write down the question in one sentence and show it to the owner. Then choose:

- **"Does this behave right?"** Build a behaviour demo.
- **"What should it look like?"** Build design variants.

If it is unclear and the owner is away, take the more likely one and say so.

## Behaviour demo

One HTML file with everything inside, which the owner opens with a double-click. No server, framework, or download. Save it as `.tmp/prototypes/<name>.html`.

1. Put the logic in one separate block that knows nothing about the page, so that it can be reused later.
2. Show the question, the current state in plain words, and one button for each action. Show what changed after each click.
3. Add two to four guided examples: the normal case, an awkward one, and one that should be refused.

## Design variants

Three variants that differ in **structure**: layout, order, or main action. Different colours alone are not variants.

- Normally use one HTML file as above, `.tmp/prototypes/<name>.html`, with a small switcher to flip between variants.
- If they can only be judged inside the real app, suggest a separate branch `prototype/<name>` in its own worktree, and wait for the owner's OK.
- Follow the project's brand guide and components. Variants only show data and never change it.

## Rules for both

- Use made-up data only. Never use a real database, account, or personal data.
- Skip tests and polish, but keep it easy to start: one file or one command.
- Put "PROTOTYPE" where everyone sees it.
- Never merge a prototype branch.

## Finish

Tell the owner how to open it and what to try. Mixed answers are normal: "the header from B with the list from C".

When the question is answered, write the decision and reason into the plan, or into a Proposed ADR if it is architectural. Ask before posting to an issue. The real version is a new task with tests and review. Ask before deleting the prototype file or branch.
