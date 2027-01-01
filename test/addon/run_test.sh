#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
#
# The add-on entrypoint script/run.sh under a stub bashio: the token drawn
# into /data/api_token (64 hex digits, mode 0600), its copy to
# /config/api_token, a malformed token drawn again, the stop when no token can
# be drawn; the option mapping onto the daemon's environment, lists included
# (#45), the folders revocation-sets and certificates of the config folder,
# passed when they are there, and seal_databases (#84): the key drawn into /config/seal.key, kept,
# never drawn over sealed stores, the refusals, and the rotation through
# seal.key.previous, which the add-on performs itself from seal.key.new and
# refuses while seal.key.previous is still there.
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
for anchor in '/data/api_token' '"/data"' '/config/api_token' '-d /config ' 'exec /usr/bin/fabric-server' '/config/seal.key' '/config/seal.key.previous' '/config/seal.key.new' '/data/sealed' '/config/revocation-sets' '/config/certificates'; do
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
bashio::log.warning() { echo "WARN: $*"; }
bashio::exit.nok() { echo "NOK: $*"; exit 1; }
bashio::config() {
	local v
	if [[ -s "$T/api_down" ]]; then # one line per request that fails
		sed -i 1d "$T/api_down"
		echo "ERROR: Something went wrong contacting the API" >&2
		return 1
	fi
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
disable_ota=false
dcl_offline=true
regulatory_location=indoor
country_code=DE
primary_interface=eth0
enable_time_sync=true
time_zone=Europe/Berlin
custom_cluster_poll_interval=300
disable_thread_table_refresh=true
thread_diagnostics=true
thread_rest_probe_port=8080
keep_onboarding_codes=false
seal_databases=false
bridge=false
bridge_port=5540
EOF
	cat >"$T/bin/fabric-server" <<'EOF'
#!/usr/bin/env bash
env | grep '^FABRIC_SERVER_' | sort >"$T/daemon.env"
EOF
	chmod +x "$T/bin/fabric-server"
	# The hassio gateway, as on a Home Assistant host.
	printf '#!/bin/sh\necho "    inet 172.30.32.1/23 brd 172.30.33.255 scope global hassio"\n' >"$T/path/ip"
	chmod +x "$T/path/ip"
	# The waits of run.sh pass at once and are counted.
	# shellcheck disable=SC2016 # $1 is the stub's
	printf '#!/bin/sh\necho "$1" >>"%s"\n' "$T/sleeps" >"$T/path/sleep"
	chmod +x "$T/path/sleep"
}
# run runs run.sh with the options bashio sets for it (/usr/bin/bashio of the
# base image): a failure inside a pipe or a subshell ends the script.
run() {
	status=0
	PATH="$T/path:$PATH" bash -c 'set -o errexit -o errtrace -o nounset -o pipefail; shopt -s inherit_errexit; source "$1"; source "$2"' _ "$work/bashio.sh" "$work/run.sh" >"$T/out" 2>&1 || status=$?
}
mode() { stat -c %a "$1"; }
hex64() { grep -qxE '[0-9a-f]{64}' "$1"; }

