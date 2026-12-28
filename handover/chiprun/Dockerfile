FROM ubuntu:24.04
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git make g++ python3 xz-utils dbus avahi-daemon libavahi-client3 libglib2.0-0 libpcsclite1 libevent-dev libnl-3-200 libnl-route-3-200 iproute2 procps docker.io \
 && curl -fsSL https://nodejs.org/dist/latest-v24.x/ | grep -o 'node-v24[0-9.]*-linux-arm64.tar.xz' | head -1 > /tmp/n && curl -fsSL "https://nodejs.org/dist/latest-v24.x/$(cat /tmp/n)" | tar -xJ -C /usr/local --strip-components=1 && node --version
