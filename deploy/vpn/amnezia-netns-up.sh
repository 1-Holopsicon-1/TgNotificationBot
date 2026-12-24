#!/bin/sh
# AmneziaWG netns bring-up for TgNotifBot (variant: netns + tunnel inside).
# Creates netns "tgawg", its veth pair, NAT for tunnel-outer packets, DNS,
# and runs the sanitized AWG tunnel inside the namespace.
# Idempotent: safe to re-run. Root required.
#
# Usage: amnezia-netns-up.sh [CONFIG_PATH]
#   CONFIG_PATH (default /etc/tgnotifbot/awg.conf) — original client config
#   with PrivateKey/Endpoint/AWG params. Its DNS line is replaced by the
#   namespace resolv.conf; Table directives are dropped; secrets stay in /etc.
#
# Env:
#   TUNNEL_ROUTES="cidr1,cidr2,..." — replace AllowedIPs with this list, so
#     the tunnel carries ONLY these routes (e.g. Telegram ranges + DNS and
#     never the schedule site, which must always go direct). Comma-
#     separated (the awg config format); space-separated values are
#     normalized to commas for systemd Environment= convenience.
#     Default: empty, i.e. the original client AllowedIPs (full tunnel)
#     with `::/0` stripped.
#     Note: with TUNNEL_ROUTES set the namespace default route stays direct
#     (via the veth), so any IP outside the listed ranges bypasses the tunnel.
#
# Testing the sanitize step without root or networking:
#   TUNNEL_ROUTES="1.2.3.0/24" ./amnezia-netns-up.sh --sanitize-only CONF OUT
set -eu

NS=tgawg
VETH_HOST=tgawg-vh
VETH_NS=tgawg-vn
SUBNET=10.200.0.0/30
HOST_IP=10.200.0.1
NS_IP=10.200.0.2
SANITIZED_NAME=tgnotifbot.conf
# awg-quick's config search dir differs between builds (classic /awg/,
# newer /amneziawg/): install the sanitized copy into both, it will find one.
CONF_DIRS="/etc/amnezia/amneziawg /etc/amnezia/awg"
readonly NS VETH_HOST VETH_NS SUBNET HOST_IP NS_IP SANITIZED_NAME CONF_DIRS

# Sanitized copy: drop DNS line (namespace resolv.conf handles DNS) and
# drop any Table directive (this awg-quick build passes it raw to `awg
# setconf`, which errors; inside the netns auto-routes are safe anyway —
# they live in the namespace, the host table is never touched).
# Also strip `::/0` from AllowedIPs: the namespace is deliberately IPv6-off,
# and awg-quick aborts ("IPv6 is disabled on nexthop device") on v6 routes.
# With TUNNEL_ROUTES set, AllowedIPs is replaced outright by that list
# (first AllowedIPs line replaced, the rest dropped; appended if absent).
# The awg config parser wants COMMA-separated CIDRs; a space-separated
# value (systemd Environment= style) is normalized to commas.
sanitize_config() {
  CONFIG_PATH=$1
  OUT_PATH=$2
  awk -v oroutes="$TUNNEL_ROUTES" '
    BEGIN {
      gsub(/[[:space:]]+/, ",", oroutes);
      gsub(/,+/, ",", oroutes);
    }
    tolower($1) == "dns" { next }
    tolower($1) == "table" { next }
    tolower($1) == "allowedips" {
      if (oroutes != "") {
        if (!done) { print "AllowedIPs = " oroutes; done = 1 }
        next
      }
      gsub(/,?[ ]*::\/0/, "")
    }
    { print }
    END { if (oroutes != "" && !done) print "AllowedIPs = " oroutes }
  ' "$CONFIG_PATH" > "$OUT_PATH"
}

