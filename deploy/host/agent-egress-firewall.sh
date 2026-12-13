#!/usr/bin/env bash
set -euo pipefail

# Restrict only containers on the gateway's provider-access bridge. Provider egress remains
# available; private, local, link-local, special-use and multicast destinations are denied.
BRIDGE=${GW_AGENT_BRIDGE:-gw-agents-br}
CHAIN=GW-AGENT-EGRESS
IPTABLES=${IPTABLES_BIN:-iptables}
READY_DIR=${GW_AGENT_EGRESS_READY_DIR:-/run/ai-gateway-agent-egress}
READY_FILE=$READY_DIR/ready

if [[ ! $BRIDGE =~ ^[a-zA-Z0-9_.-]{1,15}$ ]]; then
  echo "invalid agent bridge interface name" >&2
  exit 2
fi

blocked_destinations=(
  0.0.0.0/8
  10.0.0.0/8
  100.64.0.0/10
  127.0.0.0/8
  169.254.0.0/16
  172.16.0.0/12
  192.0.0.0/24
  192.0.2.0/24
  192.168.0.0/16
  198.18.0.0/15
  198.51.100.0/24
  203.0.113.0/24
  224.0.0.0/4
  240.0.0.0/4
)

rule_exists() {
  "$IPTABLES" -w -C "$@" >/dev/null 2>&1
}

ensure_chain() {
  "$IPTABLES" -w -S "$CHAIN" >/dev/null 2>&1 || "$IPTABLES" -w -N "$CHAIN"
  for destination in "${blocked_destinations[@]}"; do
    rule_exists "$CHAIN" -d "$destination" -j DROP || "$IPTABLES" -w -I "$CHAIN" 1 -d "$destination" -j DROP
  done
  rule_exists "$CHAIN" -j RETURN || "$IPTABLES" -w -A "$CHAIN" -j RETURN
  "$IPTABLES" -w -S DOCKER-USER >/dev/null 2>&1 || "$IPTABLES" -w -N DOCKER-USER
  rule_exists FORWARD -j DOCKER-USER || "$IPTABLES" -w -I FORWARD 1 -j DOCKER-USER
  rule_exists DOCKER-USER -i "$BRIDGE" -j "$CHAIN" || "$IPTABLES" -w -I DOCKER-USER 1 -i "$BRIDGE" -j "$CHAIN"
  rule_exists INPUT -i "$BRIDGE" -j "$CHAIN" || "$IPTABLES" -w -I INPUT 1 -i "$BRIDGE" -j "$CHAIN"
}

check_chain() {
  rule_exists FORWARD -j DOCKER-USER || {
    echo "missing FORWARD hook for DOCKER-USER" >&2
    return 1
  }
  rule_exists DOCKER-USER -i "$BRIDGE" -j "$CHAIN" || {
    echo "missing DOCKER-USER hook for $BRIDGE" >&2
    return 1
  }
  rule_exists INPUT -i "$BRIDGE" -j "$CHAIN" || {
    echo "missing INPUT hook for $BRIDGE" >&2
    return 1
  }
  for destination in "${blocked_destinations[@]}"; do
    rule_exists "$CHAIN" -d "$destination" -j DROP || {
      echo "missing private-destination deny rule for $destination" >&2
      return 1
    }
  done
  rule_exists "$CHAIN" -j RETURN || {
    echo "missing final return rule in $CHAIN" >&2
    return 1
  }
}

write_ready() {
  mkdir -p "$READY_DIR"
  local temporary="$READY_DIR/.ready.$$"
  printf 'bridge=%s\n' "$BRIDGE" > "$temporary"
  chmod 0644 "$temporary"
  mv -f "$temporary" "$READY_FILE"
}

check_ready() {
  [[ -r "$READY_FILE" ]] && [[ $(<"$READY_FILE") == "bridge=$BRIDGE" ]] || {
    echo "agent egress readiness marker is missing or mismatched" >&2
    return 1
  }
}

case "${1:-apply}" in
  apply)
    command -v "$IPTABLES" >/dev/null || { echo "iptables is required" >&2; exit 1; }
    ensure_chain
    check_chain
    write_ready
    echo "provider bridge $BRIDGE can reach public destinations; private and special-use IPv4 ranges are blocked"
    ;;
  check)
    command -v "$IPTABLES" >/dev/null || { echo "iptables is required" >&2; exit 1; }
    check_chain
    check_ready
    echo "egress guard active for $BRIDGE"
    ;;
  remove)
    rm -f "$READY_FILE"
    if rule_exists DOCKER-USER -i "$BRIDGE" -j "$CHAIN"; then "$IPTABLES" -w -D DOCKER-USER -i "$BRIDGE" -j "$CHAIN"; fi
    if rule_exists INPUT -i "$BRIDGE" -j "$CHAIN"; then "$IPTABLES" -w -D INPUT -i "$BRIDGE" -j "$CHAIN"; fi
    if "$IPTABLES" -w -S "$CHAIN" >/dev/null 2>&1; then
      "$IPTABLES" -w -F "$CHAIN"
      "$IPTABLES" -w -X "$CHAIN"
    fi
    ;;
  *)
    echo "usage: $0 [apply|check|remove]" >&2
    exit 2
    ;;
esac
