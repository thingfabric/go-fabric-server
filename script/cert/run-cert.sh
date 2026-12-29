#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
#
# Runs matter.js's controller certification suite (support/chip-testing,
# test/cert) with this server as the controller under test. The steps and the
# environment follow matterjs-server's own runner, cert/run-cert.mjs at
# 9df552b; the default device differs (there chip-local). The suite knows this
# server by a patch, script/cert/patches/go-fabric-server-controller.patch, which
# is applied to the checkout before it is built.
#
#   script/cert/run-cert.sh [--tc TC-OO-3.2]... [--device matterjs|chip-local]
#                           [--interface en0] [--controller-interface eth0]
#                           [--matterjs-ref <ref>]
#                           [--no-setup | --setup-only]
#                           [--entry <launcher>] [--evidence <dir>]
#
# --tc            one case, test/cert/<id>.test.ts; repeatable (default: the
#                 whole suite)
# --device        the devices the suite commissions: matterjs (default) are
#                 matter.js test devices; chip-local are the CHIP apps. On
#                 Linux on amd64 they are copied out of the image of
#                 test/cert/chip-image.ref; elsewhere MATTER_CERT_APP_DIR names
#                 a directory of them
# --interface     the one interface the suite's own nodes speak mDNS on
#                 (default: all). A host with tunnels (utun* on macOS) needs
#                 it: there every multicast times out, and a test device that
#                 waits for its announcement to end leaves a command
#                 unanswered. The controller under test is not limited by it
# --controller-interface  the one interface the controller under test finds
#                 devices on, "" for all. With chip-local on Linux the default
#                 is docker0, Docker's own bridge, which a container holds up:
#                 a device on the network that is open for pairing and has a
#                 discriminator of the suite would be sent wrong passcodes, and
#                 it closes its window after a number of them
# --matterjs-ref  branch, tag or full commit sha of matter.js (default: the
#                 sha in test/cert/matterjs.ref); refused when the patch does
#                 not apply there
# --no-setup      reuse .cert/matter.js as the last run built it; refused when
#                 it is not at the ref with the patch as it is now
# --setup-only    patch and build matter.js and run nothing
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
patch="$root/script/cert/patches/go-fabric-server-controller.patch"
# What .cert/matter.js was built from, a line each: the commit, the ref asked
# for, the SHA-256 of the patch, and the git tree of both together.
built="$cert/built-ref"

fail() { echo "cert: $*" >&2; exit 2; }
step() { echo "cert: [$1]" >&2; }
# shasum where there is no sha256sum (macOS).
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | cut -d ' ' -f 1; }

tcs=() device=matterjs interface="" controller_interface=default ref="" setup=1 run=1 build=1
while (($#)); do
	case "$1" in
	--tc | --device | --interface | --controller-interface | --matterjs-ref | --entry | --evidence)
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
		--controller-interface)
			[[ "$2" =~ ^[A-Za-z0-9._-]*$ ]] || fail "invalid --controller-interface \"$2\", expected e.g. eth0"
			controller_interface=$2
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
	case "$(uname -s)-$(uname -m)" in
	Linux-x86_64) ;;
	Linux-* | Darwin-*) [[ -n "${MATTER_CERT_APP_DIR:-}" ]] || fail "MATTER_CERT_APP_DIR must name CHIP apps built for this host" ;;
	*) fail "chip-local runs on Linux and macOS only" ;;
	esac
	;;
*) fail "invalid --device \"$device\", expected matterjs or chip-local" ;;
esac
[[ -f "$patch" ]] || fail "$patch is missing"
patch_hash=$(sha256 <"$patch")
docker info >/dev/null 2>&1 || fail "Docker does not answer: the suite's harness containers need it"

