#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 SukramJ.
#
# The add-on entrypoint script/run.sh under a stub bashio (SR-P3-test-10):
# decision 16's add-on half — the token drawn into /data/api_token (64 hex
# digits, mode 0600), its copy to /config/api_token, a malformed token
# drawn again, the stop when no token can be drawn — and the option
# mapping onto the daemon's environment, lists included (#45).
#
# run.sh runs under the Supervisor with fixed paths; the test runs a copy
# whose /data, /config and /usr/bin/fabric-server point into a temporary
# directory (each anchor asserted), with bashio's functions stubbed and the
# daemon replaced by a script that records its environment.
#
#   test/addon/run_test.sh        (make test-addon, part of make ci)
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

failures=0
fail() {
	echo "FAIL: $*"
	failures=$((failures + 1))
}

# The script under test, its fixed paths moved into the case's directory
# ($T, set by each case). Every anchor must be present, so a renamed path
# in run.sh fails here instead of escaping the stub.
# shellcheck disable=SC2016 # ${T} is expanded in the copy, not here
sed_expr=(-e 's|/data/|${T}/data/|g' -e 's|"/data"|"${T}/data"|g' -e 's|/config/|${T}/config/|g'
	-e 's|-d /config |-d "${T}/config" |g' -e 's|exec /usr/bin/fabric-server|exec "${T}/bin/fabric-server"|')
for anchor in '/data/api_token' '"/data"' '/config/api_token' '-d /config ' 'exec /usr/bin/fabric-server'; do
	grep -qF -- "$anchor" "$root/script/run.sh" || {
		echo "run.sh no longer contains $anchor: update test/addon/run_test.sh"
		exit 1
	}
done
sed "${sed_expr[@]}" "$root/script/run.sh" >"$work/run.sh"

# The stub bashio: options from $T/options (key=value; a list key repeats
# its line), printed as bashio prints them (a list one entry per line, no
# newline after the last).
cat >"$work/bashio.sh" <<'EOF'
bashio::log.info() { echo "INFO: $*"; }
bashio::exit.nok() { echo "NOK: $*"; exit 1; }
bashio::config() {
	local v
	v=$(sed -n "s/^$1=//p" "$T/options")
	[[ -n "$v" ]] || v=null
	printf '%s' "$v"
}
bashio::config.has_value() {
	local v
	v=$(bashio::config "$1")
	[[ "$v" != null && -n "$v" ]]
}
EOF

# run_case <name> [setup commands…]: a fresh $T, the default options, the
# setup, then run.sh; its output in $T/out, its status in $status.
new_case() {
	T="$work/$1"
	export T
	mkdir -p "$T/data" "$T/config" "$T/bin" "$T/path"
	cat >"$T/options" <<'EOF'
port=5580
log_level=info
enable_test_net_dcl=false
keep_onboarding_codes=false
bridge=false
bridge_port=5540
EOF
	cat >"$T/bin/fabric-server" <<'EOF'
#!/usr/bin/env bash
env | grep '^FABRIC_SERVER_' | sort >"$T/daemon.env"
EOF
	chmod +x "$T/bin/fabric-server"
	# No hassio gateway on the test host: ip shows nothing.
	printf '#!/bin/sh\nexit 0\n' >"$T/path/ip"
	chmod +x "$T/path/ip"
}
run() {
	status=0
	PATH="$T/path:$PATH" bash -c 'set -e; source "$1"; source "$2"' _ "$work/bashio.sh" "$work/run.sh" >"$T/out" 2>&1 || status=$?
}
mode() { stat -c %a "$1"; }
hex64() { grep -qxE '[0-9a-f]{64}' "$1"; }

