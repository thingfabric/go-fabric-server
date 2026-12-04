# cfg-205 recipe, root run by the owner (decision 71), 2026-12-04 22:05

Host ubuntu-remote-dev, systemd 259 (259.9-0ubuntu0.1). Unit: deploy/systemd/fabric-server.service at 9619223 with test names
(StateDirectory=fabric-server-p4r2 fabric-server-p4r2-seal, FABRIC_SERVER_SEAL_KEY_FILE=/var/lib/fabric-server-p4r2-seal/seal.key,
listen 127.0.0.1:55801, binary /usr/local/lib/fabric-server-p4r2/fabric-server built from review/p4-r2 at 18:21, Restart=no),
all hardening lines unchanged (DynamicUser, ProtectSystem=strict, ProtectHome, ...). Script: scratchpad cfg205/run.sh.

start 1: active
  WARN fabricserver.seal.key_created path=/var/lib/fabric-server-p4r2-seal/seal.key
  INFO fabricserver.listening listen=127.0.0.1:55801
  drwx------ nobody nogroup /var/lib/private/fabric-server-p4r2-seal
  -rw------- nobody nogroup 65 seal.key
  -rw------- nobody nogroup 204800 /var/lib/private/fabric-server-p4r2/fabric-server.db
start 2: active (no key_created; the sealed store opened under the same key)
  INFO matter.controller.fabric.noc_rotated fabric_index=1
  INFO fabricserver.listening listen=127.0.0.1:55801
cleanup: done (unit, binary, both state directories removed)

First attempt (18:33) failed with 203/EXEC: the coordinator's script put the binary into the unit's RuntimeDirectory; not the recipe.
