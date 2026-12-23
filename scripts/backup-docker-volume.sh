#!/bin/sh
set -eu

if [ "$#" -ne 2 ]; then
  echo "Usage: $0 DOCKER_VOLUME BACKUP_DIRECTORY" >&2
  exit 2
fi

volume=$1
backup_dir=$2
case "$volume" in
  ""|*[!a-zA-Z0-9_.-]*)
    echo "Invalid Docker volume name" >&2
    exit 2
    ;;
esac

docker volume inspect "$volume" >/dev/null
mkdir -p "$backup_dir"
backup_dir=$(CDPATH= cd -- "$backup_dir" && pwd)
chmod 700 "$backup_dir"
stamp=$(date -u +%Y%m%dT%H%M%SZ)
archive="$volume-$stamp.tar.gz"

docker run --rm \
  -v "$volume:/source:ro" \
  -v "$backup_dir:/backup" \
  alpine:3.20 \
  sh -c 'tar -czf "/backup/$1" -C /source .' sh "$archive"

chmod 600 "$backup_dir/$archive"
echo "Backup created: $backup_dir/$archive"
