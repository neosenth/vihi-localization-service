BINARY_SERVER=localization-server
BINARY_WORKER=localization-worker
SERVER_MAIN=cmd/server/main.go
WORKER_MAIN=cmd/worker/main.go
MIGRATIONS_PATH=migrations
DATABASE_URL?=postgres://vihi:vihi123@localhost:5432/vihi_localization_db?sslmode=disable
DOCKER_IMAGE=cr.xsenth.com/neosenth/vihi-localization-service

.PHONY: build build-server build-worker run-server run-worker tidy fmt test migrate-up migrate-down docker-build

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

tidy:
	go mod tidy

fmt:
	gofmt -s -w .

test:
	go test ./...

migrate-up:
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" up

migrate-down:
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" down 1

docker-build:
	docker build -t $(DOCKER_IMAGE):latest .
