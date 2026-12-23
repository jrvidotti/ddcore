.PHONY: build desk test check vet i18n test-go test-desk test-race dev stop kill migrate help docker-up docker-down docker-logs docker-status docker-psql db-up db-down db-logs db-status db-psql docs-dev docs-build docs-preview

export GOWORK=off

PORT ?= 8090
# Only v* tags name a release: the rolling "edge" tag would make every build a non-release.
VERSION ?= $(shell git describe --tags --match 'v*' --always --dirty 2>/dev/null || echo "dev")
LDFLAGS := -s -w -X github.com/jrvidotti/ddcore/internal/engine.Version=$(VERSION)

help: ## display this list of help commands
	@grep -E '^[a-zA-Z0-9_-]+:.*##' $(MAKEFILE_LIST) | sed 's/:.*##/ —/'

docker-up: ## start postgres in background via docker compose
	docker compose up -d

docker-down: ## stop and remove docker containers
	docker compose down

docker-logs: ## stream postgres logs in real time
	docker compose logs -f

docker-status: ## display docker containers status
	docker compose ps

docker-psql: ## open interactive psql terminal in development database (ddcore_dev)
	docker compose exec postgres psql -U ddcore -d ddcore_dev

db-up: docker-up ## alias for docker-up
db-down: docker-down ## alias for docker-down
db-logs: docker-logs ## alias for docker-logs
db-status: docker-status ## alias for docker-status
db-psql: docker-psql ## alias for docker-psql

build: desk ## compile desk + binary
	go build -ldflags="$(LDFLAGS)" -o bin/ddcore ./cmd/ddcore

desk: ## compile desk (SvelteKit) into desk/build (embedded into binary)
	cd desk && pnpm install --frozen-lockfile --silent && pnpm run build

check: ## check desk types and translation catalogs, without database
	cd desk && pnpm install --frozen-lockfile --silent && pnpm run check
	./bin/ddcore types
	cd desk && pnpm exec tsc -p ../core/tsconfig.json --noEmit
	cd desk && pnpm exec tsc -p ../apps/testapp/tsconfig.json --noEmit
	./bin/ddcore i18n extract --all --lang pt-BR --check

i18n: ## rewrite translations/<lang>.csv from code
	./bin/ddcore i18n extract --all --lang pt-BR

vet: ## Go static analysis
	go vet ./...

test-race: ## race detector over the reload tests (engine TestB08, *Reload*; api boot and meta during a reload)
	go test -race ./internal/engine/ -run 'TestB08|Reload'
	go test -race ./internal/api/ -run 'TestBootAndMetaDuringReload'

test-desk: ## svelte-check + desk unit tests
	cd desk && pnpm run check && pnpm run test

test-go: ## Go tests, internal/engine and internal/api split across processes (scripts/test-go.sh)
	scripts/test-go.sh $(GOTESTFLAGS)

test: build vet ## run Go and desk tests
	$(MAKE) test-go
	./bin/ddcore test --app testapp
	$(MAKE) test-desk

dev: ## start development server
	./bin/ddcore dev

stop: ## stop process listening on specified port (default PORT=8090, e.g.: make stop PORT=8090)
	@PID=$$(lsof -ti tcp:$(PORT) -sTCP:LISTEN 2>/dev/null); \
	if [ -n "$$PID" ]; then \
		echo "Stopping process(es) listening on port $(PORT) (PID: $$PID)..."; \
		kill -9 $$PID 2>/dev/null || true; \
		echo "Port $(PORT) freed."; \
	else \
		echo "No process listening on port $(PORT)."; \
	fi

kill: stop ## alias for stop

migrate: ## apply schema migrations
	./bin/ddcore migrate

docs-dev: ## start documentation preview locally (VitePress)
	cd docs && pnpm install --frozen-lockfile
	cd docs && pnpm run docs:dev

docs-build: ## build documentation site (VitePress)
	cd docs && pnpm install --frozen-lockfile
	cd docs && pnpm run docs:build

docs-preview: ## preview the built documentation site
	cd docs && pnpm run docs:preview
