#!/usr/bin/with-contenv bashio
# shellcheck shell=bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
#
# Home Assistant add-on entrypoint for go-fabric-server: maps the add-on
# options (asked of the Supervisor's API by bashio) onto the daemon's
# environment (FABRIC_SERVER_<FLAG>) and exec's the daemon in this process.
#
# The daemon is not PID 1: the base image's s6-overlay /init is, and this
# script is its CMD (config.yaml `init: false`). addon/Dockerfile sets
# S6_CMD_RECEIVE_SIGNALS=1, so the TERM of a `docker stop` reaches the
# daemon at once and the container ends when it exits; without it the CMD
# got TERM only at the end of s6's shutdown and KILL 3 s later, which cut
# the teardown. s6 waits for the daemon's exit before its final stage, so its
# kill grace stays at the 3 s default; the manifest's timeout: 60 is the outer
# bound.
#
# tests: test/addon/run_test.sh runs this script with a stub bashio
# (`make test-addon`, part of `make ci`).
set -e

bashio::log.info "Starting go-fabric-server add-on..."

# The first question to the Supervisor is asked again for a while: one that
# restarts beside the add-on does not answer, and bashio then ends the script
# without a word on what to do.
for try in 1 2 3 4 5 6 7 8 9 10; do
    if (bashio::config 'port') >/dev/null 2>&1; then break; fi
    [ "${try}" != 10 ] || bashio::exit.nok "The Supervisor does not answer, so the add-on's options cannot be read. Start the add-on again once Home Assistant's Supervisor runs."
    sleep 2
done

# --- The controller half (/ws) and the bridge half (/bridge) ---
# Loopback only, behind a token: with host networking every process in the
# host's network namespace reaches loopback. The daemon creates the token
# under /data on the first start (mode 0600) and reads it from there, so it
# is on neither the command line nor in the environment. Home Assistant's
# integration connects to ws://localhost:<port>/ws?token=<token>.
FABRIC_SERVER_LISTEN="127.0.0.1:$(bashio::config 'port')"
export FABRIC_SERVER_LISTEN
export FABRIC_SERVER_TOKEN_FILE="/data/api_token"

# The user reads the token in the add-on's public config folder
# (app_config, mounted at /config; app_configs/<slug>/api_token in the
# File editor or Samba, addon_configs/ on older Supervisors): /data is not
# visible to them. The token is created here when missing, in the daemon's
# format (64 hex digits, mode 0600), so the copy exists before the daemon
# starts; the copy is rewritten only when missing or different. Never logged.
# A file that is not 64 hex digits (a failed earlier draw) is drawn again; a
# draw that does not give 64 hex digits stops the add-on instead of leaving an
# empty token.
#
# A new token on request: the user puts api_token.new beside the copy, empty for
# one the add-on draws, or with a token of their own in the same format. It
# replaces the token at this start, and the request is removed once the copy is
# written; the old token is refused from then on. Anything else in the file is
# named in a warning and changes nothing, so a typo does not cut Home Assistant
# off.
#
# An empty api_token.new beside a copy that is not the token is no request but a
# leftover: 0.27.0 and older wrote the copy through that name, and a start that
# could not write into the folder leaves a request it has already honoured.
# Drawing again would cut Home Assistant off at every such start.
#
# The copy is a convenience: a folder that cannot be written is named in a
# warning, and the add-on starts.
token_valid() { grep -qxE '[0-9a-f]{64}' "$1" 2>/dev/null; }
draw_token() {
    # || true: bashio sets pipefail, and the check below has the message.
    (umask 077 && od -An -tx1 -N32 /dev/urandom | tr -d ' \n' >"${FABRIC_SERVER_TOKEN_FILE}.new" \
        && echo >>"${FABRIC_SERVER_TOKEN_FILE}.new") || true
    if ! token_valid "${FABRIC_SERVER_TOKEN_FILE}.new"; then
        rm -f "${FABRIC_SERVER_TOKEN_FILE}.new"
        bashio::exit.nok "Could not draw an API token (od /dev/urandom failed)."
    fi
}
token_request=/config/api_token.new
token_done=false
if [ -e "${token_request}" ]; then
    if [ -z "$(tr -d '[:space:]' <"${token_request}")" ]; then
        if token_valid "${FABRIC_SERVER_TOKEN_FILE}" && ! cmp -s "${FABRIC_SERVER_TOKEN_FILE}" /config/api_token; then
            bashio::log.warning "app_configs/<slug>/api_token.new is a leftover of an earlier start: it is removed, and the API token stays as it is. For a new token, create the empty file again and restart the add-on."
            rm -f "${token_request}" || bashio::log.warning "app_configs/<slug>/api_token.new could not be removed: remove it by hand."
        else
            draw_token
            token_done=true
        fi
    else
        (umask 077 && { tr -d '[:space:]' <"${token_request}" && echo; } >"${FABRIC_SERVER_TOKEN_FILE}.new")
        if token_valid "${FABRIC_SERVER_TOKEN_FILE}.new"; then
            token_done=true
        else
            rm -f "${FABRIC_SERVER_TOKEN_FILE}.new"
            bashio::log.warning "app_configs/<slug>/api_token.new is neither empty nor 64 hex digits: the API token stays as it is. Empty the file for a token the add-on draws, or put 64 hex digits (0-9, a-f) there, and restart the add-on."
        fi
    fi
    if [ "${token_done}" = true ]; then
        mv "${FABRIC_SERVER_TOKEN_FILE}.new" "${FABRIC_SERVER_TOKEN_FILE}"
        bashio::log.info "The add-on has a new API token, as api_token.new asked: Home Assistant's Matter integration needs the new API URL (the web UI's status page shows it); add the integration again as DOCS says, which updates its entry."
    fi
