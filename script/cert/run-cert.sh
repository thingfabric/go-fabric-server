#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
#
# Runs matter.js's controller certification suite (support/chip-testing,
# test/cert) with this server as the controller under test. The steps and the
# environment follow matterjs-server's own runner, cert/run-cert.mjs at
# 9df552b; the default device differs (there chip-local).
#
#   script/cert/run-cert.sh [--tc TC-OO-3.2]... [--device matterjs|chip-local]
#                           [--interface en0] [--matterjs-ref <ref>]
#                           [--no-setup | --setup-only]
#                           [--entry <launcher>] [--evidence <dir>]
#
# --tc            one case, test/cert/<id>.test.ts; repeatable (default: the
#                 whole suite)
# --device        the devices the suite commissions: matterjs (default) are
#                 matter.js test devices; chip-local are the CHIP apps, which
#                 on macOS need MATTER_CERT_APP_DIR
# --interface     the one interface the suite's own nodes speak mDNS on
#                 (default: all). A host with tunnels (utun* on macOS) needs
#                 it: there every multicast times out, and a test device that
#                 waits for its announcement to end leaves a command
#                 unanswered. The controller under test is not limited
# --matterjs-ref  branch, tag or full commit sha of matter.js (default: the
#                 sha in test/cert/matterjs.ref)
# --no-setup      reuse .cert/matter.js as the last run built it; refused when
#                 it is not at the ref
# --setup-only    build matter.js and run nothing
# --entry         run this launcher instead of building one
# --evidence      write the evidence there (default: .cert/evidence)
#
# script/certline calls this once per case and compares with results.txt.
#
# Needs node, npm, git and a running Docker (the suite's harness containers,
# with either device). The containers stay up for the next run; one run at a
# time. Evidence: .cert/evidence/<timestamp>-<case>/result.json and the logs.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
cert="$root/.cert"
matterjs="$cert/matter.js"
entry="$cert/dut"
evidence="$cert/evidence"
built="$cert/built-ref"

fail() { echo "cert: $*" >&2; exit 2; }
step() { echo "cert: [$1]" >&2; }

tcs=() device=matterjs interface="" ref="" setup=1 run=1 build=1
while (($#)); do
	case "$1" in
	--tc | --device | --interface | --matterjs-ref | --entry | --evidence)
		(($# > 1)) || fail "$1 needs a value"
		case "$1" in
		--tc)
			[[ "$2" =~ ^TC-[A-Za-z0-9._-]+$ ]] || fail "invalid --tc \"$2\", expected e.g. TC-OO-3.2"
			tcs+=("$2")
			;;
		--device) device=$2 ;;
		--interface)
			[[ "$2" =~ ^[A-Za-z0-9._-]+$ ]] || fail "invalid --interface \"$2\", expected e.g. en0"
			interface=$2
			;;
		--matterjs-ref) ref=$2 ;;
		--entry)
			[[ "$2" == /* && -x "$2" ]] || fail "--entry \"$2\" is no absolute path of a program"
			entry=$2 build=0
			;;
		--evidence)
			[[ "$2" == /* ]] || fail "--evidence \"$2\" is no absolute path"
			evidence=$2
			;;
		esac
		shift 2
		;;
	--no-setup) setup=0; shift ;;
	--setup-only) run=0; shift ;;
	*) fail "unknown argument $1" ;;
	esac
done

((setup || run)) || fail "--no-setup and --setup-only leave nothing to do"
[[ -n "$ref" ]] || ref=$(tr -d '[:space:]' <"$root/test/cert/matterjs.ref")
[[ "$ref" =~ ^[A-Za-z0-9][A-Za-z0-9._/-]*$ && "$ref" != *..* ]] || fail "invalid matter.js ref \"$ref\""
# The adapter splits the entry on white space.
[[ ! "$entry" =~ [[:space:]] ]] || fail "the path $entry holds white space, which the suite's adapter does not take"
case "$device" in
matterjs) ;;
chip-local)
	case "$(uname -s)" in
	Linux) export MATTER_CHIP_BINS_SOURCE=cert-bins MATTER_CHIP_PLATFORM=linux/arm64 ;;
	Darwin) [[ -n "${MATTER_CERT_APP_DIR:-}" ]] || fail "MATTER_CERT_APP_DIR must name the local CHIP apps on macOS" ;;
	*) fail "chip-local runs on Linux and macOS only" ;;
	esac
	;;
*) fail "invalid --device \"$device\", expected matterjs or chip-local" ;;
esac
docker info >/dev/null 2>&1 || fail "Docker does not answer: the suite's harness containers need it"

mkdir -p "$evidence"
if ((run && build)); then
	step "build the launcher"
	(cd "$root" && CGO_ENABLED=0 go build -o "$entry" ./test/cert/dut)
fi

if ((setup)); then
	step "matter.js at $ref"
	rm -f "$built"
	[[ -d "$matterjs/.git" ]] || git clone --filter=blob:none https://github.com/matter-js/matter.js "$matterjs"
	git -C "$matterjs" fetch origin "$ref"
	git -C "$matterjs" checkout --force --detach FETCH_HEAD --
	# Without the browsers puppeteer would load into the user's cache: only
	# matter.js's web tests run in one.
	(cd "$matterjs" && PUPPETEER_SKIP_DOWNLOAD=true npm ci && npm run build)
	git -C "$matterjs" rev-parse HEAD >"$built"
	echo "$ref" >>"$built"
else
	[[ -f "$built" ]] || fail "--no-setup: no finished setup in $cert"
	[[ "$(sed -n 1p "$built")" == "$(git -C "$matterjs" rev-parse HEAD)" ]] || fail "--no-setup: $matterjs moved since it was built"
	[[ "$ref" == "$(sed -n 1p "$built")" || "$ref" == "$(sed -n 2p "$built")" ]] || fail "--no-setup: $matterjs is built at $(tr '\n' ' ' <"$built"), not at $ref"
fi

((run)) || exit 0

export MATTER_CERT_CONTROLLER=matterjs-server # the adapter's name for a server behind /ws
export MATTER_CERT_SERVER_ENTRY="$entry"
export MATTER_CERT_DEVICE="$device"
export MATTER_CERT_EVIDENCE_DIR="$evidence"
if [[ -n "$interface" ]]; then
	# Not MATTER_MDNS_NETWORKINTERFACE: the adapter would pass that on to the
	# controller as --primary-interface, which the launcher refuses.
	printf '{"mdns":{"networkInterface":"%s"}}\n' "$interface" >"$cert/config.json"
	export MATTER_PATH_CONFIG="$cert/config.json"
fi
cd "$matterjs/support/chip-testing"
status=0
if ((${#tcs[@]})); then
	specs=()
	for tc in "${tcs[@]}"; do
		[[ -f "test/cert/$tc.test.ts" ]] || fail "matter.js has no test/cert/$tc.test.ts at $ref"
		specs+=("--spec=test/cert/$tc.test.ts")
	done
	step "${tcs[*]}, device $device"
	# As the test-cert script of support/chip-testing/package.json.
	MATTER_TEST_SHUTDOWN_TIMEOUT_MS=15000 npx matter-test "${specs[@]}" --report || status=$?
else
	step "the whole suite, device $device"
	npm run test-cert || status=$?
fi
echo "cert: evidence in $evidence, one <timestamp>-<case> directory per case with result.json and the logs" >&2
exit "$status"
