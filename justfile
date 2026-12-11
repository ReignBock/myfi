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

# gofmt check and golangci-lint.
lint:
    test -z "$(gofmt -l .)" || { gofmt -l .; exit 1; }
    golangci-lint run ./...

# Go tests against the local PostgreSQL (run `just db` first).
test:
    go test -race ./...

# Lint and test.
check: lint test