fi
if ! token_valid "${FABRIC_SERVER_TOKEN_FILE}"; then
    draw_token
    mv "${FABRIC_SERVER_TOKEN_FILE}.new" "${FABRIC_SERVER_TOKEN_FILE}"
    bashio::log.info "Created a new API token in ${FABRIC_SERVER_TOKEN_FILE}."
fi
if [ -d /config ] && ! cmp -s "${FABRIC_SERVER_TOKEN_FILE}" /config/api_token; then
    if (umask 077 && cp "${FABRIC_SERVER_TOKEN_FILE}" /config/.api_token.copy \
        && chmod 600 /config/.api_token.copy && mv /config/.api_token.copy /config/api_token); then
        bashio::log.info "Copied the API token to the add-on config folder (app_configs/<slug>/api_token)."
    else
        bashio::log.warning "The API token could not be copied to the add-on config folder (app_configs/<slug>/api_token): the folder cannot be written, or the disk is full. The add-on starts without the copy; the web UI's status page shows the API URL."
    fi
fi
[ "${token_done}" = false ] || rm -f "${token_request}" || bashio::log.warning "app_configs/<slug>/api_token.new could not be removed: remove it by hand."
export FABRIC_SERVER_STORAGE_PATH="/data"
# The hot backup (#134, addon/config.yaml backup: hot): backup_pre and
# backup_post reach the daemon on this socket, inside the container, with
# the path on their own command line (the Supervisor's exec gets the
# image's environment, not this script's). The Supervisor runs no
# pre-backup hook while the add-on is stopped, and its backup leaves the
# live stores out either way, so the daemon copies them to their
# snapshots at its stop; the next start removes them.
export FABRIC_SERVER_BACKUP_SOCKET="/run/fabric-server/backup.sock"
export FABRIC_SERVER_SNAPSHOT_ON_STOP="true"

