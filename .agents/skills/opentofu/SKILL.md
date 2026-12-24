---
name: opentofu
description: Write, review, or debug OpenTofu or Terraform code that creates servers, networks, or cloud resources, and handle its state safely. Use for any task with .tf or .tofu files, plans, or state.
---

# OpenTofu and Terraform

This guide gives no extra permissions. Agents write and check code. The owner runs `plan` with real credentials, and every `apply`, `destroy`, `import`, and `state` command.

**Which one?** Keep what the project uses. For a new project, suggest OpenTofu, because it is open source and can encrypt its state. Terraform has a more restrictive licence. The commands are nearly the same: `tofu` or `terraform`. Newer features differ, so check the docs of the installed version. Never let both tools change the same state.

## State comes first

The state file links the code to the real things, and it can contain passwords in plain text.

- Never commit, open, or paste a state file, a saved plan, or a real `*.tfvars` file. Check that all of them are in `.gitignore`.
- Commit `.terraform.lock.hcl`.
- Store state where it is locked, backed up, and encrypted. With OpenTofu, encryption can be switched on in the code. If that key is lost, the state is lost.
- Marking a value `sensitive` only hides it on the screen. It stays in the state.
- Before any `state` command or a move, the owner makes a copy of the state.

## Writing code

- Pin the tool version and every provider. New providers and modules need the [dependency check](../../../.agents/dependencies.md#dependency-check).
- Give each variable a type, a description, and a `validation` where a wrong value would hurt.
- Use `for_each` with stable names instead of `count` for lists. With `count`, removing one item can recreate the others.
- When you rename something, add a `moved` block. Otherwise the old one is deleted and a new one is created.
- Put `prevent_destroy = true` on things that hold data. It does not help if the whole block is deleted from the code.
- Keep separate states for things with different risk, such as network and test servers. A module is worth it from the second use.
- Avoid `provisioner`. Set up the inside of a server with cloud-init or Ansible.

## Check

Without credentials: `tofu fmt -check`, and `tofu validate` after `tofu init -backend=false`. Agents run these only if `AGENTS.md` allows them (Section 1 or 9), otherwise with the owner's OK. `init` needs that OK every time it would download providers.

## Before an apply

The owner runs `tofu plan -out=<file>` and pastes only the summary, without secrets. Explain it in plain words:

- what is created, changed, and **destroyed**
- every `must be replaced`: which data or address is lost, and why
- anything that nobody asked for. It means the real world has changed, or the code is wrong.

If data could be lost, a tested backup comes first. The owner then applies exactly that saved plan. Never suggest `-auto-approve`, and use `-target` only to get out of an emergency.

Report `plan` and `apply` as `NOT RUN` unless the owner ran them.