# 1. First start: the token is drawn, kept private, copied, and the daemon
# gets the environment.
new_case first
printf '#!/bin/sh\nexit 0\n' >"$T/path/ip" # a host without the hassio gateway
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
grep -qxF 'FABRIC_SERVER_DISABLE_OTA=false' "$T/daemon.env" || fail "first start: FABRIC_SERVER_DISABLE_OTA"
grep -qxF 'FABRIC_SERVER_DCL_OFFLINE=true' "$T/daemon.env" || fail "first start: FABRIC_SERVER_DCL_OFFLINE"
grep -qxF 'FABRIC_SERVER_REGULATORY_LOCATION=indoor' "$T/daemon.env" || fail "first start: FABRIC_SERVER_REGULATORY_LOCATION"
grep -qxF 'FABRIC_SERVER_COUNTRY_CODE=DE' "$T/daemon.env" || fail "first start: FABRIC_SERVER_COUNTRY_CODE"
grep -qxF 'FABRIC_SERVER_PRIMARY_INTERFACE=eth0' "$T/daemon.env" || fail "first start: FABRIC_SERVER_PRIMARY_INTERFACE"
grep -qxF 'FABRIC_SERVER_ENABLE_TIME_SYNC=true' "$T/daemon.env" || fail "first start: FABRIC_SERVER_ENABLE_TIME_SYNC"
grep -qxF 'FABRIC_SERVER_TIME_ZONE=Europe/Berlin' "$T/daemon.env" || fail "first start: FABRIC_SERVER_TIME_ZONE"
grep -qxF 'FABRIC_SERVER_CUSTOM_CLUSTER_POLL_INTERVAL=300' "$T/daemon.env" || fail "first start: FABRIC_SERVER_CUSTOM_CLUSTER_POLL_INTERVAL"
grep -qxF 'FABRIC_SERVER_DISABLE_THREAD_TABLE_REFRESH=true' "$T/daemon.env" || fail "first start: FABRIC_SERVER_DISABLE_THREAD_TABLE_REFRESH"
grep -qxF 'FABRIC_SERVER_THREAD_DIAGNOSTICS=true' "$T/daemon.env" || fail "first start: FABRIC_SERVER_THREAD_DIAGNOSTICS"
grep -qxF 'FABRIC_SERVER_THREAD_REST_PROBE_PORT=8080' "$T/daemon.env" || fail "first start: FABRIC_SERVER_THREAD_REST_PROBE_PORT"
# No issue_url in the options (removed): only the copy is offered.
grep -qxF 'FABRIC_SERVER_ISSUE_URL=off' "$T/daemon.env" || fail "first start: FABRIC_SERVER_ISSUE_URL without issue_url"
grep -qxF 'FABRIC_SERVER_BRIDGE_EXTENSIONS=BD-chip-Thermostat-Events,BD-chip-Valve-RulesInServer' "$T/daemon.env" ||
	fail "first start: the last list entry is lost (#45): $(grep EXTENSIONS "$T/daemon.env")"
# Without the hassio gateway, where alone the Ingress reaches the pages, they
# are left out and the log says so; the daemon runs.
grep -q '^FABRIC_SERVER_WEB=' "$T/daemon.env" && fail "first start: the pages are served without the hassio gateway: $(grep '^FABRIC_SERVER_WEB=' "$T/daemon.env")"
grep -q '^WARN: .*172\.30\.32\.1.*web UI' "$T/out" || fail "first start: no warning that the web UI is not served"
[[ -s "$T/sleeps" ]] || fail "first start: run.sh did not wait for the hassio gateway"
# Only a Home Assistant administrator is the pages' admin: the daemon is told
# whose proxy it is, and the manifest says the same of the panel.
grep -qxF 'FABRIC_SERVER_WEB_ADMIN_SOURCE=172.30.32.2' "$T/daemon.env" || fail "first start: FABRIC_SERVER_WEB_ADMIN_SOURCE"
grep -qxF 'FABRIC_SERVER_WEB_ADMIN_HOMEASSISTANT=true' "$T/daemon.env" || fail "first start: FABRIC_SERVER_WEB_ADMIN_HOMEASSISTANT"
grep -qx 'panel_admin: true' "$root/addon/config.yaml" || fail "the manifest does not state panel_admin: true"
grep -q 'key1' "$T/out" && fail "first start: a Bluetooth proxy key is in the log"
grep -qx 'INFO: Bluetooth proxies: 2' "$T/out" || fail "first start: the proxy count"
grep -qE '^FABRIC_SERVER_TOKEN=' "$T/daemon.env" && fail "first start: the token is in the environment"
# The hot backup's socket is the one backup_pre and backup_post name.
grep -qxF 'FABRIC_SERVER_BACKUP_SOCKET=/run/fabric-server/backup.sock' "$T/daemon.env" || fail "first start: FABRIC_SERVER_BACKUP_SOCKET"
grep -qxF 'FABRIC_SERVER_SNAPSHOT_ON_STOP=true' "$T/daemon.env" || fail "first start: FABRIC_SERVER_SNAPSHOT_ON_STOP"
for hook in backup_pre backup_post; do
	grep -qE "^$hook: .*--backup-socket /run/fabric-server/backup\.sock\$" "$root/addon/config.yaml" ||
		fail "addon/config.yaml $hook does not name the daemon's backup socket"
done

# 2. A later start keeps the token and rewrites a copy that differs.
new_case keep
printf '%064d\n' 0 | tr 0 a >"$T/data/api_token"
chmod 600 "$T/data/api_token"
echo stale >"$T/config/api_token"
before=$(cat "$T/data/api_token")
echo 'issue_url=https://example.org/new?t={title}&b={body}' >>"$T/options"
run
[[ $status -eq 0 ]] || fail "keep: status $status: $(cat "$T/out")"
grep -qxF 'FABRIC_SERVER_ISSUE_URL=https://example.org/new?t={title}&b={body}' "$T/daemon.env" || fail "keep: FABRIC_SERVER_ISSUE_URL not passed"
[[ $(cat "$T/data/api_token") == "$before" ]] || fail "keep: a valid token was drawn again"
cmp -s "$T/data/api_token" "$T/config/api_token" || fail "keep: the differing copy was not rewritten"

