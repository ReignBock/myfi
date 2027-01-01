#!/usr/bin/env bash
# Start or stop the local PostgreSQL servers. Run inside the dev shell, which sets PGHOST.
# - .direnv/postgres holds the development, demo and browser test databases.
# - .direnv/postgres-test holds only the Go tests' databases. It does not wait for the disk,
#   so the tests are faster, and a power cut can damage it. Delete the directory if it does
#   not start.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
dev="${PGHOST:-$root/.direnv/postgres}"
tests="$root/.direnv/postgres-test"

# start <directory> [server options]
start() {
  local dir="$1" data="$1/data"
  mkdir -p "$dir"
  # The data directory counts as initialized only when PG_VERSION exists.
  # Without it, the directory is left over from a failed initdb: start over.
  if [ ! -f "$data/PG_VERSION" ]; then
    rm -rf "$data"
    initdb --auth=trust -U postgres -D "$data" >/dev/null
  fi
  if pg_ctl -D "$data" status >/dev/null 2>&1; then
    echo "PostgreSQL already running in $dir"
  else
    pg_ctl -D "$data" -l "$dir/postgres.log" -w \
      -o "-k $dir -c listen_addresses='' ${2:-}" start
  fi
}

# stop <directory>
stop() {
  if [ -d "$1/data" ] && pg_ctl -D "$1/data" status >/dev/null 2>&1; then
    pg_ctl -D "$1/data" -m fast -w stop
  else
    echo "PostgreSQL not running in $1"
  fi
}

case "${1:-}" in
start)
  start "$dev"
  start "$tests" "-c fsync=off -c synchronous_commit=off -c full_page_writes=off -c max_connections=300"
  ;;
stop)
  stop "$dev"
  stop "$tests"
  ;;
*)
  echo "usage: $0 start|stop" >&2
  exit 2
  ;;
esac
