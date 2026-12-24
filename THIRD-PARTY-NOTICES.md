# Third-Party Notices

go-fabric-server is licensed under the Apache License 2.0 (see
[`LICENSE`](LICENSE)). It depends on six Go modules directly (go-fabric, its BlueZ central and peripheral thingfabric.dev/go-fabric/ble/bluez, its ESPHome-proxy central thingfabric.dev/go-fabric/ble/esphome, its wpa_supplicant Wi-Fi driver thingfabric.dev/go-fabric/wifi/wpasupplicant, coder/websocket, go-fabric-ui); every
further dependency is a decision recorded here (MIT, Apache-2.0, BSD and
the equivalent ISC only). No third-party source is copied into this tree,
except the documented JSON examples of matterjs-server that serve as test
fixtures (below).

**The texts ship with the binary.** `licenses/<module path>/` holds the
licence files (and `NOTICE`, `PATENTS`) of every module linked into
`fabric-server`, and for go-fabric's and go-fabric-ui's modules their own
`THIRD-PARTY-NOTICES.md` and `licenses/` (matter.js, filippo.io/nistec,
the npm packages of the pages' bundle). The release archives carry
`licenses/` and this file beside the binary; both images carry them under
`/usr/share/doc/fabric-server/`. `make licenses` fails when a linked module
is not named here, its texts are missing or differ from the module's, or an
artefact does not carry them (`script/licenses.sh`); `make
licenses-update` rewrites `licenses/` from the module cache, in the commit
that changes a dependency.

## Direct dependencies

### go-fabric — Apache-2.0

The Matter side: the controller facade, the device kit, the snapshot of the
matter.js model the protocol schema is generated from.

- Module: `thingfabric.dev/go-fabric` (from v0.25.0).
- Source: <https://github.com/thingfabric/go-fabric>
- Copyright (C) 2026 The go-fabric Authors. Apache License 2.0; its own
  notices (matter.js, connectedhomeip, matterjs-server, filippo.io/nistec,
  …) travel in its `NOTICE`, `THIRD-PARTY-NOTICES.md` and `licenses/`.
- Decision: concept v8 B.1 — the one place of Matter knowledge.

### thingfabric.dev/go-fabric/ble/bluez — Apache-2.0

go-fabric's BLE central on BlueZ over the system bus (`--bluetooth-adapter`)
and its BLE peripheral (`--bridge-bluetooth-adapter`, brief S13),
a module of its own so the D-Bus dependency stays out of go-fabric.

- Source: <https://github.com/thingfabric/go-fabric/tree/main/ble/bluez>
- Copyright (C) 2026 The go-fabric Authors. Apache License 2.0; its own
  notices (matter.js, connectedhomeip, OpenThread) travel with it.
- Decision: report S3, Questions Q22; brief F1 §2 (v0.12.1).

### thingfabric.dev/go-fabric/ble/esphome — Apache-2.0

go-fabric's BLE central over ESPHome Bluetooth proxies on the ESPHome native
API (`--bluetooth-proxy`), pure Go, a module of its own so the Noise
dependency stays out of go-fabric.

- Source: <https://github.com/thingfabric/go-fabric/tree/main/ble/esphome>
- Copyright (C) 2026 The go-fabric Authors. Apache License 2.0; its own
  notices (matter.js, aioesphomeapi) travel with it.
- Decision: brief S5 (go-fabric brief BP1, v0.13.5).

### thingfabric.dev/go-fabric/wifi/wpasupplicant — Apache-2.0

go-fabric's Wi-Fi driver through wpa_supplicant's D-Bus interface
(`--bridge-wifi-interface`, the first device node's `node.Network.WiFi`), a
module of its own so the D-Bus dependency stays out of go-fabric.

- Source: <https://github.com/thingfabric/go-fabric/tree/main/wifi/wpasupplicant>
- Copyright (C) 2026 The go-fabric Authors. Apache License 2.0; its own
  notices (connectedhomeip) travel with it.
- Decision: brief S13 (go-fabric ADR 0031).

### github.com/coder/websocket — ISC

The WebSocket transport: pure Go, context-aware, concurrent writes.

- Source: <https://github.com/coder/websocket>
- Copyright (c) 2025 Coder. ISC License, see
  [`licenses/github.com/coder/websocket/`](licenses/github.com/coder/websocket/).
- Decision: brief S1 §1 names it; the ISC licence is the permissive
  equivalent of MIT (report S1, Differences).

### thingfabric.dev/go-fabric-ui — Apache-2.0

The pages (`--web`, the add-on's Ingress): `fabricui.Handler` with its
built bundle embedded in the module (no Node.js toolchain here), the node
family and, from v0.2.0, the controller family through its adapter
`fabricui/gofabric`.

- Source: <https://github.com/thingfabric/go-fabric-ui>
- Copyright (C) 2026 SukramJ. Apache License 2.0; the bundle's own notices
  travel in its `THIRD-PARTY-NOTICES.md`.
- Decision: brief S3 §5 (concept v9, one UI for the family's daemons);
  the controller family brief S4.

## Indirect dependencies

Each linked into the binary; the texts are under `licenses/<module path>/`.

| Module | Licence | Through |
| --- | --- | --- |
| `github.com/oapi-codegen/runtime` | Apache-2.0 | go-fabric-ui (from v0.2.0, its generated router) |
| `github.com/apapsch/go-jsonmerge/v2` | MIT | go-fabric-ui |
| `github.com/godbus/dbus/v5` | BSD-2-Clause | go-fabric/ble/bluez, go-fabric/wifi/wpasupplicant |
| `github.com/flynn/noise` | BSD-3-Clause | go-fabric/ble/esphome (the API's Noise transport) |
| `golang.org/x/crypto` | BSD-3-Clause | go-fabric/ble/esphome, go-fabric |
| `filippo.io/nistec` | BSD-3-Clause | go-fabric |
| `github.com/miekg/dns` | BSD-3-Clause | go-fabric |
| `golang.org/x/net` | BSD-3-Clause | go-fabric |
| `golang.org/x/sys` | BSD-3-Clause | go-fabric |
| `modernc.org/sqlite` | BSD-3-Clause | go-fabric (a direct dependency until S3, when the daemon moved to `controller.OpenDB`) |
| `modernc.org/libc` | MIT | modernc.org/sqlite |
| `modernc.org/mathutil` | BSD-3-Clause (see below) | modernc.org/sqlite |
| `modernc.org/memory` | BSD-3-Clause | modernc.org/sqlite |
| `github.com/dustin/go-humanize` | MIT | modernc.org/sqlite |
| `github.com/google/uuid` | BSD-3-Clause | modernc.org/sqlite |
| `github.com/remyoudompheng/bigfft` | BSD-3-Clause | modernc.org/mathutil |

`make licenses` runs go-licenses with an unknown licence disallowed, so a
new dependency whose licence the classifier cannot name fails the check.
The one named exception is `modernc.org/mathutil` (`--ignore`): its
`LICENSE` is the BSD-3-Clause text with the copyright line "The mathutil
Authors", whose wording go-licenses' classifier does not match; the text
is read and shipped (`licenses/modernc.org/mathutil/LICENSE`).

## Test fixtures

`protocol/testdata/compat/*.json` are the JSON examples of matterjs-server's
`docs/websockets_api.md` (<https://github.com/matter-js/matterjs-server>,
commit `8ceddf9a`), Copyright 2025-2026 Open Home Foundation, Apache License
2.0. They are the wire contract this server is compatible with; the README
there names their origin.
