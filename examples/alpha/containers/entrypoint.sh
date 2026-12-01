#!/bin/sh
set -eu

set -a
. /run/secrets/node.env
set +a

exec "$@"
