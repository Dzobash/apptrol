---
name: grill-me
description: Interview the owner about a plan or idea until every open decision is settled. Use when the owner says "grill me", or asks to be questioned before work starts.
---

# Grill Me

Find the decisions the owner has not made yet, before anyone builds the wrong thing. This skill is read-only.

## Before the first question

Look up every fact you can find yourself: the code, docs, ADRs, and issues. Ask the owner only for decisions, never for facts you could check.

## Rounds

1. List the open decisions. Some depend on others. Ask only those that can be answered now.
2. Ask at most five per round, most important first. Use plain words, because the owner may dictate the answers:

   ```text
   1. <question, with a short example if it helps>
      My advice: <answer>, because <reason>.
   ```

   Word each question so that "yes" accepts your advice. "Yes to all" must work.
3. Wait for the answers. Then work out what they open up or settle, and ask the next round.

Say so when an answer contradicts an earlier one, a rule, or an ADR. Never fill a gap silently.

**Stop asking** when you could predict the answers to your next questions. If several rounds bring no clarity, say what is missing at the root and suggest a smaller first step.

## Finish

Write the result back and ask for a clear yes:

```text
Outcome:       <what exists afterwards>
For whom:      <who uses it>
Why now:       <reason>
Success:       <how we will know it works>
Limits:        <what must not change or be exceeded>
Out of scope:  <what we will not do>
Decisions:     <each decision in one line>
```

A yes confirms this summary, not the work. Next comes the normal plan from `AGENTS.md` Section 4. Offer to write architectural decisions as a Proposed ADR.
