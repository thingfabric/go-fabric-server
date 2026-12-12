# SPDX-License-Identifier: Apache-2.0
# Home Assistant add-on Dockerfile (the local-build fallback; the preferred path
# is the pre-built image `image:` in addon/config.yaml names, built by
# .github/workflows/addon-image.yml).
#
# The Go sources are at the repository root: build with the root as context,
#
#   docker build -f addon/Dockerfile -t go-fabric-server-addon .
#
# (another architecture: --build-arg BUILD_FROM=ghcr.io/home-assistant/<arch>-base:<pin>).

# BUILD_FROM (the per-arch HA base image) is the runtime stage's FROM; an ARG
# used in a FROM is declared before the first FROM. The default is the amd64
# base pinned by digest (io.hass.base.version 2026.11.1, read on 2026-12-02),
# so a plain local build is reproducible from its commit; the image workflow
# passes each architecture's base.
ARG BUILD_FROM=ghcr.io/home-assistant/amd64-base:latest@sha256:d4d8bc2b0b4b6158a2c8c863f2a4d20e84d98f829724bf34c3b165f8e3cee33f

# ---------- Stage 1: build the Go binary ----------
# Pinned by tag and digest (read on 2026-12-03); Dependabot's docker entry
# moves it.
FROM golang:1.27.5-alpine@sha256:373193bcdbf03ded14f4fce730caddd5fd877bebf719d7829c50a75589e45c8d AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=addon
ARG COMMIT=none
ARG BUILD_DATE=unknown
ENV CGO_ENABLED=0
RUN go build -trimpath \
      -ldflags="-s -w \
        -X thingfabric.dev/go-fabric-server/internal/version.Version=${VERSION} \
        -X thingfabric.dev/go-fabric-server/internal/version.Commit=${COMMIT} \
        -X thingfabric.dev/go-fabric-server/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/fabric-server ./cmd/fabric-server

# ---------- Stage 2: Home Assistant add-on runtime ----------
FROM ${BUILD_FROM}
COPY --from=builder /out/fabric-server /usr/bin/fabric-server
# The licence texts the binary redistributes (THIRD-PARTY-NOTICES.md).
COPY LICENSE THIRD-PARTY-NOTICES.md /usr/share/doc/fabric-server/
COPY licenses /usr/share/doc/fabric-server/licenses
COPY script/run.sh /run.sh
RUN chmod +x /run.sh
# The hot backup's hooks (config.yaml backup_pre and backup_post): one
# script under two names, each a command of one word.
COPY script/backup-hook.sh /usr/bin/fabric-server-backup-pre
RUN chmod +x /usr/bin/fabric-server-backup-pre \
 && ln -s fabric-server-backup-pre /usr/bin/fabric-server-backup-post
# The stop (SR-P3-cfg-40, decision 39). The base's s6-overlay /init is
# PID 1 and run.sh, which exec's the daemon, its CMD (config.yaml
# `init: false`). S6_CMD_RECEIVE_SIGNALS=1 hands the TERM of `docker stop`
# to the CMD at once, so the daemon's own budgets (5 s per API half, then
# 30 s for the teardown) govern, and the container's shutdown follows its
# exit; without it the CMD got TERM only at the end of s6's shutdown and
# KILL 3 s later (S6_KILL_GRACETIME's default). That grace stays at its
# default (decision 46): s6 starts its final stage only after the daemon
# exited, and there s6 waits the whole grace before its KILL, so 45 s made
# every stop last 46 s (measured in CI on #102). The manifest's timeout: 60
# bounds Docker's wait.
ENV S6_CMD_RECEIVE_SIGNALS=1
# The forwarder s6-overlay installs for it (libexec/stage0 copies
# etc/s6-linux-init/skel/CMDSIG over .s6-svscan/SIGTERM) runs
# `kill -s TERM -- "$pid"` under the base's busybox sh, whose kill takes
# `--` only as its first argument: every stop logged
# `sh: invalid number '--'` (busybox procps/kill.c), though the TERM still
# reached the daemon. s6-overlay fixed the line in 3420e2e ("Fix CMDSIG for
# busybox kill", after v3.2.3.2, the base's version); this is that fix, and
# a no-op once the base carries it. The grep fails the build if the
# forwarder changed shape.
RUN cmdsig=/package/admin/s6-overlay/etc/s6-linux-init/skel/CMDSIG \
 && sed -i 's/ -- "\$pid"/ "$pid"/' "$cmdsig" \
 && grep -qF 'kill -s "${0##*/SIG}" "$pid"' "$cmdsig"
ARG BUILD_ARCH=amd64
# io.hass.version: the image workflow and `make addon-image` pass the
# version; a bare local build is labelled dev.
ARG BUILD_VERSION=dev
LABEL \
  io.hass.version="${BUILD_VERSION}" \
  io.hass.type="addon" \
  io.hass.arch="${BUILD_ARCH}"
CMD ["/run.sh"]
