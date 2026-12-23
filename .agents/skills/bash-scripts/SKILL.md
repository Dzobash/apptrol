---
name: bash-scripts
description: Write, review, or fix Bash scripts so that they fail safely and never delete the wrong thing. Use when a task adds or changes a shell script.
---

# Bash Scripts

This guide gives no extra permissions. Scripts that delete, install, or change a system are run by the owner.

**Is Bash right?** It fits short scripts that call other programs. With complex data, much text processing, or more than about 150 lines, suggest the project's main language.

## Start

```bash
#!/usr/bin/env bash
set -euo pipefail
```

`set -e` does not catch everything. It is ignored inside `if`, `&&`, and `||`, and `local x=$(command)` hides an error. Declare first and assign on the next line, and check important steps yourself.

## Rules

- Quote every variable: `"$file"`. Use arrays for lists of arguments, and pass them as `"${args[@]}"`.
- Put `--` before names that come from outside: `rm -- "$file"`.
- Read files with `while IFS= read -r line`. Use `find … -print0` for file names, never the output of `ls`.
- Never use `eval` or run text from outside as a command.
- Use `mktemp` for temporary files, and clean them up with `trap … EXIT`.
- Send errors to stderr with a message that says what to do. End with a code other than 0.
- Check at the start that needed programs and arguments exist. Offer `--help`.
- Make a second run safe: check if the work is already done.
- No passwords as arguments, because other users can see them in the process list. No `set -x` near secrets.
- Never build in `sudo`, or `curl … | sh`. Say what must be installed and let the owner do it.

## Deleting and overwriting

1. Stop if the variable is empty: `rm -rf -- "${dir:?}/cache"`.
2. Check that the path is where it should be. Refuse `/`, the home folder, and links that lead somewhere else.
3. Show what would happen by default, and require `--apply` to do it.
4. Write a new file next to the old one and then use `mv`, so that a crash never leaves half a file.

## Check

`bash -n` finds broken syntax, and `shellcheck` finds most common mistakes. If it is not installed, report it as `NOT RUN`. Explain every warning you switch off.

Test in a temporary folder with awkward names (spaces, a leading `-`, an empty folder), a missing program, a failure in the middle, and a second run. If the project has tests, add these to them.
