#!/usr/bin/env bash
# Start or stop the local development PostgreSQL in .direnv/postgres.
# Run inside the dev shell, which sets PGHOST.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PGHOST="${PGHOST:-$root/.direnv/postgres}"
data="$PGHOST/data"

case "${1:-}" in
start)
  mkdir -p "$PGHOST"
  # The data directory counts as initialized only when PG_VERSION exists.
  # Without it, the directory is left over from a failed initdb: start over.
  if [ ! -f "$data/PG_VERSION" ]; then
    rm -rf "$data"
    initdb --auth=trust -U postgres -D "$data" >/dev/null
  fi
  if pg_ctl -D "$data" status >/dev/null 2>&1; then
    echo "PostgreSQL already running"
  else
    pg_ctl -D "$data" -l "$PGHOST/postgres.log" -w \
      -o "-k $PGHOST -c listen_addresses=''" start
  fi
  ;;
stop)
  if [ -d "$data" ] && pg_ctl -D "$data" status >/dev/null 2>&1; then
    pg_ctl -D "$data" -m fast -w stop
  else
    echo "PostgreSQL not running"
  fi
  ;;
*)
  echo "usage: $0 start|stop" >&2
  exit 2
  ;;
esac
