#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
#
# run-cert.sh against a small repository in place of the suite's and stubs of
# docker, npm and npx: the patch is applied between the checkout and the build,
# also when the last setup left it there; one that does not apply ends the setup
# before the build; --no-setup refuses a build of another commit, of another
# patch, or changed since; and the suite is called with this server's
# controller type.
#
#   script/cert/run-cert_test.sh        (make test-scripts, part of make ci)
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

failures=0
fail() {
	echo "FAIL: $*"
	failures=$((failures + 1))
}
g() { git -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false -c core.autocrlf=false "$@"; }

# The suite's repository: the pinned commit, and one the patch does not fit.
suite="$work/suite"
mkdir -p "$suite/support/chip-testing/test/cert"
echo "type = matterjs-server" >"$suite/adapter"
echo >"$suite/support/chip-testing/test/cert/TC-A-1.test.ts"
g -C "$suite" init -q
g -C "$suite" add -A
g -C "$suite" commit -qm pinned
pinned=$(git -C "$suite" rev-parse HEAD)
echo "type = another" >"$suite/adapter"
g -C "$suite" commit -qam moved
moved=$(git -C "$suite" rev-parse HEAD)

# A copy of the script in a tree of its own, with a checkout it needs no
# network for.
tree="$work/tree"
patch="$tree/script/cert/patches/go-fabric-server-controller.patch"
mkdir -p "$tree/script/cert/patches" "$tree/test/cert" "$tree/.cert" "$work/bin"
cp "$root/script/cert/run-cert.sh" "$tree/script/cert/"
echo "$pinned" >"$tree/test/cert/matterjs.ref"
echo "example.invalid/chip@sha256:0" >"$tree/test/cert/chip-image.ref"
git clone -q "$suite" "$tree/.cert/matter.js"
cat >"$patch" <<'END'
A text before the patch.

diff --git a/added b/added
new file mode 100644
--- /dev/null
+++ b/added
@@ -0,0 +1 @@
+pics
diff --git a/adapter b/adapter
--- a/adapter
+++ b/adapter
@@ -1 +1 @@
-type = matterjs-server
+type = go-fabric-server
END

cat >"$work/bin/docker" <<'END'
#!/bin/sh
exit 0
END
# What the build sees of the checkout.
cat >"$work/bin/npm" <<END
#!/bin/sh
echo "npm \$1: \$(cat adapter), \$(cat added)" >>"$work/calls"
END
cat >"$work/bin/npx" <<END
#!/bin/sh
echo "npx \$1 \$2: \$MATTER_CERT_CONTROLLER, \$MATTER_CERT_DEVICE, \$MATTER_CERT_SERVER_ENTRY" >>"$work/calls"
END
chmod +x "$work/bin/docker" "$work/bin/npm" "$work/bin/npx"

# cert runs the script and keeps its exit code, output and calls.
cert() {
	: >"$work/calls"
	code=0
	PATH="$work/bin:$PATH" "$tree/script/cert/run-cert.sh" "$@" >"$work/out" 2>&1 || code=$?
}
# refused checks that the last run ended with 2, the text, and no call.
refused() {
	((code == 2)) || fail "$1: exit code $code"
	grep -qF -- "$2" "$work/out" || fail "$1: it says $(cat "$work/out")"
	[[ ! -s "$work/calls" ]] || fail "$1: it went on to $(cat "$work/calls")"
}

want="npm ci: type = go-fabric-server, pics
npm run: type = go-fabric-server, pics"
for time in first second; do
	cert --setup-only
	((code == 0)) || fail "the $time setup: exit code $code, $(cat "$work/out")"
	[[ "$(cat "$work/calls")" == "$want" ]] || fail "the $time setup built $(cat "$work/calls")"
done
stamp=$(cat "$tree/.cert/built-ref")
[[ "$(sed -n 1,2p <<<"$stamp")" == "$pinned"$'\n'"$pinned" ]] || fail "the stamp does not begin with the commit and the ref: $stamp"
[[ "$(sed -n 3p <<<"$stamp")" =~ ^[0-9a-f]{64}$ ]] || fail "the stamp has no hash of the patch: $stamp"

entry="$work/bin/npx" # any program: the stub of npx starts none
cert --no-setup --entry "$entry" --tc TC-A-1
((code == 0)) || fail "a case: exit code $code, $(cat "$work/out")"
[[ "$(cat "$work/calls")" == "npx matter-test --spec=test/cert/TC-A-1.test.ts: go-fabric-server, matterjs, $entry" ]] ||
	fail "the suite was called as $(cat "$work/calls")"

cert --no-setup --entry "$entry" --matterjs-ref "$moved" --tc TC-A-1
refused "--no-setup at another ref" "not at $moved"

cp "$patch" "$work/patch"
echo >>"$patch"
cert --no-setup --entry "$entry" --tc TC-A-1
refused "--no-setup with another patch" "is built with another state of script/cert/patches/"
cp "$work/patch" "$patch"

echo "type = changed" >"$tree/.cert/matter.js/adapter"
g -C "$tree/.cert/matter.js" add adapter
cert --no-setup --entry "$entry" --tc TC-A-1
refused "--no-setup of changed files" "changed since it was built"

cert --setup-only --matterjs-ref "$moved"
refused "a patch that does not apply" "does not apply to matter.js at $moved"
[[ ! -e "$tree/.cert/built-ref" ]] || fail "a setup without the patch left a stamp"
cert --no-setup --entry "$entry" --tc TC-A-1
refused "--no-setup after it" "no finished setup"

rm "$patch"
cert --setup-only
refused "no patch" "is missing"

if ((failures > 0)); then
	echo "run-cert_test: $failures failed"
	exit 1
fi
echo "run-cert_test: ok"
