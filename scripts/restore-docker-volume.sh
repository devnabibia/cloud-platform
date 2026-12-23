#!/bin/sh
set -eu

if [ "$#" -ne 2 ]; then
  echo "Usage: CONFIRM_RESTORE=YES $0 DOCKER_VOLUME BACKUP_ARCHIVE" >&2
  exit 2
fi
if [ "${CONFIRM_RESTORE:-}" != "YES" ]; then
  echo "Refusing to restore without CONFIRM_RESTORE=YES" >&2
  exit 2
fi

volume=$1
archive=$2
case "$volume" in
  ""|*[!a-zA-Z0-9_.-]*)
    echo "Invalid Docker volume name" >&2
    exit 2
    ;;
esac
if [ ! -f "$archive" ]; then
  echo "Backup archive not found: $archive" >&2
  exit 1
fi
docker volume inspect "$volume" >/dev/null
archive_dir=$(CDPATH= cd -- "$(dirname -- "$archive")" && pwd)
archive_file=$(basename -- "$archive")

echo "WARNING: this overlays files in Docker volume '$volume'."
docker run --rm \
  -v "$volume:/target" \
  -v "$archive_dir:/backup:ro" \
  alpine:3.20 \
  sh -c 'tar -xzf "/backup/$1" --no-same-owner -C /target' sh "$archive_file"

echo "Restore extracted into Docker volume: $volume"