# Options that saved options may lack, or have without a value (null): none is
# passed then, so the daemon's defaults apply and it starts. The list is run.sh's
# own calls of pass_option.
optional=$(sed -n "s/^pass_option '\([a-z_]*\)' FABRIC_SERVER_.*/\1/p" "$root/script/run.sh")
[[ $(wc -w <<<"$optional") -ge 4 ]] || fail "optional: found only: $optional"
for how in missing null; do
	new_case "optional-$how"
	for o in $optional; do
		sed -i "/^$o=/d" "$T/options"
		[[ $how == missing ]] || echo "$o=null" >>"$T/options"
	done
	run
	[[ $status -eq 0 ]] || fail "optional options $how: status $status: $(cat "$T/out")"
	for o in $optional; do
		grep -q "^FABRIC_SERVER_${o^^}=" "$T/daemon.env" && fail "optional options $how: $o passed all the same"
	done
done
# Every one of them has its default and an entry in both languages.
for o in $optional; do
	grep -qE "^  $o: " "$root/addon/config.yaml" || fail "$o: not in addon/config.yaml"
	for lang in en de; do
		grep -qE "^  $o:\$" "$root/addon/translations/$lang.yaml" || fail "$o: not in translations/$lang.yaml"
	done
done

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

# seal_on: the option set in $T/options (the default line replaced).
seal_on() { sed -i 's/^seal_databases=false$/seal_databases=true/' "$T/options"; }

# 6. Sealing off, no mark: no key, no key file passed.
new_case sealoff
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "sealoff: status $status: $(cat "$T/out")"
[[ ! -e "$T/config/seal.key" && ! -e "$T/data/sealed" ]] || fail "sealoff: a key or a mark was written"
grep -q '^FABRIC_SERVER_SEAL_KEY_FILE=' "$T/daemon.env" && fail "sealoff: a key file passed"

# 7. First sealed start: the key drawn (64 hex digits, 0600) in the
# config folder, the mark set, the key file passed, the key not logged.
new_case sealfirst
seal_on
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "sealfirst: status $status: $(cat "$T/out")"
hex64 "$T/config/seal.key" || fail "sealfirst: /config/seal.key is not 64 hex digits"
[[ $(mode "$T/config/seal.key") == 600 ]] || fail "sealfirst: seal.key mode $(mode "$T/config/seal.key"), want 600"
[[ -e "$T/data/sealed" ]] || fail "sealfirst: no mark"
grep -qxF "FABRIC_SERVER_SEAL_KEY_FILE=$T/config/seal.key" "$T/daemon.env" || fail "sealfirst: FABRIC_SERVER_SEAL_KEY_FILE not passed"
grep -qF "$(cat "$T/config/seal.key")" "$T/out" && fail "sealfirst: the key is in the log"
grep -q 'Created a new seal key' "$T/out" || fail "sealfirst: the new key not logged"

# 8. A later sealed start keeps the key (copied back with a loose mode:
# set to 0600) and the mark.
new_case sealkeep
seal_on
printf '%064d\n' 0 | tr 0 b >"$T/config/seal.key"
chmod 644 "$T/config/seal.key"
echo mark >"$T/data/sealed"
before=$(cat "$T/config/seal.key")
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "sealkeep: status $status: $(cat "$T/out")"
[[ $(cat "$T/config/seal.key") == "$before" ]] || fail "sealkeep: the key was replaced"
[[ $(mode "$T/config/seal.key") == 600 ]] || fail "sealkeep: seal.key mode $(mode "$T/config/seal.key"), want 600"
grep -q 'Created a new seal key' "$T/out" && fail "sealkeep: a new key logged"

# 9. Sealed stores, key missing (a restore without it, a deleted file):
# refused, no key drawn, no daemon.
new_case sealnokey
seal_on
echo mark >"$T/data/sealed"
run
[[ $status -ne 0 ]] || fail "sealnokey: run.sh went on without the key"
grep -q 'NOK: The databases are sealed, but the seal key .* is missing' "$T/out" || fail "sealnokey: no refusal line: $(cat "$T/out")"
[[ ! -e "$T/config/seal.key" && ! -e "$T/config/seal.key.new" && ! -e "$T/config/seal.key.draw" ]] || fail "sealnokey: a key was drawn over sealed stores"
[[ ! -e "$T/daemon.env" ]] || fail "sealnokey: the daemon was started"

