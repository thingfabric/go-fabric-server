#!/usr/bin/with-contenv bashio
# shellcheck shell=bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 SukramJ.
#
# The add-on's hot-backup hooks (#134), installed twice in the image:
# /usr/bin/fabric-server-backup-pre (config.yaml backup_pre) asks the
# running daemon for a snapshot of every store under /data
# (POST /backup/snapshot), /usr/bin/fabric-server-backup-post (backup_post)
# deletes them (DELETE /backup/snapshot). The backup leaves the live stores
# out (backup_exclude) and keeps the snapshots; a start adopts a snapshot
# whose live store is missing, the state a restore leaves (go-fabric
# docs/guides/persistence.md, "Hot backup of a running node", at v0.38.0).
#
# The Supervisor runs each hook inside the running container (docker exec)
# and fails the add-on's backup when it exits non-zero (supervisor
# apps/app.py _backup_command, begin_backup, end_backup, at 2026.12.1).
# Each hook is one word with no argument: what it does is its name, read
# from BASH_SOURCE, which names the path as called also when bashio
# sources the script (so not $0). The
# token goes to curl on its standard input, never onto the command line,
# which every local user can read (/proc/<pid>/cmdline), nor into the log.
#
# tests: test/addon/run_test.sh runs this script with a stub bashio and a
# stub curl (`make test-addon`, part of `make ci`).
set -e

token_file="/data/api_token"
name="${BASH_SOURCE[0]##*/}"
case "${name}" in
fabric-server-backup-pre) method=POST ;;
fabric-server-backup-post) method=DELETE ;;
*) bashio::exit.nok "backup hook: called as ${name}, not as fabric-server-backup-pre or -post" ;;
esac

port="$(bashio::config 'port')"
status=0
reply="$(printf 'Authorization: Bearer %s\n' "$(cat "${token_file}")" |
	curl --silent --show-error --fail --max-time 150 --header @- \
		--request "${method}" "http://127.0.0.1:${port}/backup/snapshot" 2>&1)" || status=$?
if [ "${status}" -eq 0 ]; then
	bashio::log.info "backup hook ${method}: ${reply}"
	exit 0
fi
bashio::log.error "backup hook ${method}: the daemon answered: ${reply}"
if [ "${method}" = DELETE ]; then
	# The daemon is gone (it stopped during the backup): the snapshots go
	# all the same, so no copy of the keys stays beside the live stores.
	rm -f /data/*.snapshot
	bashio::log.info "backup hook DELETE: removed the snapshots in /data itself"
	exit 0
fi
exit 1
