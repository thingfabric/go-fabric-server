#!/bin/bash
mkdir -p /run/dbus; rm -f /run/dbus/pid /run/avahi-daemon/pid; dbus-daemon --system --fork; avahi-daemon --daemonize --no-chroot 2>/dev/null; git config --global --add safe.directory '*'; exec "$@"
