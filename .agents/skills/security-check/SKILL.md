---
name: security-check
description: Look for security holes or leaked secrets, check if a finding is real, or fix one. Use when the owner asks to look for security holes or leaked secrets, or when a task is about a finding.
---

# Security Check

This guide gives no extra permissions. Search and check are read-only jobs. **Private first:** tell the owner before anything about a hole goes into an issue, PR, or commit message (`SECURITY.md`).

## Search

1. Say who the attacker is and which boundary they cross, such as a stranger who sends a file to a server.
2. Follow the data from the input to the dangerous place: a command, query, file path, web page, or access decision. Look for checks on the way.
3. Name the file and line of both ends. A pattern that looks dangerous is not a finding until you have followed the data.
4. Settings, environment variables, and constants are trusted, unless a stranger can change them.
5. For GitHub workflows, use [secure-ci](../../../.agents/skills/secure-ci/SKILL.md).

## Leaks

- The project's secret scanner does the main search, also in the Git history. If there is none, or you may not run it, report that as `NOT RUN`.
- Never repeat a secret or personal value that you find. Name only the file, line, and kind.
- Never open the owner's external list of personal patterns.
- Deleting a leaked secret is not enough. The owner must replace it.

## Check each finding

A model from another maker than the one that searched tries to **disprove** each finding. Nobody checks their own.

1. Do the file and line exist, and do they say what the finding claims?
2. Can the attacker really reach that place? Look for a check that the search missed.
3. The best proof is a small test with made-up data, if it is safe, local, and allowed by your brief. Never attack a live service.

Put each finding in one pile, with the reason:

| Pile | Meaning |
|---|---|
| Proven | A test shows it, or every step from the input to the damage is in the code |
| Needs checking | Plausible, but one named step is open |
| Dropped | Disproved, or it does not count |

**These do not count:** theory without an attacker, code that never runs, missing extra hardening, and test files, unless they hold real secrets.

## Fix

A fix is a separate job for a task lead, with the reviews that `AGENTS.md` Section 7 asks for a security change. Add a test that fails without the fix. Then search for the same mistake in other places.

## Report

| Severity | Meaning |
|---|---|
| Critical | A stranger can run code, or read or change data or secrets |
| High | The same, but only with an account or a likely mistake by a user |
| Medium | Limited damage, or only together with another hole |
| Low | Small damage that is hard to reach |

```text
<severity> · <proven | needs checking> · <file:line> to <file:line>
Attacker and boundary: <who, and what they cross>
What happens: <one or two plain sentences>
Proof or open step: <test, or what is missing>
Fix: <the smallest change>
```

Then list the dropped findings, one line each with the reason, and **what was not checked**. If you found nothing, still say what you looked at.