# --- Sealing at rest (seal_databases, #84) ---
# The key lives in the add-on config folder (/config/seal.key,
# app_configs/<slug>/seal.key in the File editor or Samba), outside /data,
# where the daemon refuses it (it would sit beside the stores it seals),
# and where a user can put a saved key back. It is kept in the add-on's
# backup: a restore, which empties /data and /config before it copies the
# backup in (Supervisor 2026.12.0), then brings the key back with the stores;
# a leaked backup carries it too (DOCS.md).
#
# /data/sealed marks that a start was given the key, so the stores may be
# sealed: with the mark a missing key is refused (a new key would not open
# them: never draw one over sealed stores). It does not say that they are
# sealed, as that start may have failed before. With the option off the daemon
# is asked: it refuses sealed stores without their key and opens those still in
# clear.
# A key file is never overwritten; its mode is set to 0600, as the daemon
# refuses one readable by others (a key copied back through Samba).
#
# Rotation: the add-on owns it. The user puts the new key as
# /config/seal.key.new; this script renames seal.key to seal.key.previous and
# seal.key.new to seal.key itself (renames in the one folder, so each is
# atomic) and refuses, both files unchanged, while seal.key.previous is still
# there: that file is then the only key of a store the last rotation did not
# reach (the bridge off), and renaming seal.key over it would lose that store.
# Every start warns while it is there. A start that stopped between the two
# renames (seal.key missing, seal.key.previous and seal.key.new there)
# finishes the second one. seal.key.previous is passed as
# --seal-key-previous-file and the daemon reseals every store to seal.key at
# start. run.sh exec's the daemon and cannot see the rotation finish, so it
# asks the daemon to remove the file (--seal-key-previous-remove, exported
# below): the daemon removes it once everything in /data is under seal.key and
# keeps it otherwise (the bridge off, a store that did not open), saying why
# (fabricserver.seal.previous_kept); passing it again on a later start is
# harmless (a store already under seal.key is left as it is). A missing
# seal.key beside seal.key.previous is refused, never drawn: the stores
# rotated already are under the missing key. A drawn key is written to
# seal.key.draw and renamed, so an interrupted draw leaves no half key in
# seal.key (defensive: no test can interrupt it; a seal.key.new is refused
# before any draw).
seal_key=/config/seal.key
seal_prev=/config/seal.key.previous
seal_new=/config/seal.key.new
seal_mark=/data/sealed
key_valid() { [ "$(tr -d '[:space:]' <"$1" 2>/dev/null | grep -cxE '[0-9a-f]{64}')" = 1 ]; }
same_key() { [ "$(tr -d '[:space:]' <"$1")" = "$(tr -d '[:space:]' <"$2")" ]; }
if [ "$(bashio::config 'seal_databases')" = true ]; then
    [ -d /config ] || bashio::exit.nok "seal_databases needs the add-on config folder for its key (app_configs/<slug>/), which this Supervisor does not map."
    rotated=false
    if [ -e "${seal_new}" ]; then
        key_valid "${seal_new}" || bashio::exit.nok "The new seal key app_configs/<slug>/seal.key.new is not 64 hex digits: nothing was rotated; put the new key there, or remove the file."
        if [ -e "${seal_key}" ]; then
            [ ! -e "${seal_prev}" ] || bashio::exit.nok "The last rotation has not finished: app_configs/<slug>/seal.key.previous is still the key of a database not yet resealed (the log's fabricserver.seal.previous_kept says which; with bridge off, the bridge's). Nothing was rotated: move seal.key.new away, turn bridge on if it is off, and start until the add-on removes seal.key.previous; then put seal.key.new back."
            key_valid "${seal_key}" || bashio::exit.nok "The seal key app_configs/<slug>/seal.key is not 64 hex digits: nothing was rotated; put the saved key back there."
            same_key "${seal_new}" "${seal_key}" && bashio::exit.nok "app_configs/<slug>/seal.key.new holds the same key as seal.key: nothing to rotate; remove seal.key.new."
            mv -f "${seal_key}" "${seal_prev}"
            bashio::log.info "Rotating the seal key: app_configs/<slug>/seal.key renamed to seal.key.previous, seal.key.new to seal.key."
        elif [ -e "${seal_prev}" ]; then
            key_valid "${seal_prev}" || bashio::exit.nok "The previous seal key app_configs/<slug>/seal.key.previous is not 64 hex digits: put the old key there."
            same_key "${seal_new}" "${seal_prev}" && bashio::exit.nok "app_configs/<slug>/seal.key.new holds the same key as seal.key.previous: nothing to rotate; rename seal.key.previous back to seal.key and remove seal.key.new."
            bashio::log.info "Finishing an interrupted rotation: app_configs/<slug>/seal.key.new renamed to seal.key."
        else
            bashio::exit.nok "app_configs/<slug>/seal.key.new without seal.key: a rotation needs the current key in seal.key; to start with a key of your own, name it seal.key."
        fi
        mv -f "${seal_new}" "${seal_key}"
        rotated=true
    fi
    if [ -e "${seal_prev}" ]; then
        key_valid "${seal_prev}" || bashio::exit.nok "The previous seal key app_configs/<slug>/seal.key.previous is not 64 hex digits: put the old key there, or remove the file."
        chmod 600 "${seal_prev}" || bashio::log.warning "The mode of app_configs/<slug>/seal.key.previous could not be set."
        [ -e "${seal_key}" ] || bashio::exit.nok "The seal key app_configs/<slug>/seal.key is missing beside seal.key.previous: put the saved key back there and start again. A new key is not drawn (the databases already rotated are under the missing key); a rotation is started with seal.key.new."
        if [ "${rotated}" = false ]; then
            bashio::log.warning "app_configs/<slug>/seal.key.previous is still there: the last rotation has not finished (the last start's fabricserver.seal.previous_kept says which database still needs it; with bridge off, the bridge's). This start tries again; turn bridge on if it is off. Keep a copy of seal.key.previous; a new rotation (seal.key.new) is refused until the add-on has removed it."
        fi
    fi
    if [ ! -e "${seal_key}" ]; then
        if [ -e "${seal_mark}" ]; then
            bashio::exit.nok "The databases are sealed, but the seal key app_configs/<slug>/seal.key is missing: put the saved key back there (File editor or Samba) and start again. A new key would not open them."
        fi
        (umask 077 && od -An -tx1 -N32 /dev/urandom | tr -d ' \n' >"${seal_key}.draw" \
            && echo >>"${seal_key}.draw") || true
        if ! key_valid "${seal_key}.draw"; then
            rm -f "${seal_key}.draw"
            bashio::exit.nok "Could not draw a seal key (od /dev/urandom failed)."
        fi
        mv "${seal_key}.draw" "${seal_key}"
        bashio::log.info "Created a new seal key in app_configs/<slug>/seal.key: save a copy outside Home Assistant; without it the sealed databases do not open."
    fi
    key_valid "${seal_key}" || bashio::exit.nok "The seal key app_configs/<slug>/seal.key is not 64 hex digits: put the saved key back there; it is not replaced."
    chmod 600 "${seal_key}" || bashio::log.warning "The mode of app_configs/<slug>/seal.key could not be set."
    if [ -e "${seal_prev}" ]; then
        same_key "${seal_prev}" "${seal_key}" && bashio::exit.nok "app_configs/<slug>/seal.key.previous holds the same key as seal.key: nothing to rotate; remove seal.key.previous."
        export FABRIC_SERVER_SEAL_KEY_PREVIOUS_FILE="${seal_prev}"
        export FABRIC_SERVER_SEAL_KEY_PREVIOUS_REMOVE=true
        bashio::log.info "Rotating the seal key: the databases are resealed from app_configs/<slug>/seal.key.previous to seal.key, and seal.key.previous is removed once every store opened under seal.key (fabricserver.seal.previous_removed). Save seal.key."
    fi
    [ -e "${seal_mark}" ] || echo "the databases may be sealed with app_configs/<slug>/seal.key" >"${seal_mark}" \
        || bashio::log.warning "The mark ${seal_mark} could not be written: keep app_configs/<slug>/seal.key, the sealed databases do not open without it."
    export FABRIC_SERVER_SEAL_KEY_FILE="${seal_key}"
    bashio::log.info "Sealing is on: this start seals the databases it opens with app_configs/<slug>/seal.key. What it leaves as it was, the bridge's databases while bridge is off for example, is named under fabricserver.seal.incomplete."
