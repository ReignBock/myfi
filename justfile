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

# Regenerate the Go server code and the pages' TypeScript types from api/openapi.yaml.
gen:
    oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml
    cd web && npm exec -- openapi-typescript ../api/openapi.yaml -o src/lib/api/schema.d.ts

# Fail when the generated code differs from what the OpenAPI file produces.
gen-check: gen
    git diff --exit-code -- internal/api/gen web/src/lib/api
    test -z "$(git ls-files --others --exclude-standard -- internal/api/gen web/src/lib/api)"

# golangci-lint (includes the gofmt formatter) and Redocly lint.
lint:
    golangci-lint run ./...
    golangci-lint fmt --diff ./...
    cd web && npm exec -- redocly lint ../api/openapi.yaml

# Go tests against the local PostgreSQL (run `just db` first).
test:
    go test -race ./...

# Drift check, lint, and test.
check: gen-check lint test
