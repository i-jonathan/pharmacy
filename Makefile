MIGRATIONS_DIR=./backend/db/migrations
MIGRATION_NAME?=new_migration

FRONTEND_DIR=frontend
BACKEND_DIR=backend
GO_LINE_MAX_LEN?=100

create-migration:
	migrate create -ext sql -dir $(MIGRATIONS_DIR) -seq $(MIGRATION_NAME)

migrate-up:
	migrate -path $(MIGRATIONS_DIR) -database "$(DB_URL)" up

rollback-migration:
	migrate -path $(MIGRATIONS_DIR) -database "$(DB_URL)" down 1

clean-dirty-migration:
	migrate -path $(MIGRATIONS_DIR) -database "$(DB_URL)" force $(VERSION)

# Tailwind for Go HTML templates
tailwind:
	npx tailwindcss -i backend/template/static/css/input.css -o ./backend/template/static/css/tailwind.css --minify

# Vue build
build-frontend:
	cd $(FRONTEND_DIR) && npm run build

# All UI assets
assets: tailwind build-frontend

run:
	cd $(BACKEND_DIR) && go run .

dev: assets run

# Install with: go install github.com/golangci/golines@v0.15.0 (the version CI uses)
# Show proposed line wrapping without changing files; fails if any file needs it.
check-go-lines:
	@diff="$$(golines --dry-run --max-len=$(GO_LINE_MAX_LEN) $(BACKEND_DIR))" || exit 1; \
	if [ -n "$$diff" ]; then \
		printf '%s\n\nGo files need golines (run make format-go-lines).\n' "$$diff"; \
		exit 1; \
	fi; \
	printf 'All Go files are within $(GO_LINE_MAX_LEN) columns.\n'

# Apply golines formatting to Go sources.
format-go-lines:
	golines -w --max-len=$(GO_LINE_MAX_LEN) $(BACKEND_DIR)

# Check Go's standard formatting without modifying files.
check-go-format:
	@unformatted="$$(gofmt -l $$(find $(BACKEND_DIR) -type f -name '*.go'))" || exit 1; \
	if [ -n "$$unformatted" ]; then \
		printf 'Go files need gofmt:\n%s\n' "$$unformatted"; \
		exit 1; \
	fi; \
	printf 'All Go files are gofmt-clean.\n'

# Apply Go's standard formatting to all backend Go files.
format-go:
	gofmt -w $$(find $(BACKEND_DIR) -type f -name '*.go')

# The Go checks CI runs. Set PHARMACY_TEST_DSN to include the database integration tests.
# Needs the frontend built (make build-frontend): package main embeds its manifest.
check: check-go-format check-go-lines
	cd $(BACKEND_DIR) && go vet ./... && go test -race ./...

.PHONY: \
	create-migration \
	migrate-up \
	rollback-migration \
	clean-dirty-migration \
	tailwind \
	build-frontend \
	assets \
	run \
	dev \
	check-go-lines \
	format-go-lines \
	check-go-format \
	format-go \
	check
