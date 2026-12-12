#!/bin/sh
# PreToolUse hook for Bash: block a perl substitution with the | delimiter that has \| in it.
# There, \| is an alternation, not a literal |, so the edit changes other text than intended;
# an empty alternative writes the replacement at the start of the file. The match is textual.
cmd=$(jq -r '.tool_input.command // empty')
if printf '%s\n' "$cmd" | grep -q 'perl' &&
	printf '%s\n' "$cmd" | grep -Eq "(^|[[:space:];'\"])s\|" &&
	printf '%s\n' "$cmd" | grep -Fq '\|'; then
	echo 'Blocked: in a perl s|...| substitution, \| is an alternation. Use another delimiter, such as s{...}{...}, or the Edit tool.' >&2
	exit 2
fi
