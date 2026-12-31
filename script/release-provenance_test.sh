#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
#
# release-provenance.sh in a repository of its own with a stub gh, and
# script/required-checks.txt against ci.yml and the release workflow.
#
#   script/release-provenance_test.sh        (make test-scripts, part of make ci)
#
# Needs git and jq (the stub answers the script's own --jq expression).
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

failures=0
fail() {
	echo "FAIL: $*"
	failures=$((failures + 1))
}

mkdir -p "$work/tree/script" "$work/bin"
cp "$root/script/release-provenance.sh" "$work/tree/script/"
printf '# a comment\n\nlint\ntest (ubuntu-latest)\n' >"$work/tree/script/required-checks.txt"

cat >"$work/bin/gh" <<EOF
#!/usr/bin/env bash
# gh api --paginate <path> --jq <expression>
[ -f "$work/runs.json" ] || exit 1
[[ "\$3" == "repos/o/r/commits/\$(cat "$work/commit")/check-runs?per_page=100" ]] || { echo "asked for \$3" >&2; exit 1; }
jq -r "\$5" "$work/runs.json"
EOF
chmod +x "$work/bin/gh"

cd "$work/tree"
git init -q -b main
g() { git -c user.name=t -c user.email=t@example.org -c commit.gpgsign=false -c tag.gpgsign=false "$@"; }
g commit -q --allow-empty -m one
git rev-parse HEAD >"$work/commit"
git update-ref refs/remotes/origin/main HEAD
g tag -a v1.0.0 -m v1.0.0
g commit -q --allow-empty -m "not on main"
g tag v1.0.1

# runs <id name status conclusion app>...: what the checks of the commit are.
runs() {
	local out="" r id name status conclusion app
	for r in "$@"; do
		IFS='|' read -r id name status conclusion app <<<"$r"
		out="$out${out:+,}{\"id\":$id,\"name\":\"$name\",\"status\":\"$status\",\"conclusion\":$conclusion,\"app\":{\"slug\":\"${app:-github-actions}\"}}"
	done
	echo "{\"check_runs\":[$out]}" >"$work/runs.json"
}
# expect <status> <text in the output> <case> [tag]
expect() {
	local status=0
	PATH="$work/bin:$PATH" GITHUB_REPOSITORY=o/r PROVENANCE_WAIT_MINUTES=0 \
		bash script/release-provenance.sh "${4:-v1.0.0}" >"$work/out" 2>&1 || status=$?
	[ "$status" -eq "$1" ] || fail "$3: status $status, want $1: $(cat "$work/out")"
	grep -qF -- "$2" "$work/out" || fail "$3: no '$2' in: $(cat "$work/out")"
}

green='1|lint|completed|"success"'
test='2|test (ubuntu-latest)|completed|"success"'
runs "$green" "$test" '3|other|completed|"failure"'
expect 0 "every required check passed" "every required check green, another red"
expect 1 "not on main" "a commit that is not on main" v1.0.1
expect 2 "no tag v9.9.9" "a tag that is not there" v9.9.9
runs "$green" '2|test (ubuntu-latest)|completed|"failure"'
expect 1 "concluded 'failure'" "a red check"
runs "$green" '2|test (ubuntu-latest)|completed|"cancelled"'
expect 1 "concluded 'cancelled'" "a cancelled check"
runs "$green"
expect 1 "not passed on" "a check that never ran"
runs "$green" '2|test (ubuntu-latest)|in_progress|null'
expect 1 "minutes: test (ubuntu-latest)" "a check still going at the bound"
runs '9|lint|completed|"success"' "$test" '1|lint|completed|"failure"'
expect 0 "every required check passed" "a re-run that passed replaces a red one"
runs '9|lint|completed|"failure"' "$test" "$green"
expect 1 "'lint' concluded 'failure'" "a re-run that failed replaces a green one"
runs '1|lint|completed|"success"|another-app' "$test"
expect 1 "minutes: lint" "a check of another app under the name"
rm "$work/runs.json"
expect 2 "cannot read the checks" "an answer that cannot be read"

# The list names every job of ci.yml, a matrix job once per system, and
# besides them CodeQL's only; no job of the release has a listed name, which
# would stand for the check on the tagged commit.
names() {
	awk '
		function flush(   n, a, i, v) {
			if (name == "") return
			n = split(name ~ /matrix\.os/ ? os : "x", a, /, */)
			for (i = 1; i <= n; i++) { v = name; sub(/\$\{\{ matrix\.os \}\}/, a[i], v); print v }
			name = ""
		}
		/^jobs:/ { jobs = 1 }
		jobs && /^  [A-Za-z0-9_-]+:/ { flush() }
		jobs && /^    name: / { name = substr($0, 11) }
		jobs && /^        os: \[/ { os = $0; sub(/^[^[]*\[/, "", os); sub(/\].*/, "", os) }
		END { flush() }
	' "$1" | LC_ALL=C sort
}
listed=$(grep -v -e '^#' -e '^$' "$root/script/required-checks.txt" | LC_ALL=C sort)
diff <(names "$root/.github/workflows/ci.yml") <(grep -v '^codeql ' <<<"$listed") ||
	fail "script/required-checks.txt (>) is not the jobs of ci.yml (<)"
grep -q '^codeql ' <<<"$listed" || fail "script/required-checks.txt names no codeql check"
workflows=(release.yml addon-image.yml)
for wf in "${workflows[@]}"; do
	both=$(comm -12 <(names "$root/.github/workflows/$wf") <(echo "$listed"))
	[ -z "$both" ] || fail "$wf has a job under the name of a required check: $both"
done

if [ "$failures" -ne 0 ]; then
	echo "release-provenance.sh: $failures failure(s)"
	exit 1
fi
echo "release-provenance.sh: a tag off main, a red, cancelled, missing or foreign check refused; the list is ci.yml's jobs"
