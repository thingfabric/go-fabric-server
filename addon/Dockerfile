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
FROM golang:1.27.4-alpine AS builder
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
COPY script/run.sh /run.sh
RUN chmod +x /run.sh
ARG BUILD_ARCH=amd64
ARG BUILD_VERSION=0.3.0
LABEL \
  io.hass.version="${BUILD_VERSION}" \
  io.hass.type="addon" \
  io.hass.arch="${BUILD_ARCH}"
CMD ["/run.sh"]
