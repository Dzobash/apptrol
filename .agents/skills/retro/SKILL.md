---
name: retro
description: Look back at this thread and suggest a few improvements to rules, checks, docs, or tools. Use when the owner says "retro" or "what can we learn from this".
---

# Retro

Find what made this work slower or worse than needed, and what would prevent it next time. This skill is read-only until the owner picks something.

Use only this thread, its commits, its PR, and the reports of its child agents. Read another thread only if the owner names it. Never search session logs on the computer.

## Look for

- **A mistake a check could have caught.** Prefer a small automatic check over a new rule.
- **A finding that came up twice** in reviews.
- **Something that was hard to find.** One link in the right place may be enough.
- **Rules that were missing, unclear, contradictory, or ignored,** and rules that changed nothing and can go.
- **Wasted quota:** repeated reading, too many rounds, or a model that was too big or too small.
- **Places where the owner had to repeat or correct something.**

Name the event in this thread behind every point. No event, no suggestion.

## Answer

At most five suggestions, most useful first:

```text
1. <improvement in one sentence>
   Because: <what happened>
   Change: <file or check>, <small | medium>
```

Add one line on what went well and should stay. If nothing is worth changing, say so.

Then ask which ones to do. Each is a normal change with a plan and review. Follow `writing-for-agents` for changes to rules or skills. Shared rules change in their master copy first. Never save the results in agent memory.
