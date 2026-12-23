---
name: incident
description: Help the owner calmly when a live service is down, data is in danger, or someone may have broken in. Use when the owner says "incident", "it's down", or "I think I was hacked".
---

# Incident

First limit the damage, then restore the service, and only then look for the cause.

This guide gives no extra permissions. The owner runs commands on live systems. Give **one step at a time**: the command, what it does, and what to look for. Start with commands that only read. Say clearly if a step cannot be undone. Ask the owner to remove passwords, tokens, and personal data before pasting any output.

## First answer

Keep it short and ask at most three things:

- What is broken, for whom, and since when?
- What changed just before: an update, a setting, a full disk, an expired certificate?
- Is data being lost or stolen right now?

If strangers may have access, or a secret has leaked, go to **Break-in**.

## Service is down

1. **Look:** service status, the last log lines, free disk space, memory, network, and certificate dates.
2. **Go back:** if a recent change fits, undoing it is usually faster than repairing it. First check that the older version can read the current data.
3. **Protect data:** no deleting, no reinstalling, and no database repair without a copy.
4. **One change at a time.** Note the time, the change, and the result.
5. **Confirm:** the owner checks from outside that it really works.

After two attempts without progress, stop and summarise what is known. Suggest the safest way back, such as a tested backup.

Once it runs again, use the `diagnose` skill for the cause.

## Break-in

1. **Cut the connection, keep the evidence.** Disconnect the computer from the network. For a remote server, block its traffic in the provider's firewall and use the provider's console, so that the owner is not locked out. Do not delete files, reinstall, or restart it yet, unless damage continues.
2. **Use another, clean device** for everything that follows.
3. **Block access:** first the email account and password manager, then keys, tokens, and passwords that were on that computer. Cancel the old ones instead of only making new ones, and end open sessions.
4. **Leaked secret in Git:** cancel it first. Deleting the commit does not help, because others may already have a copy.
5. **Find the extent:** logins, new users or keys, scheduled jobs, and unknown changes, first from logs outside that computer, such as the provider, the router, or GitHub. An intruder can change the logs on the computer itself.
6. **Rebuild:** install fresh, and restore data from before the break-in. A cleaned system cannot be trusted.
7. **Tell others:** if data of other people may be affected, there can be a legal duty to report it quickly, in the EU often within 72 hours. Suggest getting legal advice. Do not guess.

Never post details in an issue, PR, or commit.

## Afterwards

Offer a one-page note without personal data: what happened, the times, the effect, the cause, what helped, and at most three improvements. Each improvement is a normal task.
