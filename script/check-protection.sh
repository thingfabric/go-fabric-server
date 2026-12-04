#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 SukramJ.
#
# The required status checks of main cover every job of ci.yml
# (SR-P3-sup-41): under auto-merge a job that is not required gates
# nothing, so a guard added to ci.yml without the matching branch
# protection entry is advisory. Reads the protection with `gh api`, which
# needs a token that may read the repository's administration settings
# (a fine-grained token with "Administration: read", or the owner's gh
# login); `make protection-check`, and nightly.yml with the secret
# PROTECTION_READ_TOKEN. The protection itself is the owner's setting.
#
#   script/check-protection.sh [owner/repo]   (default thingfabric/go-fabric-server)
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
repo=${1:-thingfabric/go-fabric-server}
ci="$root/.github/workflows/ci.yml"

# The check names ci.yml's jobs report: each job's `name:`, a matrix
# `${{ matrix.os }}` expanded over the job's `os: [...]` list; a job
# without `name:` reports under its key (SR-P4-test-112), a matrix one as
# `key (os)`. A job key may carry a trailing comment (SR-P4-test-312);
# any other line at a job key's indent fails the read closed (exit 2)
# instead of folding that job into the one before.
# script/check-protection_test.sh shows each case failing.
jobs=$(awk '
	/^jobs:/ { injobs = 1; next }
	injobs && /^[^ #]/ { injobs = 0 }
	!injobs { next }
	/^  [A-Za-z0-9_-]+:[[:space:]]*(#.*)?$/ { flush(); id = $0; sub(/[[:space:]]*#.*$/, "", id); gsub(/^[[:space:]]+|:[[:space:]]*$/, "", id); name = ""; os = ""; next }
	/^  [^ #]/ { print "unrecognised job line: " $0; exit 2 }
	/^    name:/ { sub(/^    name:[[:space:]]*/, ""); sub(/[[:space:]]+#.*$/, ""); gsub(/^"|"$/, ""); name = $0; next }
	/^        os:[[:space:]]*\[/ { s = $0; sub(/^[^[]*\[/, "", s); sub(/\].*$/, "", s); gsub(/[[:space:]]/, "", s); os = s; next }
	function flush(   n, a, i) {
		if (id == "") return
		if (name == "") name = (os != "") ? id " (${{ matrix.os }})" : id
		if (name ~ /\$\{\{ *matrix\.os *\}\}/) {
			n = split(os, a, ",")
			for (i = 1; i <= n; i++) { v = name; sub(/\$\{\{ *matrix\.os *\}\}/, a[i], v); print v }
		} else print name
	}
	END { flush() }
' "$ci") || jobs="$jobs
(awk failed)"
# An unrecognised job line ends awk with status 2, so the "(awk failed)"
# marker is the one check of it (the line itself is shown below).
# shellcheck disable=SC2016 # a literal ${{, not an expansion
if [[ -z "$jobs" ]] || grep -qE '\$\{\{|^\(awk failed\)$' <<<"$jobs"; then
	echo "protection-check: could not read the job names of ci.yml:"
	echo "$jobs"
	exit 2
fi

required=$(gh api "repos/$repo/branches/main/protection/required_status_checks" -q '.contexts[]') || {
	echo "protection-check: cannot read the branch protection of $repo (a token with Administration: read is needed)"
	exit 2
}

missing=0
while IFS= read -r job; do
	if ! grep -qxF "$job" <<<"$required"; then
		echo "protection-check: ci.yml job \"$job\" is not a required check of main"
		missing=1
	fi
done <<<"$jobs"
if [[ $missing -ne 0 ]]; then
	echo "required now: $(paste -sd, <<<"$required")"
	exit 1
fi
echo "protection-check: every ci.yml job is a required check of main ($(wc -l <<<"$jobs") jobs)"
