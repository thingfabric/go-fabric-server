#!/bin/bash
# cases.sh <launcher> <run dir> <case>...: one suite call per case, chip devices.
# W is the work directory (apps/ with the chip apps in it), MJ the prepared
# matter.js clone (script/cert/run-cert.sh --setup-only), PLATFORM linux/amd64 or linux/arm64.
: "${W:?}" "${MJ:?}" "${PLATFORM:?}"
DUT=$1; R=$2; shift 2; mkdir -p "$R"
export MATTER_CERT_CONTROLLER=matterjs-server MATTER_CERT_SERVER_ENTRY=$DUT MATTER_CERT_DEVICE=chip-local MATTER_CERT_APP_DIR=$W/apps
export MATTER_CHIP_PLATFORM=$PLATFORM MATTER_CERT_TH_SERVER_APP_PATH=/bin/chip-all-clusters-app-nlfaultinject MATTER_CERT_CAMERA_APP_PATH=/bin/chip-camera-app MATTER_TEST_SHUTDOWN_TIMEOUT_MS=15000
cd "$MJ/support/chip-testing" || exit 1
for tc in "$@"; do
  s=$(date +%s); mkdir -p "$R/$tc"
  MATTER_CERT_EVIDENCE_DIR=$R/$tc timeout -k 30 600 npx matter-test --spec=test/cert/$tc.test.ts --report --no-pull > "$R/$tc.log" 2>&1
  echo "$tc exit $? $(($(date +%s)-s)) s"
done
