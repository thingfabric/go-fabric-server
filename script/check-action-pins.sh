#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
#
# Refuses a workflow step that runs an action by a moving reference: every
# `uses:` in .github/workflows names a 40-hex commit SHA followed by its tag
# as a comment (`@<sha> # vX.Y.Z`), which Dependabot moves together. A local
# action (`./…`) has no reference and passes. Run by `make lint` and the lint
# job; the repository setting `sha_pinning_required` is the server-side half.
#
# Every image a Dockerfile builds on is pinned by digest as well: its FROM
# lines, the default of an ARG one of them names, and a BuildKit frontend a
# `# syntax=` line names, which is an image the build runs.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
bad=0
while IFS= read -r line; do
	file=${line%%:*}
	rest=${line#*:}
	lineno=${rest%%:*}
	text=${rest#*:}
	ref=$(sed -E 's/^[[:space:]]*-?[[:space:]]*uses:[[:space:]]*//' <<<"$text")
	case "$ref" in
	./*) continue ;;
	esac
	if ! grep -qE '^[^@[:space:]]+@[0-9a-f]{40} # v[0-9][^[:space:]]*$' <<<"$ref"; then
		echo "${file#"$root"/}:${lineno}: not pinned by commit SHA with its tag as a comment: ${ref}"
		bad=1
	fi
done < <(grep -nHE '^[[:space:]]*-?[[:space:]]*uses:' "$root"/.github/workflows/*.yml)
if [[ $bad -ne 0 ]]; then
	echo "pin each action as uses: owner/repo@<40-hex sha> # vX.Y.Z"
	exit 1
fi
echo "every action in .github/workflows is pinned by commit SHA"

while IFS= read -r line; do
	# shellcheck disable=SC2016 # the literal line, not an expansion
	[[ "$line" != *:'FROM ${BUILD_FROM}' ]] || continue
	if ! grep -qE '@sha256:[0-9a-f]{64}([[:space:]]+AS [a-z0-9-]+)?[[:space:]]*$' <<<"$line"; then
		echo "${line#"$root"/}: not pinned by digest"
		bad=1
	fi
done < <(grep -nHiE '^(FROM[[:space:]]|ARG[[:space:]]+BUILD_FROM|#[[:space:]]*syntax[[:space:]]*=)' "$root"/deploy/Dockerfile "$root"/addon/Dockerfile)
if [[ $bad -ne 0 ]]; then
	echo "pin each image as name:tag@sha256:<64-hex digest>"
	exit 1
fi
echo "every image the Dockerfiles build on is pinned by digest"
