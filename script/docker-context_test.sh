#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
#
# .dockerignore: the build context of the images has the sources and leaves out
# what a checkout holds besides them, the stores and environment files of a
# development run first. The context is built from marker files in a directory of
# its own and read back as BuildKit received it.
#
#   script/docker-context_test.sh        (the CI job that builds the images)
#
# Needs docker with BuildKit; pulls no image.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

in=(go.mod go.sum cmd/x/main.go licenses/a/LICENSE script/run.sh LICENSE THIRD-PARTY-NOTICES.md)
out=(.git/config .env deploy/local.env data/api_token data/sub/x.json fabric.db cmd/x/dev.db-wal bin/x dist/x notes/x.md .cert/runs/x)
for f in "${in[@]}" "${out[@]}"; do
	mkdir -p "$work/ctx/$(dirname "$f")"
	echo "$f" >"$work/ctx/$f"
done
cp "$root/.dockerignore" "$work/ctx/"
printf 'FROM scratch\nCOPY . /\n' >"$work/Dockerfile"
DOCKER_BUILDKIT=1 docker build --quiet --file "$work/Dockerfile" --output "type=local,dest=$work/got" "$work/ctx" >/dev/null

failures=0
for f in "${in[@]}"; do
	[ -e "$work/got/$f" ] || { echo "FAIL: $f is not in the build context"; failures=1; }
done
for f in "${out[@]}"; do
	[ ! -e "$work/got/$f" ] || { echo "FAIL: $f is in the build context"; failures=1; }
done
[ "$failures" -eq 0 ] || exit 1
echo "docker context: the sources are in it, ${#out[@]} kinds of local file are not"
