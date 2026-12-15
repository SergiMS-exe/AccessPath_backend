# AccessPath backend — Go / PostgreSQL / Redis / DuckDB.
#
# Contrato igual al Makefile de SplitWeb:
#   - `make` (sin argumentos) muestra la ayuda.
#   - En NixOS cada target entra solo en `nix develop` (el flake de este
#     directorio). `NIX_AUTO=0` desactiva el salto.
#   - Fuera de NixOS se usan las herramientas del PATH.

.PHONY: help nix-check build run dev test lint fmt ci clean deps seed \
	migrate-up migrate-down setup-db env \
	db-up db-down db-logs db-reset _ensure-migrate

.DEFAULT_GOAL := help

SHELL := bash
.SHELLFLAGS := -e -o pipefail -c
# Un solo shell por recipe para que `exec nix develop` reemplace make entero.
.ONESHELL:

BLUE := $$(printf '\033[34m')
GREEN := $$(printf '\033[32m')
YELLOW := $$(printf '\033[33m')
RED := $$(printf '\033[31m')
NC := $$(printf '\033[0m')

ROOT := $(CURDIR)
ENV_FILE := $(ROOT)/.env
COMPOSE_FILE := $(ROOT)/docker-compose.yml
COMPOSE := $(shell docker compose version >/dev/null 2>&1 && echo "docker compose" || echo "docker-compose")

# .env local (gitignored) para migrate/seed; la app ademas lo carga con godotenv.
-include $(ENV_FILE)
export DATABASE_URL

# Los `go install` de migrate caen en GOBIN, que puede no estar en PATH.
export PATH := $(shell go env GOPATH 2>/dev/null)/bin:$(PATH)

# --- Deteccion de entorno ------------------------------------------------
ifeq ($(OS),Windows_NT)
IS_NIXOS := no
else
IS_NIXOS := $(shell test -f /etc/os-release && grep -qi '^ID=nixos' /etc/os-release && echo yes || echo no)
endif
IN_NIX_SHELL := $(shell echo "$${IN_NIX_SHELL:-}")

NIX_AUTO ?= 1
define nix_reexec
@if [ "$(IS_NIXOS)" = "yes" ] && [ -z "$(IN_NIX_SHELL)" ] && [ "$(NIX_AUTO)" = "1" ] && [ -f flake.nix ] && command -v nix >/dev/null 2>&1; then \
	echo "$(YELLOW)→ Entrando en nix develop...$(NC)"; \
	exec env -u IN_NIX_SHELL NIX_AUTO=0 nix --extra-experimental-features 'nix-command flakes' develop -c "$(MAKE)" --no-print-directory $(MAKECMDGOALS); \
fi
endef

# --- Ayuda --------------------------------------------------------------
help: ## Show this help
	@echo ""
	@echo "$(BLUE)AccessPath backend$(NC) — Go $(shell sed -n 's/^go //p' go.mod 2>/dev/null)"
	@echo ""
	@echo "$(GREEN)Desarrollo$(NC)"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "dev" "air con hot reload"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "build" "go build -> bin/server"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "run" "Compilar y ejecutar bin/server"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "test" "go test ./... -race -count=1"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "ci" "gofmt + vet + test + golangci-lint (v1)"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "lint" "golangci-lint v1.62.2"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "fmt" "gofmt -w"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "clean" "Borrar bin/ y tmp/"
	@echo ""
	@echo "$(BLUE)Dependencias / datos$(NC)"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "deps" "go mod download + go mod tidy"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "migrate-up" "Aplicar migraciones (db/migrations)"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "migrate-down" "Revertir la ultima migracion"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "seed" "Cargar db/dml.sql"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "setup-db" "migrate-up + seed"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "env" "Crear .env desde .env.example (localhost)"
	@echo ""
	@echo "$(BLUE)Docker$(NC)"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "db-up" "Levantar postgres, redis y minio"
	@printf "  $(GREEN)%-20s$(NC) %s\n" "db-logs" "Seguir logs de los servicios"
	@printf "  $(RED)%-20s$(NC) %s\n" "db-down" "Parar los contenedores"
	@printf "  $(RED)%-20s$(NC) %s\n" "db-reset" "Parar y borrar volumenes"
	@echo ""
	@printf "  $(BLUE)%-20s$(NC) %s\n" "nix-check" "Sistema, shell y herramientas"
	@echo ""

# --- Diagnostico --------------------------------------------------------
nix-check:
	@echo "$(BLUE)Sistema:$(NC)"
	@if [ "$(IS_NIXOS)" = "yes" ]; then \
	  if [ -n "$(IN_NIX_SHELL)" ]; then echo "  NixOS (nix develop) ✓"; \
	  else echo "  NixOS (fuera del shell) — los targets entran solos"; fi; \
	else echo "  no-NixOS — se usan las herramientas del PATH"; fi
	@echo "$(BLUE)Herramientas:$(NC)"
	@for t in go air golangci-lint psql docker; do \
	  if command -v $$t >/dev/null 2>&1; then echo "  $$t ✓"; else echo "  $$t (no en PATH)"; fi; \
	done

# --- Build / test -------------------------------------------------------
build: ## go build
	$(call nix_reexec)
	@go build -o bin/server ./cmd/server

run: build ## Compilar y ejecutar
	$(call nix_reexec)
	@./bin/server

dev: ## air con hot reload
	$(call nix_reexec)
	@command -v air >/dev/null 2>&1 || { echo "$(RED)air no esta en PATH.$(NC) Entra con: nix develop"; exit 1; }
	@air

