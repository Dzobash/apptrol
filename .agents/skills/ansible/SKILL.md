---
name: ansible
description: Write, review, or debug Ansible playbooks, roles, and inventories that set up computers and servers. Use for any task with Ansible files.
---

# Ansible

This guide gives no extra permissions. Agents write and check files. The owner runs playbooks against real computers, also with `--check`.

## Rules for good playbooks

- **Running it twice changes nothing the second time.** Prefer a real module over `command` or `shell`. If you must use one, add `creates:`, `removes:`, or a correct `changed_when:`.
- Use full module names, such as `ansible.builtin.copy`, and set `state:` explicitly.
- Give every task a name that starts with a verb: "Install the backup timer".
- Use `become: true` only on the tasks that need it.
- Restart services with a handler, so that it happens only after a change.
- Set owner, group, and `mode` for files. Quote the mode: `'0640'`.
- Check a config file before it replaces the old one, with `validate:` where the module has it. Keep a copy with `backup: true` for important ones.
- Prefix the variables of a role with its name. Put defaults in `defaults/main.yml`.
- Never hide errors with `ignore_errors: true`. Describe the expected case with `failed_when:`.
- Pin collections in `requirements.yml`. New ones need the [dependency check](../../../.agents/dependencies.md#dependency-check).

## Secrets and private data

- Passwords go into Ansible Vault or a password manager. The vault password is never in the repository. Agents never see it and never decrypt a vault file.
- In a readable `vars` file, point to the vault value: `db_password: "{{ vault_db_password }}"`.
- Add `no_log: true` to tasks that handle a secret.
- Real host names and addresses are private data. Commit an example inventory with placeholders, and keep the real one out of Git and away from agents, also in a private project. The owner stores and uses it.

## Do not lock yourself out

Changes to SSH, firewall, network, users, or `sudo` can end the connection for good. For these:

1. The owner keeps a second session open and knows another way in, such as the console.
2. Change one computer first, not all.
3. Add the new way in and test it before removing the old one.

## Check

- Without a target: `ansible-playbook --syntax-check`, `ansible-lint`, and `yamllint`, if they are installed.
- The owner, on one computer: `ansible-playbook <file> --check --diff --limit <host>`. The diff can show secrets, so clean it before pasting. `--check` is only a preview, because some tasks cannot be predicted.
- Then the real run on that computer, and a second run that must report `changed=0`.
- Then the others. Use `serial:` so that a mistake does not hit all at once.

Report everything that did not run on a real computer as `NOT RUN`.
