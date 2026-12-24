# Compatibility fixtures

The JSON examples of matterjs-server's `docs/websockets_api.md`
(<https://github.com/matter-js/matterjs-server>, Copyright 2025-2026
Open Home Foundation, Apache-2.0, commit
`8ceddf9acb01d22256a8c4ce81176c192feccaa8`, version 1.6.1), one file per
fenced `json` block that parses, named `<command or event>.<kind>.json`
after the heading above it; `kind` is `request`, `response`, `event` or
`value` (a bare result). One example is adapted: `node_added.event.json`
has `"attributes": {}` where the documentation writes `{ ... }`.

`script/extract-compat-fixtures.py` regenerates them from a checkout:

```sh
python3 -I script/extract-compat-fixtures.py <matterjs-server>/docs/websockets_api.md protocol/testdata/compat
```

`controllerapi/compat_internal_test.go` holds the server's Go types against
them: every request decodes through the protocol's decoder, and every
result and event of them round-trips through the type the server
encodes it with, equal modulo key order (and modulo the documented
extensions of go-fabric-server, such as `capabilities` in `server_info`).

`python/` holds the shapes matterjs-server's documentation has no example
of, recorded in the shape of its python client (`python/README.md`); they
are checked the same way.
