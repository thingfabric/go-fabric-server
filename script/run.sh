#!/usr/bin/with-contenv bashio
# shellcheck shell=bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 SukramJ.
#
# Home Assistant add-on entrypoint for go-fabric-server: maps the add-on
# options (/data/options.json, read with bashio) onto the daemon's
# environment (FABRIC_SERVER_<FLAG>) and exec's the daemon in this process.
#
# The daemon is not PID 1: the base image's s6-overlay /init is, and this
# script is its CMD (config.yaml `init: false`). addon/Dockerfile sets
# S6_CMD_RECEIVE_SIGNALS=1, so the TERM of a `docker stop` reaches the
# daemon at once and the container ends when it exits; without it the CMD
# got TERM only at the end of s6's shutdown and KILL 3 s later, which cut
# the teardown (SR-P3-cfg-40, decisions 39 and 46). s6 waits for the
# daemon's exit before its final stage, so its kill grace stays at the 3 s
# default; the manifest's timeout: 60 is the outer bound.
#
# tests: test/addon/run_test.sh runs this script with a stub bashio
# (`make test-addon`, part of `make ci`).
set -e

bashio::log.info "Starting go-fabric-server add-on..."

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
# File editor or Samba, addon_configs/ on older Supervisors): /data is not visible to them (decision 22). The
# token is created here when missing, in the daemon's format (64 hex digits,
# mode 0600), so the copy exists before the daemon starts; the copy is
# rewritten only when missing or different. Never logged. A file that is
# not 64 hex digits (a failed earlier draw) is drawn again; a draw that does
# not give 64 hex digits stops the add-on instead of leaving an empty token.
token_valid() { grep -qxE '[0-9a-f]{64}' "$1" 2>/dev/null; }
if ! token_valid "${FABRIC_SERVER_TOKEN_FILE}"; then
    (umask 077 && od -An -tx1 -N32 /dev/urandom | tr -d ' \n' >"${FABRIC_SERVER_TOKEN_FILE}.new" \
        && echo >>"${FABRIC_SERVER_TOKEN_FILE}.new")
    if ! token_valid "${FABRIC_SERVER_TOKEN_FILE}.new"; then
        rm -f "${FABRIC_SERVER_TOKEN_FILE}.new"
        bashio::exit.nok "Could not draw an API token (od /dev/urandom failed)."
    fi
    mv "${FABRIC_SERVER_TOKEN_FILE}.new" "${FABRIC_SERVER_TOKEN_FILE}"
    bashio::log.info "Created a new API token in ${FABRIC_SERVER_TOKEN_FILE}."
fi
if [ -d /config ] && ! cmp -s "${FABRIC_SERVER_TOKEN_FILE}" /config/api_token; then
    (umask 077 && cp "${FABRIC_SERVER_TOKEN_FILE}" /config/api_token.new \
        && chmod 600 /config/api_token.new && mv /config/api_token.new /config/api_token)
    bashio::log.info "Copied the API token to the add-on config folder (app_configs/<slug>/api_token)."
fi
export FABRIC_SERVER_STORAGE_PATH="/data"

