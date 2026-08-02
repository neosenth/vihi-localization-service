BINARY_SERVER=localization-server
BINARY_WORKER=localization-worker
SERVER_MAIN=cmd/server/main.go
WORKER_MAIN=cmd/worker/main.go
SDK_MODULE=github.com/neosenth/vihi-gen-go
# The gen-go MODULE PATH above is correct and must not change, but it is hosted
# in neosenth/pivot-vihi-gen-go (the un-prefixed neosenth/vihi-gen-go repo on
# GitHub is a STALE duplicate that stops at v0.0.189). SDK_GIT_REWRITE injects
# the rewrite per-invocation so `make update-sdk` never needs — or silently
# depends on — a machine-local `git config --global url.*.insteadOf`.
SDK_GIT_REWRITE=GIT_CONFIG_COUNT=1 \
  GIT_CONFIG_KEY_0=url.https://github.com/neosenth/pivot-vihi-gen-go.insteadOf \
  GIT_CONFIG_VALUE_0=https://github.com/neosenth/vihi-gen-go
MIGRATIONS_PATH=migrations
DATABASE_URL?=postgres://vihi:vihi123@localhost:5432/vihi_db?sslmode=disable

.PHONY: all build build-server build-worker run-server run-worker run tidy clean test \
        migrate-up migrate-down migrate-status migrate-create migrate-force migrate-version \
        migrate-install migrate-up-one migrate-down-all migrate-drop migrate-goto \
        dev deps fmt lint docker-build tag tag-patch tag-minor tag-major

# Default target: build the binary
all: build

build: build-server build-worker

build-server:
	@mkdir -p bin
	go build -o bin/$(BINARY_SERVER) $(SERVER_MAIN)

build-worker:
	@mkdir -p bin
	go build -o bin/$(BINARY_WORKER) $(WORKER_MAIN)

run-server:
	go run $(SERVER_MAIN)

run-worker:
	go run $(WORKER_MAIN)

update-sdk: ## Update the VIHI Gen-Go SDK to the latest version
	@echo "Updating SDK $(SDK_MODULE)..."
	$(SDK_GIT_REWRITE) go get -u $(SDK_MODULE)
	go mod tidy
	@echo "SDK updated successfully."

update-and-run: update-sdk run ## Update the SDK and then run the service

tidy: ## Tidy go modules
	go mod tidy

clean: ## Remove build artifacts
	@echo "Cleaning..."
	rm -rf bin/

test: ## Run tests
	go test -v ./...

# ==================== Migration Commands ====================

migrate-install: ## Install golang-migrate CLI tool
	@echo "Installing golang-migrate..."
	@if command -v brew >/dev/null 2>&1; then \
		brew install golang-migrate; \
	elif command -v go >/dev/null 2>&1; then \
		go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest; \
	else \
		echo "Please install golang-migrate manually: https://github.com/golang-migrate/migrate"; \
		exit 1; \
	fi
	@echo "golang-migrate installed successfully."

migrate-up: ## Apply all pending migrations
	@echo "Applying migrations..."
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" up
	@echo "Migrations applied successfully."

migrate-up-one: ## Apply only the next pending migration
	@echo "Applying one migration..."
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" up 1
	@echo "Migration applied successfully."

migrate-down: ## Rollback the last migration
	@echo "Rolling back last migration..."
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" down 1
	@echo "Migration rolled back successfully."

migrate-down-all: ## Rollback all migrations (WARNING: destructive)
	@echo "WARNING: This will rollback ALL migrations!"
	@read -p "Are you sure? [y/N] " confirm && [ "$$confirm" = "y" ] || exit 1
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" down -all
	@echo "All migrations rolled back."

migrate-status: ## Show current migration version
	@echo "Current migration version:"
	@migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" version 2>&1 || true

migrate-version: ## Alias for migrate-status
	@$(MAKE) migrate-status

migrate-force: ## Force set migration version (usage: make migrate-force VERSION=2)
	@if [ -z "$(VERSION)" ]; then \
		echo "Error: VERSION is required. Usage: make migrate-force VERSION=2"; \
		exit 1; \
	fi
	@echo "Force setting migration version to $(VERSION)..."
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" force $(VERSION)
	@echo "Version set to $(VERSION)."

