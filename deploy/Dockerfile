# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.
#
# go-fabric-server image: a static binary (CGO_ENABLED=0) on distroless,
# non-root. Multi-arch through BuildKit: the builder cross-compiles for
# TARGETPLATFORM (linux/amd64, linux/arm64).
#
# Run it with host networking — Matter needs the host's IPv6 link and
# mDNS — and a volume for the state:
#
#   docker run -d --network host --restart unless-stopped --stop-timeout 60 -v fabric-server:/data ghcr.io/thingfabric/go-fabric-server
#
# The default listener is 127.0.0.1:5580, the URL Home Assistant's Matter
# integration connects to on the same host (ws://localhost:5580/ws). A
# listener beyond loopback needs FABRIC_SERVER_TOKEN; see docs/operations.md.

# Builder and runtime pinned by tag and digest (read on 2026-12-03 with
# docker buildx imagetools inspect), so the image is reproducible from its
# commit; Dependabot's docker entry moves both.

# ---------- build ----------
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown
ENV CGO_ENABLED=0
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} go build -trimpath \
      -ldflags="-s -w \
        -X thingfabric.dev/go-fabric-server/internal/version.Version=${VERSION} \
        -X thingfabric.dev/go-fabric-server/internal/version.Commit=${COMMIT} \
        -X thingfabric.dev/go-fabric-server/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/fabric-server ./cmd/fabric-server && \
    mkdir -p /out/data

# ---------- runtime ----------
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=builder /out/fabric-server /usr/local/bin/fabric-server
# The licence texts the binary redistributes (THIRD-PARTY-NOTICES.md).
COPY LICENSE THIRD-PARTY-NOTICES.md /usr/share/doc/fabric-server/
COPY licenses /usr/share/doc/fabric-server/licenses
COPY --from=builder --chown=nonroot:nonroot /out/data /data
USER nonroot:nonroot
VOLUME ["/data"]
ENV FABRIC_SERVER_STORAGE_PATH=/data \
    FABRIC_SERVER_LISTEN=127.0.0.1:5580
EXPOSE 5580
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD ["/usr/local/bin/fabric-server", "--health-check", "listen"]
ENTRYPOINT ["/usr/local/bin/fabric-server"]
