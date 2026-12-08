#!/usr/bin/env bash
# Verify that each bundled Xugu SDK links for its target Linux architecture.
# This script never opens a database connection or consumes credentials.
set -u

IMAGE="${XUGU_GO_IMAGE:-docker.m.daocloud.io/library/golang:1.26}"
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
DRIVER="$ROOT/go-driver-xugudbsql"

if ! command -v docker >/dev/null 2>&1; then
  echo "docker is required (image: $IMAGE)" >&2
  exit 2
fi

status=0
for arch in amd64 arm64; do
  echo "== linux/$arch ($IMAGE) =="
  if ! docker run --rm --platform="linux/$arch" \
      -e CGO_ENABLED=1 \
      -v "$ROOT:/xugu:ro" -w /xugu/go-driver-xugudbsql "$IMAGE" \
      sh -eu -c 'go test -run "^$" ./...' ; then
    echo "linux/$arch: unavailable or build/link verification failed" >&2
    status=1
  else
    echo "linux/$arch: SDK loaded and driver package compiled"
  fi
done

exit "$status"
