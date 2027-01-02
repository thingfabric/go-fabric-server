#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
#
# Writes a fixture of TestUpgrade: builds fabric-server at a release tag, and
# go-fabric's reference bridge and controller of the version the tag's go.mod
# names, and lets
# write/main.go give the running release its state.
#
#   internal/daemon/testdata/upgrade/write.sh v0.21.0
#   internal/daemon/testdata/upgrade/write.sh v0.13.1 sealed
#
# The release runs in a container without a base image, on a network of its own
# with the addresses and the host name below: nothing of the machine, nor of a
# device beside it, gets into the databases. Needs Docker and the tag.
set -euo pipefail

tag=$1
sealed=${2:-}
name=$tag${sealed:+-sealed}
here=$(cd "$(dirname "$0")" && pwd)
root=$(git -C "$here" rev-parse --show-toplevel)
work=$(mktemp -d)
id=fabric-server-fixture-$$
# shellcheck disable=SC2329 # invoked by the trap below
cleanup() {
	docker rm -f "$id" >/dev/null 2>&1 || true
	docker network rm "$id" >/dev/null 2>&1 || true
	docker rmi -f "$id" >/dev/null 2>&1 || true
	git -C "$root" worktree remove --force "$work/src" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT

arch=$(docker version --format '{{.Server.Arch}}')
build() { CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -C "$1" -trimpath -o "$work/image/$2" "$3"; }

git -C "$root" worktree add --detach "$work/src" "$tag" >&2
mkdir -p "$work/image" "$work/out"
build "$work/src" fabric-server ./cmd/fabric-server
gofabric=$(cd "$work/src" && go list -m -f '{{.Path}}@{{.Version}}' all | grep '/go-fabric@')
for example in reference-bridge reference-controller; do
	build "$(cd "$work/src" && go list -m -f '{{.Dir}}' "${gofabric%@*}")" "$example" "./examples/$example"
done
build "$root" write "$here/write"

printf 'FROM scratch\nCOPY . /\n' | docker build -q -t "$id" -f - "$work/image" >/dev/null
docker network create --internal --ipv6 --subnet 192.0.2.0/24 --subnet 2001:db8::/64 "$id" >/dev/null
# SYS_ADMIN is for the bind mount of the deleted node's store (tombstone).
status=0
docker run --name "$id" --network "$id" --ip 192.0.2.10 --ip6 2001:db8::10 --mac-address 00:00:5e:00:53:10 --hostname fixture \
	--cap-add SYS_ADMIN --entrypoint /write "$id" \
	--release "$tag" --commit "$(git -C "$work/src" rev-parse HEAD)" --go-fabric "$gofabric" \
	--go "$(go version "$work/image/fabric-server" | awk '{print $NF}')" ${sealed:+--sealed} >"$work/log" 2>&1 || status=$?
if [[ $status -ne 0 ]]; then
	tail -n "${LOG_LINES:-60}" "$work/log" >&2
	exit "$status"
fi
docker cp "$id:/out/." "$work/out" >/dev/null
rm -f "$work"/out/data/*.lock "$work"/out/data/*.pid
COPYFILE_DISABLE=1 tar -C "$work/out/data" --uid 0 --gid 0 --uname '' --gname '' -cf - . | gzip -9n >"$here/$name.tar.gz"
cp "$work/out/origin.json" "$here/$name.json"
ls -l "$here/$name".* >&2