chip_image=$(tr -d '[:space:]' <"$root/test/cert/chip-image.ref")
# The harness containers and the apps are of one image.
export MATTER_CHIP_IMAGE="$chip_image"
if [[ "$device" == chip-local ]]; then
	# Cases a python script starts name their app by its path in the image.
	export MATTER_CERT_TH_SERVER_APP_PATH=/bin/chip-all-clusters-app-nlfaultinject
	export MATTER_CERT_CAMERA_APP_PATH=/bin/chip-camera-app
	if [[ -z "${MATTER_CERT_APP_DIR:-}" ]]; then
		apps="$cert/apps/${chip_image##*:}"
		if [[ ! -d "$apps" ]]; then
			step "copy the CHIP apps out of $chip_image"
			rm -rf "$apps.part"
			mkdir -p "$apps.part/lib"
			docker run --rm --platform linux/amd64 --entrypoint tar "$chip_image" \
				-C /bin -chf - chip-all-clusters-app chip-all-clusters-app-nlfaultinject chip-all-clusters-app-nogroupcast \
				chip-bridge-app chip-ota-provider-app chip-ota-requestor-app matter-network-manager-app \
				lit-icd-app-nopersist chip-tv-app chip-lock-app | tar -C "$apps.part" -xf -
			# What an app needs and a desktop may not have.
			docker run --rm --platform linux/amd64 --entrypoint sh "$chip_image" -c \
				'cd /usr/lib/x86_64-linux-gnu && tar -chf - libevent_core-2.1.so.7 libevent_pthreads-2.1.so.7' | tar -C "$apps.part/lib" -xf -
			mv "$apps.part" "$apps"
		fi
		export MATTER_CERT_APP_DIR="$apps"
		export LD_LIBRARY_PATH="$apps/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
	fi
fi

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
	# Into the index too: a later setup discards it with the checkout, files it
	# adds included, and the index says whether anything changed since.
	git -C "$matterjs" apply --index "$patch" ||
		fail "${patch#"$root"/} does not apply to matter.js at $ref: renew it for that commit"
	# Without the browsers puppeteer would load into the user's cache: only
	# matter.js's web tests run in one.
	(cd "$matterjs" && PUPPETEER_SKIP_DOWNLOAD=true npm ci && npm run build)
	{
		git -C "$matterjs" rev-parse HEAD
		echo "$ref"
		echo "$patch_hash"
		git -C "$matterjs" write-tree
	} >"$built.part"
	mv "$built.part" "$built"
else
	[[ -f "$built" ]] || fail "--no-setup: no finished setup in $cert"
	[[ "$(sed -n 1p "$built")" == "$(git -C "$matterjs" rev-parse HEAD)" ]] || fail "--no-setup: $matterjs moved since it was built"
	[[ "$ref" == "$(sed -n 1p "$built")" || "$ref" == "$(sed -n 2p "$built")" ]] || fail "--no-setup: $matterjs is built at $(sed -n 1,2p "$built" | tr '\n' ' '), not at $ref"
	[[ "$patch_hash" == "$(sed -n 3p "$built")" ]] || fail "--no-setup: $matterjs is built with another state of ${patch#"$root"/}"
	[[ "$(sed -n 4p "$built")" == "$(git -C "$matterjs" write-tree)" ]] || fail "--no-setup: the patched files of $matterjs changed since it was built"
fi

((run)) || exit 0

if [[ "$controller_interface" == default ]]; then
	controller_interface=""
	if [[ "$device" == chip-local && "$(uname -s)" == Linux ]]; then
		controller_interface=docker0
		# The bridge has no carrier without a container.
		if [[ "$(docker container inspect -f '{{.State.Running}}' go-fabric-cert-link 2>/dev/null)" != true ]]; then
			docker rm -f go-fabric-cert-link >/dev/null 2>&1 || true
			docker run -d --name go-fabric-cert-link --network bridge --entrypoint sleep "$chip_image" infinity >/dev/null
		fi
	fi
fi
# In the entry, which the adapter splits: it hands the server only the variables
# it lists.
server_entry=$entry
[[ -z "$controller_interface" ]] || server_entry+=" --primary-interface $controller_interface"

export MATTER_CERT_CONTROLLER=go-fabric-server # the type the patch adds
export MATTER_CERT_SERVER_ENTRY="$server_entry"
export MATTER_CERT_DEVICE="$device"
export MATTER_CERT_EVIDENCE_DIR="$evidence"
if [[ -n "$interface" ]]; then
	# Not MATTER_MDNS_NETWORKINTERFACE: the adapter would pass that on to the
	# controller as --primary-interface, which --controller-interface sets.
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