# 10. The mark there, option turned off: the daemon decides, which refuses
# sealed stores without their key and opens those a failed first sealed start
# left in clear. The log says what to do; no reset is advised.
new_case sealturnedoff
echo mark >"$T/data/sealed"
printf '%064d\n' 0 | tr 0 b >"$T/config/seal.key"
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "sealturnedoff: the daemon was not asked: status $status: $(cat "$T/out")"
grep -q '^FABRIC_SERVER_SEAL_KEY_FILE=' "$T/daemon.env" && fail "sealturnedoff: a key file passed"
grep -q '^WARN: .*seal_databases.*on' "$T/out" || fail "sealturnedoff: no warning: $(cat "$T/out")"
grep -qi 'reset' "$T/out" && fail "sealturnedoff: a reset is advised: $(cat "$T/out")"
[[ -e "$T/data/sealed" ]] || fail "sealturnedoff: the mark is gone"

# 11. A malformed key file is refused, not replaced.
new_case sealbadkey
seal_on
echo 'not a key' >"$T/config/seal.key"
run
[[ $status -ne 0 ]] || fail "sealbadkey: run.sh went on with a malformed key"
grep -q 'NOK: The seal key .* is not 64 hex digits' "$T/out" || fail "sealbadkey: no refusal line: $(cat "$T/out")"
[[ $(cat "$T/config/seal.key") == 'not a key' ]] || fail "sealbadkey: the key file was replaced"
[[ ! -e "$T/daemon.env" ]] || fail "sealbadkey: the daemon was started"

# 12. No key can be drawn: refused, no key file, no mark.
new_case sealnodraw
seal_on
printf '#!/bin/sh\nexit 1\n' >"$T/path/od"
chmod +x "$T/path/od"
printf '%064d\n' 0 | tr 0 a >"$T/data/api_token"
run
[[ $status -ne 0 ]] || fail "sealnodraw: run.sh went on without a key"
grep -q 'NOK: Could not draw a seal key' "$T/out" || fail "sealnodraw: no refusal line: $(cat "$T/out")"
[[ ! -e "$T/config/seal.key" && ! -e "$T/config/seal.key.new" && ! -e "$T/config/seal.key.draw" && ! -e "$T/data/sealed" ]] || fail "sealnodraw: a key or a mark was left"

# 13. No config folder: sealing refused (nowhere to keep the key).
new_case sealnoconfig
seal_on
rmdir "$T/config"
run
[[ $status -ne 0 ]] || fail "sealnoconfig: run.sh went on without a config folder"
grep -q 'NOK: seal_databases needs the add-on config folder' "$T/out" || fail "sealnoconfig: no refusal line: $(cat "$T/out")"

# 14. Rotation: seal.key.previous beside a new seal.key is passed as the
# previous key (mode set to 0600), the new key as the key; neither is
# replaced, removed or logged.
new_case sealrotate
seal_on
echo mark >"$T/data/sealed"
printf '%064d\n' 0 | tr 0 b >"$T/config/seal.key"
printf '%064d\n' 0 | tr 0 c >"$T/config/seal.key.previous"
chmod 644 "$T/config/seal.key.previous"
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "sealrotate: status $status: $(cat "$T/out")"
grep -qxF "FABRIC_SERVER_SEAL_KEY_PREVIOUS_FILE=$T/config/seal.key.previous" "$T/daemon.env" || fail "sealrotate: the previous key file not passed"
grep -qxF "FABRIC_SERVER_SEAL_KEY_PREVIOUS_REMOVE=true" "$T/daemon.env" || fail "sealrotate: the daemon not asked to remove the previous key file"
grep -qxF "FABRIC_SERVER_SEAL_KEY_FILE=$T/config/seal.key" "$T/daemon.env" || fail "sealrotate: the key file not passed"
[[ $(mode "$T/config/seal.key.previous") == 600 ]] || fail "sealrotate: seal.key.previous mode $(mode "$T/config/seal.key.previous"), want 600"
[[ $(cat "$T/config/seal.key.previous") == "$(printf '%064d' 0 | tr 0 c)" ]] || fail "sealrotate: seal.key.previous changed"
grep -q 'Rotating the seal key' "$T/out" || fail "sealrotate: the rotation not logged"
grep -qE 'b{64}|c{64}' "$T/out" && fail "sealrotate: a key is in the log"
grep -q '^WARN: .*seal.key.previous is still there' "$T/out" || fail "sealrotate: no warning while seal.key.previous is there: $(cat "$T/out")"