test: ## go test con race detector
	$(call nix_reexec)
	@go test ./... -race -count=1

lint: ## golangci-lint v1 (el .golangci.yml es formato v1)
	$(call nix_reexec)
	@go run github.com/golangci/golangci-lint/cmd/golangci-lint@v1.62.2 run

fmt: ## gofmt -w
	$(call nix_reexec)
	@gofmt -w $$(find . -type f -name '*.go' -not -path './vendor/*')

ci: ## gofmt + vet + test + lint
	$(call nix_reexec)
	@gofmt -l . && go vet ./... && go test ./... -race -count=1
	@$(MAKE) --no-print-directory lint

clean: ## Borrar bin/ y tmp/
	@rm -rf bin/ tmp/
	@echo "$(GREEN)Limpiado.$(NC)"

deps: ## go mod download + tidy
	$(call nix_reexec)
	@go mod download
	@go mod tidy

# --- Datos --------------------------------------------------------------
env: ## Crear .env local desde .env.example
	@if [ ! -f "$(ENV_FILE)" ]; then \
	  cp .env.example "$(ENV_FILE)"; \
	  sed -i \
	    -e 's#^DATABASE_URL=.*#DATABASE_URL=postgres://accesspath:cambia-esto@localhost:5432/accesspath_db?sslmode=disable#' \
	    -e 's#^REDIS_URL=.*#REDIS_URL=redis://localhost:6379#' \
	    -e 's#^MINIO_ENDPOINT=.*#MINIO_ENDPOINT=localhost:9000#' \
	    "$(ENV_FILE)"; \
	  echo "$(GREEN).env creado$(NC) (revisa JWT_SECRET y credenciales)."; \
	else echo "  .env ya existe."; fi

_ensure-migrate:
	@command -v migrate >/dev/null 2>&1 || go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest

migrate-up: _ensure-migrate ## Aplicar migraciones
	$(call nix_reexec)
	@test -n "$(DATABASE_URL)" || { echo "$(RED)DATABASE_URL vacio$(NC): crea .env (make env) o exportalo."; exit 1; }
	@migrate -path db/migrations -database "$(DATABASE_URL)" up

migrate-down: _ensure-migrate ## Revertir la ultima migracion
	$(call nix_reexec)
	@test -n "$(DATABASE_URL)" || { echo "$(RED)DATABASE_URL vacio$(NC): crea .env (make env) o exportalo."; exit 1; }
	@migrate -path db/migrations -database "$(DATABASE_URL)" down 1

seed: ## Cargar db/dml.sql
	$(call nix_reexec)
	@test -n "$(DATABASE_URL)" || { echo "$(RED)DATABASE_URL vacio$(NC): crea .env (make env) o exportalo."; exit 1; }
	@psql "$(DATABASE_URL)" -f db/dml.sql

setup-db: migrate-up seed ## migrate-up + seed

# --- Docker -------------------------------------------------------------
db-up: env ## Levantar postgres, redis y minio
	$(call nix_reexec)
	@command -v docker >/dev/null 2>&1 || { echo "$(RED)Docker no esta instalado.$(NC)"; exit 1; }
	@docker info >/dev/null 2>&1 || { echo "$(RED)El daemon de Docker no responde.$(NC)"; exit 1; }
	@if [ "$(AP_SKIP_PORT_CHECK)" != "1" ]; then \
	  for p in 5432 6379 9000; do \
	    if (echo > /dev/tcp/127.0.0.1/$$p) 2>/dev/null; then \
	      owner=$$(docker ps --filter "publish=$$p" --format '{{.Names}}' | head -1); \
	      echo "$(RED)Puerto $$p ocupado$${owner:+ por $$owner}.$(NC)"; \
	      echo "  Ejemplo: docker stop $$owner"; \
	      echo "  O salta la comprobacion: make db-up AP_SKIP_PORT_CHECK=1"; \
	      exit 1; \
	    fi; \
	  done; \
	fi
	@docker network create proxy >/dev/null 2>&1 || true
	@echo "$(BLUE)Levantando PostgreSQL y Redis...$(NC)"
	@$(COMPOSE) -f "$(COMPOSE_FILE)" up -d --wait postgres redis
	@echo "$(BLUE)Levantando MinIO...$(NC)"
	@$(COMPOSE) -f "$(COMPOSE_FILE)" up -d minio
	@printf "  esperando a MinIO"; \
	for i in $$(seq 1 30); do \
	  if curl -fsS http://localhost:9000/minio/health/live >/dev/null 2>&1; then break; fi; \
	  printf "."; sleep 1; \
	done; echo " ok"
	@echo "$(GREEN)Listo.$(NC) PostgreSQL :5432, Redis :6379, MinIO :9000 (consola :9001)."

db-down: ## Parar contenedores
	@command -v docker >/dev/null 2>&1 || { echo "$(RED)Docker no esta instalado.$(NC)"; exit 1; }
	@$(COMPOSE) -f "$(COMPOSE_FILE)" stop postgres redis minio 2>/dev/null || true
	@echo "$(GREEN)Contenedores parados.$(NC)"

db-reset: ## Parar y borrar volumenes
	@command -v docker >/dev/null 2>&1 || { echo "$(RED)Docker no esta instalado.$(NC)"; exit 1; }
	@$(COMPOSE) -f "$(COMPOSE_FILE)" down -v --remove-orphans
	@echo "$(GREEN)Contenedores y volumenes borrados.$(NC)"

db-logs: ## Logs de postgres, redis y minio
	@$(COMPOSE) -f "$(COMPOSE_FILE)" logs -f postgres redis minio
