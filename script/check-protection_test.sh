#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 SukramJ.
#
# check-protection.sh against fixture workflows and a stub gh
# (SR-P4-test-112): the guard must fail when a job is missing from the
# required checks, also a job without `name:` (it reports under its key)
# and a matrix job, and pass when every check is required; a job key with
# a trailing comment is still a job, and a line it cannot read as a job
# fails the read closed (SR-P4-test-312).
#
#   script/check-protection_test.sh        (make test-scripts, part of make ci)
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

failures=0
fail() {
	echo "FAIL: $*"
	failures=$((failures + 1))
}

# A copy of the script in a tree of its own: it reads
# <root>/.github/workflows/ci.yml relative to itself.
mkdir -p "$work/tree/script" "$work/tree/.github/workflows" "$work/bin"
cp "$root/script/check-protection.sh" "$work/tree/script/"
# The stub gh prints the required checks from $work/required.
cat >"$work/bin/gh" <<EOF
#!/usr/bin/env bash
cat "$work/required"
EOF
chmod +x "$work/bin/gh"

cat >"$work/tree/.github/workflows/ci.yml" <<'EOF'
name: ci
on:
  push:
jobs:
  lint:
    name: lint
    runs-on: ubuntu-latest
    steps:
      - name: step names are not jobs
        run: true
  test:
    name: test (${{ matrix.os }})
    strategy:
      matrix:
        os: [ubuntu-latest, windows-latest]
    runs-on: ${{ matrix.os }}
  newguard:
    runs-on: ubuntu-latest
    steps:
      - run: true
  plain:
    strategy:
      matrix:
        os: [ubuntu-latest, macos-latest]
    runs-on: ${{ matrix.os }}
EOF

all='lint
test (ubuntu-latest)
test (windows-latest)
newguard
plain (ubuntu-latest)
plain (macos-latest)'

# run <required checks>: the script's output in $work/out, its status in $status.
run() {
	printf '%s\n' "$1" >"$work/required"
	status=0
	PATH="$work/bin:$PATH" bash "$work/tree/script/check-protection.sh" >"$work/out" 2>&1 || status=$?
}

# 1. Every check required: green, all six counted.
run "$all"
[[ $status -eq 0 ]] || fail "all required: status $status: $(cat "$work/out")"
grep -q '(6 jobs)' "$work/out" || fail "all required: not six jobs: $(cat "$work/out")"

# 2. A job without name: missing from the protection (V13): red, by its key.
run "$(grep -vx newguard <<<"$all")"
[[ $status -eq 1 ]] || fail "nameless job not required: status $status, want 1: $(cat "$work/out")"
grep -qF 'ci.yml job "newguard" is not a required check' "$work/out" || fail "nameless job: not named: $(cat "$work/out")"

# 3. A nameless matrix job's leg missing: red, as `key (os)`.
run "$(grep -vx 'plain (macos-latest)' <<<"$all")"
[[ $status -eq 1 ]] || fail "nameless matrix leg not required: status $status, want 1"
grep -qF 'ci.yml job "plain (macos-latest)" is not a required check' "$work/out" || fail "nameless matrix leg: not named: $(cat "$work/out")"

# 4. A named matrix leg missing: red.
run "$(grep -vx 'test (windows-latest)' <<<"$all")"
[[ $status -eq 1 ]] || fail "named matrix leg not required: status $status, want 1"

# 5. A named job missing: red.
run "$(grep -vx lint <<<"$all")"
[[ $status -eq 1 ]] || fail "named job not required: status $status, want 1"

# 6. V12 (SR-P4-test-312): a job key with a trailing comment is read as a
# job, not folded into the one before; the job it used to hide is named.
cat >"$work/tree/.github/workflows/ci.yml" <<'EOF'
name: ci
jobs:
  newguard:
    name: newguard
    runs-on: ubuntu-latest
  lint: # the linters
    name: lint
    runs-on: ubuntu-latest
  other:
    name: other # a name's trailing comment is not part of it
    runs-on: ubuntu-latest
EOF
run 'lint
other'
[[ $status -eq 1 ]] || fail "commented job key: status $status, want 1: $(cat "$work/out")"
grep -qF 'ci.yml job "newguard" is not a required check' "$work/out" || fail "commented job key: newguard not named: $(cat "$work/out")"
run 'newguard
lint
other'
[[ $status -eq 0 ]] || fail "commented job key, all required: status $status: $(cat "$work/out")"
grep -q '(3 jobs)' "$work/out" || fail "commented job key: not three jobs: $(cat "$work/out")"

# 7. A line at a job key's indent that is not a job key (a flow mapping, a
# quoted key): the read fails closed with exit 2, whatever is required.
for line in '  inline: {runs-on: ubuntu-latest}' '  "quoted":'; do
	cat >"$work/tree/.github/workflows/ci.yml" <<EOF
name: ci
jobs:
  lint:
    runs-on: ubuntu-latest
$line
EOF
	run 'lint
inline
quoted'
	[[ $status -eq 2 ]] || fail "unrecognised job line [$line]: status $status, want 2: $(cat "$work/out")"
	grep -qF "unrecognised job line: $line" "$work/out" || fail "unrecognised job line [$line]: not shown: $(cat "$work/out")"
done

if [[ $failures -ne 0 ]]; then
	echo "check-protection.sh: $failures failure(s)"
	exit 1
fi
echo "check-protection.sh: named, nameless and matrix jobs each refused when not required; a commented job key read, an unreadable job line refused (7 cases)"
