# Contributing to myFi

## Set up

1. Install Nix with flakes enabled.
2. Install direnv and hook it into your shell.
3. Clone the repository and enter it.
4. Run `direnv allow`. direnv loads the development shell from `nix/`, with every tool the project uses.

Without direnv, run each command as `nix develop path:./nix --command <cmd>`. The flake loads as `path:./nix` because the repository uses SHA-256 object IDs.

## Commands

| Command | Does |
| --- | --- |
| `just db` | Starts the local PostgreSQL. |
| `just lint` | Runs the linters. |
| `just test` | Runs the tests. Run `just db` first. |
| `just check` | Checks the generated code, then runs the linters and the tests. |
| `just e2e` | Runs the Playwright tests. Run `just db` first. |
| `just dev` | Runs the app locally at <http://localhost:5173> with a fake sign-in provider. |
| `just gen` | Regenerates the API code from `api/openapi.yaml`. |
| `just icons` | Regenerates the app icons in `web/static` from `web/icons`. Commit the results. |

Run one Go test:

```sh
go test -race ./internal/money -run 'TestSplit/odd_cent'
```

Database tests read `MYFI_TEST_DATABASE_URL`, which the development shell sets.

## Pull requests

1. Branch from `main`.
2. Run `just check` before you push.
3. Open a pull request. The `main` branch takes changes only through pull requests, and every check must pass.
4. Give the pull request a Conventional Commit title, for example `docs: fix a typo in the deploy guide`.

Allowed title types: `feat`, `fix`, `docs`, `build`, `ci`, `refactor`, `test`, `chore`, `perf`, `revert`.

Pull requests are squash merged, and the title becomes the commit message. A `feat`, `fix`, or `perf` title starts a release.

`!` after the type (`feat!:`), or a `BREAKING CHANGE:` footer, makes a major release.