migrate-create: ## Create a new migration (usage: make migrate-create NAME=add_users_table)
	@if [ -z "$(NAME)" ]; then \
		echo "Error: NAME is required. Usage: make migrate-create NAME=add_users_table"; \
		exit 1; \
	fi
	@echo "Creating migration: $(NAME)..."
	migrate create -ext sql -dir $(MIGRATIONS_PATH) -seq $(NAME)
	@echo "Migration files created in $(MIGRATIONS_PATH)/"

migrate-drop: ## Drop everything in the database (WARNING: destructive)
	@echo "WARNING: This will DROP ALL tables, indexes, etc!"
	@read -p "Are you sure? [y/N] " confirm && [ "$$confirm" = "y" ] || exit 1
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" drop -f
	@echo "Database dropped."

migrate-goto: ## Migrate to a specific version (usage: make migrate-goto VERSION=2)
	@if [ -z "$(VERSION)" ]; then \
		echo "Error: VERSION is required. Usage: make migrate-goto VERSION=2"; \
		exit 1; \
	fi
	@echo "Migrating to version $(VERSION)..."
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" goto $(VERSION)
	@echo "Migrated to version $(VERSION)."


# ==================== Version Control ====================

tag: tag-patch ## Tag and push a new version (defaults to patch)

tag-patch: ## Increment patch version (v1.0.0 -> v1.0.1)
	@LATEST=$$(git describe --tags --abbrev=0 2>/dev/null); \
	if [ -n "$$LATEST" ]; then \
		COMMITS=$$(git rev-list $$LATEST..HEAD --count 2>/dev/null || echo "0"); \
		if [ "$$COMMITS" -eq 0 ]; then \
			echo "No new commits since $$LATEST; skipping tag."; \
			exit 0; \
		fi; \
	fi; \
	LATEST=$${LATEST:-v0.0.0}; \
	MAJOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f1); \
	MINOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f2); \
	PATCH=$$(echo $$LATEST | sed 's/v//' | cut -d. -f3); \
	NEW_PATCH=$$((PATCH + 1)); \
	NEW_TAG="v$$MAJOR.$$MINOR.$$NEW_PATCH"; \
	echo "📦 Bumping $$LATEST → $$NEW_TAG"; \
	git tag -a $$NEW_TAG HEAD -m "Release $$NEW_TAG"; \
	git push origin $$NEW_TAG

tag-minor: ## Increment minor version (v1.0.3 -> v1.1.0)
	@LATEST=$$(git describe --tags --abbrev=0 2>/dev/null); \
	if [ -n "$$LATEST" ]; then \
		COMMITS=$$(git rev-list $$LATEST..HEAD --count 2>/dev/null || echo "0"); \
		if [ "$$COMMITS" -eq 0 ]; then \
			echo "No new commits since $$LATEST; skipping tag."; \
			exit 0; \
		fi; \
	fi; \
	LATEST=$${LATEST:-v0.0.0}; \
	MAJOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f1); \
	MINOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f2); \
	NEW_MINOR=$$((MINOR + 1)); \
	NEW_TAG="v$$MAJOR.$$NEW_MINOR.0"; \
	echo "📦 Bumping $$LATEST → $$NEW_TAG"; \
	git tag -a $$NEW_TAG HEAD -m "Release $$NEW_TAG"; \
	git push origin $$NEW_TAG

tag-major: ## Increment major version (v1.2.3 -> v2.0.0)
	@LATEST=$$(git describe --tags --abbrev=0 2>/dev/null); \
	if [ -n "$$LATEST" ]; then \
		COMMITS=$$(git rev-list $$LATEST..HEAD --count 2>/dev/null || echo "0"); \
		if [ "$$COMMITS" -eq 0 ]; then \
			echo "No new commits since $$LATEST; skipping tag."; \
			exit 0; \
		fi; \
	fi; \
	LATEST=$${LATEST:-v0.0.0}; \
	MAJOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f1); \
	NEW_MAJOR=$$((MAJOR + 1)); \
	NEW_TAG="v$$NEW_MAJOR.0.0"; \
	echo "📦 Bumping $$LATEST → $$NEW_TAG"; \
	git tag -a $$NEW_TAG HEAD -m "Release $$NEW_TAG"; \
	git push origin $$NEW_TAG

