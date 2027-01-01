{
  description = "myFi development shell";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { nixpkgs, ... }:
    let
      system = "x86_64-linux";
      pkgs = nixpkgs.legacyPackages.${system};
    in
    {
      devShells.${system}.default = pkgs.mkShell {
        packages = with pkgs; [
          go
          gopls
          golangci-lint
          govulncheck
          oapi-codegen
          goose
          nodejs_26
          postgresql_17
          playwright-driver.browsers
          trivy
          just
          jq
          actionlint
          shellcheck
          resvg
          # The GitHub Pages site (`just site`): the user guide and the API docs.
          redocly
          mdbook
        ];

        shellHook = ''
          # Outside a git checkout (or without git) the shell still opens,
          # rooted at the directory it was started in.
          root="$(git rev-parse --show-toplevel 2>/dev/null || echo "$PWD")"
          export PGHOST="$root/.direnv/postgres"
          export PGUSER=postgres
          export PGDATABASE=postgres
          export MYFI_TEST_DATABASE_URL="postgres:///postgres?host=$root/.direnv/postgres-test"
          export PLAYWRIGHT_BROWSERS_PATH=${pkgs.playwright-driver.browsers}
          export PLAYWRIGHT_NIX_VERSION=${pkgs.playwright-driver.version}
          export PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1
          # The browser tests use this font on every machine (web/playwright.config.ts), so a
          # text has the same width everywhere. Inter is the first font the pages ask for.
          export MYFI_E2E_FONTS=${pkgs.makeFontsConf { fontDirectories = [ pkgs.inter ]; }}
          # The font `just icons` draws the app icon letters with.
          export MYFI_ICON_FONT=${pkgs.inter}/share/fonts/truetype/Inter.ttc
        '';
      };
    };
}