# 15. seal.key moved away beside seal.key.previous (the hand rename of the
# old steps, or a lost key): refused, no key drawn (the stores rotated
# already are under the missing key).
new_case sealrotatedraw
seal_on
echo mark >"$T/data/sealed"
printf '%064d\n' 0 | tr 0 c >"$T/config/seal.key.previous"
run
[[ $status -ne 0 ]] || fail "sealrotatedraw: run.sh went on without seal.key"
grep -q 'NOK: The seal key .* is missing beside seal.key.previous' "$T/out" || fail "sealrotatedraw: no refusal line: $(cat "$T/out")"
[[ ! -e "$T/config/seal.key" && ! -e "$T/config/seal.key.new" ]] || fail "sealrotatedraw: a key was drawn"
[[ ! -e "$T/daemon.env" ]] || fail "sealrotatedraw: the daemon was started"

# 16. The same key in both files: refused (the daemon would refuse it too).
new_case sealrotatesame
seal_on
echo mark >"$T/data/sealed"
printf '%064d\n' 0 | tr 0 b >"$T/config/seal.key"
cp "$T/config/seal.key" "$T/config/seal.key.previous"
run
[[ $status -ne 0 ]] || fail "sealrotatesame: run.sh went on with the same key twice"
grep -q 'NOK: .*seal.key.previous holds the same key as seal.key' "$T/out" || fail "sealrotatesame: no refusal line: $(cat "$T/out")"
[[ ! -e "$T/daemon.env" ]] || fail "sealrotatesame: the daemon was started"

# 17. A malformed seal.key.previous: refused, nothing drawn or replaced.
new_case sealrotatebad
seal_on
echo mark >"$T/data/sealed"
echo 'not a key' >"$T/config/seal.key.previous"
run
[[ $status -ne 0 ]] || fail "sealrotatebad: run.sh went on with a malformed previous key"
grep -q 'NOK: The previous seal key .* is not 64 hex digits' "$T/out" || fail "sealrotatebad: no refusal line: $(cat "$T/out")"
[[ ! -e "$T/config/seal.key" ]] || fail "sealrotatebad: a key was drawn"
[[ $(cat "$T/config/seal.key.previous") == 'not a key' ]] || fail "sealrotatebad: seal.key.previous replaced"
[[ ! -e "$T/daemon.env" ]] || fail "sealrotatebad: the daemon was started"

# key b, c, d, e: four distinct keys of 64 hex digits.
key() { printf '%064d\n' 0 | tr 0 "$1"; }
# files_are <case> <key> <previous> <new>: each file holds that key ('-' absent).
files_are() {
	local c=$1 f want
	shift
	for f in seal.key seal.key.previous seal.key.new; do
		want=$1
		shift
		if [[ $want == - ]]; then
			[[ ! -e "$T/config/$f" ]] || fail "$c: $f is there, want absent"
		else
			[[ "$(cat "$T/config/$f" 2>/dev/null)" == "$(key "$want")" ]] || fail "$c: $f does not hold key $want"
		fi
	done
}

# 18. Rotation by seal.key.new: the add-on renames seal.key to
# seal.key.previous and seal.key.new to seal.key (both 0600), passes the
# previous key and asks for its removal; no warning in the start that
# rotates.
new_case sealnew
seal_on
echo mark >"$T/data/sealed"
key b >"$T/config/seal.key"
key d >"$T/config/seal.key.new"
chmod 644 "$T/config/seal.key" "$T/config/seal.key.new"
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "sealnew: status $status: $(cat "$T/out")"
files_are sealnew d b -
[[ $(mode "$T/config/seal.key") == 600 ]] || fail "sealnew: seal.key mode $(mode "$T/config/seal.key"), want 600"
[[ $(mode "$T/config/seal.key.previous") == 600 ]] || fail "sealnew: seal.key.previous mode $(mode "$T/config/seal.key.previous"), want 600"
grep -qxF "FABRIC_SERVER_SEAL_KEY_PREVIOUS_FILE=$T/config/seal.key.previous" "$T/daemon.env" || fail "sealnew: the previous key file not passed"
grep -qxF "FABRIC_SERVER_SEAL_KEY_PREVIOUS_REMOVE=true" "$T/daemon.env" || fail "sealnew: the daemon not asked to remove the previous key file"
grep -qxF "FABRIC_SERVER_SEAL_KEY_FILE=$T/config/seal.key" "$T/daemon.env" || fail "sealnew: the key file not passed"
grep -q 'renamed to seal.key.previous, seal.key.new to seal.key' "$T/out" || fail "sealnew: the renames not logged"
grep -q '^WARN:' "$T/out" && fail "sealnew: a warning in the rotating start: $(cat "$T/out")"
grep -qE 'b{64}|d{64}' "$T/out" && fail "sealnew: a key is in the log"

