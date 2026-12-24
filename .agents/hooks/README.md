# Quota check

`quota-start.sh` runs before an agent's tool call and refuses a start on a subscription that is too low. The rule is in [routing: Quota gate](../routing.md#quota-gate). The limits and the decision are in the quota tool `t3-quota-mcp`, which must be installed on the computer. If it is missing or too old, every start is refused, and in Grok also every call that is wrapped in another one, even `STOP`.

| Agent tool | Settings file | What the owner does once | Seen to refuse a real call |
|---|---|---|---|
| Claude | `.claude/settings.json` | Nothing | Yes, a message to a thread and a built-in sub-agent |
| Gemini (Antigravity) | `.agents/hooks.json` | Nothing | Yes, a message to a thread |
| Codex | `.codex/hooks.json` | Open `codex` in the main project folder, type `/hooks`, and trust `quota-start.sh`. Repeat this when the entry changes. Until then Codex skips the check | Yes, a message to a made-up thread, from a worktree. There, Codex reads this file from the main project folder, so a change to it counts only after the merge |
| Mistral Vibe | `.vibe/hooks.toml` | Open `vibe`, type `/trusted-folders`, and trust the project folder and `~/.t3/worktrees`. Trust covers every folder inside, so trust only places whose projects you trust. Until then Vibe skips the check | Yes, a message to a made-up thread, from a worktree. With only the project folder trusted, the check did not run there, and T3 Code does not show when Vibe [skips the settings of a folder](https://github.com/pingdotgg/t3code/issues/60088) |
| Grok | `.grok/hooks/quota-start.json` | Open `grok` in the project and type `/hooks-trust` | Yes, a built-in sub-agent, in the terminal and with made-up quota data. Not tested: T3 Code's tools, and Grok inside T3 Code. Its documentation does not name its tools, so the check goes by names that look like a start |
| Cursor | `.cursor/hooks.json` | Unknown | Not tested. On 2026-12-24 Grok showed an error for this file and did not use it |

For everything that the last column does not list as seen, do not rely on the check: the written rule counts. A made-up thread is refused because its subscription is unknown. That shows that the check runs, not that a real low quota was tested.

**An entry is one complete command** that names the script. Never split it into `command` and `args`: a tool that ignores `args` would run a bare `sh`, and that runs the text of a task as commands. Grok also lists the Claude entry. If it runs it, the script checks the call as one of Grok. In a test with a built-in sub-agent, only Grok's own entry ran, because the Claude entry does not list that tool. For T3 Code's tools both may run, and this is not tested.

**It covers** new threads, delegated tasks, messages to threads, a switch to another subscription, scheduled tasks when they are saved or run by hand, and the built-in sub-agents of each tool.

**It does not see** a new task that an agent does itself, a timer that wakes the agent's own conversation, a scheduled task when it fires, an automation of the Codex app, or an agent that is started with a shell command.

**It refuses every start on another machine,** because it cannot read the quota there. Start that work yourself in T3 Code.

**It is strict when it cannot tell the model.** A Gemini workflow or a message to another Gemini agent needs enough quota in both Antigravity pools. A sub-agent whose message to its starter is refused puts the text in its final report instead, and its work goes on.

Refusals and used exceptions are logged in `~/.cache/t3-quota-mcp/starts.log`, without the text of the tasks. In Grok a used exception is only in this log, because its documentation names no field for a message on an allowed call.
