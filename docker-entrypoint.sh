#!/bin/sh
set -eu

target="${TARGET:-server}"

case "$target" in
  server|localization-server)
    exec ./localization-server "$@"
    ;;
  worker|localization-worker)
    exec ./localization-worker "$@"
    ;;
  *)
    echo "unsupported TARGET: $target" >&2
    exit 64
    ;;
esac