elif [ -e "${seal_mark}" ]; then
    bashio::log.warning "seal_databases is off, but it was on before. If this start ends because a database is sealed, turn seal_databases on again: sealed databases do not open without app_configs/<slug>/seal.key, and sealing cannot be undone."
fi
FABRIC_SERVER_LOG_LEVEL="$(bashio::config 'log_level')"
export FABRIC_SERVER_LOG_LEVEL
FABRIC_SERVER_ENABLE_TEST_NET_DCL="$(bashio::config 'enable_test_net_dcl')"
export FABRIC_SERVER_ENABLE_TEST_NET_DCL
# The OTA push: on unless disable_ota; dcl_offline asks no ledger.
FABRIC_SERVER_DISABLE_OTA="$(bashio::config 'disable_ota')"
export FABRIC_SERVER_DISABLE_OTA
FABRIC_SERVER_DCL_OFFLINE="$(bashio::config 'dcl_offline')"
export FABRIC_SERVER_DCL_OFFLINE
# pass_option <option> <flag's variable>: an option that saved options may lack,
# as they are older than it, or have without a value. The daemon's default
# applies then; bashio's "null" for it would stop the start.
pass_option() {
    local value
    if bashio::config.has_value "$1"; then
        value="$(bashio::config "$1")"
        export "$2=${value}"
    fi
}
# Where the devices are used, told to a device with Wi-Fi or Thread at
# commissioning; the daemon refuses another value.
pass_option 'regulatory_location' FABRIC_SERVER_REGULATORY_LOCATION
pass_option 'country_code' FABRIC_SERVER_COUNTRY_CODE
# The interfaces the controller finds devices on; the daemon refuses one the
# host does not have.
pass_option 'primary_interface' FABRIC_SERVER_PRIMARY_INTERFACE
# The host's time for the nodes, and the zone with it.
pass_option 'enable_time_sync' FABRIC_SERVER_ENABLE_TIME_SYNC
pass_option 'time_zone' FABRIC_SERVER_TIME_ZONE
# What a device does not report, read on a schedule.
pass_option 'custom_cluster_poll_interval' FABRIC_SERVER_CUSTOM_CLUSTER_POLL_INTERVAL
pass_option 'disable_thread_table_refresh' FABRIC_SERVER_DISABLE_THREAD_TABLE_REFRESH
# Requests to the Thread border routers around, and the port of their REST API.
pass_option 'thread_diagnostics' FABRIC_SERVER_THREAD_DIAGNOSTICS
pass_option 'thread_rest_probe_port' FABRIC_SERVER_THREAD_REST_PROBE_PORT
# The user's revocation sets and PAA certificates: two fixed folders in the
# add-on config folder, no option, passed when they are there. The daemon
# refuses the start when it cannot read the first one.
revocation_sets=/config/revocation-sets
certificates=/config/certificates
if [ -e "${revocation_sets}" ]; then
    export FABRIC_SERVER_REVOCATION_SETS_DIR="${revocation_sets}"
    bashio::log.info "Revocation sets are read from app_configs/<slug>/revocation-sets."
