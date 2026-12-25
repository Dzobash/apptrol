#!/bin/sh
# Runs before an agent's tool call and refuses a start that is not on the plan and model the quota tool chooses.
# The decision and the limits are in that tool (tools/t3-quota-mcp in agentrol, ADR 0009, 0011, and 0013).
# Usage, from the settings of an agent tool: quota-start.sh <claude|codex|antigravity|vibe|cursor|grok|muse>
#
# If the quota tool is missing, fails, or hangs, every start is refused. Other tool calls still work.

tool=$1
input=$(cat)

# The call without blanks. In JSON, a quote inside a text is escaped, so '"x":' is always a field.
raw=$(printf '%s' "$input" | tr -d ' \t\r\n')

# Grok can also run the entries of Claude and Cursor. Those two always write hook_event_name, and Grok writes hookEventName.
# Cursor also runs the Claude entry. The quota tool recognises that, and gives both entries of one call the same answer.
case $tool$raw in
  *'"hook_event_name":'*) ;;
  claude*'"hookEventName":'*|cursor*'"hookEventName":'*) tool=grok ;;
esac

# Some agent tools let a call through when its hook takes too long, so give up before that.
# Two programs may run, one after the other. The route check itself stops after eight seconds.
limit=
command -v timeout >/dev/null 2>&1 && limit='timeout 12'

mine=$HOME/go/bin/t3-quota-mcp
other=$(command -v t3-quota-mcp)
[ "$other" = "$mine" ] && other=
for program in "$mine" "$other"; do # A version too old for --route stops with an error and gives no answer.
  if [ -x "$program" ] && answer=$(printf '%s' "$input" | $limit "$program" --start-check "$tool" --route 2>/dev/null) && [ -n "$answer" ]; then
    printf '%s\n' "$answer"
    exit 0
  fi
done

allow() {
  [ "$tool" = cursor ] && printf '{"permission":"allow"}\n' || printf '{}\n'
  exit 0
}

unescape() { sed 's/\\\(.\)/\1/g'; } # takes away one level of escaping
plain_stop() { sed -E 's/"(\\[nrt])*([Ss][Tt][Oo][Pp][.!]?)(\\[nrt])*"/"\2"/g'; } # no line breaks around STOP

# Without the quota tool, look at the call as plain text. Quotes inside a text are escaped in
# JSON, so a pattern with a plain quote finds only real fields and never the text of a task.
flat=$(printf '%s' "$raw" | tr '[:upper:]' '[:lower:]')
case $flat in
  # Some agent tools send the arguments as one text, so take away one level of escaping.
  *'"tool_input":"{'*|*'"arguments":"{'*|*'"args":"{'*) flat=$(printf '%s' "$flat" | plain_stop | unescape) ;;
esac
flat=$(printf '%s' "$flat" | plain_stop)
if [ "$tool" = grok ]; then
  # Grok does not document its tools. So a call passes only if its name does not look like a start.
  # What is inside a wrapper cannot be read reliably here, so every wrapped call is refused.
  case $raw in
    *'"toolInput":{'*) ;;
    *'"toolInput":"{'*) raw=$(printf '%s' "$raw" | unescape) ;; # all arguments are one text
  esac
  raw=$(printf '%s' "$raw" | plain_stop)
  names=$(printf '%s' "$raw" | grep -oE '"toolName":"[^"]+"')
  [ -n "$names" ] || names='"toolName":"use_tool"'
  names=$(printf '%s\n' "$names" | sed 's/^"[^"]*":"/_/; s/"$/_/; s/\([a-z]\)\([A-Z]\)/\1_\2/g' | tr '[:upper:]' '[:lower:]')

  always='use_tool|tool_call|delegate_task|create_threads|t3_thread_launch|t3_thread_send|t3_thread_send_attachments|schedule_task|run_scheduled_task_now'
  case $raw in
    *'"action":"edit"'*|*'"action":"promote_to_steer"'*) always="$always|t3_queue" ;;
    *'"modelSelection":'*) always="$always|t3_thread_configure" ;;
  esac
  starts=$(
    printf '%s\n' "$names" | grep -E "[^a-z]($always)_\$"
    # Other names with "__" belong to MCP servers that start nothing.
    printf '%s\n' "$names" | grep -vE '.__.|_(get|list|read|wait|kill|stop|cancel|delete|status|output)_' |
      grep -E 'agent|task|workflow|schedul|spawn|swarm|message|send_input|remote_trigger'
  )
  [ -n "$starts" ] || allow

  # A message passes only if its one text is the single word STOP, with nothing attached.
  if ! printf '%s\n' "$starts" | grep -qvE '(t3_thread_send|message|send_input)_$'; then
    rest=$(printf '%s' "$raw" | sed -E 's/"(message|input|text|prompt)":"[Ss][Tt][Oo][Pp][.!]?"//')
    case $rest in
      *'"message":'*|*'"Message":'*|*'"input":'*|*'"text":'*|*'"prompt":'*|*'"task":'*|*'"attachments":'*|*'"outputSchema":'*) ;;
      "$raw") ;; # no STOP
      *) allow ;;
    esac
  fi
fi
case $tool$flat in # The order of the lines matters.
  grok*) ;; # decided above
  # These always start something.
  *delegate_task'"'*|*create_threads'"'*|*t3_thread_launch'"'*|*t3_thread_send_attachments'"'*) ;;
  *schedule_task'"'*|*run_scheduled_task_now'"'*) ;;
  *spawn_agent'"'*|*spawn_agents_on_csv'"'*|*invoke_subagent'"'*|*run_workflow'"'*|*agents_spawn'"'*|*agents.spawn'"'*) ;;
  *'name":"agent"'*|*'name":"task"'*|*'name":"workflow"'*|*'name":"remotetrigger"'*|*'name":"spawn"'*) ;;
  *'name":"swarm"'*'"action":"add"'*|*'"action":"add"'*'name":"swarm"'*) ;;
  *'name":"swarm"'*'"action":"model"'*|*'"action":"model"'*'name":"swarm"'*) ;;
  # These only start something with a new text, a waiting message, or another model.
  *t3_queue'"'*'"action":"edit"'*|*'"action":"edit"'*t3_queue'"'*) ;;
  *t3_queue'"'*'"action":"promote_to_steer"'*|*'"action":"promote_to_steer"'*t3_queue'"'*) ;;
  *t3_thread_configure'"'*'"modelselection":'*|*'"modelselection":'*t3_thread_configure'"'*) ;;
  # A message passes only if it is the single word STOP, with nothing attached.
  *'"attachments":'*|*'"outputschema":'*) ;;
  *'"message":"stop"'*|*'"message":"stop."'*|*'"message":"stop!"'*|*'"input":"stop"'*) allow ;;
  *t3_thread_send'"'*|*send_message'"'*|*'name":"sendmessage"'*|*send_input'"'*|*followup_task'"'*) ;;
  *) allow ;;
esac

why='Start refused: the quota tool is missing, too old, or failed. Ask the owner to install it: make -C tools/t3-quota-mcp install, in the agentrol folder.'
case $tool in
  antigravity|vibe|grok) printf '{"decision":"deny","reason":"%s"}\n' "$why" ;;
  cursor) printf '{"permission":"deny","user_message":"%s","agent_message":"%s"}\n' "$why" "$why" ;;
  *) printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}\n' "$why" ;;
esac
