#!/bin/sh
# Unit tests for amnezia-netns-up.sh --sanitize-only (no root, no netns).
# Covers: DNS/Table stripping, ::/0 stripping (default) and AllowedIPs
# replacement via TUNNEL_ROUTES (first line replaced, rest dropped,
# appended when absent). Run: sh deploy/vpn/test-sanitize.sh
set -eu

cd "$(dirname "$0")"
UP=./amnezia-netns-up.sh
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

CONF_IN="$TMP/conf.awg"
OUT="$TMP/out.conf"

fail() {
  echo "FAIL: $1" >&2
  exit 1
}

assert_grep() {
  grep -qFx -- "$1" "$OUT" 2>/dev/null || fail "$2"
}

assert_no() {
  ! grep -qFix -- "$1" "$OUT" 2>/dev/null || fail "$2"
}

make_conf() {
  cat > "$CONF_IN"
}

# --- 1. default (unset TUNNEL_ROUTES): strip DNS/Table and ::/0 only -------
make_conf <<'EOF'
[Interface]
Address = 10.7.0.5/32
PrivateKey = AAAA =
DNS = 1.1.1.1
Jc = 3

[Peer]
PublicKey = BBBB =
AllowedIPs = 0.0.0.0/0, ::/0
Endpoint = 203.0.113.7:51820
PersistentKeepalive = 25
EOF

TUNNEL_ROUTES= sh "$UP" --sanitize-only "$CONF_IN" "$OUT"

assert_grep "PrivateKey = AAAA =" "default: PrivateKey kept"
assert_grep "[Interface]" "default: section kept"
assert_no "DNS = 1.1.1.1" "default: DNS dropped"
assert_grep "AllowedIPs = 0.0.0.0/0" "default: v4 allowedips kept"
assert_no "AllowedIPs = 0.0.0.0/0, ::/0" "default: ::/0 stripped"
assert_no "table directive" "default: Table dropped"

# --- 2. TUNNEL_ROUTES replaces the first AllowedIPs, drops the rest --------
make_conf <<'EOF'
[Interface]
Address = 10.7.0.5/32
PrivateKey = AAAA =
DNS = 1.1.1.1

[Peer]
PublicKey = BBBB =
AllowedIPs = 0.0.0.0/0
AllowedIPs = 10.0.0.0/8
Endpoint = 203.0.113.7:51820
EOF

TUNNEL_ROUTES="149.154.160.0/20,1.1.1.1/32" sh "$UP" --sanitize-only "$CONF_IN" "$OUT"

assert_grep "AllowedIPs = 149.154.160.0/20,1.1.1.1/32" "override: AllowedIPs replaced"
assert_no "AllowedIPs = 0.0.0.0/0" "override: full-tunnel line dropped"
assert_no "AllowedIPs = 10.0.0.0/8" "override: second AllowedIPs dropped"
assert_no "DNS = 1.1.1.1" "override: DNS dropped"
assert_grep "Endpoint = 203.0.113.7:51820" "override: Endpoint kept"
assert_grep "PublicKey = BBBB =" "override: peer kept"

# --- 3. space-separated TUNNEL_ROUTES is normalized to commas --------------
make_conf <<'EOF'
[Peer]
PublicKey = BBBB =
AllowedIPs = 0.0.0.0/0
EOF

TUNNEL_ROUTES="149.154.160.0/20 1.1.1.1/32" sh "$UP" --sanitize-only "$CONF_IN" "$OUT"

assert_grep "AllowedIPs = 149.154.160.0/20,1.1.1.1/32" "spaces: normalized to commas"

# --- 4. TUNNEL_ROUTES appends when the config has no AllowedIPs ------------
make_conf <<'EOF'
[Interface]
PrivateKey = AAAA =
DNS = 1.1.1.1

[Peer]
PublicKey = BBBB =
Endpoint = 203.0.113.7:51820
EOF

TUNNEL_ROUTES="149.154.160.0/20" sh "$UP" --sanitize-only "$CONF_IN" "$OUT"

assert_grep "AllowedIPs = 149.154.160.0/20" "no-allowedips: appended"

# --- 4. empty string TUNNEL_ROUTES behaves as unset -------------------------
echo "AllowedIPs = 0.0.0.0/0, ::/0" > "$CONF_IN"
TUNNEL_ROUTES= sh "$UP" --sanitize-only "$CONF_IN" "$OUT"
assert_grep "AllowedIPs = 0.0.0.0/0" "empty env: v4 kept"
assert_no "0.0.0.0/0, ::/0" "empty env: v6 stripped"

echo "test-sanitize: all checks passed"