# 19. An unfinished rotation: the daemon kept seal.key.previous after
# case 18's rotation (the bridge off); the next start warns, and a second
# rotation requested then is refused with all three files unchanged.
run
[[ $status -eq 0 ]] || fail "sealnew, second start: status $status: $(cat "$T/out")"
grep -q '^WARN: .*seal.key.previous is still there' "$T/out" || fail "sealnew, second start: no warning: $(cat "$T/out")"
rm -f "$T/daemon.env"
key e >"$T/config/seal.key.new"
run
[[ $status -ne 0 ]] || fail "sealnew, second rotation: run.sh went on over a kept seal.key.previous"
grep -q 'NOK: The last rotation has not finished' "$T/out" || fail "sealnew, second rotation: no refusal line: $(cat "$T/out")"
files_are "sealnew, second rotation" d b e
[[ ! -e "$T/daemon.env" ]] || fail "sealnew, second rotation: the daemon was started"

# 20. seal.key.new while seal.key.previous is there (put by hand): refused,
# every file unchanged.
new_case sealnewprev
seal_on
echo mark >"$T/data/sealed"
key b >"$T/config/seal.key"
key c >"$T/config/seal.key.previous"
key d >"$T/config/seal.key.new"
run
[[ $status -ne 0 ]] || fail "sealnewprev: run.sh went on"
grep -q 'NOK: The last rotation has not finished' "$T/out" || fail "sealnewprev: no refusal line: $(cat "$T/out")"
files_are sealnewprev b c d
[[ ! -e "$T/daemon.env" ]] || fail "sealnewprev: the daemon was started"

# 21. A malformed seal.key.new: refused, nothing renamed.
new_case sealnewbad
seal_on
echo mark >"$T/data/sealed"
key b >"$T/config/seal.key"
echo 'not a key' >"$T/config/seal.key.new"
run
[[ $status -ne 0 ]] || fail "sealnewbad: run.sh went on with a malformed new key"
grep -q 'NOK: The new seal key .* is not 64 hex digits' "$T/out" || fail "sealnewbad: no refusal line: $(cat "$T/out")"
[[ "$(cat "$T/config/seal.key")" == "$(key b)" && ! -e "$T/config/seal.key.previous" ]] || fail "sealnewbad: seal.key moved"
[[ $(cat "$T/config/seal.key.new") == 'not a key' ]] || fail "sealnewbad: seal.key.new changed"
[[ ! -e "$T/daemon.env" ]] || fail "sealnewbad: the daemon was started"

# 22. seal.key.new the same as seal.key: refused, nothing renamed.
new_case sealnewsame
seal_on
echo mark >"$T/data/sealed"
key b >"$T/config/seal.key"
key b >"$T/config/seal.key.new"
run
[[ $status -ne 0 ]] || fail "sealnewsame: run.sh went on"
grep -q 'NOK: .*seal.key.new holds the same key as seal.key' "$T/out" || fail "sealnewsame: no refusal line: $(cat "$T/out")"
files_are sealnewsame b - b

# 23. seal.key.new without seal.key and without seal.key.previous (no
# current key to rotate from): refused, nothing drawn or renamed.
new_case sealnewnokey
seal_on
key d >"$T/config/seal.key.new"
run
[[ $status -ne 0 ]] || fail "sealnewnokey: run.sh went on"
grep -q 'NOK: .*seal.key.new without seal.key' "$T/out" || fail "sealnewnokey: no refusal line: $(cat "$T/out")"
files_are sealnewnokey - - d

# 24. A start that stopped between the two renames (seal.key missing,
# seal.key.previous and seal.key.new there): the second rename finished.
new_case sealnewresume
seal_on
echo mark >"$T/data/sealed"
key c >"$T/config/seal.key.previous"
key d >"$T/config/seal.key.new"
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "sealnewresume: status $status: $(cat "$T/out")"
files_are sealnewresume d c -
grep -qxF "FABRIC_SERVER_SEAL_KEY_PREVIOUS_FILE=$T/config/seal.key.previous" "$T/daemon.env" || fail "sealnewresume: the previous key file not passed"
grep -q 'Finishing an interrupted rotation' "$T/out" || fail "sealnewresume: not logged"