# --- Sealing at rest (seal_databases, #84, decisions 51 and 57) ---
# The key lives in the add-on config folder (/config/seal.key,
# app_configs/<slug>/seal.key in the File editor or Samba), outside /data,
# where the daemon refuses it (it would sit beside the stores it seals),
# and where a user can put a saved key back. It is kept in the add-on's
# backup: a restore, which empties /data and /config before it copies the
# backup in (Supervisor 2026.12.0, decision 57), then brings the key back
# with the stores; a leaked backup carries it too (DOCS.md).
#
# /data/sealed marks that the stores were opened sealed; sealing is
# one-way, so with the mark the start is refused when the option is off
# (the daemon would not open the stores) or when the key is missing (a
# new key would not open them either: never draw one over sealed stores).
# A key file is never overwritten; its mode is set to 0600, as the daemon
# refuses one readable by others (a key copied back through Samba).
#
# Rotation (decision 60): /config/seal.key.previous beside the key is the
# key the stores are sealed under now; it is passed as
# --seal-key-previous-file and the daemon reseals every store to
# seal.key at start. With it, a missing seal.key is drawn (the previous
# key opens the stores). run.sh exec's the daemon and cannot see the
# rotation finish, so it asks the daemon to remove the file
# (--seal-key-previous-remove, exported below): the daemon removes it once
# everything in /data is under seal.key and keeps it otherwise (the bridge
# off, a store that did not open), saying why; passing it again on a later
# start is harmless (a store already under seal.key is left as it is).
seal_key=/config/seal.key
seal_prev=/config/seal.key.previous
seal_mark=/data/sealed
key_valid() { [ "$(tr -d '[:space:]' <"$1" 2>/dev/null | grep -cxE '[0-9a-f]{64}')" = 1 ]; }
if [ "$(bashio::config 'seal_databases')" = true ]; then
    [ -d /config ] || bashio::exit.nok "seal_databases needs the add-on config folder for its key (app_configs/<slug>/), which this Supervisor does not map."
    if [ -e "${seal_prev}" ]; then
        key_valid "${seal_prev}" || bashio::exit.nok "The previous seal key app_configs/<slug>/seal.key.previous is not 64 hex digits: put the old key there, or remove the file."
        chmod 600 "${seal_prev}"
    fi
    if [ ! -e "${seal_key}" ]; then
        if [ -e "${seal_mark}" ] && [ ! -e "${seal_prev}" ]; then
            bashio::exit.nok "The databases are sealed, but the seal key app_configs/<slug>/seal.key is missing: put the saved key back there (File editor or Samba) and start again. A new key would not open them."
        fi
        (umask 077 && od -An -tx1 -N32 /dev/urandom | tr -d ' \n' >"${seal_key}.new" \
            && echo >>"${seal_key}.new")
        if ! key_valid "${seal_key}.new"; then
            rm -f "${seal_key}.new"
            bashio::exit.nok "Could not draw a seal key (od /dev/urandom failed)."
        fi
        mv "${seal_key}.new" "${seal_key}"
        bashio::log.info "Created a new seal key in app_configs/<slug>/seal.key: save a copy outside Home Assistant; without it the sealed databases do not open."
    fi
    key_valid "${seal_key}" || bashio::exit.nok "The seal key app_configs/<slug>/seal.key is not 64 hex digits: put the saved key back there; it is not replaced."
    chmod 600 "${seal_key}"
    if [ -e "${seal_prev}" ]; then
        if [ "$(tr -d '[:space:]' <"${seal_prev}")" = "$(tr -d '[:space:]' <"${seal_key}")" ]; then
            bashio::exit.nok "app_configs/<slug>/seal.key.previous holds the same key as seal.key: nothing to rotate; remove seal.key.previous."
        fi
        export FABRIC_SERVER_SEAL_KEY_PREVIOUS_FILE="${seal_prev}"
        export FABRIC_SERVER_SEAL_KEY_PREVIOUS_REMOVE=true
        bashio::log.info "Rotating the seal key: the databases are resealed from app_configs/<slug>/seal.key.previous to seal.key, and seal.key.previous is removed once every store opened under seal.key. Save seal.key."
    fi
    [ -e "${seal_mark}" ] || echo "sealed with app_configs/<slug>/seal.key: seal_databases cannot be turned off" >"${seal_mark}"
    export FABRIC_SERVER_SEAL_KEY_FILE="${seal_key}"
    bashio::log.info "The databases are sealed with app_configs/<slug>/seal.key."
elif [ -e "${seal_mark}" ]; then
    bashio::exit.nok "The databases are sealed: seal_databases cannot be turned off (they would not open). Turn it back on; the way back to clear databases is a backup from before sealing or a reset of the add-on."
fi
FABRIC_SERVER_LOG_LEVEL="$(bashio::config 'log_level')"
export FABRIC_SERVER_LOG_LEVEL
FABRIC_SERVER_ENABLE_TEST_NET_DCL="$(bashio::config 'enable_test_net_dcl')"
export FABRIC_SERVER_ENABLE_TEST_NET_DCL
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

# --- The node pages through Ingress ---
# On the host's network: listen on ingress_port and answer only the Ingress
# proxy, which is also the pages' administrator. It forwards the browser's
# Host unchanged and authenticates the user, so its requests pass the
# pages' host check under any name (--web-proxy-source).
#
# The Supervisor's Ingress proxy dials the add-on on the hassio network's
# gateway, 172.30.32.1: bind there when the host has that address, so the
# pages are not on the LAN at all; else every interface, where the daemon
# still answers the proxy only.
if ip -4 addr show 2>/dev/null | grep -q 'inet 172\.30\.32\.1/'; then
    export FABRIC_SERVER_WEB="172.30.32.1:8099"
else
    bashio::log.info "No hassio gateway address 172.30.32.1: the pages listen on every interface and answer the Ingress proxy only."
    export FABRIC_SERVER_WEB="0.0.0.0:8099"
fi
export FABRIC_SERVER_WEB_ADMIN_SOURCE="172.30.32.2"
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
