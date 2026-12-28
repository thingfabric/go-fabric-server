# Hand-over: the controller certification suite on chip devices

Not for `main` as it is. The branch passes on the trial launcher (server #195) and the set-up of the CHIP runs (server #196).

- `test/cert/dut/translate.go`, `translate_icd.go`: after a go-fabric log line, the same fact in the form the suite reads. Needs the lines of go-fabric v0.50.0; `go.mod` is still at v0.49.0.
- `results-v0.50.0.txt`: 102 controller cases, 90 pass, 1 controller gap (#191), 11 not run by the suite.
- `Dockerfile`, `start.sh`: a container with node 24, avahi and dbus, needed on a Mac. A Linux host with those may not need it.
- `cases.sh`: one suite call per case. The suite's harness lock allows one case at a time. `verd.py <run dir>` prints the verdicts.
- The apps are copied out of `/bin` of `ghcr.io/matter-js/chip:latest` (chip 8f6d27359df) into `apps/`: chip-all-clusters-app*, chip-bridge-app, chip-ota-provider-app, chip-ota-requestor-app, matter-network-manager-app, lit-icd-app-nopersist, chip-tv-app, chip-lock-app.

What the launcher derives, since the log does not state it: BDX Init and Accept payloads are encoded again from the logged fields; an update token is its fingerprint filled with zeros to its length; the ICD key is read from the run's own store; a Check-In payload is encoded again from the accepted counter. Values the log lacks are written as `unstated`.

Known open: `internal/arch` refuses the launcher's imports of `protocol/schema` and `icd/checkin`; `translate*.go` has no tests; `results.txt` has no form for a second kind of device.