# 25. Without seal.key.previous no previous key is passed (case 8's start).
grep -q '^FABRIC_SERVER_SEAL_KEY_PREVIOUS_FILE=' "$work/sealkeep/daemon.env" && fail "sealkeep: a previous key file passed"
grep -q '^FABRIC_SERVER_SEAL_KEY_PREVIOUS_REMOVE=' "$work/sealkeep/daemon.env" && fail "sealkeep: the previous key's removal asked without a previous key"
grep -q '^WARN:' "$work/sealkeep/out" && fail "sealkeep: a warning without seal.key.previous"

# 26. The folders for revocation sets and PAA certificates: each passed when
# it is there, neither without it (case 1's start).
new_case trustdirs
mkdir "$T/config/revocation-sets" "$T/config/certificates"
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "trustdirs: status $status: $(cat "$T/out")"
grep -qxF "FABRIC_SERVER_REVOCATION_SETS_DIR=$T/config/revocation-sets" "$T/daemon.env" || fail "trustdirs: FABRIC_SERVER_REVOCATION_SETS_DIR not passed"
grep -qxF "FABRIC_SERVER_CERTIFICATES_DIR=$T/config/certificates" "$T/daemon.env" || fail "trustdirs: FABRIC_SERVER_CERTIFICATES_DIR not passed"
grep -qE '^FABRIC_SERVER_(REVOCATION_SETS|CERTIFICATES)_DIR=' "$work/first/daemon.env" && fail "first start: a folder passed that is not there"

# 27. One of the two folders alone.
new_case trustsets
mkdir "$T/config/revocation-sets"
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "trustsets: status $status: $(cat "$T/out")"
grep -qxF "FABRIC_SERVER_REVOCATION_SETS_DIR=$T/config/revocation-sets" "$T/daemon.env" || fail "trustsets: FABRIC_SERVER_REVOCATION_SETS_DIR not passed"
grep -q '^FABRIC_SERVER_CERTIFICATES_DIR=' "$T/daemon.env" && fail "trustsets: a certificates folder passed that is not there"

# 28. The hassio gateway there, at once or a little later: the pages listen on
# it alone.
new_case gateway
run
grep -qxF 'FABRIC_SERVER_WEB=172.30.32.1:8099' "$T/daemon.env" || fail "gateway: FABRIC_SERVER_WEB: $(cat "$T/out")"
[[ ! -e "$T/sleeps" ]] || fail "gateway: run.sh waited for an address that is there"
grep -q '^WARN:' "$T/out" && fail "gateway: a warning: $(cat "$T/out")"
new_case gatewaylate
printf '#!/bin/sh\n[ ! -e "%s" ] || echo "    inet 172.30.32.1/23 scope global hassio"\n' "$T/sleeps" >"$T/path/ip"
run
grep -qxF 'FABRIC_SERVER_WEB=172.30.32.1:8099' "$T/daemon.env" || fail "gatewaylate: FABRIC_SERVER_WEB: $(cat "$T/out")"

