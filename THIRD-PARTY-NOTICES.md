# Third-Party Notices

go-fabric-server is licensed under the Apache License 2.0 (see
[`LICENSE`](LICENSE)). It depends on six Go modules directly (go-fabric, its BlueZ central and peripheral thingfabric.dev/go-fabric/ble/bluez, its ESPHome-proxy central thingfabric.dev/go-fabric/ble/esphome, its wpa_supplicant Wi-Fi driver thingfabric.dev/go-fabric/wifi/wpasupplicant, coder/websocket, go-fabric-ui); every
further dependency is a decision recorded here (MIT, Apache-2.0, BSD and
the equivalent ISC only). Files with portions of another project name it in
their copyright line; the works are listed under
[Works with portions in this tree](#works-with-portions-in-this-tree), and
[docs/provenance.md](docs/provenance.md) states the rules.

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
- Reason: the one place of Matter knowledge.

### thingfabric.dev/go-fabric/ble/bluez — Apache-2.0

go-fabric's BLE central on BlueZ over the system bus (`--bluetooth-adapter`)
and its BLE peripheral (`--bridge-bluetooth-adapter`),
a module of its own so the D-Bus dependency stays out of go-fabric.

- Source: <https://github.com/thingfabric/go-fabric/tree/main/ble/bluez>
- Copyright (C) 2026 The go-fabric Authors. Apache License 2.0; its own
  notices (matter.js, connectedhomeip, OpenThread) travel with it.
- Reason: commissioning over the host's Bluetooth adapter.

### thingfabric.dev/go-fabric/ble/esphome — Apache-2.0

go-fabric's BLE central over ESPHome Bluetooth proxies on the ESPHome native
API (`--bluetooth-proxy`), pure Go, a module of its own so the Noise
dependency stays out of go-fabric.

- Source: <https://github.com/thingfabric/go-fabric/tree/main/ble/esphome>
- Copyright (C) 2026 The go-fabric Authors. Apache License 2.0; its own
  notices (matter.js, aioesphomeapi) travel with it.
- Reason: commissioning through a Bluetooth proxy on the network.

### thingfabric.dev/go-fabric/wifi/wpasupplicant — Apache-2.0

go-fabric's Wi-Fi driver through wpa_supplicant's D-Bus interface
(`--bridge-wifi-interface`, the first device node's `node.Network.WiFi`), a
module of its own so the D-Bus dependency stays out of go-fabric.

- Source: <https://github.com/thingfabric/go-fabric/tree/main/wifi/wpasupplicant>
- Copyright (C) 2026 The go-fabric Authors. Apache License 2.0; its own
  notices (connectedhomeip) travel with it.
- Reason: a device node commissioned over BLE joins the Wi-Fi network it is
  given (go-fabric ADR 0031).

### github.com/coder/websocket — ISC

The WebSocket transport: pure Go, context-aware, concurrent writes.

- Source: <https://github.com/coder/websocket>
- Copyright (c) 2025 Coder. ISC License, see
  [`licenses/github.com/coder/websocket/`](licenses/github.com/coder/websocket/).
- The ISC licence is the permissive equivalent of MIT.

### thingfabric.dev/go-fabric-ui — Apache-2.0

The pages (`--web`, the add-on's Ingress): `fabricui.Handler` with its
built bundle embedded in the module (no Node.js toolchain here), the node
family and, from v0.2.0, the controller family through its adapter
`fabricui/gofabric`.

- Source: <https://github.com/thingfabric/go-fabric-ui>
- Copyright (C) 2026 The go-fabric-ui Authors. Apache License 2.0; its own
  notices (matter.js, matterjs-server, the bundle's works) travel in its
  `THIRD-PARTY-NOTICES.md` and `licenses/`.
- Reason: one web interface for the family's daemons.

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
| `modernc.org/sqlite` | BSD-3-Clause | go-fabric (`controller.OpenDB`) |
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

## Works with portions in this tree

The files concerned name the work in the second line of their head. All of
these works are licensed under the Apache License 2.0, whose text is
[`LICENSE`](LICENSE).

### matterjs-server — Apache-2.0

matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0
([text](LICENSE)).

- Source: <https://github.com/matter-js/matterjs-server>, read at `8e5c5ea4`
  (1.6.2).
- Portions: commands, events, camera, topology and firmware upload in
  `controllerapi/`, the connection and the envelopes in `protocol/`, the client
  in `client/`, the image store in `internal/otastore/`, and tests of these.
- Generated: the definitions of vendor clusters below `cluster/custom` and the
  entries of `cluster/custom/custom.json` whose origin is `extract`, from
  `packages/custom-clusters`, read at `9df552b`: ids, names, types and
  constraints, no descriptions. `internal/gen` reads them into
  `protocol/schema/schema.json` and `protocol/schema/tables_gen.go`.
  `script/custom-clusters-reader.ts` reads that package.
- Ported tests: `cluster/custom/custom_parity_matterjsserver_test.go`, whose
  cases name their file, and those of `script/customsnapshot`.
- `protocol/testdata/compat/*.json`: the 90 JSON examples of its
  `docs/websockets_api.md` (commit
  `8e5c5ea482efa94053919495a03b6c133452ce6d`), unchanged but for
  `node_added.event.json`. `protocol/testdata/compat/python/*.json`: 21
  messages composed here in the shape of its python client; the messages of the
  errors 100 and 102 to 106 are its texts. The README of each directory names
  the origin.

### python-matter-server — Apache-2.0

python-matter-server, Copyright 2022 Stefan Agner, Apache-2.0
([text](LICENSE)).

- Source: <https://github.com/home-assistant-libs/python-matter-server>.
- Portions: error codes and models of its WebSocket API in `protocol/` and
  `controllerapi/`.

### matter.js — Apache-2.0

matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0
([text](LICENSE), [notice](licenses/thingfabric.dev/go-fabric/licenses/NOTICE-matter.js.txt)).

- Source: <https://github.com/matter-js/matter.js>, read at `effbe2151`.
- Portions: its data model, which go-fabric carries as `parity/schema.json` and
  `internal/gen` reads, in `protocol/schema/*.json`,
  `protocol/schema/tables_gen.go` and `bridgeapi/clusters_gen.go`; the
  conversion of names in `internal/gen/snapshot.go`; rules and values in
  `controllerapi/` and its tests.
- Portions: code of its certification suite (`packages/testing` and
  `support/chip-testing`, at the commit of `test/cert/matterjs.ref`), which
  `script/cert/patches/go-fabric-server-controller.patch` quotes and changes,
  and its PICS keys in `test/cert/pics.txt`.

### connectedhomeip — Apache-2.0

connectedhomeip, Copyright 2020-2026 Project CHIP Authors, Apache-2.0
([text](LICENSE), [notice](licenses/thingfabric.dev/go-fabric/licenses/NOTICE-connectedhomeip.txt)).

- Source: <https://github.com/project-chip/connectedhomeip>, read at `043d5633`.
- Portions: values and cases in tests.

### Home Assistant Core — Apache-2.0

Home Assistant Core, Copyright The Home Assistant Authors, Apache-2.0
([text](LICENSE)).

- Source: <https://github.com/home-assistant/core>, read at 2026.12.0. Its
  licence file names no holder; its `pyproject.toml` names the authors.
- Portions: the calls its Matter integration makes, in `test/compat/`.

### addons-example — Apache-2.0

Home Assistant's example add-on (home-assistant/addons-example, example/apparmor.txt at 78c6864; its licence file names no holder), Apache-2.0
([text](LICENSE)).

- Source: <https://github.com/home-assistant/addons-example>.
- Portions: rules of the AppArmor profile `addon/apparmor.txt`.
