#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 SukramJ.
#
# The licence texts the daemon's binary redistributes (SR-P3-sup-43). Every
# module linked into cmd/fabric-server (GOOS=linux, the shipped target) has
# its licence files under licenses/<module path>/ — LICENSE*, COPYING*,
# NOTICE*, PATENTS*, and for the family (thingfabric.dev/*) its
# THIRD-PARTY-NOTICES.md and licenses/ as well, which carry go-fabric's and
# go-fabric-ui's own third-party notices (matter.js, the npm bundle) — and
# is named in THIRD-PARTY-NOTICES.md. The release archives and both images
# carry licenses/ and THIRD-PARTY-NOTICES.md.
#
#   script/licenses.sh update   rewrite licenses/ from the module cache
#   script/licenses.sh check    fail on a missing, stale or extra text, an
#                               unnamed module, or an artefact without them
#
# `make licenses` runs check; a dependency change or a family lift runs
# update (`make licenses-update`) in the same commit.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
mode=${1:-check}

modules() {
	GOOS=linux go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}{{"\t"}}{{.Dir}}{{end}}{{end}}' ./cmd/fabric-server | sort -u
}

# texts <module path> <module dir>: the module's files to ship, relative.
texts() {
	(
		cd "$2"
		# Texts only: no Go source (go-fabric's license_header_test.go would
		# become a package of this module under licenses/).
		find . -maxdepth 1 -type f \( -iname 'LICEN[CS]E*' -o -iname 'COPYING*' -o -iname 'NOTICE*' -o -iname 'PATENTS*' \) ! -name '*.go' | sed 's|^\./||'
		case "$1" in
		thingfabric.dev/*)
			[[ -f THIRD-PARTY-NOTICES.md ]] && echo THIRD-PARTY-NOTICES.md
			[[ -d licenses ]] && find licenses -type f ! -name '*.go'
			;;
		esac
	) | LC_ALL=C sort
}

fail=0
bad() {
	echo "licenses: $*"
	fail=1
}

case "$mode" in
update)
	mkdir -p licenses
	find licenses -mindepth 1 -maxdepth 1 -type d -exec rm -rf {} +
	while IFS=$'\t' read -r path dir; do
		while IFS= read -r f; do
			mkdir -p "licenses/$path/$(dirname "$f")"
			cp "$dir/$f" "licenses/$path/$f"
			chmod 644 "licenses/$path/$f"
		done < <(texts "$path" "$dir")
	done < <(modules)
	echo "licenses/ rewritten from the module cache"
	;;
check)
	want=$(mktemp)
	trap 'rm -f "$want"' EXIT
	while IFS=$'\t' read -r path dir; do
		# The exact module path, in backticks or as a heading's name: a
		# substring would let thingfabric.dev/go-fabric-ui or a nested
		# module stand for thingfabric.dev/go-fabric (SR-P3-sup-195).
		grep -qE "(\`${path//./\\.}\`|^### ${path//./\\.} —)" THIRD-PARTY-NOTICES.md ||
			bad "$path is linked but not named in THIRD-PARTY-NOTICES.md (\`$path\` or a heading \"### $path —\")"
		n=0
		while IFS= read -r f; do
			n=$((n + 1))
			echo "licenses/$path/$f" >>"$want"
			if [[ ! -f "licenses/$path/$f" ]]; then
				bad "licenses/$path/$f missing (make licenses-update)"
			elif ! cmp -s "$dir/$f" "licenses/$path/$f"; then
				bad "licenses/$path/$f differs from the module's (make licenses-update)"
			fi
		done < <(texts "$path" "$dir")
		[[ $n -gt 0 ]] || bad "$path has no licence file in its module"
	done < <(modules)
	while IFS= read -r f; do
		grep -qxF "$f" "$want" || bad "$f belongs to no linked module (make licenses-update)"
	done < <(find licenses -mindepth 2 -type f | LC_ALL=C sort)
	if find licenses -name '*.go' | grep -q .; then bad "a Go file under licenses/ (it would be a package of this module)"; fi
	# The artefacts carry the texts: the release archives' payload and both
	# images.
	grep -qE '^RELEASE_PAYLOAD :=.*THIRD-PARTY-NOTICES\.md.*licenses' Makefile ||
		grep -qE '^RELEASE_PAYLOAD :=.*licenses.*THIRD-PARTY-NOTICES\.md' Makefile ||
		bad "Makefile's RELEASE_PAYLOAD lacks THIRD-PARTY-NOTICES.md or licenses"
	for df in deploy/Dockerfile addon/Dockerfile; do
		grep -qE '^COPY .*licenses' "$df" || bad "$df does not copy licenses/"
		grep -qE '^COPY .*THIRD-PARTY-NOTICES\.md' "$df" || bad "$df does not copy THIRD-PARTY-NOTICES.md"
	done
	[[ $fail -eq 0 ]] || exit 1
	echo "licenses: every linked module is named and its texts are current under licenses/; the archives and both images carry them"
	;;
*)
	echo "usage: $0 update|check" >&2
	exit 2
	;;
esac