fi
if [ -e "${certificates}" ]; then
    export FABRIC_SERVER_CERTIFICATES_DIR="${certificates}"
    bashio::log.info "PAA certificates are read from app_configs/<slug>/certificates."
fi
FABRIC_SERVER_CONTROLLER_KEEP_ONBOARDING_CODES="$(bashio::config 'keep_onboarding_codes')"
export FABRIC_SERVER_CONTROLLER_KEEP_ONBOARDING_CODES

# --- The bridge half (/bridge) and its node ---
FABRIC_SERVER_BRIDGE="$(bashio::config 'bridge')"
export FABRIC_SERVER_BRIDGE
FABRIC_SERVER_BRIDGE_LISTEN=":$(bashio::config 'bridge_port')"
export FABRIC_SERVER_BRIDGE_LISTEN

# The bridge node's surface policies: the lists joined by commas into
# --bridge-extensions and --bridge-profile, the level into
# --bridge-spec-level; the daemon refuses an unknown value with the known
# ones.
#
# bashio::config prints a list one entry per line with no newline after the
# last (printf "%s", bashio lib/config.sh), and read fails on that last line
# although it has filled the variable: every loop over a list here keeps
# reading while the variable is non-empty, or the last entry is lost (#45).
join_list() {
    local out="" item
    while IFS= read -r item || [ -n "${item}" ]; do
        [ -n "${item}" ] || continue
        out="${out:+${out},}${item}"
    done < <(bashio::config "$1")
    printf '%s' "${out}"
}
if bashio::config.has_value 'surface_extensions'; then
    FABRIC_SERVER_BRIDGE_EXTENSIONS="$(join_list 'surface_extensions')"
    export FABRIC_SERVER_BRIDGE_EXTENSIONS
    bashio::log.info "Bridge node extensions: ${FABRIC_SERVER_BRIDGE_EXTENSIONS}"