# 29. A new API token on request, /config/api_token.new: empty, the add-on draws
# one; with 64 hex digits, that one. The request is gone afterwards, the copy is
# the new token, and neither token is in the log.
token_case() { # <name> <content of the request>
	new_case "$1"
	printf '%064d\n' 0 | tr 0 a >"$T/data/api_token"
	chmod 600 "$T/data/api_token"
	cp "$T/data/api_token" "$T/config/api_token"
	printf '%s' "$2" >"$T/config/api_token.new"
	run
	[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "$1: status $status: $(cat "$T/out")"
	cmp -s "$T/data/api_token" "$T/config/api_token" || fail "$1: the copy is not the token"
	[[ $(mode "$T/data/api_token")$(mode "$T/config/api_token") == 600600 ]] || fail "$1: the modes"
	grep -qF -e "$(cat "$T/data/api_token")" -e aaaaaaaa "$T/out" && fail "$1: a token is in the log"
	return 0
}
token_case tokendraw ''
hex64 "$T/data/api_token" || fail "tokendraw: no token"
grep -q aaaaaaaa "$T/data/api_token" && fail "tokendraw: the old token was kept"
[[ ! -e "$T/config/api_token.new" ]] || fail "tokendraw: the request is still there"
grep -q 'INFO: .*new API token.*Matter integration' "$T/out" || fail "tokendraw: no line on what to do next: $(cat "$T/out")"
token_case tokengiven "$(printf '%064d' 0 | tr 0 b)"$'\r\n'
[[ $(cat "$T/data/api_token") == "$(printf '%064d' 0 | tr 0 b)" ]] || fail "tokengiven: not the token given"
[[ ! -e "$T/config/api_token.new" ]] || fail "tokengiven: the request is still there"
token_case tokensame "$(printf '%064d' 0 | tr 0 a)"
[[ ! -e "$T/config/api_token.new" ]] || fail "tokensame: the request is still there"
# Something else is no token: the old one stays, with a warning.
token_case tokenbad 'my new token'
grep -q aaaaaaaa "$T/data/api_token" || fail "tokenbad: the token changed"
grep -q '^WARN: .*api_token.new' "$T/out" || fail "tokenbad: no warning"

# 30. An empty api_token.new beside a copy that is not the token is no request:
# 0.27.0 and older left one when the copy's writing was cut short, and a start
# that could not finish a request leaves one. The token stays.
for copy in none stale; do
	new_case "tokenleft$copy"
	printf '%064d\n' 0 | tr 0 a >"$T/data/api_token"
	chmod 600 "$T/data/api_token"
	[[ $copy == none ]] || printf '%064d\n' 0 | tr 0 c >"$T/config/api_token"
	: >"$T/config/api_token.new"
	run
	[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "tokenleft$copy: status $status: $(cat "$T/out")"
	grep -q aaaaaaaa "$T/data/api_token" || fail "tokenleft$copy: the token changed"
	cmp -s "$T/data/api_token" "$T/config/api_token" || fail "tokenleft$copy: the copy is not the token"
	[[ ! -e "$T/config/api_token.new" ]] || fail "tokenleft$copy: the leftover is still there"
	grep -q '^WARN: .*api_token.new' "$T/out" || fail "tokenleft$copy: no warning"
done

# 31. The config folder cannot be written: the copy is a convenience, and the
# add-on starts without it. A request made before is honoured once, not at
# every start.
new_case tokennocopy
printf '#!/bin/sh\necho "cp: read-only" >&2\nexit 1\n' >"$T/path/cp"
printf '#!/bin/sh\nfor a in "$@"; do case "$a" in */config/*) exit 1 ;; esac; done\nexec /bin/rm "$@"\n' >"$T/path/rm"
chmod +x "$T/path/cp" "$T/path/rm"
printf '%064d\n' 0 | tr 0 a | tee "$T/data/api_token" >"$T/config/api_token"
chmod 600 "$T/data/api_token"
: >"$T/config/api_token.new"
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "tokennocopy: status $status: $(cat "$T/out")"
grep -q '^WARN: .*config folder' "$T/out" || fail "tokennocopy: no warning: $(cat "$T/out")"
first=$(cat "$T/data/api_token")
[[ $first != a* ]] || fail "tokennocopy: the request was not honoured"
run
[[ $status -eq 0 && $(cat "$T/data/api_token") == "$first" ]] || fail "tokennocopy: a second token was drawn: status $status"

# 32. The mark cannot be written: the key is there, the start goes on.
new_case sealnomark
seal_on
mkdir "$T/data/sealed.d" && ln -s "$T/data/sealed.d/none/mark" "$T/data/sealed"
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "sealnomark: status $status: $(cat "$T/out")"
grep -q '^WARN: .*sealed' "$T/out" || fail "sealnomark: no warning: $(cat "$T/out")"

# 33. The Supervisor does not answer at first: asked again; never: the stop
# says what it is.
new_case apilate
printf 'x\nx\nx\n' >"$T/api_down"
run
[[ $status -eq 0 && -f "$T/daemon.env" ]] || fail "apilate: status $status: $(cat "$T/out")"
grep -qxF 'FABRIC_SERVER_LISTEN=127.0.0.1:5580' "$T/daemon.env" || fail "apilate: FABRIC_SERVER_LISTEN"
new_case apidown
yes x | head -100 >"$T/api_down" || true
run
[[ $status -ne 0 && ! -e "$T/daemon.env" ]] || fail "apidown: run.sh went on without options"
grep -q 'NOK: .*Supervisor' "$T/out" || fail "apidown: no refusal line: $(cat "$T/out")"

if [[ $failures -ne 0 ]]; then
	echo "run.sh: $failures failure(s)"
	exit 1
fi
echo "run.sh: token drawn, kept, redrawn, replaced on request and refused; options mapped; trust folders passed; seal key drawn, kept, rotated by seal.key.new and refused over a kept seal.key.previous (33 cases)"
