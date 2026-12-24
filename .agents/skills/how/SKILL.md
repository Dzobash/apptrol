---
name: how
description: Explain how a whole feature or part of this project works, and optionally what is weak about it. Use when the owner says "explain how X works", or "walk me through X". Answer small questions about one function directly instead.
---

# How

Give the owner a picture of how something works that is good enough to make decisions with. This skill is read-only.

This command approves one read-only helper, started with `JOB: explore; risk=<risk>` as [routing: Starting a job](../../../.agents/routing.md#starting-a-job) describes. Use it only when the topic spans many files. Otherwise read the code yourself. If you are a child agent, never launch one.

## Explore

1. If the question is unclear, pick the likely meaning and say which one you chose.
2. Start where the thing begins, such as a command, click, or event. Follow it through the real code to its result.
3. Read the code. Do not guess from file names or old docs. If docs and code disagree, say so.

Stop when you can describe every step without a gap. Mark anything you could not confirm.

## Explain

Keep it to about one page, in plain language. Explain a technical term the first time it appears. Leave out parts that add nothing:

- **In short:** what it is and why it exists, in two or three sentences
- **How it flows:** the steps from start to result, with a small text diagram if there are more than three
- **Where it lives:** the few files that matter, as links with line numbers
- **Watch out:** surprises and weak points

## Critique

Only if the owner also asks what is wrong or what could be better. First explain, then list at most five problems, each with its evidence, its real effect, and the smallest improvement. Sort them into **fix now**, **later**, and **leave it**.

For opinions from several makers, suggest `council-opinion`. Do not start it yourself.
