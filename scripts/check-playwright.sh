#!/usr/bin/env bash
# Fail when @playwright/test differs from the Playwright that the flake's
# browsers were built for: the version pinned in web/package.json, and the
# one installed in web/node_modules. A mismatch makes Playwright look for
# browser builds that are not there.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
want="${PLAYWRIGHT_NIX_VERSION:?run inside the dev shell, which sets PLAYWRIGHT_NIX_VERSION}"
pinned="$(node -p "require('$root/web/package.json').devDependencies['@playwright/test']")"
installed="$(node -p "require('$root/web/node_modules/@playwright/test/package.json').version" 2>/dev/null || echo "not installed")"

if [ "$pinned" != "$want" ] || [ "$installed" != "$want" ]; then
	echo "The flake's Playwright browsers are for $want, but web/package.json pins @playwright/test $pinned and web/node_modules has $installed." >&2
	echo "Pin @playwright/test to exactly $want in web/package.json, then run: just web-deps" >&2
	exit 1
fi
echo "@playwright/test $want matches the flake's browsers"