fi
if bashio::config.has_value 'surface_level'; then
    FABRIC_SERVER_BRIDGE_SPEC_LEVEL="$(bashio::config 'surface_level')"
    export FABRIC_SERVER_BRIDGE_SPEC_LEVEL
fi
if bashio::config.has_value 'surface_profiles'; then
    FABRIC_SERVER_BRIDGE_PROFILE="$(join_list 'surface_profiles')"
    export FABRIC_SERVER_BRIDGE_PROFILE
fi

# --- Diagnostic reports ---
# The web UI's "Open issue" target (--issue-url); a removed option offers
# only "Copy issue text".
if bashio::config.has_value 'issue_url'; then
    FABRIC_SERVER_ISSUE_URL="$(bashio::config 'issue_url')"
else
    FABRIC_SERVER_ISSUE_URL=off
fi
export FABRIC_SERVER_ISSUE_URL

# --- The node pages through Ingress ---
# On the host's network: listen on ingress_port and answer only the Ingress
# proxy. It forwards the browser's Host unchanged and authenticates the user,
# so its requests pass the pages' host check under any name
# (--web-proxy-source). Only a Home Assistant administrator is the pages'
# administrator (--web-admin-homeassistant): the daemon reads the user's groups
# from the proxy's header, and from the Supervisor's API whether the Supervisor
# is recent enough to set it (SUPERVISOR_SOCKET, SUPERVISOR_TOKEN of this
# environment).
#
# The Supervisor's Ingress proxy dials the add-on on the hassio network's
# gateway, 172.30.32.1, and nowhere else: the pages listen there. The address
# may come a little after the add-on at the host's start, so it is waited for;
# without it the proxy has no way to the pages, and they are not served rather
# than put on the LAN.
gateway_there() { ip -4 addr show 2>/dev/null | grep -q 'inet 172\.30\.32\.1/'; }
for _ in 1 2 3 4 5 6 7 8 9 10; do
    if gateway_there; then
        export FABRIC_SERVER_WEB="172.30.32.1:8099"
        break
    fi
    sleep 1
done
if [ -z "${FABRIC_SERVER_WEB:-}" ]; then
    bashio::log.warning "The host has no address 172.30.32.1, the Supervisor's network where Home Assistant's Ingress reaches this add-on: the web UI is not served in this run, and the add-on's Watchdog, if it is on, restarts the add-on. The API and Matter work. Restart the add-on once 'ip addr' on the host shows the address."
fi
export FABRIC_SERVER_WEB_ADMIN_SOURCE="172.30.32.2"
export FABRIC_SERVER_WEB_ADMIN_HOMEASSISTANT=true
export FABRIC_SERVER_WEB_PROXY_SOURCE="172.30.32.2"

# --- BLE commissioning through ESPHome Bluetooth proxies ---
# The entries (host[:port][,key]) go into FABRIC_SERVER_BLUETOOTH_PROXY,
# one per line, never onto the command line, which every local user can
# read (/proc/<pid>/cmdline); the keys stay out of the log, the count goes
# in, so a list that did not arrive is visible.
proxy_list=""
proxies=0
if bashio::config.has_value 'bluetooth_proxies'; then
    while IFS= read -r proxy || [ -n "${proxy}" ]; do
        [ -n "${proxy}" ] || continue
        proxy_list="${proxy_list:+${proxy_list}
}${proxy}"
        proxies=$((proxies + 1))
        bashio::log.info "Bluetooth proxy ${proxy%%,*}"
    done < <(bashio::config 'bluetooth_proxies')
fi
if [ -n "${proxy_list}" ]; then
    export FABRIC_SERVER_BLUETOOTH_PROXY="${proxy_list}"
fi
if [ "${proxies}" -eq 0 ]; then
    bashio::log.info "No Bluetooth proxies configured; BLE commissioning is off."
else
    bashio::log.info "Bluetooth proxies: ${proxies}"
fi

bashio::log.info "API on ws://${FABRIC_SERVER_LISTEN}/ws?token=<token>, the token in app_configs/<slug>/api_token; store /data; node pages through Ingress."

exec /usr/bin/fabric-server
