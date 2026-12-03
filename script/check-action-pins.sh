#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 SukramJ.
#
# Refuses a workflow step that runs an action by a moving reference
# (decision 41): every `uses:` in .github/workflows names a 40-hex commit
# SHA followed by its tag as a comment (`@<sha> # vX.Y.Z`), which
# Dependabot moves together. A local action (`./…`) has no reference and
# passes. Run by `make lint` and the lint job; the repository setting
# `sha_pinning_required` is the server-side half.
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
	echo "pin each action as uses: owner/repo@<40-hex sha> # vX.Y.Z (decision 41)"
	exit 1
fi
echo "every action in .github/workflows is pinned by commit SHA"
