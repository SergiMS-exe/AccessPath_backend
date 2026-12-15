{
  description = "AccessPath backend: Go / PostgreSQL / Redis / DuckDB";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs =
    {
      self,
      nixpkgs,
      flake-utils,
    }:
    flake-utils.lib.eachDefaultSystem (
      system:
      let
        pkgs = import nixpkgs { inherit system; };
      in
      {
        devShells.default = pkgs.mkShell {
          name = "accesspath-backend";

          # Toolchain provisto por Nix para que el Makefile no tenga que
          # descargar Go/air/etc. en NixOS.
          packages = with pkgs; [
            go
            gcc
            gnumake
            gopls
            gotools # goimports
            govulncheck
            golangci-lint
            air
            git
            curl
            jq
            unzip
            postgresql_16
            redis
            duckdb
            docker-client
            docker-compose
          ];

          # Intencionadamente minimo: el Makefile es la unica fuente de verdad
          # del layout de PATH. Solo redirigimos TMPDIR.
          shellHook = ''
            export TMPDIR="$PWD/.cache/tmp"
            mkdir -p "$TMPDIR"

            export GOFLAGS="-mod=mod"

            # El repo usa .golangci.yml en formato v1; el binario de nixpkgs es
            # v2 y no lo lee. Este helper fija la version que usa CI.
            golangci-lint-v1() {
              go run github.com/golangci/golangci-lint/cmd/golangci-lint@v1.62.2 run "$@"
            }

            # Genera docs/ con la misma version que CI.
            swag-init() {
              go run github.com/swaggo/swag/cmd/swag@v1.16.3 init -g cmd/server/main.go
            }

            echo "accesspath-backend: Go $(go version | cut -d' ' -f3)"
            echo "  make migrate-up | air | make test"
            echo "  ETL: DATABASE_URL=... ./scripts/import_overture.sh"
          '';
        };

        formatter = pkgs.nixfmt;
      }
    );
}
