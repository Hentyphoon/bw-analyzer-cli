# Brood War replay analyzer. Targets assume a POSIX shell and Go on PATH.

BIN          ?= bin/bwa
DATABASE_URL ?= postgres://bwa:bwa@localhost:5432/bwa?sslmode=disable
# The race detector needs cgo and a C compiler. Override with RACE= on
# machines without one (for example Windows without gcc).
RACE         ?= -race

export DATABASE_URL

.PHONY: build test vet lint db-up db-down migrate bench smoke clean

build:
	go build -o $(BIN) ./cmd/bwa

test:
	go test $(RACE) ./...

vet:
	go vet ./...

lint: vet
	golangci-lint run ./...

db-up:
	docker compose up -d --wait postgres

db-down:
	docker compose down

migrate: build
	$(BIN) migrate

# Runs the ingest benchmark matrix over CORPUS and writes the Markdown
# report to bench-results.md (git-ignored) as well as the terminal.
# WARNING: every run empties the tables in DATABASE_URL first. Point
# DATABASE_URL at a database used only for benchmarks.
bench: build
	@test -n "$(CORPUS)" || { echo "usage: make bench CORPUS=<dir>" >&2; exit 2; }
	$(BIN) bench $(CORPUS) --confirm-truncate | tee bench-results.md

# Builds and starts the compose stack, uploads a real replay, queries it,
# and tears the stack down. Needs Docker, Go, and curl.
smoke:
	sh scripts/smoke.sh

clean:
	rm -rf bin
