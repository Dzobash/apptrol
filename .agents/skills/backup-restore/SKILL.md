---
name: backup-restore
description: Plan or check backups, and prove that they can be restored. Use when the owner asks about backups, before moving or upgrading a service with data, or when a new service stores data.
---

# Backup and Restore

A backup counts only after a restore has worked.

This guide gives no extra permissions. Agents plan and write files with placeholders. The owner runs everything that touches real data. Never read, list, or copy personal data, and never ask for the backup password.

## Plan

Work these out with the owner, and suggest an answer for each:

1. **What would hurt to lose?** Data, settings, and keys. Leave out what can be downloaded or built again.
2. **How much loss is acceptable?** One day of work means at least one backup a day.
3. **How fast must it be back?** This decides how simple the restore must be.
4. **Where do the copies go?** Three copies, on two kinds of storage, one of them in another place. One copy must be safe even if this computer is hacked or deletes everything: a disk that is unplugged, or storage that refuses deletion.
5. **How long are they kept?** For example 7 daily, 4 weekly, and 6 monthly.

Syncing and RAID are not backups. They copy a deletion too.

## Build

- Use one established tool that encrypts and checks its data, such as `restic` or `borg`. Do the [dependency check](../../../.agents/dependencies.md#dependency-check) first, and install only from the distribution or another verified source.
- **Databases:** use the database's own export, or stop the service first. Copying the files of a running database can give a broken backup.
- **Podman volumes:** find out which hold real data. Their files belong to mapped users, so a plain copy can fail or lose the owners. Stop the service, then use `podman volume export` or copy inside `podman unshare`. Test file ownership after a restore.
- **Schedule:** a systemd timer with `Persistent=true`, so that a missed run is made up for.
- **Failure must be noticed:** the owner gets a message when a backup fails, and also when none has succeeded for too long.
- **The password,** and a separate key file if the tool uses one (such as an exported `borg` key), is kept in a password manager **and** somewhere outside this computer. Without them, the backup is worthless.
- **Deleting old copies** starts as a dry run that the owner reads.

## Prove it

Write a short restore guide that works on an empty computer. Then the owner follows it:

1. Restore into a **new, empty folder**, never over the original.
2. Open some files, or start a test copy of the service with the restored data. It must not send mail or talk to live systems.
3. Compare with the original: number of files, size, and newest date.
4. Write down the date, the time it took, and what went wrong.

Suggest repeating this every three months and after each large change.

## Before a risky change

Make a fresh backup, test it, and write down the way back. Then change something. If the restore has not been tested, say so clearly and let the owner decide.

## Report

What is protected, what is not, where the copies are in general words, the date of the last tested restore, and what is `NOT RUN`.