# --sanitize-only: produce the sanitized config and exit — no root, no netns,
# used by test-sanitize.sh (and handy for eyeballing before a tunnel up).
if [ "${1:-}" = "--sanitize-only" ]; then
  shift
  [ $# -eq 2 ] || { echo "usage: $0 --sanitize-only CONFIG_PATH OUT_PATH" >&2; exit 2; }
  sanitize_config "$1" "$2"
  exit 0
fi

[ "$(id -u)" = "0" ] || { echo "run as root" >&2; exit 1; }

CONFIG_PATH=${1:-/etc/tgnotifbot/awg.conf}
[ -f "$CONFIG_PATH" ] || { echo "config not found: $CONFIG_PATH" >&2; exit 1; }
command -v awg-quick >/dev/null || { echo "awg-quick not installed (amneziawg-tools)" >&2; exit 1; }

mkdir -p $CONF_DIRS

# 1. Sanitized copy.
sanitize_config "$CONFIG_PATH" "$SANITIZED_NAME.tmp"
chmod 600 "$SANITIZED_NAME.tmp"
for d in $CONF_DIRS; do
  mkdir -p "$d"
  install -m 600 "$SANITIZED_NAME.tmp" "$d/$SANITIZED_NAME"
done
rm -f "$SANITIZED_NAME.tmp"

# 2. Netns (idempotent).
if ! ip netns list | awk '{print $1}' | grep -qx "$NS"; then
  ip netns add "$NS"
fi
ip -n "$NS" link set lo up

# 3. ns sysctls: IPv6 off (config may carry ::/0 we do not serve inside),
#    rp_filter loose.
ip netns exec "$NS" sysctl -qw net.ipv6.conf.all.disable_ipv6=1
ip netns exec "$NS" sysctl -qw net.ipv6.conf.default.disable_ipv6=1
ip netns exec "$NS" sysctl -qw net.ipv4.conf.all.rp_filter=0

# 4. Veth pair (host <-> ns), host .1 / ns .2. The in-ns default route stays
#    direct (via the veth): with TUNNEL_ROUTES set, the tunnel only receives
#    its explicit ranges and everything else (e.g. the schedule site) is
#    structurally unable to enter the tunnel.
if ! ip link show "$VETH_HOST" >/dev/null 2>&1; then
  ip link add "$VETH_HOST" type veth peer name "$VETH_NS"
  ip link set "$VETH_NS" netns "$NS"
  ip addr add "$HOST_IP/30" dev "$VETH_HOST"
  ip link set "$VETH_HOST" up
  ip -n "$NS" addr add "$NS_IP/30" dev "$VETH_NS"
  ip -n "$NS" link set "$VETH_NS" up
  ip -n "$NS" route add default via "$HOST_IP"
fi

# 5. Host forwarding + NAT for the tunnel-outer packets (veth -> WAN).
sysctl -qw net.ipv4.ip_forward=1
WAN_IF=$(ip route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<=NF;i++) if ($i=="dev"){print $(i+1); exit}}')
[ -n "$WAN_IF" ] || { echo "cannot detect WAN interface" >&2; exit 1; }
iptables -t nat -C POSTROUTING -s "$SUBNET" -o "$WAN_IF" -j MASQUERADE 2>/dev/null || \
  iptables -t nat -A POSTROUTING -s "$SUBNET" -o "$WAN_IF" -j MASQUERADE
iptables -C FORWARD -i "$VETH_HOST" -j ACCEPT 2>/dev/null || \
  iptables -A FORWARD -i "$VETH_HOST" -j ACCEPT
iptables -C FORWARD -o "$VETH_HOST" -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT 2>/dev/null || \
  iptables -A FORWARD -o "$VETH_HOST" -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT

# 6. DNS inside the ns (ip netns exec bind-mounts /etc/netns/NS/* over /etc/*).
mkdir -p "/etc/netns/$NS"
printf 'nameserver 1.1.1.1\nnameserver 1.0.0.1\n' > "/etc/netns/$NS/resolv.conf"

# 7. Tunnel inside the ns (idempotent). Load the kernel module first: a
#    freshly switched system keeps /lib/modules at the booted generation, so
#    plain `modprobe` misses the just-deployed module; the NixOS merged
#    kernel-modules tree of the current system has it (with modules.dep).
#    On Debian-style installs plain modprobe works out of the box.
load_awg_module() {
  modprobe amneziawg 2>/dev/null && return 0
  for d in /run/current-system/kernel-modules /run/booted-system/kernel-modules; do
    if [ -f "$d/lib/modules/$(uname -r)/modules.dep" ]; then
      modprobe -d "$d" amneziawg 2>/dev/null && return 0
    fi
  done
  return 1
}
load_awg_module || echo "warning: amneziawg kernel module not loaded (userspace fallback applies)" >&2

if ! ip -n "$NS" link show tgnotifbot >/dev/null 2>&1; then
  ip netns exec "$NS" awg-quick up tgnotifbot
fi

# 8. Sanity check (non-fatal: some servers block ICMP).
if ip netns exec "$NS" ping -c1 -W3 1.1.1.1 >/dev/null 2>&1; then
  echo "netns $NS up, tunnel reachable."
else
  echo "netns $NS up; ping check failed (ICMP may be blocked — check journal: ip netns exec $NS awg show)" >&2
fi
if [ -n "$TUNNEL_ROUTES" ]; then
  echo "netns routes (tunnel should be narrow, default via $HOST_IP):"
  ip -n "$NS" route show
fi
