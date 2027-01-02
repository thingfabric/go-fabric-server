# A bridge host in Python

`bridge.py` is a host of go-fabric-server's bridge half (`/bridge`) in 140
lines of Python: it declares one lamp (an OnOffLight whose Toggle it
answers itself), prints the pairing codes, answers each `command` event
before its deadline, `set`s the lamp's new state and takes over what a
controller changed. When the connection ends, or the bridge has another client,
it connects again with a growing pause and declares the lamp as it is then. It shows the protocol to a non-Go host; it is not run
in CI.

```sh
fabric-server --controller=false --bridge --listen 127.0.0.1:5580 --storage-path ./data --token-file ./data-token
pip install websockets
FABRIC_SERVER_TOKEN=$(cat ./data-token) FABRIC_SERVER_URL=ws://127.0.0.1:5580/bridge python3 bridge.py
```

Pair the printed code with a controller (Apple Home, Google Home, Home
Assistant); toggling the lamp there reaches `on_event` as a `command`
event. `--bridge` on a TCP listener needs a token, so the daemon runs with `--token-file` (created on the first start) and the script sends it from `FABRIC_SERVER_TOKEN`. Every message is in
[`docs/protocol.md`](../../docs/protocol.md), section "The bridge half"; what a host
does after a lost connection is a section of its own there.
