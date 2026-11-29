#!/bin/sh
case "$1" in
  --version) echo "2.1.69 (Claude Code)"; exit 0 ;;
  --help) echo "  --json-schema <schema>  JSON Schema"; exit 0 ;;
esac
IFS= read -r prompt
case "$prompt" in
  *'Reply with {'*'ok'*'true}.'*) echo '{"type":"result","session_id":"hello","structured_output":{"ok":true}}'; exit 0 ;;
  *'You are the leader on Lykeion study'*)
    while [ "$#" -gt 0 ]; do
      if [ "$1" = "--mcp-config" ]; then mcp_config=$2; break; fi
      shift
    done
    ticket=$(printf '%s\n' "$prompt" | sed -nE 's/.*Call member_result with ticket ([0-9a-f-]+) to retrieve its result.*/\1/p')
    LYK_CAPACITY_MCP_CONFIG="$mcp_config" LYK_CAPACITY_TICKET="$ticket" team-capacity-helper -test.run '^TestTeamCapacityMCPHelper$' >&2 || exit 1
    ;;
  *'You are the member-1 on Lykeion study'*) ;;
  *) exit 1 ;;
esac
echo '{"type":"result","session_id":"capacity","is_error":false,"structured_output":{"status":"done","answer":"No sources qualified.","reason":null,"replies":[],"papers":[],"datasets":[],"no_qualifying":{"reason":"The fixture contains no sources."}}}'
