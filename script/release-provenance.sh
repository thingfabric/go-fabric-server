#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
#
# Where a release tag points. A tag can be pushed at any commit, and what is
# built from it installs itself on the users' systems. Before a workflow
# builds or publishes anything from a tag, the tagged commit must
#
#   - be on main: an ancestor of origin/main, so it went through the branch
#     protection as a pull request;
#   - have passed every check script/required-checks.txt names, on that very
#     commit, in a run of GitHub Actions. The newest run of a check counts (a
#     re-run replaces it). One that is missing or still going is waited for,
#     bounded (PROVENANCE_WAIT_MINUTES, 60; PROVENANCE_POLL_SECONDS, 30): a
#     tag pushed right after the merge passes once main's run has. One that
#     concluded otherwise, cancelled included, refuses the tag at once.
#
# A merge made with the GitHub Actions token (dependabot-auto-merge.yml)
# starts no run on main, so its commit has no checks: tag a commit that has.
#
# Usage: script/release-provenance.sh <tag>
# Needs git with the tag and main, gh with a token that may read checks
# (GH_TOKEN), and GITHUB_REPOSITORY (owner/name). Exit 1: the tag fails a
# check; 2: the environment, an unreadable answer included, never a pass.
#
# script/release-provenance_test.sh runs it with a stub gh.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
tag="${1:-}"
repo="${GITHUB_REPOSITORY:-}"
if [ -z "$tag" ] || [ -z "$repo" ]; then
	echo "release-provenance: usage: GITHUB_REPOSITORY=owner/name $0 <tag>"
	exit 2
fi
required=$(grep -v -e '^#' -e '^$' "$root/script/required-checks.txt") || {
	echo "release-provenance: script/required-checks.txt names no check"
	exit 2
}
wait_minutes=${PROVENANCE_WAIT_MINUTES:-60}
poll_seconds=${PROVENANCE_POLL_SECONDS:-30}
for n in "$wait_minutes" "$poll_seconds"; do
	case "$n" in '' | *[!0-9]*)
		echo "release-provenance: PROVENANCE_WAIT_MINUTES ('$wait_minutes') and PROVENANCE_POLL_SECONDS ('$poll_seconds') must be counts"
		exit 2
		;;
	esac
done

commit=$(git rev-parse --verify -q "refs/tags/$tag^{commit}") || {
	echo "release-provenance: no tag $tag in this clone"
	exit 2
}
git rev-parse -q --verify refs/remotes/origin/main >/dev/null || {
	echo "release-provenance: this clone has no origin/main"
	exit 2
}
if ! git merge-base --is-ancestor "$commit" refs/remotes/origin/main; then
	echo "::error::tag $tag points at $commit, which is not on main"
	exit 1
fi
echo "tag $tag: $commit is on main"

deadline=$(($(date +%s) + wait_minutes * 60))
while :; do
	# id, name, status, conclusion of every check run, the oldest first.
	runs=$(gh api --paginate "repos/$repo/commits/$commit/check-runs?per_page=100" \
		--jq '.check_runs[] | select(.app.slug == "github-actions") | [.id, .name, .status, (.conclusion // "none")] | @tsv') || {
		echo "release-provenance: cannot read the checks of $commit"
		exit 2
	}
	runs=$(sort -n <<<"$runs")
	pending="" failed=""
	while IFS= read -r check; do
		state=$(awk -F'\t' -v n="$check" '$2 == n { s = $3 " " $4 } END { print s }' <<<"$runs")
		case "$state" in
		"completed success") ;;
		"completed "*)
			echo "::error::tag $tag: the required check '$check' concluded '${state#completed }' on $commit"
			failed=1
			;;
		*) pending="$pending${pending:+, }$check" ;;
		esac
	done <<<"$required"
	[ -z "$failed" ] || exit 1
	if [ -z "$pending" ]; then
		echo "tag $tag: every required check passed on $commit"
		exit 0
	fi
	if [ "$(date +%s)" -ge "$deadline" ]; then
		echo "::error::tag $tag: not passed on $commit after $wait_minutes minutes: $pending"
		exit 1
	fi
	echo "tag $tag: waiting for $pending"
	sleep "$poll_seconds"
done
