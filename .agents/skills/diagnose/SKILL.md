---
name: diagnose
description: Find the real cause of a hard bug or slowdown before changing code. Use when the owner says "diagnose" or "debug this", or when a first fix for a bug did not work.
---

# Diagnose

Prove the cause first, then fix it. A guess that happens to hide the symptom is not a fix.

This guide gives no extra permissions. Without an approved task, only read, and present steps 1 to 5 as a plan. Tests, temporary log lines, and the fix are edits: make them only inside an approved task, on its own branch and never on `main`. Commands that `AGENTS.md` Section 1 does not allow, such as `git bisect` or starting a local server, need the owner's OK. Anything that touches a live service or hardware needs the live setup from `AGENTS.md` Section 5. Remove secrets and personal data from every log and output you show, and use made-up data in tests.

## 1. Get a red signal

Build one command that fails because of **this** bug and passes without it. Try in this order: a failing test, a command with a fixed input, a request to a local test server, a small throwaway harness, a comparison of old and new versions, or `git bisect` in your own worktree when you know a good commit.

Run it and see it fail with the symptom the owner described. Make it fast and repeatable. For a bug that comes and goes, repeat the trigger until it fails often enough to compare.

**No signal, no theory.** If you cannot build one, stop. Say what you tried, and ask for the one thing that would help, such as a cleaned log or exact steps.

## 2. Make it small

Remove inputs, settings, and steps one at a time while the command still fails. What is left is what the bug needs.

## 3. List possible causes

Write three to five, most likely first. Each needs a prediction that can turn out wrong: "If X is the cause, changing Y makes it pass." Show the owner the list. Inside an approved task, keep working without waiting for an answer.

## 4. Test one at a time

Change one thing per test. Mark temporary log lines with one unique tag, such as `[DEBUG-a4f2]`. For a slowdown, measure before and after instead of adding logs.

If every cause on the list is ruled out, make a new list from what you learned. After two empty lists, report to the owner instead of trying random changes.

## 5. Fix

1. Turn the small case into a test that reaches the real code path, and see it fail.
2. Make the smallest fix for the cause, and see the test pass.
3. Run the first command from step 1 again on the original case.
4. Remove every tagged line and throwaway file.

If no test can reach the bug, say so in the report. That is a finding about the design.

The fix then follows the normal path: `make check`, commit, and review.

## Report

The cause in one or two plain sentences, the proof, the fix, the test that protects it, and what else could have the same problem.
