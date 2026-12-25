# Shortcuts. Every target is a plain command that also works without make.
.PHONY: help up down logs test test-db test-backend test-agent test-frontend lint e2e bench agent

TEST_DB ?= postgres://postgres:test@127.0.0.1:55432/postgres?sslmode=disable
VERSION ?= 0.1.0

help: ## List targets
	@grep -hE '^[a-z0-9-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "%-16s %s\n", $$1, $$2}'

up: ## Build and start the server
	docker compose up --build -d --wait

down: ## Stop the server, keeping its data
	docker compose down

logs: ## Follow the logs
	docker compose logs -f

test-db: ## Start the disposable database the backend tests need
	docker run -d --rm --name sentinel-test-pg -e POSTGRES_PASSWORD=test -p 127.0.0.1:55432:5432 --tmpfs /var/lib/postgresql/data postgres:17-alpine

test-backend: ## Backend tests (needs test-db)
	cd backend && SENTINEL_TEST_DATABASE_URL="$(TEST_DB)" go test ./...

test-agent: ## Agent tests
	cd agent && go test ./...

test-frontend: ## Frontend tests
	cd frontend && npm test

test: test-backend test-agent test-frontend ## All unit and integration tests

lint: ## Static checks
	cd backend && gofmt -l . && go vet ./...
	cd agent && gofmt -l . && go vet ./...
	cd frontend && npm run format:check && npm run lint && npm run typecheck

e2e: ## End-to-end test on a disposable stack
	node scripts/e2e.mjs

bench: ## One-minute performance check on a disposable stack
	node scripts/bench.mjs --minutes 1

agent: ## Build the agent for Linux and Windows into dist/
	cd agent && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o ../dist/sentinel-agent-linux-amd64 ./cmd/agent
	cd agent && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o ../dist/sentinel-agent-linux-arm64 ./cmd/agent
	cd agent && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o ../dist/sentinel-agent-windows-amd64.exe ./cmd/agent
