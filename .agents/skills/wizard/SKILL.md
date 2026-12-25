---
name: wizard
description: Create a script that leads the owner step by step through setup only they can do, such as accounts, keys, or a website's settings. Use when the owner says "wizard", or asks for a guided setup.
---

# Wizard

A wizard is a Bash script that opens each page, says exactly what to click, asks for the values, and saves them in the right place. The owner runs it. You never see the secrets.

Use it for steps that only a person can do. If an agent is allowed to do a step, it is not part of the wizard.

This command approves writing the script in `.tmp/wizards/` and the checks in step 3. It does not approve running the script or changing anything it touches.

## 1. Plan the steps

Read the project's docs, example settings such as `.env.example`, and workflow files. Never open a real `.env` or any file with secrets. For each step, note:

- the page or action, and where the value is shown
- the name of the value, and whether it is secret
- where it goes: the local settings file, a GitHub secret, a GitHub variable, or nowhere
- what cannot be undone

Check the current official docs for every page and menu. If you are not sure what a page looks like, say so in that step. Never invent a button.

Show the owner the list of steps and wait for the OK.

## 2. Write it

Copy [template.sh](template.sh) to `.tmp/wizards/<name>.sh`. Change only the part below the `STAGES` marker:

- one `stage` per step, with one small task each, and the right `TOTAL_STAGES`
- `open_url` before asking for the value from that page
- `ask_secret` for everything secret, `ask` for the rest
- `write_env` for values the project needs locally, `set_secret` only for secrets the workflows use, and `set_var` for their public values
- `confirm` before anything that cannot be undone

Follow the rules for installs in `AGENTS.md` Sections 1 and 6, and do the [dependency check](../../../.agents/dependencies.md#dependency-check). Never put a real value, account name, or private address into the script.

## 3. Check it

- `bash -n <script>`, and `shellcheck` if it is available
- `git check-ignore <settings file>` confirms that the file with the secrets can never be committed. If it is not ignored, stop and ask the owner. Changing `.gitignore` is a normal reviewed change.
- Read through it: every planned value is asked once and saved in the planned place, and each secret name matches its use in the workflows.

Do not run it. Report the run as `NOT RUN`.

## 4. Hand over

Give the owner the full command to run from the project folder, the number of steps, and what they need ready. They can stop with Ctrl-C and start again, because it remembers the values already saved in the settings file. They must not paste its input or output into a chat.

Afterwards, check only that the result works, for example that a workflow passes. Never print the values. Ask before deleting the script. Add it to the repository only if the owner wants to use it again, as a normal reviewed change.
