#!/bin/sh
set -eu

if [ -f /run/secrets/node.env ]; then
  set -a
  . /run/secrets/node.env
  set +a
fi

exec "$@"
