#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

cat > "$TMP/iptables" <<'STUB'
#!/usr/bin/env bash
printf '%q ' "$@" >> "$IPTABLES_LOG"
printf '\n' >> "$IPTABLES_LOG"
if [[ ${2:-} == -S ]]; then
  grep -F -- "-N ${3:-}" "$IPTABLES_LOG" >/dev/null
  exit $?
fi
if [[ ${2:-} == -C ]]; then
  case ${3:-} in
    DOCKER-USER)
      grep -F -- "-I DOCKER-USER 1 -i ${5:-} -j ${7:-}" "$IPTABLES_LOG" >/dev/null
      exit $?
      ;;
    INPUT)
      grep -F -- "-I INPUT 1 -i ${5:-} -j ${7:-}" "$IPTABLES_LOG" >/dev/null
      exit $?
      ;;
    FORWARD)
      grep -F -- '-I FORWARD 1 -j DOCKER-USER' "$IPTABLES_LOG" >/dev/null
      exit $?
      ;;
    GW-AGENT-EGRESS)
      if [[ ${4:-} == -j && ${5:-} == RETURN ]]; then
        grep -F -- '-A GW-AGENT-EGRESS -j RETURN' "$IPTABLES_LOG" >/dev/null
      else
        grep -F -- "-I GW-AGENT-EGRESS 1 ${4:-} ${5:-} ${6:-} ${7:-}" "$IPTABLES_LOG" >/dev/null ||
          grep -F -- "-A GW-AGENT-EGRESS ${4:-} ${5:-} ${6:-} ${7:-}" "$IPTABLES_LOG" >/dev/null
      fi
      exit $?
      ;;
  esac
fi
exit 0
STUB
chmod +x "$TMP/iptables"

IPTABLES_BIN="$TMP/iptables" IPTABLES_LOG="$TMP/commands" GW_AGENT_BRIDGE=gw-test-br GW_AGENT_EGRESS_READY_DIR="$TMP/ready" \
  "$ROOT/deploy/host/agent-egress-firewall.sh" apply >/dev/null
grep -F -- '-I GW-AGENT-EGRESS 1 -d 172.16.0.0/12 -j DROP' "$TMP/commands" >/dev/null
grep -F -- '-I GW-AGENT-EGRESS 1 -d 169.254.0.0/16 -j DROP' "$TMP/commands" >/dev/null
grep -F -- '-I DOCKER-USER 1 -i gw-test-br -j GW-AGENT-EGRESS' "$TMP/commands" >/dev/null
grep -F -- '-I INPUT 1 -i gw-test-br -j GW-AGENT-EGRESS' "$TMP/commands" >/dev/null
grep -Fx -- 'bridge=gw-test-br' "$TMP/ready/ready" >/dev/null
IPTABLES_BIN="$TMP/iptables" IPTABLES_LOG="$TMP/commands" GW_AGENT_BRIDGE=gw-test-br GW_AGENT_EGRESS_READY_DIR="$TMP/ready" \
  "$ROOT/deploy/host/agent-egress-firewall.sh" check >/dev/null

if IPTABLES_BIN="$TMP/iptables" IPTABLES_LOG="$TMP/commands" GW_AGENT_BRIDGE=too-long-interface-name \
  "$ROOT/deploy/host/agent-egress-firewall.sh" apply >/dev/null 2>&1; then
  echo "expected an invalid bridge name to be rejected" >&2
  exit 1
fi

echo "agent egress firewall rule generation checks passed"
