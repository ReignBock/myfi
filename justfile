# Commands for myFi. Run inside the flake dev shell (direnv loads it).

# List recipes.
default:
    @just --list

# Start the local PostgreSQL in .direnv/postgres (idempotent).
db:
    scripts/pg.sh start

# Stop the local PostgreSQL.
db-stop:
    scripts/pg.sh stop

# Install the pinned page packages from web/package-lock.json.
web-deps:
    cd web && npm ci

# Regenerate the Go server code and the pages' TypeScript types from api/openapi.yaml.
gen: web-deps
    oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml
    cd web && npm exec --no -- openapi-typescript ../api/openapi.yaml -o src/lib/api/schema.d.ts

# Fail when the generated code differs from what the OpenAPI file produces.
gen-check: gen
    git diff --exit-code -- internal/api/gen web/src/lib/api/schema.d.ts
    test -z "$(git ls-files --others --exclude-standard -- internal/api/gen web/src/lib/api/schema.d.ts)"

# golangci-lint (includes the gofmt formatter), actionlint for the workflows, Redocly lint, the pages' Prettier, ESLint, and svelte-check, and the user guide build.
lint: web-deps
    golangci-lint run ./...
    golangci-lint fmt --diff ./...
    actionlint .github/workflows/*.yml
    cd web && npm exec --no --package=@redocly/cli -- redocly lint ../api/openapi.yaml
    cd web && npm exec --no -- prettier --check .
    cd web && npm exec --no -- svelte-kit sync
    cd web && npm exec --no -- eslint .
    cd web && npm exec --no -- svelte-check --tsconfig ./tsconfig.json --fail-on-warnings
    # The service worker has its own tsconfig (worker types, not DOM), so svelte-check skips it.
    cd web && npm exec --no -- tsc -p src/service-worker
    # The user guide builds: a missing page or include fails it.
    mdbook build docs/user --dest-dir "$(mktemp -d)"

# Go tests against the local PostgreSQL (run `just db` first), then the pages' unit tests.
test: test-web
    go test -race ./...

# The pages' unit tests (Vitest).
test-web: web-deps
    cd web && npm exec --no -- vitest run

# Playwright, all four projects. It builds the pages and starts its own servers
# with scripts/e2e-server.sh on a fresh database (run `just db` first).
e2e: web-deps
    scripts/check-playwright.sh
    cd web && npm exec --no -- playwright test

# Known vulnerabilities: Go modules and the pages' shipped npm packages.
audit: audit-web
    govulncheck ./...

# Known vulnerabilities in the pages' shipped npm packages (a CI check step).
audit-web: web-deps
    cd web && npm audit --omit=dev --audit-level=high

# Known vulnerabilities in the server binary inside an image: the Go version
# and modules that ship (a CI image step). Build the image first.
audit-image image="myfi:ci":
    #!/usr/bin/env bash
    set -euo pipefail
    dir="$(mktemp -d)"
    trap 'rm -rf "$dir"' EXIT
    id="$(docker create "{{image}}")"
    docker cp -q "$id:/myfi" "$dir/myfi"
    docker rm "$id" >/dev/null
    govulncheck -mode=binary "$dir/myfi"

# Drift check, lint, and tests (the CI check job).
check: gen-check lint test

# The GitHub Pages site in _site: the user guide from docs/user, and the API docs at api/.
site:
    rm -rf _site
    mdbook build docs/user
    redocly build-docs api/openapi.yaml --output _site/api/index.html

# Local development on one origin, http://localhost:5173. Runs PostgreSQL, the
# fake sign-in provider on :9998, the fake SimpleFIN Bridge on :9997 (seeded
# from web/e2e/simplefin-seed.json), the Go server on :8081 (database
# myfi_dev), and the Vite dev server on :5173. These ports differ from the e2e
# servers' (:9999, :9996 and :8080), so `just dev` and `just e2e` can run side
# by side. Vite forwards /api and /auth to the Go server and keeps the Host and
# Origin headers. The Go server's public URL is the Vite origin, so its Origin
# check accepts the dev page's unsafe requests and sign-in returns to Vite.
# The encryption key for bank credentials lives in .direnv/dev/encryption-key,
# made on the first run and kept, so connections in myfi_dev stay readable.
# Get a setup token with `curl http://localhost:9997/setup-token`. Open
# http://localhost:5173; Ctrl-C stops everything.
#
# `just dev myfi_demo` (or `just demo`) uses the demo database and its own bank
# data instead; see `just demo`.
dev database="myfi_dev": db web-deps
    #!/usr/bin/env bash
    set -euo pipefail
    bin=.direnv/dev
    mkdir -p "$bin"
    bank=(-seed web/e2e/simplefin-seed.json)
    fresh=
    if ! psql -tAc "SELECT 1 FROM pg_database WHERE datname = '{{ database }}'" | grep -q 1; then
        createdb "{{ database }}"
        fresh=1
    fi
    if [ "{{ database }}" = myfi_demo ]; then
        [ -z "$fresh" ] || date +%F > "$bin/demo-date"
        bank=(-seed web/demo/bank.json -since "$(cat "$bin/demo-date")")
    fi
    if [ ! -s "$bin/encryption-key" ]; then
        (umask 077 && head -c 32 /dev/urandom | base64 > "$bin/encryption-key")
    fi
    go build -o "$bin/fake-oidc" ./cmd/fake-oidc
    go build -o "$bin/fake-simplefin" ./cmd/fake-simplefin
    go build -o "$bin/myfi" ./cmd/myfi
    trap 'kill $(jobs -p) 2>/dev/null' EXIT
    "$bin/fake-oidc" -addr localhost:9998 -issuer http://localhost:9998 &
    "$bin/fake-simplefin" -addr localhost:9997 "${bank[@]}" &
    # myFi reads the provider's discovery document at start, so wait for it.
    for _ in $(seq 100); do
        (exec 3<>/dev/tcp/127.0.0.1/9998) 2>/dev/null && break
        sleep 0.1
    done
    MYFI_LISTEN_ADDR=localhost:8081 \
        MYFI_PUBLIC_URL=http://localhost:5173 \
        MYFI_DATABASE_URL="postgres:///{{ database }}?host=$PGHOST" \
        MYFI_OIDC_ISSUER=http://localhost:9998 \
        MYFI_OIDC_CLIENT_ID=myfi \
        MYFI_OIDC_CLIENT_SECRET=test-secret \
        MYFI_API_AUDIENCE=myfi-api \
        MYFI_OIDC_USER_GROUPS=family \
        MYFI_OIDC_ADMIN_GROUPS=admins \
        MYFI_ENCRYPTION_KEY_FILE="$bin/encryption-key" \
        MYFI_LOG_LEVEL=debug \
        "$bin/myfi" &
    if [ -n "$fresh" ] && [ "{{ database }}" = myfi_demo ]; then
        # Amounts due start on the day an account was added. Ten days earlier
        # leaves the student loan's payment overdue.
        ( (cd web && node demo/import.mjs) &&
            psql -qd myfi_demo -c "update accounts set created_at = created_at - interval '10 days'" ||
            echo "The demo import failed. Fix the cause, then run just demo-reset.") &
    fi
    cd web && npm exec --no -- vite dev

# The app with demo data, in its own database, myfi_demo. The first run
# imports it (web/demo/import.mjs), with every date counted from that day. The
# demo bank goes on from there: pay, payments and shopping post on their days
# of the month, up to today. Sign in as Jordan or Casey.
demo: (dev "myfi_demo")

# Replace the demo data with a new import dated from today. It deletes what
# was changed in myfi_demo. Stop `just demo` first.
demo-reset: db
    dropdb --if-exists myfi_demo
    just demo

# Regenerate the app icons in web/static from the sources in web/icons. usvg
# turns the letters into paths with the Inter font from the flake, so the SVG
# and the PNGs look the same on every system. Commit the results.
icons:
    #!/usr/bin/env bash
    set -euo pipefail
    tmp="$(mktemp -d)"
    trap 'rm -rf "$tmp"' EXIT
    for name in icon icon-maskable; do
        usvg --skip-system-fonts --use-font-file "$MYFI_ICON_FONT" "web/icons/$name.src.svg" "$tmp/$name.svg"
        # usvg drops the viewBox; without it the SVG does not scale.
        sed -i '1s|<svg |<svg viewBox="0 0 48 48" |' "$tmp/$name.svg"
    done
    cp "$tmp/icon.svg" web/static/icon.svg
    resvg -w 192 -h 192 "$tmp/icon.svg" web/static/icon-192.png
    resvg -w 512 -h 512 "$tmp/icon.svg" web/static/icon-512.png
    resvg -w 512 -h 512 "$tmp/icon-maskable.svg" web/static/icon-maskable-512.png
    # iOS rounds the corners itself, so the touch icon is the full-bleed one.
    resvg -w 180 -h 180 "$tmp/icon-maskable.svg" web/static/apple-touch-icon.png