# 1. First start: the token is drawn, kept private, copied, and the daemon
# gets the environment.
new_case first
printf 'surface_extensions=BD-chip-Thermostat-Events\nsurface_extensions=BD-chip-Valve-RulesInServer\nbluetooth_proxies=10.0.0.5,key1\nbluetooth_proxies=10.0.0.6\n' >>"$T/options"
run
[[ $status -eq 0 ]] || fail "first start: status $status: $(cat "$T/out")"
hex64 "$T/data/api_token" || fail "first start: /data/api_token is not 64 hex digits"
[[ $(mode "$T/data/api_token") == 600 ]] || fail "first start: /data/api_token mode $(mode "$T/data/api_token"), want 600"
cmp -s "$T/data/api_token" "$T/config/api_token" || fail "first start: /config/api_token is not the token"
[[ $(mode "$T/config/api_token") == 600 ]] || fail "first start: /config/api_token mode $(mode "$T/config/api_token"), want 600"
[[ -f "$T/daemon.env" ]] || fail "first start: the daemon was not started"
tok=$(cat "$T/data/api_token")
grep -qF "$tok" "$T/out" && fail "first start: the token is in the log"
grep -qxF "FABRIC_SERVER_TOKEN_FILE=$T/data/api_token" "$T/daemon.env" || fail "first start: FABRIC_SERVER_TOKEN_FILE not passed"
grep -qxF 'FABRIC_SERVER_LISTEN=127.0.0.1:5580' "$T/daemon.env" || fail "first start: FABRIC_SERVER_LISTEN"
grep -qxF 'FABRIC_SERVER_BRIDGE_EXTENSIONS=BD-chip-Thermostat-Events,BD-chip-Valve-RulesInServer' "$T/daemon.env" ||
	fail "first start: the last list entry is lost (#45): $(grep EXTENSIONS "$T/daemon.env")"
grep -qxF 'FABRIC_SERVER_WEB=0.0.0.0:8099' "$T/daemon.env" || fail "first start: FABRIC_SERVER_WEB without the hassio gateway"
grep -q 'key1' "$T/out" && fail "first start: a Bluetooth proxy key is in the log"
grep -qx 'INFO: Bluetooth proxies: 2' "$T/out" || fail "first start: the proxy count"
grep -qE '^FABRIC_SERVER_TOKEN=' "$T/daemon.env" && fail "first start: the token is in the environment"

# 2. A later start keeps the token and rewrites a copy that differs.
new_case keep
printf '%064d\n' 0 | tr 0 a >"$T/data/api_token"
chmod 600 "$T/data/api_token"
echo stale >"$T/config/api_token"
before=$(cat "$T/data/api_token")
run
[[ $status -eq 0 ]] || fail "keep: status $status: $(cat "$T/out")"
[[ $(cat "$T/data/api_token") == "$before" ]] || fail "keep: a valid token was drawn again"
cmp -s "$T/data/api_token" "$T/config/api_token" || fail "keep: the differing copy was not rewritten"

# 3. A malformed token (a failed earlier draw) is drawn again.
new_case malformed
printf 'abc\n' >"$T/data/api_token"
run
[[ $status -eq 0 ]] || fail "malformed: status $status: $(cat "$T/out")"
hex64 "$T/data/api_token" || fail "malformed: the token was not drawn again"

# 4. No token can be drawn: the add-on stops, no token file, no daemon.
new_case nodraw
printf '#!/bin/sh\nexit 1\n' >"$T/path/od"
chmod +x "$T/path/od"
run
[[ $status -ne 0 ]] || fail "nodraw: run.sh went on without a token"
grep -q 'NOK: Could not draw an API token' "$T/out" || fail "nodraw: no refusal line: $(cat "$T/out")"
[[ ! -e "$T/data/api_token" && ! -e "$T/data/api_token.new" ]] || fail "nodraw: a token file was left"
[[ ! -e "$T/daemon.env" ]] || fail "nodraw: the daemon was started"

# 5. No config folder (an older manifest without the map): no copy, the
# daemon starts.
new_case noconfig
rmdir "$T/config"
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "noconfig: status $status: $(cat "$T/out")"

if [[ $failures -ne 0 ]]; then
	echo "run.sh: $failures failure(s)"
	exit 1
fi
echo "run.sh: token drawn, kept, redrawn and refused; options mapped (5 cases)"
