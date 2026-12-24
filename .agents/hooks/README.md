# Quota check

`quota-start.sh` runs before an agent's tool call. It refuses every start without a JOB line, and every start that is not on the plan and model the quota tool chooses. The rules are in [routing: Starting a job](../routing.md#starting-a-job). The limits and the decision are in the quota tool `t3-quota-mcp`, which must be installed on the computer. If it is missing, or too old to know `--route`, every start is refused, and in Grok also every call that is wrapped in another one, even `STOP`.

| Agent tool | Settings file | What the owner does once | Seen in a live test |
|---|---|---|---|
| Claude | `.claude/settings.json` | Nothing | Route check, and a refused built-in sub-agent |
| Gemini (Antigravity) | `.agents/hooks.json` | Nothing | Route check. Not tested: Claude models through Google |
| Codex | `.codex/hooks.json` | Open `codex` in the main project folder, type `/hooks`, and trust `quota-start.sh`. Repeat this when the entry changes. Until then Codex skips the check | Route check. In a worktree, Codex reads this file from the main project folder, so a change to it counts only after the merge |
| Mistral Vibe | `.vibe/hooks.toml` | Open `vibe`, type `/trusted-folders`, and trust the project folder and `~/.t3/worktrees`. Trust covers every folder inside, so trust only places whose projects you trust. Until then Vibe skips the check | Route check. With only the project folder trusted, the check did not run there, and T3 Code does not show when Vibe [skips the settings of a folder](https://github.com/pingdotgg/t3code/issues/60088) |
| Grok | `.grok/hooks/quota-start.json` | Open `grok` in the project and type `/hooks-trust` | In Grok's own program only a refused built-in sub-agent, with made-up quota data. Not tested there: the route check and T3 Code's tools. Its documentation does not name its tools, so the check goes by names that look like a start |
| Cursor, with Grok in it | `.cursor/hooks.json`, and it also runs `.claude/settings.json` | Nothing | Route check. On 2026-12-24 Grok's own program showed an error for this file and did not use it |

**Route check** means that on 2026-12-24 a real start without a JOB line and one on the wrong plan were refused, and the right one went through. Also seen that day: `FOLLOW-UP:` to an idle thread, and a review whose wrong authors were corrected from the commits. No tool needed new trust, because the entries in the settings files did not change. A plan that was really too low was not tested. For everything that the last column does not list as seen, the written rule counts alone.

**Cursor runs two entries for the same call,** its own and Claude's. Both do the full check, so a project with only one of the two files is covered too. The tool recognises the second look by the IDs of the call and its conversation, and gives the first answer again, with one booking. If Cursor ever leaves one of them out, both entries decide alone. That can refuse a start that was right, but never lets one through unchecked. This was tested with made-up calls only, not in Cursor itself.

**An entry is one complete command** that names the script. Never split it into `command` and `args`: a tool that ignores `args` would run a bare `sh`, and that runs the text of a task as commands. Grok also lists the Claude entry. If it runs that one or Cursor's, the script checks the call as one of Grok. In a test with a built-in sub-agent, only Grok's own entry ran, because the Claude entry does not list that tool. The Claude and Cursor entries do not match the names that T3 Code's tools have in Grok either, as far as we know them. If two entries ever run, a start could be booked twice, because Grok's documentation names no ID for a call. That is strict, not open.

**It covers** new threads, delegated tasks, messages to threads, a switch to another plan or model, scheduled tasks when they are saved or run by hand, and the built-in sub-agents of each tool. It refuses schedules, switches in a running thread, and built-in sub-agents, except Claude's `web-fetch`.

**It does not see** a new task that an agent does itself, a timer that wakes the agent's own conversation, a scheduled task when it fires, an automation of the Codex app, or an agent that is started with a shell command.

**It refuses every start on another machine,** because it cannot read the quota there. Start that work yourself in T3 Code.

**It is strict when it cannot tell the model.** A message to another Gemini agent needs enough quota in both Antigravity pools. A sub-agent whose message to its starter is refused puts the text in its final report instead, and its work goes on.

Every decision about a start is logged in `~/.cache/t3-quota-mcp/routes.log`, without the text of the tasks. `t3-quota-mcp starts` shows the latest. In Grok a notice on an allowed start is only in this log, because its documentation names no field for one.
