#!/bin/sh
# Bind mounts that Docker creates belong to root, so fix the owner of the top
# directories (not their contents) and then drop root.
set -eu
PUID="${PUID:-1000}"
PGID="${PGID:-1000}"
mkdir -p "$DOWNLOAD_DIR" "$CONFIG_DIR"
chown "$PUID:$PGID" "$DOWNLOAD_DIR" "$CONFIG_DIR"
exec su-exec "$PUID:$PGID" "$@"
