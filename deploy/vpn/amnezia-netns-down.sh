#!/bin/sh
# AmneziaWG netns teardown for TgNotifBot. Idempotent, root required.
set -eu

NS=tgawg
VETH_HOST=tgawg-vh
SUBNET=10.200.0.0/30

[ "$(id -u)" = "0" ] || { echo "run as root" >&2; exit 1; }

# Tunnel down (if the ns still exists and the link is there).
if ip netns list | awk '{print $1}' | grep -qx "$NS" && \
   ip -n "$NS" link show tgnotifbot >/dev/null 2>&1; then
  ip netns exec "$NS" awg-quick down tgnotifbot || true
fi

# NAT/forward rules out.
iptables -t nat -D POSTROUTING -s "$SUBNET" -j MASQUERADE 2>/dev/null || true
iptables -D FORWARD -i "$VETH_HOST" -j ACCEPT 2>/dev/null || true
iptables -D FORWARD -o "$VETH_HOST" -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT 2>/dev/null || true

# Veth + netns out.
ip link show "$VETH_HOST" >/dev/null 2>&1 && ip link del "$VETH_HOST" || true
ip netns del "$NS" 2>/dev/null || true
rm -f "/etc/netns/$NS/resolv.conf"

echo "netns $NS down."
