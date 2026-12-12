#!/bin/sh
# PreToolUse hook for Bash: block Python that reads its script from stdin
# (`python -`, `python3 -u -`, `python3 <<EOF`, `... | python3`). Such calls hung
# the shell; scripts here are Go. The match is textual, so a quoted mention blocks too.
cmd=$(jq -r '.tool_input.command // empty')
py='(^|[^[:alnum:]_.-])python[0-9.]*'
if printf '%s\n' "$cmd" | grep -Eq "$py([[:space:]]+-[^[:space:]]+)*[[:space:]]+-(\$|[[:space:]<|;&)])|$py[[:space:]]*<<|\|[[:space:]]*([^|;&[:space:]]*/)?python[0-9.]*[[:space:]]*(\$|[;&|)])"; then
  echo "Blocked: Python reading a script from stdin hangs the shell. Write the script in Go (go run) or use shell/jq." >&2
  exit 2
fi
