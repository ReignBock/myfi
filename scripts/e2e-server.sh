#!/usr/bin/env bash
# Start everything the end-to-end tests need, on a fresh database: the fake
# sign-in provider on :9999, the fake SimpleFIN Bridge on :9996 (seeded from
# web/e2e/simplefin-seed.json), and myFi on http://localhost:8080.
# Playwright's webServer runs this script and stops it after the tests.
# Run inside the dev shell, which sets PGHOST.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
bin="$root/.direnv/e2e"
db=myfi_e2e

"$root/scripts/pg.sh" start >/dev/null
dropdb --if-exists --force "$db"
createdb "$db"

# Build the binaries first, so stopping this script stops the servers
# themselves (go run would leave its child running).
mkdir -p "$bin"
(cd "$root/web" && npm run build >/dev/null)
(cd "$root" && go build -o "$bin/fake-oidc" ./cmd/fake-oidc &&
	go build -o "$bin/fake-simplefin" ./cmd/fake-simplefin &&
	go build -o "$bin/myfi" ./cmd/myfi)

trap 'kill $(jobs -p) 2>/dev/null' EXIT
"$bin/fake-oidc" -addr localhost:9999 -issuer http://localhost:9999 &
"$bin/fake-simplefin" -addr localhost:9996 -seed "$root/web/e2e/simplefin-seed.json" &

# myFi reads the provider's discovery document at start, and the tests ask
# the fake Bridge for setup tokens, so wait for both.
for port in 9999 9996; do
	for _ in $(seq 100); do
		(exec 3<>/dev/tcp/127.0.0.1/$port) 2>/dev/null && break
		sleep 0.1
	done
done

# The database is new each run, so a new encryption key each run is enough.
MYFI_LISTEN_ADDR=localhost:8080 \
	MYFI_PUBLIC_URL=http://localhost:8080 \
	MYFI_DATABASE_URL="postgres:///$db?host=$PGHOST" \
	MYFI_OIDC_ISSUER=http://localhost:9999 \
	MYFI_OIDC_CLIENT_ID=myfi \
	MYFI_OIDC_CLIENT_SECRET=test-secret \
	MYFI_API_AUDIENCE=myfi-api \
	MYFI_OIDC_USER_GROUPS=family \
	MYFI_OIDC_ADMIN_GROUPS=admins \
	MYFI_ENCRYPTION_KEY="$(head -c 32 /dev/urandom | base64)" \
	"$bin/myfi" &
wait -n
