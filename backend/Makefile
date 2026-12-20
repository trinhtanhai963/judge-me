.PHONY: build run test vet sqlc migrate-up migrate-down migrate-version \
        stack-up stack-down stack-reset dev-setup \
        migrate-import migrate-seed-small migrate-seed-large migrate-verify \
        bench-small bench-large truncate

DUMP ?= ../vnoj_test_data.json
BENCH_OUT ?= ../.agent/bench
COMPOSE ?= docker compose -f ../docker-compose.yaml

build:
	go build -o bin/api cmd/api/main.go
	go build -o bin/migrate cmd/migrate/main.go
	go build -o bin/migrate-data cmd/migrate-data/main.go

run:
	go run ./cmd/api

test:
	go test ./...

vet:
	go vet ./...

sqlc:
	sqlc generate

# --- local infrastructure ---

# Postgres, Redis and RabbitMQ with credentials matching pkg/config defaults.
stack-up:
	$(COMPOSE) up -d

stack-down:
	$(COMPOSE) down

# Wipes the database volume too.
stack-reset:
	$(COMPOSE) down -v

# One command from nothing to a usable database with real data.
dev-setup: stack-up
	@echo "waiting for postgres..."
	@until $(COMPOSE) exec -T db pg_isready -U postgres -d vnoj >/dev/null 2>&1; do sleep 1; done
	$(MAKE) migrate-up
	$(MAKE) migrate-import
	@echo "ready — run 'make run' here and 'npm run dev' in ../frontend"

# Migrations are embedded in cmd/migrate, so no external CLI is needed.
migrate-up:
	go run ./cmd/migrate up

migrate-down:
	go run ./cmd/migrate down

migrate-version:
	go run ./cmd/migrate version

# --- legacy aliases (docker/DB/docker-compose.yaml uses different credentials
# --- than pkg/config defaults; prefer stack-up above)
db-up:
	docker compose -f ../docker/DB/docker-compose.yaml up -d

db-down:
	docker compose -f ../docker/DB/docker-compose.yaml down

# --- data migration and benchmarking (Mảng 6.5 Phase 1) ---

# Load the real Django export. Wipes the database first.
migrate-import:
	go run ./cmd/migrate-data import --file $(DUMP) --truncate

# Check row counts, foreign keys, and sequence positions.
migrate-verify:
	go run ./cmd/migrate-data verify --file $(DUMP)

# Mock data. small is the everyday profile; large is for serious benchmarking.
migrate-seed-small:
	go run ./cmd/migrate-data seed --scale small

migrate-seed-large:
	go run ./cmd/migrate-data seed --scale large

bench-small:
	go run ./cmd/migrate-data bench --scale small --out $(BENCH_OUT)

bench-large:
	go run ./cmd/migrate-data bench --scale large --out $(BENCH_OUT)

truncate:
	go run ./cmd/migrate-data truncate --yes
