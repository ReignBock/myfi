#!/usr/bin/env bash
# Write the money totals that the server of a commit computes from the demo
# data. Run it for two commits on the same day and diff the files: a change
# that only moves data gives no difference.
#
# usage: scripts/bills-check.sh <git-ref> <out.json>
#
# The first run dumps the database myfi_demo to .direnv/bills-check/demo.sql,
# and every later run starts from that dump. Set BILLS_CHECK_DEMO_PGHOST to the
# socket directory of the PostgreSQL that holds myfi_demo for that first run.
# Each run restores the dump into myfi_bills_check in this checkout's
# PostgreSQL, where the server of <git-ref> migrates it. Uncommitted changes
# are not part of the run. Run inside the dev shell.
set -euo pipefail

if [ $# -ne 2 ]; then
	echo "usage: $0 <git-ref> <out.json>" >&2
	exit 2
fi
ref=$1
out=$2

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# Every command below, except the dump, uses this checkout's own PostgreSQL,
# whatever the calling shell points at.
export PGHOST="$root/.direnv/postgres" PGUSER=postgres
unset PGHOSTADDR PGPORT PGDATABASE PGSERVICE
dump="$root/.direnv/bills-check/demo.sql"
db=myfi_bills_check
commit="$(git -C "$root" rev-parse --verify "$ref^{commit}")"

if [ ! -f "$dump" ]; then
	demo_host="${BILLS_CHECK_DEMO_PGHOST:?set it to the socket directory of the PostgreSQL that holds myfi_demo}"
	mkdir -p "$(dirname "$dump")"
	pg_dump -h "$demo_host" --no-owner --no-privileges -f "$dump.part" myfi_demo
	mv "$dump.part" "$dump"
fi

tmp="$(mktemp -d)"
pids=()
cleanup() {
	if [ ${#pids[@]} -gt 0 ]; then
		kill "${pids[@]}" 2>/dev/null || true
		wait "${pids[@]}" 2>/dev/null || true
	fi
	if [ -d "$tmp/tree" ]; then
		git -C "$root" worktree remove --force "$tmp/tree"
	fi
	rm -rf "$tmp"
}
trap cleanup EXIT

git -C "$root" worktree add --quiet --detach "$tmp/tree" "$commit"
# The server starts without the built pages; only its API is read.
go build -C "$tmp/tree" -buildvcs=false -o "$tmp/bin/" ./cmd/myfi ./cmd/fake-oidc

"$root/scripts/pg.sh" start >/dev/null
dropdb --if-exists --force "$db"
createdb "$db"
psql -q -v ON_ERROR_STOP=1 -d "$db" -f "$dump" >/dev/null
# A bank sync would change the data. A full request ledger makes the server
# skip every connection.
psql -q -v ON_ERROR_STOP=1 -d "$db" -c "insert into simplefin_requests (connection_id, kind, ok)
	select id, 'manual', true from simplefin_connections, generate_series(1, 24)"
# The demo gives only Jordan finance days. Casey gets the same ones, so Casey's
# panels are compared too.
psql -q -v ON_ERROR_STOP=1 -d "$db" -c "insert into finance_days (person_id, day)
	select casey.id, f.day from finance_days f
	join people jordan on jordan.id = f.person_id and jordan.sub = 'jordan'
	cross join people casey where casey.sub = 'casey'"

read -r app_port oidc_port < <(node -e '
	const servers = [0, 1].map(() => require("net").createServer().listen(0, "127.0.0.1"));
	Promise.all(servers.map((s) => new Promise((done) => s.on("listening", done)))).then(() => {
		console.log(servers.map((s) => s.address().port).join(" "));
		servers.forEach((s) => s.close());
	});')

# Wait until the process started last listens on a port.
wait_for() {
	for _ in $(seq 300); do
		kill -0 "${pids[-1]}" 2>/dev/null || break
		if (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; then
			return
		fi
		sleep 0.1
	done
	echo "nothing listens on port $1" >&2
	tail -n 20 "$tmp"/*.log >&2
	exit 1
}

"$tmp/bin/fake-oidc" -addr "127.0.0.1:$oidc_port" -issuer "http://localhost:$oidc_port" >"$tmp/oidc.log" 2>&1 &
pids+=($!)
wait_for "$oidc_port"

MYFI_LISTEN_ADDR="127.0.0.1:$app_port" \
	MYFI_PUBLIC_URL="http://localhost:$app_port" \
	MYFI_DATABASE_URL="postgres:///$db?host=$PGHOST" \
	MYFI_OIDC_ISSUER="http://localhost:$oidc_port" \
	MYFI_OIDC_CLIENT_ID=myfi \
	MYFI_OIDC_CLIENT_SECRET=test-secret \
	MYFI_API_AUDIENCE=myfi-api \
	MYFI_OIDC_USER_GROUPS=family \
	MYFI_OIDC_ADMIN_GROUPS=admins \
	"$tmp/bin/myfi" >"$tmp/myfi.log" 2>&1 &
pids+=($!)
wait_for "$app_port"
# The server makes the due recurring bills as it starts.
sleep 1

node "$root/scripts/bills-check.mjs" "http://localhost:$app_port" "$out"
